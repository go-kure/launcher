package components

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	kureerrors "github.com/go-kure/kure/pkg/errors"
)

// The two gaps of go-kure/launcher#1889: a refusal left out text it could
// safely show, because a decoder's own local type and a list kind with a space
// were no names it knew. The controls say what stays left out.

// TestDecodeError_LocalTypeNames: a JSON type error that names a type a pinned
// decoder declares inside its method keeps its message, and a name that is no
// such type is still left out.
func TestDecodeError_LocalTypeNames(t *testing.T) {
	t.Run("a relabel config of VictoriaMetrics", func(t *testing.T) {
		_, err := decodeManifestDocuments([]byte(vmSingleWith("  inlineRelabelConfig:\n  - action: 123\n")))
		wantNoValue(t, err, "123", "cannot unmarshal number into Go struct field rcfg.action of type string")
	})
	typeError := func(structName, field string) error {
		return &json.UnmarshalTypeError{Value: "string", Struct: structName, Field: field, Type: reflect.TypeFor[int]()}
	}
	t.Run("the local types, with a field they have", func(t *testing.T) {
		for _, name := range []string{"rcfg", "pc"} {
			wantNoValue(t, scrubDecodeError(typeError(name, "action")), decodeSentinel,
				"json: cannot unmarshal string into Go struct field "+name+".action of type int")
		}
	})
	t.Run("controls: a name or a field that is none of those is left out", func(t *testing.T) {
		for name, err := range map[string]error{
			"a name written by a decoding type": typeError(decodeSentinel, "action"),
			"a local type with a field of text": typeError("rcfg", "a="+decodeSentinel),
			"a longer name":                     typeError("rcfgx", "action"),
			"another case":                      typeError("Rcfg", "action"),
			"a name that is no identifier":      typeError("rcfg "+decodeSentinel, "action"),
		} {
			t.Run(name, func(t *testing.T) {
				wantNoValue(t, scrubDecodeError(err), decodeSentinel, withheldDecodeText)
			})
		}
	})
}

// vmSingleWith is a VMSingle whose spec is spec, two-space indented.
func vmSingleWith(spec string) string {
	return "apiVersion: operator.victoriametrics.com/v1beta1\nkind: VMSingle\nmetadata:\n  name: v\n  namespace: demo\nspec:\n" + spec
}

// unregisteredLists are documents of a list whose kind the scheme does not
// register and that has a space: kure's parser reads each as a list, since the
// kind ends in List and items is stated. Each refusal of it names the kind.
func unregisteredLists() map[string]struct {
	doc   string
	wants []string
} {
	const kind = "apiVersion: example.com/v1\nkind: Widget List\n"
	nested := "{apiVersion: example.com/v1, kind: Widget List, items: [{apiVersion: example.com/v1, kind: Widget, spec: {k: S3NTINEL}}]}"
	for range 9 {
		nested = "{apiVersion: example.com/v1, kind: Widget List, items: [" + nested + "]}"
	}
	const left = "a list (its kind is left out)"
	return map[string]struct {
		doc   string
		wants []string
	}{
		"metadata keys that are no keys": {
			kind + "metadata:\n  annotations:\n    \"odd key\": S3NTINEL\nitems: []\n",
			[]string{left + " has metadata of its own that its items cannot keep: its keys are left out"},
		},
		"metadata keys that are keys": {
			kind + "metadata:\n  labels:\n    app: S3NTINEL\nitems: []\n",
			[]string{left + " has metadata of its own that its items cannot keep: its keys are left out"},
		},
		"metadata that cannot be read": {
			kind + "metadata: S3NTINEL\nitems: []\n",
			[]string{"failed to read the metadata of " + left},
		},
		"items that cannot be read": {
			kind + "items: S3NTINEL\n",
			[]string{"failed to read the items of " + left},
		},
		"a null item": {
			kind + "items:\n- null\n",
			[]string{"item 0 of " + left + ": the item is null, not an object"},
		},
		"lists nested too deep": {
			nested + "\n",
			[]string{left + " is nested too deep"},
		},
	}
}

