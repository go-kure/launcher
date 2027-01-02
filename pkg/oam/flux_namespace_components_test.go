package oam

import (
	"slices"
	"strings"
	"testing"

	"github.com/go-kure/kure/pkg/stack"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/go-kure/launcher/pkg/errors"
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

// fluxReader is a Flux object that reads the Secret "read".
type fluxReader struct{ sensitivePod }

func (fluxReader) SetFluxNamespace(string) {}

func (fluxReader) FluxNamespaceReads() (configMaps, secrets []string) { return nil, []string{"read"} }

// unfinished is an ExternalSecret that cannot be generated before its traits.
type unfinished struct {
	sensitivePod
	secret string
}

func (unfinished) Generate(*stack.Application) ([]*client.Object, error) {
	return nil, errors.New("not finished")
}

func (u unfinished) MadeObject(string) (kind, name string, ok bool) { return "Secret", u.secret, true }

// objectKind is a handler of the component type typ, whose one object is a kind.
type objectKind struct {
	ComponentHandler
	typ  string
	kind schema.GroupKind
}

func (k objectKind) CanHandle(t string) bool { return t == k.typ }

func (k objectKind) ComponentObject() (schema.GroupKind, ObjectScope) {
	return k.kind, ObjectScopeNamespaced
}

// An ExternalSecret is generated to ask where it goes only where the Flux
// namespace held its Secret's name before any component moved there.
func TestFluxNamespaceComponents_ExternalSecretNotGenerated(t *testing.T) {
	t.Parallel()
	entry := func(name, typ string, config stack.ApplicationConfig) componentEntry {
		return componentEntry{component: Component{Name: name, Type: typ}, app: stack.NewApplication(name, "default", config)}
	}
	reader := entry("read", "flux", fluxReader{})
	cases := []struct {
		name    string
		entries []componentEntry
		moved   int
	}{
		{"a Secret no Flux object reads", []componentEntry{reader, entry("es", "es", unfinished{secret: "unread"})}, 0},
		{"a name another component takes during the build",
			[]componentEntry{reader, entry("read", "secret", sensitivePod{}), entry("es", "es", unfinished{secret: "read"})}, 1},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			tr := NewTransformer(nil, nil)
			tr.RegisterComponent("secret", objectKind{typ: "secret", kind: schema.GroupKind{Kind: "Secret"}})
			tr.RegisterComponent("es", objectKind{typ: "es", kind: schema.GroupKind{Group: externalSecretsGroup, Kind: "ExternalSecret"}})
			moved, err := tr.fluxNamespaceComponents(tt.entries, NewNameAllocator(), "default", "flux")
			if err != nil || len(moved) != tt.moved {
				t.Fatalf("moved %v, err %v; want %d moved and no error", moved, err, tt.moved)
			}
		})
	}
}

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

// callersRenderer is the renderer of a caller's own handler; used says whether a
// sensitive value took part.
type callersRenderer struct{ used bool }

func (c callersRenderer) RenderWithoutSensitiveValues() ([]client.Object, bool) { return nil, c.used }

// callersExternalSecret is a caller's own ExternalSecret config.
type callersExternalSecret struct{ spec map[string]any }

func (c callersExternalSecret) Generate(*stack.Application) ([]*client.Object, error) {
	var obj client.Object = &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "external-secrets.io/v1", "kind": "ExternalSecret",
		"metadata": map[string]any{"name": "es"}, "spec": c.spec,
	}}
	return []*client.Object{&obj}, nil
}

// owningExternalSecret makes the Secret it writes, as one under Owner does.
type owningExternalSecret struct{ callersExternalSecret }

func (owningExternalSecret) MadeObject(string) (kind, name string, ok bool) {
	return "Secret", "chosen-creds", true
}

// chosenReader is a Flux object that reads the Secret "chosen-creds".
type chosenReader struct{ fluxReader }

