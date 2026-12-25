package traits_test

import (
	"strings"
	"testing"
)

// appendNil writes its own text also where it is nil, by a method encoding/json/v2 calls.
type appendNil []string

func (appendNil) AppendText(b []byte) ([]byte, error) { return append(b, "POST"...), nil }

// `rules` holds what a decoded document holds: any other Go type is refused by its path
// and its type, a nil one and one the parser could read included.
func TestRoute_RulesHoldOnlyDecodedTypes(t *testing.T) {
	route := func(rules any) obj { return obj{"parentRefs": list{obj{"name": "gw"}}, "rules": rules} }
	rule := func(kv obj) obj { return route(list{kv}) }
	for _, tc := range []struct {
		name, trait string
		props       obj
		want        string
	}{
		{"nil value with AppendText", "httproute", rule(match(obj{"method": appendNil(nil)})),
			"rules[0].matches[0].method: not a value a document can hold: traits_test.appendNil"},
		{"typed rules", "httproute", route([]map[string]any{{}}),
			"rules: not a value a document can hold: []map[string]interface {}"},
		{"typed map", "httproute", rule(match(obj{"path": map[string]string{"value": "/a"}})),
			"rules[0].matches[0].path: not a value a document can hold: map[string]string"},
		{"named string", "httproute", rule(match(obj{"path": obj{"value": pathValue("/a")}})),
			"rules[0].matches[0].path.value: not a value a document can hold: traits_test.pathValue"},
		{"named number", "httproute", rule(backend(obj{"port": portNumber(8080)})),
			"rules[0].backendRefs[0].port: not a value a document can hold: traits_test.portNumber"},
		{"typed nil slice", "httproute", rule(obj{"matches": []string(nil)}),
			"rules[0].matches: not a value a document can hold: []string"},
		{"typed ingress rules", "ingress", obj{"rules": []map[string]any{{"host": "a.example"}}},
			"rules: not a value a document can hold: []map[string]interface {}"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := applyRoute(t, tc.trait, tc.props)
			if err == nil || err.Error() != tc.want {
				t.Errorf("built %v, error = %v, want %q", got, err, tc.want)
			}
		})
	}
}

// On `expose` the same holds for what its rules carry, and a nil pointer is left out.
func TestExposeRule_RulesHoldOnlyDecodedTypes(t *testing.T) {
	for name, value := range map[string]any{
		"nil value with AppendText": appendNil(nil),
		"typed nil slice":           []string(nil),
		"named number":              portNumber(1),
		"invalid UTF-8":             "a\xffb",
	} {
		got, err := transformRoute("expose", match(obj{"method": value}))
		if err == nil || !strings.Contains(err.Error(), "rules[0].matches[0].method") {
			t.Errorf("%s: built %v, error = %v", name, got, err)
		}
	}
	for _, trait := range routeTraits {
		if _, err := transformRoute(trait, match(obj{"method": (*string)(nil)})); err != nil {
			t.Errorf("%s: a nil pointer: %v", trait, err)
		}
	}
}

// A misspelled key is named, not the field the parser then misses.
func TestRoute_MisspelledKeyIsNamedBeforeTheParser(t *testing.T) {
	rewrite := filter(obj{"type": "URLRewrite", "urlRewrite": obj{"hostnam": "b.example"}})
	for _, trait := range routeTraits {
		_, err := transformRoute(trait, rewrite)
		const want = "rules[0].filters[0].urlRewrite.hostnam: unknown field"
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: error = %v, want %q", trait, err, want)
		}
	}
	for want, rule := range map[string]obj{
		"rules[0].hots: unknown field":          {"hots": "a.example", "paths": list{obj{}}},
		"rules[0].path: unknown field":          {"host": "a.example", "path": list{obj{}}},
		"rules[0].paths[0].prot: unknown field": {"host": "a.example", "paths": list{obj{"backend": "other", "prot": 80}}},
	} {
		_, err := applyRoute(t, "ingress", obj{"rules": list{rule}})
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("ingress: error = %v, want %q", err, want)
		}
	}
}

// A port refusal names the type written there, never the value.
func TestRoute_PortRefusalQuotesNoValue(t *testing.T) {
	const secret = "s3cr3t"
	for _, value := range []any{"Bearer " + secret, obj{"token": secret}, list{secret}} {
		for trait, props := range map[string]obj{
			"httproute": {"parentRefs": list{obj{"name": "gw"}}, "rules": list{obj{"backendRefs": list{obj{"name": "other", "port": value}}}}},
			"ingress":   {"rules": list{obj{"host": "a.example", "paths": list{obj{"backend": "other", "port": value}}}}},
		} {
			_, err := applyRoute(t, trait, props)
			if err == nil || strings.Contains(err.Error(), secret) {
				t.Errorf("%s %T: error = %v", trait, value, err)
			}
		}
	}
}

// Text that is not UTF-8 would be written with other characters in its place.
func TestRoute_InvalidUTF8IsRefused(t *testing.T) {
	const bad = "a\xffb"
	route := func(kv obj) obj {
		props := obj{"parentRefs": list{obj{"name": "gw"}}, "rules": list{obj{}}}
		for k, v := range kv {
			props[k] = v
		}
		return props
	}
	for want, props := range map[string]obj{
		"rules[0].matches[0].queryParams[0].value: not valid UTF-8": route(obj{"rules": list{match(obj{"queryParams": list{obj{"name": "q", "value": bad}}})}}),
		"rules[0]: a key is not valid UTF-8":                        route(obj{"rules": list{obj{bad: "x"}}}),
		"hostnames[0]: not valid UTF-8":                             route(obj{"hostnames": list{bad}}),
		"parentRefs[0].name: not valid UTF-8":                       route(obj{"parentRefs": list{obj{"name": bad}}}),
	} {
		got, err := applyRoute(t, "httproute", props)
		if err == nil || err.Error() != want {
			t.Errorf("built %v, error = %v, want %q", got, err, want)
		}
	}
}
