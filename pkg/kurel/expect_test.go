package kurel

// The expected results of the two reference packages (go-kure/launcher#2080), shown on two Helm
// renders and on mutated renders. expect_checker_test.go holds the checker.

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	cnpgv1 "github.com/cloudnative-pg/cloudnative-pg/api/v1"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"
	"sigs.k8s.io/yaml"

	"github.com/go-kure/launcher/pkg/oam"
)

const referenceDir = "testdata/reference"

func loadReference(t *testing.T, name string) (referenceExpectation, []referenceObject) {
	t.Helper()
	var want referenceExpectation
	data, err := os.ReadFile(filepath.Join(referenceDir, name, "expect.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if err := yaml.UnmarshalStrict(data, &want); err != nil {
		t.Fatalf("%s: decode expect.yaml: %v", name, err)
	}
	manifests, err := os.ReadFile(filepath.Join(referenceDir, name, "helm.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	return want, decodeReference(t, manifests)
}

// The notes chart gives its database pods the labels its Service and NetworkPolicy select on. The
// Helm renders differ from the expectation by exactly this; a kurel build must give no difference.
const (
	helmSelectsDatabase = `services.0.selects: want ["app"], got ["app","db"]`
	helmBlocksDatabase  = `network.db.5432: want [{"anyone":true,"namespace":null,"pods":null}], got []`
)

var referenceCases = map[string][]string{
	"hello-web-dev":  nil,
	"hello-web-prod": nil,
	"notes-dev":      {helmSelectsDatabase},
	"notes-prod":     {helmBlocksDatabase, helmSelectsDatabase},
}

func TestReferenceExpectations(t *testing.T) {
	for name, baseline := range referenceCases {
		t.Run(name, func(t *testing.T) {
			want, objects := loadReference(t, name)
			if got := compareReference(t, want, objects); !slices.Equal(got, baseline) {
				t.Errorf("differences:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(baseline, "\n"))
			}
		})
	}
}

// onlyObject returns the one object of a type in the set.
func onlyObject[T any](t *testing.T, objects []referenceObject) T {
	t.Helper()
	var found []T
	for _, object := range objects {
		if value, ok := object.value.(T); ok {
			found = append(found, value)
		}
	}
	if len(found) != 1 {
		t.Fatalf("set holds %d objects of type %T, want 1", len(found), *new(T))
	}
	return found[0]
}

func dropEnv(t *testing.T, objects []referenceObject, name string) {
	t.Helper()
	container := &onlyObject[*appsv1.Deployment](t, objects).Spec.Template.Spec.Containers[0]
	before := len(container.Env)
	container.Env = slices.DeleteFunc(container.Env, func(env corev1.EnvVar) bool { return env.Name == name })
	if len(container.Env) != before-1 {
		t.Fatalf("no env %s to drop", name)
	}
}

func TestReferenceMutations(t *testing.T) {
	mutations := []struct {
		name   string
		in     string
		mutate func(*testing.T, []referenceObject) []referenceObject
		want   []string
	}{
		{
			name: "wrong port", in: "hello-web-prod",
			mutate: func(t *testing.T, objects []referenceObject) []referenceObject {
				*onlyObject[*gatewayv1.HTTPRoute](t, objects).Spec.Rules[0].BackendRefs[0].Port = 9090
				return objects
			},
			want: []string{`routes.0.backends: want ["app:8080"], got ["no service port 9090"]`},
		},
		{
			name: "a UDP Service port behind the route", in: "hello-web-prod",
			mutate: func(t *testing.T, objects []referenceObject) []referenceObject {
				onlyObject[*corev1.Service](t, objects).Spec.Ports[0].Protocol = corev1.ProtocolUDP
				return objects
			},
			want: []string{
				`routes.0.backends: want ["app:8080"], got ["no pod behind port 8080"]`,
				`services.0.ports.8080: want 8080, got 0`,
			},
		},
		{
			name: "a backend with no weight", in: "hello-web-prod",
			mutate: func(t *testing.T, objects []referenceObject) []referenceObject {
				weight := int32(0)
				onlyObject[*gatewayv1.HTTPRoute](t, objects).Spec.Rules[0].BackendRefs[0].Weight = &weight
				return objects
			},
			want: []string{`routes.0.backends: want ["app:8080"], got ["app:8080","backend with weight 0"]`},
		},
		{
			name: "a named target port the pod declares for UDP only", in: "hello-web-prod",
			mutate: func(t *testing.T, objects []referenceObject) []referenceObject {
				port := &onlyObject[*appsv1.Deployment](t, objects).Spec.Template.Spec.Containers[0].Ports[0]
				port.Protocol = corev1.ProtocolUDP
				onlyObject[*corev1.Service](t, objects).Spec.Ports[0].TargetPort = intstr.FromString(port.Name)
				return objects
			},
			// The policy names the port too, and a rule for TCP does not admit to it either.
			want: []string{
				`network.app.8080: want [{"namespace":{"kubernetes.io/metadata.name":"gateway-system"},"pods":{"app.kubernetes.io/name":"envoy"}}], got []`,
				`routes.0.backends: want ["app:8080"], got ["no pod behind port 8080"]`,
				`services.0.ports.8080: want 8080, got 0`,
			},
		},
		{
			// Kubernetes resolves a port name in the running containers and the sidecars only.
			name: "a named target port only a one-shot init container declares for TCP", in: "hello-web-prod",
			mutate: func(t *testing.T, objects []referenceObject) []referenceObject {
				spec := &onlyObject[*appsv1.Deployment](t, objects).Spec.Template.Spec
				port := &spec.Containers[0].Ports[0]
				spec.InitContainers = []corev1.Container{{Name: "setup", Image: "setup:1", Ports: []corev1.ContainerPort{
					{Name: port.Name, ContainerPort: port.ContainerPort},
				}}}
				port.Protocol = corev1.ProtocolUDP
				onlyObject[*corev1.Service](t, objects).Spec.Ports[0].TargetPort = intstr.FromString(port.Name)
				return objects
			},
			want: []string{
				`network.app.8080: want [{"namespace":{"kubernetes.io/metadata.name":"gateway-system"},"pods":{"app.kubernetes.io/name":"envoy"}}], got []`,
				`routes.0.backends: want ["app:8080"], got ["no pod behind port 8080"]`,
				`services.0.ports.8080: want 8080, got 0`,
				`workloads.app.images: want ["ghcr.io/example/hello:1.4.0"], got ["ghcr.io/example/hello:1.4.0","init:setup:1"]`,
			},
		},
		{
			// CNPG bootstraps with initdb where no method is set, so only the Secret is gone.
			name: "an empty bootstrap", in: "notes-prod",
			mutate: func(t *testing.T, objects []referenceObject) []referenceObject {
				onlyObject[*cnpgv1.Cluster](t, objects).Spec.Bootstrap = &cnpgv1.BootstrapConfiguration{}
				return objects
			},
			want: []string{`workloads.db.secrets: want ["notes-db"], got nothing`},
		},
		{
			// A monolithic import keeps the databases and owners of its source.
			name: "a monolithic import", in: "notes-prod",
			mutate: func(t *testing.T, objects []referenceObject) []referenceObject {
				onlyObject[*cnpgv1.Cluster](t, objects).Spec.Bootstrap.InitDB.Import =
					&cnpgv1.Import{Type: cnpgv1.MonolithSnapshotType}
				return objects
			},
			want: []string{
				`workloads.db.database: want "app", got nothing`,
				`workloads.db.owner: want "app", got nothing`,
			},
		},
		{
			name: "another database", in: "notes-prod",
			mutate: func(t *testing.T, objects []referenceObject) []referenceObject {
				onlyObject[*cnpgv1.Cluster](t, objects).Spec.Bootstrap.InitDB.Database = "other"
				return objects
			},
			want: []string{
				`workloads.db.database: want "app", got "other"`,
				`workloads.db.owner: want "app", got "other"`,
			},
		},
		{
			name: "another owner of the database", in: "notes-prod",
			mutate: func(t *testing.T, objects []referenceObject) []referenceObject {
				onlyObject[*cnpgv1.Cluster](t, objects).Spec.Bootstrap.InitDB.Owner = "other"
				return objects
			},
			want: []string{`workloads.db.owner: want "app", got "other"`},
		},
		{
			name: "missing env name", in: "notes-prod",
			mutate: func(t *testing.T, objects []referenceObject) []referenceObject {
				dropEnv(t, objects, "DATABASE_NAME")
				return objects
			},
			want: []string{`workloads.app.env.DATABASE_NAME: want "app", got nothing`},
		},
		{
			name: "service selecting no pod", in: "hello-web-dev",
			mutate: func(t *testing.T, objects []referenceObject) []referenceObject {
				onlyObject[*corev1.Service](t, objects).Spec.Selector = map[string]string{"app": "nobody"}
				return objects
			},
			want: []string{
				`routes.0.backends: want ["app:8080"], got ["no pod behind port 8080"]`,
				`services.0.ports.8080: want 8080, got 0`,
				`services.0.selects: want ["app"], got nothing`,
			},
		},
		{
			name: "policy blocking the metrics collector", in: "notes-prod",
			mutate: func(t *testing.T, objects []referenceObject) []referenceObject {
				policy := onlyObject[*networkingv1.NetworkPolicy](t, objects)
				policy.Spec.Ingress = policy.Spec.Ingress[:1]
				return objects
			},
			want: []string{`network.app.8080: want [{"namespace":{"kubernetes.io/metadata.name":"gateway-system"},"pods":{"app.kubernetes.io/name":"envoy"}},{"namespace":{"kubernetes.io/metadata.name":"monitoring"},"pods":{"app.kubernetes.io/name":"vmagent"}}], got [{"namespace":{"kubernetes.io/metadata.name":"gateway-system"},"pods":{"app.kubernetes.io/name":"envoy"}}]`},
		},
		{
			name: "missing Secret read", in: "notes-prod",
			mutate: func(t *testing.T, objects []referenceObject) []referenceObject {
				dropEnv(t, objects, "SESSION_SECRET")
				return objects
			},
			want: []string{
				`workloads.app.env.SESSION_SECRET: want "secret notes-app/sessionKey", got nothing`,
				`workloads.app.secrets: want ["notes-app","notes-db"], got ["notes-db"]`,
			},
		},
		{
			name: "rule open to anyone", in: "notes-prod",
			mutate: func(t *testing.T, objects []referenceObject) []referenceObject {
				policy := onlyObject[*networkingv1.NetworkPolicy](t, objects)
				policy.Spec.Ingress = append(policy.Spec.Ingress, networkingv1.NetworkPolicyIngressRule{
					Ports: policy.Spec.Ingress[0].Ports,
				})
				return objects
			},
			want: []string{`network.app.8080: want [{"namespace":{"kubernetes.io/metadata.name":"gateway-system"},"pods":{"app.kubernetes.io/name":"envoy"}},{"namespace":{"kubernetes.io/metadata.name":"monitoring"},"pods":{"app.kubernetes.io/name":"vmagent"}}], got [{"anyone":true,"namespace":null,"pods":null}]`},
		},
		{
			name: "claim for one node", in: "notes-prod",
			mutate: func(t *testing.T, objects []referenceObject) []referenceObject {
				claim := onlyObject[*corev1.PersistentVolumeClaim](t, objects)
				claim.Spec.AccessModes = []corev1.PersistentVolumeAccessMode{corev1.ReadWriteOnce}
				return objects
			},
			want: []string{`workloads.app.mounts./var/lib/notes: want "claim ReadWriteMany cephfs 100Gi", got "claim ReadWriteOnce cephfs 100Gi"`},
		},
		{
			name: "a Certificate in the set", in: "hello-web-dev",
			mutate: func(_ *testing.T, objects []referenceObject) []referenceObject {
				return append(objects, referenceObject{kind: "Certificate"})
			},
			want: []string{`objects.Certificate: want nothing, got 1`},
		},
		{
			name: "an egress policy", in: "hello-web-prod",
			mutate: func(t *testing.T, objects []referenceObject) []referenceObject {
				policy := onlyObject[*networkingv1.NetworkPolicy](t, objects)
				policy.Spec.PolicyTypes = append(policy.Spec.PolicyTypes, networkingv1.PolicyTypeEgress)
				return objects
			},
			want: []string{`network.egress: want nothing, got {}`},
		},
		{
			name: "a path that is not a prefix", in: "hello-web-dev",
			mutate: func(t *testing.T, objects []referenceObject) []referenceObject {
				exact := networkingv1.PathTypeExact
				onlyObject[*networkingv1.Ingress](t, objects).Spec.Rules[0].HTTP.Paths[0].PathType = &exact
				return objects
			},
			want: []string{`routes.0.backends: want ["app:8080"], got ["app:8080","match that is not a path prefix"]`},
		},
		{
			name: "TLS with no Secret to write", in: "hello-web-dev",
			mutate: func(t *testing.T, objects []referenceObject) []referenceObject {
				onlyObject[*networkingv1.Ingress](t, objects).Spec.TLS[0].SecretName = ""
				return objects
			},
			want: []string{`routes.0.tlsHosts: want ["hello.dev.example.internal"], got ["hello.dev.example.internal","entry with no secretName"]`},
		},
		{
			name: "every namespace beside the same namespace", in: "notes-prod",
			mutate: func(t *testing.T, objects []referenceObject) []referenceObject {
				policy := onlyObject[*networkingv1.NetworkPolicy](t, objects)
				pods := &metav1.LabelSelector{MatchLabels: map[string]string{"app": "x"}}
				policy.Spec.Ingress[0].From = append(policy.Spec.Ingress[0].From,
					networkingv1.NetworkPolicyPeer{NamespaceSelector: &metav1.LabelSelector{}, PodSelector: pods},
					networkingv1.NetworkPolicyPeer{PodSelector: pods})
				return objects
			},
			want: []string{`network.app.8080: want [{"namespace":{"kubernetes.io/metadata.name":"gateway-system"},"pods":{"app.kubernetes.io/name":"envoy"}},{"namespace":{"kubernetes.io/metadata.name":"monitoring"},"pods":{"app.kubernetes.io/name":"vmagent"}}], got [{"namespace":null,"pods":{"app":"x"}},{"namespace":{"kubernetes.io/metadata.name":"gateway-system"},"pods":{"app.kubernetes.io/name":"envoy"}},{"namespace":{"kubernetes.io/metadata.name":"monitoring"},"pods":{"app.kubernetes.io/name":"vmagent"}},{"namespace":{},"pods":{"app":"x"}}]`},
		},
		{
			name: "scrape with no port name", in: "notes-prod",
			mutate: func(t *testing.T, objects []referenceObject) []referenceObject {
				onlyObject[*corev1.Service](t, objects).Spec.Ports[0].Name = ""
				endpoint := &onlyObject[*referenceVMServiceScrape](t, objects).Spec.Endpoints[0]
				nowhere := intstr.FromString("nowhere")
				endpoint.Port, endpoint.TargetPort = "", &nowhere
				return objects
			},
			want: []string{
				`scrapes.0.port: want 8080, got 0`,
				`scrapes.0.workload: want "app", got "endpoint with no port name"`,
			},
		},
	}
	for _, mutation := range mutations {
		t.Run(mutation.name, func(t *testing.T) {
			want, objects := loadReference(t, mutation.in)
			expected := slices.Concat(referenceCases[mutation.in], mutation.want)
			slices.Sort(expected)
			got := compareReference(t, want, mutation.mutate(t, objects))
			slices.Sort(got)
			if !slices.Equal(got, expected) {
				t.Errorf("differences:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(expected, "\n"))
			}
		})
	}
}

// TestReferenceRefusals builds each refusal case, and holds the text its refusal has to carry against
// both the error of Build and the hand-written report.
func TestReferenceRefusals(t *testing.T) {
	var refusals []struct {
		Name           string   `json:"name"`
		Package        string   `json:"package"`
		Profile        string   `json:"profile"`
		ProfileWithout string   `json:"profileWithout,omitempty"`
		Values         string   `json:"values,omitempty"`
		Set            []string `json:"set,omitempty"`
		Error          []string `json:"error"`
	}
	data, err := os.ReadFile(filepath.Join(referenceDir, "refusals.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if err := yaml.UnmarshalStrict(data, &refusals); err != nil {
		t.Fatalf("decode refusals.yaml: %v", err)
	}
	if len(refusals) != 3 {
		t.Fatalf("refusals.yaml holds %d cases, want 3", len(refusals))
	}
	examples := filepath.Join("..", "..", "docs", "kurel", "examples")
	for _, refusal := range refusals {
		t.Run(refusal.Name, func(t *testing.T) {
			report, err := os.ReadFile(filepath.Join(examples, refusal.Package, "build-report.txt"))
			if err != nil {
				t.Fatal(err)
			}
			flat := strings.Join(strings.Fields(string(report)), " ")
			if len(refusal.Error) == 0 {
				t.Fatal("the case names nothing the refusal has to hold")
			}
			for _, set := range refusal.Set {
				if !strings.Contains(flat, "--set "+set) {
					t.Errorf("the report runs no build with --set %s", set)
				}
			}
			read := func(name string) []byte {
				data, err := os.ReadFile(filepath.Join(examples, name))
				if err != nil {
					t.Fatal(err)
				}
				return data
			}
			pkg, err := Load(context.Background(), os.DirFS(filepath.Join(examples, refusal.Package, "kurel")))
			if err != nil {
				t.Fatal(err)
			}
			var document map[string]any
			if err := yaml.Unmarshal(read(refusal.Profile), &document); err != nil {
				t.Fatal(err)
			}
			if section := refusal.ProfileWithout; section != "" {
				spec, _ := document["spec"].(map[string]any)
				if _, present := spec[section]; !present {
					t.Fatalf("%s has no spec.%s to leave out", refusal.Profile, section)
				}
				delete(spec, section)
			}
			data, err := yaml.Marshal(document)
			if err != nil {
				t.Fatal(err)
			}
			profile, err := oam.ParseClusterProfile(data)
			if err != nil {
				t.Fatal(err)
			}
			in := BuildInput{
				Package: pkg, Name: refusal.Package, Namespace: refusal.Package,
				Values:  Values{Set: refusal.Set},
				Profile: ProfileSource{Name: filepath.Base(refusal.Profile), Profile: profile},
			}
			if refusal.Values != "" {
				in.Values.Files = []ValuesFile{{Name: filepath.Base(refusal.Values), Data: read(refusal.Values)}}
			}
			_, err = Build(context.Background(), in)
			if err == nil {
				t.Fatal("Build did not refuse")
			}
			t.Log(err)
			for _, part := range refusal.Error {
				if !strings.Contains(err.Error(), part) {
					t.Errorf("Build gave %v, want a refusal holding %q", err, part)
				}
				if !strings.Contains(flat, part) {
					t.Errorf("the report carries no %q", part)
				}
			}
		})
	}
}
