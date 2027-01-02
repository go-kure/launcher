package kurel

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/model"
)

const placePackage = `# A package.
# The comments above each place are not in the copy a loader reads.
apiVersion: launcher.gokure.dev/v1alpha1
kind: Package
metadata:
  name: q.example.org
  version: v1.0.0
spec:
  inputs:
    # the image to run
    image:
      type: image
      required: true
  components:
    - id: web
      type: site.example.org@v1
      properties:
        image: "${ inputs.image.ref }"
`

const placeModel = `# The model of one web site.
# It has one component.
apiVersion: launcher.gokure.dev/v1alpha1
kind: Model
metadata:
  name: site.example.org
  version: v1
spec:
  inputs:
    # the image to run
    image:
      type: string
      required: true

  components:
    - id: web
      type: webservice@v1
      properties:
        image: "${ inputs.image }"
        port: 8080
  outputs: {}
`

// The component entry of placePackage, and the same as a webservice.
const (
	placeEntry = `type: site.example.org@v1
      properties:
        image: "${ inputs.image.ref }"
`
	placeService = `type: webservice@v1
      properties:
        image: "${ inputs.image.ref }"
`
	placeTraits = placeService + "      traits:\n"
)

// marked returns content with old replaced by changed, which holds one or more
// "# here" marks, and each mark's line number.
func marked(t *testing.T, content, old, changed string) (string, []int) {
	t.Helper()
	if !strings.Contains(content, old) {
		t.Fatalf("the document does not hold %q", old)
	}
	content = strings.Replace(content, old, changed, 1)
	var lines []int
	for i, l := range strings.Split(content, "\n") {
		if strings.Contains(l, "# here") {
			lines = append(lines, i+1)
		}
	}
	return content, lines
}

// errorsByVerb runs what `kurel validate`, `build` and `describe` run. version is
// the Kubernetes release of the build's Cluster Profile, "" for none.
func errorsByVerb(files map[string]string, version string) map[string]error {
	ctx := context.Background()
	fsys := fstest.MapFS{}
	for name, content := range files {
		fsys[name] = &fstest.MapFile{Data: []byte(content)}
	}
	pkg, err := Load(ctx, fsys)
	if err != nil {
		return map[string]error{"load": err}
	}
	_, validate := Inspect(ctx, pkg)
	_, build := Build(ctx, BuildInput{Package: pkg, Name: "shop", Namespace: "shop",
		Values: Values{Set: []string{"image=nginx:1.27"}},
		Profile: ProfileSource{Name: "cluster.yaml", Profile: &oam.ClusterProfile{
			Spec: oam.ClusterProfileSpec{KubernetesVersion: version}}}})
	_, describe := Describe(ctx, DescribeInput{Package: pkg})
	return map[string]error{"validate": validate, "build": build, "describe": describe}
}

