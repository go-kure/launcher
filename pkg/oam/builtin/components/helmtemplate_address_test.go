package components_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/internal/addrcheck"
	"github.com/go-kure/launcher/pkg/oam"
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
	for name, policy := range map[string]oam.Policy{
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
