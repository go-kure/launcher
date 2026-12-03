package definition_test

import (
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/definition"
)

// The API server applies a CRD's defaults to an object after the build has run, so the policy
// must read the object with the defaults applied: a pod spec node whose schema declares a
// default is then held to the pod the cluster will run (go-kure/launcher#1833). Until then Load
// refused a podSpecs path whose node, or any field below it, declared a default, and one whose
// ancestor declared a default that held the next step (go-kure/launcher#1811). Load now takes
// every such CRD, and the build refuses what the defaults make of the object.

// indent prefixes each non-empty line of block with n spaces.
func indent(block string, n int) string {
	pad := strings.Repeat(" ", n)
	var b strings.Builder
	for line := range strings.SplitSeq(strings.TrimSuffix(block, "\n"), "\n") {
		if line != "" {
			b.WriteString(pad)
		}
		b.WriteString(line + "\n")
	}
	return b.String()
}

// defaultsVersion is a CRD version whose spec carries the keys in specKeys (a default on the
// spec itself, say) and the properties in props, both written without indentation.
func defaultsVersion(specKeys, props string) string {
	return "  - name: v1alpha1\n    served: true\n    storage: true\n    schema:\n      openAPIV3Schema:\n        type: object\n        properties:\n          spec:\n            type: object\n" +
		indent(specKeys, 12) + "            properties:\n" + indent(props, 14)
}

// podFields are the two properties of a pod spec node of the synthetic kinds below, written
// without indentation and without a default.
const podFields = `containers: {type: array, items: {type: object, properties: {name: {type: string}, image: {type: string}}}}
`

// cleanContainers is the authored value of containers every policy accepts.
func cleanContainers() []any {
	return []any{map[string]any{"name": "app", "image": "registry.example/team/app:1.2.3"}}
}

// A default the CRD declares on a pod spec node is read by the policy as the API server will store
// it, wherever the default sits: on a field of the node, on the node, in an array item or a map
// value, on an open node the path stops at, or on an ancestor that holds the next step. The author
// wrote no host network anywhere, and each case still draws the host-namespace refusal, naming the
// node the default reached.
func TestPodSpecs_PolicyReadsTheDefaultsTheAPIServerApplies(t *testing.T) {
	cases := []struct {
		name  string
		props string
		path  string
		spec  map[string]any // the authored spec of the component
		want  string         // "" is accepted; else the text the refusal holds
	}{
		{"a default on a field of the node", `pod:
  type: object
  properties:
    hostNetwork: {type: boolean, default: true}
` + indent(podFields, 4), "spec.pod", map[string]any{"pod": map[string]any{"containers": cleanContainers()}}, "spec.pod"},
		{"a default on the node, which the author leaves out", `pod:
  type: object
  default: {hostNetwork: true, containers: [{name: app, image: "registry.example/team/app:1.2.3"}]}
  properties:
    hostNetwork: {type: boolean}
` + indent(podFields, 4), "spec.pod", map[string]any{}, "spec.pod"},
		{"a default in an array item", `workers:
  type: array
  items:
    type: object
    properties:
      hostNetwork: {type: boolean, default: true}
` + indent(podFields, 6), "spec.workers[]", map[string]any{"workers": []any{map[string]any{"containers": cleanContainers()}}}, "spec.workers[0]"},
		{"a default in a map value", `groups:
  type: object
  additionalProperties:
    type: object
    properties:
      hostNetwork: {type: boolean, default: true}
` + indent(podFields, 6), "spec.groups{}", map[string]any{"groups": map[string]any{"gpu": map[string]any{"containers": cleanContainers()}}}, `spec.groups["gpu"]`},
		{"a default on the open node a path stops at", `template:
  type: object
  x-kubernetes-preserve-unknown-fields: true
  default: {spec: {hostNetwork: true, containers: [{name: app, image: "registry.example/team/app:1.2.3"}]}}
`, "spec.template.spec", map[string]any{}, "spec.template.spec"},
		{"a default on an ancestor that holds the next key", `template:
  type: object
  default: {spec: {hostNetwork: true, containers: [{name: app, image: "registry.example/team/app:1.2.3"}]}}
  properties:
    spec:
      type: object
      properties:
        hostNetwork: {type: boolean}
` + indent(podFields, 8), "spec.template.spec", map[string]any{}, "spec.template.spec"},

		{"a default the policy accepts", `pod:
  type: object
  properties:
    hostNetwork: {type: boolean, default: false}
` + indent(podFields, 4), "spec.pod", map[string]any{"pod": map[string]any{"containers": cleanContainers()}}, ""},
		// The server prunes a default to its schema before it serves the CRD, and this default
		// sits where it validates nothing: hostNetwork is no field of the closed pod, so the
		// server stores none.
		{"a default holding a field its closed node does not declare", `groups:
  type: object
  additionalProperties:
    type: object
    properties:
      pod:
        type: object
        default: {hostNetwork: true, containers: [{name: app, image: "registry.example/team/app:1.2.3"}]}
        properties:
` + indent(podFields, 10), "spec.groups{}.pod", map[string]any{"groups": map[string]any{"gpu": map[string]any{}}}, ""},
		{"defaults of fields the policy never reads", `parallelism: {type: integer, default: 1}
pod:
  type: object
  properties:
    containers:
      type: array
      items:
        type: object
        properties:
          name: {type: string, default: app}
          image: {type: string}
`, "spec.pod", map[string]any{"pod": map[string]any{"containers": []any{map[string]any{"image": "registry.example/team/app:1.2.3"}}}}, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			def := copyExample(t)
			writeCRD(t, def, crdWithSchema(defaultsVersion("", c.props)))
			appendPodSpecs(t, def, []string{c.path})
			h, err := definition.Load(def)
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			err = buildComponent(h, strictPolicy(), c.spec)
			switch {
			case c.want == "" && err != nil:
				t.Fatalf("refused: %v", err)
			case c.want == "":
				return
			case err == nil:
				t.Fatal("built")
			case !strings.Contains(err.Error(), c.want):
				t.Errorf("error %q does not hold %q", err, c.want)
			}
			if got, ok := classOf(err); !ok || got != oam.RefusalHostNamespace {
				t.Errorf("class = %q (violation %v), want %q: %v", got, ok, oam.RefusalHostNamespace, err)
			}
		})
	}
}