func (chosenReader) FluxNamespaceReads() (configMaps, secrets []string) {
	return nil, []string{"chosen-creds"}
}

// plainPod is sensitivePod's pod, rendered with no sensitive value.
type plainPod struct{}

func (plainPod) Generate(app *stack.Application) ([]*client.Object, error) {
	return sensitivePod{}.Generate(app)
}

// A value can choose the store and the Secret of an ExternalSecret that renders
// sensitive values, so neither refusal of its move names them, its holder or its
// reader (go-kure/launcher#2131).
func TestFluxNamespaceComponents_SensitiveMoveRefused(t *testing.T) {
	t.Parallel()
	storeRef := map[string]any{"name": "chosen-store", "kind": "SecretStore"}
	owner := owningExternalSecret{callersExternalSecret{map[string]any{"secretStoreRef": storeRef}}}
	merging := callersExternalSecret{map[string]any{
		"secretStoreRef": storeRef,
		"target":         map[string]any{"name": "chosen-creds", "creationPolicy": "Merge"},
	}}
	entry := func(name, typ string, config stack.ApplicationConfig) componentEntry {
		return componentEntry{component: Component{Name: name, Type: typ}, app: stack.NewApplication(name, "default", config)}
	}
	withheld := `component "es", rendered with sensitive values, is read by a Flux object and cannot be built in Flux namespace "flux"; name in the Flux reference an object of another name, provided apart in that namespace`
	named := `its SecretStore "chosen-store" is component "chosen-store" of this document`
	cases := []struct {
		name   string
		config stack.ApplicationConfig
		// held says that the reader's component puts a Secret of that name into
		// the Flux namespace itself.
		held, used, member bool
		want               string
	}{
		{"makes the Secret", owner, false, true, false, withheld},
		{"merges into the reader's own Secret", merging, true, true, false, withheld},
		{"as a sibling group's member", owner, false, true, true, withheld},
		{"renders no sensitive value", owner, false, false, false, named},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			tr := NewTransformer(nil, nil)
			tr.RegisterComponent("es", objectKind{typ: "es", kind: schema.GroupKind{Group: externalSecretsGroup, Kind: "ExternalSecret"}})
			tr.RegisterComponent("store", objectKind{typ: "store", kind: schema.GroupKind{Group: externalSecretsGroup, Kind: "SecretStore"}})
			es := entry("es", "es", tt.config)
			es.sensitive = callersRenderer{tt.used}
			if tt.member {
				es = componentEntry{members: []componentEntry{es}}
			}
			names := NewNameAllocator()
			if tt.held {
				key := nameClaimKey{class: nameClassObject, objectIdentity: objectIdentity{kind: "Secret", namespace: "flux", name: "chosen-creds"}}
				if err := names.claimName(key, resolvedNameClaim{owner: nameOwner{component: "source", role: NameRoleObject, def: key.name}}); err != nil {
					t.Fatal(err)
				}
			}
			entries := []componentEntry{entry("source", "flux", chosenReader{}), entry("chosen-store", "store", plainPod{}), es}
			_, err := tr.fluxNamespaceComponents(entries, names, "default", "flux")
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("err = %v, want %q", err, tt.want)
			}
			if tt.used && err.Error() != tt.want {
				t.Fatalf("err = %v, want only %q", err, tt.want)
			}
		})
	}
}

