package definition_test

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin/components"
	"github.com/go-kure/launcher/pkg/oam/definition"
)

// The tests in this file hold the pod-settings policy for the pod templates inside
// a custom kind (go-kure/launcher#1705): a definition lists the nodes that hold a
// PodSpec in spec.podSpecs, and the build holds each to the checks a native Pod
// gets.
//
// They run over a real operator kind, the Kruise BroadcastJob, whose pod sits at
// spec.template.spec. Its CRD is kept as published, so the digest the definition
// pins is the digest of the upstream file:
//
//	repository  github.com/openkruise/kruise, tag v1.9.3 (2026-11-05)
//	path        config/crd/bases/apps.kruise.io_broadcastjobs.yaml
//	size        18054 bytes
//	sha256      c74d121f38408fc028f2316af398587981502f6f43019baca5334c8976a773ce
//	licence     Apache-2.0 (LICENSE.md at the same tag, sha256
//	            a893d9d8e4812e87b5c13a138898eaf881adaceb39c2869ce5e34992d5751582)
//
// The CRD marks spec.template x-kubernetes-preserve-unknown-fields, so the schema
// itself says nothing about the pod inside it.
const broadcastJobDir = "testdata/broadcastjob"

// cleanPod is a pod spec every policy below accepts.
const cleanPod = "containers:\n  - name: app\n    image: registry.example/team/app:1.2.3\n"

// broadcastDefinition copies the BroadcastJob definition and its CRD into a new
// directory, adds the podSpecs paths to the definition, and returns its path. No
// path adds nothing, so the document is the unchanged upstream definition.
func broadcastDefinition(t *testing.T, podSpecs ...string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "crds"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"broadcastjob.yaml", "crds/broadcastjobs.yaml"} {
		data, err := os.ReadFile(filepath.Join(broadcastJobDir, filepath.FromSlash(f)))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, filepath.FromSlash(f)), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	def := filepath.Join(dir, "broadcastjob.yaml")
	appendPodSpecs(t, def, podSpecs)
	return def
}