// Load takes a CRD whose defaults sit anywhere on or above a listed node, the ones it refused
// before the policy read defaults: an ancestor default that holds items, values or the literal
// key, and a default on the spec itself.
func TestLoad_PodSpecsTakesADefaultAnywhere(t *testing.T) {
	cases := []struct {
		name     string
		specKeys string
		props    string
		path     string
	}{
		{"a default on the spec that holds the next key", "default: {pod: {hostNetwork: true}}\n", "pod:\n  type: object\n  properties:\n    hostNetwork: {type: boolean}\n", "spec.pod"},
		{"an ancestor array default with items", "", `workers:
  type: array
  default: [{template: {spec: {hostNetwork: true}}}]
  items:
    type: object
    properties:
      template: {type: object, x-kubernetes-preserve-unknown-fields: true}
`, "spec.workers[].template.spec"},
		{"an open map default with entries", "", `groups:
  type: object
  x-kubernetes-preserve-unknown-fields: true
  default: {gpu: {template: {spec: {hostNetwork: true}}}}
`, "spec.groups{}.template.spec"},
		{"an ancestor map default with the literal key", "", `groups:
  type: object
  default: {gpu: {}}
  additionalProperties:
    type: object
    properties:
      template: {type: object, x-kubernetes-preserve-unknown-fields: true}
`, "spec.groups.gpu.template.spec"},
		{"a default below a closed object a second {} step selects in an open map", "", `groups:
  type: object
  x-kubernetes-preserve-unknown-fields: true
  properties:
    gpu:
      type: object
      properties:
        pods:
          type: object
          properties:
            main:
              type: object
              properties:
                hostNetwork: {type: boolean, default: true}
                containers:
                  type: array
                  items: {type: object, x-kubernetes-preserve-unknown-fields: true}
`, "spec.groups{}.pods{}"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			def := copyExample(t)
			writeCRD(t, def, crdWithSchema(defaultsVersion(c.specKeys, c.props)))
			appendPodSpecs(t, def, []string{c.path})
			if _, err := definition.Load(def); err != nil {
				t.Errorf("Load: %v", err)
			}
		})
	}
}
