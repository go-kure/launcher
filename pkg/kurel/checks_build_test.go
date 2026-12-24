package kurel

import (
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/model"
)

// These tests hold the whole text of a package build that a `spec.checks` entry refuses
// (go-kure/launcher#2072): one line for each failing check, none twice, and every line
// names the component that the application wrote.

func checkDoc(name, body string) string {
	return "apiVersion: launcher.gokure.dev/v1alpha1\nkind: Model\nmetadata:\n  name: " + name +
		"\n  version: v1\nspec:\n" + body
}

const twoFailing = `  checks:
    - {expr: "${ false }", message: first}
    - {expr: "${ false }", message: second}
`

const onePart = `  components:
    - id: cfg
      type: configmap@v1
      properties: {data: {k: v}}
`

func checkedRender(t *testing.T, app string, models []string, traits ...string) error {
	t.Helper()
	tr := NewBuiltinTransformer()
	registry := model.NewRegistry(tr)
	// The traits first: a model may put one on its components.
	for _, d := range traits {
		tt, err := model.LoadTrait([]byte(d))
		if err != nil {
			t.Fatalf("model.LoadTrait: %v", err)
		}
		if err := registry.RegisterTrait(tt); err != nil {
			t.Fatalf("RegisterTrait: %v", err)
		}
	}
	for _, d := range models {
		m, err := model.Load([]byte(d))
		if err != nil {
			t.Fatalf("model.Load: %v", err)
		}
		if err := registry.Register(m); err != nil {
			t.Fatalf("Register: %v", err)
		}
	}
	parsed, err := oam.ParseWithExtraTypes([]byte(app), []string{"stamp.example.test@v1"}, tr.LowerableTypes())
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	_, err = Render(tr, RenderInput{Application: parsed, Profile: packageProfile(t)})
	return err
}

func requireWholeError(t *testing.T, err error, want string) {
	t.Helper()
	if err == nil {
		t.Fatal("the build was accepted")
	}
	if got := err.Error(); got != want {
		t.Fatalf("error text\n got: %q\nwant: %q", got, want)
	}
}

func TestChecks_WholeErrorModel(t *testing.T) {
	for name, outputs := range map[string]string{
		"without outputs": "  outputs: {}\n",
		"with outputs":    "  outputs:\n    config: \"${ components.cfg.name }\"\n",
	} {
		t.Run(name, func(t *testing.T) {
			err := checkedRender(t, oneComponent("web", "app.example.test@v1", "{}"),
				[]string{checkDoc("app.example.test", outputs+twoFailing+onePart)})
			requireWholeError(t, err, `transforming application: lowering component "web" (type "app.example.test@v1.0.0") in document "shop" (kind "Application"): `+
				`model app.example.test@v1.0.0: component "web": first (spec.checks[0])`+"\n"+
				`model app.example.test@v1.0.0: component "web": second (spec.checks[1])`)
		})
	}
}

const failingTrait = "apiVersion: launcher.gokure.dev/v1alpha1\nkind: Trait\nmetadata:\n  name: stamp.example.test\n  version: v1\n" +
	"spec:\n  supports: [\"*\"]\n" + twoFailing +
	"  carrierTraits:\n    - id: stamp\n      type: metadata.launcher.gokure.dev@v1\n      properties: {labels: {a: b}}\n"

// A trait that a model puts on its own component names the component of the application.
func TestChecks_WholeErrorTraitInsideAModel(t *testing.T) {
	parts := "  components:\n    - id: db\n      type: configmap@v1\n      properties: {data: {k: v}}\n" +
		"      traits:\n        - {type: stamp.example.test@v1, properties: {}}\n"
	err := checkedRender(t, oneComponent("web", "outer.example.test@v1", "{}"),
		[]string{checkDoc("outer.example.test", "  outputs: {}\n"+parts)}, failingTrait)
	requireWholeError(t, err, `transforming application: lowering trait "stamp.example.test@v1" on component "web" in document "shop" (kind "Application"): `+
		`trait stamp.example.test@v1.0.0: component "web" (part "web-db"): first (spec.checks[0])`+"\n"+
		`trait stamp.example.test@v1.0.0: component "web" (part "web-db"): second (spec.checks[1])`+"\n"+
		`  round 0: component/outer.example.test@v1.0.0 "web" -> [web-db]`)
}

func TestChecks_WholeErrorTrait(t *testing.T) {
	trait := failingTrait
	app := packageApp("  components:\n    - name: web\n      type: configmap@v1\n      properties: {data: {k: v}}\n" +
		"      traits:\n        - {type: stamp.example.test@v1, properties: {}}\n")
	requireWholeError(t, checkedRender(t, app, nil, trait),
		`transforming application: lowering trait "stamp.example.test@v1.0.0" on component "web" in document "shop" (kind "Application"): `+
			`trait stamp.example.test@v1.0.0: component "web": first (spec.checks[0])`+"\n"+
			`trait stamp.example.test@v1.0.0: component "web": second (spec.checks[1])`)
}

func TestChecks_WholeErrorModelInsideAModel(t *testing.T) {
	inner := checkDoc("inner.example.test", "  outputs:\n    config: \"${ components.cfg.name }\"\n"+twoFailing+onePart)
	outerParts := "  components:\n    - id: db\n      type: inner.example.test@v1\n      properties: {}\n"
	reading := outerParts + "    - id: reader\n      type: configmap@v1\n      properties: {data: {k: \"${ components.db.config.name }\"}}\n"
	lines := `model inner.example.test@v1.0.0: component "web" (part "web-db"): first (spec.checks[0])` + "\n" +
		`model inner.example.test@v1.0.0: component "web" (part "web-db"): second (spec.checks[1])`
	for name, tc := range map[string]struct{ parts, chain string }{
		"outer does not read it": {outerParts, ""},
		"outer reads it":         {reading, ""},
	} {
		t.Run(name, func(t *testing.T) {
			err := checkedRender(t, oneComponent("web", "outer.example.test@v1", "{}"),
				[]string{inner, checkDoc("outer.example.test", "  outputs: {}\n"+tc.parts)})
			requireWholeError(t, err, `transforming application: lowering component "web" (type "outer.example.test@v1.0.0") in document "shop" (kind "Application"): `+
				lines+tc.chain)
		})
	}
}
