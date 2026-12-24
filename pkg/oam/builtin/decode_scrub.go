package builtin

import (
	"bytes"
	"encoding/json"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam/internal/requiredfields"
)

// The decoder's own text quotes what it could not read, and the document is the
// author's: a refusal reaches build output and logs, so a credential written
// into the wrong field would go with it (go-kure/launcher#1878). Two parts of
// that text quote the document, and both are rewritten here, at the one place
// every caller's strict decode passes through:
//
//   - the value of a type error. A type that decodes itself returns an error of
//     its own that holds the whole JSON it was given (the string-or-list type of
//     the VictoriaMetrics operator does), and encoding/json prints it. The value
//     becomes its JSON kind, and the field, which encoding/json leaves out for an
//     error a type returns itself, is located by a walk of the properties.
//   - the key of an unknown field, which is written only where it is Readable.
//
// The rest of the text names a field of T, or a launcher refusal.

// jsonKindWords are the words encoding/json names a value by.
var jsonKindWords = map[string]bool{"array": true, "bool": true, "null": true, "number": true, "object": true, "string": true}

// unknownFieldText is encoding/json's refusal of a key a type does not declare:
// the key, quoted as fmt's %q writes it.
var unknownFieldText = regexp.MustCompile(`^json: unknown field ("(?:[^"\\]|\\.)*")$`)

// withheldJSONDecodeText stands for a decoder's text that quoted the properties
// where no field could be located.
const withheldJSONDecodeText = "the decoder refused a value; its message is left out, since it quotes what was written"

// scrubJSONDecodeError returns err, the error of a strict decode of src into T,
// with no value or key of src that is not Readable written in it. Three cases:
//
//   - an *json.UnmarshalTypeError in err's chain: its value becomes its kind and
//     its field path keeps the names T declares, then the one error is returned
//     where a wrapper already wrote the value into its own text.
//   - an unknown field: the key is written only where it is Readable.
//   - any other text that holds a string of src that is not Readable, as it is,
//     quoted or JSON-encoded: the field and the Go type of the first value a type
//     of T that decodes itself refuses, as an *json.UnmarshalTypeError of kind
//     "value", never the text. A text with no such string is the decoder's own.
//     That is a plain wrong duration: it keeps the text that says what is wrong.
//
// The decoder's panic (decodeJSONRecovering) names T and is left as it is.
func scrubJSONDecodeError[T any](err error, data []byte) error {
	if strings.HasPrefix(err.Error(), decoderPanicPrefix) {
		return err
	}
	owner := reflect.TypeFor[T]()
	tree := json.RawMessage(data)
	// The strings and the field are read from the text the decoder read, not from a
	// tree of it: a key given twice in a value that serializes itself is one key in
	// a tree, and the first of the two is the one the decoder may have refused.
	inputs := unreadableStrings(data)
	// A time field of a Kubernetes type: the parser's own text names no field and gives the
	// form as Go's layout.
	var badTime *time.ParseError
	if errors.As(err, &badTime) {
		if path, _, found := failingJSONFieldPath(owner, tree); found && path != "" {
			const form = "a date and time is written in RFC 3339 form, as in 2030-01-01T00:00:00Z"
			if quotesAny(err.Error(), inputs) {
				return errors.Errorf("%s: %s", path, form)
			}
			return errors.Errorf("%s: %s: %w", path, form, err)
		}
	}
	var typed *json.UnmarshalTypeError
	if errors.As(err, &typed) {
		quoted := typed.Value
		typed.Value = jsonKindOf(quoted)
		typed.Struct, typed.Field = declaredLocation(owner, typed.Struct, typed.Field)
		if typed.Field == "" {
			if path, _, found := failingJSONFieldPath(owner, tree); found && path != "" {
				typed.Struct, typed.Field = owner.Name(), path
			}
		}
		// A type that wraps the error it got into its own has already written what
		// it was given into the text of the wrapper, whether or not the typed error
		// inside it named a kind already, and the change above does not reach it:
		// the typed error itself is the answer then.
		if (quoted != typed.Value && strings.Contains(err.Error(), quoted)) || quotesAny(err.Error(), inputs) {
			return typed
		}
		return err
	}
	if m := unknownFieldText.FindStringSubmatch(err.Error()); m != nil {
		if key, unquoteErr := strconv.Unquote(m[1]); unquoteErr == nil && !requiredfields.Readable(key) {
			return errors.New("json: unknown field " + requiredfields.UnreadableKey)
		}
		return err
	}
	if !quotesAny(err.Error(), inputs) {
		return err
	}
	if path, typ, found := failingJSONFieldPath(owner, tree); found && path != "" {
		return &json.UnmarshalTypeError{Value: "value", Type: typ, Struct: owner.Name(), Field: path}
	}
	return errors.New(withheldJSONDecodeText)
}

