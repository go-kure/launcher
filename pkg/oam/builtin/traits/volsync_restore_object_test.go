package traits_test

import (
	"testing"

	"github.com/go-kure/launcher/pkg/oam/builtin/traits"
)

// A nil restore map is no restore, so nothing is written into it.
func TestVolSyncHandler_RestoreObject_NilMapIsNoRestore(t *testing.T) {
	name, restore := (&traits.VolSyncHandler{}).RestoreObject(map[string]any{"restore": map[string]any(nil)})
	if name != "" || restore != nil {
		t.Errorf("RestoreObject = %q, %v, want no restore", name, restore)
	}
}
