package builtin_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/go-kure/launcher/pkg/oam/builtin"
)

// The cases of the first review of go-kure/launcher#1878: each is an input that
// reached an author's string into a refusal through a road the scrub did not
// cover.

// rawHolder decodes the JSON it is given into a struct, as a type that holds a
// document of its own does. Its error is the decoder's, quoting the string.
type rawHolder struct{ Timeout parsedDuration }

func (r *rawHolder) UnmarshalJSON(data []byte) error {
	var inner struct {
		Timeout parsedDuration `json:"timeout"`
	}
	if err := json.Unmarshal(data, &inner); err != nil {
		return err
	}
	r.Timeout = inner.Timeout
	return nil
}

// wrapsWithTheInput wraps a type error into text that holds the data it was given.
type wrapsWithTheInput struct{}

func (w *wrapsWithTheInput) UnmarshalJSON(data []byte) error {
	var n int
	return fmt.Errorf("input %s: %w", data, json.Unmarshal(data, &n))
}

// recursiveList is a type that holds itself through a container.
type recursiveList []recursiveList

type recursiveSpec struct {
	Count int           `json:"count,omitempty"`
	Rest  recursiveList `json:"rest,omitempty"`
}

type arraySpec struct {
	A [1]parsedDuration `json:"a,omitempty"`
	Z parsedDuration    `json:"z,omitempty"`
}

type findingsSpec struct {
	Raw      rawHolder             `json:"raw,omitempty"`
	RawJSON  json.RawMessage       `json:"rawJSON,omitempty"`
	Wrapped  wrapsWithTheInput     `json:"wrapped,omitempty"`
	Anything any                   `json:"anything,omitempty"`
	Interval parsedDuration        `json:"interval,omitempty"`
	ByName   map[string]scrubInner `json:"byName,omitempty"`
}

func TestDecodeStrictJSON_FirstReviewFindings(t *testing.T) {
	url := "https://user:" + scrubSentinel + "@backend.example"
	for name, tc := range map[string]struct {
		src map[string]any
	}{
		// 1: a key given twice in a value that serializes itself: a tree keeps the
		// last, and the first is the one the decoder refused.
		"a repeated key in a raw document": {map[string]any{"raw": json.RawMessage(`{"timeout":"` + url + `","timeout":"1s"}`)}},
		// 1: a number no float64 holds must not disable the scan of the rest.
		"a number no float holds, beside a refused value": {map[string]any{"interval": url, "anything": json.Number("1e1000")}},
		// 2: a wrapper whose text holds the data while the typed error inside it
		// already names a kind.
		"a wrapper that holds the data and a typed error of kind string": {map[string]any{"wrapped": url}},
		// 3: refusals that come after a successful decode.
		"two spellings of one field under a map entry named by a URL": {map[string]any{"byName": map[string]any{url: map[string]any{"Name": "a", "name": "b"}}}},
		"a repeated key in a raw document, found after the decode":    {map[string]any{"rawJSON": json.RawMessage(`{"` + url + `":1,"` + url + `":2}`)}},
	} {
		t.Run(name, func(t *testing.T) {
			_, _, err := builtin.DecodeStrictJSON[findingsSpec](tc.src)
			if err == nil {
				t.Fatal("a document that did not decode was accepted")
			}
			if strings.Contains(err.Error(), scrubSentinel) {
				t.Fatalf("the refusal quotes what the author wrote: %v", err)
			}
		})
	}
}

