package shipped_test

import (
	"bytes"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/definition"
)

// TestShippedDefinitionsBuildSchema holds the schema the build reads of every
// shipped definition kind, descriptions left out, to
// testdata/definition_build_schemas.json. The file was written by the code that
// published the top level only (go-kure/launcher#2069).
func TestShippedDefinitionsBuildSchema(t *testing.T) {
	const dir, golden = "content/definitions", "testdata/definition_build_schemas.json"
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]map[string]oam.PropertySchema{}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".yaml") {
			continue
		}
		handler, err := definition.LoadFS(os.DirFS(dir), entry.Name())
		if err != nil {
			t.Fatal(err)
		}
		schema := oam.BuildSchema(handler)
		for name, field := range schema {
			field.Description = ""
			schema[name] = field
		}
		got[handler.TypeName()] = schema
	}
	data, err := json.MarshalIndent(got, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	data = append(data, '\n')
	if os.Getenv("UPDATE_DEFINITION_GOLDEN") != "" {
		if err := os.WriteFile(golden, data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(data, want) {
		t.Errorf("the schema the build reads differs from %s:\n%s", golden, data)
	}
}
