package kurel

import (
	stderrors "errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/internal/register"
	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin/registry"
	"github.com/go-kure/launcher/pkg/oam/definition"
	"github.com/go-kure/launcher/pkg/oam/model"
)

// This file says where in a file an error of a package stands. A line is named
// only where it is known: an error names no line rather than a wrong one.

// placedError is err worded with the file, and the line, it is about.
type placedError struct {
	text string
	err  error
	// The parts of text, where it names one place: file is "" where it names
	// several.
	file    string
	line    int
	message string
}

func (e *placedError) Error() string { return e.text }

func (e *placedError) Unwrap() error { return e.err }

// Place returns the file, the line, 0 where it is not known, and what is wrong
// there, for a caller that shows them apart.
func (e *placedError) Place() (file string, line int, message string) {
	return e.file, e.line, e.message
}

// newPlacedError words msg as a refusal of err at line of file.
func newPlacedError(file string, line int, msg string, err error) *placedError {
	return &placedError{text: inFile(file, line, msg), err: err, file: file, line: line, message: msg}
}

// inFile words msg as a refusal at line of file, where 0 is a line not known.
func inFile(file string, line int, msg string) string {
	if line > 0 {
		return fmt.Sprintf("%s: line %d: %s", file, line, msg)
	}
	return file + ": " + msg
}

// fieldErrorf refuses the field at path.
func fieldErrorf(path, format string, args ...any) error {
	return &model.FieldError{Path: path, Err: errors.Errorf("%s: %s", path, fmt.Sprintf(format, args...))}
}

// placed returns err, a refusal of a field of the Package document of p, with
// its file and line. Any other error it returns as it is.
func (p *Package) placed(err error) error {
	var fe *model.FieldError
	if !stderrors.As(err, &fe) {
		return err
	}
	return p.at(fe.Path, err)
}

// at returns err with the file of the Package document of p and the line of the
// field at path, where that is known; path "" names none.
func (p *Package) at(path string, err error) error {
	for _, d := range p.documents {
		if d.kind == PackageKind {
			line := 0
			if path != "" {
				line = lineOfField(d.node.Content[0], path)
			}
			return newPlacedError(d.path, line, err.Error(), err)
		}
	}
	return err
}

// builtFrom is what the application of a package build was made from.
type builtFrom struct {
	t   *oam.Transformer
	pkg *Package
	app *oam.Application
	// ids are the ids of the entries, one for each component of app.
	ids []string
}

// placed returns err, a refusal of the authored-property check of b.app, with the
// file and line of package.yaml. It places a type and a property of a component
// or of a trait; any other error it returns as it is.
func (b builtFrom) placed(err error) error {
	var ref *oam.TypeReferenceError
	var pe *oam.PropertyError
	component := -1
	switch {
	case stderrors.As(err, &ref):
		component = ref.Component
	case stderrors.As(err, &pe) && (pe.Position == "component" || pe.Position == "trait"):
		component = slices.IndexFunc(b.app.Spec.Components, func(c oam.Component) bool { return c.Name == pe.Component })
	}
	if component < 0 {
		return err
	}
	i := slices.IndexFunc(b.pkg.Spec.Components, func(c model.Component) bool { return c.ID == b.ids[component] })
	if i < 0 {
		return err
	}
	entry := b.pkg.Spec.Components[i]
	at, field := indexed("spec.components", i), ""
	props := entry.Properties
	if pe != nil {
		field = pe.Field
	}
	switch {
	case ref != nil && ref.Trait < 0:
		return b.pkg.at(at+".type", err)
	case ref != nil:
		written := b.app.Spec.Components[component].Traits[ref.Trait].Type
		j := onlyTrait(entry.Traits, func(typ string) bool { return typ == written })
		if j < 0 {
			return b.pkg.at("", err)
		}
		return b.pkg.at(indexed(at+".traits", j)+".type", err)
	case pe.Position == "trait":
		j := onlyTrait(entry.Traits, func(typ string) bool { return b.sameTrait(typ, pe.Trait) })
		if j < 0 {
			return b.pkg.at("", err)
		}
		at, props = indexed(at+".traits", j), entry.Traits[j].Properties
		// namedPeers can rewrite a list of this trait, so that an element of it has
		// no certain place; the list's key has. A key that holds a bracket itself
		// is no element.
		if _, key := props[field]; !key && b.isNetworkPolicy(entry.Traits[j].Type) {
			field, _, _ = strings.Cut(field, "[")
		}
	}
	// Where no properties are written, what holds them has the line.
	at += ".properties"
	if field != "" && len(props) > 0 {
		at += "." + field
	}
	return b.pkg.at(at, err)
}

