package addrcheck

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-kure/launcher/pkg/errors"
)

// None of these tests runs in parallel: SetLoopbackAllowedForTests is
// package-global state, and the tests below that prove the real check turn it off.
func realCheck(t *testing.T) {
	t.Helper()
	previous := SetLoopbackAllowedForTests(false)
	t.Cleanup(func() { SetLoopbackAllowedForTests(previous) })
}

func TestAllowed_ExactAndCaseInsensitive(t *testing.T) {
	internal := []string{"Registry.Internal", "10.0.0.5", "fd00::1"}
	for host, want := range map[string]bool{
		"registry.internal":     true,
		"REGISTRY.INTERNAL":     true,
		"10.0.0.5":              true,
		"fd00::1":               true,
		"registry.internal.":    false, // no trailing-dot folding
		"sub.registry.internal": false, // no wildcard, no suffix
		"10.0.0.50":             false,
		"10.0.0.0":              false, // no prefix
		"":                      false,
	} {
		if got := Allowed(host, internal); got != want {
			t.Errorf("Allowed(%q) = %t, want %t", host, got, want)
		}
	}
	if Allowed("anything", nil) {
		t.Error("an empty list allowed a host")
	}
}

// TestAllowed_NonASCIINeverMatches: Go dials the IDNA ASCII form of a name and
// Unicode case folding equates σ and ς, which are distinct names in the DNS, so a
// host or an entry with a byte outside ASCII never matches, and an internal host
// with an international name is written in punycode.
func TestAllowed_NonASCIINeverMatches(t *testing.T) {
	for _, tc := range []struct {
		host     string
		internal []string
		want     bool
	}{
		{"ς.example", []string{"σ.example"}, false},       // one name must not exempt another
		{"σ.example", []string{"σ.example"}, false},       // fail closed: no exemption for the Unicode text
		{"σ.example", []string{"xn--4xa.example"}, false}, // the url's Unicode host is not its dial form
		{"XN--4XA.example", []string{"xn--4xa.example"}, true},
		{"host.example", []string{"σ.example", "host.example"}, true},
	} {
		if got := Allowed(tc.host, tc.internal); got != tc.want {
			t.Errorf("Allowed(%q, %q) = %t, want %t", tc.host, tc.internal, got, tc.want)
		}
	}
}

// TestAllowed_EmptyHostNeverMatches: a url with an empty host (http://:8080/) is
// dialled as local, so a blank policy entry must not exempt it: an empty host
// never matches and an empty entry names nothing.
func TestAllowed_EmptyHostNeverMatches(t *testing.T) {
	for _, internal := range [][]string{{""}, {"", "host.example"}, nil} {
		if Allowed("", internal) {
			t.Errorf("Allowed(\"\", %q) = true, want false", internal)
		}
	}
	if Allowed("host.example", []string{""}) {
		t.Error("a blank entry matched a host")
	}
	u, err := url.Parse("http://:8080/x.yaml")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if u.Hostname() != "" {
		t.Fatalf("test premise: Hostname() = %q, want empty", u.Hostname())
	}
	if CheckURL(u, []string{""}) == nil {
		t.Error("a blank entry exempted a url with no host from the plain http refusal")
	}
}

func TestCheck_ClassesAndOptIn(t *testing.T) {
	realCheck(t)
	for addr, class := range map[string]string{
		"127.0.0.1":        "loopback",
		"::1":              "loopback",
		"::ffff:127.0.0.1": "loopback",
		"10.1.2.3":         "private",
		"172.16.0.1":       "private",
		"192.168.0.1":      "private",
		"fd00::1":          "private",
		"169.254.169.254":  "link-local",
		"fe80::1%eth0":     "link-local",
		"100.64.0.1":       "shared",
		"0.0.0.0":          "unspecified",
		"224.0.0.1":        "multicast",
		"192.0.2.1":        "reserved",
		"64:ff9b::a00:1":   "private", // NAT64 holding 10.0.0.1
	} {
		err := Check("host.example", netip.MustParseAddr(addr), nil)
		if err == nil || err.Error() != class+" address is not public" {
			t.Errorf("Check(%s) = %v, want %q", addr, err, class+" address is not public")
		}
	}
	if err := Check("host.example", netip.MustParseAddr("93.184.216.34"), nil); err != nil {
		t.Errorf("a public address was refused: %v", err)
	}
	// An opted-in host is reached whatever it resolves to; any other host is not.
	if err := Check("Internal.Example", netip.MustParseAddr("10.1.2.3"), []string{"internal.example"}); err != nil {
		t.Errorf("an opted-in host was refused: %v", err)
	}
	if err := Check("other.example", netip.MustParseAddr("10.1.2.3"), []string{"internal.example"}); err == nil {
		t.Error("a host the list does not name was allowed")
	}
}

