package components

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam/builtin"
	"github.com/go-kure/launcher/pkg/oam/internal/requiredfields"
)

// This file holds the strict decode the kind components share whose properties
// are the top-level fields of an upstream spec type: the cnpg-pooler,
// cnpg-database and cnpg-objectstore kinds (cnpg_common.go) and the kinds of
// go-kure/launcher#790. cnpg-cluster decodes its properties itself, since it
// also reads which of them were authored, and is held to the same comparison
// (refuseUncarriedSpecValues).

// decodeKindSpec decodes a kind component's properties strictly into the
// upstream spec type T, under the package's null contract, exactly as
// CnpgClusterHandler.ToApplicationConfig does: the properties are read as
// their JSON serialization (jsonProperties), a null key is dropped and a null
// array element refused by path, and an unknown key or a wrongly typed value
// at any depth is an error. The unstripped tree is decoded too, so a key the
// type does not declare is refused even when its value is null. kind names the
// upstream type in the error ("postgresql.cnpg.io/v1 PoolerSpec").
//
// It returns the decoded spec and the stripped property tree, which
// refuseUncarriedSpecValues and any authorship check read.
func decodeKindSpec[T any](props map[string]any, kind string) (*T, map[string]any, error) {
	stripped, raw, err := jsonProperties(props)
	if err != nil {
		return nil, nil, err
	}
	spec, err := decodeStrippedAndRaw[T](stripped, raw, kind)
	if err != nil {
		return nil, nil, err
	}
	return spec, stripped, nil
}

// decodeStrippedAndRaw decodes stripped strictly into T, then raw, the same
// properties with their null keys kept, for the unknown-field refusal only: a
// null on a declared field decodes as a no-op, and a null array element was
// refused by jsonProperties. Two spellings of one field are found after the
// decode, so a pair in stripped would end the first step before raw is read
// and hide an unknown key authored as null. That key comes first, as it did
// before the pair was refused: when the first step finds a pair, raw is decoded
// before the pair is returned.
func decodeStrippedAndRaw[T any](stripped, raw map[string]any, kind string) (*T, error) {
	spec, _, err := builtin.DecodeStrictJSON[T](stripped)
	if err != nil {
		var pair, rawPair *builtin.FoldedFieldError
		if errors.As(err, &pair) {
			if _, _, rawErr := builtin.DecodeStrictJSON[T](raw); rawErr != nil && !errors.As(rawErr, &rawPair) {
				return nil, wrapKindDecode(rawErr, kind)
			}
		}
		return nil, wrapKindDecode(err, kind)
	}
	if _, _, err := builtin.DecodeStrictJSON[T](raw); err != nil {
		return nil, wrapKindDecode(err, kind)
	}
	return spec, nil
}

// wrapKindDecode is the error of a failed decode of a kind's properties: err
// under "properties do not decode into a <kind>", except two spellings of one
// field. That refusal keeps the bare sentence (builtin.SameFieldError) that the
// guard of a kind (refuseUncarriedSpecValues) gave before the decoder found the
// pair, so a kind's message does not change with the place that finds it.
func wrapKindDecode(err error, kind string) error {
	var folded *builtin.FoldedFieldError
	if errors.As(err, &folded) {
		return folded
	}
	return errors.Wrapf(err, "properties do not decode into a %s", kind)
}

// unknownKeyHint is a type's UnsupportedFieldHint for a decode error, which
// names the unknown key but not its depth: the hint is given when that key is
// a top-level key of props and hint has one for it. It is "" or starts with
// "; ".
func unknownKeyHint(props map[string]any, err error, hint func(key string) string) string {
	for _, k := range slices.Sorted(maps.Keys(props)) {
		if !strings.Contains(err.Error(), "unknown field "+strconv.Quote(k)) {
			continue
		}
		if h := hint(k); h != "" {
			return "; " + h
		}
	}
	return ""
}

// withUnknownKeyHint returns err with unknownKeyHint appended, and err itself
// when there is no hint. It is for a kind whose parser a caller reaches
// without the document check, which appends the same hint there.
func withUnknownKeyHint(props map[string]any, err error, hint func(key string) string) error {
	h := unknownKeyHint(props, err, hint)
	if h == "" {
		return err
	}
	return errors.Errorf("%w%s", err, h)
}

// refuseNotOffered is the refusal of a field the linked upstream module added
// and the kind does not publish yet: since names the module and its version
// ("cloudnative-pg v1.31.0"). The coverage test of the kind lists the field as
// excluded with the same reason.
func refuseNotOffered(path, since string) error {
	return errors.Errorf("%s: not offered yet: added in %s", path, since)
}

