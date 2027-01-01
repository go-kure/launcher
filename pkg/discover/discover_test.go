package discover_test

import (
	"context"
	"go/parser"
	"go/token"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/yaml"

	"github.com/go-kure/launcher/pkg/discover"
	"github.com/go-kure/launcher/pkg/kurel"
	"github.com/go-kure/launcher/pkg/oam"
)

// objects decodes YAML documents, one object each.
func objects(t *testing.T, documents string) []unstructured.Unstructured {
	t.Helper()
	var out []unstructured.Unstructured
	for _, doc := range strings.Split(documents, "\n---\n") {
		var object map[string]any
		if err := yaml.Unmarshal([]byte(doc), &object); err != nil {
			t.Fatalf("test object: %v\n%s", err, doc)
		}
		if object != nil {
			out = append(out, unstructured.Unstructured{Object: object})
		}
	}
	return out
}

// served is one group/version of API discovery.
func served(groupVersion string, kinds ...string) metav1.APIResourceList {
	list := metav1.APIResourceList{GroupVersion: groupVersion}
	for _, kind := range kinds {
		name := strings.ToLower(kind) + "s"
		list.APIResources = append(list.APIResources,
			metav1.APIResource{Name: name, Kind: kind},
			metav1.APIResource{Name: name + "/status", Kind: kind})
	}
	return list
}

const fullObjects = `
apiVersion: storage.k8s.io/v1
kind: StorageClass
metadata:
  name: standard
  annotations:
    storageclass.kubernetes.io/is-default-class: "true"
    kubectl.kubernetes.io/last-applied-configuration: '{"do-not-copy":true}'
provisioner: block.csi.example.com
parameters: {token: do-not-copy}
---
apiVersion: storage.k8s.io/v1
kind: StorageClass
metadata: {name: fast}
---
apiVersion: networking.k8s.io/v1
kind: IngressClass
metadata:
  name: nginx
  annotations: {ingressclass.kubernetes.io/is-default-class: "true"}
spec: {controller: k8s.io/ingress-nginx}
---
apiVersion: gateway.networking.k8s.io/v1
kind: Gateway
metadata: {name: public, namespace: infra}
spec:
  gatewayClassName: do-not-copy
  allowedListeners: {namespaces: {from: All}}
  listeners:
    - {name: http, port: 80, protocol: HTTP, hostname: "*.apps.example.com"}
    - {name: https, port: 443, protocol: HTTPS, hostname: app.example.com}
---
apiVersion: gateway.networking.k8s.io/v1
kind: Gateway
metadata: {name: database, namespace: infra}
spec:
  listeners:
    - {name: tcp, port: 5432, protocol: TCP}
---
apiVersion: cert-manager.io/v1
kind: ClusterIssuer
metadata: {name: letsencrypt}
spec:
  acme:
    privateKeySecretRef: {name: do-not-copy}
    solvers:
      - selector: {dnsZones: [example.com]}
        dns01: {}
      - selector: {dnsNames: ["*.apps.example.com"]}
        dns01: {}
---
apiVersion: external-secrets.io/v1
kind: ClusterSecretStore
metadata: {name: vault}
spec: {provider: {vault: {server: "https://do-not-copy.example.com"}}}
---
apiVersion: snapshot.storage.k8s.io/v1
kind: VolumeSnapshotClass
metadata:
  name: csi
  annotations: {snapshot.storage.kubernetes.io/is-default-class: "true"}
driver: block.csi.example.com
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
`

func fullCluster(t *testing.T) discover.Cluster {
	t.Helper()
	return discover.Cluster{
		Name:          "prod",
		ServerVersion: "v1.31.4+k3s1",
		APIs: []metav1.APIResourceList{
			served("v1", "Pod", "Secret"),
			served("apps/v1", "Deployment"),
			served("storage.k8s.io/v1", "StorageClass"),
			served("networking.k8s.io/v1", "IngressClass", "NetworkPolicy"),
			served("gateway.networking.k8s.io/v1", "Gateway", "HTTPRoute"),
			served("gateway.networking.k8s.io/v1beta1", "HTTPRoute"),
			served("cert-manager.io/v1", "Certificate", "ClusterIssuer"),
			served("external-secrets.io/v1", "ClusterSecretStore", "ExternalSecret"),
			served("snapshot.storage.k8s.io/v1", "VolumeSnapshotClass"),
			served("monitoring.coreos.com/v1", "ServiceMonitor", "PodMonitor"),
		},
		Objects: objects(t, fullObjects),
	}
}

// draft builds a draft and reads it back as a platform file.
func draft(t *testing.T, cluster discover.Cluster) (*discover.Draft, *oam.ClusterProfile, string) {
	t.Helper()
	d, err := discover.FromCluster(cluster)
	if err != nil {
		t.Fatalf("FromCluster: %v", err)
	}
	text, err := d.YAML()
	if err != nil {
		t.Fatalf("YAML: %v", err)
	}
	profile, err := oam.ParseClusterProfile(text)
	if err != nil {
		t.Fatalf("the draft is no platform file: %v\n%s", err, text)
	}
	checkSwitchOn(t, string(text))
	return d, profile, string(text)
}

