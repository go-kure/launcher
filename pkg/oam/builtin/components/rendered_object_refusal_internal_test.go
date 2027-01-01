package components

import (
	"fmt"
	"testing"

	"github.com/go-kure/kure/pkg/stack/helm"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam"
)

// The refusal of a rendered object is an oam.RenderedObjectRefusal
// (go-kure/launcher#2320), and no other failure of a chart is one.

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
)

func isRenderedRefusal(err error) bool {
	var refused *oam.RenderedObjectRefusal
	return errors.As(err, &refused)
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

	for name, tc := range map[string]struct {
		render  renderChartFunc
		secret  map[string]any
		refused bool
	}{
		"hook on a list item":      {render: stubRender(refusedHookInList), refused: true},
		"undeclared field":         {render: stubRender(refusedUndeclared), refused: true},
		"items on no list":         {render: stubRender(plain + "items:\n- metadata:\n    name: a\n"), refused: true},
		"rendered object check":    {render: stubRender(refusedContainers), refused: true},
		"policy":                   {render: stubRender(refusedPrivileged), refused: true},
		"withheld decode":          {render: bySecret(refusedHookInList, plain), secret: secret, refused: true},
		"withheld check":           {render: bySecret(refusedContainers, plain), secret: secret, refused: true},
		"withheld policy":          {render: bySecret(refusedPrivileged, plain), secret: secret, refused: true},
		"the same without secrets": {render: stubRender(refusedContainers), secret: secret, refused: true},

		"output does not parse":                      {render: stubRender(unparsable)},
		"number out of range":                        {render: stubRender(`{"apiVersion":"v1","kind":"ConfigMap","metadata":{"name":"cm"},"extra":1e400}`)},
		"template failure":                           {render: failing(errors.New("render templates: boom"))},
		"fetch failure":                              {render: failing(errors.New("find chart myapp: not found"))},
		"kubeVersion refusal":                        {render: failing(&helm.KubeVersionError{})},
		"render failure, withheld":                   {render: failing(errors.New("render templates: boom")), secret: secret},
		"only the render without secrets is refused": {render: bySecret(unparsable, refusedHookInList), secret: secret},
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
			if got := isRenderedRefusal(err); got != tc.refused {
				t.Errorf("RenderedObjectRefusal = %v, want %v: %v", got, tc.refused, err)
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

// TestDecodeManifestDocuments_NotARenderedObject: the decode a manifests source
// shares reports no chart's object.
func TestDecodeManifestDocuments_NotARenderedObject(t *testing.T) {
	_, err := decodeManifestDocuments([]byte(refusedUndeclared))
	if err == nil || isRenderedRefusal(err) {
		t.Errorf("decodeManifestDocuments: %v, want a refusal that is no RenderedObjectRefusal", err)
	}
}
