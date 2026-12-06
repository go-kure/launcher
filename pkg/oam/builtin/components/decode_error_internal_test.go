package components

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strconv"
	"strings"
	"testing"

	kureerrors "github.com/go-kure/kure/pkg/errors"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/yaml"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam"
)

// decodeSentinel stands where a document holds a value a refusal must not
// quote (go-kure/launcher#1862).
const decodeSentinel = "S3NTINEL"

// wantNoValue fails unless err is an error that holds every one of wants and
// no secret, in its own text and in that of every error it unwraps to.
func wantNoValue(t *testing.T, err error, secret string, wants ...string) {
	t.Helper()
	if err == nil {
		t.Fatal("got no error, want a refusal")
	}
	var walk func(e error)
	walk = func(e error) {
		if e == nil {
			return
		}
		if strings.Contains(e.Error(), secret) {
			t.Errorf("the error quotes %q (%T): %v", secret, e, e)
			return
		}
		// Each way an error unwraps, not one type looked for: every layer is read.
		switch u := any(e).(type) {
		case interface{ Unwrap() error }:
			walk(u.Unwrap())
		case interface{ Unwrap() []error }:
			for _, inner := range u.Unwrap() {
				walk(inner)
			}
		}
	}
	walk(err)
	for _, want := range wants {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error does not hold %q: %v", want, err)
		}
	}
}

const (
	decodeProvider   = "apiVersion: notification.toolkit.fluxcd.io/v1\nkind: Provider\nmetadata:\n  name: p\n  namespace: demo\n"
	decodeDeployment = "apiVersion: apps/v1\nkind: Deployment\nmetadata:\n  name: d\n  namespace: demo\n"
	decodeConfigMap  = "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: c\n  namespace: demo\n"
)

// decodeObjectCases are single objects of a registered kind that do not
// decode: a document of a source, and an object passthrough holds as a map.
var decodeObjectCases = []struct {
	name   string
	doc    string
	secret string
	ref    string
	wants  []string
}{
	{
		"duration", decodeProvider + "spec:\n  type: generic\n  timeout: https://hooks.example/S3NTINEL\n",
		decodeSentinel, `Provider "demo/p"`, []string{"a value is no duration"},
	},
	{
		"timestamp", decodeConfigMap + "  creationTimestamp: S3NTINEL\n",
		decodeSentinel, `ConfigMap "demo/c"`, []string{"a value is no timestamp"},
	},
	{
		"quantity", "apiVersion: v1\nkind: PersistentVolumeClaim\nmetadata:\n  name: v\n  namespace: demo\nspec:\n  resources:\n    requests:\n      storage: S3NTINEL\n",
		decodeSentinel, `PersistentVolumeClaim "demo/v"`, []string{"a value is no quantity"},
	},
	{
		"base64", "apiVersion: v1\nkind: Secret\nmetadata:\n  name: s\n  namespace: demo\ndata:\n  k: S3NTINEL!!\n",
		decodeSentinel, `Secret "demo/s"`, []string{"a value is no base64"},
	},
	{
		"wrong type", decodeDeployment + "spec:\n  replicas: S3NTINEL\n",
		decodeSentinel, `Deployment "demo/d"`, []string{"cannot unmarshal string into Go struct field DeploymentSpec.spec.replicas of type int32"},
	},
	{
		"number out of range", decodeDeployment + "spec:\n  replicas: 99999999999999\n",
		"99999999999999", `Deployment "demo/d"`, []string{"cannot unmarshal number into Go struct field DeploymentSpec.spec.replicas of type int32"},
	},
}

