//go:build linux

package components

import (
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/go-kure/launcher/pkg/errors"
)

// These tests cover a name with two addresses: one the address check refuses and
// one it allows that never answers, so the fetch ends at its deadline
// (go-kure/launcher#1998). The refused address is private (fd00::1) and the
// allowed one is loopback, the class a test can listen on, so the one that
// stalls is the allowed one. Whichever of the two Go dials first, the refused one
// is asked about before the deadline: at once, or when the fallback dial starts,
// 300 ms in.

// stallName is the name the fake resolver answers for.
const stallName = "stall.example"

// stallDeadline is the fetch deadline of these tests, over the 300 ms after
// which Go dials the second family.
const stallDeadline = time.Second

// stallListener listens on a loopback port whose connections never complete: its
// backlog is 0 and its accept queue is filled, so a further connect has its SYN
// dropped and blocks. It returns the port and closes both ends with t.Cleanup.
func stallListener(t *testing.T) int {
	t.Helper()
	fd, err := syscall.Socket(syscall.AF_INET, syscall.SOCK_STREAM, 0)
	if err != nil {
		t.Fatalf("socket: %v", err)
	}
	fds := []int{fd}
	t.Cleanup(func() {
		for _, f := range fds {
			_ = syscall.Close(f)
		}
	})
	if err := syscall.Bind(fd, &syscall.SockaddrInet4{Addr: [4]byte{127, 0, 0, 1}}); err != nil {
		t.Fatalf("bind: %v", err)
	}
	if err := syscall.Listen(fd, 0); err != nil {
		t.Fatalf("listen: %v", err)
	}
	sa, err := syscall.Getsockname(fd)
	if err != nil {
		t.Fatalf("getsockname: %v", err)
	}
	port := sa.(*syscall.SockaddrInet4).Port
	// The queue holds one connection at backlog 0; the second and third connects
	// are the ones that block.
	for range 3 {
		c, err := syscall.Socket(syscall.AF_INET, syscall.SOCK_STREAM|syscall.SOCK_NONBLOCK, 0)
		if err != nil {
			t.Fatalf("socket: %v", err)
		}
		fds = append(fds, c)
		_ = syscall.Connect(c, &syscall.SockaddrInet4{Addr: [4]byte{127, 0, 0, 1}, Port: port})
	}
	return port
}

// ipv6Unsupported reports whether err is a kernel saying it has no IPv6 sockets,
// EAFNOSUPPORT, the one error that makes the probe below a skip. Any other
// error, EMFILE and ENFILE included, is a runner problem the test must not hide
// by skipping. This file is Linux-only, so no other platform's error applies.
func ipv6Unsupported(err error) bool {
	return errors.Is(err, syscall.EAFNOSUPPORT)
}

// TestIPv6ProbeSkipsOnlyOnAddressFamilyUnsupported pins what ipv6Unsupported
// takes for "no IPv6 sockets": EAFNOSUPPORT alone.
func TestIPv6ProbeSkipsOnlyOnAddressFamilyUnsupported(t *testing.T) {
	for _, tc := range []struct {
		err  error
		skip bool
	}{
		{syscall.EAFNOSUPPORT, true},
		{syscall.EMFILE, false},
		{syscall.ENFILE, false},
		{syscall.ENOBUFS, false},
		{syscall.EACCES, false},
		{syscall.EPERM, false},
		{nil, false},
	} {
		if got := ipv6Unsupported(tc.err); got != tc.skip {
			t.Errorf("ipv6Unsupported(%v) = %v, want %v", tc.err, got, tc.skip)
		}
	}
}

// useStallName makes stallName resolve to fd00::1 and 127.0.0.1, the two
// addresses above, for the rest of the test. net.DefaultResolver is one variable
// for the whole test binary, so a test that calls it does not call t.Parallel.
// Go creates the IPv6 socket before it asks Control about the address, so the
// test needs IPv6 sockets, though no IPv6 route. A kernel without them
// (EAFNOSUPPORT) skips it; any other error from the probe fails it.
func useStallName(t *testing.T) {
	t.Helper()
	probe, err := syscall.Socket(syscall.AF_INET6, syscall.SOCK_STREAM, 0)
	if err != nil {
		if ipv6Unsupported(err) {
			t.Skipf("no IPv6 sockets, so fd00::1 never reaches the address check: %v", err)
		}
		t.Fatalf("probing for IPv6 sockets: %v", err)
	}
	_ = syscall.Close(probe)
	previous := net.DefaultResolver
	net.DefaultResolver = &net.Resolver{PreferGo: true, Dial: func(context.Context, string, string) (net.Conn, error) {
		client, server := net.Pipe()
		go serveStallDNS(server)
		return client, nil
	}}
	t.Cleanup(func() { net.DefaultResolver = previous })
}

