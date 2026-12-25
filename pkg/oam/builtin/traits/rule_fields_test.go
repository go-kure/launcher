package traits_test

import (
	"encoding/json"
	"math"
	"reflect"
	"slices"
	"strings"
	"testing"

	networkingv1 "k8s.io/api/networking/v1"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin/components"
	"github.com/go-kure/launcher/pkg/oam/builtin/traits"
)

// The tests of go-kure/launcher#2146: each part of a routing rule that a document or a
// Go caller writes is rendered, or the build refuses it with its path.

type obj = map[string]any

type list = []any

// routeTraits are the two ways a document writes an HTTPRoute rule.
var routeTraits = []string{"httproute", "expose"}

// transformRoute builds one component carrying the rules on the named trait and
// returns the HTTPRoute's rules as their JSON reads.
func transformRoute(traitType string, rules ...any) (list, error) {
	props := obj{"serviceName": "svc", "servicePort": 80, "rules": rules}
	ctx := oam.TransformContext{Namespace: "default"}
	if traitType == "expose" {
		ctx.Classes = []oam.ClusterClass{{Name: "gw", Namespace: "gateway-system",
			Type: "gateway.networking.k8s.io/v1/Gateway", TLS: "gateway", Default: true}}
	} else {
		props["parentRefs"] = list{obj{"name": "gw"}}
	}
	tr := oam.NewTransformer(map[string]oam.ComponentHandler{"deployment": &components.DeploymentHandler{}}, nil)
	tr.RegisterBuiltinTrait("httproute", &traits.HTTPRouteHandler{})
	tr.RegisterBuiltinTrait("ingress", &traits.IngressHandler{})
	tr.RegisterBuiltinTraitLowering(traits.ExposeRule{})
	cluster, err := tr.Transform(&oam.Application{
		APIVersion: oam.SupportedAPIVersion, Kind: "Application",
		Metadata: oam.Metadata{Name: "a", Namespace: "default"},
		Spec: oam.ApplicationSpec{Components: []oam.Component{{
			Name: "web", Type: "deployment",
			Properties: obj{"template": obj{"spec": obj{"containers": list{obj{"name": "c", "image": "nginx:1.25"}}}}},
			Traits:     []oam.Trait{{Type: traitType, Properties: props}},
		}}},
	}, ctx)
	if err != nil {
		return nil, err
	}
	for _, a := range cluster.Node.Bundle.Applications {
		objs, err := a.Generate()
		if err != nil {
			return nil, err
		}
		for _, o := range objs {
			if route, ok := (*o).(*gatewayv1.HTTPRoute); ok {
				data, err := json.Marshal(route.Spec.Rules)
				if err != nil {
					return nil, err
				}
				var out list
				return out, json.Unmarshal(data, &out)
			}
		}
	}
	return nil, nil
}

