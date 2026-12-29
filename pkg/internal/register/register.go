// Package register puts the component types and traits that a set of documents
// declares on a transformer, in the order their names need. The caller reads the
// documents; an error quotes each by the name the caller gives it.
package register

import (
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/definition"
	"github.com/go-kure/launcher/pkg/oam/model"
	"github.com/go-kure/launcher/pkg/oam/shipped"
)

// Document is one Model or Trait document.
type Document struct {
	Name string
	Data []byte
	// Err says why the caller could not read the document. Models returns it
	// when it comes to the document, so what stands before is refused first.
	Err error
}

// Definition is one loaded ComponentDefinition.
type Definition struct {
	Name    string
	Handler *definition.Handler
}

// DocumentError is a refusal of one document. A caller that knows where the document
// stands reads it with errors.As and words the refusal its own way.
type DocumentError struct {
	// What is the word for the document, such as "model file", or "".
	What string
	// Name is the name the caller gave the document.
	Name string
	// Note stands after the name, in parentheses of its own, or is "".
	Note string
	Err  error
}

func (e *DocumentError) Error() string {
	name := strconv.Quote(e.Name)
	if e.What != "" {
		name = e.What + " " + name
	}
	return name + e.Note + ": " + e.Err.Error()
}

// Unwrap gives Err, so errors.Is and errors.As match what they match.
func (e *DocumentError) Unwrap() error { return e.Err }

// Models registers on t the component models and traits of docs
// (go-kure/launcher#1570, go-kure/launcher#1923). A document is a `kind: Trait`
// document or a model, as its own kind says. It loads them all first, then
// registers each after the documents its components, their traits and carrier
// traits name (go-kure/launcher#1873). Otherwise they keep the order given: a
// document moves only as far as the documents it names require. Two documents
// that name each other in a cycle are refused. Each other refusal of a document
// is the library's, with the document it is about, a type that no document and
// nothing registered declares included. A document that names a type launcher
// ships (go-kure/launcher#1735) is refused, naming both.
//
// what is the word an error uses for a document of docs, such as "model file".
func Models(t *oam.Transformer, ships *shipped.Set, what string, docs []Document) error {
	// models[i] or traits[i] holds docs[i], by its kind.
	models := make([]*model.Model, len(docs))
	traits := make([]*model.Trait, len(docs))
	names := make([]string, len(docs))
	provides := make([][]string, len(docs))
	needs := make([][]string, len(docs))
	for i, doc := range docs {
		if doc.Err != nil {
			return doc.Err
		}
		names[i] = doc.Name
		var components []model.Component
		if documentKind(doc.Data) == model.TraitKind {
			tr, err := model.LoadTrait(doc.Data)
			if err != nil {
				return &DocumentError{What: what, Name: doc.Name, Err: err}
			}
			traits[i] = tr
			// A trait is identity-only: its canonical identity is the one name it answers to.
			provides[i] = []string{traitSpace + tr.Identity().Canonical().String()}
			components = tr.Spec.Components
			for _, c := range tr.Spec.CarrierTraits {
				needs[i] = append(needs[i], typeNeed(traitSpace, c.Type))
			}
		} else {
			m, err := model.Load(doc.Data)
			if err != nil {
				return &DocumentError{What: what, Name: doc.Name, Err: err}
			}
			models[i] = m
			// An entry of spec.components names a type as name@version, the name qualified or
			// short (model.Load).
			id := m.Identity()
			provides[i] = []string{
				componentSpace + id.Canonical().String(),
				componentSpace + oam.TypeID{Name: id.ShortName(), Version: id.Version}.Canonical().String(),
			}
			components = m.Spec.Components
		}
		// The trait types of an entry are declared before the document registers, as its type is.
		for _, p := range components {
			needs[i] = append(needs[i], typeNeed(componentSpace, p.Type))
			for _, pt := range p.Traits {
				needs[i] = append(needs[i], typeNeed(traitSpace, pt.Type))
			}
		}
	}
	order, err := registerOrder(what+"s", names, provides, needs)
	if err != nil {
		return err
	}

	registry := model.NewRegistry(t)
	for _, i := range order {
		name := names[i]
		if tr := traits[i]; tr != nil {
			// A trait answers to its identity alone, so there is no short name to clash.
			if err := ships.Clash("", tr.Identity()); err != nil {
				return &DocumentError{What: what, Name: name, Err: err}
			}
			if err := registry.RegisterTrait(tr); err != nil {
				return &DocumentError{What: what, Name: name, Err: err}
			}
			continue
		}
		m := models[i]
		// The short name too: a model answers to it, and it would take a shipped type's place.
		if err := ships.Clash(m.Identity().ShortName(), m.Identity()); err != nil {
			return &DocumentError{What: what, Name: name, Err: err}
		}
		if err := registry.Register(m); err != nil {
			return &DocumentError{What: what, Name: name, Err: err}
		}
	}
	return nil
}

