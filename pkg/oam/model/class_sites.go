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
// property: the input, or the declared field of an object input that is read, must be of type
// class with `of` within the property's, so that a user picks an alias where an alias is taken.
// Component properties, the traits on them and the carrier traits of a trait document are
// walked. What reaches such a property any other way, an expression, a local, a loop variable or
// a value read by key, is left to the alias check of the build.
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

// node walks v, written where the schema s holds, along the site paths of the compiler.
func (w classWiring) node(path string, s oam.PropertySchema, v any) error {
	switch x := v.(type) {
	case map[string]any:
		for _, k := range slices.Sorted(maps.Keys(x)) {
			child, declared := s.Properties[k]
			if !declared {
				if s.AdditionalPropertiesSchema == nil {
					continue
				}
				child = *s.AdditionalPropertiesSchema
			}
			if err := w.node(path+"."+k, child, x[k]); err != nil {
				return err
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
		source, declared = source.Properties[field]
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