func noteHas(notes []discover.Note, kind discover.NoteKind, parts ...string) bool {
	return slices.ContainsFunc(notes, func(n discover.Note) bool {
		line := n.Field + " " + n.Object + " " + n.Text
		return n.Kind == kind && !slices.ContainsFunc(parts, func(p string) bool { return !strings.Contains(line, p) })
	})
}

func TestFromCluster_FullCluster(t *testing.T) {
	d, profile, text := draft(t, fullCluster(t))

	want := oam.ClusterProfileSpec{
		KubernetesVersion: "1.31",
		APIs: []string{
			"gateway.networking.k8s.io/v1beta1/HTTPRoute",
			"monitoring.coreos.com/v1/PodMonitor",
			"monitoring.coreos.com/v1/ServiceMonitor",
		},
		Classes: []oam.ClusterClass{
			{Name: "fast", Type: "storage.k8s.io/v1/StorageClass"},
			{Name: "standard", Type: "storage.k8s.io/v1/StorageClass", Default: true, Driver: "block.csi.example.com"},
			{
				Name: "public", Type: "gateway.networking.k8s.io/v1/Gateway", Namespace: "infra", TLS: "gateway",
				Hostnames: []string{"*.apps.example.com", "app.example.com"},
			},
			{Name: "nginx", Type: "networking.k8s.io/v1/IngressClass", Default: true, Controller: oam.IngressControllerNginx},
			{Name: "letsencrypt", Type: "cert-manager.io/v1/ClusterIssuer", Default: true, Zones: []string{"apps.example.com", "example.com"}},
			{Name: "vault", Type: "external-secrets.io/v1/ClusterSecretStore", Default: true},
			{Name: "csi", Type: "snapshot.storage.k8s.io/v1/VolumeSnapshotClass", Default: true, Driver: "block.csi.example.com"},
		},
	}
	if !reflect.DeepEqual(profile.Spec, want) {
		t.Errorf("spec:\n got %#v\nwant %#v", profile.Spec, want)
	}
	if !reflect.DeepEqual(d.Profile.Spec, want) {
		t.Errorf("Draft.Profile.Spec:\n got %#v\nwant %#v", d.Profile.Spec, want)
	}
	if profile.Metadata.Name != "prod" {
		t.Errorf("name = %q", profile.Metadata.Name)
	}
	if strings.Contains(text, "do-not-copy") {
		t.Errorf("the draft holds a field it does not read:\n%s", text)
	}
	for _, check := range [][]string{
		{"trafficFrom", "infra/public"},
		{"listenerSet", "infra/public"},
		{"zones", "letsencrypt"},
		{"facts.region"},
		{"facts.baseDomain"},
		{"networkPolicies"},
		{"reloader", "tools/reloader"},
	} {
		if !noteHas(d.Notes, discover.NoteGuess, check...) {
			t.Errorf("no guess about %q in %#v", check, d.Notes)
		}
	}
	if !noteHas(d.Notes, discover.NoteSkipped, "infra/database") {
		t.Errorf("no note about the Gateway with no HTTP listener: %#v", d.Notes)
	}
	for _, note := range d.Notes {
		for _, line := range strings.Split(note.Text, "\n") {
			if !strings.Contains(unwrap(text), line) {
				t.Errorf("the text lacks the note line %q:\n%s", line, text)
			}
		}
	}
	for _, line := range []string{
		"\n  #networkPolicies: unenforced\n",
		"\n    #- networking.k8s.io/v1/NetworkPolicy\n",
		"## guess: found, check",
		"#serves: [fast, bulk, local, shared]",
		"#serves: [public, internal]",
		"#trafficFrom: [{namespace: infra}]",
		"#clusterName: prod-eu-1",
		"#environment: production",
		"#region: eu-west",
		"#baseDomain: example.com",
		"#provider: hetzner",
	} {
		if !strings.Contains(text, line) {
			t.Errorf("the draft lacks %q:\n%s", line, text)
		}
	}
	if n := strings.Count(text, "found, check"); n != 1 {
		t.Errorf("\"found, check\" %d times", n)
	}
	golden, err := os.ReadFile(filepath.Join("testdata", "full-cluster.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if text != string(golden) {
		t.Errorf("draft differs from testdata/full-cluster.yaml:\n%s", text)
	}

	pkg, err := kurel.LoadDocuments(context.Background(), [][]byte{[]byte(`apiVersion: launcher.gokure.dev/v1alpha1
kind: Package
metadata: {name: draft.example.org, version: v1.0.0}
spec:
  components:
    - id: web
      type: webservice@v1
      properties: {image: 'nginx:1.27', port: 8080}
      traits:
        - type: pvc@v1
          properties: {name: data, size: 1Gi, mountPath: /data}
`)})
	if err != nil {
		t.Fatalf("loading the package: %v", err)
	}
	built, err := kurel.Build(context.Background(), kurel.BuildInput{
		Package: pkg, Name: "app", Profile: kurel.ProfileSource{Name: "draft", Profile: profile},
	})
	if err != nil {
		t.Fatalf("a package does not build against the draft: %v", err)
	}
	if !strings.Contains(string(built.YAML), "storageClassName: standard") {
		t.Errorf("the default StorageClass is not used:\n%s", built.YAML)
	}
}

func TestFromCluster_NoAddOns(t *testing.T) {
	d, profile, text := draft(t, discover.Cluster{
		ServerVersion: "v1.30.1-eks-1234",
		APIs:          []metav1.APIResourceList{served("v1", "Pod"), served("storage.k8s.io/v1", "StorageClass")},
		Objects: objects(t, `
apiVersion: storage.k8s.io/v1
kind: StorageClass
metadata: {name: standard}
`),
	})
	if profile.Metadata.Name != "discovered" {
		t.Errorf("name = %q", profile.Metadata.Name)
	}
	if profile.Spec.KubernetesVersion != "1.30" || profile.Spec.APIs != nil || len(profile.Spec.Classes) != 1 || profile.Spec.Classes[0].Default {
		t.Errorf("spec = %#v", profile.Spec)
	}
	for _, n := range d.Notes {
		if n.Kind == discover.NoteUnread {
			t.Errorf("unexpected unread note %#v", n)
		}
	}
	if !strings.Contains(text, "\n  #facts:\n") {
		t.Errorf("no commented facts:\n%s", text)
	}

	// Nothing at all is still a platform file, with the version left out.
	d, profile, _ = draft(t, discover.Cluster{ServerVersion: "not-a-version"})
	if profile.Spec.KubernetesVersion != "" || !noteHas(d.Notes, discover.NoteSkipped, "spec.kubernetesVersion") {
		t.Errorf("spec = %#v notes = %#v", profile.Spec, d.Notes)
	}
}

// What a draft leaves off, a solver it cannot read a limit from and what it
// guesses are said where a person reads them.
func TestFromCluster_Notes(t *testing.T) {
	d, profile, text := draft(t, discover.Cluster{
		APIs: []metav1.APIResourceList{served("gateway.networking.k8s.io/v1beta1", "Gateway")},
		Objects: objects(t, `
apiVersion: cert-manager.io/v1
kind: ClusterIssuer
metadata: {name: authorized}
spec: {acme: {server: "https://acme.example.com/directory"}}
---
apiVersion: cert-manager.io/v1
kind: ClusterIssuer
metadata: {name: self}
spec: {selfSigned: {}}
---
apiVersion: cert-manager.io/v1
kind: ClusterIssuer
metadata: {name: labelled}
spec:
  acme:
    solvers:
      - selector: {matchLabels: {use: dns, team: a}}
      - selector: {matchLabels: {env: prod}}
      - selector: {matchLabels: {env: prod}}
---
apiVersion: cert-manager.io/v1
kind: ClusterIssuer
metadata: {name: left-out}
spec:
  acme:
    solvers:
      - selector: {dnsZones: [example.org], dnsNames: [app.example.com], matchLabels: {team: b}}
`)})

	if len(profile.Spec.Classes) != 3 {
		t.Fatalf("classes = %#v", profile.Spec.Classes)
	}
	for _, want := range [][]string{
		{string(discover.NoteGuess), "authorized", "no solver: it serves only names authorized beforehand"},
		{string(discover.NoteGuess), "labelled", "which zones do not show: env=prod; team=a, use=dns"},
		{string(discover.NoteSkipped), "left-out", "which zones do not show: team=b"},
		{string(discover.NoteGuess), "spec.policy", "Host access is off", "allowHostPathVolumes"},
		{string(discover.NoteSkipped), "served only as v1beta1", "its objects are not read"},
	} {
		if !noteHas(d.Notes, discover.NoteKind(want[0]), want[1:]...) {
			t.Errorf("no %s note with %q: %#v", want[0], want[1:], d.Notes)
		}
	}
	if noteHas(d.Notes, discover.NoteGuess, "self", "no solver") {
		t.Errorf("an issuer that is not ACME has no solver to miss: %#v", d.Notes)
	}
	if !strings.Contains(unwrap(text), "Host access is off") {
		t.Errorf("the draft:\n%s", text)
	}
}

func TestFromCluster_Unread(t *testing.T) {
	d, profile, text := draft(t, discover.Cluster{
		Unread: []discover.Unread{
			{Group: "gateway.networking.k8s.io", Resource: "gateways", Reason: "forbidden"},
			{Resource: "nodes", Reason: "forbidden"},
		},
	})
	if profile.Spec.Classes != nil {
		t.Errorf("classes = %#v", profile.Spec.Classes)
	}
	for _, what := range []string{"gateway.networking.k8s.io/gateways", "nodes"} {
		if !noteHas(d.Notes, discover.NoteUnread, what, "forbidden") || !strings.Contains(text, what) {
			t.Errorf("%s is not named: %#v\n%s", what, d.Notes, text)
		}
	}
}

// An error text of a cluster client may have several lines. It is one line of
// the note, and the draft is still written.
func TestFromCluster_ReasonOfSeveralLines(t *testing.T) {
	d, profile, _ := draft(t, discover.Cluster{
		Unread: []discover.Unread{{Resource: "nodes", Reason: "denied:\r\nspec:\n  classes: []"}},
	})
	if profile.Spec.Classes != nil || !noteHas(d.Notes, discover.NoteUnread, "(denied: spec:   classes: [])") {
		t.Errorf("classes = %#v notes = %#v", profile.Spec.Classes, d.Notes)
	}
}

// Values a cluster can hold that YAML reads as something else, or that look
// wrong, are written as they are: the draft stays a platform file.
func TestFromCluster_OddValues(t *testing.T) {
	d, profile, _ := draft(t, discover.Cluster{Objects: objects(t, `
apiVersion: storage.k8s.io/v1
kind: StorageClass
metadata: {name: "null"}
---
apiVersion: storage.k8s.io/v1
kind: StorageClass
metadata: {name: "true"}
---
apiVersion: storage.k8s.io/v1
kind: StorageClass
metadata: {name: "2026-01-01"}
---
apiVersion: gateway.networking.k8s.io/v1
kind: Gateway
metadata: {name: web, namespace: "123"}
spec: {listeners: [{protocol: HTTP, hostname: "null"}]}
---
apiVersion: gateway.networking.k8s.io/v1
kind: Gateway
metadata: {name: web, namespace: "on"}
spec: {listeners: [{protocol: HTTP, hostname: "true"}]}
---
apiVersion: cert-manager.io/v1
kind: ClusterIssuer
metadata: {name: "1e3"}
spec: {acme: {solvers: [{selector: {dnsNames: ["123", "on"]}}]}}
---
apiVersion: v1
kind: Node
metadata: {name: node1, labels: {topology.kubernetes.io/region: "null"}}
`)})
	got := map[string]bool{}
	for _, c := range profile.Spec.Classes {
		got[c.Namespace+"/"+c.Name] = true
	}
	want := map[string]bool{"/null": true, "/true": true, "/2026-01-01": true, "123/web": true, "on/web": true, "/1e3": true}
	if !maps.Equal(got, want) {
		t.Errorf("classes = %#v, want %#v", got, want)
	}
	if !reflect.DeepEqual(profile.Spec.Classes, d.Profile.Spec.Classes) || !reflect.DeepEqual(profile.Spec.Facts, d.Profile.Spec.Facts) {
		t.Errorf("the text says %#v %#v, the profile %#v %#v",
			profile.Spec.Classes, profile.Spec.Facts, d.Profile.Spec.Classes, d.Profile.Spec.Facts)
	}
}

// The beta annotation marks a default StorageClass as the stable one does.
func TestFromCluster_BetaDefaultAnnotation(t *testing.T) {
	const beta = `
apiVersion: storage.k8s.io/v1
kind: StorageClass
metadata: {name: old, annotations: {storageclass.beta.kubernetes.io/is-default-class: "true"}}
`
	const stable = `
---
apiVersion: storage.k8s.io/v1
kind: StorageClass
metadata: {name: new, annotations: {storageclass.kubernetes.io/is-default-class: "true"}}
`
	_, profile, _ := draft(t, discover.Cluster{Objects: objects(t, beta)})
	if len(profile.Spec.Classes) != 1 || !profile.Spec.Classes[0].Default {
		t.Errorf("the beta annotation alone: %#v", profile.Spec.Classes)
	}
	d, profile, text := draft(t, discover.Cluster{Objects: objects(t, beta+stable)})
	for _, c := range profile.Spec.Classes {
		if c.Default {
			t.Errorf("%s is the default", c.Name)
		}
	}
	// The note about the two stands at the classes, not at the top.
	if !noteHas(d.Notes, discover.NoteGuess, "StorageClass", "default") || !strings.Contains(unwrap(text), "new, old): no default is written, state one\n  classes:\n") {
		t.Errorf("notes = %#v\n%s", d.Notes, text)
	}
}

// An exact name of a solver is written as a zone, which is wider: the note says
// which names those are.
func TestFromCluster_ExactNamesOfAnIssuer(t *testing.T) {
	d, profile, _ := draft(t, discover.Cluster{Objects: objects(t, `
apiVersion: cert-manager.io/v1
kind: ClusterIssuer
metadata: {name: le}
spec:
  acme:
    solvers:
      - selector: {dnsZones: [example.org], dnsNames: [App.example.org, app.example.com]}
      - selector: {dnsNames: [mail.example.com]}
`)})
	// Written in lower case, which names the same host; the note quotes the issuer.
	if len(profile.Spec.Classes) != 1 || !slices.Equal(profile.Spec.Classes[0].Zones, []string{"app.example.org", "mail.example.com"}) {
		t.Errorf("classes = %#v", profile.Spec.Classes)
	}
	if !noteHas(d.Notes, discover.NoteGuess, "one name only: App.example.org, mail.example.com:") {
		t.Errorf("notes = %#v", d.Notes)
	}
}

// cert-manager needs a solver's selectors to match together, and compares a zone
// as it is written.
func TestFromCluster_ZonesOfASolver(t *testing.T) {
	d, profile, _ := draft(t, discover.Cluster{Objects: objects(t, `
apiVersion: cert-manager.io/v1
kind: ClusterIssuer
metadata: {name: literal}
spec: {acme: {solvers: [{selector: {dnsZones: ["*.example.org"]}}]}}
---
apiVersion: cert-manager.io/v1
kind: ClusterIssuer
metadata: {name: nothing}
spec: {acme: {solvers: [{selector: {dnsZones: [example.org], dnsNames: [app.example.com, badexample.org]}}]}}
---
apiVersion: cert-manager.io/v1
kind: ClusterIssuer
metadata: {name: plain}
spec: {acme: {solvers: [{selector: {dnsZones: [example.org]}}]}}
`)})
	if len(profile.Spec.Classes) != 1 || profile.Spec.Classes[0].Name != "plain" {
		t.Fatalf("classes = %#v", profile.Spec.Classes)
	}
	// The one class that is written is the only issuer a draft can offer. A zone
	// with a "*" meets no name, here as in cert-manager, so its issuer gets none.
	if !profile.Spec.Classes[0].Default || !noteHas(d.Notes, discover.NoteSkipped, "ClusterIssuer nothing") ||
		!noteHas(d.Notes, discover.NoteSkipped, "ClusterIssuer literal", `"*.example.org"`) {
		t.Errorf("classes = %#v, notes = %#v", profile.Spec.Classes, d.Notes)
	}
}

// go-kure/launcher#2131: a host name or zone of the cluster that a platform file
// does not take is left out and noted, and a class that had some and keeps none
// is not written, as a class with none would take every name.
func TestFromCluster_NamesThePlatformFileRefuses(t *testing.T) {
	d, profile, text := draft(t, discover.Cluster{Objects: objects(t, `
apiVersion: gateway.networking.k8s.io/v1
kind: Gateway
metadata: {name: some, namespace: gateway-system}
spec:
  listeners:
    - {protocol: HTTP, hostname: 10.0.0.1}
    - {protocol: HTTPS, hostname: "*.Example.com"}
---
apiVersion: gateway.networking.k8s.io/v1
kind: Gateway
metadata: {name: none, namespace: gateway-system}
spec: {listeners: [{protocol: HTTP, hostname: 10.0.0.2}]}
---
apiVersion: cert-manager.io/v1
kind: ClusterIssuer
metadata: {name: le}
spec: {acme: {solvers: [{selector: {dnsZones: ["example.com.", "Example.com", "b_c.example.com"]}}]}}
`)})
	got := map[string][]string{}
	for _, c := range profile.Spec.Classes {
		got[c.Name] = slices.Concat(c.Hostnames, c.Zones)
	}
	// The issuer's list lacks names, so it is suggested and not stated.
	want := map[string][]string{"some": {"*.example.com"}, "le": nil}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("classes = %#v, want %#v", got, want)
	}
	for _, line := range []string{"Without them the class takes every name", "#zones: [example.com]", "#baseDomain: example.com"} {
		if !strings.Contains(unwrap(text), line) {
			t.Errorf("the draft lacks %q:\n%s", line, text)
		}
	}
	for _, parts := range [][]string{
		{"gateway-system/some", `"10.0.0.1"`},
		{"gateway-system/none", `"10.0.0.2"`},
		{"gateway-system/none", "no class is written"},
		{"ClusterIssuer le", `"example.com."`},
		{"ClusterIssuer le", `"b_c.example.com"`},
	} {
		if !noteHas(d.Notes, discover.NoteSkipped, parts...) {
			t.Errorf("no skipped note holds %q: %#v", parts, d.Notes)
		}
	}
}

