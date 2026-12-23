package model

import (
	"reflect"
	"strings"

	"gopkg.in/yaml.v3"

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

// unprefixed drops the words of an error that say the document is a model.
func unprefixed(err error, prefix string) error {
	if err == nil {
		return nil
	}
	return errors.New(strings.TrimPrefix(err.Error(), prefix))
}
