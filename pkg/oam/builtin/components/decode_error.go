package components

import (
	"encoding/base64"
	"encoding/json"
	stderrors "errors"
	"fmt"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	kureerrors "github.com/go-kure/kure/pkg/errors"
	"github.com/go-kure/kure/pkg/kubernetes"
	"k8s.io/apimachinery/pkg/api/resource"
	k8sruntime "k8s.io/apimachinery/pkg/runtime"
	yamlutil "k8s.io/apimachinery/pkg/util/yaml"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam/internal/requiredfields"
)

// A decoder says what it could not read by quoting it: a duration, a timestamp,
// the scalar YAML could not convert, and for a document without a kind the whole
// document. The document is the author's or a chart's, a refusal reaches build
// output and logs, and a credential written into the wrong field would go with
// it. So no decoder's error is printed as it is (go-kure/launcher#1862).
//
// The text is rebuilt from the shapes listed here, and a shape that is not
// listed is withheldDecodeText: a message this does not know loses its detail,
// never its secrecy. A type decides wherever the decoder gives one; a pattern
// only where it gives a plain string, each anchored, with its source named.

// withheldDecodeText stands for a decoder message of no known shape.
const withheldDecodeText = "the decoder refused a value; its message is left out, since it can quote the value"

// scrubDecodeError returns err, what a decode said about an object written
// elsewhere, as an error whose text quotes no value of that object. The cause
// is not in its chain: unwrapping would give the value back. launcher's own
// refusals of a decode, which quote nothing, are returned as they are.
func scrubDecodeError(err error) error {
	if stderrors.Is(err, errStrictRecordFull) || stderrors.Is(err, errDecoderPanicked) {
		return err
	}
	return errors.New(decodeFailureText(err))
}

// decodeFailureText is the text of scrubDecodeError.
func decodeFailureText(err error) string {
	// The parser's own errors are taken apart as it built them, not searched:
	// errors.As would reach past a layer whose text has to be rebuilt.
	switch e := err.(type) { //nolint:errorlint // see above
	case *kureerrors.ParseErrors:
		texts := make([]string, len(e.Errors))
		for i, inner := range e.Errors {
			texts[i] = decodeFailureText(inner)
		}
		return joinParseFailures(texts)
	case *kureerrors.ParseError:
		// With a cause the message is the parser's account of where it was
		// (a failed decode, an item's position); without one it is the whole
		// reason. Either is kept only when it is one of those known to name
		// no value.
		if e.Cause != nil {
			position := withheldDecodeText
			if m := parserPosition.FindStringSubmatch(e.Message); m != nil && (m[1]+m[2] == "" || registeredKindName(m[1]+m[2])) {
				position = e.Message
			} else if text, ok := unnamedListText(e.Message, unnamedListPositions); ok {
				position = text
			}
			return position + ": " + decodeFailureText(e.Cause)
		}
		// Text of the document can hold the words of one reason inside another
		// (a kind that holds the metadata words, nested too deep): a message that
		// two of them read is none of them, before any one is read.
		if unnamedListAmbiguous(e.Message, unnamedListReasons) {
			return withheldDecodeText
		}
		if parserReason(e.Message) {
			return e.Message
		}
		// The keys of a list's metadata are any text the document writes. Where
		// they are not label or annotation keys they are left out, and the
		// reason stays.
		if m := listMetadataReason.FindStringSubmatch(e.Message); m != nil && registeredKindName(m[2]) {
			return m[1] + ": its keys are left out, since they are no label or annotation keys"
		}
		if text, ok := unnamedListText(e.Message, unnamedListReasons); ok {
			return text
		}
		return withheldDecodeText
	}
	if read := readKey.FindStringSubmatch(err.Error()); read != nil && stderrors.Unwrap(err) != nil {
		// kure pkg/io/runtime.go, stringField: the key it could not read.
		return "read " + read[1] + ": " + decodeFailureText(stderrors.Unwrap(err))
	}
	switch {
	case strings.HasPrefix(err.Error(), decoderPanicPrefix):
		return decoderPanicText(err)
	case k8sruntime.IsMissingKind(err):
		return "the object states no kind"
	case k8sruntime.IsMissingVersion(err):
		return "the object states no apiVersion"
	case stderrors.Is(err, kureerrors.ErrNilRuntimeObject):
		return "the item is null, not an object"
	}
	if text, ok := jsonTypeFailure(err); ok {
		return text
	}
	var (
		syntax    yamlutil.YAMLSyntaxError
		timestamp *time.ParseError
		corrupt   base64.CorruptInputError
	)
	switch {
	case stderrors.As(err, &syntax):
		const text = "error converting YAML to JSON: not valid YAML"
		// Only the location the message starts with: what follows can quote the
		// input, a "yaml: line 7:" written there included.
		if line := yamlLine.FindStringSubmatch(syntax.Error()); line != nil {
			return text + " (line " + line[1] + ")"
		}
		return text
	case stderrors.As(err, &timestamp):
		return "a value is no timestamp"
	case stderrors.As(err, &corrupt):
		return "a value is no base64"
	case stderrors.Is(err, resource.ErrFormatWrong), stderrors.Is(err, resource.ErrNumeric), stderrors.Is(err, resource.ErrSuffix):
		return "a value is no quantity"
	}
	return plainDecodeText(err.Error())
}

