package components

import (
	"net/http"
	"os"
	"testing"

	"github.com/go-kure/launcher/pkg/internal/addrcheck"
)

// TestMain lets the fixtures of this package, which serve plain http on
// 127.0.0.1, connect to a loopback address and fetch a chart from one over http:
// the one class a test server has. Every other class stays refused, and the tests
// that prove the checks turn the allowances off for their own run
// (realAddressCheck). Each allowance is one variable for the whole test binary,
// so no test in this package that reads or sets it runs in parallel.
func TestMain(m *testing.M) {
	// The fetches under test use the proxy from the environment, which Go reads
	// once, at the first request that asks: a runner with one set would send the
	// address-class cases to the proxy and test its address instead. Clear the
	// variables, make Go read them now, and put them back, so that this process
	// fetches without a proxy and a subprocess a test starts (go list) keeps the
	// environment it was started in.
	inherited := map[string]string{}
	for _, k := range []string{"HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY", "ALL_PROXY", "http_proxy", "https_proxy", "no_proxy", "all_proxy"} {
		if v, ok := os.LookupEnv(k); ok {
			inherited[k] = v
			_ = os.Unsetenv(k)
		}
	}
	if req, err := http.NewRequest(http.MethodGet, "http://10.255.255.1/", nil); err == nil {
		_, _ = http.ProxyFromEnvironment(req)
	}
	for k, v := range inherited {
		_ = os.Setenv(k, v)
	}
	addrcheck.SetLoopbackAllowedForTests(true)
	addrcheck.SetLoopbackHTTPAllowedForTests(true)
	os.Exit(m.Run())
}

// realAddressCheck runs the rest of the test under the address check as
// production has it: loopback refused too. It restores the allowance with
// t.Cleanup. A test that calls it does not call t.Parallel.
func realAddressCheck(t *testing.T) {
	t.Helper()
	previous := addrcheck.SetLoopbackAllowedForTests(false)
	t.Cleanup(func() { addrcheck.SetLoopbackAllowedForTests(previous) })
}