// decodeStreamCases are inputs a source refuses that are no single object of a
// registered kind.
var decodeStreamCases = []struct {
	name   string
	raw    string
	secret string
	wants  []string
}{
	{
		"no kind", "apiVersion: v1\nmetadata:\n  name: s\n  namespace: demo\nstringData:\n  password: S3NTINEL\n",
		decodeSentinel, []string{`document 1 (object "demo/s")`, "the object states no kind"},
	},
	{
		"no apiVersion", "kind: Secret\nmetadata:\n  name: s\nstringData:\n  password: S3NTINEL\n",
		decodeSentinel, []string{`document 1 (Secret "s")`, "the object states no apiVersion"},
	},
	{
		"bad apiVersion", "apiVersion: a/b/S3NTINEL\nkind: ConfigMap\n",
		decodeSentinel, []string{"apiVersion is no group/version"},
	},
	{
		"kind that is no string", "apiVersion: v1\nkind: [S3NTINEL]\n",
		decodeSentinel, []string{"the apiVersion and kind cannot be read"},
	},
	{
		"scalar document", "S3NTINEL\n",
		decodeSentinel, []string{"document 1", "the apiVersion and kind cannot be read"},
	},
	{
		"null mapping key", decodeConfigMap + "data:\n  ~: S3NTINEL\n",
		decodeSentinel, []string{"error converting YAML to JSON: not valid YAML"},
	},
	{
		"bad tagged scalar", decodeConfigMap + "data:\n  k: !!int S3NTINEL\n",
		decodeSentinel, []string{"error converting YAML to JSON: not valid YAML"},
	},
	{
		"unknown anchor", decodeConfigMap + "data:\n  k: *S3NTINEL\n",
		decodeSentinel, []string{"error converting YAML to JSON: not valid YAML"},
	},
	{
		"typed list item stating another kind", "apiVersion: apps/v1\nkind: DeploymentList\nitems:\n- kind: S3NTINEL\n",
		decodeSentinel, []string{"item 0 of DeploymentList", "the item states another apiVersion or kind than the list holds (apps/v1, Kind=Deployment)"},
	},
	{
		"list item", "apiVersion: v1\nkind: List\nitems:\n- apiVersion: apps/v1\n  kind: Deployment\n  metadata:\n    name: d\n  spec:\n    replicas: S3NTINEL\n",
		decodeSentinel, []string{`document 1 (Deployment "d")`, "item 0 of List", "DeploymentSpec.spec.replicas"},
	},
	// The parser's own reasons that are kept as it words them.
	{
		"folded key", "apiVersion: v1\nKind: S3NTINEL\n",
		decodeSentinel, []string{`the key "Kind" equals "kind" only after case folding`},
	},
	{
		"folded key in a typed list", "apiVersion: apps/v1\nkind: DeploymentList\nitems:\n- Kind: S3NTINEL\n",
		decodeSentinel, []string{"item 0 of DeploymentList", `the key "Kind" equals "kind" only after case folding`},
	},
	{
		"lists nested too deep", nestedLists(10, "{apiVersion: v1, kind: ConfigMap, data: {k: S3NTINEL}}"),
		decodeSentinel, []string{"List is nested more than 8 lists deep"},
	},
	{
		"list metadata", "apiVersion: v1\nkind: List\nmetadata:\n  annotations:\n    example.com/note: S3NTINEL\nitems: []\n",
		decodeSentinel, []string{"List has metadata of its own that its items cannot keep: annotations example.com/note"},
	},
	{
		"no client object", "apiVersion: v1\nkind: Status\nmessage: S3NTINEL\n",
		decodeSentinel, []string{"does not implement client.Object"},
	},
	{
		"null list item", "apiVersion: v1\nkind: List\nitems:\n- null\n- {apiVersion: v1, kind: ConfigMap, data: {k: S3NTINEL}}\n",
		decodeSentinel, []string{"item 0 of List: the item is null, not an object"},
	},
	{
		"two bad documents", decodeDeployment + "spec:\n  replicas: S3NTINEL\n---\n" + decodeProvider + "spec:\n  type: generic\n  timeout: S3NTINEL\n",
		decodeSentinel, []string{"multiple parse errors:", `document 1 (Deployment "demo/d")`, `document 2 (Provider "demo/p")`},
	},
	{
		"YAML break after a bad document", decodeDeployment + "spec:\n  replicas: S3NTINEL\n---\nkey: [S3NTINEL\n",
		decodeSentinel, []string{`document 1 (Deployment "demo/d")`, "failed to decode document", "error converting YAML to JSON: not valid YAML"},
	},
}

