package model_test

import (
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/model"
)

// These tests pin `spec.checks` of a model and of a trait (go-kure/launcher#2072): a check
// that is not true fails the build with the author's message.

// checkedModel is a model of one ConfigMap with the given inputs, locals and checks.
func checkedModel(body string) string {
	return "apiVersion: launcher.gokure.dev/v1alpha1\nkind: Model\nmetadata:\n  name: webapp.acme.example\n  version: v1\n" +
		"spec:\n  outputs: {}\n" + body +
		"  components:\n    - id: cfg\n      type: configmap@v1\n      properties: {data: {k: v}}\n"
}

// webappKey is the registry key of the model, the version in its canonical form.
const webappKey = webappType + ".0.0"

func checkedBuild(t *testing.T, doc string, props map[string]any) error {
	t.Helper()
	tr, _ := registered(t, doc)
	_, err := objects(t, tr, []oam.Component{{Name: "web", Type: webappType, Properties: props}}, nil)
	return err
}

// requireText requires err to read exactly prefix + the lines, one per line, followed by
// what the engine appends after a rule's error.
func requireLines(t *testing.T, err error, lines ...string) {
	t.Helper()
	if err == nil {
		t.Fatal("the build was accepted")
	}
	want := strings.Join(lines, "\n")
	got := err.Error()
	_, got, ok := strings.Cut(got, `lowering component "web" (type "`+webappKey+`") in document "shop" (kind "Application"): `)
	if !ok {
		t.Fatalf("no component prefix in %q", err)
	}
	got, _, _ = strings.Cut(got, "\n  round ")
	if got != want {
		t.Fatalf("error text\n got: %s\nwant: %s", got, want)
	}
}

const twoChecks = `  inputs:
    mode: {type: string, default: service}
    port: {type: integer}
  checks:
    - expr: "${ inputs.mode != 'worker' }"
      message: worker mode is not offered
    - expr: "${ inputs.mode == 'worker' || inputs.port != null }"
      message: |
        port is required
        in service mode
`

func TestChecks_EveryFailingCheckIsOneLine(t *testing.T) {
	prefix := "model " + webappKey + `: component "web": `
	requireLines(t, checkedBuild(t, checkedModel(twoChecks), nil),
		prefix+"port is required in service mode (spec.checks[1])")
	requireLines(t, checkedBuild(t, checkedModel(twoChecks), map[string]any{"mode": "worker"}),
		prefix+"worker mode is not offered (spec.checks[0])")
	if err := checkedBuild(t, checkedModel(twoChecks), map[string]any{"port": 80}); err != nil {
		t.Fatalf("passing checks refused: %v", err)
	}
	// The second check reads an optional input bare: null is no true.
	both := checkedModel(`  inputs:
    port: {type: integer}
    flag: {type: boolean}
  checks:
    - {expr: "${ inputs.port != null }", message: first}
    - {expr: "${ inputs.flag }", message: second}
    - {expr: "${ true }", message: third}
`)
	requireLines(t, checkedBuild(t, both, nil),
		prefix+"first (spec.checks[0])", prefix+"second (spec.checks[1])")
}

func TestChecks_ReadSelfAndLocals(t *testing.T) {
	doc := checkedModel(`  locals:
    - {name: n, expr: "${ self.name }"}
  checks:
    - {expr: "${ locals.n == 'other' && self.name == 'other' }", message: name the component other}
`)
	requireLines(t, checkedBuild(t, doc, nil),
		"model "+webappKey+`: component "web": name the component other (spec.checks[0])`)
}

func TestChecks_EvaluationErrorFails(t *testing.T) {
	doc := checkedModel(`  inputs:
    labels: {type: object, default: {}}
  checks:
    - {expr: "${ inputs.labels.team == 'a' }", message: team a only}
`)
	err := checkedBuild(t, doc, nil)
	if err == nil {
		t.Fatal("the build was accepted")
	}
	for _, want := range []string{`component "web": team a only (spec.checks[0]): `, "no such key: team"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("error %q lacks %q", err, want)
		}
	}
}

// failingLocal fails when the user left size out, which is also what the check asks for.
const failingLocal = `  inputs:
    size: {type: string}
  locals:
    - {name: bytes, expr: "${ string(quantity(inputs.size)) }"}
`