// The suffix that two listener names share can be an IP address, which is no
// base domain.
func TestFromCluster_BaseDomainThePlatformFileRefuses(t *testing.T) {
	d, profile, _ := draft(t, discover.Cluster{Objects: objects(t, `
apiVersion: gateway.networking.k8s.io/v1
kind: Gateway
metadata: {name: some, namespace: gateway-system}
spec:
  listeners:
    - {protocol: HTTP, hostname: a.10.0.0.1}
    - {protocol: HTTPS, hostname: b.10.0.0.1}
`)})
	if profile.Spec.Facts != nil {
		t.Errorf("facts = %#v, want none", profile.Spec.Facts)
	}
	if !noteHas(d.Notes, discover.NoteSkipped, "facts.baseDomain", `"10.0.0.1"`) {
		t.Errorf("no skipped note names the base domain: %#v", d.Notes)
	}
}

// A solver whose two lists share no name adds nothing, a wildcard dnsNames entry
// counts where it lies in a zone, and the note names the labels a solver asks for.
func TestFromCluster_SolversOfAnIssuer(t *testing.T) {
	d, profile, _ := draft(t, discover.Cluster{Objects: objects(t, `
apiVersion: cert-manager.io/v1
kind: ClusterIssuer
metadata: {name: le}
spec:
  acme:
    solvers:
      - selector: {dnsZones: [example.org], dnsNames: [app.example.com]}
      - selector: {dnsZones: [example.org], dnsNames: ["*.apps.example.org"]}
        dns01: {}
      - selector: {dnsZones: [example.net], matchLabels: {use: dns, team: a}}
`)})
	if len(profile.Spec.Classes) != 1 || !slices.Equal(profile.Spec.Classes[0].Zones, []string{"apps.example.org", "example.net"}) {
		t.Errorf("classes = %#v", profile.Spec.Classes)
	}
	if !noteHas(d.Notes, discover.NoteGuess, "which zones do not show: team=a, use=dns") {
		t.Errorf("notes = %#v", d.Notes)
	}
}