func nestedLists(depth int, item string) string {
	for range depth {
		item = "{apiVersion: v1, kind: List, items: [" + item + "]}"
	}
	return item + "\n"
}

// TestDecodeError_QuotesNoValue_Sources: a manifests source and a rendered
// chart refuse what does not decode, name it, and quote none of its values.
func TestDecodeError_QuotesNoValue_Sources(t *testing.T) {
	readers := map[string]struct {
		prefix string
		read   func(t *testing.T, raw string) error
	}{
		"manifests": {"manifest source: parse manifests: ", func(t *testing.T, raw string) error {
			_, err := generateManifests(t, "demo", raw)
			return err
		}},
		"chart render": {"decoding rendered manifests: ", func(_ *testing.T, raw string) error {
			_, err := decodeChartManifests([]byte(raw))
			return err
		}},
	}
	for reader, r := range readers {
		for _, tc := range decodeObjectCases {
			t.Run(reader+"/"+tc.name, func(t *testing.T) {
				wants := append([]string{r.prefix, "document 1 (" + tc.ref + ")"}, tc.wants...)
				wantNoValue(t, r.read(t, tc.doc), tc.secret, wants...)
			})
		}
		for _, tc := range decodeStreamCases {
			t.Run(reader+"/"+tc.name, func(t *testing.T) {
				wantNoValue(t, r.read(t, tc.raw), tc.secret, append([]string{r.prefix}, tc.wants...)...)
			})
		}
	}
}

// TestDecodeError_QuotesNoValue_PolicyObject: the object passthrough reads for
// the policy check is refused the same way.
func TestDecodeError_QuotesNoValue_PolicyObject(t *testing.T) {
	for _, tc := range decodeObjectCases {
		t.Run(tc.name, func(t *testing.T) {
			var object map[string]any
			if err := yaml.Unmarshal([]byte(tc.doc), &object); err != nil {
				t.Fatal(err)
			}
			_, err := policyObject(&unstructured.Unstructured{Object: object})
			wants := append([]string{"the object cannot be read, so it cannot be checked against environment policy: "}, tc.wants...)
			wantNoValue(t, err, tc.secret, wants...)
		})
	}
	// An object of a kind the scheme does not register is read by another decode.
	t.Run("unregistered kind with a number no float holds", func(t *testing.T) {
		_, err := policyObject(&unstructured.Unstructured{Object: map[string]any{
			"apiVersion": "example.com/v1", "kind": "Widget", "spec": map[string]any{"n": json.RawMessage("1e999")},
		}})
		wantNoValue(t, err, "1e999", "the object cannot be read")
	})
}

// TestDecodeError_QuotesNoValue_PodSpecAndMarkers: the decodes of a part of a
// custom object print no value either.
func TestDecodeError_QuotesNoValue_PodSpecAndMarkers(t *testing.T) {
	widget := func(spec any) *unstructured.Unstructured {
		return &unstructured.Unstructured{Object: map[string]any{"apiVersion": "example.com/v1", "kind": "Widget", "spec": spec}}
	}
	t.Run("custom object", func(t *testing.T) {
		_, _, err := readableObject(widget(json.RawMessage("1e999")), "pod", nil)
		wantNoValue(t, err, "1e999", "the object does not decode")
	})
	_, unreadable, err := readableObject(widget(nil), "field", nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		class MarkerClass
		value any
		want  string
	}{
		{MarkerHostPath, []any{map[string]any{"name": "v", "configMap": map[string]any{"defaultMode": int64(99999999999999)}}}, "spec.v is not a list of volumes this build can read"},
		{MarkerResources, map[string]any{"claims": []any{map[string]any{"name": int64(99999999999999)}}}, "spec.v is not a structure this build can read"},
		{MarkerClaimSpec, map[string]any{"volumeName": int64(99999999999999)}, "spec.v is not a structure this build can read"},
	} {
		t.Run(fmt.Sprint(tc.class), func(t *testing.T) {
			err := enforceMarkedValue(tc.class, "spec.v", tc.value, "Widget", nil, unreadable)
			wantNoValue(t, err, "99999999999999", tc.want)
		})
	}
}

