package traits_test

import (
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin/traits"
)

// A dnsNames entry that is no DNS name is refused by the build, without being
// printed (go-kure/launcher#2131).
func TestCertificateTrait_DNSNames(t *testing.T) {
	apply := func(names ...any) error {
		return (&traits.CertificateHandler{}).Apply(&oam.Trait{
			Type:       "certificate",
			Properties: map[string]any{"name": "tls", "class": "letsencrypt-prod", "dnsNames": names},
		}, newApp("frontend", "default"), newBundle())
	}
	for _, tc := range []struct {
		names []any
		want  string
	}{
		{[]any{"https://user:hunter2@x.example.com"}, "dnsNames[0]: not a DNS name"},
		{[]any{"a.example.com", "a.example.com"}, "dnsNames[1]: the same name as dnsNames[0]"},
		{[]any{"10.0.0.1"}, "dnsNames[0]: an IP address: list it under `ipAddresses` of a `certificate` component"},
	} {
		err := apply(tc.names...)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("dnsNames %v: err = %v, want %q", tc.names, err, tc.want)
			continue
		}
		// A URL pasted here can carry a password: no refusal prints the entry.
		if name := tc.names[0].(string); strings.Contains(err.Error(), name) {
			t.Errorf("err = %v, prints the entry %q", err, name)
		}
	}
	// What a private CA can issue stays admitted.
	if err := apply("*.Example.com", "a_b.example.com"); err != nil {
		t.Errorf("upper case and _: %v", err)
	}
}