// The second review: a key given twice in a raw document must not move the
// location the refusal names, and a string of the input that is only punctuation
// must not take a plain value's text away.
func TestDecodeStrictJSON_SecondReviewFindings(t *testing.T) {
	url := "https://user:" + scrubSentinel + "@backend.example"
	repeated := json.RawMessage(`{"timeout":"` + url + `","timeout":"1s"}`)
	t.Run("a repeated member is located, beside another refused field", func(t *testing.T) {
		_, _, err := builtin.DecodeStrictJSON[findingsSpec](map[string]any{"raw": repeated, "wrapped": "bad"})
		if err == nil || strings.Contains(err.Error(), scrubSentinel) {
			t.Fatalf("err = %v, want a refusal that quotes nothing", err)
		}
		if !strings.Contains(err.Error(), "findingsSpec.raw of type builtin_test.rawHolder") {
			t.Errorf("err = %q, want the field raw, which the decoder refused first, and not wrapped", err)
		}
	})
	t.Run("a repeated member is located, alone", func(t *testing.T) {
		_, _, err := builtin.DecodeStrictJSON[findingsSpec](map[string]any{"raw": repeated})
		if err == nil || strings.Contains(err.Error(), scrubSentinel) || !strings.Contains(err.Error(), "findingsSpec.raw of type builtin_test.rawHolder") {
			t.Fatalf("err = %v, want the field raw and nothing quoted", err)
		}
	})
	for _, stray := range []string{":", " ", "/", "a b", "@"} {
		t.Run("a plain value keeps its text beside the string "+stray, func(t *testing.T) {
			_, _, err := builtin.DecodeStrictJSON[findingsSpec](map[string]any{"anything": stray, "wrapped": "bad"})
			if err == nil || !strings.Contains(err.Error(), `input "bad": json: cannot unmarshal string into Go value of type int`) {
				t.Fatalf("err = %v, want the wrapper's own text, which holds none of the input but what is plain", err)
			}
		})
	}
}

type pointerSpec struct {
	RetryInterval *parsedDuration `json:"retryInterval,omitempty"`
	Timeout       *parsedDuration `json:"timeout,omitempty"`
}

// The hosted review: a JSON null under a pointer type is no failure, since
// encoding/json sets the pointer to nil and never calls the type's decoder. The
// walk skips it, so the field it names is the one the decoder refused.
func TestDecodeStrictJSON_NullPointerIsNoFailure(t *testing.T) {
	url := "https://user:" + scrubSentinel + "@backend.example"
	_, _, err := builtin.DecodeStrictJSON[pointerSpec](map[string]any{"retryInterval": nil, "timeout": url})
	if err == nil || strings.Contains(err.Error(), scrubSentinel) {
		t.Fatalf("err = %v, want a refusal that quotes nothing", err)
	}
	if !strings.Contains(err.Error(), "pointerSpec.timeout of type builtin_test.parsedDuration") {
		t.Errorf("err = %q, want the field timeout, which the decoder refused, and not retryInterval, which is null", err)
	}
	// The control: a null that is no pointer is read by the decoder, which refuses it.
	_, _, err = builtin.DecodeStrictJSON[findingsSpec](map[string]any{"interval": nil, "wrapped": "bad"})
	if err == nil || strings.Contains(err.Error(), scrubSentinel) {
		t.Fatalf("control: err = %v, want a refusal", err)
	}
}

// 4: a type that holds itself through a container ends the name walk.
func TestDecodeStrictJSON_RecursiveContainerType(t *testing.T) {
	done := make(chan error, 1)
	go func() {
		_, _, err := builtin.DecodeStrictJSON[recursiveSpec](map[string]any{"count": "bad"})
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "cannot unmarshal string into Go struct field recursiveSpec.count") {
			t.Fatalf("err = %v, want the type error of count", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the walk over a type that holds itself did not end")
	}
}

// 6: the walk reads only the elements a fixed array holds.
func TestDecodeStrictJSON_FixedArrayBoundsTheWalk(t *testing.T) {
	url := "https://user:" + scrubSentinel + "@backend.example"
	_, _, err := builtin.DecodeStrictJSON[arraySpec](map[string]any{"a": []any{"1s", url}, "z": url})
	if err == nil || strings.Contains(err.Error(), scrubSentinel) {
		t.Fatalf("err = %v, want a refusal that quotes nothing", err)
	}
	if !strings.Contains(err.Error(), "arraySpec.z of type builtin_test.parsedDuration") {
		t.Errorf("err = %q, want the field z, which the decoder refused, and not a", err)
	}
}