// appendPodSpecs adds the podSpecs list to the spec of the definition at def.
func appendPodSpecs(t *testing.T, def string, podSpecs []string) {
	t.Helper()
	if len(podSpecs) == 0 {
		return
	}
	data, err := os.ReadFile(def)
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	b.Write(data)
	b.WriteString("  podSpecs:\n")
	for _, p := range podSpecs {
		b.WriteString("    - \"" + p + "\"\n")
	}
	if err := os.WriteFile(def, []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
}

func loadBroadcast(t *testing.T, podSpecs ...string) *definition.Handler {
	t.Helper()
	h, err := definition.Load(broadcastDefinition(t, podSpecs...))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	return h
}

// podPolicy lists registry.example and allows nothing else the policy can forbid.
// NoopPolicy, the policy kurel build runs under, already forbids privileged
// containers, host namespaces and hostPath volumes; podPolicy forbids explicit
// secrets too.
type podPolicy struct{ *oam.NoopPolicy }

func (podPolicy) AllowExplicitSecrets() bool               { return false }
func (podPolicy) AllowedRegistries() []string              { return []string{"registry.example"} }
func (podPolicy) ForbiddenContainerCapabilities() []string { return []string{"NET_ADMIN"} }
func (podPolicy) MaxCPU() string                           { return "2" }
func (podPolicy) MaxMemory() string                        { return "1Gi" }
func (podPolicy) MaxStorageSize() string                   { return "10Gi" }

func strictPolicy() oam.EnvironmentPolicy { return podPolicy{&oam.NoopPolicy{}} }

// podProps is the properties of a BroadcastJob component whose pod spec is the
// YAML podSpec.
func podProps(t *testing.T, podSpec string) map[string]any {
	t.Helper()
	var pod any
	if err := yaml.Unmarshal([]byte(podSpec), &pod); err != nil {
		t.Fatal(err)
	}
	return map[string]any{"template": map[string]any{"spec": pod}}
}

// buildComponent runs a one-component Application of the handler's type through
// the transform under policy and generates what comes out.
func buildComponent(h *definition.Handler, policy oam.EnvironmentPolicy, props map[string]any) error {
	tr := oam.NewTransformer(nil, nil)
	if err := definition.Register(tr, h); err != nil {
		return err
	}
	app := &oam.Application{
		Metadata: oam.Metadata{Name: "shop"},
		Spec: oam.ApplicationSpec{Components: []oam.Component{{
			Name: "web", Type: h.TypeName(), Properties: props,
		}}},
	}
	cluster, err := tr.Transform(app, oam.TransformContext{Namespace: "demo", Policy: policy})
	if err != nil {
		return err
	}
	_, err = oam.GenerateApplications(cluster)
	return err
}

// classOf is the class of the policy refusal err carries, and whether it carries one.
func classOf(err error) (oam.RefusalClass, bool) {
	var v *oam.ViolationError
	if errors.As(err, &v) {
		return v.Class, true
	}
	return oam.RefusalUnclassified, false
}

func TestLoad_BroadcastJobCRD(t *testing.T) {
	h := loadBroadcast(t)
	if got := h.Identity(); got.Name != "broadcastjob.apps.kruise.io" || got.Version != "v1beta1" {
		t.Errorf("Identity = %+v, want broadcastjob.apps.kruise.io@v1beta1", got)
	}
}

// The pod of a custom kind is refused under the policy where the definition says
// where it sits: a privileged container and a host network, the two cases of the
// issue, each with the path in the error.
func TestPodSpecs_RefusesWhatANativePodIsRefused(t *testing.T) {
	h := loadBroadcast(t, "spec.template.spec")
	cases := []struct {
		name  string
		pod   string
		class oam.RefusalClass
	}{
		{"privileged container", "containers:\n  - name: app\n    image: registry.example/team/app:1.2.3\n    securityContext:\n      privileged: true\n", oam.RefusalPrivileged},
		{"host network", cleanPod + "hostNetwork: true\n", oam.RefusalHostNamespace},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := buildComponent(h, strictPolicy(), podProps(t, c.pod))
			if err == nil {
				t.Fatal("built")
			}
			if !strings.Contains(err.Error(), "spec.template.spec") {
				t.Errorf("error %q does not name the path spec.template.spec", err)
			}
			if got, ok := classOf(err); !ok || got != c.class {
				t.Errorf("class = %q (violation %v), want %q: %v", got, ok, c.class, err)
			}
		})
	}
}

// What the published classes say is true: one refusal per class, each caused by a
// value at the property that declares it.
func TestPodSpecs_EveryPublishedClassHasARefusal(t *testing.T) {
	h := loadBroadcast(t, "spec.template.spec")
	declared := h.PropertySchema()["template"].BoundedBy

	podOf := func(extra string) map[string]any { return podProps(t, cleanPod+extra) }
	rows := map[oam.RefusalClass]map[string]any{
		oam.RefusalHostNamespace:       podOf("hostNetwork: true\n"),
		oam.RefusalPrivileged:          podProps(t, "containers:\n  - name: app\n    image: registry.example/team/app:1.2.3\n    securityContext:\n      privileged: true\n"),
		oam.RefusalHostPath:            podOf("volumes:\n  - name: host\n    hostPath:\n      path: /var/lib\n"),
		oam.RefusalContainerCapability: podProps(t, "containers:\n  - name: app\n    image: registry.example/team/app:1.2.3\n    securityContext:\n      capabilities:\n        add: [NET_ADMIN]\n"),
		oam.RefusalRegistry:            podProps(t, "containers:\n  - name: app\n    image: other.example/team/app:1.2.3\n"),
		oam.RefusalResourceMaximum:     podProps(t, "containers:\n  - name: app\n    image: registry.example/team/app:1.2.3\n    resources:\n      limits:\n        cpu: \"4\"\n"),
		oam.RefusalStorageMaximum:      podOf("volumes:\n  - name: scratch\n    ephemeral:\n      volumeClaimTemplate:\n        spec:\n          accessModes: [ReadWriteOnce]\n          resources:\n            requests:\n              storage: 100Gi\n"),
		oam.RefusalUnreadableObject:    {"template": map[string]any{"spec": "not a pod"}},
		// A credential header in a probe (go-kure/launcher#1860).
		oam.RefusalExplicitSecret: podProps(t, "containers:\n  - name: app\n    image: registry.example/team/app:1.2.3\n    livenessProbe:\n      httpGet:\n        port: 8080\n"+
			"        httpHeaders:\n        - name: Authorization\n          value: Bearer hunter2\n"),
	}
	for class, props := range rows {
		t.Run(string(class), func(t *testing.T) {
			err := buildComponent(h, strictPolicy(), props)
			if got, ok := classOf(err); !ok || got != class {
				t.Errorf("class = %q (violation %v), want %q: %v", got, ok, class, err)
			}
		})
	}
	// The table and the published list say the same thing, in both directions.
	for class := range rows {
		if !slices.Contains(declared, class) {
			t.Errorf("template BoundedBy %v does not list %q, which a value at template causes", declared, class)
		}
	}
	for _, class := range declared {
		if _, ok := rows[class]; !ok {
			t.Errorf("template BoundedBy lists %q, and no row shows a refusal for it", class)
		}
	}
}

