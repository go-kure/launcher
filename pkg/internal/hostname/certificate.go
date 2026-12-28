package hostname

import (
	"net"
	"strings"

	"k8s.io/apimachinery/pkg/util/validation"

	"github.com/go-kure/launcher/pkg/errors"
)

// CheckCertificate holds a certificate's dnsNames to the form of a DNS name, as
// CheckNames does, and refuses an exact duplicate, which cert-manager's webhook
// refuses (go-kure/launcher#2131).
func CheckCertificate(names []string) error {
	first := map[string]int{}
	for i, name := range names {
		if j, ok := first[name]; ok {
			return errors.Errorf("dnsNames[%d]: the same name as dnsNames[%d]; keep one", i, j)
		}
		first[name] = i
		if err := checkName("dnsNames", "list it under `ipAddresses` of a `certificate` component", i, name); err != nil {
			return err
		}
	}
	return nil
}

// CheckNames holds the DNS names a server certificate is made for to the form of
// a DNS name (go-kure/launcher#2131). It is wider than Check: a private CA signs
// upper case and "_", which a public one lowercases and refuses. Refused are an
// IP address as net.ParseIP reads one, with ipAdvice saying what to do instead,
// and what is no DNS name, bare or behind "*.", once upper case is lowered and
// "_" counts as a letter. A name written twice passes. field is the property the
// refusal names. No refusal prints the entry: a URL pasted here can carry a
// password (go-kure/launcher#1878).
func CheckNames(field, ipAdvice string, names []string) error {
	for i, name := range names {
		if err := checkName(field, ipAdvice, i, name); err != nil {
			return err
		}
	}
	return nil
}

func checkName(field, ipAdvice string, i int, name string) error {
	if net.ParseIP(name) != nil {
		return errors.Errorf("%s[%d]: an IP address: %s", field, i, ipAdvice)
	}
	if !signable(name) {
		return errors.Errorf("%s[%d]: not a DNS name: write a host name alone, without a scheme, port, path, space or trailing dot, in ASCII (punycode for other letters), with \"*\" only as the whole first label, a label of at most 63 characters and the name of at most 253", field, i)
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
