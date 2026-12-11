package builtin_test

import (
	"encoding/json"
	stderrors "errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/go-kure/launcher/pkg/oam/builtin"
)

// The decoder's own text quotes what it could not read: a type that decodes
// itself puts the whole value in the error it returns, and an unknown key is
// quoted as the author wrote it. The document is the author's and a refusal
// reaches build output and logs, so a credential written into the wrong field
// would go with it (go-kure/launcher#1878). DecodeStrictJSON names the kind of
// the value and writes only a Readable key.

// scrubSentinel stands for a credential an author wrote.
const scrubSentinel = "SENTINEL-s3cr3t"

// stringOrList is a type that decodes itself and refuses an object by quoting
// it whole, as the string-or-list type of the VictoriaMetrics operator does
// (kure pkg/kubernetes/victoriametrics/api/v1beta1, StringOrArray).
type stringOrList []string

func (s *stringOrList) UnmarshalJSON(data []byte) error {
	var one string
	if json.Unmarshal(data, &one) == nil {
		*s = []string{one}
		return nil
	}
	var many []string
	if json.Unmarshal(data, &many) == nil {
		*s = many
		return nil
	}
	return &json.UnmarshalTypeError{Value: string(data), Type: reflect.TypeFor[map[string]any]()}
}

// oddlyQuoting refuses everything with a Value that is no JSON at all.
type oddlyQuoting string

func (o *oddlyQuoting) UnmarshalJSON(data []byte) error {
	return &json.UnmarshalTypeError{Value: "bad " + string(data), Type: reflect.TypeFor[string]()}
}

// eagerWrap is the error of a type that wraps what it got into its own, with the
// text of the wrapper written when it is made (kure's errors.Wrap does).
type eagerWrap struct {
	text  string
	cause error
}

func (e *eagerWrap) Error() string { return e.text }
func (e *eagerWrap) Unwrap() error { return e.cause }

// wrapsTheList decodes a list as stringOrList does and wraps its refusal.
type wrapsTheList struct{ List stringOrList }

func (w *wrapsTheList) UnmarshalJSON(data []byte) error {
	if err := json.Unmarshal(data, &w.List); err != nil {
		return &eagerWrap{text: "cannot parse the list: " + err.Error(), cause: err}
	}
	return nil
}

// parsedDuration is a type that decodes itself and refuses with the plain text of
// time.ParseDuration, which quotes the string it was given, as the Duration of
// the Kubernetes API does.
type parsedDuration time.Duration

func (d *parsedDuration) UnmarshalJSON(data []byte) error {
	var text string
	if err := json.Unmarshal(data, &text); err != nil {
		return err
	}
	parsed, err := time.ParseDuration(text)
	*d = parsedDuration(parsed)
	return err
}

type scrubSpec struct {
	Items     []scrubInner          `json:"items,omitempty"`
	Interval  parsedDuration        `json:"interval,omitempty"`
	Intervals []parsedDuration      `json:"intervals,omitempty"`
	Wrapped   wrapsTheList          `json:"wrapped,omitempty"`
	Name      string                `json:"name,omitempty"`
	Count     int                   `json:"count,omitempty"`
	URLPrefix stringOrList          `json:"url_prefix,omitempty"`
	Odd       oddlyQuoting          `json:"odd,omitempty"`
	Inner     *scrubInner           `json:"inner,omitempty"`
	ByName    map[string]scrubInner `json:"byName,omitempty"`
}

type scrubInner struct {
	Name string `json:"name,omitempty"`
}

