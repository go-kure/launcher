package traits_test

import (
	"os"
	"testing"

	"github.com/go-kure/launcher/pkg/internal/addrcheck"
)

// TestMain lets the fixtures of this package, which serve a chart over plain
// http on 127.0.0.1, connect to a loopback address and fetch from it over http
// (go-kure/launcher#1994). The allowances are package-global state.
func TestMain(m *testing.M) {
	addrcheck.SetLoopbackAllowedForTests(true)
	addrcheck.SetLoopbackHTTPAllowedForTests(true)
	os.Exit(m.Run())
}