// Only a list is opened: an object with a field named items is not one.
func TestFromCluster_AnObjectWithItems(t *testing.T) {
	d, _, _ := draft(t, discover.Cluster{Objects: objects(t, `
apiVersion: example.com/v1
kind: Menu
metadata: {name: a}
items: [{kind: Secret}]
---
apiVersion: example.com/v1
kind: AccessList
metadata: {name: b}
items: [{kind: Secret}]
---
apiVersion: other.example.com/v1
kind: List
metadata: {name: c}
items: [{kind: Secret}]
---
apiVersion: third.example.com/v1
kind: List
metadata: {name: d}
items: {kind: Secret}
`)})
	if !noteHas(d.Notes, discover.NoteSkipped, "Menu") || !noteHas(d.Notes, discover.NoteSkipped, "AccessList") ||
		!noteHas(d.Notes, discover.NoteSkipped, "other.example.com/v1 List") ||
		!noteHas(d.Notes, discover.NoteSkipped, "third.example.com/v1 List") {
		t.Errorf("notes = %#v", d.Notes)
	}
}

// A driver a platform file cannot hold is left out with a note.
func TestFromCluster_DriverThePlatformFileRefuses(t *testing.T) {
	d, profile, _ := draft(t, discover.Cluster{Objects: objects(t, `
apiVersion: storage.k8s.io/v1
kind: StorageClass
metadata: {name: odd}
provisioner: "not a name"
---
apiVersion: snapshot.storage.k8s.io/v1
kind: VolumeSnapshotClass
metadata: {name: snaps}
driver: "also\nnot"
---
apiVersion: snapshot.storage.k8s.io/v1
kind: VolumeSnapshotClass
metadata: {name: blank}
driver: ""
`)})
	if !noteHas(d.Notes, discover.NoteSkipped, "driver", "blank", "empty") {
		t.Errorf("no note about the driver of blank: %#v", d.Notes)
	}
	for i, c := range profile.Spec.Classes {
		if c.Driver != "" {
			t.Errorf("classes[%d].driver = %q, want none", i, c.Driver)
		}
	}
	for _, name := range []string{"odd", "snaps"} {
		if !noteHas(d.Notes, discover.NoteSkipped, "driver", name, "not the name of a storage driver") {
			t.Errorf("no note about the driver of %s: %#v", name, d.Notes)
		}
	}
}

