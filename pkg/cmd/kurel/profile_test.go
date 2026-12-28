package kurel

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
)

// discoverAnswers is a small cluster: a version, two served groups, one
// StorageClass, one IngressClass and one Node.
var discoverAnswers = map[string]string{
	"/version": `{"gitVersion": "v1.35.2"}`,
	"/api":     `{"kind": "APIVersions", "versions": ["v1"]}`,
	"/apis": `{"kind": "APIGroupList", "apiVersion": "v1", "groups": [
		{"name": "storage.k8s.io", "versions": [{"groupVersion": "storage.k8s.io/v1", "version": "v1"}]},
		{"name": "networking.k8s.io", "versions": [{"groupVersion": "networking.k8s.io/v1", "version": "v1"}]}]}`,
	"/api/v1": `{"kind": "APIResourceList", "groupVersion": "v1", "resources": [{"name": "nodes", "kind": "Node"}]}`,
	"/apis/storage.k8s.io/v1": `{"kind": "APIResourceList", "groupVersion": "storage.k8s.io/v1",
		"resources": [{"name": "storageclasses", "kind": "StorageClass"}]}`,
	"/apis/networking.k8s.io/v1": `{"kind": "APIResourceList", "groupVersion": "networking.k8s.io/v1",
		"resources": [{"name": "ingressclasses", "kind": "IngressClass"}]}`,
	"/apis/storage.k8s.io/v1/storageclasses": `{"apiVersion": "storage.k8s.io/v1", "kind": "StorageClassList",
		"items": [{"metadata": {"name": "standard"}}]}`,
	"/apis/networking.k8s.io/v1/ingressclasses": `{"apiVersion": "networking.k8s.io/v1", "kind": "IngressClassList",
		"items": [{"metadata": {"name": "public"}, "spec": {"controller": "k8s.io/ingress-nginx"}}]}`,
	"/api/v1/nodes": `{"apiVersion": "v1", "kind": "NodeList", "items": [{"metadata": {"name": "node-a"}}]}`,
}

// discoverServer is a fake API server, and the text of a kubeconfig with a
// context for it and a context that reaches nothing.
func discoverServer(t *testing.T) string {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("kurel sent %s %s", r.Method, r.URL)
		}
		answer, ok := discoverAnswers[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, answer)
	}))
	t.Cleanup(server.Close)
	gone := httptest.NewServer(http.NotFoundHandler())
	gone.Close()
	return `apiVersion: v1
kind: Config
current-context: here
clusters:
- {name: here, cluster: {server: "` + server.URL + `"}}
- {name: gone, cluster: {server: "` + gone.URL + `"}}
contexts:
- {name: here, context: {cluster: here, user: me}}
- {name: gone, context: {cluster: gone, user: me}}
users:
- {name: me, user: {}}
`
}

// kubeconfigIs points KUBECONFIG at a file of the test's own, so that no test
// reads the kubeconfig of whoever runs it, and hides the pod a test may run in.
func kubeconfigIs(t *testing.T, path string) {
	t.Helper()
	t.Setenv("KUBECONFIG", path)
	t.Setenv("KUBERNETES_SERVICE_HOST", "")
}

func TestProfileDiscover(t *testing.T) {
	config := writeFiles(t, map[string]string{"config": discoverServer(t)})
	config = filepath.Join(config, "config")
	kubeconfigIs(t, config)

	stdout, stderr, err := run(t, "profile", "discover", "--name", "prod")
	if err != nil {
		t.Fatalf("profile discover: %v\n%s", err, stderr)
	}
	if stderr != "" {
		t.Errorf("stderr = %q, want nothing", stderr)
	}
	profile, err := oam.ParseClusterProfile([]byte(stdout))
	if err != nil {
		t.Fatalf("stdout is no platform file: %v\n%s", err, stdout)
	}
	if profile.Metadata.Name != "prod" || profile.Spec.KubernetesVersion != "1.35" {
		t.Errorf("name %q, kubernetesVersion %q", profile.Metadata.Name, profile.Spec.KubernetesVersion)
	}
	// Finished by hand as the draft asks: the alias the package's class names.
	finished := strings.Replace(stdout, "- name: public\n", "- name: public\n      serves: [public]\n", 1)
	file := filepath.Join(t.TempDir(), "platform.yaml")
	if err := os.WriteFile(file, []byte(finished), 0o600); err != nil {
		t.Fatal(err)
	}
	example := filepath.Join("..", "..", "..", "examples", "hello-web")
	built, stderr, err := run(t, "build", filepath.Join(example, "kurel"),
		"--values", filepath.Join(example, "values", "prod.yaml"), "--profile", file)
	if err != nil {
		t.Fatalf("a build against the draft: %v\n%s\n%s", err, stderr, stdout)
	}
	if !strings.Contains(built, "ingressClassName: public") {
		t.Errorf("the build does not use the class of the cluster:\n%s", built)
	}

	// The flags choose the file and the context over what the environment says.
	kubeconfigIs(t, filepath.Join(t.TempDir(), "missing"))
	stdout, _, err = run(t, "profile", "discover", "--kubeconfig", config, "--context", "here")
	if err != nil || !strings.Contains(stdout, "name: discovered") {
		t.Errorf("--kubeconfig: %v\n%s", err, stdout)
	}
	stdout, _, err = run(t, "profile", "discover", "--kubeconfig", config, "--context", "gone")
	if err == nil || !strings.Contains(err.Error(), "for its version: ") || stdout != "" {
		t.Errorf("--context gone: err %v, stdout %q", err, stdout)
	}
}

