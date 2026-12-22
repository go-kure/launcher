package shipped

import (
	"io/fs"
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin/registry"
	"github.com/go-kure/launcher/pkg/oam/definition"
	"github.com/go-kure/launcher/pkg/oam/model"
)

const ruleIdentity = "vmrule.operator.victoriametrics.com@v1beta1"

// builtinTransformer registers every built-in and declares its type identities, as a
// consumer does. A shipped model names built-in kinds, so the embedded set loads on it only.
func builtinTransformer(t *testing.T) *oam.Transformer {
	t.Helper()
	tr := registeredTransformer()
	if err := registry.DeclareTypes(tr); err != nil {
		t.Fatalf("DeclareTypes: %v", err)
	}
	return tr
}

// registeredTransformer registers every built-in and declares none of their identities.
func registeredTransformer() *oam.Transformer {
	tr := oam.NewTransformer(registry.ComponentHandlers(), nil)
	for _, r := range registry.ComponentLoweringRules() {
		tr.RegisterBuiltinComponentLowering(r)
	}
	for name, h := range registry.TraitHandlers() {
		tr.RegisterBuiltinTrait(name, h)
	}
	for name, h := range registry.PolicyHandlers() {
		tr.RegisterPolicy(name, h)
	}
	for _, r := range registry.TraitLoweringRules() {
		tr.RegisterBuiltinTraitLowering(r)
	}
	return tr
}

// shippedModel is a model of one shipped kind, so it registers only after the definitions.
const shippedModel = `apiVersion: launcher.gokure.dev/v1alpha1
kind: Model
metadata:
  name: alerts.acme.example
  version: v1
spec:
  celEnv: "1"
  outputs: {}
  components:
    - id: rule
      type: ` + ruleIdentity + `
      properties:
        groups:
          - name: g
            rules:
              - {alert: A, expr: "up == 0"}
`

func embeddedDefinitions(t *testing.T) fs.FS {
	t.Helper()
	sub, err := fs.Sub(content, "content/definitions")
	if err != nil {
		t.Fatal(err)
	}
	return sub
}