// asJSON is v as its JSON reads, so an authored int and a rendered one compare equal.
func asJSON(t *testing.T, v any) any {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var out any
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func match(kv obj) obj { return obj{"matches": list{kv}} }

func backend(extra obj) obj {
	ref := obj{"name": "other", "port": 8080}
	for k, v := range extra {
		ref[k] = v
	}
	return obj{"backendRefs": list{ref}}
}

func filter(kv obj) obj { return obj{"filters": list{kv}} }

func TestRouteRule_UnreadPartsAreRefused(t *testing.T) {
	path := obj{"path": obj{"value": "/private"}}
	mirror := obj{"name": "other", "port": 80}
	cases := []struct {
		name string
		rule obj
		want string
	}{
		{"unknown rule key", obj{"match": list{path}}, "rules[0].match: unknown field"},
		{"capitalised key", obj{"Matches": list{path}}, "rules[0].Matches: unknown field"},
		{"matches not a list", obj{"matches": path}, "rules[0].matches: expected array"},
		{"backendRefs not a list", obj{"backendRefs": obj{"name": "x"}}, "rules[0].backendRefs: expected array"},
		{"filters not a list", obj{"filters": obj{"type": "CORS"}}, "rules[0].filters: expected array"},
		{"timeouts not an object", obj{"timeouts": "10s"}, "rules[0].timeouts: expected object, got string"},
		{"timeout not a string", obj{"timeouts": obj{"request": 10, "backendRequest": "1s"}}, "rules[0].timeouts.request: expected string, got number"},
		{"path not an object", match(obj{"path": "/private"}), "rules[0].matches[0].path: expected object, got string"},
		{"path value a number", match(obj{"path": obj{"value": 5}}), "rules[0].matches[0].path.value: expected string, got number"},
		{"path value mistyped", match(obj{"path": obj{"vaule": "/private"}}), "rules[0].matches[0].path.vaule: unknown field"},
		{"second match", obj{"matches": list{path, obj{"path": obj{"value": true}}}}, "rules[0].matches[1].path.value: expected string, got bool"},
		{"unknown match key", match(obj{"methd": "POST"}), "rules[0].matches[0].methd: unknown field"},
		{"method not a string", match(obj{"method": 5}), "rules[0].matches[0].method: expected string, got number"},
		{"headers not a list", match(obj{"headers": obj{"name": "a", "value": "b"}}), "rules[0].matches[0].headers: expected array, got object"},
		{"unknown header key", match(obj{"headers": list{obj{"name": "a", "value": "b", "regex": true}}}), "rules[0].matches[0].headers[0].regex: unknown field"},
		{"unknown query key", match(obj{"queryParams": list{obj{"name": "a", "val": "b"}}}), "rules[0].matches[0].queryParams[0].val: unknown field"},
		{"backend unknown key", backend(obj{"wieght": 1}), "rules[0].backendRefs[0].wieght: unknown field"},
		{"backend name not a string", backend(obj{"name": 5, "port": 80}), "rules[0].backendRefs[0].name: expected string, got number"},
		{"backend namespace", backend(obj{"namespace": "o"}), "rules[0].backendRefs[0].namespace"},
		{"backend group", backend(obj{"group": "net.example"}), "rules[0].backendRefs[0].group"},
		{"backend kind", backend(obj{"kind": "Bucket"}), "rules[0].backendRefs[0].kind"},
		{"backend filters", backend(obj{"filters": list{obj{"type": "CORS"}}}), "rules[0].backendRefs[0].filters"},
		{"selector capitalised", backend(obj{"BackendSelector": obj{}}), "rules[0].backendRefs[0].BackendSelector: unknown field"},
		{"filter unknown key", filter(obj{"type": "URLRewrite", "urlRewrite": obj{"hostname": "a.example", "pth": 1}}), "rules[0].filters[0].urlRewrite.pth: unknown field"},
		{"cors credentials a string", filter(obj{"type": "CORS", "cors": obj{"allowCredentials": "true", "maxAge": 5}}), "rules[0].filters[0].cors.allowCredentials: expected bool, got string"},
		{"redirect path not an object", filter(obj{"type": "RequestRedirect", "requestRedirect": obj{"scheme": "https", "path": "/x"}}), "rules[0].filters[0].requestRedirect.path: expected object, got string"},
		{"redirect scheme a number", filter(obj{"type": "RequestRedirect", "requestRedirect": obj{"scheme": 1, "port": 443}}), "rules[0].filters[0].requestRedirect.scheme: expected string, got number"},
		{"block of another type", filter(obj{"type": "URLRewrite", "urlRewrite": obj{"hostname": "a.example"}, "requestRedirect": obj{"scheme": "https"}}), "rules[0].filters[0].requestRedirect"},
		{"path field of the other type", filter(obj{"type": "URLRewrite", "urlRewrite": obj{"path": obj{"type": "ReplaceFullPath", "replaceFullPath": "/a", "replacePrefixMatch": "/b"}}}), "rules[0].filters[0].urlRewrite.path.replacePrefixMatch"},
		{"mirror namespace", filter(obj{"type": "RequestMirror", "requestMirror": obj{"backendRef": obj{"name": "other", "port": 80, "namespace": "o"}}}), "rules[0].filters[0].requestMirror.backendRef.namespace"},
		{"auth http path a number", filter(obj{"type": "ExternalAuth", "externalAuth": obj{"protocol": "HTTP", "backendRef": mirror, "http": obj{"path": 5}}}), "rules[0].filters[0].externalAuth.http.path: expected string, got number"},
		{"auth headers not a list", filter(obj{"type": "ExternalAuth", "externalAuth": obj{"protocol": "HTTP", "backendRef": mirror, "http": obj{"allowedHeaders": "a"}}}), "rules[0].filters[0].externalAuth.http.allowedHeaders: expected array, got string"},
		{"header modifier list", filter(obj{"type": "RequestHeaderModifier", "requestHeaderModifier": obj{"set": obj{}, "remove": list{"a"}}}), "rules[0].filters[0].requestHeaderModifier.set: expected array, got object"},
		{"unknown key holding null", match(obj{"methd": nil}), "rules[0].matches[0].methd: unknown field"},
		{"session persistence", obj{"sessionPersistence": obj{"sessionName": "s"}}, "rules[0].sessionPersistence"},
	}
	for _, traitType := range routeTraits {
		for _, tc := range cases {
			t.Run(traitType+"/"+tc.name, func(t *testing.T) {
				rules, err := transformRoute(traitType, tc.rule)
				if err == nil {
					t.Fatalf("built %v, want a refusal naming %q", rules, tc.want)
				}
				want := tc.want
				// `expose` refuses a key of the rule itself before it lowers, in its own words.
				if key, ofRule := exposeRefusedKeys[tc.name]; ofRule && traitType == "expose" {
					want = `whose rules take backendRefs, filters, matches, name, retry, timeouts and not "` + key + `"`
				}
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error = %v, want it to contain %q", err, want)
				}
			})
		}
	}
}

