package components_test

import (
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/oam/builtin/components"
)

// The kind holds its dnsNames to the certificate trait's rule
// (go-kure/launcher#2131).
func TestCertificateKind_DNSNames(t *testing.T) {
	build := func(names ...any) error {
		return certBuild("certificate", &components.CertificateHandler{}, certificateWith("dnsNames", names))
	}
	want := `dnsNames[0]: not a DNS name`
	if err := build("a.example.com/x"); err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("err = %v, want %q", err, want)
	}
	if err := build("*.Example.com", "a_b.example.com"); err != nil {
		t.Errorf("upper case and _: %v", err)
	}
}
