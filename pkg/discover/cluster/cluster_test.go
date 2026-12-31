package cluster_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
	"sigs.k8s.io/yaml"

	"github.com/go-kure/launcher/pkg/discover"
	"github.com/go-kure/launcher/pkg/discover/cluster"
)

// login is in the text of every refusal the fake API server writes: nothing a
// draft keeps may hold it.
const login = "jane@example.com"

// apiServer answers the requests of a read as a Kubernetes API server does.
// Set its fields before the first request.
type apiServer struct {
	t *testing.T
	// apis is what API discovery serves.
	apis []metav1.APIResourceList
	// objects are the items of each list path. A list path without an entry is
	// not served.
	objects map[string][]map[string]any
	// status is the answer of a path that fails; a key with " (later page)"
	// fails only a page after the first.
	status map[string]int
	// message replaces the text of a failure.
	message string
	// hang are the paths that are never answered.
	hang map[string]bool
	// drop are the paths answered by something that is no HTTP.
	drop map[string]bool
	// pageSize is the number of items of one page, all of them where zero.
	pageSize int

	mu       sync.Mutex
	requests []string
}

// listPath is the cluster-wide list path of one kind.
func listPath(r discover.Resource) string {
	if r.Group == "" {
		return "/api/" + r.Version + "/" + r.Resource
	}
	return "/apis/" + r.Group + "/" + r.Version + "/" + r.Resource
}

// newAPIServer serves the objects of the YAML documents and the kinds of apis.
// Every kind of discover.Resources() whose group and version apis holds has a
// list.
func newAPIServer(t *testing.T, apis []metav1.APIResourceList, documents string) *apiServer {
	t.Helper()
	s := &apiServer{t: t, apis: apis, objects: map[string][]map[string]any{}, status: map[string]int{}, hang: map[string]bool{}, drop: map[string]bool{}}
	var objects []map[string]any
	for _, doc := range strings.Split(documents, "\n---\n") {
		var object map[string]any
		if err := yaml.Unmarshal([]byte(doc), &object); err != nil {
			t.Fatalf("test object: %v\n%s", err, doc)
		}
		objects = append(objects, object)
	}
	for _, r := range discover.Resources() {
		apiVersion := strings.TrimPrefix(r.Group+"/"+r.Version, "/")
		if !slices.ContainsFunc(apis, func(l metav1.APIResourceList) bool { return l.GroupVersion == apiVersion }) {
			continue
		}
		items := []map[string]any{}
		for _, object := range objects {
			if object["apiVersion"] != apiVersion || object["kind"] != r.Kind {
				continue
			}
			// The server's own kinds come without apiVersion and kind in a list.
			if r.Group == "" || r.Group == "apps" || strings.HasSuffix(r.Group, ".k8s.io") && !strings.HasPrefix(r.Group, "gateway.") && !strings.HasPrefix(r.Group, "snapshot.") {
				delete(object, "apiVersion")
				delete(object, "kind")
			}
			items = append(items, object)
		}
		s.objects[listPath(r)] = items
	}
	return s
}

// config starts the server and returns how to reach it.
func (s *apiServer) config() *rest.Config {
	server := httptest.NewServer(s)
	s.t.Cleanup(server.Close)
	return &rest.Config{Host: server.URL}
}

func (s *apiServer) seen() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.requests)
}

