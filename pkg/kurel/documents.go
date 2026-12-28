package kurel

import (
	"fmt"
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
	for _, d := range pkg.documents {
		// The loaders read the document written again, so a line they name is
		// not one of the file: the name says where the document starts there.
		at := fmt.Sprintf("%s line %d, read as a rewritten copy", d.path, d.line)
		switch d.kind {
		case model.Kind, model.TraitKind:
			data, err := documentData(d)
			if err != nil {
				return nil, errors.Wrapf(err, "document %q", at)
			}
			models = append(models, register.Document{Name: at, Data: data})
		case definition.Kind:
			data, err := documentData(d)
			if err != nil {
				return nil, errors.Wrapf(err, "document %q", at)
			}
			h, err := definition.Parse(data, at, pkg.dataFile)
			if err != nil {
				return nil, err
			}
			definitions = append(definitions, register.Definition{Name: at, Handler: h})
		}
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
		return nil, err
	}
	if err := register.Models(t, ships, "document", models); err != nil {
		return nil, err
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
func documentData(d packageDocument) ([]byte, error) {
	return yaml.Marshal(plainForm(pruned(d.node.Content[0], "metadata", "annotations", pathAnnotation)))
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