func TestErrorNamesFileAndLine(t *testing.T) {
	const site = "models/site.yaml"
	cases := []struct {
		name string
		// The change: in file, old becomes changed.
		file, old, changed string
		// want are parts of the text; %d takes the marked lines in turn.
		want []string
		// noLine says the place is not known: the text names no line.
		noLine  bool
		invalid bool
		verbs   []string
		// not is a part the text does not hold.
		not string
		// is is an error the refusal matches.
		is error
		// property says the refusal is an *oam.PropertyError.
		property bool
		// version is the Kubernetes release built for.
		version string
	}{
		{name: "default of a wrong type in package.yaml", file: "package.yaml",
			old: "      required: true\n", changed: "      default: nope # here\n",
			want: []string{"package.yaml: line %d: invalid model: spec.inputs.image.default:"}},
		{name: "misspelled field of an input in a second file", file: site,
			old: "      required: true\n", changed: "      requird: true # here\n",
			want: []string{site + ": line %d: field requird not found in type oam.PropertySchema"}},
		{name: "default of a wrong type in a second file", file: site,
			old: "      required: true\n", changed: "      default: 3 # here\n",
			want: []string{site + ": line %d: invalid model: spec.inputs.image.default: wants type string"}, invalid: true},
		{name: "unknown input in an expression of package.yaml", file: "package.yaml",
			old: `"${ inputs.image.ref }"`, changed: `"${ inputs.imag.ref }" # here`,
			want:    []string{"package.yaml: line %d: package q.example.org: spec.components[0].properties.image: \"imag\" is no input of this document: the inputs are image"},
			invalid: true},
		{name: "unknown input in an expression of a model", file: site,
			old: `"${ inputs.image }"`, changed: `"${ inputs.imag }" # here`,
			want:    []string{site + ": line %d: invalid model: spec.components[0].properties.image: \"imag\" is no input of this document: the inputs are image"},
			invalid: true},
		{name: "second document of one file", file: site,
			old: "  outputs: {}\n",
			changed: "  outputs: {}\n---\n# another\napiVersion: launcher.gokure.dev/v1alpha1\nkind: Model\nmetadata:\n  name: other.example.org\n  version: v1\n" +
				"spec:\n  inputs:\n    size:\n      type: string\n      default: 3 # here\n  outputs: {}\n  components:\n    - id: web\n      type: webservice@v1\n",
			want: []string{site + " (Model other.example.org): line %d: invalid model: spec.inputs.size.default:"}, invalid: true},
		{name: "flow style", file: site,
			old: "    image:\n      type: string\n      required: true\n", changed: "    image: {type: string, default: 3} # here\n",
			want: []string{site + ": line %d: invalid model: spec.inputs.image.default:"}, invalid: true},
		{name: "two misspelled fields", file: site,
			old: "      type: string\n      required: true\n", changed: "      typ: string # here\n      requird: true # here\n",
			want: []string{"line %d: field typ not found", "line %d: field requird not found"}},
		{name: "a value of a wrong kind", file: site,
			old: "      required: true\n", changed: "      required: maybe # here\n",
			want: []string{site + ": line %d: cannot unmarshal !!str `maybe` into bool"}},
		{name: "a value written below its key", file: site,
			old: "      required: true\n", changed: "      required:\n        maybe # here\n",
			want: []string{site + ": cannot unmarshal !!str `maybe` into bool"}, noLine: true},
		// An unknown field is about its key, whatever stands below it.
		{name: "a misspelled field whose value stands below it", file: site,
			old: "      required: true\n", changed: "      requird: # here\n        true\n",
			want: []string{site + ": line %d: field requird not found in type oam.PropertySchema"}},
		{name: "a null element", file: site,
			old: "  outputs: {}\n", changed: "  outputs: {}\n  checks:\n    # nothing\n    - ~ # here\n",
			want: []string{site + ": line %d: invalid model: spec.checks[0]: is null, want a value"}, invalid: true},
		{name: "an empty optional text in package.yaml", file: "package.yaml",
			old: "    - id: web\n", changed: "    - id: web\n      when: \"\" # here\n",
			want: []string{"package.yaml: line %d: spec.components[0].when: is empty"}},
		{name: "a dotted key that reads two ways", file: "package.yaml",
			old: "  components:\n", changed: "    a.b:\n      type: string\n    a:\n      type: string\n  components:\n",
			want: []string{"package.yaml: invalid model: spec.inputs.a.b:"}, noLine: true},
		{name: "an expression under an empty key", file: "package.yaml",
			old: `"${ inputs.image.ref }"`, changed: `"${ inputs.image.ref }"` + "\n        " + `"": "${ inputs.imag }" # here`,
			want: []string{"package.yaml: line %d: ", "is no input of this document"}},
		{name: "a version in metadata", file: "package.yaml",
			old: "  version: v1.0.0\n", changed: "  version: bad # here\n",
			want: []string{"package.yaml: line %d: metadata.version:"}},
		{name: "a cycle stands on no one line", file: "package.yaml",
			old:     "  components:\n",
			changed: "  locals:\n    - name: a\n      expr: \"${ locals.b }\"\n    - name: b\n      expr: \"${ locals.a }\"\n  components:\n",
			want:    []string{"components cannot be ordered"}, noLine: true},
		{name: "a variable that hides inputs", file: "package.yaml",
			old: `"${ inputs.image.ref }"`, changed: `"${ cel.bind(inputs, {'port': 80}, inputs.port + true) }" # here`,
			want: []string{"package.yaml: line %d: "}, not: "is no input"},
		{name: "a misspelled kind", file: site, old: "kind: Model\n", changed: "kind: Modeel # here\n",
			want: []string{site + ": line %d: kind \"Modeel\" is not a package kind"}},
		{name: "an unsupported apiVersion", file: site, old: "apiVersion: launcher.gokure.dev/v1alpha1\nkind: Model\n",
			changed: "kind: Model\napiVersion: launcher.gokure.dev/v999 # here\n", want: []string{site + ": line %d: apiVersion"}},
		{name: "a document name with a space", file: site, old: "  name: site.example.org\n", changed: "  name: bad name # here\n",
			want: []string{site + ": line %d: metadata.name is required"}},
		{name: "a path annotation outside the package", file: site, old: "  version: v1\n",
			changed: "  version: v1\n  annotations:\n    launcher.gokure.dev/path: ../outside.yaml # here\n",
			want:    []string{site + ": line %d: metadata.annotations"}},
		{name: "an example with an empty profile", file: "package.yaml", old: "  components:\n",
			changed: "  examples:\n    demo:\n      name: shop\n      profile: \"\" # here\n  components:\n",
			want:    []string{"package.yaml: line %d: spec.examples.demo.profile: is required"}},
		{name: "a key that reads as a line number", file: site, old: "  inputs:\n",
			changed: "  inputs:\n    \"line 10: \":\n      types: [~] # here\n",
			want:    []string{site + ": line %d: invalid model: spec.inputs.line 10: .types[0]: is null"}},
		{name: "a misspelled component type in a model", file: site, old: "      type: webservice@v1\n",
			changed: "      type: webservce@v1 # here\n", is: oam.ErrTypeReferenceUnknown,
			want: []string{site + ": line %d: model: spec.components[0].type: unknown type reference"}},
		{name: "a misspelled trait type in a model", file: site, old: "        port: 8080\n",
			changed: "        port: 8080\n      traits:\n        - type: nosuch@v1 # here\n", is: oam.ErrTypeReferenceUnknown,
			want: []string{site + ": line %d: model: spec.components[0].traits[0].type: unknown type reference"}},
		{name: "a policy that names no component", file: "package.yaml",
			old: "  components:\n",
			changed: "  policies:\n    - name: order\n      type: dependency\n      properties:\n        rules:\n" +
				"          - component: wbe # here\n            dependsOn: [web]\n  components:\n",
			want:  []string{"package.yaml: line %d: package q.example.org: spec.policies[0].properties.rules[0].component: \"wbe\" is no id"},
			verbs: []string{"build"}},
		// What a build finds in a component after the expansion, and in an expression
		// while it expands.
		{name: "a misspelled component type", file: "package.yaml",
			old: "type: site.example.org@v1\n", changed: "type: webservce@v1 # here\n",
			want:  []string{`package.yaml: line %d: validating package q.example.org: component "shop-web": unknown type reference "webservce@v1"`},
			verbs: []string{"build"}, is: oam.ErrTypeReferenceUnknown},
		{name: "a misspelled component type after entries that move", file: "package.yaml",
			old: "    - id: web\n      type: site.example.org@v1\n",
			changed: "    - id: zz\n      type: webservice@v1\n      properties: {image: \"nginx:1\"}\n" +
				"    - id: off\n      when: \"${ false }\"\n      type: webservice@v1\n      properties: {image: \"nginx:1\"}\n" +
				"    - id: web\n      type: webservce@v1 # here\n",
			want:  []string{`package.yaml: line %d: validating package q.example.org: component "shop-web": unknown type reference`},
			verbs: []string{"build"}, is: oam.ErrTypeReferenceUnknown},
		{name: "a misspelled trait type after a trait left out", file: "package.yaml",
			old: placeEntry, changed: placeTraits +
				"        - type: force-replace@v1\n          when: \"${ false }\"\n        - type: nosuch@v1 # here\n",
			want:  []string{`package.yaml: line %d: validating package q.example.org: component "shop-web" trait[0]: unknown type reference`},
			verbs: []string{"build"}, is: oam.ErrTypeReferenceUnknown},
		{name: "a misspelled property", file: "package.yaml",
			old: placeEntry, changed: placeService + "        prt: 8080 # here\n",
			want:  []string{`package.yaml: line %d: validating package q.example.org: component "shop-web" (type "webservice"): properties: unsupported field "prt"`},
			verbs: []string{"build"}, property: true},
		// A webservice refuses these itself when the expansion asks it for its
		// outputs: what its property schema states is told by the schema check, at
		// the property's line, and what only the webservice knows at the entry's.
		{name: "a property of a wrong type", file: "package.yaml",
			old: placeEntry, changed: placeService + "        port: web # here\n",
			want:  []string{`package.yaml: line %d: package q.example.org: component "shop-web" (type "webservice"): properties.port: expected integer, got string`},
			verbs: []string{"build"}, property: true},
		{name: "a nested property of a wrong type", file: "package.yaml",
			old: placeEntry, changed: placeService + "        env:\n          - name: [A] # here\n",
			want:  []string{`package.yaml: line %d: `, `properties.env[0].name: expected string`},
			verbs: []string{"build"}, property: true},
		{name: "a property outside its allowed set", file: "package.yaml",
			old: placeEntry, changed: placeService + "        imagePullPolicy: Sometimes # here\n",
			want:  []string{`package.yaml: line %d: `, `properties.imagePullPolicy: value not in allowed set [Always IfNotPresent Never]`},
			verbs: []string{"build"}, property: true, not: "Sometimes"},
		{name: "a property behind a feature gate", file: "package.yaml",
			old: placeEntry, changed: placeService + "        initContainers:\n          - name: setup\n" +
				"            image: \"busybox:1.36\"\n            restartPolicy: Never # here\n",
			want: []string{`package.yaml: line %d: validating package q.example.org: component "shop-web" (type "webservice"): ` +
				`properties.initContainers[0].restartPolicy: value "Never" requires the Kubernetes feature gate ContainerRestartRules`},
			verbs: []string{"build"}, property: true, version: "1.34"},
		{name: "a pod template property behind a feature gate", file: "package.yaml",
			old: placeEntry, changed: "type: deployment@v1\n      properties:\n        template:\n          spec:\n" +
				"            containers:\n              - name: web\n                image: \"${ inputs.image.ref }\"\n" +
				"                restartPolicy: Always # here\n",
			want: []string{`package.yaml: line %d: `,
				`properties.template.spec.containers[0].restartPolicy: requires the Kubernetes feature gate ContainerRestartRules`},
			verbs: []string{"build"}, property: true, version: "1.34"},
		{name: "a missing required property", file: "package.yaml",
			old: placeEntry, changed: "type: webservice@v1\n      properties: # here\n        port: 8080\n",
			want:  []string{`package.yaml: line %d: `, `properties: "image" is required`},
			verbs: []string{"build"}, property: true},
		{name: "a required property missing from a list item", file: "package.yaml",
			old: placeEntry, changed: placeService + "        env:\n          - value: x # here\n",
			want:  []string{`package.yaml: line %d: `, `properties.env[0]: "name" is required`},
			verbs: []string{"build"}, property: true},
		{name: "a wrong type under a list an expression gives", file: "package.yaml",
			old: placeEntry, changed: placeService + "        env: \"${ [{'name': 1}] }\"\n",
			want:  []string{`package.yaml: package q.example.org: `, `properties.env[0].name: expected string`},
			verbs: []string{"build"}, property: true, noLine: true},
		{name: "a port from an input", file: "package.yaml",
			old: "  components:\n    - id: web\n      " + placeEntry,
			changed: "    host:\n      type: string\n      default: hunter2\n  components:\n    - id: web\n      " +
				placeService + "        port: \"${ inputs.host }\" # here\n",
			want:  []string{`package.yaml: line %d: `, `properties.port: expected integer, got string`},
			verbs: []string{"build"}, property: true, not: "hunter2"},
		// A label key with dots is not read through the expression beside it.
		{name: "a label beside one with text around a hole", file: "package.yaml",
			old: placeEntry, changed: placeService + "        topologySpreadConstraints:\n" +
				"          - maxSkew: 1\n            topologyKey: kubernetes.io/hostname\n            whenUnsatisfiable: ScheduleAnyway\n" +
				"            labelSelector:\n              matchLabels:\n" +
				"                app: \"v-${ 'demo' }\"\n                app.kubernetes.io/name: true # here\n",
			want:  []string{`package.yaml: line %d: `, `matchLabels.app.kubernetes.io/name: expected string`},
			verbs: []string{"build"}, property: true},
		{name: "a label beside one an input gives", file: "package.yaml",
			old: "  components:\n    - id: web\n      " + placeEntry,
			changed: "    name:\n      type: string\n      default: demo\n  components:\n    - id: web\n      " +
				placeService + "        topologySpreadConstraints:\n" +
				"          - maxSkew: 1\n            topologyKey: kubernetes.io/hostname\n            whenUnsatisfiable: ScheduleAnyway\n" +
				"            labelSelector:\n              matchLabels:\n" +
				"                app: \"${ inputs.name }\"\n                app.kubernetes.io/name: true # here\n",
			want:  []string{`package.yaml: line %d: `, `matchLabels.app.kubernetes.io/name: expected string`},
			verbs: []string{"build"}, property: true},
		{name: "a refusal only the component knows", file: "package.yaml",
			old: "- id: web\n      " + placeEntry, changed: "- id: web # here\n      " + placeService +
				"        env:\n          - {name: A, value: x, valueFrom: {fieldRef: {fieldPath: metadata.name}}}\n",
			want:  []string{`package.yaml: line %d: package q.example.org: spec.components[0]: spec.components entry "web": `, "mutually exclusive"},
			verbs: []string{"build"}},
		// A null where the last key is still to find could hold it as well as the
		// dotted key beside it, so the dotted key has not the line: the refusal of
		// a name has that of the document's first key.
		{name: "a null beside a dotted key of the same path", file: site,
			old: "metadata:\n  name: site.example.org\n  version: v1\n", changed: "metadata: null\nmetadata.name: site.example.org\n",
			want: []string{site + ": line 3: metadata.name is required"}},
		// The two examples read the same path for demo's profile, so that refusal
		// has no line.
		{name: "a null example beside one with a dot in its name", file: "package.yaml",
			old:     "  components:\n",
			changed: "  examples:\n    demo: null\n    demo.profile: # here\n      name: shop\n  components:\n",
			want: []string{"package.yaml: line %d: spec.examples.demo.profile.profile: is required",
				"package.yaml: spec.examples.demo.profile: is required"}},
		{name: "a trait property of a wrong type", file: "package.yaml",
			old: placeEntry, changed: placeTraits +
				"        - type: scaler@v1\n          properties:\n            maxReplicas: many # here\n",
			want:  []string{`package.yaml: line %d: validating package q.example.org: component "shop-web": trait "scaler": properties.maxReplicas:`},
			verbs: []string{"build"}, property: true},
		{name: "a property under a map an expression gives", file: "package.yaml",
			old: placeEntry, changed: placeService + "        resources: \"${ {'limitz': 1} }\"\n",
			want:  []string{`package.yaml: validating package`, `limitz`},
			verbs: []string{"build"}, property: true, noLine: true},
		{name: "a misspelled trait property after a trait left out", file: "package.yaml",
			old: placeEntry, changed: placeTraits +
				"        - type: scaler@v1\n          when: \"${ false }\"\n" +
				"        - type: force-replace@v1\n          properties:\n            enabled: true # here\n",
			want:  []string{`package.yaml: line %d: validating package q.example.org: component "shop-web": trait "force-replace": properties: unsupported field "enabled"`},
			verbs: []string{"build"}, property: true},
		{name: "two traits of one kind name no line", file: "package.yaml",
			old: placeEntry, changed: placeTraits +
				"        - type: force-replace@v1\n          when: \"${ false }\"\n" +
				"        - type: force-replace@v1\n          properties:\n            enabled: true\n",
			want:  []string{`package.yaml: validating package q.example.org: component "shop-web": trait "force-replace"`},
			verbs: []string{"build"}, property: true, noLine: true},
		// namedPeers can rewrite a peer list, so an element of a networkpolicy
		// list has the line of the list's key.
		{name: "a misspelled field of a rule", file: "package.yaml",
			old: placeEntry, changed: placeTraits +
				"        - type: networkpolicy@v1\n          properties:\n            ingress: # here\n              - ports: [{port: 80, proto: TCP}]\n",
			want:  []string{`package.yaml: line %d: validating package`, `unsupported field "proto"`},
			verbs: []string{"build"}, property: true},
		{name: "a misspelled field of a rule whose peers were rewritten", file: "package.yaml",
			old: placeEntry, changed: placeTraits +
				"        - type: networkpolicy@v1\n          properties:\n            ingress: # here\n              - from: [{component: web}]\n                ports: [{port: 80, proto: TCP}]\n",
			want:  []string{`package.yaml: line %d: validating package`, `unsupported field "proto"`},
			verbs: []string{"build"}, property: true},
		{name: "a part that an input does not have", file: "package.yaml",
			old: `"${ inputs.image.ref }"`, changed: `"${ inputs.image.reff }" # here`,
			want:  []string{"package.yaml: line %d: package q.example.org: evaluate spec.components[0].properties.image: no such key"},
			verbs: []string{"build"}},
		{name: "the same in a trait", file: "package.yaml",
			old: placeEntry, changed: placeTraits +
				"        - type: scaler@v1\n          properties:\n            replicas: \"${ inputs.image.reff }\" # here\n",
			want:  []string{"package.yaml: line %d: package q.example.org: evaluate spec.components[0].traits[0].properties.replicas: no such key"},
			verbs: []string{"build"}},
		{name: "the same in a condition", file: "package.yaml",
			old: "    - id: web\n", changed: "    - id: web\n      when: \"${ inputs.image.reff == '' }\" # here\n",
			want:  []string{"package.yaml: line %d: package q.example.org: evaluate spec.components[0].when: no such key"},
			verbs: []string{"build"}},
		{name: "a report of checks names no line", file: "package.yaml",
			old: "  components:\n",
			changed: "  checks:\n    - expr: \"${ false }\"\n      message: first\n" +
				"    - expr: \"${ inputs.image.reff == '' }\"\n      message: second\n  components:\n",
			want:  []string{"package.yaml: package q.example.org: first", "no such key"},
			verbs: []string{"build"}, noLine: true},
		{name: "one check that fails to evaluate", file: "package.yaml",
			old: "  components:\n",
			changed: "  checks:\n    - expr: \"${ inputs.image.reff == '' }\" # here\n" +
				"      message: first\n  components:\n",
			want:  []string{"package.yaml: line %d: package q.example.org: first", "no such key"},
			verbs: []string{"build"}},
		{name: "a written name that no component can have", file: "package.yaml",
			old: "    - id: web\n", changed: "    - id: web\n      name: BAD_NAME # here\n",
			want:  []string{"package.yaml: line %d: ", "not a valid DNS-1123 subdomain"},
			verbs: []string{"build"}},
		{name: "a name expression that gives no text", file: "package.yaml",
			old: "    - id: web\n", changed: "    - id: web\n      name: \"${ {'a': 1, 'b': 'x'}['a'] }\" # here\n",
			want:  []string{"package.yaml: line %d: ", "spec.components[0].name: must give a string"},
			verbs: []string{"build"}},
		{name: "a trait with no properties misses one", file: "package.yaml",
			old: placeEntry, changed: placeTraits + "        - type: security-context@v1 # here\n",
			want:  []string{`package.yaml: line %d: validating package`, `psaLevel`},
			verbs: []string{"build"}, property: true},
		{name: "a peer that names no entry", file: "package.yaml",
			old: "- id: web\n      " + placeEntry, changed: "- id: web # here\n      " + placeTraits +
				"        - type: networkpolicy@v1\n          properties:\n            ingress:\n" +
				"              - from:\n                  - component: typo\n",
			want:  []string{"package.yaml: line %d: package q.example.org", "from[0].component: not an id of spec.components"},
			verbs: []string{"build"}},
		{name: "a rule key that holds a bracket", file: "package.yaml",
			old: placeEntry, changed: placeTraits +
				"        - type: networkpolicy@v1\n          properties:\n            ingress: []\n            \"ingress[0]\": 1 # here\n",
			want:  []string{`package.yaml: line %d: validating package`, `ingress[0]`},
			verbs: []string{"build"}, property: true},
		// The model's own path is spec.components[0] too: the line is that of the
		// package's entry.
		{name: "a failure inside a model", file: site,
			old:     "        image: \"${ inputs.image }\"\n        port: 8080\n  outputs: {}\n",
			changed: "        image: \"${ {'a': inputs.image}['b'] }\"\n        port: 8080\n  outputs:\n    main: \"${ components.web.name }\"\n",
			want:    []string{`package.yaml: line 15: package q.example.org: spec.components[0]: spec.components entry "web":`, "no such key"},
			verbs:   []string{"build"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			files := map[string]string{"package.yaml": placePackage, site: placeModel}
			content, lines := marked(t, files[c.file], c.old, c.changed)
			files[c.file] = content
			got := errorsByVerb(files, c.version)
			for verb, err := range got {
				if c.verbs != nil && verb != "load" && !strings.Contains(strings.Join(c.verbs, " "), verb) {
					continue
				}
				if err == nil {
					t.Errorf("%s: no error", verb)
					continue
				}
				text := err.Error()
				for i, want := range c.want {
					if strings.Contains(want, "%d") {
						want = fmt.Sprintf(want, lines[i])
					}
					if !strings.Contains(text, want) {
						t.Errorf("%s: the error does not hold %q:\n%s", verb, want, text)
					}
				}
				if strings.Contains(text, "rewritten copy") {
					t.Errorf("%s: the error speaks of a copy:\n%s", verb, text)
				}
				if c.noLine && strings.Contains(text, "line ") {
					t.Errorf("%s: the error names a line:\n%s", verb, text)
				}
				if c.not != "" && strings.Contains(text, c.not) {
					t.Errorf("%s: the error holds %q:\n%s", verb, c.not, text)
				}
				if c.is != nil && !errors.Is(err, c.is) {
					t.Errorf("%s: the error does not match %v:\n%s", verb, c.is, text)
				}
				var pe *oam.PropertyError
				if c.property && !errors.As(err, &pe) {
					t.Errorf("%s: the error is no *oam.PropertyError:\n%s", verb, text)
				}
				if c.invalid && !errors.Is(err, model.ErrInvalid) {
					t.Errorf("%s: the error does not match model.ErrInvalid:\n%s", verb, text)
				}
			}
		})
	}
}

