package patch

import (
	"maps"
	"reflect"
	"slices"
	"strings"

	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/mergepatch"
	"k8s.io/apimachinery/pkg/util/strategicpatch"

	"github.com/go-kure/launcher/pkg/errors"
)

// The strategic merge directives that act on a list by a merge key or by value.
// Below a free-form field a list has neither, so they are refused there.
const (
	setElementOrderPrefix         = "$setElementOrder/"
	deleteFromPrimitiveListPrefix = "$deleteFromPrimitiveList/"
)

// newSchema returns the strategic merge schema of a typed object: the patch
// metadata of its Go struct, as strategicpatch.NewPatchMetaFromStruct reads it,
// except below a field whose Go type holds free-form JSON (see isFreeForm). Below
// such a field every key and list has no merge strategy, so maps merge key by key,
// a null deletes, and a list or a scalar replaces, as in JSON merge patch (RFC
// 7386). A field the struct does not describe is an error that names its path.
func newSchema(typedObj any) (strategicpatch.LookupPatchMeta, error) {
	return schemaFor(typedObj, false)
}

// newConflictSchema is newSchema for conflict detection. Upstream compares a list
// by its element types and, for a list without a merge key, by its sorted
// scalars and the keys the elements share, which says nothing true about lists
// that replace one another and panics on a null element. So a list at or below a
// free-form field, and a list of free-form items with no merge key, is an error
// there, as it was before such a field was read.
func newConflictSchema(typedObj any) (strategicpatch.LookupPatchMeta, error) {
	return schemaFor(typedObj, true)
}

func schemaFor(typedObj any, conflicts bool) (strategicpatch.LookupPatchMeta, error) {
	// StrategicMergeMapPatch refuses an unstructured object; so does this, as the
	// schema would come from the Unstructured type and not from the kind.
	if _, ok := typedObj.(*unstructured.Unstructured); ok {
		return nil, mergepatch.ErrUnsupportedStrategicMergePatchFormat
	}
	meta, err := strategicpatch.NewPatchMetaFromStruct(typedObj)
	if err != nil {
		return nil, err
	}
	return structSchema{inner: meta, conflicts: conflicts}, nil
}

// structSchema answers the lookups strategic merge makes from a Go struct, and
// hands a free-form field to freeFormSchema. path is the field path of the struct,
// keys joined by a dot, empty at the top.
type structSchema struct {
	inner     strategicpatch.PatchMetaFromStruct
	path      string
	conflicts bool
}

func (s structSchema) LookupPatchMetadataForStruct(key string) (strategicpatch.LookupPatchMeta, strategicpatch.PatchMeta, error) {
	field, meta, err := s.inner.LookupPatchMetadataForStruct(key)
	if err != nil {
		return nil, strategicpatch.PatchMeta{}, s.noSchema(key, err)
	}
	return s.classify(key, field, meta)
}

func (s structSchema) LookupPatchMetadataForSlice(key string) (strategicpatch.LookupPatchMeta, strategicpatch.PatchMeta, error) {
	// The field itself comes first: upstream's slice lookup reads a field typed as a
	// struct, or as an interface, as not being a list, though it may hold one.
	field, meta, err := s.inner.LookupPatchMetadataForStruct(key)
	if err != nil {
		return nil, strategicpatch.PatchMeta{}, s.noSchema(key, err)
	}
	if typed, ok := field.(strategicpatch.PatchMetaFromStruct); ok && isFreeForm(typed.T) {
		if s.conflicts {
			return nil, strategicpatch.PatchMeta{}, errors.Errorf("conflict detection cannot compare the list at %s, a free-form JSON field", joinPath(s.path, key))
		}
		return s.classify(key, field, meta)
	}
	elems, elemMeta, err := s.inner.LookupPatchMetadataForSlice(key)
	if err != nil {
		return nil, strategicpatch.PatchMeta{}, s.noSchema(key, err)
	}
	sub, meta, err := s.classify(key, elems, elemMeta)
	// A list of free-form values with no merge key is replaced whole, and upstream
	// compares its items by the keys they share, so it would pass two patches that
	// replace it with disjoint items. As before free-form fields were read, that is
	// an error; a list with a merge key is compared by it.
	if _, free := sub.(freeFormSchema); err == nil && free && s.conflicts && meta.GetPatchMergeKey() == "" {
		return nil, strategicpatch.PatchMeta{}, errors.Errorf("conflict detection cannot compare the list at %s, whose items are free-form JSON", joinPath(s.path, key))
	}
	return sub, meta, err
}

func (s structSchema) Name() string { return s.inner.Name() }

// classify returns the schema below a field that holds sub, with the field's own
// merge tags. The tags are the field's, so a free-form field keeps the strategy
// and merge key its Go tags give it; only the schema below it is free-form.
func (s structSchema) classify(key string, sub strategicpatch.LookupPatchMeta, meta strategicpatch.PatchMeta) (strategicpatch.LookupPatchMeta, strategicpatch.PatchMeta, error) {
	path := joinPath(s.path, key)
	typed, ok := sub.(strategicpatch.PatchMetaFromStruct)
	if !ok {
		return nil, strategicpatch.PatchMeta{}, errors.Errorf("strategic merge has no schema for the field %s", path)
	}
	if isFreeForm(typed.T) {
		return freeFormSchema{path: path, conflicts: s.conflicts}, meta, nil
	}
	return structSchema{inner: typed, path: path, conflicts: s.conflicts}, meta, nil
}

