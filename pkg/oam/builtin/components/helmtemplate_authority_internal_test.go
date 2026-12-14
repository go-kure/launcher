package components

import (
	"net/netip"
	"net/url"
	"testing"
)

// TestIsAuthorAuthority pins the one test every chart refusal that names a host
// uses: the host name and the port are both the author's own chart url's. Ports
// compare as numbers, a port the url does not write is its scheme's default, and
// the host name is compared without regard to case.
func TestIsAuthorAuthority(t *testing.T) {
	for _, tc := range []struct {
		name     string
		author   string
		hostname string
		port     int
		want     bool
	}{
		{"the same host and an explicit port", "http://127.0.0.1:8080/charts", "127.0.0.1", 8080, true},
		{"another port on the same host", "http://127.0.0.1:8080/charts", "127.0.0.1", 9090, false},
		{"https default port", "https://charts.example/repo", "charts.example", 443, true},
		{"https url, a request on another port", "https://charts.example/repo", "charts.example", 8443, false},
		{"http default port", "http://charts.example/repo", "charts.example", 80, true},
		{"http url, a request on the https port", "http://charts.example/repo", "charts.example", 443, false},
		{"an oci url without a port reads as 443", "oci://registry.example/charts/x", "registry.example", 443, true},
		{"an oci url with a port", "oci://registry.example:5000/charts/x", "registry.example", 5000, true},
		{"an explicit default port", "https://charts.example:443/repo", "charts.example", 443, true},
		{"a port written with leading zeros reaches the same port", "https://127.0.0.1:00443/repo", "127.0.0.1", 443, true},
		{"the host name is compared without case", "https://Charts.Example/repo", "charts.example", 443, true},
		{"another host on the same port", "https://charts.example/repo", "archive.example", 443, false},
		{"an ipv6 literal", "https://[::1]:8443/repo", "::1", 8443, true},
		{"a port above the range", "https://charts.example:70000/repo", "charts.example", 70000, false},
		{"an author url that does not parse", "https://charts.example:bad/repo", "charts.example", 443, false},
		{"an author url with no host", "charts", "charts", 443, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := (chartSource{URL: tc.author}).isAuthorAuthority(tc.hostname, tc.port); got != tc.want {
				t.Errorf("isAuthorAuthority(%q, %d) with author %q = %v, want %v", tc.hostname, tc.port, tc.author, got, tc.want)
			}
		})
	}
}

// TestChartSource_CheckAddress_NamesTheAuthorsAuthorityOnly drives the address
// check itself: the same host name on another port is the server's choice and
// reads host-free, whatever the url check would say. The address is private,
// which the test binary does not allow (only loopback is let through).
func TestChartSource_CheckAddress_NamesTheAuthorsAuthorityOnly(t *testing.T) {
	src := chartSource{URL: "https://repo.example:8443/charts"}
	private := netip.MustParseAddr("10.0.0.7")
	for _, tc := range []struct {
		name string
		host string
		port uint16
		want string
	}{
		{"the author's host and port", "repo.example", 8443, "connection to host repo.example refused: private address is not public"},
		{"the author's host on another port", "repo.example", 9443, "chart fetch refused: private address is not public"},
		{"another host on the author's port", "archive.example", 8443, "chart fetch refused: private address is not public"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := src.checkAddress(tc.host, netip.AddrPortFrom(private, tc.port))
			if err == nil || err.Error() != tc.want {
				t.Errorf("checkAddress = %v, want %q", err, tc.want)
			}
		})
	}
}

// TestChartSource_CheckURL_NamesTheAuthorsAuthorityOnly drives the url check
// itself, the plain http:// refusal, on the same cases and the ports a url does
// not write.
func TestChartSource_CheckURL_NamesTheAuthorsAuthorityOnly(t *testing.T) {
	src := chartSource{URL: "http://repo.example:8080/charts"}
	plain := chartSource{URL: "http://repo.example/charts"}
	for _, tc := range []struct {
		name string
		src  chartSource
		url  string
		want string
	}{
		{"the author's host and port", src, "http://repo.example:8080/index.yaml", "request to host repo.example:8080 refused: plain http:// is refused: use https"},
		{"the author's host on another port", src, "http://repo.example:9090/x.tgz", "chart fetch refused: plain http:// is refused: use https"},
		{"another host on the author's port", src, "http://archive.example:8080/x.tgz", "chart fetch refused: plain http:// is refused: use https"},
		{"a url with no port, the author's too", plain, "http://repo.example/index.yaml", "request to host repo.example refused: plain http:// is refused: use https"},
		{"an explicit default port, the author's default", plain, "http://repo.example:80/x.tgz", "request to host repo.example:80 refused: plain http:// is refused: use https"},
		{"a url with no port, the author's not", src, "http://repo.example/x.tgz", "chart fetch refused: plain http:// is refused: use https"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			u, err := url.Parse(tc.url)
			if err != nil {
				t.Fatal(err)
			}
			got := tc.src.checkURL(u)
			if got == nil || got.Error() != tc.want {
				t.Errorf("checkURL(%q) = %v, want %q", tc.url, got, tc.want)
			}
		})
	}
}
