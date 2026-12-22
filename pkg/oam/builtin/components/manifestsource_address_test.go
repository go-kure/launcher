package components

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/internal/addrcheck"
	"github.com/go-kure/launcher/pkg/oam"
)

// These tests run under the address check as production has it (realAddressCheck),
// against servers on 127.0.0.1, the class a test can listen on. The other classes
// are refused before any connection, so they need no server.

// countingServer serves crdYAML and counts the requests it receives.
func countingServer(t *testing.T) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		_, _ = w.Write([]byte(crdYAML))
	}))
	t.Cleanup(srv.Close)
	return srv, &hits
}

// registryRefusalOf returns the policy refusal an error carries, failing the test
// when it carries none or one of another class.
func registryRefusalOf(t *testing.T, err error) *oam.PolicyRefusal {
	t.Helper()
	var refusal *oam.PolicyRefusal
	if !errors.As(err, &refusal) {
		t.Fatalf("error %v holds no policy refusal", err)
	}
	if refusal.Class != oam.RefusalRegistry {
		t.Fatalf("refusal class = %q, want %q", refusal.Class, oam.RefusalRegistry)
	}
	return refusal
}

func TestGetURL_RefusesLoopbackBeforeAnyRequest(t *testing.T) {
	realAddressCheck(t)
	srv, hits := countingServer(t)
	_, err := (&manifestSource{url: srv.URL}).resolve()
	if err == nil {
		t.Fatal("a url on a loopback address was fetched")
	}
	registryRefusalOf(t, err)
	want := `manifest source: fetch "` + srv.URL + `": connection to host 127.0.0.1 refused: loopback address is not public`
	if err.Error() != want {
		t.Errorf("error = %q, want %q", err, want)
	}
	if n := hits.Load(); n != 0 {
		t.Errorf("the server saw %d requests, want none", n)
	}
}

// TestGetURL_AddressCheckIsApartFromAllowedHosts pins that the host list and the
// address check are two checks: an empty list still allows every host name, a
// list that names the host does not allow its address, and neither opts in.
func TestGetURL_AddressCheckIsApartFromAllowedHosts(t *testing.T) {
	realAddressCheck(t)
	srv, hits := countingServer(t)
	for name, allowed := range map[string][]string{
		"empty list":        nil,
		"list names a host": {hostOf(srv.URL)},
	} {
		t.Run(name, func(t *testing.T) {
			s := &manifestSource{url: srv.URL}
			s.setAllowedHosts(allowed)
			_, err := s.resolve()
			if err == nil {
				t.Fatal("a loopback address was fetched")
			}
			registryRefusalOf(t, err)
		})
	}
	if n := hits.Load(); n != 0 {
		t.Errorf("the server saw %d requests, want none", n)
	}
}

func TestGetURL_InternalSourceHostIsReached(t *testing.T) {
	realAddressCheck(t)
	srv, hits := countingServer(t)
	s := &manifestSource{url: srv.URL}
	s.setInternalHosts([]string{"127.0.0.1"})
	objs, err := s.resolve()
	if err != nil || len(objs) != 1 {
		t.Fatalf("an opted-in host was refused: %d objects, %v", len(objs), err)
	}
	if n := hits.Load(); n != 1 {
		t.Errorf("the server saw %d requests, want 1", n)
	}
}

// TestGetURL_InternalSourceNamesAHostNotAnAddressItResolvesTo pins the opt-in as
// a host: an entry that is not the host the url names allows nothing, even when
// that name resolves to the same address.
func TestGetURL_InternalSourceNamesAHostNotAnAddressItResolvesTo(t *testing.T) {
	realAddressCheck(t)
	srv, hits := countingServer(t)
	s := &manifestSource{url: srv.URL}
	s.setInternalHosts([]string{"localhost", "127.0.0.2", "10.0.0.0/8", "*"})
	if _, err := s.resolve(); err == nil {
		t.Fatal("an entry that is not the dialled host allowed the fetch")
	}
	if n := hits.Load(); n != 0 {
		t.Errorf("the server saw %d requests, want none", n)
	}
}

