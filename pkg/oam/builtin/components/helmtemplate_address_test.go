package components_test

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/go-kure/launcher/pkg/internal/addrcheck"
	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin/components"
)

// The chart render holds its fetch to two checks, always set whatever the policy
// holds: no connection to a non-public address, and no plain http:// request. The
// fixtures of this package serve a chart over http on 127.0.0.1, so TestMain lets
// both pass; each test below turns off the one it proves, with t.Cleanup, and
// none runs in parallel.

// withAllowances sets whether a loopback address and a plain http:// request to
// a loopback host pass, for the rest of the test.
func withAllowances(t *testing.T, address, http bool) {
	t.Helper()
	previousAddress := addrcheck.SetLoopbackAllowedForTests(address)
	previousHTTP := addrcheck.SetLoopbackHTTPAllowedForTests(http)
	t.Cleanup(func() {
		addrcheck.SetLoopbackAllowedForTests(previousAddress)
		addrcheck.SetLoopbackHTTPAllowedForTests(previousHTTP)
	})
}

// internalChartPolicy is NoopPolicy that implements InternalSourcePolicy.
type internalChartPolicy struct {
	*oam.NoopPolicy
	hosts []string
}

func (p internalChartPolicy) InternalSourceHosts() []string { return p.hosts }

// refusalOf returns the policy refusal err carries, failing the test when it
// carries none, or one that is not of class registry.
func refusalOf(t *testing.T, err error) *oam.PolicyRefusal {
	t.Helper()
	var refusal *oam.PolicyRefusal
	if !errors.As(err, &refusal) {
		t.Fatalf("error holds no policy refusal: %v", err)
	}
	if refusal.Class != oam.RefusalRegistry {
		t.Fatalf("refusal class = %q, want %q", refusal.Class, oam.RefusalRegistry)
	}
	return refusal
}

func TestHelmTemplate_RefusesAChartOnANonPublicAddress(t *testing.T) {
	withAllowances(t, false, true)
	srvURL, requests := startCountingHelmChartServer(t, "testchart", "0.1.0", contentChartFiles)
	for name, policy := range map[string]oam.EnvironmentPolicy{
		"NoopPolicy":                   &oam.NoopPolicy{},
		"a policy naming another host": internalChartPolicy{NoopPolicy: &oam.NoopPolicy{}, hosts: []string{"charts.example"}},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := htTransform(srvURL, policy)
			if err == nil {
				t.Fatal("a chart on a loopback address was fetched")
			}
			refusalOf(t, err)
			for _, want := range []string{"127.0.0.1", "loopback address is not public"} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error = %q, want it to name %q", err, want)
				}
			}
		})
	}
	if n := requests.Load(); n != 0 {
		t.Errorf("the chart server saw %d requests, want none", n)
	}
}

// TestHelmTemplate_RefusalNamesTheHostNotTheAddress pins what a chart refusal
// shows: the host the render named and the class, and not the address the host
// resolved to nor the port, which kure's own message prints; and that the typed
// refusal carries the same text, so a caller that extracts it keeps the host.
func TestHelmTemplate_RefusalNamesTheHostNotTheAddress(t *testing.T) {
	withAllowances(t, false, true)
	srvURL, requests := startCountingHelmChartServer(t, "testchart", "0.1.0", contentChartFiles)
	named := strings.Replace(srvURL, "127.0.0.1", "localhost", 1)
	_, err := htTransform(named, &oam.NoopPolicy{})
	if err == nil {
		t.Fatal("a chart on a loopback address was fetched")
	}
	refusal := refusalOf(t, err)
	const want = "connection to host localhost refused: loopback address is not public"
	if refusal.Message != want {
		t.Errorf("typed refusal = %q, want %q", refusal.Message, want)
	}
	// The whole outer error: the component context and the refusal, and nothing of
	// kure's message around it, so no resolved address (IPv4 or IPv6) and no port.
	if wantErr := `component "web": helmtemplate "web": rendering chart: ` + want; err.Error() != wantErr {
		t.Errorf("error = %q, want %q", err, wantErr)
	}
	if n := requests.Load(); n != 0 {
		t.Errorf("the chart server saw %d requests, want none", n)
	}
}