// isNetworkPolicy tells whether namedPeers takes the type written as typ for the
// built-in networkpolicy trait.
func (b builtFrom) isNetworkPolicy(typ string) bool {
	got, err := b.t.ResolveTraitType(typ)
	return typ == networkPolicyType || err == nil && got.Canonical() == registry.TraitTypeIDs()[networkPolicyType].Canonical()
}

// sameTrait tells whether the type written as typ is the trait kind.
func (b builtFrom) sameTrait(typ, kind string) bool {
	got, err := b.t.ResolveTraitType(typ)
	want, wantErr := b.t.ResolveTraitType(kind)
	return typ == kind || err == nil && wantErr == nil && got == want
}

// onlyTrait is the index of the one trait of traits whose type matches, -1 where
// none or more than one does: then it is not known which was refused.
func onlyTrait(traits []model.ComponentTrait, matches func(typ string) bool) int {
	found := -1
	for i, t := range traits {
		if !matches(t.Type) {
			continue
		}
		if found >= 0 {
			return -1
		}
		found = i
	}
	return found
}

// readDocument is a Model, Trait or ComponentDefinition document: the copy of it
// that its loader reads, and the node tree the copy is written from. That tree has
// the lines of the file.
type readDocument struct {
	written *yaml.Node
	data    []byte
}

// documentNames gives each document of docs the name its errors use: its file,
// with its kind and name where the file holds more than one such document. No two
// documents get one name: a load refuses two of one kind and name.
func documentNames(docs []packageDocument) []string {
	in := map[string]int{}
	for _, d := range docs {
		if d.kind == model.Kind || d.kind == model.TraitKind || d.kind == definition.Kind {
			in[d.path]++
		}
	}
	names := make([]string, len(docs))
	for i, d := range docs {
		names[i] = d.path
		if in[d.path] > 1 {
			names[i] = fmt.Sprintf("%s (%s %s)", d.path, d.kind, d.name)
		}
	}
	return names
}

// placedDocument returns a refusal of register about one of the documents in
// read with its file and line. Any other error it returns as it is.
func placedDocument(read map[string]readDocument, err error) error {
	var de *register.DocumentError
	if !stderrors.As(err, &de) {
		return err
	}
	d, ok := read[de.Name]
	if !ok {
		return err
	}
	file := de.Name + de.Note
	var typeErr *yaml.TypeError
	if stderrors.As(de.Err, &typeErr) {
		return &placedError{text: typeErrors(file, d, typeErr), err: err}
	}
	line, msg := 0, de.Err.Error()
	var fe *model.FieldError
	if stderrors.As(de.Err, &fe) {
		line = lineOfField(d.written, fe.Path)
		if fe.Line > 0 {
			// The line of the copy, which is not a line of the file.
			msg = strings.Replace(msg, fmt.Sprintf("%s: line %d: ", fe.Path, fe.Line), fe.Path+": ", 1)
		}
	}
	return newPlacedError(file, line, msg, err)
}

// placedParse returns the refusal err of definition.Parse with the lines of the
// file in place of those of the copy. Only a YAML type error names a line.
func placedParse(name string, d readDocument, err error) error {
	var typeErr *yaml.TypeError
	if !stderrors.As(err, &typeErr) {
		return err
	}
	return &placedError{text: typeErrors(name, d, typeErr), err: err}
}

