package oam

import (
	"reflect"
	"testing"
)

// TestSetLabel_KeepsTheLabelsThereAndCopiesThem holds what setLabel promises: the
// key is written, every other label stays as written, and the map that was
// there, which may be shared, is left as it was.
func TestSetLabel_KeepsTheLabelsThereAndCopiesThem(t *testing.T) {
	shared := map[string]any{"team": "a", "tier": "web"}
	holder := map[string]any{"metadata": map[string]any{"labels": shared}}

	setLabel(holder, "component", "api")

	got := holder["metadata"].(map[string]any)["labels"].(map[string]any)
	want := map[string]any{"team": "a", "tier": "web", "component": "api"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("labels = %v, want %v", got, want)
	}
	if !reflect.DeepEqual(shared, map[string]any{"team": "a", "tier": "web"}) {
		t.Errorf("the map that was there changed: %v", shared)
	}
}

// TestSetLabel_MakesTheMetadataAndTheLabelsWhereAbsent holds the other two
// shapes: no metadata, and metadata with no labels.
func TestSetLabel_MakesTheMetadataAndTheLabelsWhereAbsent(t *testing.T) {
	for name, holder := range map[string]map[string]any{
		"no metadata": {},
		"no labels":   {"metadata": map[string]any{"name": "x"}},
	} {
		setLabel(holder, "component", "api")

		got := holder["metadata"].(map[string]any)["labels"]
		if !reflect.DeepEqual(got, map[string]any{"component": "api"}) {
			t.Errorf("%s: labels = %v, want only the component", name, got)
		}
	}
}
