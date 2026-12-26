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

// canaryAnnotation marks, with the value "true", an Ingress that ingress-nginx
// serves beside another one of the same address.
const canaryAnnotation = "nginx.ingress.kubernetes.io/canary"

// IsCanary reports whether annotations mark a canary Ingress, which takes no
// address of its own.
func IsCanary(annotations map[string]string) bool { return annotations[canaryAnnotation] == "true" }

// Ingress returns the claims of an Ingress with spec, annotated annotations.
func Ingress(component string, annotations map[string]string, spec networkingv1.IngressSpec) []oam.RouteClaim {
	if IsCanary(annotations) {
		return nil
	}
	class := "no class"
	if spec.IngressClassName != nil && *spec.IngressClassName != "" {
		class = "class " + strconv.Quote(*spec.IngressClassName)
	}
	var claims []oam.RouteClaim
	for _, rule := range spec.Rules {
		if rule.HTTP == nil {
			continue
		}
		for _, p := range rule.HTTP.Paths {
			var pathType networkingv1.PathType
			if p.PathType != nil {
				pathType = *p.PathType
			}
			path, kind := p.Path, string(pathType)
			switch pathType {
			case networkingv1.PathTypePrefix:
				path, kind = prefix(path), "prefix"
			case networkingv1.PathTypeExact:
				kind = "exact"
			case networkingv1.PathTypeImplementationSpecific:
				// The controller reads it, so it is compared as written.
			}
			claims = append(claims, oam.RouteClaim{
				Component: component, Class: class, Host: rule.Host,
				Match: "path " + strconv.Quote(path) + " (" + kind + ")",
			})
		}
	}
	return claims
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
	var claims []oam.RouteClaim
	for _, ref := range spec.ParentRefs {
		class := parent(namespace, ref)
		for _, host := range hosts {
			for _, rule := range rules {
				matches := rule.Matches
				if len(matches) == 0 {
					matches = []gatewayv1.HTTPRouteMatch{{}}
				}
				for _, m := range matches {
					claims = append(claims, oam.RouteClaim{Component: component, Class: class, Host: host, Match: match(m)})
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

// match says what of a request m takes, its headers and query parameters in one
// order.
func match(m gatewayv1.HTTPRouteMatch) string {
	pathType, value := gatewayv1.PathMatchPathPrefix, "/"
	if m.Path != nil {
		if m.Path.Type != nil {
			pathType = *m.Path.Type
		}
		if m.Path.Value != nil {
			value = *m.Path.Value
		}
	}
	kind := string(pathType)
	switch pathType {
	case gatewayv1.PathMatchPathPrefix:
		value, kind = prefix(value), "prefix"
	case gatewayv1.PathMatchExact:
		kind = "exact"
	case gatewayv1.PathMatchRegularExpression:
		// A pattern is compared as written.
	}
	out := "path " + strconv.Quote(value) + " (" + kind + ")"
	if m.Method != nil {
		out += ", method " + string(*m.Method)
	}
	var conditions []string
	for _, h := range m.Headers {
		var headerType gatewayv1.HeaderMatchType
		if h.Type != nil {
			headerType = *h.Type
		}
		// A header name reads in any case.
		conditions = append(conditions, "header "+strings.ToLower(string(h.Name))+
			comparison(string(headerType))+strconv.Quote(h.Value))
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