// Where the reader's own component holds the name in the Flux namespace, only an
// ExternalSecret that merges into the Secret moves for that reader. A caller's
// handler can report an object for one that neither merges nor makes a Secret.
func TestFluxNamespaceComponents_OwnHolderNotMerged(t *testing.T) {
	t.Parallel()
	entry := func(name, typ string, config stack.ApplicationConfig) componentEntry {
		return componentEntry{component: Component{Name: name, Type: typ}, app: stack.NewApplication(name, "default", config)}
	}
	cases := []struct {
		name   string
		target map[string]any
		moved  int
	}{
		{"merges", map[string]any{"creationPolicy": "CreateOrMerge"}, 1},
		{"makes nothing", map[string]any{"creationPolicy": "None"}, 0},
		{"makes a manifest", map[string]any{"manifest": map[string]any{"apiVersion": "v1", "kind": "ConfigMap"}}, 0},
		{"merges into a manifest", map[string]any{"creationPolicy": "Merge", "manifest": map[string]any{"apiVersion": "v1", "kind": "ConfigMap"}}, 0},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			tr := NewTransformer(nil, nil)
			tr.RegisterComponent("es", objectKind{typ: "es", kind: schema.GroupKind{Group: externalSecretsGroup, Kind: "ExternalSecret"}})
			names := NewNameAllocator()
			key := nameClaimKey{class: nameClassObject, objectIdentity: objectIdentity{kind: "Secret", namespace: "flux", name: "chosen-creds"}}
			if err := names.claimName(key, resolvedNameClaim{owner: nameOwner{component: "source", role: NameRoleObject, def: key.name}}); err != nil {
				t.Fatal(err)
			}
			es := entry("es", "es", owningExternalSecret{callersExternalSecret{map[string]any{"target": tt.target}}})
			moved, err := tr.fluxNamespaceComponents([]componentEntry{entry("source", "flux", chosenReader{}), es}, names, "default", "flux")
			if err != nil || len(moved) != tt.moved {
				t.Fatalf("moved %v, err %v; want %d moved and no error", moved, err, tt.moved)
			}
		})
	}
}

// The same holds where a workload of the application namespace reads the Secret
// that such a component writes (go-kure/launcher#2131).
func TestCheckMovedInputReaders_SensitiveMoved(t *testing.T) {
	t.Parallel()
	entry := func(name, typ string, config stack.ApplicationConfig) componentEntry {
		return componentEntry{component: Component{Name: name, Type: typ}, app: stack.NewApplication(name, "default", config)}
	}
	withheld := `component "es", rendered with sensitive values, is built in Flux namespace "flux" for a Flux object, and an object of namespace "default" reads the same ConfigMap or Secret; one object is in one namespace: add a second component of the same kind for the workload, under another name`
	cases := []struct {
		name     string
		used     bool
		workload stack.ApplicationConfig
		want     string
	}{
		{"renders sensitive values", true, plainPod{}, withheld},
		// A value of either side can have chosen which of the other it meets.
		{"and so does the workload", true, sensitivePod{}, `a component rendered with sensitive values reads in namespace "default" a ConfigMap or Secret that another such component makes and that is built in Flux namespace "flux" for a Flux object; one object is in one namespace: add a second component of the same kind for the workload, under another name`},
		{"renders no sensitive value", false, plainPod{}, `Secret "chosen-creds" of component "es" is read by component "source" in Flux namespace "flux"`},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			tr := NewTransformer(nil, nil)
			tr.RegisterComponent("es", objectKind{typ: "es", kind: schema.GroupKind{Group: externalSecretsGroup, Kind: "ExternalSecret"}})
			es := entry("es", "es", owningExternalSecret{})
			es.sensitive = callersRenderer{tt.used}
			moved, err := tr.fluxNamespaceComponents([]componentEntry{entry("source", "flux", chosenReader{}), es}, NewNameAllocator(), "default", "flux")
			if err != nil || len(moved) != 1 {
				t.Fatalf("moved %v, err %v; want 1 moved", moved, err)
			}
			cluster := &stack.Cluster{Node: &stack.Node{Bundle: &stack.Bundle{
				Applications: []*stack.Application{stack.NewApplication("front", "default", tt.workload)},
			}}}
			err = checkMovedInputReaders(cluster, moved, "default", "flux")
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("err = %v, want %q", err, tt.want)
			}
			if tt.used && err.Error() != tt.want {
				t.Fatalf("err = %v, want only %q", err, tt.want)
			}
		})
	}
}