// declaredLocation is the struct and the field path of a type error with nothing
// of the author's in it. encoding/json writes a map's key into the path, so a path
// is kept only up to its first segment that is no name owner declares, and a
// segment that is not one is UnreadableKey. A struct name that owner does not
// declare is owner's own.
func declaredLocation(owner reflect.Type, structName, field string) (string, string) {
	names := map[string]bool{}
	readTypeNames(owner, names, map[reflect.Type]bool{})
	if structName != "" && !names[structName] {
		structName = owner.Name()
	}
	if field == "" {
		return structName, ""
	}
	var kept []string
	for _, segment := range strings.Split(field, ".") {
		if !names[segment] && !isListIndex(segment) {
			kept = append(kept, requiredfields.UnreadableKey)
			break
		}
		kept = append(kept, segment)
	}
	return structName, strings.Join(kept, ".")
}

// isListIndex reports whether segment is a list index of a field path, which
// encoding/json writes as a number: digits only.
func isListIndex(segment string) bool {
	if segment == "" {
		return false
	}
	for _, r := range segment {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// minHiddenRunes is the length below which a string of the properties is not told
// from the punctuation of a decoder's own text (":" , " " and "/" are in nearly
// every message), so a text that holds one is not taken to quote the input. A URL
// with user info and a password has more than this.
const minHiddenRunes = 4

// unreadableStrings are the strings of data, a JSON text, that are not Readable:
// every key and every value, at any depth, in the order they are written and with
// a repeated key read each time. A read that stops at a syntax error keeps what it
// found.
func unreadableStrings(data []byte) []string {
	var found []string
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	for {
		token, err := dec.Token()
		if err != nil {
			return found
		}
		if s, ok := token.(string); ok && utf8.RuneCountInString(s) >= minHiddenRunes && !requiredfields.Readable(s) {
			found = append(found, s)
		}
	}
}

// quotesAny reports whether text holds one of strs: as it is, as fmt's %q writes
// it inside the quotes, or as JSON encodes it. A string that is Readable is a name,
// a duration or a word with nothing to hide, is not in strs, and a text that says
// what is wrong with it stays.
func quotesAny(text string, strs []string) bool {
	for _, s := range strs {
		quoted := strconv.Quote(s)
		encoded, _ := json.Marshal(s)
		if strings.Contains(text, s) || strings.Contains(text, quoted[1:len(quoted)-1]) || strings.Contains(text, string(encoded[1:len(encoded)-1])) {
			return true
		}
	}
	return false
}

// decoderPanicPrefix starts the error decodeJSONRecovering returns for a panic.
const decoderPanicPrefix = "the decoder of "

// readTypeNames adds to names the name of t, its fields' JSON names and the Go
// names of the types it embeds, and those of every type reached from t: the names
// a decode error's struct and field path may be made of. seen holds the types
// read already.
func readTypeNames(t reflect.Type, names map[string]bool, seen map[reflect.Type]bool) {
	for t.Kind() == reflect.Pointer || t.Kind() == reflect.Slice || t.Kind() == reflect.Array || t.Kind() == reflect.Map {
		// A container that holds itself (type R []R) never reaches a struct.
		if seen[t] {
			return
		}
		seen[t] = true
		t = t.Elem()
	}
	if t.Kind() != reflect.Struct || seen[t] {
		return
	}
	seen[t] = true
	names[t.Name()] = true
	for i := range t.NumField() {
		f := t.Field(i)
		name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		if name == "" || f.Anonymous {
			names[f.Name] = true
		}
		names[name] = true
		readTypeNames(f.Type, names, seen)
	}
}

// jsonKindOf names the kind of the JSON value text holds: one of jsonKindWords,
// or "value" where text is no JSON. encoding/json writes a number with its
// digits ("number 1.5"), which are left out as well.
func jsonKindOf(text string) string {
	if word, _, _ := strings.Cut(text, " "); jsonKindWords[word] {
		return word
	}
	var value any
	if json.Unmarshal([]byte(text), &value) != nil {
		return "value"
	}
	switch value.(type) {
	case map[string]any:
		return "object"
	case []any:
		return "array"
	case string:
		return "string"
	case float64:
		return "number"
	case bool:
		return "bool"
	}
	return "null"
}

// pathKey is a key as a path writes it: as it is where it is Readable, else
// requiredfields.UnreadableKey. The path of a key that is no field name of a type
// can be printed by a caller, so no path holds a key as the author wrote it.
func pathKey(key string) string {
	if requiredfields.Readable(key) {
		return key
	}
	return requiredfields.UnreadableKey
}

// quotedPathKey is key as a path writes it where a dot in it would read as a
// field boundary: `["a.b"]`, and false for any other key. Only a Readable key
// that holds a dot is quoted; any other key is written by pathKey, as it is where
// it is Readable and as the placeholder where it is not (go-kure/launcher#1974).
func quotedPathKey(key string) (string, bool) {
	if !requiredfields.Readable(key) || !strings.Contains(key, ".") {
		return "", false
	}
	return "[" + strconv.Quote(key) + "]", true
}

// AppendPathKey returns path with the step for key added, as every path an error
// prints writes a key. A key that is not Readable (requiredfields.Readable) is
// written as requiredfields.UnreadableKey, whatever the author wrote
// (go-kure/launcher#1878). A Readable key that holds a dot is written `["a.b"]`
// with no dot before the bracket, so that its dot is not read as a boundary
// between two fields. Any other key is written as it is, after a dot. An empty
// path is the root, so the first step has no dot before it, and a quoted key
// follows a path that ends in a dot (an empty step) after one more dot. A walk
// that can be below an empty key uses AppendPathStep, which is told whether path
// is the root.
// An index step "[i]" is the caller's own, written after its parent.
func AppendPathKey(path, key string) string {
	return AppendPathStep(path, path == "", key)
}

// AppendPathStep is AppendPathKey for a walk that knows whether path is the root,
// because the path of a key below an empty key is empty too. An empty key is a
// step like any other: it is the empty text between two dots, so a key below it is
// ".x" and the same key at the top is "x", the form the repeated-key and
// unknown-key walks write. A key that holds a dot, below an empty key, takes the
// dot that empty step leaves: `.["a.b"]` below an empty top-level key, `o..["a.b"]`
// below an empty key under o; at the root it takes none. A path that ends in a
// dot is read as ending in an empty step: a struct field whose json name ends in
// a dot reads the same, as it did for a plain key (go-kure/launcher#1984).
func AppendPathStep(path string, root bool, key string) string {
	quoted, isQuoted := quotedPathKey(key)
	switch {
	case isQuoted && ((!root && path == "") || strings.HasSuffix(path, ".")):
		return path + "." + quoted
	case isQuoted:
		return path + quoted
	case root:
		return path + pathKey(key)
	default:
		return path + "." + pathKey(key)
	}
}

// failingJSONFieldPath returns where the first value of raw, a JSON text read as
// t, sits that a type of t decoding itself refuses when it is given that value
// alone: the names of the fields from the root joined by ".", as encoding/json
// writes the field of an error it finds itself, so with no list index and no map
// key. found is false where there is none. Keys are visited in sorted order at
// each level, the order the decoder's marshalled input has. The walk reads the
// text and not a tree of it, so a value that serializes itself keeps a member it
// holds twice, and it stops at the first type that decodes itself, whatever it
// holds is its own. A value whose type does not decode itself is the decoder's to
// locate, and it does. typ is the type that refused.
func failingJSONFieldPath(t reflect.Type, raw json.RawMessage) (path string, typ reflect.Type, found bool) {
	defer func() {
		if recover() != nil {
			path, typ, found = "", nil, false
		}
	}()
	pointer := t.Kind() == reflect.Pointer
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	// encoding/json sets a pointer to nil for a JSON null and never calls the
	// decoder of the type it points to, so a null under a pointer is no failure.
	if pointer && bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return "", nil, false
	}
	if decodesItself(t) {
		if json.Unmarshal(raw, reflect.New(t).Interface()) == nil {
			return "", nil, false
		}
		return "", t, true
	}
	join := func(head, rest string) string {
		if rest == "" {
			return head
		}
		return head + "." + rest
	}
	text := bytes.TrimSpace(raw)
	if len(text) == 0 {
		return "", nil, false
	}
	switch text[0] {
	case '{':
		var v map[string]json.RawMessage
		if json.Unmarshal(text, &v) != nil {
			return "", nil, false
		}
		keys := make([]string, 0, len(v))
		for k := range v {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		if t.Kind() == reflect.Struct {
			fields := decoderFields(t)
			for _, k := range keys {
				if !decodesKey(t, k) {
					continue
				}
				if ft, ok := jsonFieldType(t, fields, k); ok {
					if sub, subType, found := failingJSONFieldPath(ft, v[k]); found {
						return join(pathKey(k), sub), subType, true
					}
				}
			}
		} else if t.Kind() == reflect.Map {
			// The entry's key is the author's text and no field name.
			for _, k := range keys {
				if sub, subType, found := failingJSONFieldPath(t.Elem(), v[k]); found {
					return sub, subType, true
				}
			}
		}
	case '[':
		var v []json.RawMessage
		if json.Unmarshal(text, &v) != nil || (t.Kind() != reflect.Slice && t.Kind() != reflect.Array) {
			return "", nil, false
		}
		if t.Kind() == reflect.Array && len(v) > t.Len() {
			// The decoder drops the elements a fixed array has no room for.
			v = v[:t.Len()]
		}
		for _, item := range v {
			if sub, subType, found := failingJSONFieldPath(t.Elem(), item); found {
				return sub, subType, true
			}
		}
	}
	return "", nil, false
}
