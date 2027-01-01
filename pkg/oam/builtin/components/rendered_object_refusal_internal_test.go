package components

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/go-kure/kure/pkg/stack/helm"
	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam"
)

// The refusal of a rendered object is an oam.RenderedObjectRefusal
// (go-kure/launcher#2320), and output that does not parse or decode is an
// oam.RenderedDecodeFailure (go-kure/launcher#2330). No other failure of a
// chart is of either type, and none is of both.

const (
	refusedHookInList = "apiVersion: v1\nkind: List\nitems:\n- apiVersion: v1\n  kind: ConfigMap\n  metadata:\n    name: a\n" +
		"    annotations:\n      helm.sh/hook: test\n"
	refusedUndeclared = "apiVersion: apps/v1\nkind: Deployment\nmetadata:\n  name: web\nspec:\n  template:\n    spec:\n" +
		"      fieldOfALaterVersion: true\n"
	// The name is a parser's words: the type, not the text, says which failure it is.
	refusedContainers = "apiVersion: apps/v1\nkind: Deployment\nmetadata:\n  name: error-converting-yaml-to-json\nspec:\n" +
		"  template:\n    spec:\n      containers:\n      - name: a\n        image: r.example/a:1\n      - name: a\n        image: r.example/a:1\n"
	refusedPrivileged = "apiVersion: v1\nkind: Pod\nmetadata:\n  name: p\nspec:\n  containers:\n  - name: a\n    image: r.example/a:1\n" +
		"    securityContext:\n      privileged: true\n"
	// A refusal's words in output that does not parse.
	unparsable = "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: cm\ndata:\n  list carries a helm.sh/hook annotation: [unclosed\n"
	// A List whose item has an `items` that is no list: the item cannot be read.
	unreadableListItem = "apiVersion: v1\nkind: List\nitems:\n- apiVersion: v1\n  kind: ConfigMapList\n  items: 5\n"
)

func isRenderedRefusal(err error) bool {
	var refused *oam.RenderedObjectRefusal
	return errors.As(err, &refused)
}

func isRenderedDecodeFailure(err error) bool {
	var failed *oam.RenderedDecodeFailure
	return errors.As(err, &failed)
}