func TestChecks_FailingLocalKeepsTheMessage(t *testing.T) {
	doc := checkedModel(failingLocal + `  checks:
    - {expr: "${ inputs.size != null }", message: size is required}
`)
	err := checkedBuild(t, doc, nil)
	if err == nil {
		t.Fatal("the build was accepted")
	}
	_, got, _ := strings.Cut(err.Error(), `): `)
	got, _, _ = strings.Cut(got, "\n  round ")
	lines := strings.Split(got, "\n")
	prefix := "model " + webappKey + `: component "web": `
	if len(lines) != 2 || lines[0] != prefix+"size is required (spec.checks[0])" ||
		!strings.HasPrefix(lines[1], prefix) || !strings.Contains(lines[1], "spec.locals[0].expr") {
		t.Fatalf("want the check's message and then the local's error, got:\n%s", got)
	}
}

func TestChecks_FailingLocalAloneWhenTheCheckReadsIt(t *testing.T) {
	plain := checkedModel(failingLocal)
	doc := checkedModel(failingLocal + `  checks:
    - {expr: "${ locals.bytes != '' }", message: size is required}
`)
	before, after := checkedBuild(t, plain, nil), checkedBuild(t, doc, nil)
	if before == nil || after == nil {
		t.Fatalf("accepted: %v / %v", before, after)
	}
	if after.Error() != before.Error() {
		t.Fatalf("a check that reads the failed local changed the error\n got: %s\nwant: %s", after, before)
	}
}

func TestChecks_QueryFails(t *testing.T) {
	// A model that publishes nothing answers the output query without a render, so it publishes.
	doc := strings.Replace(checkedModel("  checks:\n    - {expr: \"${ false }\", message: never}\n"),
		"  outputs: {}\n", "  outputs: {config: \"${ components.cfg.name }\"}\n", 1)
	_, reg := registered(t, doc)
	comp := &oam.Component{Name: "web", Type: webappKey}
	lctx := oam.LoweringContext{Component: comp, Namer: oam.NewNameAllocator()}
	want := "model " + webappKey + `: component "web": never (spec.checks[0])`
	_, err := reg.Rule(webappKey).Outputs(comp, lctx)
	if err == nil || err.Error() != want {
		t.Fatalf("Outputs: %v, want %s", err, want)
	}
	_, err = reg.Rule(webappKey).EndpointsNamed(comp, lctx)
	if err == nil || err.Error() != want {
		t.Fatalf("EndpointsNamed: %v, want %s", err, want)
	}

	// With nothing published the output query renders nothing, so it runs no check.
	_, reg = registered(t, checkedModel("  checks:\n    - {expr: \"${ false }\", message: never}\n"))
	decls, err := reg.Rule(webappKey).Outputs(comp, lctx)
	if err != nil || decls != nil {
		t.Fatalf("Outputs of a model that publishes nothing: %v, %v", decls, err)
	}
}

// nestedChecked registers a model whose check always fails and a model that emits it as its entry "db",
// with the given extra lines of that entry.
func nestedChecked(t *testing.T, entry string) (*oam.Transformer, *model.Registry, *model.Model) {
	t.Helper()
	inner := strings.Replace(checkedModel("  checks:\n    - {expr: \"${ false }\", message: never}\n"),
		"webapp.acme.example", "inner.acme.example", 1)
	inner = strings.Replace(inner, "  outputs: {}\n", "  outputs: {config: \"${ components.cfg.name }\"}\n", 1)
	tr, reg := registered(t, inner)
	m, err := model.Load([]byte("apiVersion: launcher.gokure.dev/v1alpha1\nkind: Model\nmetadata:\n  name: webapp.acme.example\n  version: v1\n" +
		"spec:\n  outputs: {}\n  components:\n    - id: db\n      type: " + innerType + "\n      properties: {}\n" + entry))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if err := reg.Register(m); err != nil {
		t.Fatalf("Register: %v", err)
	}
	return tr, reg, m
}

const nestedRefusal = `model inner.acme.example@v1.0.0: component "web" (part "web-db"): never (spec.checks[0])`