// What a draft does not use cannot refuse it, and what a YAML file cannot hold
// is taken out of an error text.
func TestFromCluster_WhatIsNotWritten(t *testing.T) {
	d, _, _ := draft(t, discover.Cluster{
		Objects: objects(t, "apiVersion: v1\nkind: Node\nmetadata: {name: a, namespace: \"x\\ny\"}"),
		Unread:  []discover.Unread{{Resource: "nodes", Reason: "bad\ufffe \uffff\xff end"}},
	})
	if !noteHas(d.Notes, discover.NoteUnread, "(bad   \ufffd end)") {
		t.Errorf("notes = %#v", d.Notes)
	}
}

// Discovery may name another group and version for a resource than its list.
func TestFromCluster_ResourceGroupAndVersion(t *testing.T) {
	list := served("example.com/v1", "Thing")
	list.APIResources[0].Group, list.APIResources[0].Version = "other.example.com", "v2"
	d, profile, _ := draft(t, discover.Cluster{APIs: []metav1.APIResourceList{list}})
	if !slices.Equal(profile.Spec.APIs, []string{"other.example.com/v2/Thing"}) {
		t.Errorf("apis = %#v", profile.Spec.APIs)
	}
	// A program that reads the notes meets the same warning as the text.
	if !noteHas(d.Notes, discover.NoteGuess, "found, check") {
		t.Errorf("notes = %#v", d.Notes)
	}
}

