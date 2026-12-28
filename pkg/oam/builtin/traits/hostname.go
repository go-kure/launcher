package traits

import (
	"strings"

	"k8s.io/apimachinery/pkg/util/validation"

	"github.com/go-kure/launcher/pkg/errors"
)

// checkHostName holds a host name to what Kubernetes takes in the field it goes
// to (go-kure/launcher#2131). An Ingress rule or TLS host and a Gateway API
// Hostname are a DNS-1123 subdomain, or one behind "*." where wildcard says so;
// a Gateway API PreciseHostname takes no wildcard. ip says that the field takes
// a dotted IPv4 address, which only a TLS host does: it is a subdomain by form,
// as an IPv6 address is not.
func checkHostName(host string, wildcard, ip bool) error {
	if !ip && len(validation.IsValidIPForLegacyField(nil, host, false, nil)) == 0 {
		return errors.Errorf("host %q is an IP address, and this takes a host name", host)
	}
	problems := hostNameProblems(host, wildcard)
	if len(problems) == 0 {
		return nil
	}
	if lower := strings.ToLower(host); lower != host && len(hostNameProblems(lower, wildcard)) == 0 {
		return errors.Errorf("host %q has upper case, which Kubernetes refuses: write %q", host, lower)
	}
	return errors.Errorf("host %q is not a name Kubernetes takes: %s", host, strings.Join(problems, "; "))
}

// hostNameProblems is what the apiserver says is wrong with host, chosen as it
// chooses for an Ingress: by whether host holds a "*".
func hostNameProblems(host string, wildcard bool) []string {
	if wildcard && strings.Contains(host, "*") {
		return validation.IsWildcardDNS1123Subdomain(host)
	}
	return validation.IsDNS1123Subdomain(host)
}

// clusterIssuerAnnotation is the cert-manager ingress-shim annotation that names
// the ClusterIssuer used to provision the ingress TLS certificate.
const clusterIssuerAnnotation = "cert-manager.io/cluster-issuer"

// sslRedirectAnnotation / forceSSLRedirectAnnotation are the nginx-ingress
// annotations the expose trait writes from its httpsRedirect property, which is
// true unless written.
const (
	sslRedirectAnnotation      = "nginx.ingress.kubernetes.io/ssl-redirect"
	forceSSLRedirectAnnotation = "nginx.ingress.kubernetes.io/force-ssl-redirect"
)

// nginx external-auth (oauth2-proxy) annotations the expose trait writes from its
// allowedGroups property and the class's `auth` (signinURL and the rest).
const (
	authURLAnnotation             = "nginx.ingress.kubernetes.io/auth-url"
	authSigninAnnotation          = "nginx.ingress.kubernetes.io/auth-signin"
	authResponseHeadersAnnotation = "nginx.ingress.kubernetes.io/auth-response-headers"
)

// uniqueStrings returns s with duplicates removed, preserving first-seen order.
func uniqueStrings(s []string) []string {
	seen := make(map[string]struct{}, len(s))
	out := make([]string, 0, len(s))
	for _, v := range s {
		if _, ok := seen[v]; ok {
			continue
		}
		seen[v] = struct{}{}
		out = append(out, v)
	}
	return out
}