// An entry with forEach is not asked for outputs, so its checks first run in the endpoint query.
func TestChecks_NestedEndpointQueryNamesTheAuthoredComponent(t *testing.T) {
	_, reg, _ := nestedChecked(t, "      forEach: {as: item, in: \"${ ['a'] }\"}\n")
	comp := &oam.Component{Name: "web", Type: webappKey}
	lctx := oam.LoweringContext{Component: comp, Namer: oam.NewNameAllocator()}
	_, err := reg.Rule(webappKey).EndpointsNamed(comp, lctx)
	if err == nil || err.Error() != nestedRefusal {
		t.Fatalf("EndpointsNamed: %v, want %s", err, nestedRefusal)
	}
}

// Expand and ManifestInlines ask a model they emit for its outputs, and that renders it.
func TestChecks_NestedExpandNamesTheAuthoredComponent(t *testing.T) {
	tr, _, m := nestedChecked(t, "")
	c, err := model.Compile(m)
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}
	sc := model.ModelScope(m, nil, "web", "shop")
	named := func(id string) (string, error) { return "web-" + id, nil }
	if _, err := c.Expand(tr, sc, nil, named); err == nil || err.Error() != nestedRefusal {
		t.Errorf("Expand: %v, want %s", err, nestedRefusal)
	}
	if _, err := c.ManifestInlines(tr, sc, nil, named, 0); err == nil || err.Error() != nestedRefusal {
		t.Errorf("ManifestInlines: %v, want %s", err, nestedRefusal)
	}
}

// A trait document is loaded by the same shape rules.
func TestChecks_LoadTrait(t *testing.T) {
	_, err := model.LoadTrait([]byte(traitHeader + `  checks:
    - {expr: "${ true }"}
  carrierTraits:
    - id: stamp
      type: metadata.launcher.gokure.dev@v1
      properties: {labels: {a: b}}
`))
	if err == nil || !strings.Contains(err.Error(), "spec.checks[0].message") {
		t.Fatalf("got %v, want a refusal naming spec.checks[0].message", err)
	}
}

func TestChecks_Load(t *testing.T) {
	for name, tc := range map[string]struct{ check, want string }{
		"no expr":        {"{message: m}", "spec.checks[0].expr"},
		"no message":     {`{expr: "${ true }"}`, "spec.checks[0].message"},
		"blank message":  {`{expr: "${ true }", message: " "}`, "spec.checks[0].message"},
		"holed message":  {`{expr: "${ true }", message: "a ${ self.name }"}`, "spec.checks[0].message"},
		"text expr":      {`{expr: "true", message: m}`, "spec.checks[0].expr"},
		"mixed expr":     {`{expr: "a ${ true }", message: m}`, "spec.checks[0].expr"},
		"not boolean":    {`{expr: "${ 'yes' }", message: m}`, "spec.checks[0].expr"},
		"unknown local":  {`{expr: "${ locals.none }", message: m}`, "spec.checks[0].expr"},
		"reads an entry": {`{expr: "${ components.cfg.name == 'x' }", message: m}`, "spec.checks[0].expr"},
		"unknown field":  {`{expr: "${ true }", message: m, when: x}`, "when"},
	} {
		t.Run(name, func(t *testing.T) {
			m, err := model.Load([]byte(checkedModel("  checks:\n    - " + tc.check + "\n")))
			if err == nil {
				tr := expandTransformer(t)
				err = model.NewRegistry(tr).Register(m)
			}
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v, want a refusal naming %s", err, tc.want)
			}
		})
	}
}

func TestChecks_Trait(t *testing.T) {
	tr, _ := registeredTrait(t, traitHeader+`  inputs:
    tier: {type: string}
  checks:
    - {expr: "${ inputs.tier != null }", message: tier is required}
  carrierTraits:
    - id: stamp
      type: metadata.launcher.gokure.dev@v1
      properties: {labels: {a: b}}
`)
	_, err := objects(t, tr, stamped("web", nil), nil)
	want := "trait " + stampType + `.0.0: component "web": tier is required (spec.checks[0])`
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("got %v, want %s", err, want)
	}
	if _, err := objects(t, tr, stamped("web", map[string]any{"tier": "db"}), nil); err != nil {
		t.Fatalf("passing check refused: %v", err)
	}
}