// A selector may select the Gateway's own namespace only.
func TestFromCluster_ListenersBySelector(t *testing.T) {
	d, _, _ := draft(t, discover.Cluster{Objects: objects(t, `
apiVersion: gateway.networking.k8s.io/v1
kind: Gateway
metadata: {name: web, namespace: infra}
spec: {listeners: [{protocol: HTTP}], allowedListeners: {namespaces: {from: Selector}}}
`)})
	if !noteHas(d.Notes, discover.NoteGuess, "may admit other namespaces") {
		t.Errorf("notes = %#v", d.Notes)
	}
}

func TestFromCluster_TwoDefaults(t *testing.T) {
	const class = `
apiVersion: %s
kind: %s
metadata:
  name: %s
  annotations: {%s: "true"}
`
	one := func(apiVersion, kind, name, annotation string) string {
		return strings.NewReplacer("apiVersion: %s", "apiVersion: "+apiVersion, "kind: %s", "kind: "+kind,
			"name: %s", "name: "+name, "{%s:", "{"+annotation+":").Replace(class)
	}
	sc, ic := "storageclass.kubernetes.io/is-default-class", "ingressclass.kubernetes.io/is-default-class"
	d, profile, _ := draft(t, discover.Cluster{Objects: objects(t, strings.Join([]string{
		one("storage.k8s.io/v1", "StorageClass", "a", sc),
		one("storage.k8s.io/v1", "StorageClass", "b", sc),
		one("networking.k8s.io/v1", "IngressClass", "c", ic),
		one("networking.k8s.io/v1", "IngressClass", "d", ic),
		"apiVersion: cert-manager.io/v1\nkind: ClusterIssuer\nmetadata: {name: e}",
		"apiVersion: cert-manager.io/v1\nkind: ClusterIssuer\nmetadata: {name: f}",
	}, "\n---\n"))})
	for _, c := range profile.Spec.Classes {
		if c.Default {
			t.Errorf("%s is the default", c.Name)
		}
	}
	for _, kind := range []string{"StorageClass", "IngressClass"} {
		if !noteHas(d.Notes, discover.NoteGuess, kind, "default") {
			t.Errorf("no note about two default %s: %#v", kind, d.Notes)
		}
	}
}