// On an IngressClass a key of an `httproute` rule is still refused, naming the class's type.
func TestExposeRule_RetryOnAnIngressClassIsRefused(t *testing.T) {
	rule := obj{"retry": obj{"attempts": 1}}
	_, err := platformAnnotationsTransformer().Transform(
		webWithTrait(oam.Trait{Type: "expose", Properties: obj{"rules": list{rule}}}),
		oam.TransformContext{Namespace: "default", Classes: exposeClasses()})
	want := `the class "nginx" is a IngressClass, whose rules take host, paths and not "retry"`
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("error = %v, want it to contain %q", err, want)
	}
}

// A refusal of the emitted trait reaches an author who wrote only `expose`, so its text
// names what was written and not a trait that author did not write.
func TestExposeRule_RouteRefusalReadsForItsAuthor(t *testing.T) {
	_, err := transformRoute("expose", backend(obj{"namespace": "o"}))
	want := "rules[0].backendRefs[0].namespace: a route goes to a Service of its own namespace only"
	if err == nil || !strings.HasSuffix(err.Error(), want) {
		t.Errorf("error = %v, want it to end with %q", err, want)
	}
}

// exposeRefusedKeys are the cases above whose refused key is one of the rule itself.
var exposeRefusedKeys = map[string]string{
	"unknown rule key":    "match",
	"capitalised key":     "Matches",
	"session persistence": "sessionPersistence",
}

// A header's value may be a credential: a refusal names the path and the type only.
func TestRouteRule_RefusalQuotesNoHeaderValue(t *testing.T) {
	const secret = "s3cr3t"
	for _, value := range []any{list{"Bearer " + secret}, obj{"token": secret}} {
		for _, rule := range []obj{
			match(obj{"headers": list{obj{"name": "authorization", "value": value}}}),
			filter(obj{"type": "RequestHeaderModifier", "requestHeaderModifier": obj{"set": list{obj{"name": "authorization", "value": value}}}}),
		} {
			_, err := transformRoute("httproute", rule)
			if err == nil {
				t.Fatalf("%v: built, want a refusal", rule)
			}
			if strings.Contains(err.Error(), secret) {
				t.Errorf("error quotes the header value: %v", err)
			}
		}
	}
}

