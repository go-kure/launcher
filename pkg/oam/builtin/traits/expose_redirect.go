package traits

import (
	"fmt"
	"strings"

	"k8s.io/apimachinery/pkg/util/validation"

	"github.com/go-kure/launcher/pkg/oam"
)

// platformRedirectProperty is how an expose rule tells the route it emits that
// it only redirects, and where to.
const platformRedirectProperty = "platformRedirect"

// redirectTarget is the redirectTo the trait is written with, "" for none. It
// starts with "/" where it is a path, and is a host name otherwise.
func redirectTarget(props map[string]any) string {
	target, _ := props["redirectTo"].(string)
	return target
}

// checkRedirectTo refuses a redirectTo that is neither a path nor a full host
// name, one beside a property of a route that serves, and one that sends a
// request to where the same route redirects it again.
func checkRedirectTo(props map[string]any, component string) error {
	value := props["redirectTo"]
	if oam.IsNullValue(value) {
		return nil
	}
	refuse := func(message string) error {
		_, err := refuseExpose(component, "redirectTo", message)
		return err
	}
	target, ok := value.(string)
	if !ok {
		return refuse("redirectTo must be a string")
	}
	switch {
	case strings.HasPrefix(target, "/"):
		if len(target) > maxExposePath {
			return refuse(refusedPath("redirectTo", target))
		}
		// A path names one page, so unlike a prefix it may end in "/".
		page := target
		if len(page) > 1 && !strings.Contains(page, "//") {
			page = strings.TrimSuffix(page, "/")
		}
		if why := refusedPath("redirectTo", page); why != "" {
			return refuse(why)
		}
	case !isFullHostName(target):
		return refuse(fmt.Sprintf("redirectTo %q: write a path that starts with \"/\", or a full host name "+
			"such as \"www.example.com\" (no scheme, port or \"*\")", target))
	}

	if !oam.IsNullValue(props["rules"]) {
		return refuse("redirectTo and rules are not written together: write a RequestRedirect filter and " +
			"`backendRefs: []` in the rules, or leave `rules` out and name the hosts in `hostnames`")
	}
	if !oam.IsNullValue(props["allowedGroups"]) {
		return refuse("a route that only redirects asks for no sign-in: leave allowedGroups out")
	}
	for _, key := range []string{"servicePort", "serviceName"} {
		if !oam.IsNullValue(props[key]) {
			return refuse("a route that only redirects sends nothing to a Service: leave " + key + " out")
		}
	}

	hosts := hostnameList(props)
	if len(hosts) == 0 {
		return refuse("redirectTo needs hostnames: they say whose requests are sent on")
	}
	if strings.HasPrefix(target, "/") {
		path := exposePath(props)
		if path == "" {
			return refuse(fmt.Sprintf("redirectTo %q takes every path, %q too, so it redirects to itself; "+
				"write path, or redirect to a host name", target, target))
		}
		if atOrBelow(target, path) {
			return refuse(fmt.Sprintf("redirectTo %q is at or below path %q, so it redirects to itself", target, path))
		}
		return nil
	}
	for _, host := range hosts {
		if strings.EqualFold(host, target) {
			return refuse(fmt.Sprintf("redirectTo %q is one of hostnames, so it redirects to itself", target))
		}
		// On a Gateway a wildcard takes every name below its domain.
		if suffix, wildcard := strings.CutPrefix(host, "*"); wildcard && strings.HasSuffix(target, strings.ToLower(suffix)) {
			return refuse(fmt.Sprintf("redirectTo %q is covered by %q of hostnames, so it redirects to itself; "+
				"write each host name", target, host))
		}
	}
	return nil
}

// atOrBelow says that the path prefix prefix, which ends in no "/", takes path.
func atOrBelow(path, prefix string) bool {
	return path == prefix || strings.HasPrefix(path, prefix+"/")
}

// isFullHostName says that name is a lower-case DNS name with a dot, and no IP
// address. The dot tells a host name from a path written without its "/".
func isFullHostName(name string) bool {
	labels := strings.Split(name, ".")
	// A subdomain is held to its whole length alone, so each label is read too.
	for _, label := range labels {
		if len(label) > validation.DNS1123LabelMaxLength {
			return false
		}
	}
	if len(labels) < 2 || len(validation.IsDNS1123Subdomain(name)) != 0 {
		return false
	}
	// A browser reads a name that ends in a number as an IPv4 address ("127.1").
	return !isIPv4Number(labels[len(labels)-1])
}

// isIPv4Number says that a URL reads the lower-case label as a number of an
// IPv4 address: digits, or "0x" and hexadecimal digits.
func isIPv4Number(label string) bool {
	digits := "0123456789"
	if rest, hex := strings.CutPrefix(label, "0x"); hex {
		label, digits = rest, "0123456789abcdef"
	}
	return strings.Trim(label, digits) == ""
}

// redirectFilter is the Gateway API filter that redirects to target, for good:
// the request keeps its scheme, and keeps its path where target is a host name.
func redirectFilter(target string) map[string]any {
	redirect := map[string]any{"statusCode": 301}
	if strings.HasPrefix(target, "/") {
		redirect["path"] = map[string]any{"type": "ReplaceFullPath", "replaceFullPath": target}
	} else {
		redirect["hostname"] = target
	}
	return map[string]any{"type": "RequestRedirect", "requestRedirect": redirect}
}