// Expand names the document and the component too, without a rule around it.
func TestChecks_Expand(t *testing.T) {
	m, err := model.Load([]byte(checkedModel("  checks:\n    - {expr: \"${ false }\", message: never}\n")))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	c, err := model.Compile(m)
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}
	_, err = c.Expand(expandTransformer(t), model.ModelScope(m, nil, "web", "shop"), nil,
		func(id string) (string, error) { return "web-" + id, nil })
	want := "model " + webappKey + `: component "web": never (spec.checks[0])`
	if err == nil || err.Error() != want {
		t.Fatalf("Expand: %v, want %s", err, want)
	}
}

// A build limit is not a failing check: it stops the run and stays what errors.Is finds.
func TestChecks_BuildLimitStops(t *testing.T) {
	doc := checkedModel(`  checks:
    - {expr: "${ lists.range(10000).map(a, lists.range(10000).map(b, a + b)).size() > 0 }", message: costly}
`)
	err := checkedBuild(t, doc, nil)
	if err == nil {
		t.Fatal("the build was accepted")
	}
	if !errors.Is(err, model.ErrCostLimit) && !errors.Is(err, model.ErrLimit) {
		t.Fatalf("errors.Is finds no build limit in %v", err)
	}
	if strings.Contains(err.Error(), "costly") {
		t.Fatalf("a build limit is reported as the check's failure: %v", err)
	}

	// What failed before the limit is still reported, and nothing runs after it.
	around := strings.Replace(doc, "  checks:\n", "  checks:\n    - {expr: \"${ false }\", message: before}\n", 1)
	around = strings.Replace(around, "message: costly}\n", "message: costly}\n    - {expr: \"${ false }\", message: after}\n", 1)
	err = checkedBuild(t, around, nil)
	if err == nil {
		t.Fatal("the build was accepted")
	}
	_, got, _ := strings.Cut(err.Error(), `(kind "Application"): `)
	got, _, _ = strings.Cut(got, "\n  round ")
	lines := strings.Split(got, "\n")
	prefix := "model " + webappKey + `: component "web": `
	if len(lines) != 2 || lines[0] != prefix+"before (spec.checks[0])" ||
		!strings.HasPrefix(lines[1], prefix) || !strings.Contains(lines[1], "spec.checks[1].expr") {
		t.Fatalf("want the failed check and then the limit, got:\n%s", got)
	}
	if !errors.Is(err, model.ErrCostLimit) && !errors.Is(err, model.ErrLimit) {
		t.Fatalf("errors.Is finds no build limit in %v", err)
	}
}

const costly = "${ lists.range(10000).map(a, lists.range(10000).map(b, a + b)).size() > 0 }"

// A check that hits a limit after a failed local still ends the run and stays a limit.
func TestChecks_BuildLimitAfterAFailingLocal(t *testing.T) {
	doc := checkedModel(failingLocal + `  checks:
    - {expr: "` + costly + `", message: costly}
    - {expr: "${ false }", message: after}
`)
	err := checkedBuild(t, doc, nil)
	if !errors.Is(err, model.ErrCostLimit) && !errors.Is(err, model.ErrLimit) {
		t.Fatalf("errors.Is finds no build limit in %v", err)
	}
	if !strings.Contains(err.Error(), "spec.locals[0].expr") || strings.Contains(err.Error(), "after") {
		t.Fatalf("want the local's error and the limit, and no later check:\n%s", err)
	}
}

// A local that hits a limit ends the run before any check.
func TestChecks_LocalThatHitsALimitStopsTheChecks(t *testing.T) {
	doc := checkedModel(`  locals:
    - {name: n, expr: "${ lists.range(10000).map(a, lists.range(10000).map(b, a + b)).size() }"}
  checks:
    - {expr: "${ false }", message: after}
`)
	err := checkedBuild(t, doc, nil)
	if !errors.Is(err, model.ErrCostLimit) && !errors.Is(err, model.ErrLimit) {
		t.Fatalf("errors.Is finds no build limit in %v", err)
	}
	if strings.Contains(err.Error(), "after") {
		t.Fatalf("a check ran after the limit:\n%s", err)
	}
}