// TestDecodeError_ListKindWithSpace: the refusal of a list whose kind has a
// space keeps its reason and leaves the kind out.
func TestDecodeError_ListKindWithSpace(t *testing.T) {
	for name, tc := range unregisteredLists() {
		t.Run(name, func(t *testing.T) {
			_, err := decodeManifestDocuments([]byte(tc.doc))
			wantNoValue(t, err, decodeSentinel, tc.wants...)
			if err != nil && strings.Contains(err.Error(), "Widget") {
				t.Errorf("the kind is printed: %v", err)
			}
		})
	}
	t.Run("control: text written in the kind is left out", func(t *testing.T) {
		for name, tc := range unregisteredLists() {
			doc := strings.ReplaceAll(tc.doc, "Widget List", "Widget "+decodeSentinel+" List")
			_, err := decodeManifestDocuments([]byte(doc))
			wantNoValue(t, err, decodeSentinel, tc.wants...)
			if err == nil {
				t.Errorf("%s: no refusal", name)
			}
		}
	})
	t.Run("control: a kind that holds the words of the nesting refusal and a number", func(t *testing.T) {
		const kind = "Widget is nested more than 739182 lists deep List"
		nested := "{apiVersion: example.com/v1, kind: " + kind + ", items: [{apiVersion: example.com/v1, kind: Widget}]}"
		for range 9 {
			nested = "{apiVersion: example.com/v1, kind: " + kind + ", items: [" + nested + "]}"
		}
		_, err := decodeManifestDocuments([]byte(nested + "\n"))
		wantNoValue(t, err, "739182", "a list (its kind is left out) is nested too deep")
	})
	t.Run("control: a metadata key that holds the words of another refusal", func(t *testing.T) {
		// The document writes the words of the nesting refusal into a key, with
		// a number in them: neither the reason nor the number is printed.
		for _, key := range []string{"xList is nested more than 739182 lists deep", "Widget List is nested more than 739182 lists deep"} {
			doc := "apiVersion: example.com/v1\nkind: Widget List\nmetadata:\n  annotations:\n    \"" + key + "\": x\nitems: []\n"
			_, err := decodeManifestDocuments([]byte(doc))
			wantNoValue(t, err, "739182", withheldDecodeText)
		}
	})
	t.Run("control: a reason is read as a reason and a position as a position", func(t *testing.T) {
		cause := errors.New("x")
		for name, err := range map[string]error{
			"a nesting reason with a cause":    kureerrors.NewParseError("Kubernetes object", "WidgetList is nested more than 123 lists deep", 0, 0, cause),
			"a nesting reason, a spaced kind":  kureerrors.NewParseError("Kubernetes object", "Widget List is nested more than 123 lists deep", 0, 0, cause),
			"an item position with no cause":   kureerrors.NewParseError("Kubernetes object", "item 123 of WidgetList", 0, 0, nil),
			"a spaced item position, no cause": kureerrors.NewParseError("Kubernetes object", "item 123 of Widget List", 0, 0, nil),
			"a read position with no cause":    kureerrors.NewParseError("Kubernetes object", "failed to read the items of Widget List", 0, 0, nil),
			"a metadata reason with a cause":   kureerrors.NewParseError("Kubernetes object", "Widget List has metadata of its own that its items cannot keep: annotations a", 0, 0, cause),
		} {
			t.Run(name, func(t *testing.T) {
				got := scrubDecodeError(err)
				wantNoValue(t, got, "123", withheldDecodeText)
				if strings.Contains(got.Error(), unnamedList) {
					t.Errorf("read as a list refusal: %v", got)
				}
			})
		}
	})
	t.Run("control: a kind of the scheme is printed as it was", func(t *testing.T) {
		_, err := decodeManifestDocuments([]byte("apiVersion: apps/v1\nkind: DeploymentList\nmetadata:\n  annotations:\n    example.com/note: x\nitems: []\n"))
		wantNoValue(t, err, decodeSentinel, "DeploymentList has metadata of its own that its items cannot keep: annotations example.com/note")
	})
	t.Run("a kind with no space that is no kind of the scheme is left out", func(t *testing.T) {
		// The text of the document, whatever it holds, is not printed as a kind
		// (the strict tier took any text without a space that ends in List).
		for name, tc := range unregisteredLists() {
			for _, kind := range []string{"WidgetList", decodeSentinel + "List"} {
				doc := strings.ReplaceAll(tc.doc, "Widget List", kind)
				_, err := decodeManifestDocuments([]byte(doc))
				wantNoValue(t, err, decodeSentinel, tc.wants...)
				if err != nil && strings.Contains(err.Error(), "Widget") {
					t.Errorf("%s, kind %s: the kind is printed: %v", name, kind, err)
				}
			}
		}
	})
	t.Run("a kind that holds the words of the metadata refusal, nested too deep", func(t *testing.T) {
		// The strict tier read this message as the metadata refusal of a kind
		// that is the text before the first space, and printed that text.
		const kind = decodeSentinel + "List has metadata of its own that its items cannot keep: annotations x List"
		nested := "{apiVersion: example.com/v1, kind: \"" + kind + "\", items: [{apiVersion: example.com/v1, kind: Widget}]}"
		for range 9 {
			nested = "{apiVersion: example.com/v1, kind: \"" + kind + "\", items: [" + nested + "]}"
		}
		_, err := decodeManifestDocuments([]byte(nested + "\n"))
		wantNoValue(t, err, decodeSentinel)
	})
	t.Run("a kind that starts with a registered kind and holds the metadata words is left out whole", func(t *testing.T) {
		// Read as the metadata refusal of DeploymentList, which is a kind of the
		// scheme, this nesting refusal would be printed with a false reason:
		// two reasons read it alike, so none is claimed.
		const kind = "DeploymentList has metadata of its own that its items cannot keep: annotations x List"
		reason := kind + " is nested more than 8 lists deep"
		got := scrubDecodeError(kureerrors.NewParseError("Kubernetes object", reason, 0, 0, nil))
		if got.Error() != withheldDecodeText {
			t.Errorf("got %q, want exactly %q", got, withheldDecodeText)
		}
		nested := "{apiVersion: example.com/v1, kind: \"" + kind + "\", items: [{apiVersion: example.com/v1, kind: Widget}]}"
		for range 9 {
			nested = "{apiVersion: example.com/v1, kind: \"" + kind + "\", items: [" + nested + "]}"
		}
		_, err := decodeManifestDocuments([]byte(nested + "\n"))
		wantNoValue(t, err, "DeploymentList", "item 0 of a list (its kind is left out)", withheldDecodeText)
		if err != nil && strings.Contains(err.Error(), "has metadata") {
			t.Errorf("the refusal is read as a metadata one: %v", err)
		}
	})
	t.Run("a registered kind is printed in the other refusals too", func(t *testing.T) {
		_, err := decodeManifestDocuments([]byte("apiVersion: apps/v1\nkind: DeploymentList\nitems:\n- null\n"))
		wantNoValue(t, err, decodeSentinel, "item 0 of DeploymentList: the item is null, not an object")
	})
	t.Run("control: shapes that only resemble a list reason stay left out", func(t *testing.T) {
		const marker = " has metadata of its own that its items cannot keep: "
		// A reason is a refusal with no cause and a position one with a cause
		// (kure's flattenList), so each is built the way kure builds it.
		for name, tc := range map[string]struct {
			source, reason string
			cause          bool
		}{
			"another source":       {"YAML document", "Widget List" + marker + "annotations a", false},
			"no List ending":       {"Kubernetes object", "Widget S3NTINEL" + marker + "annotations a", false},
			"no annotations":       {"Kubernetes object", "Widget List" + marker + "password=S3NTINEL", false},
			"text after the nest":  {"Kubernetes object", "Widget List is nested more than 8 lists deep S3NTINEL", false},
			"a nest with no depth": {"Kubernetes object", "Widget List is nested more than many lists deep", false},
			"an item with a text":  {"Kubernetes object", "item S3NTINEL of Widget List", true},
			"an item of no list":   {"Kubernetes object", "item 0 of Widget S3NTINEL", true},
			"an item of no digits": {"Kubernetes object", "item 0x1 of Widget List", true},
			"a read of a text":     {"Kubernetes object", "failed to read the items of Widget List S3NTINEL", true},
			"a read of no kind":    {"Kubernetes object", "failed to read the items of ", true},
			"a read of text":       {"Kubernetes object", "failed to read the S3NTINEL of Widget List", true},
			"the metadata of text": {"Kubernetes object", "failed to read the metadata of S3NTINEL", true},
		} {
			t.Run(name, func(t *testing.T) {
				var cause error
				if tc.cause {
					cause = errors.New("x")
				}
				err := scrubDecodeError(kureerrors.NewParseError(tc.source, tc.reason, 0, 0, cause))
				wantNoValue(t, err, decodeSentinel, withheldDecodeText)
				if strings.Contains(err.Error(), unnamedList) {
					t.Errorf("read as a list refusal: %v", err)
				}
			})
		}
	})
	t.Run("positions with a cause keep their words and the index", func(t *testing.T) {
		cause := errors.New("x")
		for reason, want := range map[string]string{
			"item 7 of Widget List":                   "item 7 of " + unnamedList,
			"failed to read the items of Widget List": "failed to read the items of " + unnamedList,
			"failed to read the metadata of A B List": "failed to read the metadata of " + unnamedList,
		} {
			err := scrubDecodeError(kureerrors.NewParseError("Kubernetes object", reason, 0, 0, cause))
			wantNoValue(t, err, decodeSentinel, parseObjectPrefix+want+": "+withheldDecodeText)
		}
	})
}
