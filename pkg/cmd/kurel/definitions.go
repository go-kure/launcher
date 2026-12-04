package kurel

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"gopkg.in/yaml.v3"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/definition"
	"github.com/go-kure/launcher/pkg/oam/shipped"
)

// loadComponentDefinitions registers on t the component types that the
// ComponentDefinition documents in dir declare (go-kure/launcher#1704): every
// *.yaml file of dir in file name order whose kind is ComponentDefinition. A file of
// another kind is left to its own loader, and a dir that does not exist declares
// nothing. Each refusal names the file it is about. A definition that names a type ships
// (go-kure/launcher#1735) is refused, naming both files.
//
// The hints of each definition (definition.Handler.Hints, go-kure/launcher#1833) are written to hints, one
// "hint: <type>: <hint>" line each, in the order the handler gives, right after the definition loads.
// The transformer's warning handler cannot carry them: build sets it after this load. A hint changes no
// check, and a definition that ships with launcher is not read here, so it prints none.
func loadComponentDefinitions(t *oam.Transformer, dir string, ships *shipped.Set, hints io.Writer) error {
	entries, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return errors.Wrapf(err, "reading definitions directory %q", dir)
	}
	for _, e := range entries {
		if e.IsDir() || filepath.Ext(e.Name()) != ".yaml" {
			continue
		}
		path := filepath.Join(dir, e.Name())
		data, err := os.ReadFile(path)
		if err != nil {
			return errors.Wrapf(err, "reading %q", path)
		}
		isDefinition, err := holdsDefinition(data)
		if err != nil {
			return errors.Wrapf(err, "%q: failed to parse YAML", path)
		}
		if !isDefinition {
			continue
		}
		h, err := definition.Load(path)
		if err != nil {
			return err
		}
		if err := ships.Clash(h.TypeName(), h.Identity()); err != nil {
			return errors.Wrapf(err, "%q", path)
		}
		if err := definition.Register(t, h); err != nil {
			return errors.Wrapf(err, "%q", path)
		}
		for _, hint := range h.Hints() {
			_, _ = fmt.Fprintf(hints, "hint: %s: %s\n", h.TypeName(), hint)
		}
	}
	return nil
}

// holdsDefinition reports whether any YAML document of data is a
// ComponentDefinition, so that one in a later document is handed to Load, which
// refuses the file, and never skipped.
func holdsDefinition(data []byte) (bool, error) {
	dec := yaml.NewDecoder(bytes.NewReader(data))
	for {
		var probe struct {
			Kind string `yaml:"kind"`
		}
		err := dec.Decode(&probe)
		if errors.Is(err, io.EOF) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		if probe.Kind == definition.Kind {
			return true, nil
		}
	}
}