func TestHelmTemplateConfig_RenderedObjectRefusal(t *testing.T) {
	secret := map[string]any{"password": sensitiveValue}
	// bySecret renders with when secretValues are merged in, and without otherwise.
	bySecret := func(with, without string) renderChartFunc {
		return func(_, _ string, v map[string]any, _ ...helm.RenderOption) ([]byte, error) {
			if carriesSensitive(v) {
				return []byte(with), nil
			}
			return []byte(without), nil
		}
	}
	const plain = "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: cm\n"
	failing := func(err error) renderChartFunc {
		return func(string, string, map[string]any, ...helm.RenderOption) ([]byte, error) { return nil, err }
	}

	const (
		neither = iota
		refusal
		decode
	)
	const outOfRange = `{"apiVersion":"v1","kind":"ConfigMap","metadata":{"name":"cm"},"extra":1e400}`
	// The parser refuses these two itself, before launcher's own checks.
	const (
		itemOfAnotherKind = `{"apiVersion":"v1","kind":"ConfigMapList","items":[{"apiVersion":"v1","kind":"Secret"}]}`
		itemStatingNull   = `{"apiVersion":"v1","kind":"ConfigMapList","items":[{"apiVersion":"v1","kind":"Secret","kind":null}]}`
	)
	const undeclaredListItem = "apiVersion: v1\nkind: List\nitems:\n- apiVersion: apps/v1\n  kind: Deployment\n  metadata:\n    name: web\n" +
		"  spec:\n    template:\n      spec:\n        fieldOfALaterVersion: true\n"
	// A template fails with secretValues, and without them the chart renders output.
	failsThenRenders := func(output string) renderChartFunc {
		return func(_, _ string, v map[string]any, _ ...helm.RenderOption) ([]byte, error) {
			if carriesSensitive(v) {
				return nil, errors.New("render templates: boom")
			}
			return []byte(output), nil
		}
	}

	for name, tc := range map[string]struct {
		render renderChartFunc
		secret map[string]any
		want   int
		// says, when set, is the second render's failure in the report.
		says string
	}{
		"hook on a list item":      {render: stubRender(refusedHookInList), want: refusal},
		"undeclared field":         {render: stubRender(refusedUndeclared), want: refusal},
		"items on no list":         {render: stubRender(plain + "items:\n- metadata:\n    name: a\n"), want: refusal},
		"rendered object check":    {render: stubRender(refusedContainers), want: refusal},
		"policy":                   {render: stubRender(refusedPrivileged), want: refusal},
		"withheld decode":          {render: bySecret(refusedHookInList, plain), secret: secret, want: refusal},
		"withheld check":           {render: bySecret(refusedContainers, plain), secret: secret, want: refusal},
		"withheld policy":          {render: bySecret(refusedPrivileged, plain), secret: secret, want: refusal},
		"the same without secrets": {render: stubRender(refusedContainers), secret: secret, want: refusal},

		"output does not parse":          {render: stubRender(unparsable), want: decode},
		"number out of range":            {render: stubRender(outOfRange), want: decode},
		"list item cannot be read":       {render: stubRender(unreadableListItem), want: decode},
		"withheld parse failure":         {render: bySecret(unparsable, plain), secret: secret, want: decode},
		"withheld unreadable item":       {render: bySecret(unreadableListItem, plain), secret: secret, want: decode},
		"unparsable, then refused":       {render: bySecret(unparsable, refusedHookInList), secret: secret, want: decode},
		"refused, then unparsable":       {render: bySecret(refusedHookInList, unparsable), secret: secret, want: refusal},
		"unparsable without secrets too": {render: stubRender(unparsable), secret: secret, want: decode},

		"list item of another kind":       {render: stubRender(itemOfAnotherKind), want: decode},
		"list item stating a null kind":   {render: stubRender(itemStatingNull), want: decode},
		"list item with undeclared field": {render: stubRender(undeclaredListItem), want: refusal},

		"template failure, then unparsable": {render: failsThenRenders(unparsable), secret: secret, says: "not valid YAML"},
		"template failure, then refused":    {render: failsThenRenders(refusedHookInList), secret: secret, says: "carries a helm.sh/hook annotation"},

		"template failure":         {render: failing(errors.New("render templates: boom"))},
		"fetch failure":            {render: failing(errors.New("find chart myapp: not found"))},
		"kubeVersion refusal":      {render: failing(&helm.KubeVersionError{})},
		"render failure, withheld": {render: failing(errors.New("render templates: boom")), secret: secret},
	} {
		t.Run(name, func(t *testing.T) {
			cfg := &HelmTemplateConfig{
				Name: "myapp", SourceURL: "https://charts.example.com", Chart: "myapp",
				SecretValues: tc.secret, renderChart: tc.render,
			}
			err := cfg.ApplyPolicy(&oam.NoopPolicy{})
			if err == nil {
				t.Fatal("ApplyPolicy: no error")
			}
			if got := isRenderedRefusal(err); got != (tc.want == refusal) {
				t.Errorf("RenderedObjectRefusal = %v, want %v: %v", got, !got, err)
			}
			if got := isRenderedDecodeFailure(err); got != (tc.want == decode) {
				t.Errorf("RenderedDecodeFailure = %v, want %v: %v", got, !got, err)
			}
			if !strings.Contains(err.Error(), tc.says) {
				t.Errorf("error %q does not say %q", err, tc.says)
			}
			var policy *oam.PolicyRefusal
			if want := name == "policy" || name == "withheld policy"; errors.As(err, &policy) != want {
				t.Errorf("PolicyRefusal reachable = %v, want %v: %v", !want, want, err)
			}
		})
	}
}

