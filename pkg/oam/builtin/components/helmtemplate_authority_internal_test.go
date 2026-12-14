package components

import "testing"

// TestIsAuthorAuthority pins the one test every chart refusal that names a host
// uses: the host name and the port are both the author's own chart url's. A port
// the url does not write is its scheme's default, and the host name is compared
// without regard to case.
func TestIsAuthorAuthority(t *testing.T) {
	for _, tc := range []struct {
		name     string
		author   string
		hostname string
		port     string
		want     bool
	}{
		{"the same host and an explicit port", "http://127.0.0.1:8080/charts", "127.0.0.1", "8080", true},
		{"another port on the same host", "http://127.0.0.1:8080/charts", "127.0.0.1", "9090", false},
		{"https default port", "https://charts.example/repo", "charts.example", "443", true},
		{"https url, a request on another port", "https://charts.example/repo", "charts.example", "8443", false},
		{"http default port", "http://charts.example/repo", "charts.example", "80", true},
		{"http url, a request on the https port", "http://charts.example/repo", "charts.example", "443", false},
		{"an oci url without a port reads as 443", "oci://registry.example/charts/x", "registry.example", "443", true},
		{"an oci url with a port", "oci://registry.example:5000/charts/x", "registry.example", "5000", true},
		{"the host name is compared without case", "https://Charts.Example/repo", "charts.example", "443", true},
		{"another host on the same port", "https://charts.example/repo", "archive.example", "443", false},
		{"an ipv6 literal", "https://[::1]:8443/repo", "::1", "8443", true},
		{"an author url that does not parse", "https://charts.example:bad/repo", "charts.example", "443", false},
		{"an author url with no host", "charts", "charts", "443", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := (chartSource{URL: tc.author}).isAuthorAuthority(tc.hostname, tc.port); got != tc.want {
				t.Errorf("isAuthorAuthority(%q, %q) with author %q = %v, want %v", tc.hostname, tc.port, tc.author, got, tc.want)
			}
		})
	}
}