// TestHelmTemplate_RefusalOfAnotherHostNamesNoHost pins that a chart refusal names
// a host only when it is the host of the author's own chart url. Here the index,
// reached through the host the policy names, lists its archive on another host,
// which is the server's choice and can carry what the server was sent: that
// refusal reads "chart fetch refused: <reason>" and holds no part of the host.
func TestHelmTemplate_RefusalOfAnotherHostNamesNoHost(t *testing.T) {
	var archiveRequests atomic.Int64
	tgz := buildMinimalChartTar(t, "testchart", "0.1.0", map[string]string{
		"testchart/templates/settings.yaml": contentChartFiles["settings.yaml"],
	})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, port, _ := net.SplitHostPort(r.Host)
		switch r.URL.Path {
		case "/index.yaml":
			// The archive is named by localhost, not by the host the author wrote.
			fmt.Fprintf(w, "apiVersion: v1\nentries:\n  testchart:\n  - name: testchart\n    version: 0.1.0\n    urls:\n      - http://localhost:%s/testchart-0.1.0.tgz\ngenerated: \"2024-01-01T00:00:00Z\"\n", port)
		case "/testchart-0.1.0.tgz":
			archiveRequests.Add(1)
			_, _ = w.Write(tgz)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	policy := internalChartPolicy{NoopPolicy: &oam.NoopPolicy{}, hosts: []string{"127.0.0.1"}}
	for name, tc := range map[string]struct {
		address, http bool // the allowances: which refusal the archive request meets
		want          string
	}{
		"the url check":     {address: true, http: false, want: "chart fetch refused: plain http:// is refused: use https"},
		"the address check": {address: false, http: true, want: "chart fetch refused: loopback address is not public"},
	} {
		t.Run(name, func(t *testing.T) {
			withAllowances(t, tc.address, tc.http)
			_, err := htTransform(srv.URL, policy)
			if err == nil {
				t.Fatal("an archive on a host the policy does not name was fetched")
			}
			refusalOf(t, err)
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error = %q, want it to contain %q", err, tc.want)
			}
			if strings.Contains(err.Error(), "localhost") {
				t.Errorf("error %q carries part of the host the index named", err)
			}
		})
	}
	if n := archiveRequests.Load(); n != 0 {
		t.Errorf("the archive was requested %d times, want none", n)
	}
}

// TestHelmTemplate_RefusalSurvivesSecretValues pins that with secretValues set
// the refusal is returned as it is, and not through the diagnostic re-render,
// which reports another text and would lose the class if it were answered
// differently.
func TestHelmTemplate_RefusalSurvivesSecretValues(t *testing.T) {
	withAllowances(t, false, true)
	srvURL, _ := startCountingHelmChartServer(t, "testchart", "0.1.0", contentChartFiles)
	tr := oam.NewTransformer(map[string]oam.ComponentHandler{"helmtemplate": &components.HelmTemplateHandler{}}, nil)
	app := &oam.Application{
		Metadata: oam.Metadata{Name: "shop"},
		Spec: oam.ApplicationSpec{Components: []oam.Component{{
			Name: "web",
			Type: "helmtemplate",
			Properties: map[string]any{
				"chart":        "testchart",
				"version":      "0.1.0",
				"source":       map[string]any{"url": srvURL},
				"secretValues": map[string]any{"credential": "sentinel-value-1"},
			},
		}}},
	}
	_, err := tr.Transform(app, oam.TransformContext{Namespace: "demo", Policy: &oam.NoopPolicy{}})
	if err == nil {
		t.Fatal("a chart on a loopback address was fetched")
	}
	refusalOf(t, err)
	if strings.Contains(err.Error(), "withheld") {
		t.Errorf("error %q went through the secret-values diagnostic", err)
	}
	if !strings.Contains(err.Error(), "connection to host 127.0.0.1 refused: loopback address is not public") {
		t.Errorf("error = %q, want the refusal as the check wrote it", err)
	}
	if strings.Contains(err.Error(), "sentinel-value-1") {
		t.Errorf("error %q repeats a secret value", err)
	}
}

func TestHelmTemplate_RefusesAChartOverPlainHTTP(t *testing.T) {
	withAllowances(t, true, false)
	srvURL, requests := startCountingHelmChartServer(t, "testchart", "0.1.0", contentChartFiles)
	_, err := htTransform(srvURL, &oam.NoopPolicy{})
	if err == nil {
		t.Fatal("a chart was fetched over plain http")
	}
	refusalOf(t, err)
	if !strings.Contains(err.Error(), "plain http:// is refused") {
		t.Errorf("error = %q, want the plain http refusal", err)
	}
	if n := requests.Load(); n != 0 {
		t.Errorf("the chart server saw %d requests, want none", n)
	}
}

// TestHelmTemplate_InternalSourceHostIsReached is the opt-in: a policy that names
// the host reaches it whatever it resolves to, and over plain http.
func TestHelmTemplate_InternalSourceHostIsReached(t *testing.T) {
	withAllowances(t, false, false)
	srvURL, requests := startCountingHelmChartServer(t, "testchart", "0.1.0", contentChartFiles)
	objs, err := htTransform(srvURL, internalChartPolicy{NoopPolicy: &oam.NoopPolicy{}, hosts: []string{"127.0.0.1"}})
	if err != nil {
		t.Fatalf("a host the policy names was refused: %v", err)
	}
	if len(objs) == 0 {
		t.Error("the chart rendered no object")
	}
	if requests.Load() == 0 {
		t.Error("the chart server saw no request")
	}
}