func TestHelmTemplateConfig_RenderedObjectRefusal_ScopeOverride(t *testing.T) {
	raw := nsRender(nsFixtureCRD("Widget", "widgets", "Namespaced", ""), nsDoc("fixtures.example.com/v1", "Widget", "w", "", ""))
	for name, secret := range map[string]map[string]any{"plain": nil, "with secretValues": {"password": sensitiveValue}} {
		cfg := scopeFixture(t, []any{scopeEntry("fixtures.example.com/v1", "Widget", "Cluster")}, raw)
		cfg.SecretValues = secret
		_, err := cfg.Generate(nil)
		assertErrorMentions(t, err, "scopeOverrides says Cluster")
		if !isRenderedRefusal(err) {
			t.Errorf("%s: not a RenderedObjectRefusal: %v", name, err)
		}
	}
}

// Every document the parser reads and launcher then refuses gives the type,
// with few and with many keys written twice.
func TestHelmTemplateConfig_RenderedObjectRefusal_RepeatedKeys(t *testing.T) {
	const undeclared = `, "spec": {"futureField": true}`
	for _, n := range []int{1, strictErrorLimit - 1, strictErrorLimit, 3 * strictErrorLimit} {
		for name, doc := range map[string]struct {
			raw   string
			field bool
		}{
			"a workload with an undeclared field": {documentWithRepeatedKeys("v1", "Pod", n, undeclared), true},
			"a workload without one":              {documentWithRepeatedKeys("v1", "Pod", n, ""), false},
			"another kind without one":            {documentWithRepeatedKeys("v1", "ConfigMap", n, ""), false},
		} {
			t.Run(fmt.Sprintf("%s, %d", name, n), func(t *testing.T) {
				if _, err := parseManifest([]byte(doc.raw)); err != nil {
					t.Fatalf("the parser does not read the document: %v", err)
				}
				cfg := &HelmTemplateConfig{
					Name: "myapp", SourceURL: "https://charts.example.com", Chart: "myapp", renderChart: stubRender(doc.raw),
				}
				err := cfg.ApplyPolicy(&oam.NoopPolicy{})
				if want := doc.field || n >= strictErrorLimit; (err != nil) != want {
					t.Fatalf("refused = %v, want %v: %v", !want, want, err)
				}
				if err != nil && !isRenderedRefusal(err) {
					t.Errorf("not a RenderedObjectRefusal: %v", err)
				}
			})
		}
	}
}

// A document or a list item the parser took and that cannot be read again is an
// undecodedDocument, which decodeDocuments reports as undecoded. No rendered
// output is known to reach either error branch, so each is given its input here.
func TestUndecodedDocument_RereadFailures(t *testing.T) {
	list := listDocument{apiVersion: "v1", kind: "List", generic: true, items: []json.RawMessage{json.RawMessage("{")}}
	_, itemErr := keepListItemFields(list, nil)
	_, strictErr := keepUndeclaredFields([]byte("{"), []client.Object{&corev1.ConfigMap{}}, nil)
	for name, err := range map[string]error{"list item": itemErr, "strict decode": strictErr} {
		var unread *undecodedDocument
		if !errors.As(err, &unread) {
			t.Errorf("%s: %v, want an undecodedDocument", name, err)
		}
	}
}

// TestDecodeManifestDocuments_NotARenderedObject: the decode a manifests source
// shares reports nothing of a chart's output.
func TestDecodeManifestDocuments_NotARenderedObject(t *testing.T) {
	for name, raw := range map[string]string{
		"refused": refusedUndeclared, "unparsable": unparsable, "unreadable list item": unreadableListItem,
	} {
		_, err := decodeManifestDocuments([]byte(raw))
		if err == nil || isRenderedRefusal(err) || isRenderedDecodeFailure(err) {
			t.Errorf("%s: decodeManifestDocuments: %v, want an error of neither rendered type", name, err)
		}
	}
}
