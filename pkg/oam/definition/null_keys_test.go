package definition_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/oam/definition"
)

// A definition with a null key is refused as it is read, not loaded without the entry.
func TestLoadRefusesANullKey(t *testing.T) {
	path := filepath.Join(t.TempDir(), "d.yaml")
	const doc = "apiVersion: launcher.gokure.dev/v1alpha1\nkind: ComponentDefinition\nspec:\n  null: lost\n"
	if err := os.WriteFile(path, []byte(doc), 0o600); err != nil {
		t.Fatal(err)
	}
	const want = "spec: line 4: a mapping key is null"
	if _, err := definition.Load(path); err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("err = %v, want %q", err, want)
	}
}