// The client library's own text for a name used twice prints the whole list it
// stands in, tokens and passwords with it.
func TestProfileDiscoverKeepsCredentials(t *testing.T) {
	config := filepath.Join(writeFiles(t, map[string]string{"config": `apiVersion: v1
kind: Config
users:
  - name: twice
    user: {token: hunter2}
  - name: twice
    user: {token: hunter2}
`}), "config")
	kubeconfigIs(t, config)

	stdout, stderr, err := run(t, "profile", "discover")
	if err == nil || !strings.Contains(err.Error(), `duplicate name "twice"`) {
		t.Fatalf("err = %v, want the duplicate name", err)
	}
	if all := stdout + stderr + err.Error(); strings.Contains(all, "hunter2") {
		t.Errorf("a token of the kubeconfig is printed:\n%s", all)
	}
}

// A proxy URL with a login is quoted by the client library where it is wrong.
func TestProfileDiscoverKeepsProxyPasswords(t *testing.T) {
	for name, proxy := range map[string]string{
		"no URL":       "http://someone:hunter2@proxy.example:port",
		"wrong scheme": "ftp://someone:hunter2@proxy.example:21",
	} {
		// The cluster is the one of the current context, or of --context.
		for current, args := range map[string][]string{"two": nil, "one": {"--context", "two"}} {
			t.Run(name+", current context "+current, func(t *testing.T) {
				config := filepath.Join(writeFiles(t, map[string]string{"config": `apiVersion: v1
kind: Config
current-context: ` + current + `
contexts:
  - name: one
    context: {cluster: plain, user: one}
  - name: two
    context: {cluster: behind-proxy, user: one}
clusters:
  - name: plain
    cluster: {server: "http://127.0.0.1:1"}
  - name: behind-proxy
    cluster: {server: "http://127.0.0.1:1", proxy-url: "` + proxy + `"}
users:
  - name: one
    user: {token: hunter2}
`}), "config")
				kubeconfigIs(t, config)

				stdout, stderr, err := run(t, append([]string{"profile", "discover"}, args...)...)
				want := `loading the kubeconfig: the proxy-url of cluster "behind-proxy" is not an http, https or socks5 URL`
				if err == nil || err.Error() != want {
					t.Fatalf("err = %v, want %q", err, want)
				}
				for _, secret := range []string{"hunter2", "someone", "proxy.example"} {
					if all := stdout + stderr + err.Error(); strings.Contains(all, secret) {
						t.Errorf("%q of the kubeconfig is printed:\n%s", secret, all)
					}
				}
			})
		}
	}
}

func TestProfileDiscoverRefuses(t *testing.T) {
	config := filepath.Join(writeFiles(t, map[string]string{"config": discoverServer(t)}), "config")
	missing := filepath.Join(t.TempDir(), "missing")

	for name, test := range map[string]struct {
		env  string
		args []string
		want string
	}{
		"no kubeconfig":   {missing, nil, "no kubeconfig: set KUBECONFIG, give --kubeconfig, or write ~/.kube/config"},
		"unknown context": {config, []string{"--context", "nope"}, `loading the kubeconfig: `},
		"missing file":    {config, []string{"--kubeconfig", missing}, `loading the kubeconfig: `},
		"name":            {config, []string{"--name", "Not A Name"}, "cannot be the draft's metadata.name"},
		"argument":        {config, []string{"prod"}, "unknown command"},
	} {
		t.Run(name, func(t *testing.T) {
			kubeconfigIs(t, test.env)
			stdout, _, err := run(t, append([]string{"profile", "discover"}, test.args...)...)
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Errorf("err = %v, want %q", err, test.want)
			}
			if stdout != "" {
				t.Errorf("stdout = %q, want nothing", stdout)
			}
		})
	}
}
