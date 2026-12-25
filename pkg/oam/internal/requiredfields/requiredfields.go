package requiredfields

import (
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/go-kure/launcher/pkg/errors"
)

// Refuse refuses a field of required the author left out. It is for a field
// the API requires that the upstream type encodes whether or not it was
// authored: a struct that is no pointer, or a list or a scalar without
// omitempty. The object would hold an empty one the author did not write, and
// where the API server accepts that value (an empty selector selects
// everything, 0 is an expression) nothing refuses the omission any more. The
// decoded value cannot tell an authored empty one from none, so authored is
// read: a property tree of string-keyed maps, lists and scalars in which a
// field authored as null is absent.
//
// required maps a json path, with [] for a list element and {} for a map
// value, to what the refusal says of the field. A field's name may be followed
// by several such steps, applied left to right: `headers{}[].key` is the key of
// every element of every list a map holds. A path is followed through what was
// authored, and under a parent the author left out it holds nothing to refuse,
// so every field before the last must be one the type omits when unset. The
// keys of a struct's fields match case-insensitively, as the decode's do; the
// keys of a map are its entries, each descended as written. Where the author
// wrote one field in two spellings the decode keeps one or merges both, and
// which is the type's affair, so each spelling is held to the list: the check
// never reads another value than the object is built from. A last field
// authored null in one spelling and set in another is left out by the null
// one, which the decode may take last and so write the field empty; a caller
// that drops null keys keeps such a key, as null. Paths are read in sorted
// order, the spellings of a field in theirs, a list in its own and a map's
// keys in theirs, so the field reported is the same on every build. The
// refusal names a list element by its index and a map value by its key in
// brackets, the key quoted where it holds a dot. A key is written only where it
// is Readable: a map key is any text the author wrote and can be a URL with a
// password, so any other key is named UnreadableKey and never quoted.
func Refuse(authored map[string]any, required map[string]string) error {
	for _, path := range slices.Sorted(maps.Keys(required)) {
		if at := unauthoredAt(authored, strings.Split(path, "."), ""); at != "" {
			return errors.Errorf("%s: required (%s)", at, required[path])
		}
	}
	return nil
}

// LabelSelector is the required list of one label selector under the path at
// ("selector", "ingress[].from[].podSelector"): the two fields the API
// requires of a match expression, each of which the Go type would write empty.
// It holds for the Kubernetes type and for the copy of it Cilium's API
// declares, which name and encode the two fields alike.
func LabelSelector(at string) map[string]string {
	return map[string]string{
		at + ".matchExpressions[].key":      "the label key the expression applies to",
		at + ".matchExpressions[].operator": "the operator of the expression: In, NotIn, Exists or DoesNotExist",
	}
}

// unauthoredAt returns where under node, an authored value at the path at, the
// field the segments name is missing: "" when it is authored wherever its
// parent is, or when node holds no parent of it.
func unauthoredAt(node any, segments []string, at string) string {
	fields, ok := node.(map[string]any)
	if !ok {
		return ""
	}
	if at != "" {
		at += "."
	}
	name, steps := segmentSteps(segments[0])
	keys := spellings(fields, name)
	switch {
	case len(keys) == 0 && len(segments) == 1:
		return at + name
	case len(keys) == 0:
		return ""
	case len(segments) == 1:
		for _, key := range keys {
			if fields[key] == nil {
				return at + spelling(key, name)
			}
		}
		return ""
	}
	for _, key := range keys {
		if missing := unauthoredUnder(fields[key], steps, segments[1:], at+spelling(key, name)); missing != "" {
			return missing
		}
	}
	return ""
}

// spelling is how a refusal writes a struct field the author spelled as key:
// as authored, so the one that leaves the field out can be found, and as the
// field's own name where the authored spelling is not Readable. A spelling folds
// to the name (spellings), so it holds no credential, but encoding/json folds the
// Kelvin sign to "k" and the long s to "s", and a refusal writes no such text.
func spelling(key, name string) string {
	if Readable(key) {
		return key
	}
	return name
}

// unauthoredUnder applies steps to value, an authored value at the path at:
// [] descends every element of a list, {} every value of a map, and once no
// step is left the field the segments name is looked for. It returns where
// that field is missing, "" where it is not or value holds no parent of it.
func unauthoredUnder(value any, steps, segments []string, at string) string {
	if len(steps) == 0 {
		return unauthoredAt(value, segments, at)
	}
	switch steps[0] {
	case "[]":
		items, _ := value.([]any)
		for i, item := range items {
			if missing := unauthoredUnder(item, steps[1:], segments, fmt.Sprintf("%s[%d]", at, i)); missing != "" {
				return missing
			}
		}
	default:
		entries, _ := value.(map[string]any)
		for _, key := range slices.Sorted(maps.Keys(entries)) {
			if missing := unauthoredUnder(entries[key], steps[1:], segments, at+mapKey(key)); missing != "" {
				return missing
			}
		}
	}
	return ""
}

// segmentSteps splits one segment of a path into the field's name and the
// steps that follow it, outermost first: `headers{}[]` is headers, {}, [].
func segmentSteps(segment string) (string, []string) {
	var steps []string
	for {
		name, list := strings.CutSuffix(segment, "[]")
		if !list {
			var values bool
			if name, values = strings.CutSuffix(segment, "{}"); !values {
				return segment, steps
			}
		}
		segment, steps = name, append([]string{segment[len(name):]}, steps...)
	}
}

// Readable reports whether name is made of ASCII letters, digits, ".", "-" and
// "_" only: a name a refusal may write. A map key is any text the author wrote,
// so it can be a URL with a password or a token, and a URL needs one of ":",
// "/" and "@". A header, a label or a flag is a name in those characters.
func Readable(name string) bool {
	for _, r := range name {
		if (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9') && !strings.ContainsRune(".-_", r) {
			return false
		}
	}
	return true
}

// UnreadableKey is what a refusal says in place of a map key that is not
// Readable: where the key sits, never what it is.
const UnreadableKey = "[a key that could not be read]"

// UnreadableValue is what a refusal says in place of a value that it does not
// write: one that is not Readable, or a secret.
const UnreadableValue = "[a value that could not be shown]"

// mapKey is how a refusal names a map value by its key, in brackets: a Readable
// key as written, quoted where it holds a dot, which would otherwise read as a
// field, and any other key as UnreadableKey.
func mapKey(key string) string {
	switch {
	case !Readable(key):
		return UnreadableKey
	case strings.Contains(key, "."):
		return "[" + strconv.Quote(key) + "]"
	}
	return "[" + key + "]"
}

// spellings returns the keys of fields that name the field name, in sorted
// order: every key that matches it case-insensitively, the folding
// encoding/json applies to struct field names. A segment's name is a struct
// field's (a map's entries are a {} step), so two such keys are two spellings
// of one field and not two entries of a map.
func spellings(fields map[string]any, name string) []string {
	var keys []string
	for key := range fields {
		if strings.EqualFold(key, name) {
			keys = append(keys, key)
		}
	}
	// Only the matches are sorted: the check asks once for every required field of
	// an object, and most keys match none.
	slices.Sort(keys)
	return keys
}