// noSchema wraps the error of a lookup the struct could not answer with the path
// of the field.
func (s structSchema) noSchema(key string, err error) error {
	return errors.Wrapf(err, "strategic merge has no schema for the field %s", joinPath(s.path, key))
}

// freeFormSchema is the schema below a free-form field: every key and every list
// has no merge strategy and no merge key.
type freeFormSchema struct {
	path      string
	conflicts bool
}

func (f freeFormSchema) LookupPatchMetadataForStruct(key string) (strategicpatch.LookupPatchMeta, strategicpatch.PatchMeta, error) {
	return freeFormSchema{path: joinPath(f.path, key), conflicts: f.conflicts}, strategicpatch.PatchMeta{}, nil
}

func (f freeFormSchema) LookupPatchMetadataForSlice(key string) (strategicpatch.LookupPatchMeta, strategicpatch.PatchMeta, error) {
	path := joinPath(f.path, key)
	if f.conflicts {
		return nil, strategicpatch.PatchMeta{}, errors.Errorf("conflict detection cannot compare the list at %s, below a free-form JSON field", path)
	}
	return freeFormSchema{path: path}, strategicpatch.PatchMeta{}, nil
}

func (f freeFormSchema) Name() string { return "free-form JSON" }

var (
	jsonType         = reflect.TypeFor[apiextensionsv1.JSON]()
	rawExtensionType = reflect.TypeFor[runtime.RawExtension]()
)

// isFreeForm reports whether a field of Go type t holds free-form JSON, whose
// shape its Go type does not describe: apiextensionsv1.JSON, runtime.RawExtension,
// an interface type, or a map with string keys whose values are one of these,
// through any pointers. Other types, a struct with its own UnmarshalJSON among
// them, are read from their Go fields as before.
func isFreeForm(t reflect.Type) bool {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	switch {
	case t == jsonType, t == rawExtensionType, t.Kind() == reflect.Interface:
		return true
	case t.Kind() == reflect.Map && t.Key().Kind() == reflect.String:
		return isFreeForm(t.Elem())
	}
	return false
}

func joinPath(path, key string) string {
	if path == "" {
		return key
	}
	return path + "." + key
}

// checkDirectives returns an error that names the field when the patch holds a
// directive that upstream cannot apply where free-form fields are now read:
//   - a $setElementOrder or $deleteFromPrimitiveList directive whose list is, or
//     holds, free-form JSON. Both act on a list by its merge key or by hashing its
//     items, and such a list has neither, so upstream panics on a list of maps. The
//     lookup refused these patches before free-form fields were read.
//   - a $retainKeys directive that is not a list of field names; upstream puts its
//     elements in a set and panics on a map.
//
// The walk follows the patch through the schema, as the merge does; a field it
// cannot look up is left to the merge, which reports it where it looks the field up.
func checkDirectives(v any, schema strategicpatch.LookupPatchMeta) error {
	switch t := v.(type) {
	case map[string]any:
		for _, key := range slices.Sorted(maps.Keys(t)) {
			if key == "$retainKeys" {
				if err := checkRetainKeys(t[key], pathOf(schema)); err != nil {
					return err
				}
				continue
			}
			if prefix := listDirectivePrefix(key); prefix != "" {
				sub, _, err := schema.LookupPatchMetadataForSlice(strings.TrimPrefix(key, prefix))
				if free, ok := sub.(freeFormSchema); err == nil && ok {
					return errors.Errorf("strategic merge cannot apply the directive %s to the free-form field %s", key, free.path)
				}
				continue
			}
			var sub strategicpatch.LookupPatchMeta
			var err error
			switch t[key].(type) {
			case map[string]any:
				sub, _, err = schema.LookupPatchMetadataForStruct(key)
			case []any:
				sub, _, err = schema.LookupPatchMetadataForSlice(key)
			default:
				continue
			}
			if err != nil {
				continue
			}
			if err := checkDirectives(t[key], sub); err != nil {
				return err
			}
		}
	case []any:
		for _, e := range t {
			if err := checkDirectives(e, schema); err != nil {
				return err
			}
		}
	}
	return nil
}

// listDirectivePrefix returns the list directive prefix key starts with, or "".
func listDirectivePrefix(key string) string {
	for _, prefix := range []string{setElementOrderPrefix, deleteFromPrimitiveListPrefix} {
		if strings.HasPrefix(key, prefix) {
			return prefix
		}
	}
	return ""
}

// checkRetainKeys returns an error unless v, the value of a $retainKeys directive
// at path, is a list of scalars.
func checkRetainKeys(v any, path string) error {
	list, ok := v.([]any)
	if !ok {
		return errors.Errorf("strategic merge needs the $retainKeys directive at %q to be a list of field names", path)
	}
	for _, e := range list {
		switch e.(type) {
		case map[string]any, []any:
			return errors.Errorf("strategic merge needs the $retainKeys directive at %q to be a list of field names", path)
		}
	}
	return nil
}

// pathOf returns the field path of a schema this file built.
func pathOf(schema strategicpatch.LookupPatchMeta) string {
	switch s := schema.(type) {
	case structSchema:
		return s.path
	case freeFormSchema:
		return s.path
	}
	return ""
}

// guarded runs f, a call into apimachinery's strategic merge, and returns a panic
// from it as an error. Upstream hashes list items and directive values it was
// handed from a patch, and panics on a map where it expects a scalar; a patch is
// authored input, so the call refuses it and leaves the resource as it was.
func guarded(f func() error) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = errors.Errorf("strategic merge failed on this patch: %v", r)
		}
	}()
	return f()
}