func TestDecodeStrictJSON_NamesTheKindOfAValueItCouldNotRead(t *testing.T) {
	url := "https://user:" + scrubSentinel + "@backend.example"
	for name, tc := range map[string]struct {
		src  map[string]any
		want []string
	}{
		"an object where the type reads a string or a list": {
			map[string]any{"url_prefix": map[string]any{"url": url}},
			[]string{"json: cannot unmarshal object into Go struct field scrubSpec.url_prefix of type map[string]interface {}"},
		},
		"the same inside a nested object": {
			map[string]any{"inner": map[string]any{"name": "n"}, "url_prefix": map[string]any{"k": []any{url}}},
			[]string{"scrubSpec.url_prefix", "cannot unmarshal object"},
		},
		// The wrapper's text was made with the value in it: it is the typed
		// error, and not the wrapper, that is returned.
		"an error a type wrapped into its own": {
			map[string]any{"wrapped": map[string]any{"url": url}},
			[]string{"json: cannot unmarshal object into Go struct field scrubSpec.wrapped of type map[string]interface {}"},
		},
		"a value of no JSON kind": {
			map[string]any{"odd": url},
			[]string{"scrubSpec.odd", "cannot unmarshal value"},
		},
		// The decoder's own field path keeps the names the type declares and a list
		// index, and stops at a map's key, which is the author's text.
		"a wrong type in a list": {
			map[string]any{"items": []any{map[string]any{"name": "a"}, map[string]any{"name": 5}}},
			[]string{"into Go struct field scrubSpec.items.1.name of type string"},
		},
		"a wrong type under a map entry named by a URL": {
			map[string]any{"byName": map[string]any{url: map[string]any{"name": 5}}},
			[]string{"into Go struct field scrubSpec.byName.[a key that could not be read] of type string"},
		},
		// The kind words are the decoder's own, for a type the decode itself checks.
		"a string where a number is read": {
			map[string]any{"count": scrubSentinel},
			[]string{"json: cannot unmarshal string into Go struct field scrubSpec.count of type int"},
		},
		"a number where a string is read": {
			map[string]any{"name": 1234.5},
			[]string{"json: cannot unmarshal number into Go struct field scrubSpec.name of type string"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			_, _, err := builtin.DecodeStrictJSON[scrubSpec](tc.src)
			if err == nil {
				t.Fatal("a document that did not decode was accepted")
			}
			if strings.Contains(err.Error(), scrubSentinel) || strings.Contains(err.Error(), "1234") {
				t.Fatalf("the refusal quotes the value: %v", err)
			}
			for _, want := range tc.want {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("err = %q, want it to contain %q", err, want)
				}
			}
			// The error is still the decoder's own kind, for a caller that reads it.
			var typed *json.UnmarshalTypeError
			if !stderrors.As(err, &typed) {
				t.Errorf("err = %T, want an *json.UnmarshalTypeError in its chain", err)
			}
		})
	}
}

// A type that decodes itself can refuse with a plain text that quotes the string
// it was given. Where such a string of the properties, a value or a key that is
// not Readable, is in the text, the refusal is the field and the Go type and not
// the text; a text with none of them is the decoder's own, as it was.
func TestDecodeStrictJSON_LocatesAnErrorThatQuotesTheInput(t *testing.T) {
	url := "https://user:" + scrubSentinel + "@backend.example"
	for name, tc := range map[string]struct {
		src  map[string]any
		want []string
	}{
		"a duration written as a URL": {
			map[string]any{"interval": url},
			[]string{"json: cannot unmarshal value into Go struct field scrubSpec.interval of type builtin_test.parsedDuration"},
		},
		"a duration in a list written as a URL": {
			map[string]any{"intervals": []any{"1s", url}},
			[]string{"scrubSpec.intervals of type builtin_test.parsedDuration"},
		},
		"a duration with a space in it": {
			map[string]any{"interval": "5 minutes"},
			[]string{"scrubSpec.interval of type builtin_test.parsedDuration"},
		},
		// The controls: a plain wrong duration keeps the decoder's useful text.
		"a plain wrong duration": {
			map[string]any{"interval": "5x"},
			[]string{`time: unknown unit "x" in duration "5x"`},
		},
		"a plain wrong duration in a list": {
			map[string]any{"intervals": []any{"1s", "abc"}},
			[]string{`time: invalid duration "abc"`},
		},
	} {
		t.Run(name, func(t *testing.T) {
			_, _, err := builtin.DecodeStrictJSON[scrubSpec](tc.src)
			if err == nil {
				t.Fatal("a document that did not decode was accepted")
			}
			if strings.Contains(err.Error(), scrubSentinel) || strings.Contains(err.Error(), "5 minutes") {
				t.Fatalf("the refusal quotes the value: %v", err)
			}
			for _, want := range tc.want {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("err = %q, want it to contain %q", err, want)
				}
			}
		})
	}
	t.Run("a key that is not readable, in a text that has it", func(t *testing.T) {
		// A refusal that names a key of the map the author wrote, as a map type's
		// own decoder can, is held to the same test.
		_, _, err := builtin.DecodeStrictJSON[scrubSpec](map[string]any{"byName": map[string]any{url: map[string]any{"name": 1}}})
		if err == nil || strings.Contains(err.Error(), scrubSentinel) {
			t.Fatalf("err = %v, want a refusal quoting no key", err)
		}
	})
}