// plainDecodeText is decodeFailureText for the errors that are a string and
// nothing else.
func plainDecodeText(message string) string {
	switch {
	case durationFailure.MatchString(message):
		return "a value is no duration"
	case badGroupVersion.MatchString(message):
		return "apiVersion is no group/version"
	case unreadableKind.MatchString(message):
		return "the apiVersion and kind cannot be read: the document is no mapping, or one of them is no string"
	case isFoldedKeyReason(message):
		return message
	case unknownJSONField.MatchString(message):
		// The key is any text the object writes, so it is written only where it
		// is readable (go-kure/launcher#1878).
		if key, err := strconv.Unquote(strings.TrimPrefix(message, unknownFieldPrefixText)); err == nil && !requiredfields.Readable(key) {
			return unknownFieldPrefixText + requiredfields.UnreadableKey
		}
		return message
	}
	if holds := otherItemKind.FindStringSubmatch(message); holds != nil && schemeKind(holds[1]) {
		return "the item states another apiVersion or kind than the list holds (" + holds[1] + ")"
	}
	return withheldDecodeText
}

// schemeKind reports whether text names a kind of kure's scheme, as a
// GroupVersionKind prints itself.
func schemeKind(text string) bool {
	for gvk := range kubernetes.Scheme.AllKnownTypes() {
		if gvk.String() == text {
			return true
		}
	}
	return false
}

// isFoldedKeyReason reports whether message is kure's refusal of a key that
// equals one it reads only after case folding (kure pkg/io/runtime.go,
// foldedKeys): the key, and twice the spelling it folds to. No value is
// printed.
func isFoldedKeyReason(message string) bool {
	m := foldedKeyMessage.FindStringSubmatch(message)
	return m != nil && m[2] == m[3] && strings.EqualFold(m[1], m[2])
}

// unnamedList stands for the kind of a list whose refusal is kept without it.
const unnamedList = "a list (its kind is left out)"

// unnamedListMessage is a refusal of a list whose kind is not a kind of the
// scheme (a kind with a space, or any text that ends in List), and the text that
// stands for it: fixed words, and the digits kure writes
// where the pattern captures them.
type unnamedListMessage struct {
	pattern *regexp.Regexp
	text    string
}

// The refusals kure's flattenList gives of a list (pkg/io/runtime.go), for a
// kind that is not one of the scheme's: the kind of a list of a kind the scheme
// does not register is any text that ends in List, a space included
// (decodeUnregistered). The kind is the document's text, so it is not printed.
// A kind of the scheme, which is no text of the document, is kept as it is
// (listKind).
//
// A reason is a refusal with no cause and a position is one with a cause, so
// each is read only as what kure makes of it: the other kind of message with
// the same words is no such refusal and stays left out.
var (
	unnamedListReasons = []unnamedListMessage{
		{
			// Nothing after the kind is printed, the count of lists included:
			// where the kind is free text, so is what a pattern takes from behind it.
			regexp.MustCompile(`^` + parseObjectPrefix + `(?s:.*List) is nested more than \d+ lists deep$`),
			parseObjectPrefix + unnamedList + ` is nested too deep`,
		},
		{
			// The keys are any text of the document, and with a kind that is
			// free text no split of the two is safe: both are left out.
			regexp.MustCompile(`^` + parseObjectPrefix + `(?s:.*List) has metadata of its own that its items cannot keep: (?:annotations|labels) (?s:.*)$`),
			parseObjectPrefix + unnamedList + ` has metadata of its own that its items cannot keep: its keys are left out`,
		},
	}
	unnamedListPositions = []unnamedListMessage{
		{
			regexp.MustCompile(`^` + parseObjectPrefix + `failed to read the (items|metadata) of (?s:.*List)$`),
			parseObjectPrefix + `failed to read the ${1} of ` + unnamedList,
		},
		{
			regexp.MustCompile(`^` + parseObjectPrefix + `item (\d+) of (?s:.*List)$`),
			parseObjectPrefix + `item ${1} of ` + unnamedList,
		},
	}
)