// defaultedZeroFields lists the fields of one upstream spec type on which an
// authored 0, false, "" or empty list [] cannot be carried: the type's
// encoding omits a zero or an empty list there, and the object's defaulter
// applies a non-zero, non-empty default in its place. The zero value lists
// none.
type defaultedZeroFields struct {
	// api names the API types in the refusal ("CloudNativePG").
	api string
	// defaulter is who applies the default to an omitted field ("operator").
	defaulter string
	// fields maps a json path, with [] for an array element, to that default,
	// as its JSON literal (5, true, "retain", ["^.*\\.sig$"]). A list default
	// the API derives from other fields is stated in words.
	fields map[string]string
}

// refuseUncarriedSpecValues refuses an authored value that the typed spec
// decodes but the emitted object would not carry with its meaning: a 0, false,
// "" or [] that spec's encoding omits on a field of defaulted, where the
// defaulter would apply its non-zero default instead, and two spellings of one
// field in the same object, of which encoding/json keeps only one. The spec is
// encoded as Generate's object will be and the authored tree (jsonProperties'
// output) is walked against it, so a value is refused only when it is actually
// missing from the encoding.
func refuseUncarriedSpecValues(authored map[string]any, spec any, defaulted defaultedZeroFields) error {
	data, err := json.Marshal(spec)
	if err != nil {
		return errors.Wrap(err, "internal: encode the decoded spec")
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var encoded any
	if err := dec.Decode(&encoded); err != nil {
		return errors.Wrap(err, "internal: decode the encoded spec")
	}
	return compareCarriedIn(authored, encoded, "", true, "", defaulted)
}

// compareCarriedIn walks authored against encoded, descending only where both
// sides are objects or both are arrays (arrays align by index). path is the
// authored spelling with indices, for the error, each key written as a path
// writes it (builtin.AppendPathStep): a key that is not Readable is never
// written, since the error reaches the build output (go-kure/launcher#1878).
// root says path is the root, since the path of a key below an empty key is
// empty too (go-kure/launcher#1984). field is the same position in
// the encoding's json names with [] for an index, the form defaulted.fields is
// keyed by. A leaf present in encoded in any spelling or type (a Quantity
// written as a number, say) is carried. A leaf absent from encoded is refused
// when it is a numeric zero, false, the empty string or an empty list on a
// field of defaulted; elsewhere omitting it leaves the same value.
func compareCarriedIn(authored, encoded any, path string, root bool, field string, defaulted defaultedZeroFields) error {
	switch a := authored.(type) {
	case map[string]any:
		e, ok := encoded.(map[string]any)
		if !ok {
			return nil
		}
		// join is for field, the lookup key into defaulted.fields, which is never
		// printed. The paths that are printed go through builtin.AppendPathStep.
		join := func(base, k string) string {
			if base == "" {
				return k
			}
			return base + "." + k
		}
		// claimed maps an encoded key to the authored path that matched it.
		// unmatched holds the authored keys with nothing in encoded: only a
		// struct field can be omitted, so two of them that fold together are
		// two spellings of one field, whichever value the decoder kept.
		claimed := make(map[string]string, len(a))
		var unmatched []string
		for _, k := range slices.Sorted(maps.Keys(a)) {
			child := builtin.AppendPathStep(path, root, k)
			ek, present := encodedKey(e, k)
			if !present {
				for _, prev := range unmatched {
					if strings.EqualFold(prev, k) {
						return builtin.SameFieldError(child, builtin.AppendPathStep(path, root, prev))
					}
				}
				unmatched = append(unmatched, k)
				if def, ok := lookupFolded(defaulted.fields, join(field, k)); ok {
					if isOmittedZero(a[k]) {
						value := fmt.Sprint(a[k])
						if s, isString := a[k].(string); isString {
							value = strconv.Quote(s)
						}
						return errors.Errorf("%s: %s cannot be carried by the %s API types (the field is omitted when zero, so the %s would apply its default %s)", child, value, defaulted.api, defaulted.defaulter, def)
					}
					if list, isList := a[k].([]any); isList && len(list) == 0 {
						return errors.Errorf("%s: [] cannot be carried by the %s API types (the field is omitted when empty, so the %s would apply its default %s)", child, defaulted.api, defaulted.defaulter, def)
					}
				}
				if err := foldedDuplicateIn(a[k], child); err != nil {
					return err
				}
				continue
			}
			if other, dup := claimed[ek]; dup {
				return builtin.SameFieldError(child, other)
			}
			claimed[ek] = child
			if err := compareCarriedIn(a[k], e[ek], child, false, join(field, ek), defaulted); err != nil {
				return err
			}
		}
	case []any:
		e, ok := encoded.([]any)
		if !ok {
			return nil
		}
		for i := range min(len(a), len(e)) {
			if err := compareCarriedIn(a[i], e[i], fmt.Sprintf("%s[%d]", path, i), false, field+"[]", defaulted); err != nil {
				return err
			}
		}
	}
	return nil
}

// foldedDuplicateIn refuses two spellings of one field anywhere inside an
// authored value of which nothing is encoded. compareCarriedIn walks what the
// encoding kept, and so does not reach it: a struct the type omits when zero
// (`omitzero`) is absent exactly when the spelling that won the decode is the
// zero one. `log: {Value: audit, value: ""}` decodes to an empty log, which is
// then omitted together with the authored "audit".
//
// A map with free keys is not mistaken for a struct here: two keys in one would
// both have been decoded and encoded, and its parent would not be absent.
//
// path is always the path of a value below a key, so it is never the root, even
// where it is empty because that key is (go-kure/launcher#1984).
func foldedDuplicateIn(authored any, path string) error {
	switch a := authored.(type) {
	case map[string]any:
		keys := slices.Sorted(maps.Keys(a))
		for i, k := range keys {
			for _, prev := range keys[:i] {
				if strings.EqualFold(prev, k) {
					return builtin.SameFieldError(builtin.AppendPathStep(path, false, k), builtin.AppendPathStep(path, false, prev))
				}
			}
			if err := foldedDuplicateIn(a[k], builtin.AppendPathStep(path, false, k)); err != nil {
				return err
			}
		}
	case []any:
		for i := range a {
			if err := foldedDuplicateIn(a[i], fmt.Sprintf("%s[%d]", path, i)); err != nil {
				return err
			}
		}
	}
	return nil
}

// refuseUnauthoredRequired refuses a field of required the author left out. It
// is for a field the API requires that the upstream type encodes whether or
// not it was authored: a struct that is no pointer, or a list or a scalar
// without omitempty. The object would hold an empty one the author did not
// write, and where the API server accepts that value (an empty selector
// selects everything, 0 is an expression) nothing refuses the omission any
// more. The decoded value cannot tell an authored empty one from none, so
// authored is read: the stripped property tree decodeKindSpec returns, in
// which a field authored as null is absent.
//
// required maps a json path, with [] for a list element, to what the refusal
// says of the field. The walk is requiredfields.Refuse, which the
// cilium-networkpolicy trait reads as well; its rules are stated there. A
// kind reads it after refuseUncarriedSpecValues, which refuses two spellings
// of one field, so here a field has one spelling.
func refuseUnauthoredRequired(authored map[string]any, required map[string]string) error {
	return requiredfields.Refuse(authored, required)
}

// refuseUnauthoredProperties is refuseUnauthoredRequired for a kind that
// decodes its properties itself (builtin.DecodeStrictJSON) and not through
// decodeKindSpec, so has no stripped property tree: it reads the properties
// as their JSON serialization, a key authored as null dropped at any depth, as
// decodeKindSpec's tree has it. A null list element is left where it is: those
// kinds decode it as an empty element and refuse what they refused before, and
// nothing is asked for under it.
func refuseUnauthoredProperties(props map[string]any, required map[string]string) error {
	data, err := json.Marshal(props)
	if err != nil {
		return errors.Wrap(err, "properties do not serialize to JSON")
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var tree any
	if err := dec.Decode(&tree); err != nil {
		return errors.Wrap(err, "internal: decode the properties' own JSON")
	}
	authored, _ := withoutNullKeys(tree).(map[string]any)
	return refuseUnauthoredRequired(authored, required)
}

// withoutNullKeys returns value with every map key whose value is null
// dropped, at any depth, and every list element kept. A null key another key
// of its map matches case-insensitively is kept, as null: the decode reads both
// spellings into one field, and may take the null one last, so the walk holds
// it to the list as a field left out (requiredfields.Refuse).
func withoutNullKeys(value any) any {
	switch v := value.(type) {
	case map[string]any:
		out := make(map[string]any, len(v))
		for k, e := range v {
			switch {
			case e != nil:
				out[k] = withoutNullKeys(e)
			case hasFoldedSibling(v, k):
				out[k] = nil
			}
		}
		return out
	case []any:
		out := make([]any, len(v))
		for i, e := range v {
			out[i] = withoutNullKeys(e)
		}
		return out
	default:
		return value
	}
}

// hasFoldedSibling reports whether m holds a key other than key that matches it
// case-insensitively.
func hasFoldedSibling(m map[string]any, key string) bool {
	for k := range m {
		if k != key && strings.EqualFold(k, key) {
			return true
		}
	}
	return false
}

// lookupFolded returns the value of m's key that matches field
// case-insensitively: the parent segments of field are json names from the
// encoding, but its leaf is the authored key, with nothing in the encoding to
// take its json name from, and encoding/json folds field names.
func lookupFolded(m map[string]string, field string) (string, bool) {
	for _, known := range slices.Sorted(maps.Keys(m)) {
		if strings.EqualFold(known, field) {
			return m[known], true
		}
	}
	return "", false
}