// typeErrors words the entries of a YAML type error of the copy of d, each with
// the line of file it is about.
func typeErrors(file string, d readDocument, typeErr *yaml.TypeError) string {
	var copied yaml.Node
	parsed := yaml.Unmarshal(d.data, &copied) == nil && len(copied.Content) == 1
	entries := make([]string, len(typeErr.Errors))
	lines := make([]int, len(typeErr.Errors))
	for i, entry := range typeErr.Errors {
		entries[i] = entry
		var at int
		if _, err := fmt.Sscanf(entry, "line %d:", &at); err != nil {
			continue
		}
		_, entries[i], _ = strings.Cut(entry, ": ")
		if parsed {
			lines[i] = fileLine(copied.Content[0], d.written, at)
		}
	}
	if len(entries) == 1 {
		return inFile(file, lines[0], entries[0])
	}
	for i := range entries {
		if lines[i] > 0 {
			entries[i] = fmt.Sprintf("line %d: %s", lines[i], entries[i])
		}
	}
	return file + ": yaml: unmarshal errors:\n  " + strings.Join(entries, "\n  ")
}

// fileLine returns the line of the file that line at of copied stands for, written
// being the tree copied is written from. It is 0 where the nodes of that line stand
// on more than one line of the file, or the two trees do not walk in step.
func fileLine(copied, written *yaml.Node, at int) int {
	line, one := 0, true
	var walk func(c, w *yaml.Node) bool
	walk = func(c, w *yaml.Node) bool {
		if c.Kind != w.Kind || len(c.Content) != len(w.Content) {
			return false
		}
		if c.Line == at {
			one = one && (line == 0 || line == w.Line)
			line = w.Line
		}
		for i := range c.Content {
			if !walk(c.Content[i], w.Content[i]) {
				return false
			}
		}
		return true
	}
	if !walk(copied, written) || !one {
		return 0
	}
	return line
}

// lineOfField returns the line of the field of the document content doc at path,
// as "spec.components[0].properties.image": that of its key, or of the list
// item. A last key that is not written has the line of what holds it. It is 0
// where the path names no one line. A key may hold a dot, so every reading of
// the path is followed, and all that lead somewhere must agree.
func lineOfField(doc *yaml.Node, path string) int {
	// "spec" alone is what a refusal of more than one place names, such as a cycle.
	if path == "spec" {
		return 0
	}
	found := map[int]bool{}
	var walk func(n *yaml.Node, line int, rest string)
	walk = func(n *yaml.Node, line int, rest string) {
		if rest == "" {
			found[line] = true
			return
		}
		switch n.Kind {
		case yaml.MappingNode:
			name, ok := strings.CutPrefix(rest, ".")
			if !ok {
				return
			}
			written := false
			for i := 0; i+1 < len(n.Content); i += 2 {
				key := n.Content[i]
				tail, ok := strings.CutPrefix(name, key.Value)
				if !ok || tail != "" && tail[0] != '.' && tail[0] != '[' {
					continue
				}
				written = true
				walk(n.Content[i+1], key.Line, tail)
			}
			if !written && !strings.ContainsAny(name, ".[") {
				found[line] = true
			}
		case yaml.SequenceNode:
			index, tail, ok := strings.Cut(strings.TrimPrefix(rest, "["), "]")
			i, err := strconv.Atoi(index)
			if rest[0] != '[' || !ok || err != nil || i < 0 || i >= len(n.Content) {
				return
			}
			walk(n.Content[i], n.Content[i].Line, tail)
		case yaml.ScalarNode, yaml.AliasNode:
			// A value that is not followed still counts as a reading, so that a
			// dotted key beside it does not take the line alone: where one last key
			// or an index is left. With more left, as below "app" for the label
			// "app.kubernetes.io/name", the dotted key is what is written.
			name, ok := strings.CutPrefix(rest, ".")
			last := ok && !strings.ContainsAny(name, ".[")
			switch {
			case last && n.Tag == "!!null":
				// A null holds a last key as an empty map does.
				found[line] = true
			case !last && !strings.HasPrefix(rest, "["):
			case n.Kind == yaml.AliasNode || strings.HasPrefix(n.Value, "${") && strings.HasSuffix(n.Value, "}"):
				// What one hole or an alias gives is not written: no line. Text
				// around a hole is a string.
				found[0] = true
			}
		case yaml.DocumentNode:
			// A path goes no further here.
		}
	}
	walk(doc, 0, "."+path)
	if len(found) != 1 {
		return 0
	}
	for line := range found {
		return line
	}
	return 0
}
