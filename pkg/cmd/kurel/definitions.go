package kurel

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/definition"
	"github.com/go-kure/launcher/pkg/oam/shipped"
)

// loadComponentDefinitions registers on t the component types that the
// ComponentDefinition documents in dir declare (go-kure/launcher#1704): every
// *.yaml file of dir whose kind is ComponentDefinition. A file of another kind is left to its
// own loader, and a dir that does not exist declares nothing. It loads them all first, then
// registers a definition whose type name another definition's identity answers to (its short
// or its qualified name) before that one, and otherwise keeps file name order, so the result
// does not depend on the file names (go-kure/launcher#1873); definitions that need each other
// that way in a cycle are refused, naming the files. Each refusal names the file it is about.
// A definition that names a type ships (go-kure/launcher#1735) is refused, naming both files.
//
// The hints of each definition (definition.Handler.Hints, go-kure/launcher#1833) are written to hints, one
// "hint: <type>: <hint>" line each, in the order the handler gives, right after the definition registers.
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
	var paths []string
	var handlers []*definition.Handler
	var provides, needs [][]string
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
		paths, handlers = append(paths, path), append(handlers, h)
		// A type name that another definition's identity answers to, by its short or its
		// qualified name, is refused once that identity is declared, while the identity is
		// taken after the type (another version of one kind): so the type registers first.
		id := h.Identity()
		provides = append(provides, []string{h.TypeName()})
		needs = append(needs, []string{id.ShortName(), id.Name})
	}
	order, err := registerOrder("definition files", paths, provides, needs)
	if err != nil {
		return err
	}
	for _, i := range order {
		path, h := paths[i], handlers[i]
		if err := ships.Clash(h.TypeName(), h.Identity()); err != nil {
			return errors.Wrapf(err, "%q", path)
		}
		if err := definition.Register(t, h); err != nil {
			// Name the definitions whose type name this identity answers to, as a fact and not
			// as the cause: the refusal may have another one, a type name a built-in holds.
			id := h.Identity()
			var others []string
			for j, other := range handlers {
				if j != i && (other.TypeName() == id.ShortName() || other.TypeName() == id.Name) {
					others = append(others, strconv.Quote(paths[j]))
				}
			}
			if len(others) > 0 {
				return errors.Wrapf(err, "%q (its identity also answers to the type name of %s)", path, strings.Join(others, ", "))
			}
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
