package traits

// clusterIssuerAnnotation is the cert-manager ingress-shim annotation that names
// the ClusterIssuer used to provision the ingress TLS certificate.
const clusterIssuerAnnotation = "cert-manager.io/cluster-issuer"

// sslRedirectAnnotation / forceSSLRedirectAnnotation are the nginx-ingress
// annotations the expose trait writes from its sslRedirect / forceSslRedirect
// properties (platform default via capability rendering, override-able inline).
const (
	sslRedirectAnnotation      = "nginx.ingress.kubernetes.io/ssl-redirect"
	forceSSLRedirectAnnotation = "nginx.ingress.kubernetes.io/force-ssl-redirect"
)

// nginx external-auth (oauth2-proxy) annotations the expose trait writes from its
// allowedGroups / authSigninURL properties plus the capability auth-url / auth-response-headers.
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