func TestFromCluster_Secret(t *testing.T) {
	secret := "apiVersion: v1\nkind: Secret\nmetadata: {name: hidden-name, namespace: hidden-ns}\ndata: {password: aGlkZGVuLXZhbHVl}"
	inList := "apiVersion: v1\nkind: List\nitems:\n  - {apiVersion: v1, kind: List, items: [{apiVersion: v1, kind: Secret, metadata: {name: hidden-name}, data: {password: aGlkZGVuLXZhbHVl}}]}"
	secretList := "apiVersion: v1\nkind: SecretList\nitems: [{metadata: {name: hidden-name}, data: {password: aGlkZGVuLXZhbHVl}}]"
	// An earlier object that is refused for itself must not decide the message.
	nameless := "apiVersion: v1\nkind: Node\nmetadata: {}\n---\n" + secret
	for name, input := range map[string]string{"alone": secret, "in a List": inList, "SecretList": secretList, "after a refused object": nameless} {
		_, err := discover.FromCluster(discover.Cluster{Objects: objects(t, input)})
		if err == nil || !strings.Contains(err.Error(), "Secret") {
			t.Fatalf("%s: err = %v", name, err)
		}
		if strings.Contains(err.Error(), "hidden") || strings.Contains(err.Error(), "aGlkZGVu") {
			t.Errorf("%s: the error names something of the Secret: %v", name, err)
		}
	}
	for _, r := range discover.Resources() {
		if strings.EqualFold(r.Kind, "Secret") || r.Resource == "secrets" {
			t.Errorf("Resources asks for Secrets: %#v", r)
		}
	}

	// A kind the draft does not read is left out, with its values.
	d, _, text := draft(t, discover.Cluster{Objects: objects(t, `
apiVersion: v1
kind: List
items:
  - {apiVersion: v1, kind: ConfigMap, metadata: {name: settings}, data: {password: aGlkZGVuLXZhbHVl}}
  - {apiVersion: storage.k8s.io/v1, kind: StorageClass, metadata: {name: standard}}
`)})
	if strings.Contains(text, "aGlkZGVu") {
		t.Errorf("the draft holds the value:\n%s", text)
	}
	if len(d.Profile.Spec.Classes) != 1 || !noteHas(d.Notes, discover.NoteSkipped, "ConfigMap") {
		t.Errorf("classes = %#v notes = %#v", d.Profile.Spec.Classes, d.Notes)
	}
}

func TestFromCluster_SameBytesAnyOrder(t *testing.T) {
	cluster := fullCluster(t)
	cluster.Unread = []discover.Unread{{Resource: "a", Reason: "x"}, {Resource: "b", Reason: "y"}}
	_, _, want := draft(t, cluster)

	slices.Reverse(cluster.Objects)
	slices.Reverse(cluster.APIs)
	slices.Reverse(cluster.Unread)
	for i := range cluster.APIs {
		slices.Reverse(cluster.APIs[i].APIResources)
	}
	_, _, got := draft(t, cluster)
	if got != want {
		t.Errorf("another order gives other bytes:\n%s\n---\n%s", got, want)
	}
}

