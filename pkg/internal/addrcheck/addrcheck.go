package addrcheck

import (
	"context"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/go-kure/kure/pkg/stack/helm"

	"github.com/go-kure/launcher/pkg/errors"
)

// loopbackAllowed lets a connection to a loopback address pass, and
// loopbackHTTPAllowed lets a plain http:// request to a loopback host pass the
// URL check. Both are false in production and set only by the test functions
// below.
var loopbackAllowed, loopbackHTTPAllowed atomic.Bool

// SetLoopbackAllowedForTests sets whether a loopback address passes the address
// check and returns the previous setting, so a test restores it with t.Cleanup.
// Every other class stays refused. It is package-global state: see the package
// doc.
func SetLoopbackAllowedForTests(allowed bool) (previous bool) {
	return loopbackAllowed.Swap(allowed)
}

// SetLoopbackHTTPAllowedForTests is SetLoopbackAllowedForTests for the plain
// http:// refusal of CheckURL: it lets a request to a loopback host pass, since
// a test server speaks http. Every other host stays refused.
func SetLoopbackHTTPAllowedForTests(allowed bool) (previous bool) {
	return loopbackHTTPAllowed.Swap(allowed)
}

// isLoopbackHost reports whether host is localhost or a loopback IP literal.
func isLoopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	addr, err := netip.ParseAddr(host)
	return err == nil && addr.WithZone("").Unmap().IsLoopback()
}

// public is the address class policy: kure's, so the URL source and the chart
// render cannot disagree on it. Its error names the class ("loopback address is
// not public").
func public(addr netip.Addr) error {
	if loopbackAllowed.Load() && addr.WithZone("").Unmap().IsLoopback() {
		return nil
	}
	return helm.CheckPublicAddress(addr)
}

// Allowed reports whether host is named by internal: an entry is a host name or
// an IP literal, without port or scheme, matched exactly and without regard to
// ASCII case. An IPv6 literal is written without brackets. A host or an entry
// with a byte outside ASCII never matches: Go dials the IDNA ASCII form of a
// name, and Unicode case folding equates names that are distinct in the DNS
// (σ and ς), so a match on the Unicode text could exempt another name or miss
// the host's own dial. An internal host with an international name is written in
// punycode (xn--...), which is the form the dial has: the address check compares
// that dialled form, and CheckURL compares the url as it is written, so a url
// names such a host in punycode too. An empty host never matches and an empty
// entry names nothing: a url with no host (http://:8080/) is dialled as local.
func Allowed(host string, internal []string) bool {
	if host == "" || !isASCII(host) {
		return false
	}
	for _, entry := range internal {
		if entry != "" && isASCII(entry) && strings.EqualFold(host, entry) {
			return true
		}
	}
	return false
}

// isASCII reports whether s holds no byte outside ASCII.
func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}

// Check returns nil when a connection to addr, dialled as host, may be made:
// host is named by internal, or addr is public. Its error names the address
// class and not the address.
func Check(host string, addr netip.Addr, internal []string) error {
	if Allowed(host, internal) {
		return nil
	}
	return public(addr)
}

// CheckURL returns an error when u names a plain http:// request to a host that
// internal does not name. A manifest or a chart fetched over http can be read
// and changed on the way; an internal source is on purpose, so it may use it.
func CheckURL(u *url.URL, internal []string) error {
	host := u.Hostname()
	if strings.EqualFold(u.Scheme, "http") && !Allowed(host, internal) && !(loopbackHTTPAllowed.Load() && isLoopbackHost(host)) {
		return errors.New("plain http:// is refused: use https")
	}
	return nil
}

// Refusal is the error a dial returns when a connection is refused. It is the
// dial's own error, so it reaches the caller of the HTTP client through the
// client's wrapping, where errors.As finds it. Host is the host the dial was
// made to, as the client's request named it.
type Refusal struct {
	Host  string
	Cause error
}

func (r *Refusal) Error() string {
	return "connection to host " + r.Host + " refused: " + r.Cause.Error()
}

func (r *Refusal) Unwrap() error { return r.Cause }

// dialRecord is one dial's part in the refusal Transport reports. A dial that
// tries several addresses runs Control on several goroutines, and a racer that
// lost to a connection can still reach Control after the dial returned, so the
// dial is settled once, under mu, and a refusal after that sets nothing.
type dialRecord struct {
	pending *atomic.Pointer[Refusal]
	mu      sync.Mutex
	settled bool
}

// refused records r as the refusal of the dial in progress, unless the dial
// has settled.
func (d *dialRecord) refused(r *Refusal) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.settled {
		d.pending.Store(r)
	}
}

// settle ends the dial: one that connected clears the refusal, and one that did
// not leaves it.
func (d *dialRecord) settle(connected bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.settled = true
	if connected {
		d.pending.Store(nil)
	}
}

// Transport returns the transport of a client that refuses a connection Check
// refuses. It is built here and not cloned from http.DefaultTransport, which an
// embedding program may have wrapped or given a dial hook of its own (a
// DialTLSContext would connect past the dialer below): the settings are Go's
// own defaults (proxy from the environment, HTTP/2, the timeouts), and its only
// dial is a dialer whose Control function asks Check about each address a dial
// is about to connect to, so it is asked after name resolution, on the first
// request and on every redirect hop. When a dial reaches no address and met a
// refusal, the dial fails with a *Refusal. A name with both a refused and an
// allowed address is reached at the allowed one. The caller closes the idle
// connections of the client that uses it when it is done.
//
// The returned function reports the refusal of a dial that met one and has not
// reached an address: net/http stops waiting for a dial when its request ends,
// at the client's deadline say, and returns that error in place of the dial's,
// so a name with a refused address and an allowed one that never answers would
// otherwise end as a timeout. A dial that connects clears it, so a failure after a
// connection was made is never reported as a refusal. The function is for a
// transport that dials for one request at a time, as getURL's does: it keeps one
// refusal for the transport, so with dials in flight together a dial that
// connects clears the refusal another, still pending, met, and nothing says which
// dial a refusal belongs to.
//
// A proxy set in the environment is dialled in place of the target, so Check
// sees the proxy's address; that is not covered.
func Transport(internal []string) (*http.Transport, func() *Refusal) {
	t := &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          100,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: time.Second,
	}
	base := net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second}
	// pending is the refusal of the dial in progress, set where the dial is
	// refused and not when it returns.
	var pending atomic.Pointer[Refusal]
	t.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, _, err := net.SplitHostPort(addr)
		if err != nil {
			return nil, err
		}
		// first is the first refusal of this dial; Control runs on the
		// goroutines of a dial that tries several addresses.
		var first atomic.Pointer[error]
		record := &dialRecord{pending: &pending}
		dialer := base
		dialer.Control = func(_, address string, _ syscall.RawConn) error {
			ap, err := netip.ParseAddrPort(address)
			if err == nil {
				err = Check(host, ap.Addr(), internal)
			} else {
				err = errors.New("the address could not be read")
			}
			if err != nil && first.CompareAndSwap(nil, &err) {
				record.refused(&Refusal{Host: host, Cause: err})
			}
			return err
		}
		conn, err := dialer.DialContext(ctx, network, addr)
		record.settle(err == nil)
		if err == nil {
			return conn, nil
		}
		if p := first.Load(); p != nil {
			return nil, &Refusal{Host: host, Cause: *p}
		}
		return conn, err
	}
	return t, pending.Load
}