// storageLimit is a policy that states a storage maximum and nothing else a
// storage marker reads.
type storageLimit struct{ oam.NoopPolicy }

func (storageLimit) MaxStorageSize() string { return "10Gi" }

// TestDecodeError_StorageMarkerQuotesNoValue: a storage-marked value that is no
// quantity is refused without it where a maximum is set.
func TestDecodeError_StorageMarkerQuotesNoValue(t *testing.T) {
	err := enforceMarkedValue(MarkerStorage, "spec.size", decodeSentinel, "Widget", &storageLimit{}, nil)
	wantNoValue(t, err, decodeSentinel, "spec.size: the value is no quantity")
}

// TestDecodeError_ForeignShapes: text that only resembles a known shape, or a
// type of a decoder's own that a decoding type built, prints nothing of it.
func TestDecodeError_ForeignShapes(t *testing.T) {
	cause := errors.New("x")
	for name, err := range map[string]error{
		"a message around a cause": kureerrors.NewParseError("Kubernetes object", "bad S3NTINEL", 0, 0, cause),
		"metadata that is no list of keys": kureerrors.NewParseError("Kubernetes object",
			"List has metadata of its own that its items cannot keep: password=S3NTINEL", 0, 0, nil),
		"a JSON type error's value":                         &json.UnmarshalTypeError{Value: "S3NTINEL", Type: reflect.TypeFor[int]()},
		"a JSON type error's field":                         &json.UnmarshalTypeError{Value: "string", Field: "a=S3NTINEL", Type: reflect.TypeFor[int]()},
		"a longer panic report":                             fmt.Errorf(`the decoder panicked on ConfigMap "c" while reading S3NTINEL: %w`, cause),
		"a panic with a bounds text":                        fmt.Errorf(`the decoder panicked on ConfigMap "c": %w`, errors.New("runtime error: index out of range [S3NTINEL]")),
		"a list that holds no kind":                         errors.New("the item states x, the list holds S3NTINEL, Kind=S3NTINEL"),
		"a folded key of two words":                         errors.New(`the key "Kind" equals "items" only after case folding; write it "apiVersion" or remove it`),
		"a JSON type error's field that looks like a name":  &json.UnmarshalTypeError{Value: "string", Field: "S3NTINEL", Type: reflect.TypeFor[int]()},
		"a JSON type error's struct that looks like a name": &json.UnmarshalTypeError{Value: "string", Struct: "S3NTINEL", Field: "spec", Type: reflect.TypeFor[int]()},
		"an unknown field with text behind it":              errors.New(`json: unknown field "a" S3NTINEL`),
	} {
		t.Run(name, func(t *testing.T) {
			got := scrubDecodeError(err)
			wantNoValue(t, got, decodeSentinel, withheldDecodeText)
		})
	}
	t.Run("a line number written in the input", func(t *testing.T) {
		_, err := decodeManifestDocuments([]byte(decodeConfigMap + "data:\n  k: !!int 'yaml: line 739182:'\n"))
		wantNoValue(t, err, "739182", "error converting YAML to JSON: not valid YAML")
	})
	t.Run("the key kure could not read", func(t *testing.T) {
		_, err := decodeManifestDocuments([]byte("apiVersion: apps/v1\nkind: DeploymentList\nitems:\n- kind: [S3NTINEL]\n"))
		wantNoValue(t, err, decodeSentinel, "item 0 of DeploymentList", "read kind: json: cannot unmarshal array into Go value of type string")
	})
	t.Run("a field a marked value does not have", func(t *testing.T) {
		// A key is the object's own text: it is written where it is readable
		// (ASCII letters, digits, ".", "-", "_"), and not otherwise
		// (go-kure/launcher#1878).
		for _, message := range []string{`json: unknown field "defaultmode"`, `json: unknown field "x-api_key.v2"`, `json: unknown field ""`} {
			wantNoValue(t, scrubDecodeError(errors.New(message)), decodeSentinel, message)
		}
		const unread = "json: unknown field [a key that could not be read]"
		for _, key := range []string{"example.com/typo", `a b"c`, "https://user:" + decodeSentinel + "@host.example", "Bearer " + decodeSentinel} {
			wantNoValue(t, scrubDecodeError(errors.New("json: unknown field "+strconv.Quote(key))), decodeSentinel, unread)
		}
	})
	t.Run("list metadata keys that are no keys", func(t *testing.T) {
		_, err := decodeManifestDocuments([]byte("apiVersion: v1\nkind: List\nmetadata:\n  annotations:\n    \"password=S3NTINEL\": x\nitems: []\n"))
		wantNoValue(t, err, decodeSentinel, "List has metadata of its own that its items cannot keep: its keys are left out")
	})
	t.Run("a JSON type error of the standard decoder keeps its field", func(t *testing.T) {
		_, unreadable, err := readableObject(&unstructured.Unstructured{Object: map[string]any{}}, "field", nil)
		if err != nil {
			t.Fatal(err)
		}
		err = enforceMarkedValue(MarkerClaimSpec, "spec.v", map[string]any{"volumeName": int64(99999999999999)}, "Widget", nil, unreadable)
		wantNoValue(t, err, "99999999999999", "cannot unmarshal number into Go struct field PersistentVolumeClaimSpec.volumeName of type string")
	})
}

