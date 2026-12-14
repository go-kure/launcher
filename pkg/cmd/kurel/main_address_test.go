package kurel

import (
	"os"
	"testing"

	"github.com/go-kure/launcher/pkg/internal/addrcheck"
)

// TestMain lets the fixtures of this package, which serve a chart or a manifest
// over plain http on 127.0.0.1, connect to a loopback address and fetch a chart
// from one over http (go-kure/launcher#1994). Every other class and host stays
// refused: the checks themselves are proved in pkg/oam/builtin/components. The
// allowances are package-global state, so no test in this package runs in
// parallel while one turns them off.
func TestMain(m *testing.M) {
	addrcheck.SetLoopbackAllowedForTests(true)
	addrcheck.SetLoopbackHTTPAllowedForTests(true)
	os.Exit(m.Run())
}
