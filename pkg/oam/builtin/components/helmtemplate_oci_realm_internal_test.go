package components

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/go-kure/kure/pkg/stack/helm"
)

// TestChartFetchFailure_OCIRealmRefusalIsFromThisRender pins the reason a token
// realm error is reported as a registry pull failure, from the very render that
// gets launcher's options: kure's own error, taken from that call, is oras-go's
// refusal of the realm, and what the caller gets is the one sentence. A registry
// whose challenge never reached oras-go, or an untrusted certificate, would end
// in the same sentence and fail the first check. The registry host is in
// InternalHosts, as a policy that names it would have it.
func TestChartFetchFailure_OCIRealmRefusalIsFromThisRender(t *testing.T) {
	const marker = "zz9marker"
	for name, realm := range map[string]string{
		"a realm on a private address": "https://10.0.0.7:5000/auth?sig=" + marker,
		"a realm that downgrades":      "http://auth.example/auth?sig=" + marker,
	} {
		t.Run(name, func(t *testing.T) {
			var challenges atomic.Int64
			registry := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				challenges.Add(1)
				w.Header().Set("WWW-Authenticate", `Bearer realm="`+realm+`",service="registry"`)
				w.WriteHeader(http.StatusUnauthorized)
			}))
			t.Cleanup(registry.Close)
			host := strings.TrimPrefix(registry.URL, "https://")
			src := chartSource{
				Kind:          "OCIRepository",
				URL:           "oci://" + host + "/charts/testchart",
				Version:       "0.1.0",
				InternalHosts: []string{"10.0.0.7", "auth.example"},
			}

			var kureErr error
			render := func(chartURL, version string, values map[string]any, opts ...helm.RenderOption) ([]byte, error) {
				out, err := helm.RenderChart(chartURL, version, values, opts...)
				kureErr = err
				return out, err
			}
			_, err := renderChartGroups(render, "helmtemplate", "web", src, nil)

			if challenges.Load() == 0 {
				t.Fatal("the registry sent no challenge: the pull never reached the token realm")
			}
			if kureErr == nil || !strings.Contains(kureErr.Error(), "bearer realm") {
				t.Fatalf("kure's error from this render = %v, want oras-go's refusal of the realm", kureErr)
			}
			const want = `helmtemplate "web": rendering chart: chart fetch failed: the chart could not be pulled from the registry`
			if err == nil || err.Error() != want {
				t.Errorf("error = %v, want %q", err, want)
			}
		})
	}
}
