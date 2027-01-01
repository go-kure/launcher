package components

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/go-kure/kure/pkg/stack/helm"

	"github.com/go-kure/launcher/pkg/errors"
)

// TestChartFetchFailure_OCIRealmRefusalIsFromThisRender pins the reason a token
// realm error is reported as a registry pull failure, from the very render that
// gets launcher's options: kure's own error, taken from that call, is a
// helm.TokenRealmError, and what the caller gets is the fixed sentence of the
// step with the sentence of that refusal, and no error of the library's. A
// registry whose challenge never reached the refusal, or an untrusted
// certificate, would fail the first check. The test runs under the address
// check as production has it (loopback refused), so the registry on 127.0.0.1 is
// reached only when InternalHosts names it. The render is first made without that
// entry and must be refused before the registry answers, which it is not if the
// render drops launcher's options; then with it, as a policy that names the
// registry host would have it. The realm hosts are named in both.
func TestChartFetchFailure_OCIRealmRefusalIsFromThisRender(t *testing.T) {
	const marker = "zz9marker"
	for name, realm := range map[string]string{
		"a realm on a private address": "https://10.0.0.7:5000/auth?sig=" + marker,
		"a realm that downgrades":      "http://auth.example/auth?sig=" + marker,
	} {
		t.Run(name, func(t *testing.T) {
			realAddressCheck(t)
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

			// Without the registry's own entry the registry is on a loopback
			// address and refused, before it sends a challenge.
			_, refusedErr := renderChartGroups(nil, "helmtemplate", "web", src, nil)
			if want := "connection to host 127.0.0.1 refused: loopback address is not public"; refusedErr == nil || !strings.Contains(refusedErr.Error(), want) {
				t.Fatalf("a registry the policy does not name: error = %v, want it to contain %q", refusedErr, want)
			}
			if n := challenges.Load(); n != 0 {
				t.Fatalf("the registry answered %d requests before its address was allowed", n)
			}
			src.InternalHosts = append(src.InternalHosts, "127.0.0.1")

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
			var refused *helm.TokenRealmError
			if !errors.As(kureErr, &refused) {
				t.Fatalf("kure's error from this render = %v, want its refusal of the token service", kureErr)
			}
			const want = `helmtemplate "web": rendering chart: chart fetch failed: the chart could not be pulled from the registry: the registry sends the login to an address, or over a scheme, that is not allowed`
			if err == nil || err.Error() != want {
				t.Errorf("error = %v, want %q", err, want)
			}
			wantNoCause(t, err)
		})
	}
}

// wantNoCause fails unless err holds a fetchError with nothing below it, and no
// refusal of kure's.
func wantNoCause(t *testing.T, err error) {
	t.Helper()
	var failed *fetchError
	if !errors.As(err, &failed) || failed.Unwrap() != nil {
		t.Errorf("error = %v, want a fetchError with no cause", err)
	}
	var refused *helm.TokenRealmError
	if errors.As(err, &refused) {
		t.Errorf("the error chain holds kure's refusal: %v", refused)
	}
}

// TestChartFetchFailure_TokenRealmUnderEveryPullWrap pins the sentence under the
// other wraps a refusal of the token service arrives in, which no test server
// reaches: an index child's pull, the download of an OCI archive an index names,
// and the child of such an archive, whose wrap names the archive and not the
// author's chart.
func TestChartFetchFailure_TokenRealmUnderEveryPullWrap(t *testing.T) {
	const why = ": the registry sends the login to an address, or over a scheme, that is not allowed"
	httpChartSource := chartSource{Kind: "HelmRepository", URL: "https://charts.example", Chart: "testchart", Version: "0.1.0"}
	for name, tc := range map[string]struct {
		src        chartSource
		wrap, want string
	}{
		"an index child": {
			src:  ociChartSource,
			wrap: "chart oci://registry.example/charts/testchart:0.1.0: pull index child sha256:aa",
			want: "the chart could not be pulled from the registry",
		},
		"an archive an index names": {
			src:  ociChartSource,
			wrap: "download chart oci://registry.example/charts/testchart:0.1.0",
			want: "the chart archive could not be downloaded",
		},
		"a child of an archive an index names": {
			src:  httpChartSource,
			wrap: "chart oci://registry.example/charts/archive:0.1.0: pull index child sha256:aa",
			want: "the chart archive the repository's index names could not be pulled, or failed a check",
		},
		"a wrap no stage names": {
			src:  ociChartSource,
			wrap: "some later wrap",
			want: "the chart could not be pulled from the registry",
		},
	} {
		t.Run(name, func(t *testing.T) {
			stub := func(string, string, map[string]any, ...helm.RenderOption) ([]byte, error) {
				return nil, errors.Wrap(&helm.TokenRealmError{}, tc.wrap)
			}
			_, err := renderChartGroups(stub, "helmtemplate", "web", tc.src, nil)
			want := `helmtemplate "web": rendering chart: chart fetch failed: ` + tc.want + why
			if err == nil || err.Error() != want {
				t.Errorf("error = %v, want %q", err, want)
			}
			wantNoCause(t, err)
		})
	}
}