// unnamedListText is the text for message where exactly one of messages
// matches it, and whether one does. Text of the document can hold the words of
// another message (a metadata key that ends in "List is nested more than 7
// lists deep"), so a message that two read the same way is none of them: which
// of the two it is cannot be told, and a reason claimed for the wrong one would
// be a false statement about the refusal.
func unnamedListText(message string, messages []unnamedListMessage) (string, bool) {
	read := matchingUnnamedLists(message, messages)
	if len(read) != 1 {
		return "", false
	}
	return read[0].pattern.ReplaceAllString(message, read[0].text), true
}

// unnamedListAmbiguous reports whether two of messages read message alike.
func unnamedListAmbiguous(message string, messages []unnamedListMessage) bool {
	return len(matchingUnnamedLists(message, messages)) > 1
}

// matchingUnnamedLists are the messages that read message.
func matchingUnnamedLists(message string, messages []unnamedListMessage) []unnamedListMessage {
	var read []unnamedListMessage
	for _, m := range messages {
		if m.pattern.MatchString(message) {
			read = append(read, m)
		}
	}
	return read
}

// parserReason reports whether message is a reason kure's parser gives without
// a cause that names keys, kinds and Go types only (kure pkg/io/runtime.go:
// parseErrorsOfKeys, flattenList twice, requireObject).
func parserReason(message string) bool {
	reason, found := strings.CutPrefix(message, parseObjectPrefix)
	return found && (isFoldedKeyReason(reason) ||
		slices.ContainsFunc(parserReasons, func(r *regexp.Regexp) bool { return registeredListKind(r.FindStringSubmatch(reason)) }))
}

// registeredListKind reports whether match, the submatches of a pattern that
// holds listKind as its first group, is one and names a kind of the scheme; a
// pattern with no such group matches as it is. The kind of a list of a kind the
// scheme does not register is any text of the document that ends in List, and
// is not printed: the refusal goes to the unnamed list texts instead.
func registeredListKind(match []string) bool {
	if match == nil {
		return false
	}
	return len(match) == 1 || registeredKindName(match[1])
}

const parseObjectPrefix = `parse error in Kubernetes object: `

const (
	// listKeys is the keys of one metadata field as kure lists them: the
	// characters a label or annotation key is made of.
	listKeys = `[\w./-]+(?:, [\w./-]+)*`
	// listKind is a list's kind: it ends in List, and holds no space. It is a
	// capture group, because the text is kept only where the kind is one of the
	// scheme's (registeredListKind): the kind of an unregistered list is the
	// document's own text.
	listKind = `(\S*List)`
)

