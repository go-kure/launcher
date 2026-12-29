package model

import (
	stderrors "errors"
	"reflect"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/go-kure/launcher/pkg/errors"
)

// RefuseIndirection fails on the first anchor, alias or merge key of a YAML node
// tree, naming its line. It is the check Load makes of a model, for a loader of
// another document that takes the same rule.
func RefuseIndirection(n *yaml.Node) error {
	return unprefixed(refuseIndirection(n), "model: ")
}

// RefuseNullElements fails on a null element of a typed list of the content
// node n (the root of a document, not the document node), which decodes into the
// type doc, and on two keys of free-form content that YAML reads as one. A null
// element inside free-form content is kept. It is the check Load makes of a
// model, for a loader of another document that takes the same rule.
func RefuseNullElements(n *yaml.Node, doc reflect.Type) error {
	return unprefixed(refuseNullElements(n, doc, ""), ErrInvalid.Error()+": ")
}

// optionalTexts are the ways to the text fields a document may leave out, whose decode into a
// string cannot tell "" from left out. `*` is every entry of a list or a mapping.
var optionalTexts = [][]string{
	{"spec", "components", "*", "name"},
	{"spec", "components", "*", "when"},
	{"spec", "components", "*", "traits", "*", "when"},
	{"spec", "carrierTraits", "*", "when"},
	// of a Package
	{"spec", "examples", "*", "name"},
}

// RefuseEmptyText fails on an optional text of the content node n (the root of a Package, Model or
// Trait document) that is written as "". It is the check Load makes of a model, for a loader of
// another document that takes the same rule.
func RefuseEmptyText(n *yaml.Node) error {
	return unprefixed(refuseEmptyText(n), ErrInvalid.Error()+": ")
}

func refuseEmptyText(n *yaml.Node) error {
	for _, way := range optionalTexts {
		if err := refuseEmptyAt(n, way, ""); err != nil {
			return err
		}
	}
	return nil
}

// refuseEmptyAt follows way from n, which stands at path.
func refuseEmptyAt(n *yaml.Node, way []string, path string) error {
	if len(way) == 0 {
		// what the scalar decodes to, so that `!!binary ""` counts; a null is left out
		var s string
		if n.Kind == yaml.ScalarNode && n.ShortTag() != "!!null" && n.Decode(&s) == nil && s == "" {
			return invalid(path, "is empty: give it a value or leave the key out")
		}
		return nil
	}
	switch n.Kind {
	case yaml.DocumentNode, yaml.ScalarNode, yaml.AliasNode:
		// the way ends here: these documents refuse an alias
	case yaml.SequenceNode:
		if way[0] != "*" {
			return nil
		}
		for i, c := range n.Content {
			if err := refuseEmptyAt(c, way[1:], path+"["+strconv.Itoa(i)+"]"); err != nil {
				return err
			}
		}
	case yaml.MappingNode:
		for i := 0; i+1 < len(n.Content); i += 2 {
			key := n.Content[i].Value
			if way[0] != "*" && way[0] != key {
				continue
			}
			if err := refuseEmptyAt(n.Content[i+1], way[1:], strings.TrimPrefix(path+"."+key, ".")); err != nil {
				return err
			}
		}
	}
	return nil
}

// unprefixed drops the words of an error that say the document is a model.
func unprefixed(err error, prefix string) error {
	if err == nil {
		return nil
	}
	trimmed := errors.New(strings.TrimPrefix(err.Error(), prefix))
	var fe *FieldError
	if stderrors.As(err, &fe) {
		return &FieldError{Path: fe.Path, Line: fe.Line, Err: trimmed}
	}
	return trimmed
}
