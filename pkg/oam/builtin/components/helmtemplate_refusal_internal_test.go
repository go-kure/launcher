package components

import (
	"strings"
	"testing"

	"github.com/go-kure/kure/pkg/stack/helm"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam"
)

// TestChartFetchFailure_WithSecretValuesIsOneRenderAndReturnedAsItIs pins that a
// failed fetch, a fixed sentence that holds no value, is returned with
// secretValues set as it is without them: no second render downloads the chart
// again, and a registry that answers differently then cannot replace it.
func TestChartFetchFailure_WithSecretValuesIsOneRenderAndReturnedAsItIs(t *testing.T) {
	calls := 0
	failing := func(string, string, map[string]any, ...helm.RenderOption) ([]byte, error) {
		calls++
		if calls > 1 {
			return nil, nil
		}
		return nil, errors.Wrap(&helm.TokenRealmError{}, "pull chart oci://registry.example/charts/testchart:0.1.0")
	}
	cfg := secretTemplateFixture(t, nil, map[string]any{"credential": sensitiveValue}, failing)
	_, err := cfg.Generate(nil)
	if err == nil {
		t.Fatal("a failed fetch generated")
	}
	if calls != 1 {
		t.Errorf("the render ran %d times, want 1: the diagnostic render must not run for a failed fetch", calls)
	}
	want := "chart fetch failed: " + pullSentence + ": " + tokenRealmClass
	if !strings.HasSuffix(err.Error(), want) || strings.Contains(err.Error(), "withheld") {
		t.Errorf("error = %q, want it to end in %q, not reported as withheld", err, want)
	}
}

// TestChartRefusal_WithSecretValuesIsOneRenderAndReturnedAsItIs pins both halves
// of the rule in chartRender.render: with secretValues set a refusal by the
// render's own checks (chartRefusal) is returned as it came, and the render that
// would diagnose a failure without the values never runs. Any other failure
// still goes through it, and is rendered a second time.
func TestChartRefusal_WithSecretValuesIsOneRenderAndReturnedAsItIs(t *testing.T) {
	const text = "connection to host charts.example refused: private address is not public"

	calls := 0
	refused := func(string, string, map[string]any, ...helm.RenderOption) ([]byte, error) {
		calls++
		return nil, errors.Wrap(newChartRefusal(text), "kure's own context")
	}
	cfg := secretTemplateFixture(t, nil, map[string]any{"credential": sensitiveValue}, refused)
	_, err := cfg.Generate(nil)
	if err == nil {
		t.Fatal("a refused render generated")
	}
	if calls != 1 {
		t.Errorf("the render ran %d times, want 1: the diagnostic render must not run for a refusal", calls)
	}
	var refusal *oam.PolicyRefusal
	if !errors.As(err, &refusal) || refusal.Class != oam.RefusalRegistry || refusal.Message != text {
		t.Errorf("error %v holds %+v, want the registry refusal %q", err, refusal, text)
	}
	if strings.Contains(err.Error(), "withheld") || strings.Contains(err.Error(), sensitiveValue) {
		t.Errorf("error %q went through the secret-values diagnostic or repeats a value", err)
	}

	calls = 0
	other := func(string, string, map[string]any, ...helm.RenderOption) ([]byte, error) {
		calls++
		return nil, errors.New("chart repository unreachable")
	}
	cfg = secretTemplateFixture(t, nil, map[string]any{"credential": sensitiveValue}, other)
	if _, err = cfg.Generate(nil); err == nil || !strings.Contains(err.Error(), "withheld") {
		t.Errorf("an ordinary failure with secretValues = %v, want the diagnostic that withholds the cause", err)
	}
	if calls != 2 {
		t.Errorf("an ordinary failure rendered %d times, want 2 (with the values, then without)", calls)
	}
}