var (
	foldedKeyMessage = regexp.MustCompile(`^the key "((?i:apiVersion|kind|items))" equals "(apiVersion|kind|items)" only after case folding; write it "(apiVersion|kind|items)" or remove it$`)

	parserReasons = []*regexp.Regexp{
		regexp.MustCompile(`^` + listKind + ` is nested more than \d+ lists deep$`),
		regexp.MustCompile(`^` + listKind + ` has metadata of its own that its items cannot keep: (?:annotations|labels) ` + listKeys + `(?:; labels ` + listKeys + `)?$`),
		regexp.MustCompile(`^object of type \*?[\w.]+ does not implement client\.Object$`),
	}
	// kure pkg/io/runtime.go, flattenList: the same reason, whatever the keys.
	// Its groups are the reason up to its keys, and the kind.
	listMetadataReason = regexp.MustCompile(`^(` + parseObjectPrefix + listKind + ` has metadata of its own that its items cannot keep): (?:annotations|labels) (?s:.*)$`)

	// parserPosition are the messages kure's parser wraps a cause in
	// (kure pkg/io/runtime.go: parseStream, decodeDocument,
	// decodeUnregistered, flattenList). A list's position holds its kind in the
	// first or the second group, and is kept only for a kind of the scheme.
	parserPosition = regexp.MustCompile(`^parse error in (?:YAML document: failed to decode document|Kubernetes object: (?:failed to decode (?:unstructured )?object|item \d+ of ` + listKind + `|failed to read the (?:items|metadata) of ` + listKind + `))$`)
	// kure pkg/io/runtime.go, stringField.
	readKey = regexp.MustCompile(`^read (apiVersion|kind): `)
	// encoding/json, a decoder with DisallowUnknownFields: the field's name,
	// any text the object writes as a key, as the decoder quotes it.
	unknownJSONField = regexp.MustCompile(`^json: unknown field "(?:[^"\\]|\\.)*"$`)
	// unknownFieldPrefixText starts that message, up to where the key follows.
	unknownFieldPrefixText = "json: unknown field "

	// time/format.go, ParseDuration.
	durationFailure = regexp.MustCompile(`^time: (?:invalid duration|unknown unit|missing unit in duration) `)
	// k8s.io/apimachinery pkg/runtime/schema/group_version.go, ParseGroupVersion.
	badGroupVersion = regexp.MustCompile(`^unexpected GroupVersion string: `)
	// k8s.io/apimachinery pkg/runtime/serializer/json/meta.go, Interpret.
	unreadableKind = regexp.MustCompile(`^couldn't get version/kind; json parse error: `)
	// kure pkg/io/runtime.go, decodeTypedItem: only what the list holds, which
	// is a kind of the scheme (schemeKind), is kept.
	otherItemKind = regexp.MustCompile(`^the item states (?s:.*), the list holds ([\w./-]+, Kind=\w+)$`)
	// go.yaml.in/yaml, "yaml: line N: ..." as sigs.k8s.io/yaml wraps it.
	yamlLine = regexp.MustCompile(`^(?:error converting YAML to JSON: )?yaml: line (\d+): `)
	// kure pkg/io/runtime.go, flattenList.
	itemPosition = regexp.MustCompile(`^` + parseObjectPrefix + `item (\d+) of `)
)

// jsonTypeFailure is the text for a value of the wrong JSON type: the field,
// the type it takes and the type of what stands there. The decoder describes a
// number by its digits, which are left out. The error is encoding/json's, or
// that of the copy of it the Kubernetes decoders use (sigs.k8s.io/json), whose
// type no other package can name, so both are read by reflection.
func jsonTypeFailure(err error) (string, bool) {
	var std *json.UnmarshalTypeError
	var found any
	if stderrors.As(err, &std) {
		found = std
	} else {
		for e := err; e != nil; e = stderrors.Unwrap(e) {
			t := reflect.TypeOf(e)
			if t.Kind() == reflect.Pointer && t.Elem().Name() == "UnmarshalTypeError" && strings.HasPrefix(t.Elem().PkgPath(), "sigs.k8s.io/json/") {
				found = e
				break
			}
		}
	}
	if found == nil {
		return "", false
	}
	// The type is exported by encoding/json and a decoding type of its own can
	// build one, so each part is held to what a decoder writes there: a JSON
	// kind, and names the API types declare (declaredName).
	v := reflect.ValueOf(found).Elem()
	value, _, _ := strings.Cut(v.FieldByName("Value").String(), " ")
	goType, _ := v.FieldByName("Type").Interface().(reflect.Type)
	structName, field := v.FieldByName("Struct").String(), v.FieldByName("Field").String()
	undeclared := func(name string) bool { return name != "" && !declaredName(name) }
	// A decoder that reads into a type it declares inside its own method names
	// that type, which no scheme type reaches (decoderLocalTypes). Only the
	// struct can be one: a field path is JSON names.
	unknownStruct := undeclared(structName) && !decoderLocalTypes[structName]
	if !jsonValueKinds[value] || goType == nil || unknownStruct || (field != "" && slices.ContainsFunc(strings.Split(field, "."), undeclared)) {
		return withheldDecodeText, true
	}
	into := "Go value"
	if structName != "" || field != "" {
		into = "Go struct field " + structName + "." + field
	}
	return fmt.Sprintf("json: cannot unmarshal %s into %s of type %v", value, into, goType), true
}

