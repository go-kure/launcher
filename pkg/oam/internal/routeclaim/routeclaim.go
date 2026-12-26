// Package routeclaim says which addresses an Ingress or an HTTPRoute takes, so
// that the route configs of the traits and of the components say it alike.
package routeclaim

import (
	"cmp"
	"slices"
	"strconv"
	"strings"

	networkingv1 "k8s.io/api/networking/v1"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"

	"github.com/go-kure/launcher/pkg/oam"
)

const (
	// canaryAnnotation marks, with a value that reads as true, an Ingress that
	// ingress-nginx serves beside another one of the same address.
	canaryAnnotation = "nginx.ingress.kubernetes.io/canary"
	// classAnnotation names the class of an Ingress with no ingressClassName.
	classAnnotation = "kubernetes.io/ingress.class"
	// noClass is the class of an Ingress that names none.
	noClass = "no class"
)

func ingressClass(name string) string { return "class " + strconv.Quote(name) }

// signInAnnotations are those by which ingress-nginx asks a request on the paths
// of an Ingress to sign in. auth-tls-secret is left out: ingress-nginx asks for
// the client certificate on the whole host name, so it leaves no path of it open.
var signInAnnotations = []string{
	"nginx.ingress.kubernetes.io/auth-url",
	"nginx.ingress.kubernetes.io/auth-type",
}

// IsCanary says that annotations mark an Ingress canary.
func IsCanary(annotations map[string]string) bool {
	canary, _ := strconv.ParseBool(annotations[canaryAnnotation])
	return canary
}

// Annotate reads claims as annotations on the objects that hold them say: an
// Ingress marked canary takes no address of its own, one that states no
// ingressClassName takes the class the annotation names, and one with a sign-in
// annotation asks for a sign-in. None of them says anything on an HTTPRoute.
func Annotate(claims []oam.RouteClaim, annotations map[string]string) []oam.RouteClaim {
	canary := IsCanary(annotations)
	signIn := slices.ContainsFunc(signInAnnotations, func(key string) bool { return annotations[key] != "" })
	class := annotations[classAnnotation]
	var out []oam.RouteClaim
	for _, claim := range claims {
		if claim.Ingress {
			if canary {
				continue
			}
			if class != "" && claim.Class == noClass {
				claim.Class = ingressClass(class)
			}
			claim.SignIn = claim.SignIn || signIn
		}
		out = append(out, claim)
	}
	return out
}

// Ingress returns the claims of an Ingress with spec, annotated annotations.
func Ingress(component string, annotations map[string]string, spec networkingv1.IngressSpec) []oam.RouteClaim {
	class := noClass
	if spec.IngressClassName != nil && *spec.IngressClassName != "" {
		class = ingressClass(*spec.IngressClassName)
	}
	var claims []oam.RouteClaim
	claim := func(host, path, kind string) {
		claims = append(claims, oam.RouteClaim{Component: component, Class: class, Ingress: true, Host: host, Match: pathMatch(path, kind), Path: path})
	}
	// The default backend of an Ingress of no rule takes what no rule of its
	// class takes, which is what a "/" of no host name takes.
	if len(spec.Rules) == 0 && spec.DefaultBackend != nil {
		claim("", "/", "prefix")
	}
	for _, rule := range spec.Rules {
		if rule.HTTP == nil {
			continue
		}
		for _, p := range rule.HTTP.Paths {
			var pathType networkingv1.PathType
			if p.PathType != nil {
				pathType = *p.PathType
			}
			// An ImplementationSpecific path may be left out, and reads as "/".
			path, kind := cmp.Or(p.Path, "/"), string(pathType)
			switch pathType {
			case networkingv1.PathTypePrefix:
				path, kind = prefix(path), "prefix"
			case networkingv1.PathTypeExact:
				kind = "exact"
			case networkingv1.PathTypeImplementationSpecific:
				// The controller reads it, so it is compared as written.
			}
			claim(rule.Host, path, kind)
		}
	}
	return Annotate(claims, annotations)
}