// TestGetURL_RefusesARedirectHopToANonPublicAddress is the hop case: the first
// host is opted in by name, and the server it redirects to is reached by its
// address, which is not.
func TestGetURL_RefusesARedirectHopToANonPublicAddress(t *testing.T) {
	realAddressCheck(t)
	dest, destHits := countingServer(t)
	var firstHits atomic.Int32
	first := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		firstHits.Add(1)
		http.Redirect(w, r, dest.URL, http.StatusFound)
	}))
	defer first.Close()

	// The first url names localhost, so opting in "localhost" reaches it and
	// "127.0.0.1", the host of the redirect target, stays refused.
	s := &manifestSource{url: strings.Replace(first.URL, "127.0.0.1", "localhost", 1)}
	s.setInternalHosts([]string{"localhost"})
	_, err := s.resolve()
	if err == nil {
		t.Fatal("a redirect to a loopback address was followed")
	}
	registryRefusalOf(t, err)
	if want := "redirect to a host refused: loopback address is not public"; !strings.Contains(err.Error(), want) {
		t.Errorf("error = %q, want the hop refused as a redirect, with the class: %q", err, want)
	}
	// The hop's host is the server's, so no part of it is in the refusal.
	if hopHost := hostOf(dest.URL); strings.Contains(err.Error(), hopHost) || strings.Contains(err.Error(), "127.0.0.1") {
		t.Errorf("error %q carries part of the redirect target %q", err, hopHost)
	}
	if firstHits.Load() != 1 || destHits.Load() != 0 {
		t.Errorf("requests: first server %d (want 1), redirect target %d (want 0)", firstHits.Load(), destHits.Load())
	}
}

// TestGetURL_RefusesEveryNonPublicClass covers the classes with no server: the
// check runs before the connection, so nothing is dialled. The urls are https,
// since a plain http url to these hosts is refused on its scheme first; the
// refusal asserted below is the dial's own (host and class), which a TLS error
// would not produce. The class is kure's text, and an IPv4-mapped address is
// judged by the address it holds.
func TestGetURL_RefusesEveryNonPublicClass(t *testing.T) {
	realAddressCheck(t)
	for _, tc := range []struct{ name, url, host, class string }{
		{"private", "https://10.255.255.1:81/x.yaml", "10.255.255.1", "private"},
		{"private 192.168", "https://192.168.1.1:81/x.yaml", "192.168.1.1", "private"},
		{"link-local", "https://169.254.169.254/x.yaml", "169.254.169.254", "link-local"},
		{"shared", "https://100.64.0.1:81/x.yaml", "100.64.0.1", "shared"},
		{"unspecified", "https://0.0.0.0:81/x.yaml", "0.0.0.0", "unspecified"},
		{"multicast", "https://224.0.0.1:81/x.yaml", "224.0.0.1", "multicast"},
		{"reserved", "https://192.0.2.1:81/x.yaml", "192.0.2.1", "reserved"},
		{"IPv6 loopback", "https://[::1]:81/x.yaml", "[::1]", "loopback"},
		{"IPv4-mapped loopback", "https://[::ffff:127.0.0.1]:81/x.yaml", "[::ffff:127.0.0.1]", "loopback"},
		{"IPv6 unique local", "https://[fd00::1]:81/x.yaml", "[fd00::1]", "private"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := (&manifestSource{url: tc.url}).resolve()
			if err == nil {
				t.Fatal("a non-public address was dialled")
			}
			registryRefusalOf(t, err)
			want := "connection to host " + tc.host + " refused: " + tc.class + " address is not public"
			if !strings.Contains(err.Error(), want) {
				t.Errorf("error = %q, want it to contain %q", err, want)
			}
		})
	}
}

// plainHTTPCheck runs the rest of the test with the plain http:// refusal as
// production has it: a loopback host is refused too. The address allowance stays
// as it is, so the refusal under test is the scheme's. It restores the allowance
// with t.Cleanup. A test that calls it does not call t.Parallel.
func plainHTTPCheck(t *testing.T) {
	t.Helper()
	previous := addrcheck.SetLoopbackHTTPAllowedForTests(false)
	t.Cleanup(func() { addrcheck.SetLoopbackHTTPAllowedForTests(previous) })
}