// serveStallDNS answers the resolver's queries on c, which it reads as a stream
// (a length, then the message): an A query with 127.0.0.1, an AAAA query with
// fd00::1, and a query of any other type with no answer.
func serveStallDNS(c net.Conn) {
	defer func() { _ = c.Close() }()
	for {
		var length [2]byte
		if _, err := io.ReadFull(c, length[:]); err != nil {
			return
		}
		query := make([]byte, binary.BigEndian.Uint16(length[:]))
		if _, err := io.ReadFull(c, query); err != nil {
			return
		}
		end := 12 // the question name ends at its zero byte
		for end < len(query) && query[end] != 0 {
			end += int(query[end]) + 1
		}
		if end+5 > len(query) {
			return
		}
		question := query[12 : end+5] // name, zero byte, type, class
		var answer []byte
		switch binary.BigEndian.Uint16(query[end+1:]) {
		case 1:
			a := netip.MustParseAddr("127.0.0.1").As4()
			answer = append([]byte{0xC0, 0x0C, 0, 1, 0, 1, 0, 0, 0, 60, 0, 4}, a[:]...)
		case 28:
			a := netip.MustParseAddr("fd00::1").As16()
			answer = append([]byte{0xC0, 0x0C, 0, 28, 0, 1, 0, 0, 0, 60, 0, 16}, a[:]...)
		}
		reply := []byte{query[0], query[1], 0x81, 0x80, 0, 1, 0, byte(min(len(answer), 1)), 0, 0, 0, 0}
		reply = append(reply, question...)
		reply = append(reply, answer...)
		if _, err := c.Write(binary.BigEndian.AppendUint16(nil, uint16(len(reply)))); err != nil {
			return
		}
		if _, err := c.Write(reply); err != nil {
			return
		}
	}
}

// shortFetchTimeout runs the rest of the test with the fetch deadline of
// stallDeadline.
func shortFetchTimeout(t *testing.T) {
	t.Helper()
	previous := fetchTimeout
	fetchTimeout = stallDeadline
	t.Cleanup(func() { fetchTimeout = previous })
}

// blockedConnects counts the sockets of this network namespace that are in
// SYN_SENT towards 127.0.0.1:port, the state a connect to stallListener sits in
// while its SYN is dropped. /proc/net/tcp lists the remote address as the IPv4
// address in the host's byte order (0100007F for 127.0.0.1 on a little-endian
// machine), a colon and the port in hex, and SYN_SENT as state 02.
func blockedConnects(port int) (int, error) {
	data, err := os.ReadFile("/proc/net/tcp")
	if err != nil {
		return 0, err
	}
	remote := fmt.Sprintf("%08X:%04X", binary.NativeEndian.Uint32([]byte{127, 0, 0, 1}), port)
	count := 0
	for _, line := range strings.Split(string(data), "\n") {
		if f := strings.Fields(line); len(f) > 3 && f[2] == remote && f[3] == "02" {
			count++
		}
	}
	return count, nil
}

