package kurel_test

import (
	"context"
	"errors"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/kurel"
	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/model"
)

// expand loads a package of one document with spec as its body and expands it for the
// application shop in the namespace apps.
func expand(t *testing.T, spec string, values ...string) (*kurel.Expansion, error) {
	t.Helper()
	return expandNamed(t, "shop", "apps", spec, values...)
}

func expandNamed(t *testing.T, name, namespace, spec string, values ...string) (*kurel.Expansion, error) {
	t.Helper()
	pkg := load(t, map[string]string{"package.yaml": packageHead + spec})
	var given kurel.Values
	for i, v := range values {
		given.Files = append(given.Files, kurel.ValuesFile{Name: "values-" + strconv.Itoa(i) + ".yaml", Data: []byte(v)})
	}
	return kurel.Expand(context.Background(), kurel.NewBuiltinTransformer(), pkg, name, namespace, given, kurel.ProfileSource{})
}

func componentNames(t *testing.T, got *kurel.Expansion) []string {
	t.Helper()
	var names []string
	for _, c := range got.Application.Spec.Components {
		names = append(names, c.Name)
	}
	return names
}

const shopSpec = `  inputs:
    replicas:
      type: integer
      default: 2
    database:
      type: object
      enabledByDefault: false
      properties:
        size:
          type: string
          default: 1Gi
    workers:
      type: array
      default: []
      items:
        type: object
        properties:
          name:
            type: string
            required: true
  locals:
    - name: image
      expr: "${ 'nginx:1.27' }"
  checks:
    - expr: "${ inputs.replicas > 0 }"
      message: "replicas must be at least 1"
  components:
    - id: store
      type: webservice@v1
      when: "${ inputs.database.enabled }"
      properties:
        image: "${ locals.image }"
        port: 5432
    - id: web
      type: webservice@v1
      properties:
        image: "${ locals.image }"
        port: 8080
        replicas: "${ inputs.replicas }"
        env:
          - name: BUILD
            value: "${ self.name }/${ self.namespace }/${ self.package.name }/${ self.package.version }"
    - id: worker
      name: "${ self.name }-${ string(w.name) }"
      type: worker@v1
      forEach:
        as: w
        in: "${ inputs.workers }"
      properties:
        image: "${ locals.image }"
        env:
          - name: WEB
            value: "${ components.web.service.name }"
  policies:
    - name: order
      type: dependency
      properties:
        rules:
          - component: web
            dependsOn:
              - store
          - component: worker
            dependsOn:
              - web
`

// A feature, when, forEach, a check and a dependency policy come to one Application,
// which Transform takes.
func TestExpand(t *testing.T) {
	got, err := expand(t, shopSpec, "database:\n  enabled: true\nworkers:\n  - name: mail\n  - name: report\n")
	if err != nil {
		t.Fatalf("Expand: %v", err)
	}
	env := func(name, value string) []any {
		return []any{map[string]any{"name": name, "value": value}}
	}
	worker := map[string]any{"image": "nginx:1.27", "env": env("WEB", "shop-web")}
	want := &oam.Application{
		APIVersion: oam.SupportedAPIVersion,
		Kind:       "Application",
		Metadata:   oam.Metadata{Name: "shop", Namespace: "apps"},
		Spec: oam.ApplicationSpec{
			Components: []oam.Component{
				{Name: "shop-store", Type: "webservice@v1", ID: "store", Properties: map[string]any{"image": "nginx:1.27", "port": 5432}},
				{Name: "shop-web", Type: "webservice@v1", ID: "web", Properties: map[string]any{
					"image": "nginx:1.27", "port": 8080, "replicas": int64(2),
					"env": env("BUILD", "shop/apps/hello.example.org/v1.0.0"),
				}},
				{Name: "shop-mail", Type: "worker@v1", ID: "worker", Properties: worker},
				{Name: "shop-report", Type: "worker@v1", ID: "worker", Properties: worker},
			},
			Policies: []oam.ApplicationPolicy{{Name: "order", Type: "dependency", Properties: map[string]any{"rules": []any{
				map[string]any{"component": "shop-web", "dependsOn": []any{"shop-store"}},
				map[string]any{"component": "shop-mail", "dependsOn": []any{"shop-web"}},
				map[string]any{"component": "shop-report", "dependsOn": []any{"shop-web"}},
			}}}, {Name: "reads", Type: "dependency", Properties: map[string]any{"rules": []any{
				// the worker reads web's Service, whatever the written policy says
				map[string]any{"component": "shop-mail", "dependsOn": []any{"shop-web"}},
				map[string]any{"component": "shop-report", "dependsOn": []any{"shop-web"}},
			}}}},
		},
	}
	if !reflect.DeepEqual(got.Application, want) {
		t.Errorf("application = %#v, want %#v", got.Application, want)
	}
	if _, err := kurel.NewBuiltinTransformer().Transform(got.Application, oam.TransformContext{}); err != nil {
		t.Errorf("Transform: %v", err)
	}
}