// renderedRules write every field of the Gateway API rule type that the trait renders.
// Each is written so that the HTTPRoute holds exactly what was authored.
func renderedRules() []obj {
	mirror := obj{"name": "other", "port": 8080}
	headers := obj{
		"set":    list{obj{"name": "a", "value": "b"}},
		"add":    list{obj{"name": "c", "value": "d"}},
		"remove": list{"e"},
	}
	return []obj{{
		"name": "first",
		"matches": list{obj{
			"path":        obj{"type": "Exact", "value": "/private"},
			"headers":     list{obj{"type": "Exact", "name": "h", "value": "v"}},
			"queryParams": list{obj{"type": "RegularExpression", "name": "q", "value": "v.*"}},
			"method":      "POST",
		}},
		"backendRefs": list{obj{"name": "other", "port": 8080, "weight": 0}},
		"timeouts":    obj{"request": "10s", "backendRequest": "5s"},
		"retry":       obj{"codes": list{503}, "attempts": 2, "backoff": "1s"},
		"filters": list{
			obj{"type": "RequestRedirect", "requestRedirect": obj{"scheme": "https", "hostname": "a.example", "port": 443, "statusCode": 301, "path": obj{"type": "ReplaceFullPath", "replaceFullPath": "/a"}}},
			obj{"type": "URLRewrite", "urlRewrite": obj{"hostname": "a.example", "path": obj{"type": "ReplacePrefixMatch", "replacePrefixMatch": "/b"}}},
			obj{"type": "RequestHeaderModifier", "requestHeaderModifier": headers},
			obj{"type": "ResponseHeaderModifier", "responseHeaderModifier": headers},
			obj{"type": "RequestMirror", "requestMirror": obj{"backendRef": mirror, "percent": 10}},
			obj{"type": "RequestMirror", "requestMirror": obj{"backendRef": mirror, "fraction": obj{"numerator": 1, "denominator": 10}}},
			obj{"type": "CORS", "cors": obj{"allowOrigins": list{"https://a.example"}, "allowCredentials": true, "allowMethods": list{"GET"}, "allowHeaders": list{"h"}, "exposeHeaders": list{"x"}, "maxAge": 5}},
			obj{"type": "ExternalAuth", "externalAuth": obj{"protocol": "HTTP", "backendRef": mirror, "http": obj{"path": "/auth", "allowedHeaders": list{"a"}, "allowedResponseHeaders": list{"b"}}, "forwardBody": obj{"maxSize": 10}}},
			obj{"type": "ExternalAuth", "externalAuth": obj{"protocol": "GRPC", "backendRef": mirror, "grpc": obj{"allowedHeaders": list{"a"}}}},
		},
	}, {
		// The other value of each path modifier.
		"backendRefs": list{mirror},
		"filters": list{
			obj{"type": "RequestRedirect", "requestRedirect": obj{"path": obj{"type": "ReplacePrefixMatch", "replacePrefixMatch": "/b"}}},
			obj{"type": "URLRewrite", "urlRewrite": obj{"path": obj{"type": "ReplaceFullPath", "replaceFullPath": "/a"}}},
		},
	}}
}

// refusedRuleFields are the fields of the rule type the trait refuses, each as a path
// prefix without list indices.
var refusedRuleFields = []string{
	"sessionPersistence",
	"backendRefs.group", "backendRefs.kind", "backendRefs.namespace", "backendRefs.filters",
	"filters.extensionRef",
	"filters.requestMirror.backendRef.group", "filters.requestMirror.backendRef.kind", "filters.requestMirror.backendRef.namespace",
	"filters.externalAuth.backendRef.group", "filters.externalAuth.backendRef.kind", "filters.externalAuth.backendRef.namespace",
}

// leafFields lists the fields of typ at any depth, as JSON paths without list indices.
func leafFields(typ reflect.Type, prefix string, out *[]string) {
	for typ.Kind() == reflect.Pointer || typ.Kind() == reflect.Slice {
		typ = typ.Elem()
	}
	if typ.Kind() != reflect.Struct {
		*out = append(*out, prefix)
		return
	}
	for i := range typ.NumField() {
		f := typ.Field(i)
		name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		switch {
		case name == "" && f.Anonymous:
			leafFields(f.Type, prefix, out)
		case prefix == "":
			leafFields(f.Type, name, out)
		default:
			leafFields(f.Type, prefix+"."+name, out)
		}
	}
}

// writtenFields lists the leaf paths v writes, without list indices.
func writtenFields(v any, prefix string, out map[string]bool) {
	switch v := v.(type) {
	case obj:
		for k, e := range v {
			p := k
			if prefix != "" {
				p = prefix + "." + k
			}
			writtenFields(e, p, out)
		}
	case list:
		for _, e := range v {
			writtenFields(e, prefix, out)
		}
	default:
		out[prefix] = true
	}
}

