package kurel

import (
	"fmt"
	"reflect"
	"testing"
)

// These tests pin `stripPath` on `expose` (go-kure/launcher#2168): the path is
// cut off before the request reaches the component. redirectProfile has a
// Gateway class, the default, and an IngressClass.

// stripApp is api, which takes /api with the properties more adds, beside web,
// which takes the rest of the host name.
func stripApp(more string) string {
	return routeApp(
		routeComponent("api", exposeOf("hostnames: [www.example.com], path: /api"+more)),
		routeComponent("web", exposeOf("hostnames: [www.example.com]")),
	)
}

func TestExposeStrip_Gateway(t *testing.T) {
	const want = "map[hostnames:[www.example.com] parentRefs:[map[name:edge namespace:infra]] " +
		"rules:[map[backendRefs:[map[name:api port:8080]] " +
		"filters:[map[type:URLRewrite urlRewrite:map[path:map[replacePrefixMatch:/ type:ReplacePrefixMatch]]]] " +
		"matches:[map[path:map[type:PathPrefix value:/api]]]]]]"
	plain, _ := buildExpose(t, stripApp(""), redirectProfile)
	stripped, _ := buildExpose(t, stripApp(", stripPath: true"), redirectProfile)
	if len(stripped) != len(plain) {
		t.Fatalf("%d documents, want the %d of the application without stripPath", len(stripped), len(plain))
	}
	changed := 0
	for i := range stripped {
		if reflect.DeepEqual(stripped[i], plain[i]) {
			continue
		}
		changed++
		if got := fmt.Sprint(stripped[i]["spec"]); got != want {
			t.Errorf("spec of the changed %v\n got %s\nwant %s", stripped[i]["kind"], got, want)
		}
		if !reflect.DeepEqual(stripped[i]["metadata"], plain[i]["metadata"]) {
			t.Errorf("stripPath changed the metadata: %v", stripped[i]["metadata"])
		}
	}
	if changed != 1 {
		t.Errorf("%d documents changed, want the route of api alone", changed)
	}

	t.Run("false is the same as absent", func(t *testing.T) {
		for name, profile := range map[string]string{"Gateway": redirectProfile, "IngressClass": nginxRedirectProfile} {
			absent, _ := buildExpose(t, stripApp(""), profile)
			off, _ := buildExpose(t, stripApp(", stripPath: false"), profile)
			if !reflect.DeepEqual(off, absent) {
				t.Errorf("%s: stripPath: false builds other documents than no stripPath", name)
			}
		}
	})
	t.Run("two routes of one hostname", func(t *testing.T) {
		app := routeApp(
			routeComponent("api", exposeOf("hostnames: [www.example.com], path: /api, stripPath: true")),
			routeComponent("v2", exposeOf("hostnames: [www.example.com], path: /api/v2, stripPath: true")),
		)
		docs, _ := buildExpose(t, app, redirectProfile)
		for name, path := range map[string]string{"api": "/api", "v2": "/api/v2"} {
			want := "map[hostnames:[www.example.com] parentRefs:[map[name:edge namespace:infra]] " +
				"rules:[map[backendRefs:[map[name:" + name + " port:8080]] " +
				"filters:[map[type:URLRewrite urlRewrite:map[path:map[replacePrefixMatch:/ type:ReplacePrefixMatch]]]] " +
				"matches:[map[path:map[type:PathPrefix value:" + path + "]]]]]]"
			d := docOfKind(docs, "HTTPRoute", name)
			if d == nil {
				t.Fatalf("no HTTPRoute %q", name)
			}
			if got := fmt.Sprint(d["spec"]); got != want {
				t.Errorf("spec of %q\n got %s\nwant %s", name, got, want)
			}
		}
	})
}

func TestExposeStrip_Refusals(t *testing.T) {
	const host = "hostnames: [www.example.com], "
	const set = "stripPath cuts path off the request: set path"
	const redirect = "stripPath and redirectTo cannot both be set: a redirect sends no request to the component"
	const ingress = "stripPath is not built for an IngressClass yet: choose a Gateway class, or leave stripPath out"
	const rules = "stripPath and rules are not written together: on a Gateway class write a URLRewrite filter in the rules, " +
		"or leave `rules` out, write `path` and name the hosts in `hostnames`"
	cases := []struct{ name, profile, props, want string }{
		{"without path", redirectProfile, host + "stripPath: true", set},
		{"the root is no path", redirectProfile, host + "path: /, stripPath: true", set},
		// The three states an author passes through while following the messages.
		{"rules and no path", redirectProfile, "stripPath: true, rules: [{}]", rules},
		{"rules and path", redirectProfile, host + "path: /api, stripPath: true, rules: [{}]", "path and rules are not written together"},
		{"the path moved into the rules", redirectProfile, host + "stripPath: true, rules: [{matches: [{path: {type: PathPrefix, value: /api}}]}]", rules},
		{"beside redirectTo", redirectProfile, host + "path: /api, stripPath: true, redirectTo: /new", redirect},
		{"beside redirectTo and no path", redirectProfile, host + "stripPath: true, redirectTo: www.example.com", redirect},
		// Told about rules first, the author would write the filter and then,
		// told about redirectTo, a second one in the same rule.
		{"beside redirectTo and rules", redirectProfile, host + "stripPath: true, redirectTo: /new, rules: [{}]", redirect},
		{"not a boolean", redirectProfile, host + `path: /api, stripPath: "yes"`, "properties.stripPath: expected boolean"},
		{"an IngressClass that names a controller", nginxRedirectProfile, host + "path: /api, stripPath: true", ingress + ` (class "nginx")`},
		{"an IngressClass that names none", nginxRedirectProfile, "class: internal, " + host + "path: /api, stripPath: true", ingress + ` (class "other")`},
		{"beside a sign-in on a Gateway", redirectProfile, host + "path: /api, stripPath: true, allowedGroups: [staff]", "offers no sign-in"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			refusalOf(t, routeApp(routeComponent("web", exposeOf(c.props))), c.profile, `"web"`, c.want)
		})
	}
}