// A switched-off component is dropped from the policy, and a rule or a policy that is
// left with nothing goes with it.
func TestExpand_PolicyDropsWhatIsOff(t *testing.T) {
	got, err := expand(t, shopSpec)
	if err != nil {
		t.Fatalf("Expand: %v", err)
	}
	if want := []string{"shop-web"}; !reflect.DeepEqual(componentNames(t, got), want) {
		t.Errorf("components = %v, want %v", componentNames(t, got), want)
	}
	if len(got.Application.Spec.Policies) != 0 {
		t.Errorf("policies = %#v, want none", got.Application.Spec.Policies)
	}
}

func TestExpand_Refusals(t *testing.T) {
	one := func(entry string) string { return "  components:\n" + entry }
	web := `    - id: web
      type: webservice@v1
      properties:
        image: "nginx:1.27"
        port: 8080
`
	policy := func(body string) string { return one(web) + "  policies:\n    - name: order\n" + body }
	rules := func(component, dep string) string {
		return policy("      type: dependency\n      properties:\n        rules:\n          - component: " + component + "\n            dependsOn:\n              - " + dep + "\n")
	}
	order := "    - name: order\n      type: dependency\n      properties:\n        rules:\n          - component: web\n            dependsOn: [db]\n"
	tests := []struct {
		name string
		spec string
		want []string
	}{
		{"a model's self.application", one("    - id: web\n      name: \"${ self.application }\"\n      type: webservice@v1\n"), []string{"spec.components[0].name", "self.application"}},
		{"a file the package has not", one("    - id: web\n      name: \"${ files['a'] }\"\n      type: webservice@v1\n"), []string{"spec.components[0].name", "no data file \"a\""}},
		{"a platform question with no literal argument", one("    - id: web\n      name: \"${ platform.fact(self.name) }\"\n      type: webservice@v1\n"), []string{"spec.components[0].name", "literal string"}},
		{"no components", "  inputs: {}\n", []string{"spec.components", "at least one"}},
		{"a check with no message", one(web) + "  checks:\n    - expr: \"${ true }\"\n      message: \" \"\n", []string{"spec.checks[0].message", "is required"}},
		{"a check with a hole in its message", one(web) + "  checks:\n    - expr: \"${ true }\"\n      message: \"${ self.name }\"\n", []string{"spec.checks[0].message", "plain text"}},
		{"a type with no version", one("    - id: web\n      type: webservice\n"), []string{"spec.components[0].type"}},
		{"a name that is no DNS name", one("    - id: web\n      name: \"Web_1\"\n      type: webservice@v1\n"), []string{`"web"`, "DNS-1123"}},
		{"an id whose default name is no DNS name", one("    - id: web_app\n      type: webservice@v1\n"), []string{`"web_app"`, "DNS-1123"}},
		{"one name twice", one(web + "    - id: again\n      name: shop-web\n      type: webservice@v1\n"), []string{`"again"`, "earlier component"}},
		{"a policy with no name", one(web) + "  policies:\n    - type: dependency\n", []string{"spec.policies[0].name", "required"}},
		{"a policy name that is no DNS name", one(web) + "  policies:\n    - name: Bad_Name\n      type: dependency\n", []string{"spec.policies[0].name", "DNS-1123"}},
		{"one policy name twice", one(web+"    - id: db\n      type: webservice@v1\n") + "  policies:\n" + order + order, []string{"spec.policies[1].name", "twice"}},
		// one element, so that only the rule of the loop variable can refuse it
		{"a loop with no name", one("    - id: web\n      type: webservice@v1\n      forEach:\n        as: w\n        in: \"${ [1] }\"\n"), []string{"spec.components[0].name", `"web"`, "loop variable \"w\""}},
		{"a loop whose name does not hold its variable", one("    - id: web\n      name: \"${ self.name }-x\"\n      type: webservice@v1\n      forEach:\n        as: w\n        in: \"${ [1] }\"\n"), []string{"spec.components[0].name", `"web"`, "loop variable \"w\""}},
		{"two elements with one name", one("    - id: web\n      name: \"${ self.name }-${ string(w / 10) }\"\n      type: webservice@v1\n      forEach:\n        as: w\n        in: \"${ [1, 2] }\"\n"), []string{`"web"`, "earlier component"}},
		{"a dependency that is no text", policy("      type: dependency\n      properties:\n        rules:\n          - component: web\n            dependsOn:\n              - 5\n"), []string{"spec.policies[0].properties.rules[0].dependsOn[0]: want a component id"}},
		{"another policy type", policy("      type: placement\n"), []string{"spec.policies[0].type", "placement", "dependency"}},
		{"the components of a policy", policy("      type: dependency\n      properties:\n        components:\n          - web\n"), []string{"spec.policies[0].properties", "rules"}},
		{"an unknown id in a policy", rules("web", "db"), []string{"spec.policies[0].properties.rules[0].dependsOn[0]", `"db"`}},
		{"an unknown component in a policy", rules("db", "web"), []string{"spec.policies[0].properties.rules[0].component", `"db"`}},
		{"a component that depends on itself", rules("web", "web"), []string{"spec.policies[0].properties.rules[0].dependsOn[0]", "itself"}},
		{"all components off", one("    - id: web\n      when: \"${ false }\"\n      type: webservice@v1\n"), []string{"spec.components", "no entry"}},
		{"51 components", one("    - id: web\n      name: \"${ 'w-' + string(i) }\"\n      type: webservice@v1\n      forEach:\n        as: i\n        in: \"${ lists.range(51) }\"\n"), []string{"more than 50 components"}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := expand(t, test.spec)
			if err == nil {
				t.Fatalf("accepted, want a refusal holding %q", test.want)
			}
			for _, w := range append([]string{"package hello.example.org: "}, test.want...) {
				if !strings.Contains(err.Error(), w) {
					t.Errorf("refusal = %q, want it to hold %q", err, w)
				}
			}
			if strings.Contains(err.Error(), "model: ") || strings.Contains(err.Error(), "invalid model") {
				t.Errorf("refusal = %q, want no word of a model", err)
			}
		})
	}
}