// Every field of the Gateway API rule type, at any depth, is rendered or refused. A field
// a dependency bump adds fails this test until it is one or the other.
func TestRouteRule_EveryGatewayFieldIsRenderedOrRefused(t *testing.T) {
	written := map[string]bool{}
	for _, rule := range renderedRules() {
		writtenFields(rule, "", written)
		for _, traitType := range routeTraits {
			got, err := transformRoute(traitType, rule)
			if err != nil {
				t.Fatalf("%s: %v", traitType, err)
			}
			if want := asJSON(t, list{rule}); !reflect.DeepEqual(any(got), want) {
				gotJSON, _ := json.Marshal(got)
				wantJSON, _ := json.Marshal(want)
				t.Errorf("%s rendered\n%s\nwant\n%s", traitType, gotJSON, wantJSON)
			}
		}
	}
	var leaves []string
	leafFields(reflect.TypeFor[gatewayv1.HTTPRouteRule](), "", &leaves)
	for _, leaf := range leaves {
		refused := slices.ContainsFunc(refusedRuleFields, func(p string) bool {
			return leaf == p || strings.HasPrefix(leaf, p+".")
		})
		if !written[leaf] && !refused {
			t.Errorf("rule field %s is neither rendered nor refused", leaf)
		}
	}
}

// A rule that was right before the check builds what it built.
func TestRouteRule_RightRuleBuildsAsBefore(t *testing.T) {
	mirror := obj{"name": "other", "port": 8080}
	rule := obj{
		"matches": list{obj{
			"path":    obj{"type": "PathPrefix", "value": "/api"},
			"headers": list{obj{"type": "Exact", "name": "h", "value": "v"}},
		}},
		"backendRefs": list{obj{"name": "other", "port": 8080}},
		"timeouts":    obj{"request": "10s", "backendRequest": "5s"},
		"filters": list{
			obj{"type": "RequestHeaderModifier", "requestHeaderModifier": obj{"set": list{obj{"name": "a", "value": "b"}}}},
			obj{"type": "RequestMirror", "requestMirror": obj{"backendRef": mirror, "percent": 10}},
		},
	}
	authored := obj{}
	for k, v := range rule {
		authored[k] = v
	}
	authored["backendRefs"] = list{obj{"name": "other", "port": 8080, "backendSelector": obj{"matchLabels": obj{"app": "other"}}}}
	got, err := transformRoute("httproute", authored)
	if err != nil {
		t.Fatal(err)
	}
	if want := asJSON(t, list{rule}); !reflect.DeepEqual(any(got), want) {
		t.Errorf("rendered %v, want %v", got, want)
	}
}

// What names the default the object already has is accepted and not written, and a null
// stays absent.
func TestRouteRule_DefaultsAndNullsAreAccepted(t *testing.T) {
	want := asJSON(t, list{obj{"backendRefs": list{obj{"name": "other", "port": 8080}}}})
	for _, rule := range []obj{
		backend(obj{"group": "", "kind": "Service", "namespace": "default"}),
		backend(obj{"weight": nil, "filters": list{}, "group": nil}),
		{"backendRefs": list{obj{"name": "other", "port": 8080}}, "matches": nil, "filters": map[string]any(nil), "sessionPersistence": nil},
	} {
		got, err := transformRoute("httproute", rule)
		if err != nil {
			t.Errorf("%v: %v", rule, err)
			continue
		}
		if !reflect.DeepEqual(any(got), want) {
			t.Errorf("%v rendered %v, want %v", rule, got, want)
		}
	}
}

// A written zero timeout disables the timeout; it is not the same as none.
func TestRouteRule_ZeroTimeoutIsWritten(t *testing.T) {
	for _, timeouts := range []obj{
		{"request": "0s"},
		{"backendRequest": "0s"},
		{"request": "0s", "backendRequest": "1s"},
	} {
		got, err := transformRoute("httproute", obj{"timeouts": timeouts})
		if err != nil {
			t.Errorf("%v: %v", timeouts, err)
			continue
		}
		if rendered := got[0].(obj)["timeouts"]; !reflect.DeepEqual(rendered, asJSON(t, timeouts)) {
			t.Errorf("rendered timeouts %v, want %v", rendered, timeouts)
		}
	}
}

type portNumber uint16

