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
	"strings"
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

// useStallName makes stallName resolve to fd00::1 and 127.0.0.1, the two
// addresses above, for the rest of the test. net.DefaultResolver is one variable
// for the whole test binary, so a test that calls it does not call t.Parallel.
// Go creates the IPv6 socket before it asks Control about the address, so the
// test needs IPv6 sockets, though no IPv6 route; a kernel without them skips it.
func useStallName(t *testing.T) {
	t.Helper()
	probe, err := syscall.Socket(syscall.AF_INET6, syscall.SOCK_STREAM, 0)
	if err != nil {
		t.Skipf("no IPv6 sockets, so fd00::1 never reaches the address check: %v", err)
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

// requireStalled fails the test when a fetch begun at start ended before its
// deadline: a fetch that ended early did not stall, and the refusal it reports is
// the dial's own error, which the old error handling reported as well.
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
	start := time.Now()
	_, err := (&manifestSource{url: rawURL}).resolve()
	if err == nil {
		t.Fatal("the fetch of a name that stalls succeeded")
	}
	requireStalled(t, start)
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

	start := time.Now()
	_, err := (&manifestSource{url: first.URL}).resolve()
	if err == nil {
		t.Fatal("the fetch of a redirect to a name that stalls succeeded")
	}
	requireStalled(t, start)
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