func (s *apiServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// The client states its own time limit in the query; it is no part of
	// what is asked for.
	asked := *r.URL
	query := asked.Query()
	query.Del("timeout")
	asked.RawQuery = query.Encode()
	s.mu.Lock()
	s.requests = append(s.requests, r.Method+" "+asked.RequestURI())
	s.mu.Unlock()

	if r.Method != http.MethodGet {
		s.t.Errorf("a read sent %s %s", r.Method, r.URL)
	}
	if strings.Contains(r.URL.Path, "secrets") && !strings.Contains(r.URL.Path, "external-secrets.io/v1/clustersecretstores") && r.URL.Path != "/apis/external-secrets.io/v1" {
		s.t.Errorf("a read asked for a Secret: %s", r.URL)
	}
	if r.URL.Query().Get("watch") != "" {
		s.t.Errorf("a read watched: %s", r.URL)
	}

	later := r.URL.Query().Get("continue") != ""
	code, fails := s.status[r.URL.Path]
	if c, ok := s.status[r.URL.Path+" (later page)"]; ok && later {
		code, fails = c, true
	}
	switch {
	case s.drop[r.URL.Path]:
		conn, _, err := http.NewResponseController(w).Hijack()
		if err != nil {
			s.t.Errorf("taking over the connection: %v", err)
			return
		}
		_, _ = conn.Write([]byte("no HTTP\r\n\r\n"))
		_ = conn.Close()
	case s.hang[r.URL.Path]:
		<-r.Context().Done()
	case fails:
		s.fail(w, code)
	case r.URL.Path == "/version":
		s.answer(w, map[string]any{"major": "1", "minor": "35", "gitVersion": "v1.35.2"})
	case r.URL.Path == "/api":
		s.answer(w, map[string]any{"kind": "APIVersions", "versions": []string{"v1"}})
	case r.URL.Path == "/apis":
		s.answer(w, s.groups())
	default:
		if list := s.resources(r.URL.Path); list != nil {
			s.answer(w, list)
			return
		}
		items, served := s.objects[r.URL.Path]
		if !served {
			s.fail(w, http.StatusNotFound)
			return
		}
		from, _ := strconv.Atoi(r.URL.Query().Get("continue"))
		to, next := len(items), ""
		if s.pageSize > 0 && from+s.pageSize < len(items) {
			to = from + s.pageSize
			next = strconv.Itoa(to)
		}
		s.answer(w, map[string]any{"apiVersion": s.apiVersion(r.URL.Path), "kind": s.listKind(r.URL.Path), "metadata": map[string]any{"continue": next}, "items": items[from:to]})
	}
}

func (s *apiServer) resource(path string) discover.Resource {
	for _, r := range discover.Resources() {
		if listPath(r) == path {
			return r
		}
	}
	s.t.Errorf("no kind has the list path %s", path)
	return discover.Resource{}
}

func (s *apiServer) apiVersion(path string) string {
	r := s.resource(path)
	return strings.TrimPrefix(r.Group+"/"+r.Version, "/")
}

func (s *apiServer) listKind(path string) string { return s.resource(path).Kind + "List" }

func (s *apiServer) groups() metav1.APIGroupList {
	list := metav1.APIGroupList{TypeMeta: metav1.TypeMeta{Kind: "APIGroupList", APIVersion: "v1"}}
	for _, l := range s.apis {
		name, version, grouped := strings.Cut(l.GroupVersion, "/")
		if !grouped {
			continue
		}
		v := metav1.GroupVersionForDiscovery{GroupVersion: l.GroupVersion, Version: version}
		at := slices.IndexFunc(list.Groups, func(g metav1.APIGroup) bool { return g.Name == name })
		if at < 0 {
			list.Groups = append(list.Groups, metav1.APIGroup{Name: name, PreferredVersion: v})
			at = len(list.Groups) - 1
		}
		list.Groups[at].Versions = append(list.Groups[at].Versions, v)
	}
	return list
}

func (s *apiServer) resources(path string) *metav1.APIResourceList {
	for _, l := range s.apis {
		prefix := "/apis/"
		if l.GroupVersion == "v1" {
			prefix = "/api/"
		}
		if path == prefix+l.GroupVersion {
			return &l
		}
	}
	return nil
}

func (s *apiServer) answer(w http.ResponseWriter, body any) {
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(body); err != nil {
		s.t.Errorf("answering: %v", err)
	}
}

