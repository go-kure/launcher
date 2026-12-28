package hostname

import (
	"net"
	"strings"

	"k8s.io/apimachinery/pkg/util/validation"

	"github.com/go-kure/launcher/pkg/errors"
)

// hostForm says how to write a name that signable refuses.
const hostForm = "write a host name alone, without a scheme, port, path, space or trailing dot, in ASCII (punycode for other letters), with \"*\" only as the whole first label, a label of at most 63 characters and the name of at most 253"

// CheckCertificate holds a certificate's dnsNames to the form of a DNS name
// (go-kure/launcher#2131). It is wider than Check: cert-manager's webhook refuses
// only a name written twice, and a private CA signs upper case and "_", which a
// public one lowercases and refuses. Refused are an exact duplicate, an IP
// address as cert-manager reads one, and what is no DNS name, bare or behind
// "*.", once upper case is lowered and "_" counts as a letter. No refusal prints
// the entry: a URL pasted here can carry a password (go-kure/launcher#1878).
func CheckCertificate(names []string) error {
	first := map[string]int{}
	for i, name := range names {
		if j, ok := first[name]; ok {
			return errors.Errorf("dnsNames[%d]: the same name as dnsNames[%d]; keep one", i, j)
		}
		first[name] = i
		if net.ParseIP(name) != nil {
			return errors.Errorf("dnsNames[%d]: an IP address: list it under `ipAddresses` of a `certificate` component", i)
		}
		if !signable(name) {
			return errors.Errorf("dnsNames[%d]: not a DNS name: %s", i, hostForm)
		}
	}
	return nil
}

// CheckNames holds a list of server certificate names, each written into the
// certificate as a DNS name, to an IP address as net.ParseIP reads one or the
// form CheckCertificate accepts (go-kure/launcher#2131). An IP address passes
// because PostgreSQL's client library (libpq) matches one written so, though a
// Go client does not. A name written twice passes. field is the property the
// refusal names. No refusal prints the entry.
func CheckNames(field string, names []string) error {
	for i, name := range names {
		if net.ParseIP(name) == nil && !signable(name) {
			return errors.Errorf("%s[%d]: neither an IP address nor a DNS name: %s; an IP address alone is accepted, and libpq, PostgreSQL's client library, matches it where a Go client does not", field, i, hostForm)
		}
	}
	return nil
}

// signable reports whether name has the form of a DNS name, read with ASCII
// upper case lowered and "_" as a letter. Only ASCII is mapped: strings.ToLower
// would turn a Kelvin sign into "k".
func signable(name string) bool {
	form := strings.Map(func(r rune) rune {
		switch {
		case r >= 'A' && r <= 'Z':
			return r + 'a' - 'A'
		case r == '_':
			return 'a'
		}
		return r
	}, name)
	if len(problems(form, true)) > 0 {
		return false
	}
	for label := range strings.SplitSeq(form, ".") {
		if len(label) > validation.DNS1123LabelMaxLength {
			return false
		}
	}
	return true
}