// copyOf returns a writable copy of a file system's files.
func copyOf(t *testing.T, fsys fs.FS) fstest.MapFS {
	t.Helper()
	out := fstest.MapFS{}
	err := fs.WalkDir(fsys, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := fs.ReadFile(fsys, path)
		out[path] = &fstest.MapFile{Data: data}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func wantError(t *testing.T, err error, want ...string) {
	t.Helper()
	if err == nil {
		t.Fatal("expected a refusal")
	}
	for _, w := range want {
		if !strings.Contains(err.Error(), w) {
			t.Errorf("the refusal does not hold %q: %v", w, err)
		}
	}
}

// TestEmbeddedContentLoads registers the embedded definitions on an empty Transformer: the
// kinds resolve by identity, and each is a shipped type by name and by identity.
func TestEmbeddedContentLoads(t *testing.T) {
	tr := builtinTransformer(t)
	set, err := Load(tr)
	if err != nil {
		t.Fatal(err)
	}
	// The shipped models: each identity resolves and is a shipped type.
	for _, m := range []struct{ name, identity, file string }{
		{"s3-access.launcher.gokure.dev", "s3-access.launcher.gokure.dev@v1", "model s3-access.yaml"},
		{"workload.launcher.gokure.dev", "workload.launcher.gokure.dev@v1", "model workload.yaml"},
		{"datastore.launcher.gokure.dev", "datastore.launcher.gokure.dev@v1", "model datastore.yaml"},
	} {
		if _, err := tr.ResolveComponentType(m.identity); err != nil {
			t.Errorf("%s: %v", m.identity, err)
		}
		wantError(t, set.Clash("", oam.TypeID{Name: m.name, Version: "v1"}), `"`+m.identity+`.0.0"`, m.file)
	}
	for _, c := range []struct{ name, identity string }{
		{"vm-rule", ruleIdentity},
		{"vm-pod-scrape", "vmpodscrape.operator.victoriametrics.com@v1beta1"},
		{"vm-service-scrape", "vmservicescrape.operator.victoriametrics.com@v1beta1"},
		{"vm-node-scrape", "vmnodescrape.operator.victoriametrics.com@v1beta1"},
		{"vm-probe", "vmprobe.operator.victoriametrics.com@v1beta1"},
		{"vm-static-scrape", "vmstaticscrape.operator.victoriametrics.com@v1beta1"},
		{"vm-scrape-config", "vmscrapeconfig.operator.victoriametrics.com@v1beta1"},
		{"vm-user", "vmuser.operator.victoriametrics.com@v1beta1"},
		{"volume-snapshot", "volumesnapshot.snapshot.storage.k8s.io@v1"},
		{"volume-snapshot-class", "volumesnapshotclass.snapshot.storage.k8s.io@v1"},
		{"nfd-node-feature-rule", "nodefeaturerule.nfd.k8s-sigs.io@v1alpha1"},
		{"mariadb-database", "database.k8s.mariadb.com@v1alpha1"},
		{"mariadb-user", "user.k8s.mariadb.com@v1alpha1"},
		{"mariadb-grant", "grant.k8s.mariadb.com@v1alpha1"},
		{"mariadb-connection", "connection.k8s.mariadb.com@v1alpha1"},
		{"mariadb-pointintimerecovery", "pointintimerecovery.k8s.mariadb.com@v1alpha1"},
		{"mariadb-externalmariadb", "externalmariadb.k8s.mariadb.com@v1alpha1"},
	} {
		id, err := tr.ResolveComponentType(c.identity)
		if err != nil {
			t.Errorf("%s: %v", c.identity, err)
			continue
		}
		wantError(t, set.Clash(c.name, oam.TypeID{}), `"`+c.name+`"`, "shipped by launcher")
		// A version with no pre-release is written in full in the refusal: v1 is v1.0.0.
		wantError(t, set.Clash("", id), `"`+id.Canonical().String()+`"`, "shipped by launcher")
	}
}

// embeddedFiles lists the *.yaml files of one embedded content directory: the ground truth for
// which files ship, read apart from the accessors under test.
func embeddedFiles(t *testing.T, dir string) []string {
	t.Helper()
	sub, err := fs.Sub(content, dir)
	if err != nil {
		t.Fatal(err)
	}
	names, err := yamlFiles(sub)
	if err != nil {
		t.Fatal(err)
	}
	if len(names) == 0 {
		t.Fatalf("%s embeds no file: the check below proves nothing", dir)
	}
	return names
}

// TestAccessorsRegisterWhatLoadRegisters (go-kure/launcher#1776): a consumer that registers the
// items Definitions and Models return, as their doc comments say, on its own transformer gets the
// types, identities and lowering rules that Load registers on another, and Set.Clash reads the
// keys the doc names.
func TestAccessorsRegisterWhatLoadRegisters(t *testing.T) {
	loaded := builtinTransformer(t)
	set, err := Load(loaded)
	if err != nil {
		t.Fatal(err)
	}

	defs, err := Definitions()
	if err != nil {
		t.Fatal(err)
	}
	models, err := Models()
	if err != nil {
		t.Fatal(err)
	}

	// The files, in load order, are the ones the embedded directories hold.
	var defFiles, modelFiles []string
	for _, d := range defs {
		defFiles = append(defFiles, d.File)
	}
	for _, m := range models {
		modelFiles = append(modelFiles, m.File)
	}
	if want := embeddedFiles(t, "content/definitions"); !slices.Equal(defFiles, want) {
		t.Errorf("definition files = %v, want %v", defFiles, want)
	}
	if want := embeddedFiles(t, "content/models"); !slices.Equal(modelFiles, want) {
		t.Errorf("model files = %v, want %v", modelFiles, want)
	}

	// The consumer's path: Register and MarkScopeTrusted per definition, then RegisterLazy per model.
	own := builtinTransformer(t)
	for _, d := range defs {
		if err := definition.Register(own, d.Handler); err != nil {
			t.Fatalf("definition %s: %v", d.File, err)
		}
		own.MarkScopeTrusted(d.Handler.TypeName())
	}
	rules := model.NewRegistry(own)
	for _, m := range models {
		if err := rules.RegisterLazy(m.Model, "shipped model "+m.File); err != nil {
			t.Fatalf("model %s: %v", m.File, err)
		}
	}

	for _, d := range defs {
		name := d.Handler.TypeName()
		// The content, read against a decode of the embedded file made apart from the accessor.
		indep, err := definition.LoadFS(embeddedDefinitions(t), d.File)
		if err != nil {
			t.Fatalf("definition %s: %v", d.File, err)
		}
		gotKind, gotScope := d.Handler.DeclaredKindScope()
		wantKind, wantScope := indep.DeclaredKindScope()
		if name != indep.TypeName() || d.Handler.Identity() != indep.Identity() || gotKind != wantKind || gotScope != wantScope ||
			!reflect.DeepEqual(d.Handler.PropertySchema(), indep.PropertySchema()) {
			t.Errorf("definition %s differs from a decode of its embedded file", d.File)
		}
		for label, tr := range map[string]*oam.Transformer{"Load": loaded, "accessors": own} {
			if _, ok := tr.ComponentHandlerFor(name); !ok {
				t.Errorf("%s: no handler for %q (%s)", label, name, d.File)
			}
		}
		gotLoad, errLoad := loaded.ResolveComponentType(d.Handler.Identity().String())
		gotOwn, errOwn := own.ResolveComponentType(d.Handler.Identity().String())
		if errLoad != nil || errOwn != nil || gotLoad != gotOwn {
			t.Errorf("%s: identity resolves to %v (%v) after Load and %v (%v) after the accessors", d.File, gotLoad, errLoad, gotOwn, errOwn)
		}
		wantError(t, set.Clash(name, oam.TypeID{}), `"`+name+`"`, "definition "+d.File)
		wantError(t, set.Clash("", d.Handler.Identity()), "definition "+d.File)
	}
	for _, m := range models {
		key := m.Model.Key()
		// The content, read against a decode of the embedded file made apart from the accessor and
		// from the cache Load and Models share.
		data, err := fs.ReadFile(content, "content/models/"+m.File)
		if err != nil {
			t.Fatal(err)
		}
		indep, err := model.Load(data)
		if err != nil {
			t.Fatalf("model %s: %v", m.File, err)
		}
		if !reflect.DeepEqual(m.Model, indep) {
			t.Errorf("model %s differs from a decode of its embedded file", m.File)
		}
		for label, tr := range map[string]*oam.Transformer{"Load": loaded, "accessors": own} {
			if _, ok := tr.ComponentLoweringRuleFor(key); !ok {
				t.Errorf("%s: no lowering rule for %q (%s)", label, key, m.File)
			}
		}
		gotLoad, errLoad := loaded.ResolveComponentType(key)
		gotOwn, errOwn := own.ResolveComponentType(key)
		if errLoad != nil || errOwn != nil || gotLoad != gotOwn {
			t.Errorf("%s: %s resolves to %v (%v) after Load and %v (%v) after the accessors", m.File, key, gotLoad, errLoad, gotOwn, errOwn)
		}
		wantError(t, set.Clash("", m.Model.Identity()), "model "+m.File)
	}

	// Every lowering rule, the built-ins' and the shipped models', is the same set on both.
	got, want := own.LowerableTypes().ComponentTypes, loaded.LowerableTypes().ComponentTypes
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("lowering rules after the accessors = %v, after Load = %v", got, want)
	}
}

// TestModelsAreShared: the models are decoded once for the process, so every call returns the
// same read-only *model.Model, as Load shares them.
func TestModelsAreShared(t *testing.T) {
	first, err := Models()
	if err != nil {
		t.Fatal(err)
	}
	second, err := Models()
	if err != nil {
		t.Fatal(err)
	}
	if len(first) == 0 || len(first) != len(second) {
		t.Fatalf("Models returned %d then %d items", len(first), len(second))
	}
	for i := range first {
		if first[i].Model != second[i].Model {
			t.Errorf("%s: the second call decoded the model again", first[i].File)
		}
	}
}

// TestLoadNeedsDeclaredTypes: the shipped models name built-in kinds by identity, so Load on a
// transformer that registered the built-ins and did not declare their identities
// (registry.DeclareTypes) refuses, and the refusal names a model file and a kind it cannot
// resolve. It checks that shape, not which model or which kind: the models load in file name
// order, so the first one named changes whenever a model is added. The doc comment of Load and
// the README say so.
func TestLoadNeedsDeclaredTypes(t *testing.T) {
	_, err := Load(registeredTransformer())
	wantError(t, err, `shipped model "`, `unknown type reference "`)
	if !errors.Is(err, oam.ErrTypeReferenceUnknown) {
		t.Errorf("the refusal does not wrap ErrTypeReferenceUnknown: %v", err)
	}
}

// TestEmbeddedModelsCompile: Load registers the shipped models without compiling their
// expressions, so a model that does not compile would fail a user's first build and not the
// load. This is the proof that each embedded one compiles, with a control that one is embedded.
func TestEmbeddedModelsCompile(t *testing.T) {
	models, err := fs.Sub(content, "content/models")
	if err != nil {
		t.Fatal(err)
	}
	names, err := yamlFiles(models)
	if err != nil {
		t.Fatal(err)
	}
	if len(names) == 0 {
		t.Fatal("no model is embedded: the check below proves nothing")
	}
	for _, name := range names {
		data, err := fs.ReadFile(models, name)
		if err != nil {
			t.Fatal(err)
		}
		m, err := model.Load(data)
		if err != nil {
			t.Errorf("shipped model %s does not load: %v", name, err)
			continue
		}
		if _, err := model.Compile(m); err != nil {
			t.Errorf("shipped model %s does not compile: %v", name, err)
		}
	}
}

// badExpressionModel loads and registers, and does not compile.
const badExpressionModel = `apiVersion: launcher.gokure.dev/v1alpha1
kind: Model
metadata:
  name: broken.acme.example
  version: v1
spec:
  celEnv: "1"
  outputs: {}
  components:
    - id: cm
      type: configmap@v1
      properties:
        data:
          k: "${inputs.nosuch}"
`

// TestLoadModelDecodesOnce: a model decoded once is the one every later load reads, and a text
// that does not load is refused every time, never kept.
func TestLoadModelDecodesOnce(t *testing.T) {
	first, err := loadModel([]byte(shippedModel))
	if err != nil {
		t.Fatal(err)
	}
	second, err := loadModel([]byte(shippedModel))
	if err != nil {
		t.Fatal(err)
	}
	if first != second {
		t.Error("the second load decoded the model again")
	}
	for i := 0; i < 2; i++ {
		if _, err := loadModel([]byte("kind: Model\n")); err == nil {
			t.Fatalf("load %d of a text that is no model was accepted", i+1)
		}
	}
}

// TestShippedModelCompilesAtFirstUse: a shipped model registers without compiling, so a
// compile error appears at the first build that uses it, and names the shipped file.
func TestShippedModelCompilesAtFirstUse(t *testing.T) {
	tr := builtinTransformer(t)
	if _, err := LoadFS(tr, fstest.MapFS{}, fstest.MapFS{"broken.yaml": {Data: []byte(badExpressionModel)}}, fstest.MapFS{}); err != nil {
		t.Fatalf("the model registers, it is the first use that compiles: %v", err)
	}
	app := &oam.Application{
		APIVersion: oam.SupportedAPIVersion, Kind: "Application",
		Metadata: oam.Metadata{Name: "shop", Namespace: "demo"},
		Spec: oam.ApplicationSpec{Components: []oam.Component{
			{Name: "orders", Type: "broken.acme.example@v1", Properties: map[string]any{}},
		}},
	}
	_, err := tr.Transform(app, oam.TransformContext{Namespace: "demo"})
	wantError(t, err, "shipped model broken.yaml", "nosuch")
}

// TestShippedDefinitionClash: the same authored name or the same identity is a clash and
// names the shipped file; another name over another version, an unrelated type and a Set
// that ships nothing are not.
func TestShippedDefinitionClash(t *testing.T) {
	set, err := Load(builtinTransformer(t))
	if err != nil {
		t.Fatal(err)
	}
	wantError(t, set.Clash("vm-rule", oam.TypeID{Name: "other.example", Version: "v1"}), `"vm-rule"`, "definition vmrule.yaml")
	wantError(t, set.Clash("my-rule", oam.TypeID{Name: "vmrule.operator.victoriametrics.com", Version: "v1beta1"}), `"`+ruleIdentity+`"`, "definition vmrule.yaml")
	if err := set.Clash("my-rule", oam.TypeID{Name: "vmrule.operator.victoriametrics.com", Version: "v1"}); err != nil {
		t.Errorf("another version of a shipped kind is another type: %v", err)
	}
	if err := set.Clash("batch-job", oam.TypeID{Name: "batchjob.example.gokure.dev", Version: "v1alpha1"}); err != nil {
		t.Errorf("an unrelated type: %v", err)
	}
	var none *Set
	if err := none.Clash("vm-rule", oam.TypeID{}); err != nil {
		t.Errorf("a nil Set ships nothing: %v", err)
	}
}

// TestShippedModelClash: a shipped model loads after the definitions it names, and an
// application's model of the same identity is a clash naming the shipped file.
func TestShippedModelClash(t *testing.T) {
	tr := oam.NewTransformer(nil, nil)
	set, err := LoadFS(tr, embeddedDefinitions(t), fstest.MapFS{"alerts.yaml": {Data: []byte(shippedModel)}}, fstest.MapFS{})
	if err != nil {
		t.Fatal(err)
	}
	wantError(t, set.Clash("", oam.TypeID{Name: "alerts.acme.example", Version: "v1"}), `"alerts.acme.example@v1.0.0"`, "model alerts.yaml")
	if err := set.Clash("", oam.TypeID{Name: "alerts.acme.example", Version: "v2"}); err != nil {
		t.Errorf("another version of a shipped model is another type: %v", err)
	}
}

// TestShippedFilesRefuseAsAWhole: a pinned CRD that was changed, a model that does not
// load and a model that names a type nobody declares each refuse the load, naming the file.
func TestShippedFilesRefuseAsAWhole(t *testing.T) {
	t.Run("changed CRD", func(t *testing.T) {
		defs := copyOf(t, embeddedDefinitions(t))
		defs["crds/vmrules.yaml"].Data = append(defs["crds/vmrules.yaml"].Data, '#')
		_, err := LoadFS(oam.NewTransformer(nil, nil), defs, fstest.MapFS{}, fstest.MapFS{})
		wantError(t, err, `shipped definition "vmrule.yaml"`, "sha256")
	})
	t.Run("bad model", func(t *testing.T) {
		_, err := LoadFS(oam.NewTransformer(nil, nil), embeddedDefinitions(t), fstest.MapFS{"bad.yaml": {Data: []byte("kind: Model\n")}}, fstest.MapFS{})
		wantError(t, err, `shipped model "bad.yaml"`)
	})
	t.Run("model naming an undeclared type", func(t *testing.T) {
		_, err := LoadFS(oam.NewTransformer(nil, nil), fstest.MapFS{}, fstest.MapFS{"alerts.yaml": {Data: []byte(shippedModel)}}, fstest.MapFS{})
		wantError(t, err, `shipped model "alerts.yaml"`, ruleIdentity)
	})
	t.Run("twice the same type", func(t *testing.T) {
		defs := copyOf(t, embeddedDefinitions(t))
		defs["again.yaml"] = defs["vmrule.yaml"]
		_, err := LoadFS(oam.NewTransformer(nil, nil), defs, fstest.MapFS{}, fstest.MapFS{})
		wantError(t, err, `shipped definition "vmrule.yaml"`)
	})
}

// TestDatastoreKindsResolve: the data store model (go-kure/launcher#1755) is the first shipped
// model whose parts are a StatefulSet, a Service and a PodDisruptionBudget, and no model or test
// used those kinds before. Each full identity a part writes resolves, and a one-part model of
// each registers and builds, so a part type that does not resolve fails here and not at a
// user's first build.
func TestDatastoreKindsResolve(t *testing.T) {
	kinds := []struct{ identity, props string }{
		{"statefulset.apps@v1", `{selector: {matchLabels: {a: b}}, template: {metadata: {labels: {a: b}}, spec: {containers: [{name: c, image: "reg/x:1"}]}}}`},
		{"service@v1", `{ports: [{port: 80}]}`},
		{"poddisruptionbudget.policy@v1", `{minAvailable: 1, selector: {matchLabels: {a: b}}}`},
		{"configmap@v1", `{data: {k: v}}`},
	}
	for _, k := range kinds {
		t.Run(k.identity, func(t *testing.T) {
			tr := builtinTransformer(t)
			if _, err := tr.ResolveComponentType(k.identity); err != nil {
				t.Fatalf("%s does not resolve: %v", k.identity, err)
			}
			model := `apiVersion: launcher.gokure.dev/v1alpha1
kind: Model
metadata:
  name: probe.acme.example
  version: v1
spec:
  celEnv: "1"
  outputs: {}
  components:
    - id: p
      type: ` + k.identity + `
      properties: ` + k.props + "\n"
			if _, err := LoadFS(tr, fstest.MapFS{}, fstest.MapFS{"probe.yaml": {Data: []byte(model)}}, fstest.MapFS{}); err != nil {
				t.Fatalf("a model with a %s part does not register: %v", k.identity, err)
			}
			app := &oam.Application{
				APIVersion: oam.SupportedAPIVersion, Kind: "Application",
				Metadata: oam.Metadata{Name: "shop", Namespace: "demo"},
				Spec: oam.ApplicationSpec{Components: []oam.Component{
					{Name: "orders", Type: "probe.acme.example@v1", Properties: map[string]any{}},
				}},
			}
			if _, err := tr.Transform(app, oam.TransformContext{Namespace: "demo"}); err != nil {
				t.Errorf("a model with a %s part does not build: %v", k.identity, err)
			}
		})
	}
}