func TestPodSpecs_AcceptsACleanTemplateAndAnAbsentOne(t *testing.T) {
	h := loadBroadcast(t, "spec.template.spec")
	if err := buildComponent(h, strictPolicy(), podProps(t, cleanPod)); err != nil {
		t.Errorf("a clean pod: %v", err)
	}
	// An optional node the document leaves out has nothing to hold.
	if err := buildComponent(h, strictPolicy(), map[string]any{"template": map[string]any{"metadata": map[string]any{"labels": map[string]any{"a": "b"}}}}); err != nil {
		t.Errorf("a template with no spec: %v", err)
	}
}

// A definition that declares no pod path stays unchecked, as the README says.
func TestPodSpecs_NoPathsStaysUnchecked(t *testing.T) {
	h := loadBroadcast(t)
	pod := "containers:\n  - name: app\n    image: other.example/app:1\n    securityContext:\n      privileged: true\nhostNetwork: true\n"
	if err := buildComponent(h, strictPolicy(), podProps(t, pod)); err != nil {
		t.Errorf("a definition with no podSpecs refused the pod: %v", err)
	}
	if got := h.PropertySchema()["template"].BoundedBy; len(got) != 0 {
		t.Errorf("template BoundedBy = %v with no podSpecs, want none", got)
	}
}

// A node with a key a PodSpec does not declare is refused, policy or none, so a
// path declared on the wrong node fails closed and never reads as a clean pod.
func TestPodSpecs_RefusesAKeyAPodSpecDoesNotDeclare(t *testing.T) {
	h := loadBroadcast(t, "spec.template.spec")
	props := podProps(t, cleanPod+"cores: 2\n")
	for name, policy := range map[string]oam.EnvironmentPolicy{"under a policy": strictPolicy(), "with no policy": nil} {
		t.Run(name, func(t *testing.T) {
			err := buildComponent(h, policy, props)
			if err == nil {
				t.Fatal("built")
			}
			if !strings.Contains(err.Error(), "spec.template.spec") || !strings.Contains(err.Error(), "cores") {
				t.Errorf("error %q does not name the path and the key", err)
			}
		})
	}
}

// A duplicate container name is refused in a custom kind's pod as it is in a
// native one (go-kure/launcher#1253).
func TestPodSpecs_RefusesADuplicateContainerName(t *testing.T) {
	h := loadBroadcast(t, "spec.template.spec")
	pod := "containers:\n  - name: app\n    image: registry.example/a:1\n  - name: app\n    image: registry.example/b:1\n"
	if err := buildComponent(h, nil, podProps(t, pod)); err == nil {
		t.Error("built a pod with two containers named app")
	}
}

func TestLoad_PodSpecsPaths(t *testing.T) {
	cases := []struct {
		name  string
		paths []string
		want  string // "" loads
	}{
		{"a node below an open node", []string{"spec.template.spec"}, ""},
		{"a path the closed spec lacks", []string{"spec.nope.spec"}, "spec.nope.spec"},
		{"a path below a closed object", []string{"spec.completionPolicy.spec"}, "spec.completionPolicy.spec"},
		{"a path through a scalar", []string{"spec.paused.spec"}, "spec.paused.spec"},
		{"a path outside spec", []string{"template.spec"}, "must start with spec."},
		{"an empty path", []string{""}, "podSpecs"},
		{"a path twice", []string{"spec.template.spec", "spec.template.spec"}, "twice"},
		{"an array step on a closed object", []string{"spec.completionPolicy[].spec"}, "spec.completionPolicy[].spec"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := definition.Load(broadcastDefinition(t, c.paths...))
			switch {
			case c.want == "" && err != nil:
				t.Errorf("Load: %v", err)
			case c.want != "" && err == nil:
				t.Error("loaded")
			case c.want != "" && !strings.Contains(err.Error(), c.want):
				t.Errorf("error %q does not hold %q", err, c.want)
			}
		})
	}
}