func TestExpand_FiftyComponents(t *testing.T) {
	got, err := expand(t, "  components:\n    - id: web\n      name: \"${ 'w-' + string(i) }\"\n      type: webservice@v1\n      forEach:\n        as: i\n        in: \"${ lists.range(50) }\"\n")
	if err != nil {
		t.Fatalf("Expand: %v", err)
	}
	if n := len(got.Application.Spec.Components); n != 50 {
		t.Errorf("components = %d, want 50", n)
	}
}

// Every failing check is reported, each on a line that names the package.
func TestExpand_Checks(t *testing.T) {
	spec := `  checks:
    - expr: "${ false }"
      message: first
    - expr: "${ true }"
      message: second
    - expr: "${ self.name == 'other' }"
      message: third
  components:
    - id: web
      type: webservice@v1
`
	_, err := expand(t, spec)
	if err == nil {
		t.Fatal("accepted, want two failing checks")
	}
	want := "package hello.example.org: first (spec.checks[0])\npackage hello.example.org: third (spec.checks[2])"
	if err.Error() != want {
		t.Errorf("refusal = %q, want %q", err, want)
	}
}

func TestExpand_Names(t *testing.T) {
	spec := "  components:\n    - id: web\n      type: webservice@v1\n"
	for _, test := range []struct{ test, name, namespace, want string }{
		{"no name", "", "apps", "name"},
		{"a name that is no subdomain", "Shop", "apps", "name"},
		{"no namespace", "shop", "", "namespace"},
		{"a namespace that is no label", "shop", "a.b", "namespace"},
	} {
		t.Run(test.test, func(t *testing.T) {
			_, err := expandNamed(t, test.name, test.namespace, spec)
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Errorf("refusal = %v, want it to hold %q", err, test.want)
			}
		})
	}
}

func TestExpand_NoTransformer(t *testing.T) {
	pkg := load(t, map[string]string{"package.yaml": packageHead + packageBody})
	_, err := kurel.Expand(context.Background(), nil, pkg, "shop", "apps", kurel.Values{}, kurel.ProfileSource{})
	if err == nil || !strings.Contains(err.Error(), "no transformer") {
		t.Errorf("refusal = %v, want no transformer", err)
	}
}

