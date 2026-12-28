package hostname

import (
	"strings"
	"testing"
)

func TestCheckCertificate(t *testing.T) {
	long := strings.Repeat("a", 63)
	for name, ok := range map[string]bool{
		"example.com":            true,
		"*.example.com":          true,
		"localhost":              true,
		"A_b.Example.com":        true,
		"_acme.example.com":      true,
		long + ".com":            true,
		long + "a.com":           false,
		"":                       false,
		"*":                      false,
		"a.*.example.com":        false,
		"a*.example.com":         false,
		"example.com.":           false,
		"a..example.com":         false,
		"-a.example.com":         false,
		"a b.example.com":        false,
		"example.com:443":        false,
		"example.com/x":          false,
		"caf\u00e9.example.com":  false,
		"\u212a.example.com":     false,
		"10.0.0.1":               false,
		"010.0.0.1":              true, // no IP to cert-manager, so a DNS name
		"::1":                    false,
		"xn--caf-dma.example.de": true,
	} {
		if err := CheckCertificate([]string{name}); (err == nil) != ok {
			t.Errorf("CheckCertificate(%q) = %v, want accepted: %v", name, err, ok)
		}
	}
}