// panickingDecoder panics with value on every document.
type panickingDecoder struct{ value any }

func (d panickingDecoder) Decode([]byte, *schema.GroupVersionKind, runtime.Object) (runtime.Object, *schema.GroupVersionKind, error) {
	panic(d.value)
}

// TestDecodeError_PanicValues: of a decoder's panic only a Go runtime error is
// printed; any other value may hold what was being read.
func TestDecodeError_PanicValues(t *testing.T) {
	t.Run("kure's report of a value of the decoding code", func(t *testing.T) {
		err := scrubDecodeError(fmt.Errorf(`the decoder panicked on ConfigMap "c": %w`, errors.New("bad input S3NTINEL")))
		wantNoValue(t, err, decodeSentinel, `the decoder panicked on ConfigMap "c": `+withheldDecodeText)
	})
	t.Run("a runtime error beside a value in the document", func(t *testing.T) {
		doc := strings.Replace(panickingPolicy("CiliumNetworkPolicy", icmpTypeAbsent), "  name: p\n", "  name: p\n  labels:\n    a: S3NTINEL\n", 1)
		_, err := decodeManifestDocuments([]byte(doc))
		wantNoValue(t, err, decodeSentinel, `the decoder panicked on CiliumNetworkPolicy "demo/p": runtime error: `)
	})
	t.Run("the strict decode", func(t *testing.T) {
		_, err := strictDecode(panickingDecoder{"bad input S3NTINEL"}, []byte(`{}`), nil)
		wantNoValue(t, scrubDecodeError(err), decodeSentinel, errDecoderPanicked.Error(), withheldDecodeText)
	})
}

// TestDecodeError_UnknownShape: a message of no known shape is not printed.
func TestDecodeError_UnknownShape(t *testing.T) {
	for name, err := range map[string]error{
		"a plain error":                  errors.New("something new about S3NTINEL"),
		"a reason of the parser's":       kureerrors.NewParseError("Kubernetes object", "something new about S3NTINEL", 0, 0, nil),
		"a cause under a known position": kureerrors.NewParseError("Kubernetes object", "failed to decode object", 0, 0, errors.New("S3NTINEL")),
	} {
		t.Run(name, func(t *testing.T) {
			wantNoValue(t, scrubDecodeError(err), decodeSentinel, withheldDecodeText)
		})
	}
}

// TestDecodeError_StrictRecordFull: launcher's own refusal of the strict
// decode stands as it is worded.
func TestDecodeError_StrictRecordFull(t *testing.T) {
	doc := strings.ReplaceAll(documentWithRepeatedKeys("v1", "ConfigMap", strictErrorLimit, ""), `"b"`, `"S3NTINEL"`)
	_, err := decodeManifestDocuments([]byte(doc))
	wantNoValue(t, err, decodeSentinel, `ConfigMap "web"`, errStrictRecordFull.Error())
}