func TestSetLoopbackAllowedForTests_AllowsOnlyLoopback(t *testing.T) {
	realCheck(t)
	SetLoopbackAllowedForTests(true)
	if err := Check("h", netip.MustParseAddr("127.0.0.1"), nil); err != nil {
		t.Errorf("loopback refused with the allowance on: %v", err)
	}
	for _, addr := range []string{"10.0.0.1", "169.254.169.254", "0.0.0.0", "100.64.0.1"} {
		if err := Check("h", netip.MustParseAddr(addr), nil); err == nil {
			t.Errorf("%s allowed by the loopback allowance", addr)
		}
	}
	if previous := SetLoopbackAllowedForTests(false); !previous {
		t.Error("SetLoopbackAllowedForTests did not return the previous setting")
	}
}

func TestCheckURL_RefusesPlainHTTPUnlessNamed(t *testing.T) {
	for _, tc := range []struct {
		raw      string
		internal []string
		refused  bool
	}{
		{"https://charts.example/index.yaml", nil, false},
		{"HTTP://charts.example/index.yaml", nil, true},
		{"http://charts.example:8080/x.tgz", nil, true},
		{"http://charts.internal/x.tgz", []string{"charts.internal"}, false},
		{"http://charts.internal:8080/x.tgz", []string{"charts.internal"}, false},
		{"http://charts.internal/x.tgz", []string{"other.internal"}, true},
		{"http://[fd00::1]:8080/x.tgz", []string{"fd00::1"}, false},
	} {
		u, err := url.Parse(tc.raw)
		if err != nil {
			t.Fatalf("parse %q: %v", tc.raw, err)
		}
		if got := CheckURL(u, tc.internal) != nil; got != tc.refused {
			t.Errorf("CheckURL(%q, %v) refused = %t, want %t", tc.raw, tc.internal, got, tc.refused)
		}
	}
}

func get(t *testing.T, rawURL string, internal []string) error {
	t.Helper()
	transport, _ := Transport(internal)
	client := &http.Client{Transport: transport}
	resp, err := client.Get(rawURL)
	if err == nil {
		_ = resp.Body.Close()
	}
	return err
}

func TestTransport_RefusesBeforeConnecting(t *testing.T) {
	realCheck(t)
	// The boundary is the connection, so the server counts the TCP connections it
	// accepts as well as the requests it serves: a regression that connected and
	// then returned the refusal before sending anything would pass a request count.
	var hits, conns atomic.Int32
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hits.Add(1) }))
	srv.Config.ConnState = func(_ net.Conn, state http.ConnState) {
		if state == http.StateNew {
			conns.Add(1)
		}
	}
	srv.Start()
	defer srv.Close()

	err := get(t, srv.URL, nil)
	// The accept loop runs on the server's goroutine: give a connection that
	// reached it time to be counted before reading the count.
	time.Sleep(100 * time.Millisecond)
	if n := conns.Load(); n != 0 {
		t.Errorf("the server accepted %d TCP connections, want none", n)
	}
	var refusal *Refusal
	if !errors.As(err, &refusal) {
		t.Fatalf("error %v holds no *Refusal", err)
	}
	if refusal.Host != "127.0.0.1" || refusal.Cause.Error() != "loopback address is not public" {
		t.Errorf("refusal = host %q, cause %q", refusal.Host, refusal.Cause)
	}
	if want := "connection to host 127.0.0.1 refused: loopback address is not public"; refusal.Error() != want {
		t.Errorf("Error() = %q, want %q", refusal.Error(), want)
	}
	if n := hits.Load(); n != 0 {
		t.Errorf("the server saw %d requests, want none", n)
	}
}

// wrapped is a RoundTripper that is not an *http.Transport: what a program that
// traces or wraps http.DefaultTransport leaves there.
type wrapped struct{ http.RoundTripper }

