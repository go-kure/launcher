package oam

import (
	"slices"
	"strings"
	"testing"

	"github.com/go-kure/kure/pkg/stack"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// Every reference by which an object of the application namespace reads a
// ConfigMap or Secret, and the ones that name something else.
func TestNamespaceReads(t *testing.T) {
	t.Parallel()
	named := func(name string) map[string]any { return map[string]any{"name": name} }
	list := func(items ...map[string]any) []any {
		out := make([]any, len(items))
		for i, item := range items {
			out[i] = item
		}
		return out
	}
	configMap := func(name string) map[string]any {
		return map[string]any{"group": "", "kind": "ConfigMap", "name": name}
	}
	gateway := schema.GroupKind{Group: "gateway.networking.k8s.io", Kind: "Gateway"}
	cases := []struct {
		name string
		gk   schema.GroupKind
		spec map[string]any
		want []contentRef
	}{
		{"volume credentials", schema.GroupKind{Group: "apps", Kind: "Deployment"},
			map[string]any{"template": map[string]any{"spec": map[string]any{"volumes": list(
				map[string]any{"csi": map[string]any{"nodePublishSecretRef": named("csi")}},
				map[string]any{"azureFile": map[string]any{"secretName": "azure"}},
				map[string]any{"rbd": map[string]any{"secretRef": named("rbd")}},
			)}}},
			[]contentRef{{"Secret", "csi"}, {"Secret", "azure"}, {"Secret", "rbd"}}},
		{"gateway", gateway,
			map[string]any{
				"listeners": list(map[string]any{"tls": map[string]any{"certificateRefs": list(
					named("listener"),
					map[string]any{"group": "other.example", "kind": "Secret", "name": "foreign"},
					map[string]any{"namespace": "elsewhere", "name": "far"},
				)}}),
				"tls": map[string]any{
					"backend": map[string]any{"clientCertificateRef": named("client")},
					"frontend": map[string]any{
						"default": map[string]any{"validation": map[string]any{"caCertificateRefs": list(configMap("ca"))}},
						"perPort": list(map[string]any{"tls": map[string]any{"validation": map[string]any{
							"caCertificateRefs": list(configMap("port-ca"))}}}),
					},
				},
			},
			[]contentRef{{"Secret", "listener"}, {"Secret", "client"}, {"ConfigMap", "ca"}, {"ConfigMap", "port-ca"}}},
		{"backend tls policy", schema.GroupKind{Group: "gateway.networking.k8s.io", Kind: "BackendTLSPolicy"},
			map[string]any{"validation": map[string]any{"caCertificateRefs": list(configMap("backend-ca"))}},
			[]contentRef{{"ConfigMap", "backend-ca"}}},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			got := namespaceReads(tt.gk, map[string]any{"spec": tt.spec}, "default")
			if !slices.Equal(got, tt.want) {
				t.Fatalf("got %v, want %v", got, tt.want)
			}
		})
	}
	// A ServiceAccount has its lists at the top of the object, and no component
	// writes `secrets`.
	t.Run("service account", func(t *testing.T) {
		got := namespaceReads(schema.GroupKind{Kind: "ServiceAccount"}, map[string]any{
			"imagePullSecrets": list(named("pull")), "secrets": list(named("token"))}, "default")
		want := []contentRef{{"Secret", "pull"}, {"Secret", "token"}}
		if !slices.Equal(got, want) {
			t.Fatalf("got %v, want %v", got, want)
		}
	})
}

// sensitivePod is a config whose pod reads a Secret and whose render repeats a
// sensitive value.
type sensitivePod struct{}

func (sensitivePod) Generate(*stack.Application) ([]*client.Object, error) {
	var obj client.Object = &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "v1", "kind": "Pod", "metadata": map[string]any{"name": "chosen-pod"},
		"spec": map[string]any{"containers": []any{map[string]any{
			"envFrom": []any{map[string]any{"secretRef": map[string]any{"name": "chosen-creds"}}},
		}}},
	}}
	return []*client.Object{&obj}, nil
}

func (sensitivePod) owningComponent() string { return "front" }

func (p sensitivePod) sensitiveRenderer() SensitiveRenderer { return p }

func (sensitivePod) RenderWithoutSensitiveValues() ([]client.Object, bool) { return nil, true }

// A refusal about a render with sensitive values names neither the object read
// nor who makes it: a value can have chosen it.
func TestCheckMovedInputReaders_Sensitive(t *testing.T) {
	t.Parallel()
	cluster := &stack.Cluster{Node: &stack.Node{Bundle: &stack.Bundle{
		Applications: []*stack.Application{stack.NewApplication("front", "default", sensitivePod{})},
	}}}
	moved := []movedInput{{component: "producer", reader: "source", input: contentRef{"Secret", "chosen-creds"}}}
	err := checkMovedInputReaders(cluster, moved, "default", "flux")
	if err == nil || !strings.Contains(err.Error(), `component "front", rendered with sensitive values`) {
		t.Fatalf("err = %v, want the refusal naming the reading component", err)
	}
	for _, withheld := range []string{"chosen", "producer", "source"} {
		if strings.Contains(err.Error(), withheld) {
			t.Errorf("the refusal repeats %q: %v", withheld, err)
		}
	}
}