// A number of any Go integer kind, and an integral float, builds; a fraction is refused.
func TestRouteRule_NumberKinds(t *testing.T) {
	for _, n := range []struct{ port, code any }{
		{int32(8080), int32(301)},
		{uint16(8080), uint16(301)},
		{portNumber(8080), portNumber(301)},
		{float64(8080), float64(301)},
	} {
		got, err := transformRoute("httproute", obj{
			"backendRefs": list{obj{"name": "other", "port": n.port}},
			"filters":     list{obj{"type": "RequestRedirect", "requestRedirect": obj{"statusCode": n.code}}},
		})
		if err != nil {
			t.Errorf("%T: %v", n.port, err)
			continue
		}
		want := asJSON(t, list{obj{
			"backendRefs": list{obj{"name": "other", "port": 8080}},
			"filters":     list{obj{"type": "RequestRedirect", "requestRedirect": obj{"statusCode": 301}}},
		}})
		if !reflect.DeepEqual(any(got), want) {
			t.Errorf("%T rendered %v", n.port, got)
		}
	}
	_, err := transformRoute("httproute", obj{"backendRefs": list{obj{"name": "other", "port": 8080.5}}})
	if err == nil || !strings.Contains(err.Error(), "rules[0].backendRefs[0].port") {
		t.Errorf("port 8080.5: error = %v, want a refusal naming the port", err)
	}
}

// applyRoute is a Go caller's way in: the handler's Apply, with no document check.
func applyRoute(t *testing.T, traitType string, props obj) (any, error) {
	t.Helper()
	var handler oam.TraitHandler = &traits.HTTPRouteHandler{}
	if traitType == "ingress" {
		handler = &traits.IngressHandler{}
	}
	bundle := newBundle()
	if err := handler.Apply(&oam.Trait{Type: traitType, Properties: props}, newWebApp("web", "default"), bundle); err != nil {
		return nil, err
	}
	objs, err := bundle.Applications[0].Generate()
	if err != nil {
		return nil, err
	}
	for _, o := range objs {
		switch r := (*o).(type) {
		case *gatewayv1.HTTPRoute:
			return asJSON(t, r.Spec), nil
		case *networkingv1.Ingress:
			return asJSON(t, r.Spec), nil
		}
	}
	t.Fatal("no route object generated")
	return nil, nil
}

