package model

import (
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/go-kure/launcher/pkg/oam"
)

// This file checks how a document fills a property of type class (go-kure/launcher#2074).

// checkClassWiring holds an input that is the whole value of a property of type class to that
// property: the input, or the field of an object input that is read, must be of type class with
// `of` within the property's, so that a user picks an alias where an alias is taken. Component
// properties, the traits on them and the carrier traits of a trait document are walked. What
// reaches such a property any other way, an expression, a local, a loop variable, a value read by
// key or a field its object declares no schema for, is left to the alias check of the build.
func checkClassWiring(m *Model, c *Compiled, tr *oam.Transformer) error {
	w := classWiring{inputs: m.Spec.Inputs, sites: c.sites}
	for i, p := range m.Spec.Components {
		base := "spec.components[" + strconv.Itoa(i) + "]"
		if err := w.properties(base+".properties", typeSchema(tr, p.Type), p.Properties); err != nil {
			return err
		}
		for j, t := range p.Traits {
			if err := w.properties(base+".traits["+strconv.Itoa(j)+"].properties", tr.TraitPropertySchema(t.Type), t.Properties); err != nil {
				return err
			}
		}
	}
	for i, t := range m.Spec.carrierTraits {
		if err := w.properties("spec.carrierTraits["+strconv.Itoa(i)+"].properties", tr.TraitPropertySchema(t.Type), t.Properties); err != nil {
			return err
		}
	}
	return nil
}

type classWiring struct {
	inputs map[string]oam.PropertySchema
	sites  map[string]*site
}

func (w classWiring) properties(path string, schema map[string]oam.PropertySchema, props map[string]any) error {
	return w.node(path, oam.PropertySchema{Type: oam.PropertyTypeObject, Properties: schema}, props)
}

// member is what s says of the value under key k of an object: the declared field, or else
// the schema of its open keys.
func member(s oam.PropertySchema, k string) (oam.PropertySchema, bool) {
	if child, declared := s.Properties[k]; declared {
		return child, true
	}
	if s.AdditionalPropertiesSchema == nil {
		return oam.PropertySchema{}, false
	}
	return *s.AdditionalPropertiesSchema, true
}

// node walks v, written where the schema s holds, along the site paths of the compiler.
func (w classWiring) node(path string, s oam.PropertySchema, v any) error {
	switch x := v.(type) {
	case map[string]any:
		for _, k := range slices.Sorted(maps.Keys(x)) {
			if child, ok := member(s, k); ok {
				if err := w.node(path+"."+k, child, x[k]); err != nil {
					return err
				}
			}
		}
	case map[any]any:
		// A map with a key that is no string; its site paths spell each key as keyText does.
		// Each entry is walked on its own: two keys may spell one path, with one site between them.
		byText := func(a, b any) int { return strings.Compare(keyText(a), keyText(b)) }
		for _, k := range slices.SortedFunc(maps.Keys(x), byText) {
			if child, ok := member(s, keyText(k)); ok {
				if err := w.node(path+"."+keyText(k), child, x[k]); err != nil {
					return err
				}
			}
		}
	case []any:
		if s.Items == nil {
			return nil
		}
		for i, e := range x {
			if err := w.node(path+"["+strconv.Itoa(i)+"]", *s.Items, e); err != nil {
				return err
			}
		}
	case string:
		if s.Type == oam.PropertyTypeClass {
			return w.filled(path, s)
		}
	}
	return nil
}

// filled judges the text at path, which fills the class property target.
func (w classWiring) filled(path string, target oam.PropertySchema) error {
	s := w.sites[path]
	if s == nil || len(s.inputPath) == 0 {
		return nil
	}
	source, declared := w.inputs[s.inputPath[0]]
	for _, field := range s.inputPath[1:] {
		if !declared {
			break
		}
		source, declared = member(source, field)
	}
	if !declared {
		return nil
	}
	outside := func(kind string) bool { return !slices.Contains(target.Of, kind) }
	if source.Type == oam.PropertyTypeClass && !slices.ContainsFunc(source.Of, outside) {
		return nil
	}
	return invalid(path, "%s%s fills a property of type class: declare it `type: class` with `of: [%s]`, or a part of that list",
		inputsPrefix, strings.Join(s.inputPath, "."), strings.Join(target.Of, ", "))
}
