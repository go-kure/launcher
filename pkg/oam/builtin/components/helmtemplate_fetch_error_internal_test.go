package components

import (
	"context"
	"net"
	"net/url"
	"strings"
	"syscall"
	"testing"

	"github.com/go-kure/kure/pkg/stack/helm"

	"github.com/go-kure/launcher/pkg/errors"
)

// ociChartSource is the chart every test below asks for, an OCI one, whose url and
// version kure's pullChild wrap names.
var ociChartSource = chartSource{Kind: "OCIRepository", URL: "oci://registry.example/charts/testchart", Version: "0.1.0"}

// A caller that stopped a render whose fetch failed is told both, and none of
// kure's own text.
func TestRenderChartGroups_StoppedKeepsTheFailedStage(t *testing.T) {
	const marker = "zz9marker"
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	src := ociChartSource
	src.Cancellation = ctx
	_, err := renderChartGroups(func(string, string, map[string]any, ...helm.RenderOption) ([]byte, error) {
		cancel()
		return nil, errors.New("pull chart " + src.chartURL() + ":" + src.Version + ": bearer realm " + marker)
	}, "helmtemplate", "web", src, nil)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled", err)
	}
	if !strings.Contains(err.Error(), pullSentence) || strings.Contains(err.Error(), marker) {
		t.Errorf("error %q does not hold the fixed sentence alone", err)
	}
}

// With secretValues too: a stopped render is not diagnosed by a second one,
// which would not run and would lose what the first one said.
func TestChartRender_StoppedWithSecretValuesKeepsTheFailedStage(t *testing.T) {
	const marker = "zz9marker"
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	src := ociChartSource
	src.Cancellation = ctx
	src.SecretValues = map[string]any{"password": marker}
	renders := 0
	err := (&chartRender{}).render(func(string, string, map[string]any, ...helm.RenderOption) ([]byte, error) {
		renders++
		if renders > 1 {
			return nil, ctx.Err()
		}
		cancel()
		return nil, errors.New("pull chart " + src.chartURL() + ":" + src.Version + ": bearer realm " + marker)
	}, "helmtemplate", "web", src)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled", err)
	}
	if !strings.Contains(err.Error(), pullSentence) || strings.Contains(err.Error(), marker) {
		t.Errorf("error %q does not hold the fixed sentence alone", err)
	}
	if renders != 1 {
		t.Errorf("the chart was rendered %d times, want 1", renders)
	}
}

// TestChartFetchFailure_ReplacesEveryKureWrap pins the outer wrap of kure
// v0.2.0-rc.6 for each step that reports a failed fetch, written out as kure
// writes it and not built from chartFetchStages, so that removing or respelling a
// row there goes red. The cause after each wrap is a representative one made up
// for the test (the text of a real cause varies), and a marker in most of them
// must not show. It holds the two wraps no test server reaches ("parse archive
// URL", and "pull index child", which needs an image index for a root).
func TestChartFetchFailure_ReplacesEveryKureWrap(t *testing.T) {
	const marker = "zz9marker"
	for _, tc := range []struct{ name, kure, want string }{
		{
			"the index", `find chart https://charts.example/testchart@0.1.0: failed to make chart URL absolute: failed to parse http://[::1/x.tgz?sig=` + marker + ` as URL`,
			"the chart repository index could not be read, or does not list this chart version",
		},
		{
			"an archive url that does not parse", `parse archive URL "http://archive.example/x.tgz?sig=` + marker + `": parse failed`,
			"the chart repository's index names an archive url that cannot be used",
		},
		{
			"an archive no getter serves", `no getter for scheme "ftp": scheme "ftp" not supported`,
			"the chart repository's index names an archive url that cannot be used",
		},
		{
			"the archive", `download chart http://archive.example/x.tgz?sig=` + marker + `: failed to fetch http://archive.example/x.tgz?sig=` + marker + ` : 404 Not Found`,
			"the chart archive could not be downloaded",
		},
		{
			"the registry", `pull chart oci://registry.example/charts/testchart:0.1.0: failed to perform "FetchReference" on source: bearer realm "https://auth.example/token?sig=` + marker + `" uses an address`,
			"the chart could not be pulled from the registry",
		},
		{
			"an index child", `chart oci://registry.example/charts/testchart:0.1.0: pull index child sha256:aa: GET "https://registry.example/v2/x?sig=` + marker + `": unauthorized`,
			"the chart could not be pulled from the registry",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stub := func(string, string, map[string]any, ...helm.RenderOption) ([]byte, error) {
				return nil, errors.New(tc.kure)
			}
			_, err := renderChartGroups(stub, "helmtemplate", "web", ociChartSource, nil)
			want := `helmtemplate "web": rendering chart: chart fetch failed: ` + tc.want
			if err == nil || err.Error() != want {
				t.Errorf("error = %v, want %q", err, want)
			}
		})
	}
}

