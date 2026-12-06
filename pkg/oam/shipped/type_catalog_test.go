package shipped

import (
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
)

// These tests hold the level of every component type a client lists once the shipped content is
// loaded (go-kure/launcher#1871). The level is the one oam.LevelBaseKind and
// oam.LevelHigherLevelModel give the way the type is registered: a lowering rule (a built-in
// higher-level type or a shipped model) is a higher-level model, and a handler (a kind, or a
// shipped definition) is a base kind. The tests read the registration, not what each build does.

func shippedTransformer(t *testing.T) *oam.Transformer {
	t.Helper()
	tr := builtinTransformer(t)
	if _, err := Load(tr); err != nil {
		t.Fatalf("Load: %v", err)
	}
	return tr
}

func TestTypeCatalog_EveryComponentTypeStatesTheLevelOfItsRegistration(t *testing.T) {
	tr := shippedTransformer(t)
	listed := 0
	for _, e := range tr.TypeCatalog() {
		if e.Position != oam.PositionComponent {
			continue
		}
		listed++
		want := oam.LevelBaseKind
		if _, isRule := tr.ComponentLoweringRuleFor(e.Key); isRule {
			want = oam.LevelHigherLevelModel
		}
		if e.Level != want {
			t.Errorf("component type %s is listed at level %q, want %q", e.Key, e.Level, want)
		}
	}
	if listed == 0 {
		t.Fatal("the catalog lists no component type")
	}
}

// Each shipped model and definition is listed at its level, with the family and version of the
// identity it declares.
func TestTypeCatalog_ShippedModelsAndDefinitions(t *testing.T) {
	tr := shippedTransformer(t)
	levels := map[string]oam.TypeLevel{}
	for _, e := range tr.TypeCatalog() {
		if e.Position == oam.PositionComponent {
			levels[e.Key] = e.Level
		}
	}
	contracts := tr.HandlerContracts().Components
	check := func(what, key string, id oam.TypeID, level oam.TypeLevel) {
		t.Helper()
		if got, ok := levels[key]; !ok || got != level {
			t.Errorf("%s %s: listed %v at level %q, want %q", what, key, ok, got, level)
		}
		md := contracts[key]
		if md.Family != id.Name || md.Version != id.Version || md.Level != level {
			t.Errorf("%s %s: contract {%q, %q, %q}, want {%q, %q, %q}", what, key, md.Family, md.Version, md.Level, id.Name, id.Version, level)
		}
	}

	models, err := Models()
	if err != nil {
		t.Fatal(err)
	}
	definitions, err := Definitions()
	if err != nil {
		t.Fatal(err)
	}
	if len(models) == 0 || len(definitions) == 0 {
		t.Fatalf("%d models and %d definitions shipped, want some of each", len(models), len(definitions))
	}
	for _, m := range models {
		check("model", m.Model.Key(), m.Model.Identity().Canonical(), oam.LevelHigherLevelModel)
	}
	for _, d := range definitions {
		check("definition", d.Handler.TypeName(), d.Handler.Identity(), oam.LevelBaseKind)
	}
}