// A compile refusal keeps the sentinel of the engine.
func TestExpand_ErrorsIs(t *testing.T) {
	_, err := expand(t, "  components:\n    - id: web\n      type: webservice\n")
	if !errors.Is(err, model.ErrInvalid) {
		t.Errorf("refusal = %v, want model.ErrInvalid", err)
	}
}

// A name computed from an input is not quoted back.
func TestExpand_NameRefusalQuotesNoInput(t *testing.T) {
	spec := "  inputs:\n    token:\n      type: string\n  components:\n    - id: web\n      name: \"${ inputs.token }\"\n      type: webservice@v1\n      properties:\n        image: \"nginx:1.27\"\n        port: 8080\n"
	for name, components := range map[string]string{
		"not a name": spec,
		"used twice": spec + "    - id: again\n      name: \"${ inputs.token }\"\n      type: webservice@v1\n",
	} {
		t.Run(name, func(t *testing.T) {
			token := "sentinel-token"
			if name == "not a name" {
				token = "Sentinel_Token"
			}
			_, err := expand(t, components, "token: "+token+"\n")
			if err == nil || !strings.Contains(err.Error(), "component name") {
				t.Fatalf("refusal = %v, want one about the component name", err)
			}
			if strings.Contains(err.Error(), token) {
				t.Errorf("refusal = %q, want the input value left out", err)
			}
		})
	}
}

// A failed evaluation names its reason and not the value an input gave it, in a check and in a
// property of a component.
func TestExpand_EvaluationErrorQuotesNoInput(t *testing.T) {
	const inputs = "  inputs:\n    token:\n      type: string\n  components:\n    - id: web\n      type: webservice@v1\n      properties:\n        port: 8080\n"
	for _, tc := range []struct{ name, spec, want string }{
		{"a check", inputs + "        image: \"nginx:1.27\"\n  checks:\n    - expr: \"${ {'a': 1}[inputs.token] > 0 }\"\n      message: \"the token is a known one\"\n", "spec.checks[0]"},
		{"a property", inputs + "        image: \"${ {'a': 'b'}[inputs.token] }\"\n", "spec.components[0].properties.image"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := expand(t, tc.spec, "token: sentinel-token\n")
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("refusal = %v, want one naming %s", err, tc.want)
			}
			if strings.Contains(err.Error(), "sentinel-token") {
				t.Errorf("refusal = %q, want the input value left out", err)
			}
		})
	}
}

// Expand leaves the order of the components to Transform, which refuses a cycle.
func TestExpand_DependencyCycleIsRefusedByTransform(t *testing.T) {
	entry := func(id string) string {
		return "    - id: " + id + "\n      type: webservice@v1\n      properties:\n        image: \"nginx:1.27\"\n        port: 8080\n"
	}
	rule := func(a, b string) string {
		return "          - component: " + a + "\n            dependsOn: [" + b + "]\n"
	}
	got, err := expand(t, "  components:\n"+entry("api")+entry("db")+"  policies:\n    - name: order\n      type: dependency\n      properties:\n        rules:\n"+rule("api", "db")+rule("db", "api"))
	if err != nil {
		t.Fatal(err)
	}
	_, err = kurel.NewBuiltinTransformer().Transform(got.Application, oam.TransformContext{})
	if err == nil || !strings.Contains(err.Error(), "circular dependency") {
		t.Errorf("Transform = %v, want a refused cycle", err)
	}
}

// A declared object the values write in part passes on what was written and the
// defaults, and no null for the rest.
func TestExpand_UnsetFieldsAreLeftOut(t *testing.T) {
	spec := `  inputs:
    limits:
      type: object
      properties:
        cpu:
          type: string
        memory:
          type: string
          default: 64Mi
  components:
    - id: web
      type: webservice@v1
      properties:
        image: "nginx:1.27"
        resources:
          limits: "${ inputs.limits }"
`
	got, err := expand(t, spec)
	if err != nil {
		t.Fatalf("Expand: %v", err)
	}
	want := map[string]any{"limits": map[string]any{"memory": "64Mi"}}
	if resources := got.Application.Spec.Components[0].Properties["resources"]; !reflect.DeepEqual(resources, want) {
		t.Errorf("resources = %#v, want %#v", resources, want)
	}
}