func (s *apiServer) fail(w http.ResponseWriter, code int) {
	reason := map[int]metav1.StatusReason{
		http.StatusUnauthorized:        metav1.StatusReasonUnauthorized,
		http.StatusForbidden:           metav1.StatusReasonForbidden,
		http.StatusNotFound:            metav1.StatusReasonNotFound,
		http.StatusInternalServerError: metav1.StatusReasonInternalError,
	}[code]
	message := s.message
	if message == "" {
		message = `user "` + login + `" cannot do this`
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	if err := json.NewEncoder(w).Encode(metav1.Status{
		TypeMeta: metav1.TypeMeta{Kind: "Status", APIVersion: "v1"},
		Status:   metav1.StatusFailure, Message: message, Reason: reason, Code: int32(code),
	}); err != nil {
		s.t.Errorf("answering: %v", err)
	}
}

// served is one group and version of API discovery.
func served(groupVersion string, kinds ...string) metav1.APIResourceList {
	list := metav1.APIResourceList{GroupVersion: groupVersion}
	for _, kind := range kinds {
		name := strings.ToLower(kind) + "s"
		for _, r := range discover.Resources() {
			if r.Kind == kind {
				name = r.Resource
			}
		}
		list.APIResources = append(list.APIResources, metav1.APIResource{Name: name, Kind: kind})
	}
	return list
}

func baseAPIs() []metav1.APIResourceList {
	return []metav1.APIResourceList{
		served("v1", "Node", "Pod"),
		served("apps/v1", "Deployment"),
		served("storage.k8s.io/v1", "StorageClass"),
		served("networking.k8s.io/v1", "IngressClass", "Ingress"),
	}
}

func fullAPIs() []metav1.APIResourceList {
	return append(baseAPIs(),
		served("gateway.networking.k8s.io/v1", "Gateway"),
		served("cert-manager.io/v1", "ClusterIssuer"),
		served("external-secrets.io/v1", "ClusterSecretStore"),
		served("snapshot.storage.k8s.io/v1", "VolumeSnapshotClass"),
		served("monitoring.coreos.com/v1", "ServiceMonitor"),
	)
}

const documents = `
apiVersion: storage.k8s.io/v1
kind: StorageClass
metadata: {name: standard}
---
apiVersion: networking.k8s.io/v1
kind: IngressClass
metadata: {name: nginx}
spec: {controller: k8s.io/ingress-nginx}
---
apiVersion: networking.k8s.io/v1
kind: Ingress
metadata: {name: shop, namespace: shop}
spec: {ingressClassName: nginx, rules: [{host: shop.example.com}]}
---
apiVersion: gateway.networking.k8s.io/v1
kind: Gateway
metadata: {name: public, namespace: infra}
spec:
  listeners:
    - {name: https, port: 443, protocol: HTTPS, hostname: app.example.com}
---
apiVersion: cert-manager.io/v1
kind: ClusterIssuer
metadata: {name: letsencrypt}
spec:
  acme:
    solvers:
      - selector: {dnsZones: [example.com]}
---
apiVersion: external-secrets.io/v1
kind: ClusterSecretStore
metadata: {name: vault}
---
apiVersion: snapshot.storage.k8s.io/v1
kind: VolumeSnapshotClass
metadata: {name: csi}
---
apiVersion: apps/v1
kind: Deployment
metadata: {name: reloader, namespace: tools}
spec:
  template:
    spec:
      containers:
        - {name: reloader, image: "ghcr.io/stakater/reloader:v1.0.0"}
---
apiVersion: v1
kind: Node
metadata: {name: node-a, labels: {topology.kubernetes.io/region: eu-west}}
---
apiVersion: v1
kind: Node
metadata: {name: node-b, labels: {topology.kubernetes.io/region: eu-west}}
---
apiVersion: v1
kind: Node
metadata: {name: node-c, labels: {topology.kubernetes.io/region: eu-west}}
`

func read(t *testing.T, config *rest.Config) discover.Cluster {
	t.Helper()
	got, err := cluster.Read(context.Background(), config)
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	return got
}

// draft is the text of the platform file written from what was read, and the
// types of its classes.
func draft(t *testing.T, in discover.Cluster) (string, []string) {
	t.Helper()
	d, err := discover.FromCluster(in)
	if err != nil {
		t.Fatalf("FromCluster: %v", err)
	}
	text, err := d.YAML()
	if err != nil {
		t.Fatalf("YAML: %v", err)
	}
	var types []string
	for _, class := range d.Profile.Spec.Classes {
		types = append(types, class.Type)
	}
	return string(text), types
}

func count(in discover.Cluster, kind string) int {
	n := 0
	for _, object := range in.Objects {
		if object.GetKind() == kind {
			n++
		}
	}
	return n
}

func servedVersions(in discover.Cluster) []string {
	var out []string
	for _, l := range in.APIs {
		out = append(out, l.GroupVersion)
	}
	slices.Sort(out)
	return out
}

func TestRead_FullCluster(t *testing.T) {
	server := newAPIServer(t, fullAPIs(), documents)
	got := read(t, server.config())

	if got.Name != "" || got.ServerVersion != "v1.35.2" || len(got.Unread) != 0 {
		t.Errorf("Name %q, ServerVersion %q, Unread %v", got.Name, got.ServerVersion, got.Unread)
	}
	var want []string
	for _, l := range fullAPIs() {
		want = append(want, l.GroupVersion)
	}
	slices.Sort(want)
	if versions := servedVersions(got); !slices.Equal(versions, want) {
		t.Errorf("APIs = %v, want %v", versions, want)
	}
	for _, r := range discover.Resources() {
		if count(got, r.Kind) == 0 {
			t.Errorf("no %s was read", r.Kind)
		}
		list := "GET " + listPath(r) + "?limit=500"
		if !slices.Contains(server.seen(), list) {
			t.Errorf("no request %s", list)
		}
	}
	text, types := draft(t, got)
	if len(types) != 6 {
		t.Errorf("classes of types %v, want one of each of the six kinds", types)
	}
	for _, part := range []string{"region: eu-west", "Stakater Reloader seen in tools/reloader"} {
		if !strings.Contains(text, part) {
			t.Errorf("the draft lacks %q:\n%s", part, text)
		}
	}
}

func TestRead_WithoutAddOns(t *testing.T) {
	server := newAPIServer(t, baseAPIs(), documents)
	// A real server judges the rights before it looks for the kind: a login
	// without them gets 403, not 404, for a kind that is not there.
	absent := "/apis/cert-manager.io/v1/clusterissuers"
	server.status[absent] = http.StatusForbidden
	got := read(t, server.config())

	if len(got.Unread) != 0 {
		t.Errorf("Unread = %v, want none: a kind that is not served is no entry", got.Unread)
	}
	if asked := "GET " + absent + "?limit=500"; slices.Contains(server.seen(), asked) {
		t.Errorf("asked for a kind API discovery does not serve: %s", asked)
	}
	_, types := draft(t, got)
	want := []string{"storage.k8s.io/v1/StorageClass", "networking.k8s.io/v1/IngressClass"}
	if !slices.Equal(types, want) {
		t.Errorf("classes of types %v, want %v", types, want)
	}
}

func TestRead_ForbiddenKind(t *testing.T) {
	server := newAPIServer(t, fullAPIs(), documents)
	server.status["/apis/cert-manager.io/v1/clusterissuers"] = http.StatusForbidden
	got := read(t, server.config())

	want := []discover.Unread{{Group: "cert-manager.io", Resource: "clusterissuers", Reason: "you may not list it"}}
	if !slices.Equal(got.Unread, want) {
		t.Errorf("Unread = %v, want %v", got.Unread, want)
	}
	if count(got, "ClusterSecretStore") != 1 || count(got, "Node") != 3 {
		t.Errorf("a refused kind cost others: %d objects", len(got.Objects))
	}
	text, _ := draft(t, got)
	if !strings.Contains(text, "cert-manager.io/clusterissuers could not be read") || strings.Contains(text, login) {
		t.Errorf("the draft:\n%s", text)
	}
}

// Any other answer of the server may name the user too, and the reason goes
// into a file people commit.
func TestRead_ServerTextThatNamesTheUser(t *testing.T) {
	server := newAPIServer(t, fullAPIs(), documents)
	server.status["/api/v1/nodes"] = http.StatusInternalServerError
	got := read(t, server.config())

	want := []discover.Unread{{Resource: "nodes", Reason: "the server's text names a user and is left out"}}
	if !slices.Equal(got.Unread, want) {
		t.Errorf("Unread = %v, want %v", got.Unread, want)
	}
}

// A kind served only at another version is not asked for at this one.
func TestRead_OtherVersion(t *testing.T) {
	apis := append(baseAPIs(), served("gateway.networking.k8s.io/v1beta1", "Gateway"))
	server := newAPIServer(t, apis, documents)
	absent := "/apis/gateway.networking.k8s.io/v1/gateways"
	server.status[absent] = http.StatusForbidden
	got := read(t, server.config())

	if len(got.Unread) != 0 {
		t.Errorf("Unread = %v, want none", got.Unread)
	}
	if asked := "GET " + absent + "?limit=500"; slices.Contains(server.seen(), asked) {
		t.Errorf("asked at a version API discovery does not serve: %s", asked)
	}
}

// The reason of a request that got no answer goes into the draft, so it does
// not carry the request's URL, which may hold a login.
func TestRead_NoAnswerKeepsTheLogin(t *testing.T) {
	server := newAPIServer(t, fullAPIs(), documents)
	server.drop["/api/v1/nodes"] = true
	config := server.config()
	config.Host = strings.Replace(config.Host, "://", "://someone:hunter2@", 1)
	got := read(t, config)

	if len(got.Unread) != 1 || got.Unread[0].Resource != "nodes" || got.Unread[0].Reason == "" {
		t.Fatalf("Unread = %v, want nodes with a reason", got.Unread)
	}
	if reason := got.Unread[0].Reason; strings.Contains(reason, "someone") || strings.Contains(reason, "://") {
		t.Errorf("the reason carries the request's URL: %q", reason)
	}
}

func TestRead_FailingGroup(t *testing.T) {
	server := newAPIServer(t, fullAPIs(), documents)
	server.status["/apis/monitoring.coreos.com/v1"] = http.StatusInternalServerError
	server.message = strings.Repeat("the backend is gone; ", 40)
	got := read(t, server.config())

	if len(got.Unread) != 1 {
		t.Fatalf("Unread = %v, want one entry", got.Unread)
	}
	u := got.Unread[0]
	if u.Group != "monitoring.coreos.com" || u.Resource != "v1" || !strings.HasPrefix(u.Reason, "the backend is gone") {
		t.Errorf("Unread = %+v", u)
	}
	if len(u.Reason) > 210 || !strings.HasSuffix(u.Reason, "...") {
		t.Errorf("the reason is %d bytes, want the client's text cut at about 200: %q", len(u.Reason), u.Reason)
	}
	if versions := servedVersions(got); !slices.Contains(versions, "cert-manager.io/v1") {
		t.Errorf("a failing group cost others: %v", versions)
	}
}

func TestRead_Pages(t *testing.T) {
	server := newAPIServer(t, fullAPIs(), documents)
	server.pageSize = 1
	got := read(t, server.config())

	if count(got, "Node") != 3 || len(got.Unread) != 0 {
		t.Errorf("%d Nodes, Unread %v, want 3 over three pages", count(got, "Node"), got.Unread)
	}
	if want := "GET /api/v1/nodes?continue=2&limit=500"; !slices.Contains(server.seen(), want) {
		t.Errorf("no request %s in %v", want, server.seen())
	}

	server = newAPIServer(t, fullAPIs(), documents)
	server.pageSize = 1
	server.status["/api/v1/nodes (later page)"] = http.StatusInternalServerError
	server.message = "the list is too old"
	got = read(t, server.config())

	want := []discover.Unread{{Resource: "nodes", Reason: "the list is too old"}}
	if count(got, "Node") != 0 || !slices.Equal(got.Unread, want) {
		t.Errorf("%d Nodes, Unread %v: a list that fails on a later page gives nothing and says so", count(got, "Node"), got.Unread)
	}
}

func TestRead_Failures(t *testing.T) {
	refused := func(t *testing.T, config *rest.Config, parts ...string) {
		t.Helper()
		_, err := cluster.Read(context.Background(), config)
		if err == nil {
			t.Fatal("no error")
		}
		for _, part := range parts {
			if !strings.Contains(err.Error(), part) {
				t.Errorf("error %q lacks %q", err, part)
			}
		}
	}

	t.Run("not reachable", func(t *testing.T) {
		server := httptest.NewServer(http.NotFoundHandler())
		server.Close()
		refused(t, &rest.Config{Host: server.URL}, "asking "+server.URL+" for its version: ")
	})
	t.Run("the version is refused", func(t *testing.T) {
		server := newAPIServer(t, fullAPIs(), documents)
		server.status["/version"] = http.StatusForbidden
		config := server.config()
		refused(t, config, "asking "+config.Host+" for its version: ")
	})
	t.Run("a password in the server's URL", func(t *testing.T) {
		server := httptest.NewServer(http.NotFoundHandler())
		server.Close()
		host := strings.Replace(server.URL, "://", "://someone:hunter2@", 1)
		_, err := cluster.Read(context.Background(), &rest.Config{Host: host})
		if err == nil || !strings.Contains(err.Error(), "for its version: ") {
			t.Fatalf("err = %v", err)
		}
		if strings.Contains(err.Error(), "hunter2") {
			t.Errorf("the error carries the password: %q", err)
		}
	})
	t.Run("the address without the login in it", func(t *testing.T) {
		server := httptest.NewServer(http.NotFoundHandler())
		server.Close()
		host := strings.Replace(server.URL, "://", "://someone:hunter2@", 1) + "/clusters/team@prod"
		_, err := cluster.Read(context.Background(), &rest.Config{Host: host})
		want := "asking " + server.URL + "/clusters/team@prod for its version: "
		if err == nil || !strings.HasPrefix(err.Error(), want) {
			t.Fatalf("err = %v, want it to start %q", err, want)
		}
		if strings.Contains(err.Error(), "someone") {
			t.Errorf("the error carries the login: %q", err)
		}
	})
	// A server written without a scheme is asked over http, unless the config has TLS settings.
	for scheme, tls := range map[string]rest.TLSClientConfig{"http": {}, "https": {Insecure: true}} {
		t.Run("an address without a scheme, asked over "+scheme, func(t *testing.T) {
			server := httptest.NewServer(http.NotFoundHandler())
			server.Close()
			host := strings.TrimPrefix(server.URL, "http://")
			refused(t, &rest.Config{Host: host, TLSClientConfig: tls}, "asking "+scheme+"://"+host+" for its version: ")
		})
	}
	t.Run("the address without its query and fragment", func(t *testing.T) {
		server := httptest.NewServer(http.NotFoundHandler())
		server.Close()
		_, err := cluster.Read(context.Background(), &rest.Config{Host: server.URL + "/p?token=hunter2#hunter3"})
		want := "asking " + server.URL + "/p for its version: "
		if err == nil || !strings.HasPrefix(err.Error(), want) {
			t.Fatalf("err = %v, want it to start %q", err, want)
		}
		if strings.Contains(err.Error(), "hunter") {
			t.Errorf("the error carries the query or the fragment: %q", err)
		}
	})
	// client-go reads a kubeconfig's server as a request URI: a fragment after a path becomes
	// part of the path.
	t.Run("a fragment in a kubeconfig's server", func(t *testing.T) {
		server := httptest.NewServer(http.NotFoundHandler())
		server.Close()
		path := filepath.Join(t.TempDir(), "kubeconfig")
		text := "apiVersion: v1\nkind: Config\ncurrent-context: x\ncontexts: [{name: x, context: {cluster: c}}]\n" +
			"clusters: [{name: c, cluster: {server: \"" + server.URL + "/p#hunter3\"}}]\n"
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		config, err := clientcmd.BuildConfigFromFlags("", path)
		if err != nil {
			t.Fatal(err)
		}
		_, err = cluster.Read(context.Background(), config)
		want := "asking " + server.URL + "/p for its version: "
		if err == nil || !strings.HasPrefix(err.Error(), want) {
			t.Fatalf("err = %v, want it to start %q", err, want)
		}
	})
	t.Run("discovery without an answer keeps the login", func(t *testing.T) {
		server := newAPIServer(t, fullAPIs(), documents)
		server.drop["/apis"] = true
		config := server.config()
		want := "reading which APIs the server at " + config.Host + " serves: "
		config.Host = strings.Replace(config.Host, "://", "://someone:hunter2@", 1) + "?token=hunter3#hunter4"
		_, err := cluster.Read(context.Background(), config)
		if err == nil || !strings.HasPrefix(err.Error(), want) {
			t.Fatalf("err = %v, want it to start %q", err, want)
		}
		for _, secret := range []string{"someone", "hunter"} {
			if strings.Contains(err.Error(), secret) {
				t.Errorf("the error carries %q: %q", secret, err)
			}
		}
	})
	t.Run("an address that is none", func(t *testing.T) {
		_, err := cluster.Read(context.Background(), &rest.Config{Host: "someone:hunter2@127.0.0.1:1/path"})
		if err == nil || !strings.Contains(err.Error(), "server address") {
			t.Fatalf("err = %v, want the server address named", err)
		}
		if strings.Contains(err.Error(), "hunter2") {
			t.Errorf("the error carries the password: %q", err)
		}
	})
	for name, path := range map[string]string{
		"login refused at discovery": "/apis",
		"login refused at a group":   "/apis/monitoring.coreos.com/v1",
		"login refused at a list":    "/api/v1/nodes",
	} {
		t.Run(name, func(t *testing.T) {
			server := newAPIServer(t, fullAPIs(), documents)
			server.status[path] = http.StatusUnauthorized
			refused(t, server.config(), "the server refused the login: ")
		})
	}
	t.Run("discovery fails as a whole", func(t *testing.T) {
		server := newAPIServer(t, fullAPIs(), documents)
		server.status["/apis"] = http.StatusInternalServerError
		config := server.config()
		refused(t, config, "reading which APIs the server at "+config.Host+" serves: ")
	})
	t.Run("a cancelled read", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if _, err := cluster.Read(ctx, newAPIServer(t, fullAPIs(), documents).config()); err == nil {
			t.Fatal("no error")
		}
	})
	t.Run("one kind gives no answer", func(t *testing.T) {
		server := newAPIServer(t, fullAPIs(), documents)
		server.hang["/api/v1/nodes"] = true
		config := server.config()
		config.Timeout = 500 * time.Millisecond
		got := read(t, config)

		want := []discover.Unread{{Resource: "nodes", Reason: "no answer within 0.5 s"}}
		if !slices.Equal(got.Unread, want) || count(got, "StorageClass") != 1 {
			t.Errorf("Unread = %v, want %v and the other kinds read", got.Unread, want)
		}
		if config.Timeout != 500*time.Millisecond {
			t.Errorf("Read changed the caller's config: %v", config.Timeout)
		}
	})
}
