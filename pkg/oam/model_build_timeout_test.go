package oam

import (
	"strings"
	"testing"
	"time"
)

// TestModelBuildTimeout_EveryEntryRefusesANegativeValue: a negative limit is refused by each public
// entry that takes a TransformContext and starts a build of its own, so it never reads as the default
// (go-kure/launcher#1663).
func TestModelBuildTimeout_EveryEntryRefusesANegativeValue(t *testing.T) {
	tr := NewTransformer(nil, nil)
	app := &Application{APIVersion: SupportedAPIVersion, Kind: "Application", Metadata: Metadata{Name: "shop"}}

	_, err := tr.Transform(app, TransformContext{ModelBuildTimeout: -time.Second})
	wantNegativeRefusal(t, "Transform", err)

	// Zero and a positive value are accepted.
	for _, ok := range []time.Duration{0, time.Hour} {
		if _, err := tr.Transform(app, TransformContext{ModelBuildTimeout: ok}); err != nil {
			t.Errorf("Transform with a limit of %s: %v", ok, err)
		}
	}
}

func wantNegativeRefusal(t *testing.T, entry string, err error) {
	t.Helper()
	if err == nil {
		t.Errorf("%s accepted a negative ModelBuildTimeout", entry)
		return
	}
	if !strings.Contains(err.Error(), "TransformContext.ModelBuildTimeout") {
		t.Errorf("%s: error %q does not name TransformContext.ModelBuildTimeout", entry, err)
	}
}
