package components

import (
	"encoding/base64"
	"encoding/json"
	stderrors "errors"
	"fmt"
	"reflect"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	kureerrors "github.com/go-kure/kure/pkg/errors"
	"github.com/go-kure/kure/pkg/kubernetes"
	"k8s.io/apimachinery/pkg/api/resource"
	k8sruntime "k8s.io/apimachinery/pkg/runtime"
	yamlutil "k8s.io/apimachinery/pkg/util/yaml"

	"github.com/go-kure/launcher/pkg/errors"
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
		// reason, kept only when it is one of those known to name no value.
		if e.Cause != nil {
			return e.Message + ": " + decodeFailureText(e.Cause)
		}
		if slices.ContainsFunc(parserReasons, func(r *regexp.Regexp) bool { return r.MatchString(e.Message) }) {
			return e.Message
		}
		return withheldDecodeText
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
	case foldedKeyReason.MatchString(message):
		return message
	}
	if holds := otherItemKind.FindStringSubmatch(message); holds != nil {
		return "the item states another apiVersion or kind than the list holds (" + holds[1] + ")"
	}
	return withheldDecodeText
}

const (
	parseObjectPrefix = `parse error in Kubernetes object: `
	// foldedKeyText is kure pkg/io/runtime.go, foldedKeys: the key is
	// apiVersion, kind or items in another case, and no value is printed.
	foldedKeyText = `the key "(?i:apiVersion|kind|items)" equals "(?:apiVersion|kind|items)" only after case folding; write it "(?:apiVersion|kind|items)" or remove it`
)

var (
	foldedKeyReason = regexp.MustCompile(`^` + foldedKeyText + `$`)

	// parserReasons are the reasons kure's parser gives without a cause that
	// name keys, kinds and Go types only (kure pkg/io/runtime.go:
	// parseErrorsOfKeys, flattenList twice, requireObject).
	parserReasons = []*regexp.Regexp{
		regexp.MustCompile(`^` + parseObjectPrefix + foldedKeyText + `$`),
		regexp.MustCompile(`^` + parseObjectPrefix + `\S+ is nested more than \d+ lists deep$`),
		regexp.MustCompile(`^` + parseObjectPrefix + `\S+ has metadata of its own that its items cannot keep: (?s:.*)$`),
		regexp.MustCompile(`^` + parseObjectPrefix + `object of type \*?[\w.]+ does not implement client\.Object$`),
	}

	// time/format.go, ParseDuration.
	durationFailure = regexp.MustCompile(`^time: (?:invalid duration|unknown unit|missing unit in duration) `)
	// k8s.io/apimachinery pkg/runtime/schema/group_version.go, ParseGroupVersion.
	badGroupVersion = regexp.MustCompile(`^unexpected GroupVersion string: `)
	// k8s.io/apimachinery pkg/runtime/serializer/json/meta.go, Interpret.
	unreadableKind = regexp.MustCompile(`^couldn't get version/kind; json parse error: `)
	// kure pkg/io/runtime.go, decodeTypedItem: only what the list holds, which
	// is a kind of the scheme, is kept.
	otherItemKind = regexp.MustCompile(`^the item states (?s:.*), the list holds ([\w./-]+(?:, Kind=\w+)?)$`)
	// go.yaml.in/yaml: "yaml: line N: ...".
	yamlLine = regexp.MustCompile(`yaml: line (\d+):`)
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
	v := reflect.ValueOf(found).Elem()
	value, _, _ := strings.Cut(v.FieldByName("Value").String(), " ")
	goType, _ := v.FieldByName("Type").Interface().(reflect.Type)
	into := "Go value"
	if structName, field := v.FieldByName("Struct").String(), v.FieldByName("Field").String(); structName != "" || field != "" {
		into = "Go struct field " + structName + "." + field
	}
	return fmt.Sprintf("json: cannot unmarshal %s into %s of type %v", value, into, goType), true
}

// decoderPanicPrefix starts kure's report of a decoder that panicked
// (kure pkg/io/runtime.go, decoderPanic), which names the object by its kind
// and name and wraps the panic's value.
const decoderPanicPrefix = "the decoder panicked on "

// decoderPanicText keeps the object kure names and, of the panic's value, only
// a Go runtime error: any other value is the decoding code's own and may hold
// what it was reading.
func decoderPanicText(err error) string {
	cause := stderrors.Unwrap(err)
	if cause == nil {
		return withheldDecodeText
	}
	object := strings.TrimSuffix(err.Error(), ": "+cause.Error())
	var goError runtime.Error
	if stderrors.As(cause, &goError) {
		return object + ": " + goError.Error()
	}
	return object + ": " + withheldDecodeText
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