// versionWithPods is a CRD version whose spec holds a pod in each item of workers
// (an array) and in each value of groups (a map), both below an open node.
const versionWithPods = `  - name: v1alpha1
    served: true
    storage: true
    schema:
      openAPIV3Schema:
        type: object
        properties:
          spec:
            type: object
            properties:
              workers:
                type: array
                items:
                  type: object
                  properties:
                    name: {type: string}
                    template: {type: object, x-kubernetes-preserve-unknown-fields: true}
              groups:
                type: object
                additionalProperties:
                  type: object
                  properties:
                    template: {type: object, x-kubernetes-preserve-unknown-fields: true}
`

// versionWithTypedMap holds a map whose values the CRD types as strings and a node
// the CRD leaves open, so that a path below the typed map names no pod spec and one
// below the open node may.
const versionWithTypedMap = `  - name: v1alpha1
    served: true
    storage: true
    schema:
      openAPIV3Schema:
        type: object
        properties:
          spec:
            type: object
            properties:
              groups:
                type: object
                additionalProperties: {type: string}
              open:
                type: object
                x-kubernetes-preserve-unknown-fields: true
`

// A map the CRD gives a value schema is no open node: a path below it must follow
// that schema, so no path can name a pod spec in a map of strings.
func TestLoad_PodSpecsPathBelowATypedMapIsRefused(t *testing.T) {
	cases := []struct {
		name string
		path string
		want string // "" loads
	}{
		{"a literal key of a map of strings", "spec.groups.gpu.spec", "spec.groups.gpu"},
		{"a value of a map of strings", "spec.groups{}.spec", "spec.groups{}"},
		{"an array step on a map of strings", "spec.groups[].spec", "spec.groups"},
		{"the map itself, which is a map of strings", "spec.groups{}", "string"},
		{"a node the CRD leaves open", "spec.open.pod.spec", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			def := copyExample(t)
			writeCRD(t, def, crdWithSchema(versionWithTypedMap))
			appendPodSpecs(t, def, []string{c.path})
			_, err := definition.Load(def)
			switch {
			case c.want == "" && err != nil:
				t.Errorf("Load: %v", err)
			case c.want != "" && err == nil:
				t.Error("loaded")
			case c.want != "" && !strings.Contains(err.Error(), c.want):
				t.Errorf("error %q does not hold %q", err, c.want)
			}
		})
	}
}

// versionWithOpenTypes holds nodes the CRD leaves open and also types: an object that
// preserves unknown fields, and a map of strings that preserves them too.
const versionWithOpenTypes = `  - name: v1alpha1
    served: true
    storage: true
    schema:
      openAPIV3Schema:
        type: object
        properties:
          spec:
            type: object
            properties:
              template:
                type: object
                x-kubernetes-preserve-unknown-fields: true
              workers:
                type: array
                items:
                  type: object
                  properties:
                    template: {type: object, x-kubernetes-preserve-unknown-fields: true}
              groups:
                type: object
                x-kubernetes-preserve-unknown-fields: true
                additionalProperties: {type: string}
              any:
                x-kubernetes-preserve-unknown-fields: true
`