// TestTraitRefusalNamesLine: a refusal of a written trait has that trait's line
// where it is known which trait is meant (go-kure/launcher#2131).
func TestTraitRefusalNamesLine(t *testing.T) {
	const (
		expose   = "        - type: expose@v1 # here\n          properties: {hostnames: [a.example.org]}\n"
		noRoute  = "no IngressClass or Gateway class to expose on"
		secretDB = "        - type: secret@v1 # here\n          when: \"${ true }\"\n" +
			"          properties: {name: db, keys: [{key: password, env: PGPASSWORD}]}\n"
		secretAPI = "        - type: secret@v1\n          when: \"${ true }\"\n" +
			"          properties: {name: api, keys: [{key: token, env: TOKEN}]}\n"
		secretOff = "        - type: secret@v1\n          when: \"${ false }\"\n" +
			"          properties: {name: api, keys: [{key: token, env: TOKEN}]}\n"
		// Two traits of another kind that differ by a key that a values file
		// completes on a secret: the author wrote it here, so it tells them apart.
		stored = "        - type: external-secret@v1 # here\n          when: \"${ true }\"\n" +
			"          properties: {secretName: a, store: vault, data: [{secretKey: k}]}\n"
		storeless = "        - type: external-secret@v1\n          when: \"${ false }\"\n" +
			"          properties: {secretName: b, data: [{secretKey: k}]}\n"
		badName = "secrets: {db: {secretName: Bad_Name}}\n"
	)
	cases := []struct {
		name, traits, values, want string
		// noLine says which trait is meant is not known.
		noLine bool
	}{
		{name: "a refusal by a trait's rule", traits: expose, want: noRoute},
		{name: "two traits that the rule could refuse", traits: expose + expose, want: noRoute, noLine: true},
		{name: "a secret that the values complete", traits: secretDB, values: badName, want: "Bad_Name"},
		{name: "two secrets that the values complete", traits: secretDB + secretAPI, values: badName, want: "Bad_Name", noLine: true},
		// The values complete the one that is built, so its keys are those of
		// the one switched off too.
		{name: "a completed secret beside one switched off", traits: secretOff + secretDB, values: badName, want: "Bad_Name", noLine: true},
		{name: "another trait's own store", traits: stored + storeless, want: `trait "external-secret"`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			content, lines := marked(t, placePackage, placeEntry, placeTraits+c.traits)
			ctx := context.Background()
			pkg, err := Load(ctx, fstest.MapFS{
				"package.yaml":     {Data: []byte(content)},
				"models/site.yaml": {Data: []byte(placeModel)},
			})
			if err != nil {
				t.Fatal(err)
			}
			values := Values{Set: []string{"image=nginx:1.27"}}
			if c.values != "" {
				values.Files = files(c.values)
			}
			_, err = Build(ctx, BuildInput{Package: pkg, Name: "shop", Namespace: "shop", Values: values,
				Profile: ProfileSource{Name: "cluster.yaml", Profile: &oam.ClusterProfile{}}})
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("err = %v, want a refusal holding %q", err, c.want)
			}
			if c.noLine {
				if strings.Contains(err.Error(), "line ") {
					t.Errorf("the error names a line:\n%v", err)
				}
			} else if want := fmt.Sprintf("package.yaml: line %d: ", lines[0]); !strings.Contains(err.Error(), want) {
				t.Errorf("the error does not hold %q:\n%v", want, err)
			}
		})
	}
}

