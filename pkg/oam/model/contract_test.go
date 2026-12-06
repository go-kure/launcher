package model_test

import (
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
)

// A model states its contract (go-kure/launcher#1871): it composes other types, so it is a
// higher-level model, and its family and version are the identity its metadata declares, with
// the version in the form of its registry key. TypeCatalog and HandlerContracts read it.
func TestRule_ContractMetadata(t *testing.T) {
	tr, _ := registered(t, innerModel)
	const key = "inner.acme.example@v1.0.0"

	md, ok := tr.HandlerContracts().Components[key]
	if !ok {
		t.Fatalf("HandlerContracts lists no contract for %s", key)
	}
	want := oam.ContractMetadata{Family: "inner.acme.example", Version: "v1.0.0", Level: oam.LevelHigherLevelModel}
	if md.Family != want.Family || md.Version != want.Version || md.Level != want.Level {
		t.Errorf("contract = {%q, %q, %q}, want {%q, %q, %q}", md.Family, md.Version, md.Level, want.Family, want.Version, want.Level)
	}

	for _, e := range tr.TypeCatalog() {
		if e.Position == oam.PositionComponent && e.Key == key {
			if e.Level != oam.LevelHigherLevelModel {
				t.Errorf("TypeCatalog lists %s at level %q, want %q", key, e.Level, oam.LevelHigherLevelModel)
			}
			return
		}
	}
	t.Fatalf("TypeCatalog does not list %s", key)
}
