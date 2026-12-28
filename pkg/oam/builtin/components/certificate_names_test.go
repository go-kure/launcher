package components_test

import (
	"maps"
	"strings"
	"testing"

	"github.com/go-kure/kure/pkg/stack"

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

// The kind refuses the names cert-manager's webhook refuses and the ones no
// certificate can carry (go-kure/launcher#2131). No refusal prints the value.
func TestCertificateKind_Names(t *testing.T) {
	const secret = "s3cret"
	long := secret + strings.Repeat("a", 65-len(secret))
	list := func(v ...any) []any { return v }
	other := func(oid, value string) []any {
		return list(map[string]any{"oid": oid, "utf8Value": value})
	}
	literal := "CN=shop.example.com,O=Example Corp"
	for name, tc := range map[string]struct {
		props map[string]any
		want  string // empty: the certificate builds
	}{
		"common name of 65 bytes":            {map[string]any{"commonName": long}, "commonName: longer than 64 bytes"},
		"common name of 64 bytes":            {map[string]any{"commonName": long[:64]}, ""},
		"common name of 33 two-byte letters": {map[string]any{"commonName": strings.Repeat("é", 33)}, "commonName: longer than 64 bytes"},

		"no name":                 {nil, "no name in the certificate"},
		"empty names":             {map[string]any{"commonName": "", "dnsNames": list(), "subject": map[string]any{"organizations": list("Example Corp")}}, "no name in the certificate"},
		"a literal subject alone": {map[string]any{"literalSubject": literal}, ""},
		"an otherName alone":      {map[string]any{"otherNames": other("1.3.6.1.4.1.311.20.2.3", "web@example.com")}, ""},
		"a URI alone":             {map[string]any{"uris": list("spiffe://cluster.local/ns/shop/sa/web")}, ""},
		"an IPv6 address alone":   {map[string]any{"ipAddresses": list("2001:db8::1")}, ""},
		"an e-mail address alone": {map[string]any{"emailAddresses": list("ops@example.com")}, ""},

		"common name beside a literal subject":      {map[string]any{"literalSubject": literal, "commonName": secret}, "commonName: not together with literalSubject"},
		"subject beside a literal subject":          {map[string]any{"literalSubject": literal, "subject": map[string]any{"serialNumber": secret}}, "subject: not together with literalSubject"},
		"countries beside a literal subject":        {map[string]any{"literalSubject": literal, "subject": map[string]any{"countries": list(secret)}}, "subject: not together with literalSubject"},
		"an empty subject beside a literal subject": {map[string]any{"literalSubject": literal, "subject": map[string]any{}}, ""},

		"not an IP address":            {map[string]any{"ipAddresses": list("10.0.0.1", "10.0.0.300")}, "ipAddresses[1]: not an IP address"},
		"one IP address written twice": {map[string]any{"ipAddresses": list("::1", "0:0:0:0:0:0:0:1")}, "ipAddresses[1]: the same address as ipAddresses[0]"},

		"an e-mail address with a display name": {map[string]any{"emailAddresses": list(secret + " <me@example.com>")}, "emailAddresses[0]: not an e-mail address alone"},
		"not an e-mail address":                 {map[string]any{"emailAddresses": list(secret)}, "emailAddresses[0]: not an e-mail address alone"},
		"an e-mail address outside ASCII":       {map[string]any{"emailAddresses": list("jé@example.com")}, "emailAddresses[0]: not an e-mail address alone"},

		"a URI without a scheme":   {map[string]any{"uris": list("::" + secret)}, "uris[0]: not a URI"},
		"a URI with a broken host": {map[string]any{"uris": list("https://user:" + secret + "@[bad")}, "uris[0]: not a URI"},
		"a URI outside ASCII":      {map[string]any{"uris": list("spiffe://cluster.local/é")}, "uris[0]: not a URI"},

		"an otherName without an oid":  {map[string]any{"otherNames": other("", secret)}, "otherNames[0].oid: required"},
		"an otherName without a value": {map[string]any{"otherNames": other("1.2.3", "")}, "otherNames[0].utf8Value: required"},
	} {
		t.Run(name, func(t *testing.T) {
			props := map[string]any{"secretName": "web-tls", "issuerRef": map[string]any{"name": "ca"}}
			maps.Copy(props, tc.props)
			err := certBuild("certificate", &components.CertificateHandler{}, props)
			t.Log(err)
			switch {
			case tc.want == "":
				if err != nil {
					t.Errorf("err = %v, want none", err)
				}
			case err == nil || !strings.Contains(err.Error(), tc.want):
				t.Errorf("err = %v, want %q", err, tc.want)
			case strings.Contains(err.Error(), secret):
				t.Errorf("the refusal carries the value: %v", err)
			}
		})
	}
}

// certificates.serverAltDNSNames of cnpg-cluster holds DNS names, at both entry
// points. A repeated one stays accepted: the operator signs it
// (go-kure/launcher#2131).
func TestCnpgCluster_ServerAltDNSNames(t *testing.T) {
	props := func(names ...any) map[string]any {
		return map[string]any{"certificates": map[string]any{"serverAltDNSNames": names}}
	}
	const (
		address = "certificates.serverAltDNSNames[0]: an IP address"
		notDNS  = "certificates.serverAltDNSNames[0]: not a DNS name"
	)
	for name, want := range map[string]string{
		"10.0.0.1":               address,
		"::1":                    address,
		"https://user:s3cret@db": notDNS,
		"db.example.com:5432":    notDNS,
	} {
		err := cnpgClusterErr(t, props(name))
		t.Log(err)
		if err == nil || !strings.Contains(err.Error(), want) || strings.Contains(err.Error(), "s3cret") {
			t.Errorf("%q: err = %v, want %q without the value", name, err, want)
		}
	}

	cfg := newCnpgCluster(t, props("DB.example.com", "a_b.example.com", "*.example.com", "db", "db"))
	generateCnpgCluster(t, cfg)
	cfg.Spec.Certificates.ServerAltDNSNames = []string{"10.0.0.1"}
	if _, err := cfg.Generate(stack.NewApplication("db", "data", cfg)); err == nil || !strings.Contains(err.Error(), address) {
		t.Errorf("Generate: err = %v, want %q", err, address)
	}
}