// An open node still has the type the CRD declares: an object is no array and no
// scalar, and a map of strings that also preserves unknown fields holds no pod.
func TestLoad_PodSpecsPathBelowAnOpenNodeFollowsItsType(t *testing.T) {
	cases := []struct {
		name string
		path string
		want string // "" loads
	}{
		{"an array step on an open object", "spec.workers[].template[].spec", "spec.workers[].template"},
		{"an array step on the open template", "spec.template[].spec", "spec.template"},
		{"a literal key below a typed map that preserves unknown fields", "spec.groups.gpu.spec", "spec.groups.gpu"},
		{"a map value that is a string", "spec.groups{}.spec", "spec.groups{}"},
		{"a literal key below the open object", "spec.template.pod.spec", ""},
		{"a map step on the open object", "spec.template{}.spec", ""},
		{"an array step below an item's open object", "spec.workers[].template.spec", ""},
		{"any step below a node with no declared type", "spec.any[].pods{}.spec", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			def := copyExample(t)
			writeCRD(t, def, crdWithSchema(versionWithOpenTypes))
			appendPodSpecs(t, def, []string{c.path})
			_, err := definition.Load(def)
			switch {
			case c.want == "" && err != nil:
				t.Errorf("Load: %v", err)
			case c.want != "" && err == nil:
				t.Error("loaded")
			case c.want != "" && !strings.Contains(err.Error(), c.want):
				t.Errorf("error %q does not hold %q", err, c.want)
			}
		})
	}
}

// A literal key of a map whose values the CRD types as objects is followed through
// that value schema, so a pod spec below it can be named by the key as well as by {}.
func TestLoad_PodSpecsPathLiteralKeyOfATypedMap(t *testing.T) {
	h := loadWithPods(t, "spec.groups.gpu.template.spec")
	if got := h.PropertySchema()["groups"].BoundedBy; len(got) == 0 {
		t.Error("groups lists no class, and a pod spec sits below it")
	}
	bad := "containers:\n  - name: app\n    image: registry.example/a:1\n    securityContext:\n      privileged: true\n"
	var pod any
	if err := yaml.Unmarshal([]byte(bad), &pod); err != nil {
		t.Fatal(err)
	}
	props := map[string]any{"groups": map[string]any{"gpu": map[string]any{"template": map[string]any{"spec": pod}}}}
	err := buildComponent(h, strictPolicy(), props)
	if err == nil || !strings.Contains(err.Error(), `spec.groups.gpu.template.spec`) {
		t.Errorf("build = %v, want the privileged pod refused at spec.groups.gpu.template.spec", err)
	}
	// A key the typed map holds with a worse shape is still refused: the value
	// schema decides what is below it, not the key.
	def := copyExample(t)
	writeCRD(t, def, crdWithSchema(versionWithPods))
	appendPodSpecs(t, def, []string{"spec.groups.gpu.name.spec"})
	if _, err := definition.Load(def); err == nil {
		t.Error("loaded a path below a property the value schema does not declare")
	}
}

func loadWithPods(t *testing.T, paths ...string) *definition.Handler {
	t.Helper()
	def := copyExample(t)
	writeCRD(t, def, crdWithSchema(versionWithPods))
	appendPodSpecs(t, def, paths)
	h, err := definition.Load(def)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	return h
}