// writtenMark is the mark pkg/oam puts on the refusal of a written trait.
type writtenMark struct{ error }

func (writtenMark) BuiltAs() string { return "" }

func (m writtenMark) Unwrap() error { return m.error }

// A trait's rule may refuse with a transform error about another trait: the line
// is that of the trait the rule lowered.
func TestTraitRefusalOfARuleNamesItsOwnTrait(t *testing.T) {
	const trait = "        - type: expose@v1 # here\n          properties: {}\n"
	content, lines := marked(t, placePackage, placeEntry, placeTraits+trait+
		"    - id: other\n      "+placeService+"      traits:\n        - {type: expose@v1, properties: {}}\n")
	pkg, err := Load(context.Background(), fstest.MapFS{
		"package.yaml":     {Data: []byte(content)},
		"models/site.yaml": {Data: []byte(placeModel)},
	})
	if err != nil {
		t.Fatal(err)
	}
	written := []oam.Trait{{Type: "expose", Properties: map[string]any{}}}
	from := builtFrom{t: NewBuiltinTransformer(), pkg: pkg, ids: []string{"web", "other"}, app: &oam.Application{
		Spec: oam.ApplicationSpec{Components: []oam.Component{{Name: "web", Traits: written}, {Name: "other", Traits: written}}},
	}}
	refused := from.atTrait(&oam.LoweringError{
		Origin: oam.Origin{Component: "web", TraitType: "expose"},
		Cause:  writtenMark{&oam.TransformError{Component: "other", Trait: "expose", Cause: errors.New("no")}},
	})
	if want := fmt.Sprintf("package.yaml: line %d: ", lines[0]); !strings.Contains(refused.Error(), want) {
		t.Errorf("the error does not hold %q:\n%v", want, refused)
	}
}