// jsonValueKinds are the words a JSON decoder names the value it found by.
var jsonValueKinds = map[string]bool{"array": true, "bool": true, "null": true, "number": true, "object": true, "string": true}

// schemeReach is what a walk of kure's scheme reaches: the struct types, and
// the import path of the package of every named type, a struct or not.
type schemeReach struct {
	structs  []reflect.Type
	packages map[string]bool
}

// schemeTypes are the types reached from a kind of kure's scheme, through
// fields, pointers, slices, arrays and maps.
var schemeTypes = sync.OnceValue(func() schemeReach {
	// The scheme is empty until it is registered, and a walk that ran before
	// would stay empty: every type error would then be left out.
	_ = kubernetes.RegisterSchemes()
	reach := schemeReach{packages: map[string]bool{}}
	seen := map[reflect.Type]bool{}
	var read func(t reflect.Type)
	read = func(t reflect.Type) {
		for {
			if t.Name() != "" && t.PkgPath() != "" {
				reach.packages[t.PkgPath()] = true
			}
			if t.Kind() != reflect.Pointer && t.Kind() != reflect.Slice && t.Kind() != reflect.Array && t.Kind() != reflect.Map {
				break
			}
			t = t.Elem()
		}
		if t.Kind() != reflect.Struct || seen[t] {
			return
		}
		seen[t] = true
		reach.structs = append(reach.structs, t)
		for i := range t.NumField() {
			read(t.Field(i).Type)
		}
	}
	for _, t := range kubernetes.Scheme.AllKnownTypes() {
		read(t)
	}
	return reach
})

// declaredNames are the names a decode error's struct and field path are made
// of: of every type reached from a kind of kure's scheme, the type's own name,
// its fields' JSON names and the Go names of the types it embeds.
var declaredNames = sync.OnceValue(func() map[string]bool {
	names := map[string]bool{}
	for _, t := range schemeTypes().structs {
		names[t.Name()] = true
		for i := range t.NumField() {
			f := t.Field(i)
			name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
			if name == "" || f.Anonymous {
				names[f.Name] = true
			}
			names[name] = true
		}
	}
	return names
})

func declaredName(name string) bool { return declaredNames()[name] }

// decoderLocalTypes are the types the decoders of kure's scheme declare inside
// their own method and read into: kure pkg/kubernetes/victoriametrics/api/v1beta1
// types.go, RelabelConfig.UnmarshalJSON (rcfg) and HTTPConfig and TLSConfig's (pc);
// garage-operator api/v1beta1 garagekey_types.go, BucketRef.UnmarshalJSON (alias).
// Reflection cannot reach a type declared in a function, so a decode error that
// names one would be left out unless the scheme declares the same name, as it
// does alias (a JSON field of an ArtifactGenerator source). What is printed of
// such an error is rebuilt from the JSON kind, the Go type, the name and the
// field path, none a value of the document. The list is held to the pinned
// source by TestDecoderLocalTypes_MatchPinnedSource, so a bump that adds a
// local type of an unlisted name fails there (go-kure/launcher#1889).
var decoderLocalTypes = map[string]bool{"alias": true, "pc": true, "rcfg": true}

// decoderPanicPrefix starts kure's report of a decoder that panicked
// (kure pkg/io/runtime.go, decoderPanic), which names the object by its kind
// and name and wraps the panic's value.
const decoderPanicPrefix = "the decoder panicked on "

// decoderPanicObject is that report's start as kure's describeObject writes it:
// the kind, or "the object", and the quoted name where the object states one.
var decoderPanicObject = regexp.MustCompile(`^` + decoderPanicPrefix + `(?:the object|\w+)(?: "(?:[^"\\]|\\.)*")?$`)

// decoderPanicText keeps the object kure names and the one panic value known to
// hold nothing of what was being read (panicText).
func decoderPanicText(err error) string {
	cause := stderrors.Unwrap(err)
	if cause == nil {
		return withheldDecodeText
	}
	object := strings.TrimSuffix(err.Error(), ": "+cause.Error())
	if !decoderPanicObject.MatchString(object) {
		return withheldDecodeText
	}
	return object + ": " + panicText(cause.Error())
}

