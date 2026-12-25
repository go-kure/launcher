package model

import (
	"slices"

	"github.com/go-kure/launcher/pkg/oam"
)

// CheckInputs holds the input declarations of a document that is no model, and its
// exclusive groups, to the rules of a model's inputs, with the same refusals. One
// rule differs: a group may be required: true, since the caller enforces it.
//
// It returns the declarations to use for the values: a caller reads these, not the
// ones it gave, which are not changed. An input of the type image, which only
// these documents have, is returned as the free-form object its value is, its
// default as ImageValue gives it.
func CheckInputs(inputs map[string]oam.PropertySchema, groups []oam.ExclusiveGroup) (map[string]oam.PropertySchema, error) {
	lowered, err := lowerImageInputs(inputs)
	if err != nil {
		return nil, err
	}
	declared, err := validateInputs(lowered)
	if err != nil {
		return nil, err
	}
	atMostOne := slices.Clone(groups)
	for i := range atMostOne {
		atMostOne[i].Required = false
	}
	if err := validateExclusive(atMostOne, declared); err != nil {
		return nil, err
	}
	return declared, nil
}

// FillInputs returns the values an expression reads for inputs declared as schemas
// and written as written: every declared default filled in, at every depth, as a
// build of a model fills them. It validates nothing, and written is not changed.
func FillInputs(schemas map[string]oam.PropertySchema, written map[string]any) (map[string]any, error) {
	inputs, record := scopeInputs(schemas, written)
	if err := record.err(); err != nil {
		return nil, err
	}
	return inputs, nil
}
