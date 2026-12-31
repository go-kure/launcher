package hostname_test

import (
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/internal/hostname"
)

func TestCheck(t *testing.T) {
	for _, tc := range []struct {
		host         string
		wildcard, ip bool
		want         string // empty where Kubernetes takes the name
	}{
		{host: "a.example.com"},
		{host: "local"},
		{host: "*.example.com", wildcard: true},
		{host: "*.example.com", want: "not a host name Kubernetes takes"},
		{host: "10.0.0.1", ip: true},
		{host: "10.0.0.1", want: "an IP address"},
		{host: "A.example.com", want: "write the host name in lower case"},
		{host: "A_b.example.com", want: "not a host name Kubernetes takes"},
		{host: "", want: "not a host name Kubernetes takes"},
		{host: "https://user:pa55word@x.example.com", want: "not a host name Kubernetes takes"},
	} {
		err := hostname.Check(tc.host, tc.wildcard, tc.ip)
		// A refusal prints neither the value nor a spelling of it.
		if err != nil && tc.host != "" && tc.host != "*.example.com" {
			if said := strings.ToLower(err.Error()); strings.Contains(said, strings.ToLower(tc.host)) || strings.Contains(said, "pa55word") {
				t.Errorf("Check(%q) = %q, holds the value", tc.host, err)
			}
		}
		switch {
		case tc.want == "" && err != nil:
			t.Errorf("Check(%q, %v, %v) = %v, want nil", tc.host, tc.wildcard, tc.ip, err)
		case tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)):
			t.Errorf("Check(%q, %v, %v) = %v, want it to say %q", tc.host, tc.wildcard, tc.ip, err, tc.want)
		}
	}
}