// TestGetURL_RefusesPlainHTTPUnlessTheHostIsNamed: a url fetch is refused plain
// http:// on the first request and on every redirect hop, with a registry policy
// refusal that names the host and not the rest of the url, unless the policy's
// InternalSourceHosts names the host (go-kure/launcher#1994).
func TestGetURL_RefusesPlainHTTPUnlessTheHostIsNamed(t *testing.T) {
	plainHTTPCheck(t)
	srv, hits := countingServer(t)

	t.Run("first request", func(t *testing.T) {
		withCred := strings.Replace(srv.URL, "://", "://deploy:s3cr3t@", 1) + "/download/s3cr3t/x.yaml?sig=s3cr3t"
		_, err := (&manifestSource{url: withCred}).resolve()
		if err == nil {
			t.Fatal("a plain http url was fetched")
		}
		registryRefusalOf(t, err)
		want := `manifest source: fetch "` + srv.URL + `": request to host ` + hostOf(srv.URL) + ` refused: plain http:// is refused: use https`
		if err.Error() != want {
			t.Errorf("error = %q, want %q", err, want)
		}
		if n := hits.Load(); n != 0 {
			t.Errorf("the server saw %d requests, want none", n)
		}
	})

	t.Run("a named host is reached", func(t *testing.T) {
		s := &manifestSource{url: srv.URL}
		s.setInternalHosts([]string{"127.0.0.1"})
		if _, err := s.resolve(); err != nil {
			t.Fatalf("a named host was refused: %v", err)
		}
		if n := hits.Load(); n != 1 {
			t.Errorf("the server saw %d requests, want 1", n)
		}
	})

	t.Run("redirect hop", func(t *testing.T) {
		before := hits.Load()
		first := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, strings.Replace(srv.URL, "127.0.0.1", "localhost", 1), http.StatusFound)
		}))
		defer first.Close()
		s := &manifestSource{url: first.URL}
		s.setInternalHosts([]string{"127.0.0.1"}) // the first host is named, the hop's is not
		_, err := s.resolve()
		if err == nil {
			t.Fatal("a redirect to a plain http host that is not named was followed")
		}
		registryRefusalOf(t, err)
		if want := "redirect to a host refused: plain http:// is refused: use https"; !strings.Contains(err.Error(), want) {
			t.Errorf("error = %q, want a hop refused as plain http: %q", err, want)
		}
		// The hop's host is the server's, so no part of it is in the refusal.
		if strings.Contains(err.Error(), "localhost") {
			t.Errorf("error %q carries part of the redirect target", err)
		}
		if hits.Load() != before {
			t.Errorf("the redirect target saw a request")
		}
	})
}

// TestGetURL_AddressRefusalHidesTheURL pins that the refusal names the host and
// the class and nothing else of the url: its userinfo, path and query can carry a
// credential, as every other fetch error here holds.
func TestGetURL_AddressRefusalHidesTheURL(t *testing.T) {
	realAddressCheck(t)
	srv, _ := countingServer(t)
	withCred := strings.Replace(srv.URL, "://", "://deploy:s3cr3t@", 1) + "/download/s3cr3t/x.yaml?sig=s3cr3t"
	_, err := (&manifestSource{url: withCred}).resolve()
	if err == nil {
		t.Fatal("a loopback address was fetched")
	}
	registryRefusalOf(t, err)
	if strings.Contains(err.Error(), "s3cr3t") || strings.Contains(err.Error(), "deploy") {
		t.Errorf("error %q repeats the credential", err)
	}
}

// internalPolicy is NoopPolicy that implements InternalSourcePolicy.
type internalPolicy struct {
	*oam.NoopPolicy
	hosts []string
}

func (p internalPolicy) InternalSourceHosts() []string { return p.hosts }

// TestApplyPolicy_InternalSourcePolicyOptsAUrlIn is the route a build takes: the
// policy's list reaches the fetch through ApplyPolicy, and a policy without the
// interface, and NoopPolicy, opt in nothing.
func TestApplyPolicy_InternalSourcePolicyOptsAUrlIn(t *testing.T) {
	realAddressCheck(t)
	srv, hits := countingServer(t)
	generate := func(p oam.EnvironmentPolicy) error {
		c := &manifestConfig{src: &manifestSource{url: srv.URL}}
		if err := c.ApplyPolicy(p); err != nil {
			return err
		}
		_, err := c.Generate(nil)
		return err
	}
	for name, p := range map[string]oam.EnvironmentPolicy{
		"NoopPolicy":                   &oam.NoopPolicy{},
		"a policy naming no host":      internalPolicy{NoopPolicy: &oam.NoopPolicy{}},
		"a policy naming another host": internalPolicy{NoopPolicy: &oam.NoopPolicy{}, hosts: []string{"registry.example"}},
	} {
		t.Run("refused under "+name, func(t *testing.T) {
			err := generate(p)
			if err == nil {
				t.Fatal("a loopback url was fetched")
			}
			registryRefusalOf(t, err)
		})
	}
	if n := hits.Load(); n != 0 {
		t.Fatalf("the server saw %d requests while every policy refused", n)
	}
	if err := generate(internalPolicy{NoopPolicy: &oam.NoopPolicy{}, hosts: []string{"127.0.0.1"}}); err != nil {
		t.Errorf("a policy that names the host was refused: %v", err)
	}
	if n := hits.Load(); n != 1 {
		t.Errorf("the server saw %d requests, want 1", n)
	}
}