// A Go caller's typed slices are read, not dropped.
func TestRouteRule_TypedSlicesOfAGoCallerAreRead(t *testing.T) {
	got, err := applyRoute(t, "httproute", obj{
		"parentRefs": []map[string]any{{"name": "gw"}},
		"hostnames":  []string{"a.example"},
		"rules": []map[string]any{{
			"matches": []map[string]any{{"path": map[string]any{"type": "Exact", "value": "/private"}}},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	want := asJSON(t, obj{
		"parentRefs": list{obj{"name": "gw"}},
		"hostnames":  list{"a.example"},
		"rules": list{obj{
			"matches":     list{obj{"path": obj{"type": "Exact", "value": "/private"}}},
			"backendRefs": list{obj{"name": "web", "port": 80}},
		}},
	})
	if !reflect.DeepEqual(got, want) {
		t.Errorf("rendered %v, want %v", got, want)
	}
}

// What the document check refuses for a document, the handler refuses for a Go caller.
func TestRoute_GoCallerPartsAreRefused(t *testing.T) {
	route := func(kv obj) obj {
		props := obj{"parentRefs": list{obj{"name": "gw"}}, "rules": list{obj{}}}
		for k, v := range kv {
			props[k] = v
		}
		return props
	}
	ingress := func(path obj) obj {
		return obj{"rules": list{obj{"host": "a.example", "paths": list{path}}}}
	}
	cases := []struct {
		name, trait string
		props       obj
		want        string
	}{
		{"hostnames a string", "httproute", route(obj{"hostnames": "a.example"}), "hostnames: expected array, got string"},
		{"parentRefs not a list", "httproute", route(obj{"parentRefs": obj{"name": "gw"}, "gatewayName": "public"}), "parentRefs: expected array, got object"},
		{"parentRefs sectionName", "httproute", route(obj{"parentRefs": list{obj{"name": "gw", "sectionName": "https"}}}), "parentRefs[0].sectionName: unknown field"},
		{"parentRefs port", "httproute", route(obj{"parentRefs": list{obj{"name": "gw", "port": 443}}}), "parentRefs[0].port: unknown field"},
		{"parentRefs namespace a number", "httproute", route(obj{"parentRefs": list{obj{"name": "gw", "namespace": 5}}}), "parentRefs[0].namespace: expected string, got number"},
		{"path key mistyped", "ingress", ingress(obj{"paht": "/private"}), "rules[0].paths[0].paht: unknown field"},
		{"pathType key mistyped", "ingress", ingress(obj{"path": "/private", "pathTyp": "Exact"}), "rules[0].paths[0].pathTyp: unknown field"},
		{"path a number", "ingress", ingress(obj{"path": 5}), "rules[0].paths[0].path: expected string, got number"},
		{"backend an object", "ingress", ingress(obj{"path": "/", "backend": obj{"name": "x"}}), "rules[0].paths[0].backend: expected string, got object"},
		{"portName a number", "ingress", ingress(obj{"path": "/", "portName": 5}), "rules[0].paths[0].portName: expected string, got number"},
		{"unknown path key", "ingress", ingress(obj{"path": "/", "method": "POST"}), "rules[0].paths[0].method: unknown field"},
		{"unknown ingress rule key", "ingress", obj{"rules": list{obj{"host": "a.example", "paths": list{obj{}}, "http": obj{}}}}, "rules[0].http: unknown field"},
	}
	for _, tc := range cases {
		t.Run(tc.trait+"/"+tc.name, func(t *testing.T) {
			got, err := applyRoute(t, tc.trait, tc.props)
			if err == nil {
				t.Fatalf("built %v, want a refusal naming %q", got, tc.want)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error = %v, want it to contain %q", err, tc.want)
			}
		})
	}
}

// ownJSON writes its own JSON, which no parser here would read.
type ownJSON struct{}

func (ownJSON) MarshalJSON() ([]byte, error) { return []byte(`"/private"`), nil }

// These write their own JSON or text through a pointer, which encoding/json uses for an
// element of a typed slice.
type (
	ptrRule   map[string]any
	ptrHosts  []string
	ptrMethod string
)

func (*ptrRule) MarshalJSON() ([]byte, error)   { return []byte(`{"matches":[{"method":"POST"}]}`), nil }
func (*ptrHosts) MarshalJSON() ([]byte, error)  { return []byte(`["b.example"]`), nil }
func (*ptrMethod) MarshalText() ([]byte, error) { return []byte("POST"), nil }

// nilMethod writes its own text also where it is nil, so a nil one is not one left out.
type nilMethod []string

func (nilMethod) MarshalText() ([]byte, error) { return []byte("POST"), nil }

// A value that contains itself is refused, at the list entry that holds it.
func TestRoute_GoValueThatContainsItselfIsRefused(t *testing.T) {
	rule := obj{}
	rule["matches"] = list{rule}
	_, err := applyRoute(t, "httproute", obj{"parentRefs": list{obj{"name": "gw"}}, "rules": list{rule}})
	if err == nil || err.Error() != "rules[0]: nested too deeply, or contains itself" {
		t.Errorf("error = %v", err)
	}
}

// A Go value no document holds is refused by its path and never quoted: the check would
// read what the parser does not.
func TestRoute_GoValuesNoDocumentHoldsAreRefused(t *testing.T) {
	const secret = "s3cr3t"
	text := "/private"
	path := func(v any) obj { return match(obj{"path": obj{"value": v}}) }
	header := func(v any) obj { return match(obj{"headers": list{obj{"name": "a", "value": v}}}) }
	port := func(v any) obj { return obj{"backendRefs": list{obj{"name": "other", "port": v}}} }
	cases := []struct {
		name string
		rule any
		want string
	}{
		{"pointer", path(&text), "rules[0].matches[0].path.value"},
		{"own MarshalJSON", path(ownJSON{}), "rules[0].matches[0].path.value"},
		{"struct match", obj{"matches": list{gatewayv1.HTTPRouteMatch{}}}, "rules[0].matches[0]"},
		{"raw message rule", json.RawMessage(`{"matches":[{"method":"POST"}],"matches":[{}]}`), "rules[0]"},
		{"raw message path", match(obj{"path": json.RawMessage(`{}`)}), "rules[0].matches[0].path"},
		{"byte header value", header([]byte(secret)), "rules[0].matches[0].headers[0].value"},
		{"number header value", header(json.Number("Bearer " + secret)), "rules[0].matches[0].headers[0].value"},
		{"number port", port(json.Number("8080")), "rules[0].backendRefs[0].port"},
		{"rounding number port", port(json.Number("8080.0000000000000001")), "rules[0].backendRefs[0].port"},
		{"not a number", port(math.NaN()), "rules[0].backendRefs[0].port"},
		{"array", obj{"matches": [1]any{obj{}}}, "rules[0].matches"},
		{"map keyed by any", obj{"timeouts": map[any]any{"request": "1s"}}, "rules[0].timeouts"},
		{"map with a pointer marshaler", ptrRule{}, "rules[0]"},
		{"slice with a pointer marshaler", obj{"matches": ptrHosts{}}, "rules[0].matches"},
		{"string with a pointer marshaler", match(obj{"method": ptrMethod("GET")}), "rules[0].matches[0].method"},
		{"nil value that writes its own text", match(obj{"method": nilMethod(nil)}), "rules[0].matches[0].method"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := applyRoute(t, "httproute", obj{"parentRefs": list{obj{"name": "gw"}}, "rules": list{tc.rule}})
			if err == nil {
				t.Fatalf("built %v, want a refusal", got)
			}
			if want := tc.want + ": not a value a document can hold"; err.Error() != want {
				t.Errorf("error = %v, want %q", err, want)
			}
		})
	}
}

type pathValue string

// A named string kind and every Go integer kind are read as a document's.
func TestRoute_GoKindsAreRead(t *testing.T) {
	for _, port := range []any{
		int(80), int8(80), int16(80), int32(80), int64(80),
		uint(80), uint8(80), uint16(80), uint32(80), uint64(80), float32(80),
	} {
		got, err := applyRoute(t, "httproute", obj{
			"parentRefs": list{obj{"name": "gw"}},
			"rules": list{obj{
				"matches":     list{obj{"path": map[string]pathValue{"value": "/private"}}},
				"backendRefs": list{obj{"name": "other", "port": port}},
			}},
		})
		if err != nil {
			t.Errorf("%T: %v", port, err)
			continue
		}
		want := asJSON(t, list{obj{
			"matches":     list{obj{"path": obj{"type": "PathPrefix", "value": "/private"}}},
			"backendRefs": list{obj{"name": "other", "port": 80}},
		}})
		if rules := got.(obj)["rules"]; !reflect.DeepEqual(rules, want) {
			t.Errorf("%T rendered %v", port, rules)
		}
	}
}

// A refusal of a value the parser reads first still names the field.
func TestRoute_RefusalNamesTheField(t *testing.T) {
	for want, props := range map[string]obj{
		"rules[0].timeouts.request: expected string, got number":       {"rules": list{obj{"timeouts": obj{"request": 10}}}},
		"rules[0].timeouts.backendRequest: expected string, got bool":  {"rules": list{obj{"timeouts": obj{"backendRequest": true}}}},
		"hostnames[1]: hostnames entries must be strings":              {"rules": list{obj{}}, "hostnames": list{"a.example", 7}},
		"rules[0].timeouts: at least one of request or backendRequest": {"rules": list{obj{"timeouts": obj{"request": ""}}}},
		"rules[0].timeouts.requset: unknown field":                     {"rules": list{obj{"timeouts": obj{"requset": nil}}}},
		"rules[0].timeouts.reqest: unknown field":                      {"rules": list{obj{"timeouts": obj{"reqest": "1s"}}}},
	} {
		props["parentRefs"] = list{obj{"name": "gw"}}
		_, err := applyRoute(t, "httproute", props)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("error = %v, want it to contain %q", err, want)
		}
	}
}

// A Go caller's typed ingress rules are read too.
func TestIngress_TypedSlicesOfAGoCallerAreRead(t *testing.T) {
	got, err := applyRoute(t, "ingress", obj{"rules": []map[string]any{{
		"host":  "a.example",
		"paths": []map[string]any{{"path": "/private", "pathType": "Exact"}},
	}}})
	if err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(got)
	for _, want := range []string{`"path":"/private"`, `"pathType":"Exact"`} {
		if !strings.Contains(string(data), want) {
			t.Errorf("rendered %s, want %s", data, want)
		}
	}
}