// TestTransport_IsNotBuiltFromTheDefaultTransport pins that Transport neither
// assumes http.DefaultTransport is an *http.Transport nor inherits a dial hook
// from it: a DialTLSContext on the default would connect an https request past
// the address check.
func TestTransport_IsNotBuiltFromTheDefaultTransport(t *testing.T) {
	realCheck(t)
	original := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = original })

	var hookDialled atomic.Int32
	hooked := original.(*http.Transport).Clone()
	hooked.DialTLSContext = func(context.Context, string, string) (net.Conn, error) {
		hookDialled.Add(1)
		return nil, errors.New("the default transport's TLS dial hook ran")
	}
	for name, def := range map[string]http.RoundTripper{
		"a wrapped default":         wrapped{original},
		"a default with a TLS hook": hooked,
	} {
		t.Run(name, func(t *testing.T) {
			http.DefaultTransport = def
			var refusal *Refusal
			err := get(t, "https://127.0.0.1:1/", nil)
			if !errors.As(err, &refusal) {
				t.Fatalf("error %v holds no *Refusal", err)
			}
		})
	}
	if n := hookDialled.Load(); n != 0 {
		t.Errorf("the default transport's TLS dial hook ran %d times", n)
	}
}

func TestTransport_OptInReachesTheHost(t *testing.T) {
	realCheck(t)
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hits.Add(1) }))
	defer srv.Close()

	if err := get(t, srv.URL, []string{"127.0.0.1"}); err != nil {
		t.Fatalf("an opted-in host was refused: %v", err)
	}
	if n := hits.Load(); n != 1 {
		t.Errorf("the server saw %d requests, want 1", n)
	}
	if err := get(t, srv.URL, []string{"localhost"}); err == nil {
		t.Error("an entry that is not the dialled host allowed the request")
	}
}

// TestDialRecord_ARefusalAfterTheDialSettledSetsNothing: a racer of a dial that
// lost to a connection can reach Control after the dial returned. The refusal it
// meets must not outlive the connection, or a later failure of the request would be
// reported as an address refusal. The race is not provoked, the order is: the
// dial settles as connected, then a refusal arrives.
func TestDialRecord_ARefusalAfterTheDialSettledSetsNothing(t *testing.T) {
	var pending atomic.Pointer[Refusal]
	late := &Refusal{Host: "h", Cause: errors.New("private address is not public")}

	record := &dialRecord{pending: &pending}
	record.refused(late)
	if pending.Load() != late {
		t.Fatal("a refusal before the dial settled was not recorded")
	}
	record.settle(true)
	if pending.Load() != nil {
		t.Fatal("a dial that connected left its refusal")
	}
	record.refused(late)
	if r := pending.Load(); r != nil {
		t.Errorf("a refusal after the dial settled set %v, want none", r)
	}

	// A dial that did not connect keeps the refusal it met, and a later one
	// does not replace it.
	failed := &dialRecord{pending: &pending}
	failed.refused(late)
	failed.settle(false)
	if pending.Load() != late {
		t.Error("a dial that failed lost its refusal")
	}
	failed.refused(&Refusal{Host: "other", Cause: errors.New("x")})
	if pending.Load() != late {
		t.Error("a refusal after the dial settled replaced the one it kept")
	}
}

// TestTransport_RefusedIsTheRefusalOfTheDialInProgress pins the function Transport
// returns after a dial has ended: it names the refusal a refused dial met, and a
// dial that connects clears it. That it is readable while the dial is still
// blocked, which is what a caller needs after net/http dropped the dial's own
// error at a deadline, is TestGetURL_RefusalSurvivesTheDeadline in
// pkg/oam/builtin/components, where the stalled dial is still running when it is read.
func TestTransport_RefusedIsTheRefusalOfTheDialInProgress(t *testing.T) {
	realCheck(t)
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer srv.Close()
	transport, refused := Transport([]string{"127.0.0.1"})
	// A proxy set in the environment would be dialled in place of 10.255.255.1.
	transport.Proxy = nil
	client := &http.Client{Transport: transport}
	defer client.CloseIdleConnections()

	if r := refused(); r != nil {
		t.Fatalf("a refusal before any dial: %v", r)
	}
	if resp, err := client.Get("http://10.255.255.1:81/"); err == nil {
		_ = resp.Body.Close()
		t.Fatal("a private address was dialled")
	}
	r := refused()
	if r == nil || r.Host != "10.255.255.1" || r.Cause.Error() != "private address is not public" {
		t.Fatalf("refused() = %v, want the private address refused", r)
	}
	resp, err := client.Get(srv.URL)
	if err != nil {
		t.Fatalf("an opted-in host was refused: %v", err)
	}
	_ = resp.Body.Close()
	if r := refused(); r != nil {
		t.Errorf("refused() = %v after a dial that connected, want none", r)
	}
}