// TestRefusalPrintsNoInputValue: the schema check refuses what an input gives
// without writing it (go-kure/launcher#2131).
func TestRefusalPrintsNoInputValue(t *testing.T) {
	cases := []struct{ name, value, written, want string }{
		{"a value outside the allowed set", "Tr0ub4dor", `        imagePullPolicy: "${ inputs.token }"`,
			"properties.imagePullPolicy: value not in allowed set [Always IfNotPresent Never]"},
		{"a number beyond 64 bits", "18446744073709551615", `        port: "${ uint(inputs.token) }"`,
			"properties.port: integer out of range (max 9223372036854775807)"},
		{"an unknown class alias", "Tr0ub4dor",
			"      traits:\n        - {type: pvc@v1, properties: {class: \"${ inputs.token }\", size: 1Gi, mountPath: /data}}",
			"properties.class: unknown class alias: write one of"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			content, _ := marked(t, placePackage, "  components:\n    - id: web\n      "+placeEntry,
				"    token:\n      type: string\n      default: \""+c.value+"\"\n  components:\n    - id: web\n      "+
					placeService+c.written+"\n")
			err := errorsByVerb(map[string]string{"package.yaml": content, "models/site.yaml": placeModel}, "")["build"]
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("want %q, got %v", c.want, err)
			}
			if strings.Contains(err.Error(), c.value) {
				t.Errorf("the error holds the value of the input:\n%v", err)
			}
		})
	}
}

func TestErrorNamesDefinitionLine(t *testing.T) {
	files := definitionFiles(t)
	var name string
	for n, content := range files {
		if strings.Contains(content, "kind: ComponentDefinition") {
			name = n
		}
	}
	content, lines := marked(t, files[name], "spec:\n", "# a comment\nspec:\n  emit: nothing # here\n")
	files[name] = content
	for verb, err := range errorsByVerb(files, "") {
		want := fmt.Sprintf("%s: line %d: field emit not found", name, lines[0])
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: want %q, got %v", verb, want, err)
		}
	}
}
