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

// TestChartFetchStages_EveryWrapIsReplaced pins every prefix of chartFetchStages
// against an error shaped as kure wraps it, including "parse archive URL", which
// no server can make kure's own render reach, so that a prefix that is listed
// cannot stop matching unseen. The cause text carries a marker that must not
// show.
func TestChartFetchStages_EveryWrapIsReplaced(t *testing.T) {
	const marker = "zz9marker"
	cause := errors.Errorf("failed to fetch https://archive.example/x.tgz?sig=%s : 404 Not Found", marker)
	for _, stage := range chartFetchStages {
		t.Run(stage.prefix+stage.contains, func(t *testing.T) {
			// A stage that matches by what the text contains has kure's chart
			// before it, as pullChild writes it.
			wrapped := stage.prefix
			if wrapped == "" {
				wrapped = "chart oci://registry.example/x:1" + stage.contains
			}
			stub := func(string, string, map[string]any, ...helm.RenderOption) ([]byte, error) {
				return nil, errors.Wrapf(cause, "%s%q", wrapped, "https://archive.example/x.tgz?sig="+marker)
			}
			_, err := renderChartGroups(stub, "helmtemplate", "web", chartSource{URL: "https://charts.example"}, nil)
			want := `helmtemplate "web": rendering chart: chart fetch failed: ` + stage.sentence
			if err == nil || err.Error() != want {
				t.Errorf("error = %v, want %q", err, want)
			}
		})
	}
}

// TestChartFetchFailure_OnlyAFetchWrapIsReplaced pins that the other errors of a
// render pass unchanged: a template failure, a validation error of kure's, and
// kure's pull error that is not a fetch wrap's text.
func TestChartFetchFailure_OnlyAFetchWrapIsReplaced(t *testing.T) {
	for _, text := range []string{
		"render templates: boom",
		"chart oci://registry.example/x:1: pulled manifest digest sha256:aa does not match pinned digest sha256:bb",
		"pull chart: not found",
		"load chart archive: gzip: invalid header",
	} {
		err := errors.New(text)
		if got := chartFetchFailure(err); !errors.Is(got, err) {
			t.Errorf("%q was replaced by %q", text, got)
		}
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

	got := chartFetchFailure(timeout)
	if !errors.Is(got, context.DeadlineExceeded) || !strings.HasSuffix(got.Error(), ": timed out") {
		t.Errorf("timeout became %q, want a DeadlineExceeded with the class", got)
	}
	got = chartFetchFailure(refused)
	if !errors.Is(got, syscall.ECONNREFUSED) || !strings.HasSuffix(got.Error(), ": dial failed: connection refused") {
		t.Errorf("refused connection became %q, want ECONNREFUSED with the class", got)
	}
	got = chartFetchFailure(opaque)
	var fe *fetchError
	if !errors.As(got, &fe) || fe.Unwrap() != nil || strings.Contains(got.Error(), "zz9marker") {
		t.Errorf("an error with no class became %q (%T), want a bare sentence with no cause", got, got)
	}
	var urlErr *url.Error
	for _, e := range []error{timeout, refused, opaque} {
		if errors.As(chartFetchFailure(e), &urlErr) {
			t.Errorf("the chain of %q holds a *url.Error", e)
		}
	}
}