func TestDecodeStrictJSON_WritesOnlyAReadableUnknownKey(t *testing.T) {
	const unread = "[a key that could not be read]"
	for name, tc := range map[string]struct {
		src  map[string]any
		want string
	}{
		"a URL with a password":       {map[string]any{"https://user:" + scrubSentinel + "@backend.example": 1}, "json: unknown field " + unread},
		"nested":                      {map[string]any{"inner": map[string]any{"https://user:" + scrubSentinel + "@backend.example": 1}}, "json: unknown field " + unread},
		"text around a credential":    {map[string]any{"Bearer " + scrubSentinel: 1}, "json: unknown field " + unread},
		"an escape in the key":        {map[string]any{"a\"b" + scrubSentinel: 1}, "json: unknown field " + unread},
		"a readable key, as written":  {map[string]any{"relaseName": 1}, `json: unknown field "relaseName"`},
		"a readable key with a dot":   {map[string]any{"a.b-c_d": 1}, `json: unknown field "a.b-c_d"`},
		"a readable key nested":       {map[string]any{"inner": map[string]any{"chartName": 1}}, `json: unknown field "chartName"`},
		"a free key of a map is open": {map[string]any{"byName": map[string]any{"https://u:" + scrubSentinel + "@h": map[string]any{"name": "n"}}}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			_, _, err := builtin.DecodeStrictJSON[scrubSpec](tc.src)
			if tc.want == "" {
				if err != nil {
					t.Fatalf("err = %v, want none", err)
				}
				return
			}
			if err == nil || err.Error() != tc.want {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
			if strings.Contains(err.Error(), scrubSentinel) {
				t.Fatalf("the refusal quotes the key: %v", err)
			}
		})
	}
}

// The path of an unknown key is printed by callers outside the decoder text,
// so a key that is not Readable is named there as it is in the decoder's.
func TestUnknownJSONFieldPath_WritesOnlyReadableKeys(t *testing.T) {
	const unread = "[a key that could not be read]"
	secret := "https://user:" + scrubSentinel + "@backend.example"
	for name, tc := range map[string]struct {
		src  map[string]any
		want string
	}{
		"an unknown key at the top":                 {map[string]any{secret: 1}, unread},
		"an unknown key below a struct":             {map[string]any{"inner": map[string]any{secret: 1}}, "inner." + unread},
		"an unknown key below a map entry":          {map[string]any{"byName": map[string]any{"a": map[string]any{secret: 1}}}, "byName.a." + unread},
		"a map entry that is no name, then a field": {map[string]any{"byName": map[string]any{secret: map[string]any{"bogus": 1}}}, "byName." + unread + ".bogus"},
		"readable keys, as written":                 {map[string]any{"inner": map[string]any{"bogus": 1}}, "inner.bogus"},
		"readable keys under a map, as written":     {map[string]any{"byName": map[string]any{"x-y": map[string]any{"bogus": 1}}}, "byName.x-y.bogus"},
		"a readable key with a dot, quoted":         {map[string]any{"inner": map[string]any{"a.b": 1}}, `inner["a.b"]`},
		"a map entry with a dot, then a field":      {map[string]any{"byName": map[string]any{"x.y": map[string]any{"bogus": 1}}}, `byName["x.y"].bogus`},
		"no unknown key":                            {map[string]any{"name": "n"}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			got := builtin.UnknownJSONFieldPath[scrubSpec](tc.src)
			if got != tc.want {
				t.Fatalf("path = %q, want %q", got, tc.want)
			}
			if strings.Contains(got, scrubSentinel) {
				t.Fatalf("the path quotes the key: %q", got)
			}
		})
	}
}