// Definitions registers on t the component types that defs declare
// (go-kure/launcher#1704). It registers a definition whose type name another
// definition's identity answers to (its short or its qualified name) before that
// one, and otherwise keeps the order given, so the result does not depend on the
// names (go-kure/launcher#1873); definitions that need each other that way in a
// cycle are refused. Each refusal names the definition it is about. A definition
// that names a type ships (go-kure/launcher#1735) is refused, naming both.
//
// hint takes each hint of a definition (definition.Handler.Hints,
// go-kure/launcher#1833) with its type name, in the order the handler gives, right
// after the definition registers. A hint changes no check.
//
// what is the word the cycle refusal uses for a definition of defs, such as
// "definition file".
func Definitions(t *oam.Transformer, ships *shipped.Set, what string, defs []Definition, hint func(typeName, text string)) error {
	names := make([]string, len(defs))
	provides := make([][]string, len(defs))
	needs := make([][]string, len(defs))
	for i, d := range defs {
		names[i] = d.Name
		// A type name that another definition's identity answers to, by its short or its
		// qualified name, is refused once that identity is declared, while the identity is
		// taken after the type (another version of one kind): so the type registers first.
		id := d.Handler.Identity()
		provides[i] = []string{d.Handler.TypeName()}
		needs[i] = []string{id.ShortName(), id.Name}
	}
	order, err := registerOrder(what+"s", names, provides, needs)
	if err != nil {
		return err
	}
	for _, i := range order {
		name, h := defs[i].Name, defs[i].Handler
		if err := ships.Clash(h.TypeName(), h.Identity()); err != nil {
			return &DocumentError{Name: name, Err: err}
		}
		if err := definition.Register(t, h); err != nil {
			// Name the definitions whose type name this identity answers to, as a fact and not
			// as the cause: the refusal may have another one, a type name a built-in holds.
			id := h.Identity()
			var others []string
			for j, other := range defs {
				if j != i && (other.Handler.TypeName() == id.ShortName() || other.Handler.TypeName() == id.Name) {
					others = append(others, strconv.Quote(other.Name))
				}
			}
			if len(others) > 0 {
				note := " (its identity also answers to the type name of " + strings.Join(others, ", ") + ")"
				return &DocumentError{Name: name, Note: note, Err: err}
			}
			return &DocumentError{Name: name, Err: err}
		}
		for _, text := range h.Hints() {
			hint(h.TypeName(), text)
		}
	}
	return nil
}

// documentKind returns the kind a document states, or "" when it states none or does not
// decode: the loader of the kind it falls to reports the failure. It reads the node tree
// and decodes nothing into a Go value, as the loaders do before they decode.
func documentKind(data []byte) string {
	var root yaml.Node
	if err := yaml.Unmarshal(data, &root); err != nil {
		return ""
	}
	n := &root
	if n.Kind == yaml.DocumentNode && len(n.Content) == 1 {
		n = n.Content[0]
	}
	if n.Kind != yaml.MappingNode {
		return ""
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		if k, v := n.Content[i], n.Content[i+1]; k.Value == "kind" && k.Kind == yaml.ScalarNode && v.Kind == yaml.ScalarNode {
			return v.Value
		}
	}
	return ""
}

// A component type and a trait type are declared apart, so a model and a trait may share one
// identity. registerOrder links names, so each name carries the position it is declared in.
const (
	componentSpace = "component "
	traitSpace     = "trait "
)

// typeNeed is the name registerOrder links a type reference (name@version) of the given
// position to: its canonical form, in that position.
func typeNeed(space, typ string) string {
	name, version, _ := strings.Cut(typ, "@")
	return space + oam.TypeID{Name: name, Version: version}.Canonical().String()
}
