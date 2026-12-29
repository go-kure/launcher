package kurel

import (
	"path"

	"go.yaml.in/yaml/v3"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/internal/register"
	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/definition"
	"github.com/go-kure/launcher/pkg/oam/model"
	"github.com/go-kure/launcher/pkg/oam/shipped"
)

// registerDocuments registers on t the component types and traits that the
// Model, Trait and ComponentDefinition documents of pkg declare, the
// definitions first so that a model may name a type one of them declares. It
// returns the hints of the definitions as warnings. A type that has the name of
// a built-in or of a shipped type is refused.
func registerDocuments(t *oam.Transformer, pkg *Package) ([]Warning, error) {
	var models []register.Document
	var definitions []register.Definition
	read := map[string]readDocument{}
	names := documentNames(pkg.documents)
	for i, d := range pkg.documents {
		at := names[i]
		switch d.kind {
		case model.Kind, model.TraitKind, definition.Kind:
		default:
			continue
		}
		written, data, err := documentData(d)
		if err != nil {
			return nil, errors.Wrapf(err, "document %q", at)
		}
		read[at] = readDocument{written: written, data: data}
		if d.kind != definition.Kind {
			models = append(models, register.Document{Name: at, Data: data})
			continue
		}
		h, err := definition.Parse(data, at, pkg.dataFile)
		if err != nil {
			return nil, placedParse(at, read[at], err)
		}
		definitions = append(definitions, register.Definition{Name: at, Handler: h})
	}
	if len(models) == 0 && len(definitions) == 0 {
		return nil, nil
	}
	// The shipped types by name, to refuse a document that takes one: t may hold
	// them or not.
	ships, err := shipped.Load(NewBuiltinTransformer())
	if err != nil {
		return nil, errors.Wrap(err, "loading the shipped types")
	}
	var warnings []Warning
	hint := func(typeName, text string) { warnings = append(warnings, Warning{Path: typeName, Text: text}) }
	if err := register.Definitions(t, ships, "definition document", definitions, hint); err != nil {
		return nil, placedDocument(read, err)
	}
	if err := register.Models(t, ships, "document", models); err != nil {
		return nil, placedDocument(read, err)
	}
	return warnings, nil
}

// dataFile returns the data file of the package at name, a path from the
// package root: where the document that names it stands does not count.
func (p *Package) dataFile(name string) ([]byte, error) {
	data, ok := p.Files[path.Clean(name)]
	if !ok {
		return nil, errors.Errorf("spec.schema.crd %q is no data file of the package: the path is from the package root", name)
	}
	return data, nil
}

// documentData is what the loader of d's kind reads: the document written again
// from its node, so that each loader gets this one document, however its file
// writes it. No loader takes an annotation, so the one that states where a packed
// document goes back to is left out.
// It returns the tree it writes too, whose nodes have the lines of the file.
func documentData(d packageDocument) (*yaml.Node, []byte, error) {
	written := plainForm(pruned(d.node.Content[0], "metadata", "annotations", pathAnnotation))
	data, err := yaml.Marshal(written)
	return written, data, err
}

// plainForm returns a copy of n in the one form a loader is given: no comment,
// no flow collection, and every string, like a block scalar of any tag,
// double-quoted. yaml.v3 writes some block scalars back with another value, or
// as text it cannot read.
func plainForm(n *yaml.Node) *yaml.Node {
	out := *n
	out.HeadComment, out.LineComment, out.FootComment = "", "", ""
	if out.Kind == yaml.ScalarNode && (out.ShortTag() == "!!str" || out.Style&(yaml.LiteralStyle|yaml.FoldedStyle) != 0) {
		out.Style = out.Style&yaml.TaggedStyle | yaml.DoubleQuotedStyle
	}
	out.Style &^= yaml.FlowStyle
	out.Content = make([]*yaml.Node, len(n.Content))
	for i, c := range n.Content {
		out.Content[i] = plainForm(c)
	}
	return &out
}