func TestFromCluster_Refused(t *testing.T) {
	storage := "apiVersion: storage.k8s.io/v1\nkind: StorageClass\nmetadata: {name: a}"
	for name, c := range map[string]struct {
		cluster discover.Cluster
		want    string
	}{
		"no kind":               {discover.Cluster{Objects: objects(t, "apiVersion: v1\nmetadata: {name: a}")}, "kind"},
		"no name":               {discover.Cluster{Objects: objects(t, "apiVersion: v1\nkind: Node\nmetadata: {}")}, "name"},
		"newline in a name":     {discover.Cluster{Objects: objects(t, "apiVersion: v1\nkind: Node\nmetadata: {name: \"a\\nb\"}")}, "control character"},
		"newline in a resource": {discover.Cluster{Unread: []discover.Unread{{Resource: "a\nspec:", Reason: "x"}}}, "control character"},
		"newline in a kind":     {discover.Cluster{APIs: []metav1.APIResourceList{served("example.com/v1", "A\nB")}}, "control character"},
		"kind with a slash":     {discover.Cluster{APIs: []metav1.APIResourceList{served("example.com/v1", "A/B")}}, "example.com/v1"},
		"twice":                 {discover.Cluster{Objects: objects(t, storage+"\n---\n"+storage)}, "twice"},
		"wrong type": {discover.Cluster{Objects: objects(t,
			"apiVersion: networking.k8s.io/v1\nkind: IngressClass\nmetadata: {name: a}\nspec: {controller: 5}")}, "IngressClass"},
		"gateway without namespace": {discover.Cluster{Objects: objects(t,
			"apiVersion: gateway.networking.k8s.io/v1\nkind: Gateway\nmetadata: {name: a}")}, "namespace"},
		"items that are no list": {discover.Cluster{Objects: objects(t, "apiVersion: v1\nkind: List\nitems: {a: b}")}, "not a list"},
		"typed list":             {discover.Cluster{Objects: objects(t, "apiVersion: v1\nkind: NodeList\nitems: [{metadata: {name: a}}]")}, "NodeList"},
		"bad profile name":       {discover.Cluster{Name: "admin@Cluster"}, "cannot be the draft's metadata.name"},
	} {
		_, err := discover.FromCluster(c.cluster)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: err = %v, want %q in it", name, err, c.want)
		}
	}
}

func TestFromCluster_WhatWritesNoClass(t *testing.T) {
	d, profile, _ := draft(t, discover.Cluster{
		APIs: []metav1.APIResourceList{served("external-secrets.io/v1beta1", "ClusterSecretStore")},
		Objects: objects(t, `
apiVersion: external-secrets.io/v1beta1
kind: ClusterSecretStore
metadata: {name: old}
---
apiVersion: gateway.networking.k8s.io/v1
kind: Gateway
metadata: {name: empty, namespace: infra}
`),
	})
	if profile.Spec.Classes != nil {
		t.Errorf("classes = %#v", profile.Spec.Classes)
	}
	if !noteHas(d.Notes, discover.NoteSkipped, "external-secrets.io/v1beta1", "ClusterSecretStore") {
		t.Errorf("notes = %#v", d.Notes)
	}
	if !noteHas(d.Notes, discover.NoteSkipped, "infra/empty") {
		t.Errorf("notes = %#v", d.Notes)
	}
	if want := []string{"external-secrets.io/v1beta1/ClusterSecretStore"}; !slices.Equal(profile.Spec.APIs, want) {
		t.Errorf("apis = %q", profile.Spec.APIs)
	}
}

// A field outside Resources is not read: nonsense in one goes unnoticed.
func TestFromCluster_ReadsOnlyListedFields(t *testing.T) {
	draft(t, discover.Cluster{Objects: objects(t, `
apiVersion: networking.k8s.io/v1
kind: IngressClass
metadata: {name: a, generation: "not a number"}
spec: {controller: example.com/x, parameters: 5}
`)})

	r := discover.Resources()
	r[0].Fields[0] = "changed"
	if discover.Resources()[0].Fields[0] == "changed" {
		t.Error("the caller can change what is read")
	}
}

func TestNoClientIsImported(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	barred := []string{
		"k8s.io/client-go/rest", "k8s.io/client-go/discovery", "k8s.io/client-go/dynamic",
		"k8s.io/client-go/kubernetes", "sigs.k8s.io/controller-runtime/pkg/client",
	}
	checked := 0
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		parsed, err := parser.ParseFile(token.NewFileSet(), file, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}
		checked++
		for _, spec := range parsed.Imports {
			path, err := strconv.Unquote(spec.Path.Value)
			if err != nil {
				t.Fatal(err)
			}
			// The scheme is a list of kinds, not a client.
			if path == "k8s.io/client-go/kubernetes/scheme" {
				continue
			}
			for _, b := range barred {
				if path == b || strings.HasPrefix(path, b+"/") {
					t.Errorf("%s imports %s", file, path)
				}
			}
		}
	}
	if checked == 0 {
		t.Fatal("no file checked")
	}
}
