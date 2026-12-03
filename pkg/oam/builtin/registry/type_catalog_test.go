package registry_test

import (
	"encoding/json"
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin/registry"
)

// These tests hold the type catalog a client lists (go-kure/launcher#1631): the
// qualified name of every type, and the level of a component type.

func catalog(t *testing.T) []oam.TypeCatalogEntry {
	t.Helper()
	tr := newTransformer()
	if err := registry.DeclareTypes(tr); err != nil {
		t.Fatalf("DeclareTypes: %v", err)
	}
	return tr.TypeCatalog()
}

func entryOf(t *testing.T, entries []oam.TypeCatalogEntry, pos oam.Position, key string) oam.TypeCatalogEntry {
	t.Helper()
	for _, e := range entries {
		if e.Position == pos && e.Key == key {
			return e
		}
	}
	t.Fatalf("no %s type %q in the catalog", pos, key)
	return oam.TypeCatalogEntry{}
}

func TestTypeCatalog_QualifiedNamesAndLevels(t *testing.T) {
	entries := catalog(t)
	cases := []struct {
		pos           oam.Position
		key, qualName string
		level         oam.TypeLevel
	}{
		{oam.PositionComponent, "certificate", "certificate.cert-manager.io@v1", oam.LevelBaseKind},
		{oam.PositionComponent, "tls-certificate", "tls-certificate.launcher.gokure.dev@v1", oam.LevelHigherLevelModel},
		{oam.PositionComponent, "deployment", "deployment.apps@v1", oam.LevelBaseKind},
		{oam.PositionComponent, "hardened-deployment", "hardened-deployment.launcher.gokure.dev@v1", oam.LevelHigherLevelModel},
		{oam.PositionComponent, "webservice", "webservice.launcher.gokure.dev@v1", oam.LevelHigherLevelModel},
		{oam.PositionComponent, "cnpg-cluster", "cnpg-cluster.launcher.gokure.dev@v1", oam.LevelBaseKind},
		{oam.PositionTrait, "ingress", "ingress.launcher.gokure.dev@v1", ""},
		{oam.PositionPolicy, "placement", "placement.launcher.gokure.dev@v1", ""},
	}
	for _, tc := range cases {
		e := entryOf(t, entries, tc.pos, tc.key)
		if e.QualifiedName != tc.qualName || e.Level != tc.level {
			t.Errorf("%s %s = {%s, %q}, want {%s, %q}", tc.pos, tc.key, e.QualifiedName, e.Level, tc.qualName, tc.level)
		}
	}
}

// Every registered component type states its level, so a client never shows a
// type without one; the level is "base-kind" or "higher-level-model" and the
// higher-level models are the lowering rules.
func TestTypeCatalog_EveryComponentTypeStatesItsLevel(t *testing.T) {
	rules := registry.ComponentLoweringRules()
	for _, e := range catalog(t) {
		if e.Position != oam.PositionComponent {
			if e.Level != "" {
				t.Errorf("%s %s states level %q, want none", e.Position, e.Key, e.Level)
			}
			continue
		}
		_, isRule := rules[e.Key]
		switch {
		case e.Level == "":
			t.Errorf("component type %s states no level", e.Key)
		case isRule && e.Level != oam.LevelHigherLevelModel:
			t.Errorf("rule %s is %q, want a higher-level model", e.Key, e.Level)
		case !isRule && e.Level != oam.LevelBaseKind:
			t.Errorf("handler %s is %q, want a base kind", e.Key, e.Level)
		}
		if e.QualifiedName == "" || e.ShortName == "" {
			t.Errorf("%s has no qualified or short name: %+v", e.Key, e)
		}
	}
}

// The shape a client reads.
func TestTypeCatalog_JSONShape(t *testing.T) {
	e := entryOf(t, catalog(t), oam.PositionComponent, "tls-certificate")
	raw, err := json.Marshal(e)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	const want = `{"position":"component","key":"tls-certificate","qualifiedName":"tls-certificate.launcher.gokure.dev@v1","shortName":"tls-certificate","level":"higher-level-model"}`
	if string(raw) != want {
		t.Errorf("json = %s\nwant   %s", raw, want)
	}
}
