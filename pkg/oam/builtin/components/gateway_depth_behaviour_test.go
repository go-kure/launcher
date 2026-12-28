package components_test

import (
	"strings"
	"testing"

	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"
)

// depthRoute is an httproute of one rule whose path match and backend hold the
// given fields on top of valid ones.
func depthRoute(path, backend, rule map[string]any) map[string]any {
	match := map[string]any{"type": "PathPrefix", "value": "/"}
	for key, value := range path {
		match[key] = value
	}
	ref := map[string]any{"name": "web", "port": 80}
	for key, value := range backend {
		ref[key] = value
	}
	body := map[string]any{"matches": []any{map[string]any{"path": match}}, "backendRefs": []any{ref}}
	for key, value := range rule {
		body[key] = value
	}
	return map[string]any{"parentRefs": []any{map[string]any{"name": "public"}}, "rules": []any{body}}
}

// depthRedirect is the field of a rule that redirects with the status code, an
// int as a document's reader gives a number.
func depthRedirect(code int) map[string]any {
	return map[string]any{"filters": []any{map[string]any{"type": "RequestRedirect", "requestRedirect": map[string]any{"statusCode": code}}}}
}

// depthListener is a gateway whose one listener is named under nameKey and
// selects the namespaces of its routes by one expression with operator.
func depthListener(nameKey, operator string) map[string]any {
	expression := map[string]any{"key": "team", "operator": operator, "values": []any{"a"}}
	return map[string]any{"gatewayClassName": "public", "listeners": []any{map[string]any{
		nameKey: "web", "port": 80, "protocol": "HTTP",
		"allowedRoutes": map[string]any{"namespaces": map[string]any{"from": "Selector", "selector": map[string]any{"matchExpressions": []any{expression}}}},
	}}}
}

func depthGateway(validationMode any) map[string]any {
	return map[string]any{
		"gatewayClassName": "example",
		"listeners":        []any{map[string]any{"name": "http", "port": 80, "protocol": "HTTP"}},
		"tls": map[string]any{"frontend": map[string]any{"default": map[string]any{"validation": map[string]any{
			"caCertificateRefs": []any{map[string]any{"group": "", "kind": "ConfigMap", "name": "ca"}},
			"mode":              validationMode,
		}}}},
	}
}

// TestGatewayDepth_Documents holds what the schema check does with a document
// below the top level of a Gateway API kind (go-kure/launcher#2069). A value
// outside a fixed set is refused by the build; before the sets were published
// only the API server refused it.
func TestGatewayDepth_Documents(t *testing.T) {
	for _, c := range []struct {
		name  string
		kind  string
		props map[string]any
		// check and build are a part of the refusal; "" is none.
		check, build string
	}{
		{name: "a valid route", kind: "httproute", props: depthRoute(nil, nil, nil)},
		{name: "a value outside a set", kind: "httproute", props: depthRoute(map[string]any{"type": "Foo"}, nil, nil), check: "rules[0].matches[0].path.type"},
		{name: "an empty value of a set", kind: "httproute", props: depthRoute(map[string]any{"type": ""}, nil, nil), check: `rules[0].matches[0].path.type: value "" not in allowed set`},
		{name: "an empty value the kind refuses", kind: "gateway", props: depthGateway(""), check: "tls.frontend.default.validation.mode"},
		{name: "a value of that set", kind: "gateway", props: depthGateway("AllowInsecureFallback")},
		// The CRDs put no set on a namespace selector's operator, and a listener's
		// required key is read in any letter case, as the build reads it.
		{name: "an operator of a namespace selector", kind: "gateway", props: depthListener("name", "Other")},
		{name: "a required key in another letter case", kind: "gateway", props: depthListener("Name", "In")},
		{name: "a number of a set", kind: "httproute", props: depthRoute(nil, nil, depthRedirect(302))},
		{name: "a number outside a set", kind: "httproute", props: depthRoute(nil, nil, depthRedirect(418)), check: "requestRedirect.statusCode: value 418 not in allowed set"},
		{name: "a wrong type", kind: "httproute", props: depthRoute(map[string]any{"type": 5}, nil, nil), check: "path.type"},
		{name: "a wrong type under another key case", kind: "httproute", props: depthRoute(map[string]any{"type": nil, "Type": 5}, nil, nil), check: "path."},
		{name: "a string as a port", kind: "httproute", props: depthRoute(nil, map[string]any{"port": "80"}, nil), check: "backendRefs[0].port"},
		{name: "a number as a duration", kind: "httproute", props: depthRoute(nil, nil, map[string]any{"timeouts": map[string]any{"request": 5}}), check: "timeouts.request"},
		{name: "a null under a second spelling", kind: "httproute", props: depthRoute(map[string]any{"Type": nil}, nil, nil)},
		{name: "two values under two spellings", kind: "httproute", props: depthRoute(map[string]any{"Type": "Exact"}, nil, nil), build: "sets the same field as"},
		{name: "a named string type a program wrote", kind: "httproute", props: depthRoute(map[string]any{"type": gatewayv1.PathMatchExact}, nil, nil)},
		{name: "a pointer a program wrote", kind: "httproute", props: depthRoute(map[string]any{"type": new(gatewayv1.PathMatchExact)}, nil, nil)},
		{name: "an unknown nested key", kind: "httproute", props: depthRoute(map[string]any{"bogus": 1}, nil, nil), build: `unknown field "bogus"`},
	} {
		t.Run(c.name, func(t *testing.T) {
			checkErr, buildErr := buildDocument(c.kind, c.props)
			for stage, got := range map[string]struct {
				err  error
				want string
			}{"check": {checkErr, c.check}, "build": {buildErr, c.build}} {
				switch {
				case got.want == "" && got.err != nil:
					t.Errorf("%s: unexpected error: %v", stage, got.err)
				case got.want != "" && (got.err == nil || !strings.Contains(got.err.Error(), got.want)):
					t.Errorf("%s: got %v, want an error holding %q", stage, got.err, got.want)
				case got.err != nil:
					t.Logf("%s: %v", stage, got.err)
				}
			}
		})
	}
}

// TestFullDepth_NullSecondSpelling pins what a build does with two spellings of
// one key where one of them is null (go-kure/launcher#2069): a null reads as
// left out, so nothing is lost.
func TestFullDepth_NullSecondSpelling(t *testing.T) {
	for _, c := range []struct {
		name    string
		fields  map[string]any
		refused bool
	}{
		{name: "null first", fields: map[string]any{"pathType": nil, "PathType": "Prefix"}},
		{name: "null second", fields: map[string]any{"pathType": "Prefix", "PathType": nil}},
		{name: "two values", fields: map[string]any{"pathType": "Prefix", "PathType": "Exact"}, refused: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			checkErr, buildErr := buildDocument("ingress", depthPath(c.fields))
			if refused := checkErr != nil || buildErr != nil; refused != c.refused {
				t.Errorf("refused = %v (check %v, build %v), want %v", refused, checkErr, buildErr, c.refused)
			}
		})
	}
}
