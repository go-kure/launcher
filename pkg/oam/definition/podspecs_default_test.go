package definition_test

import (
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/oam/definition"
)

// The build applies no CRD defaults, and the API server adds them after the pod policy has
// run. A pod spec node whose schema declares a default is therefore held to the pod as
// authored while the cluster runs another, so Load refuses a podSpecs path whose node, or any
// field below it, declares one, and one whose ancestor declares a default that holds the next
// step (go-kure/launcher#1811).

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

// closedPodProps is a pod spec node with no default below it, and a default outside it.
const closedPodProps = `parallelism: {type: integer, default: 1}
pod:
  type: object
  properties:
    hostNetwork: {type: boolean}
    containers: {type: array, items: {type: object, properties: {name: {type: string}}}}
`

// A default on the node, below it through a property, an array item or a map value, or on an
// open node a path stops at, is refused with the path of the default, and so is a default on
// an ancestor that holds the next step. What a default holds only for a sibling, or holds
// nothing of, loads.
func TestLoad_PodSpecsRefusesADefaultTheAPIServerApplies(t *testing.T) {
	cases := []struct {
		name     string
		specKeys string
		props    string
		path     string
		want     string // "" loads
	}{
		{"a defaulted scalar", "", `pod:
  type: object
  properties:
    hostNetwork: {type: boolean, default: true}
`, "spec.pod", "a default at spec.pod.hostNetwork,"},
		{"a default in an array item", "", `pod:
  type: object
  properties:
    tolerations:
      type: array
      items:
        type: object
        properties:
          operator: {type: string, default: Exists}
`, "spec.pod", "a default at spec.pod.tolerations[].operator,"},
		{"a default in a map value", "", `pod:
  type: object
  properties:
    nodeSelector:
      type: object
      additionalProperties: {type: string, default: x}
`, "spec.pod", "a default at spec.pod.nodeSelector{},"},
		{"a default on the node itself", "", `pod:
  type: object
  default: {}
  properties:
    hostNetwork: {type: boolean}
`, "spec.pod", "a default at spec.pod,"},
		{"a default on the open node the path stops at", "", `template:
  type: object
  x-kubernetes-preserve-unknown-fields: true
  default: {pod: {spec: {hostNetwork: true}}}
`, "spec.template.pod.spec", `a default at spec.template that holds the key "pod"`},
		{"a default below a property of the open map a {} step selects", "", `groups:
  type: object
  x-kubernetes-preserve-unknown-fields: true
  properties:
    gpu:
      type: object
      properties:
        hostNetwork: {type: boolean, default: true}
`, "spec.groups{}", "a default at spec.groups.gpu.hostNetwork,"},
		{"an open node of no declared type whose default holds items", "", `workers:
  x-kubernetes-preserve-unknown-fields: true
  default: [{hostNetwork: true, containers: [{name: main, image: nginx}]}]
`, "spec.workers[]", "a default at spec.workers that holds items"},
		{"a default on the path through a property of an open map", "", `groups:
  type: object
  x-kubernetes-preserve-unknown-fields: true
  properties:
    gpu:
      type: object
      properties:
        pod:
          type: object
          x-kubernetes-preserve-unknown-fields: true
          default: {spec: {hostNetwork: true}}
`, "spec.groups{}.pod.spec", "a default at spec.groups.gpu.pod,"},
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
`, "spec.groups{}.pods{}", "a default at spec.groups.gpu.pods.main.hostNetwork,"},
		{"a default of a property of an open map outside the listed node, the fail-closed limit", "", `groups:
  type: object
  x-kubernetes-preserve-unknown-fields: true
  properties:
    gpu:
      type: object
      properties:
        replicas: {type: integer, default: 1}
        pod: {type: object, x-kubernetes-preserve-unknown-fields: true}
`, "spec.groups{}.pod", "a default at spec.groups.gpu.replicas,"},
		{"a property of an open map that holds no such key, the fail-closed limit", "", `groups:
  type: object
  x-kubernetes-preserve-unknown-fields: true
  properties:
    gpu:
      type: object
      properties:
        replicas: {type: integer, default: 1}
`, "spec.groups{}.pod.spec", "a default at spec.groups.gpu.replicas,"},
		{"a default below the node through a property of an open map", "", `groups:
  type: object
  x-kubernetes-preserve-unknown-fields: true
  properties:
    gpu:
      type: object
      properties:
        pod:
          type: object
          properties:
            hostNetwork: {type: boolean, default: true}
`, "spec.groups{}.pod", "a default at spec.groups.gpu.pod.hostNetwork,"},
		{"an open map default with entries", "", `groups:
  type: object
  x-kubernetes-preserve-unknown-fields: true
  default: {gpu: {template: {spec: {hostNetwork: true}}}}
`, "spec.groups{}.template.spec", "a default at spec.groups that holds values"},
		{"an ancestor default that holds the next key", "", `template:
  type: object
  default: {spec: {hostNetwork: true}}
  properties:
    spec:
      type: object
      properties:
        hostNetwork: {type: boolean}
`, "spec.template.spec", `a default at spec.template that holds the key "spec"`},
		{"a default on the spec that holds the next key", "default: {pod: {hostNetwork: true}}\n", closedPodProps, "spec.pod", `a default at spec that holds the key "pod"`},
		{"an ancestor array default with items", "", `workers:
  type: array
  default: [{template: {spec: {hostNetwork: true}}}]
  items:
    type: object
    properties:
      template: {type: object, x-kubernetes-preserve-unknown-fields: true}
`, "spec.workers[].template.spec", "a default at spec.workers that holds items"},
		{"an ancestor map default with values", "", `groups:
  type: object
  default: {gpu: {template: {spec: {hostNetwork: true}}}}
  additionalProperties:
    type: object
    properties:
      template: {type: object, x-kubernetes-preserve-unknown-fields: true}
`, "spec.groups{}.template.spec", "a default at spec.groups that holds values"},
		{"an ancestor map default with the literal key", "", `groups:
  type: object
  default: {gpu: {}}
  additionalProperties:
    type: object
    properties:
      template: {type: object, x-kubernetes-preserve-unknown-fields: true}
`, "spec.groups.gpu.template.spec", `a default at spec.groups that holds the key "gpu"`},
		{"an array item default that holds the next key", "", `workers:
  type: array
  items:
    type: object
    default: {template: {spec: {hostNetwork: true}}}
    properties:
      template: {type: object, x-kubernetes-preserve-unknown-fields: true}
`, "spec.workers[].template.spec", `a default at spec.workers[] that holds the key "template"`},

		{"no default at all", "", `pod:
  type: object
  properties:
    hostNetwork: {type: boolean}
`, "spec.pod", ""},
		{"a default outside the node", "", closedPodProps, "spec.pod", ""},
		{"an empty default on the spec", "default: {}\n", closedPodProps, "spec.pod", ""},
		{"a default on the spec that holds only sibling keys", "default: {parallelism: 2}\n", closedPodProps, "spec.pod", ""},
		{"an empty array default above the node", "", `workers:
  type: array
  default: []
  items:
    type: object
    properties:
      template: {type: object, x-kubernetes-preserve-unknown-fields: true}
`, "spec.workers[].template.spec", ""},
		{"an empty map default above the node", "", `groups:
  type: object
  default: {}
  additionalProperties:
    type: object
    properties:
      template: {type: object, x-kubernetes-preserve-unknown-fields: true}
`, "spec.groups{}.template.spec", ""},
		{"a default on a sibling of the node", "", `template:
  type: object
  properties:
    replicas: {type: integer, default: 1}
    spec:
      type: object
      properties:
        hostNetwork: {type: boolean}
`, "spec.template.spec", ""},
		{"an empty default on the open node a path stops at", "", `template:
  type: object
  x-kubernetes-preserve-unknown-fields: true
  default: {}
`, "spec.template.pod.spec", ""},
		{"a default of only sibling keys on the open node a path stops at", "", `template:
  type: object
  x-kubernetes-preserve-unknown-fields: true
  default: {replicas: 2}
`, "spec.template.pod.spec", ""},
		{"an empty default on an open map a {} step selects", "", `groups:
  type: object
  x-kubernetes-preserve-unknown-fields: true
  default: {}
`, "spec.groups{}", ""},
		{"an empty default on an open node of no declared type", "", `workers:
  x-kubernetes-preserve-unknown-fields: true
  default: []
`, "spec.workers[]", ""},
		{"an open map whose declared properties declare no default", "", `groups:
  type: object
  x-kubernetes-preserve-unknown-fields: true
  properties:
    gpu:
      type: object
      properties:
        hostNetwork: {type: boolean}
`, "spec.groups{}", ""},
		{"an open node with no default", "", `template:
  type: object
  x-kubernetes-preserve-unknown-fields: true
`, "spec.template.pod.spec", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			def := copyExample(t)
			writeCRD(t, def, crdWithSchema(defaultsVersion(c.specKeys, c.props)))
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

// A default the refusal names is the API server's to apply, so the error names the pod
// policy's gap as well as the path, and the path that listed the node.
func TestLoad_PodSpecsDefaultRefusalNamesThePathListed(t *testing.T) {
	def := copyExample(t)
	writeCRD(t, def, crdWithSchema(defaultsVersion("", `pod:
  type: object
  properties:
    hostNetwork: {type: boolean, default: true}
`)))
	appendPodSpecs(t, def, []string{"spec.pod"})
	_, err := definition.Load(def)
	if err == nil {
		t.Fatal("loaded")
	}
	for _, want := range []string{`spec.podSpecs[0] "spec.pod"`, "after the environment policy"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not hold %q", err, want)
		}
	}
}