// watchStalledDial starts watching for the dial that stalls on stallListener's
// port and returns the function that ends the watch and fails the test when no
// such dial was seen. A fetch that ended after its deadline did not necessarily
// stall: a runner paused for the whole deadline, then an immediate refusal, ends
// the same way without a dial ever waiting on the allowed address. So the test
// asks the socket: the watch counts the connects blocked towards the port before
// the fetch (the listener's own fillers) and needs one more while it runs. Only a
// sample taken before the watch's start plus stallDeadline counts: the client's
// timer starts after the watch does, so such a sample was taken before the
// client's deadline, and a connect that began after it, while the request was
// already ending, is not a dial the request waited on. The cutoff is measured
// from the watch's start, so a runner that pauses for most of the deadline
// between the watch and the client's timer can fail a test that did stall: a
// false failure is the price, never a false pass. The stop function joins
// the watcher before it reads the result, and t.Cleanup ends the watch of a test
// that fails first.
func watchStalledDial(t *testing.T, port int) (stop func()) {
	t.Helper()
	baseline, err := blockedConnects(port)
	if err != nil {
		t.Fatalf("cannot read /proc/net/tcp to see the dial stall: %v", err)
	}
	cutoff := time.Now().Add(stallDeadline)
	var seen atomic.Bool
	var readErr atomic.Pointer[error]
	quit := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		tick := time.NewTicker(5 * time.Millisecond)
		defer tick.Stop()
		for {
			n, err := blockedConnects(port)
			if err != nil {
				readErr.Store(&err)
				return
			}
			if n > baseline && time.Now().Before(cutoff) {
				seen.Store(true)
			}
			select {
			case <-quit:
				return
			case <-tick.C:
			}
		}
	}()
	var once sync.Once
	end := func() {
		once.Do(func() { close(quit) })
		<-done
	}
	t.Cleanup(end)
	return func() {
		t.Helper()
		end()
		if p := readErr.Load(); p != nil {
			t.Errorf("cannot read /proc/net/tcp to see the dial stall: %v", *p)
		} else if !seen.Load() {
			t.Error("no connect to the allowed address was ever blocked: the fetch did not stall on it")
		}
	}
}

// requireStalled fails the test when a fetch begun at start ended before its
// deadline: a fetch that ended early did not stall, and the refusal it reports is
// the dial's own error, which the old error handling reported as well. It does
// not show that the fetch stalled: start is taken before the client's timer
// starts, so a pause as long as the deadline passes it too. watchStalledDial
// shows the stall.
func requireStalled(t *testing.T, start time.Time) {
	t.Helper()
	if elapsed := time.Since(start); elapsed < stallDeadline {
		t.Errorf("the fetch ended after %v, before its deadline of %v: it did not stall", elapsed, stallDeadline)
	}
}

// TestGetURL_RefusalSurvivesTheDeadline: the dial of the first request meets a
// refused address and stalls on an allowed one until the fetch deadline. net/http
// returns the deadline error then and drops the dial's own, so the refusal is
// read from the transport, and the error is the policy refusal and not a timeout.
func TestGetURL_RefusalSurvivesTheDeadline(t *testing.T) {
	shortFetchTimeout(t)
	useStallName(t)
	port := stallListener(t)

	rawURL := fmt.Sprintf("https://%s:%d/x.yaml", stallName, port)
	stopWatch := watchStalledDial(t, port)
	start := time.Now()
	_, err := (&manifestSource{url: rawURL}).resolve()
	if err == nil {
		t.Fatal("the fetch of a name that stalls succeeded")
	}
	requireStalled(t, start)
	stopWatch()
	registryRefusalOf(t, err)
	if errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("error %q is a timeout, want the address refusal", err)
	}
	want := fmt.Sprintf(`manifest source: fetch "https://%s:%d": connection to host %s refused: private address is not public`, stallName, port, stallName)
	if err.Error() != want {
		t.Errorf("error = %q, want %q", err, want)
	}
}

// TestGetURL_RefusalSurvivesTheDeadlineOnAHop is the same at a redirect hop,
// which is reported without the host the server chose.
func TestGetURL_RefusalSurvivesTheDeadlineOnAHop(t *testing.T) {
	shortFetchTimeout(t)
	useStallName(t)
	port := stallListener(t)

	first := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, fmt.Sprintf("https://%s:%d/x.yaml", stallName, port), http.StatusFound)
	}))
	defer first.Close()

	stopWatch := watchStalledDial(t, port)
	start := time.Now()
	_, err := (&manifestSource{url: first.URL}).resolve()
	if err == nil {
		t.Fatal("the fetch of a redirect to a name that stalls succeeded")
	}
	requireStalled(t, start)
	stopWatch()
	registryRefusalOf(t, err)
	if errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("error %q is a timeout, want the address refusal", err)
	}
	if want := "redirect to a host refused: private address is not public"; !strings.Contains(err.Error(), want) {
		t.Errorf("error = %q, want the hop refused as a redirect: %q", err, want)
	}
	if strings.Contains(err.Error(), stallName) {
		t.Errorf("error %q carries the redirect target", err)
	}
}
