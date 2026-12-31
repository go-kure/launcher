// Package hostname holds the rules for a host name that launcher writes into an
// object. Check is the one a platform file, a route trait and a discovered draft
// share, so that they say the same of a name; CheckCertificate is the wider one
// for a certificate's dnsNames.
package hostname

import (
	"strings"

	"k8s.io/apimachinery/pkg/util/validation"

	"github.com/go-kure/launcher/pkg/errors"
)

// Check holds host to what Kubernetes takes in the field it goes to
// (go-kure/launcher#2131). An Ingress rule or TLS host and a Gateway API
// Hostname are a DNS-1123 subdomain, or one behind "*." where wildcard says so;
// a Gateway API PreciseHostname takes no wildcard. ip says that the field takes
// a dotted IPv4 address, which only a TLS host does: it is a subdomain by form,
// as an IPv6 address is not. No refusal prints host or a spelling of it, as
// CheckCertificate prints no entry: the caller names the field and the entry.
func Check(host string, wildcard, ip bool) error {
	if !ip && len(validation.IsValidIPForLegacyField(nil, host, false, nil)) == 0 {
		return errors.New("an IP address, and this takes a host name")
	}
	faults := problems(host, wildcard)
	if len(faults) == 0 {
		return nil
	}
	if lower := strings.ToLower(host); lower != host && len(problems(lower, wildcard)) == 0 {
		return errors.New("upper case, which Kubernetes refuses: write the host name in lower case")
	}
	return errors.Errorf("not a host name Kubernetes takes: %s", strings.Join(faults, "; "))
}

// problems is what the apiserver says is wrong with host, chosen as it chooses
// for an Ingress: by whether host holds a "*".
func problems(host string, wildcard bool) []string {
	if wildcard && strings.Contains(host, "*") {
		return validation.IsWildcardDNS1123Subdomain(host)
	}
	return validation.IsDNS1123Subdomain(host)
}