// nilDereference is the message of the Go runtime error a nil pointer raises.
// It is fixed text. Other runtime errors print an index or a bound, which can
// come from the document, and any type can pass itself off as one.
const nilDereference = "runtime error: invalid memory address or nil pointer dereference"

// panicText is what is printed of a decoder's panic value.
func panicText(value string) string {
	if value == nilDereference {
		return nilDereference
	}
	return withheldDecodeText
}

// joinParseFailures joins texts as kure's ParseErrors does.
func joinParseFailures(texts []string) string {
	if len(texts) == 1 {
		return texts[0]
	}
	return "multiple parse errors: " + strings.Join(texts, "; ")
}

// manifestDecodeError is decodeManifestDocuments' refusal of raw: every
// document that does not decode, by its position and the object it states, in
// the order of the input. docs are the documents of raw up to where it stops
// being YAML or JSON, splitErr that point's error, and err the parser's error
// that stopped the decode.
func manifestDecodeError(raw []byte, docs [][]byte, splitErr, err error) error {
	var failures []string
	for i, doc := range docs {
		_, docErr := parseManifest(doc)
		for _, e := range parseFailures(docErr) {
			failures = append(failures, fmt.Sprintf("document %d%s: %s", i+1, objectRef(doc, e), decodeFailureText(e)))
		}
	}
	if splitErr != nil {
		// The parser reads on past a document that is not YAML and says so for
		// each; its other errors are of documents, named above or not read here.
		_, whole := parseManifest(raw)
		found := false
		for _, e := range parseFailures(whole) {
			var pe *kureerrors.ParseError
			if stderrors.As(e, &pe) && pe.Message == "parse error in YAML document: failed to decode document" {
				failures, found = append(failures, decodeFailureText(pe)), true
			}
		}
		if !found {
			failures = append(failures, decodeFailureText(splitErr))
		}
	}
	if len(failures) == 0 {
		return scrubDecodeError(err)
	}
	return errors.New(joinParseFailures(failures))
}

// parseFailures are the errors of err: each of a ParseErrors, err itself
// otherwise, and none of nil.
func parseFailures(err error) []error {
	if err == nil {
		return nil
	}
	var all *kureerrors.ParseErrors
	if stderrors.As(err, &all) {
		return all.Errors
	}
	return []error{err}
}

// objectRef names the object err is about, in parentheses behind a space: the
// one doc states, or for an item of a list the item the parser's positions lead
// to. It is empty where nothing names it.
func objectRef(doc []byte, err error) string {
	for {
		var pe *kureerrors.ParseError
		if !stderrors.As(err, &pe) {
			break
		}
		if at := itemPosition.FindStringSubmatch(pe.Message); at != nil {
			var list struct {
				Items []json.RawMessage `json:"items"`
			}
			i, convErr := strconv.Atoi(at[1])
			if convErr != nil || json.Unmarshal(doc, &list) != nil || i >= len(list.Items) {
				break
			}
			doc = list.Items[i]
		}
		err = pe.Cause
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(doc, &fields) != nil {
		return ""
	}
	var metadata map[string]json.RawMessage
	_ = json.Unmarshal(fields["metadata"], &metadata)
	kind, _ := statedString(fields, "kind")
	name, _ := statedString(metadata, "name")
	if namespace, _ := statedString(metadata, "namespace"); namespace != "" && name != "" {
		name = namespace + "/" + name
	}
	// A kind the scheme does not have may be any text written into the field,
	// so it is not printed as the object's kind.
	if !registeredKindName(kind) {
		kind = ""
	}
	switch {
	case name == "" && kind == "":
		return ""
	case name == "":
		return " (" + kind + ")"
	case kind == "":
		kind = "object"
	}
	return fmt.Sprintf(" (%s %q)", kind, name)
}

// registeredKindName reports whether some kind of kure's scheme is named kind.
func registeredKindName(kind string) bool {
	for gvk := range kubernetes.Scheme.AllKnownTypes() {
		if gvk.Kind == kind {
			return true
		}
	}
	return false
}