// Every item of an array and every value of a map is read, and the error names
// the item it came from.
func TestPodSpecs_ArrayAndMapPaths(t *testing.T) {
	h := loadWithPods(t, "spec.workers[].template.spec", "spec.groups{}.template.spec")
	bad := "containers:\n  - name: app\n    image: registry.example/a:1\n    securityContext:\n      privileged: true\n"
	pod := func(s string) any {
		var v any
		if err := yaml.Unmarshal([]byte(s), &v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	cases := []struct {
		name  string
		props map[string]any
		want  string // "" builds
	}{
		{"clean items", map[string]any{"workers": []any{
			map[string]any{"name": "a", "template": map[string]any{"spec": pod(cleanPod)}},
			map[string]any{"name": "b", "template": map[string]any{"spec": pod(cleanPod)}},
		}}, ""},
		{"second item bad", map[string]any{"workers": []any{
			map[string]any{"name": "a", "template": map[string]any{"spec": pod(cleanPod)}},
			map[string]any{"name": "b", "template": map[string]any{"spec": pod(bad)}},
		}}, "spec.workers[1].template.spec"},
		{"map value bad", map[string]any{"groups": map[string]any{
			"gpu": map[string]any{"template": map[string]any{"spec": pod(bad)}},
		}}, `spec.groups["gpu"].template.spec`},
		{"item with no template", map[string]any{"workers": []any{map[string]any{"name": "a"}}}, ""},
		{"neither node authored", map[string]any{}, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := buildComponent(h, strictPolicy(), c.props)
			switch {
			case c.want == "" && err != nil:
				t.Errorf("build: %v", err)
			case c.want != "" && err == nil:
				t.Error("built")
			case c.want != "" && !strings.Contains(err.Error(), c.want):
				t.Errorf("error %q does not name %q", err, c.want)
			}
		})
	}
}

// The classes sit on the top-level property that holds a path, for an array and a
// map as for a plain node, and on no other property.
func TestPodSpecs_BoundedByIsOnThePropertyHoldingThePath(t *testing.T) {
	h := loadWithPods(t, "spec.workers[].template.spec")
	schema := h.PropertySchema()
	if len(schema["workers"].BoundedBy) == 0 {
		t.Error("workers lists no class, and its items hold a pod")
	}
	if got := schema["groups"].BoundedBy; len(got) != 0 {
		t.Errorf("groups lists %v, and no path names it", got)
	}
}

// The check is the config's own, so a config whose object changes after the policy
// was applied is held again where it is generated, as every passthrough object is.
func TestPodSpecs_GenerateChecksTheObjectItEmits(t *testing.T) {
	h := loadBroadcast(t, "spec.template.spec")
	cfg, err := h.ToApplicationConfig(&oam.Component{Name: "web", Properties: podProps(t, cleanPod)}, "demo")
	if err != nil {
		t.Fatal(err)
	}
	enforceable, ok := cfg.(oam.Enforceable)
	if !ok {
		t.Fatalf("%T is not Enforceable", cfg)
	}
	if err := enforceable.ApplyPolicy(strictPolicy()); err != nil {
		t.Fatalf("ApplyPolicy on a clean pod: %v", err)
	}
	pc, ok := cfg.(*components.PassthroughConfig)
	if !ok {
		t.Fatalf("%T is not a passthrough config", cfg)
	}
	pc.Object["spec"].(map[string]any)["template"].(map[string]any)["spec"].(map[string]any)["hostNetwork"] = true
	if _, err := cfg.Generate(nil); err == nil {
		t.Error("Generate emitted a host-network pod after a clean ApplyPolicy")
	}
}

// intOrString is the node a CRD declares x-kubernetes-int-or-string: its structural type is
// empty, so the type check alone does not tell it from a node that may hold an object.
const intOrString = "{x-kubernetes-int-or-string: true, anyOf: [{type: integer}, {type: string}]}"

// A node that is an int-or-string can never hold a pod spec, so a path that ends on one is
// refused, as one that ends on a string is, whether the node is a property, an array item or a
// map value (go-kure/launcher#1807).
func TestLoad_PodSpecsRefusesAnIntOrStringEndpoint(t *testing.T) {
	cases := []struct {
		name  string
		props string
		path  string
		want  string // "" loads
	}{
		{"a property", "choice: " + intOrString + "\n", "spec.choice", "spec.choice as int-or-string"},
		{"an array item", "ports:\n  type: array\n  items: " + intOrString + "\n", "spec.ports[]", "spec.ports[] as int-or-string"},
		{"a map value", "vals:\n  type: object\n  additionalProperties: " + intOrString + "\n", "spec.vals{}", "spec.vals{} as int-or-string"},
		{"a property of an array item", "workers:\n  type: array\n  items:\n    type: object\n    properties:\n      port: " + intOrString + "\n", "spec.workers[].port", "spec.workers[].port as int-or-string"},
		{"a key below an int-or-string node", "choice: " + intOrString + "\n", "spec.choice.spec", "spec.choice.spec"},
		{"an int-or-string sibling that no path names", "choice: " + intOrString + "\npod: {type: object, properties: {hostNetwork: {type: boolean}}}\n", "spec.pod", ""},
		{"an object node", "pod: {type: object, properties: {hostNetwork: {type: boolean}}}\n", "spec.pod", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			def := copyExample(t)
			writeCRD(t, def, crdWithSchema(defaultsVersion("", c.props)))
			appendPodSpecs(t, def, []string{c.path})
			_, err := definition.Load(def)
			switch {
			case c.want == "" && err != nil:
				t.Errorf("Load: %v", err)
			case c.want != "" && err == nil:
				t.Error("loaded")
			case c.want != "" && !strings.Contains(err.Error(), c.want):
				t.Errorf("error %q does not hold %q", err, c.want)
			}
		})
	}
}