// TestChartFetchFailure_OnlyAFetchWrapIsReplaced pins that the other errors of a
// render pass unchanged: a template failure, a validation error of kure's, kure's
// pull error that is not a fetch wrap's text, and a template failure that holds
// the words of a fetch wrap, which a chart can write with fail.
func TestChartFetchFailure_OnlyAFetchWrapIsReplaced(t *testing.T) {
	for _, text := range []string{
		"render templates: boom",
		"chart oci://registry.example/charts/testchart:0.1.0: pulled manifest digest sha256:aa does not match pinned digest sha256:bb",
		"pull chart: not found",
		"load chart archive: gzip: invalid header",
		`render templates: template: testchart/templates/x.yaml:1:3: executing "x" at <fail "chart oci://registry.example/charts/testchart:0.1.0: pull index child sha256:aa">: error calling fail: chart oci://registry.example/charts/testchart:0.1.0: pull index child sha256:aa`,
		"render templates: error calling fail: find chart is not what this says",
	} {
		err := errors.New(text)
		if got := chartFetchFailure(err, ociChartSource); !errors.Is(got, err) {
			t.Errorf("%q was replaced by %q", text, got)
		}
	}
}

// TestChartFetchFailure_AnArchiveTheIndexNames pins that kure's errors about an
// oci:// archive an http repository's index names, which start with that
// archive's reference and not with the author's chart, are replaced whole: a
// child's pull that failed, and a child that is not the one asked for.
func TestChartFetchFailure_AnArchiveTheIndexNames(t *testing.T) {
	src := chartSource{Kind: "HelmRepository", URL: "https://charts.example", Chart: "testchart", Version: "0.1.0"}
	const want = `helmtemplate "web": rendering chart: chart fetch failed: the chart archive the repository's index names could not be pulled, or failed a check`
	for name, text := range map[string]string{
		"a failed child pull": `chart oci://registry.example/charts/zz9marker:0.1.0: pull index child sha256:aa: GET "https://registry.example/v2/x?sig=zz9marker": unauthorized`,
		"another child":       "chart oci://registry.example/charts/zz9marker:0.1.0: pulled index child digest sha256:bb does not match requested digest sha256:aa",
	} {
		t.Run(name, func(t *testing.T) {
			stub := func(string, string, map[string]any, ...helm.RenderOption) ([]byte, error) {
				return nil, errors.New(text)
			}
			_, err := renderChartGroups(stub, "helmtemplate", "web", src, nil)
			if err == nil || err.Error() != want {
				t.Errorf("error = %v, want %q", err, want)
			}
			var failed *fetchError
			if !errors.As(err, &failed) || failed.Unwrap() != nil {
				t.Errorf("error = %v, want a fetchError with no cause", err)
			}
		})
	}
}

// TestChartFetchFailure_KeepsTheClassOnly pins the class and the cause of a
// replaced error: a timeout matches context.DeadlineExceeded, a refused
// connection its system error, and no *url.Error remains in the chain.
func TestChartFetchFailure_KeepsTheClassOnly(t *testing.T) {
	const leaky = "https://archive.example/x.tgz?sig=zz9marker"
	timeout := errors.Wrapf(&url.Error{Op: "Get", URL: leaky, Err: context.DeadlineExceeded}, "download chart %s", leaky)
	refused := errors.Wrapf(&url.Error{Op: "Get", URL: leaky, Err: &net.OpError{Op: "dial", Net: "tcp", Err: syscall.ECONNREFUSED}}, "download chart %s", leaky)
	opaque := errors.Wrapf(errors.New("anything "+leaky), "pull chart %s", leaky)

	got := chartFetchFailure(timeout, ociChartSource)
	if !errors.Is(got, context.DeadlineExceeded) || !strings.HasSuffix(got.Error(), ": timed out") {
		t.Errorf("timeout became %q, want a DeadlineExceeded with the class", got)
	}
	got = chartFetchFailure(refused, ociChartSource)
	if !errors.Is(got, syscall.ECONNREFUSED) || !strings.HasSuffix(got.Error(), ": dial failed: connection refused") {
		t.Errorf("refused connection became %q, want ECONNREFUSED with the class", got)
	}
	got = chartFetchFailure(opaque, ociChartSource)
	var fe *fetchError
	if !errors.As(got, &fe) || fe.Unwrap() != nil || strings.Contains(got.Error(), "zz9marker") {
		t.Errorf("an error with no class became %q (%T), want a bare sentence with no cause", got, got)
	}
	var urlErr *url.Error
	for _, e := range []error{timeout, refused, opaque} {
		if errors.As(chartFetchFailure(e, ociChartSource), &urlErr) {
			t.Errorf("the chain of %q holds a *url.Error", e)
		}
	}
}