// HTTPRoute returns the claims of an HTTPRoute of namespace with spec: one for
// each of its parents, host names and matches. What the API fills where nothing
// is written is read as written.
func HTTPRoute(component, namespace string, spec gatewayv1.HTTPRouteSpec) []oam.RouteClaim {
	hosts := []string{""}
	if len(spec.Hostnames) > 0 {
		hosts = hosts[:0]
		for _, h := range spec.Hostnames {
			hosts = append(hosts, string(h))
		}
	}
	rules := spec.Rules
	if len(rules) == 0 {
		rules = []gatewayv1.HTTPRouteRule{{}}
	}
	var classes []string
	for _, ref := range spec.ParentRefs {
		classes = append(classes, parent(namespace, ref))
	}
	// A route can also attach to the Gateways a cluster marks as its default.
	if spec.UseDefaultGateways != "" && spec.UseDefaultGateways != gatewayv1.GatewayDefaultScopeNone {
		classes = append(classes, "default Gateway")
	}
	var claims []oam.RouteClaim
	for _, class := range classes {
		for _, host := range hosts {
			for _, rule := range rules {
				matches := rule.Matches
				if len(matches) == 0 {
					matches = []gatewayv1.HTTPRouteMatch{{}}
				}
				for _, m := range matches {
					path, _ := pathOf(m)
					claims = append(claims, oam.RouteClaim{Component: component, Class: class, Host: host, Match: match(m), Path: path})
				}
			}
		}
	}
	return claims
}

// parent names what one parent reference of a route of namespace attaches to.
func parent(namespace string, ref gatewayv1.ParentReference) string {
	kind := "Gateway"
	if ref.Kind != nil && *ref.Kind != "" {
		kind = string(*ref.Kind)
	}
	if ref.Group != nil && *ref.Group != "" && string(*ref.Group) != gatewayv1.GroupName {
		kind = string(*ref.Group) + "/" + kind
	}
	if ref.Namespace != nil && *ref.Namespace != "" {
		namespace = string(*ref.Namespace)
	}
	out := kind + " " + strconv.Quote(namespace+"/"+string(ref.Name))
	if ref.SectionName != nil {
		out += ", listener " + strconv.Quote(string(*ref.SectionName))
	}
	if ref.Port != nil {
		out += ", port " + strconv.Itoa(int(*ref.Port))
	}
	return out
}

// pathOf returns the path m takes and how it is compared.
func pathOf(m gatewayv1.HTTPRouteMatch) (value, kind string) {
	pathType, value := gatewayv1.PathMatchPathPrefix, "/"
	if m.Path != nil {
		if m.Path.Type != nil {
			pathType = *m.Path.Type
		}
		if m.Path.Value != nil {
			value = *m.Path.Value
		}
	}
	kind = string(pathType)
	switch pathType {
	case gatewayv1.PathMatchPathPrefix:
		value, kind = prefix(value), "prefix"
	case gatewayv1.PathMatchExact:
		kind = "exact"
	case gatewayv1.PathMatchRegularExpression:
		// A pattern is compared as written.
	}
	return value, kind
}

// match says what of a request m takes, its headers and query parameters in one
// order.
func match(m gatewayv1.HTTPRouteMatch) string {
	out := pathMatch(pathOf(m))
	if m.Method != nil {
		out += ", method " + string(*m.Method)
	}
	var conditions []string
	named := map[string]bool{}
	for _, h := range m.Headers {
		// A header name reads in any case, and of two entries of one name the
		// first counts.
		name := strings.ToLower(string(h.Name))
		if named[name] {
			continue
		}
		named[name] = true
		var headerType gatewayv1.HeaderMatchType
		if h.Type != nil {
			headerType = *h.Type
		}
		conditions = append(conditions, "header "+name+comparison(string(headerType))+strconv.Quote(h.Value))
	}
	for _, q := range m.QueryParams {
		var queryType gatewayv1.QueryParamMatchType
		if q.Type != nil {
			queryType = *q.Type
		}
		conditions = append(conditions, "query "+string(q.Name)+comparison(string(queryType))+strconv.Quote(q.Value))
	}
	slices.Sort(conditions)
	for _, c := range conditions {
		out += ", " + c
	}
	return out
}

// pathMatch names a path and how it is compared.
func pathMatch(path, kind string) string {
	return "path " + strconv.Quote(path) + " (" + kind + ")"
}

// comparison joins a name to its value: "=" where the value is compared as
// written, which is the API's default.
func comparison(matchType string) string {
	if t := cmp.Or(matchType, "Exact"); t != "Exact" {
		return " " + t + " "
	}
	return "="
}

// prefix is a path prefix without the "/" at its end, which takes the same
// requests.
func prefix(path string) string {
	return cmp.Or(strings.TrimRight(path, "/"), "/")
}
