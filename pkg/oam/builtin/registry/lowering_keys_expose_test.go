package registry_test

import (
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin/probe"
	"github.com/go-kure/launcher/pkg/oam/builtin/registry"
	"github.com/go-kure/launcher/pkg/oam/builtin/traits"
)

// traitRulesWithoutKeyMap is rulesWithoutKeyMap for the built-in trait lowering
// rules. It is empty: a rule that cannot publish a map needs a row here.
var traitRulesWithoutKeyMap = map[string]string{}

// keyedTraitRules returns the built-in trait lowering rules that publish a key
// map, by the trait type they claim.
func keyedTraitRules() map[string]oam.LoweringKeyDeclarer {
	out := map[string]oam.LoweringKeyDeclarer{}
	for name, r := range registry.TraitLoweringRules() {
		if d, ok := r.(oam.LoweringKeyDeclarer); ok {
			out[name] = d
		}
	}
	return out
}

// Every built-in trait lowering rule publishes a key map or is named in
// traitRulesWithoutKeyMap, never both and never neither.
func TestLoweringKeys_EveryBuiltinTraitRuleHasAMapOrAReason(t *testing.T) {
	keyed := keyedTraitRules()
	for name := range registry.TraitLoweringRules() {
		_, hasMap := keyed[name]
		reason, exempt := traitRulesWithoutKeyMap[name]
		switch {
		case hasMap && exempt:
			t.Errorf("rule %q publishes a key map and is listed as publishing none; remove its row", name)
		case !hasMap && !exempt:
			t.Errorf("trait rule %q publishes no key map (oam.LoweringKeyDeclarer) and has no row in traitRulesWithoutKeyMap", name)
		case exempt && strings.TrimSpace(reason) == "":
			t.Errorf("rule %q is listed with no reason", name)
		}
	}
	for name := range traitRulesWithoutKeyMap {
		if _, registered := registry.TraitLoweringRules()[name]; !registered {
			t.Errorf("traitRulesWithoutKeyMap names %q, which is not a built-in trait lowering rule", name)
		}
	}
}

// exposeRoutes are the traits the expose rule emits, one for each type of class.
var exposeRoutes = []string{"ingress", "httproute"}

// exposeClasses are the classes under which the rule emits the trait trait. The
// default class serves public and a second one internal, so a document that
// writes `class` differs from one that does not. On an ingress only the default
// class offers a sign-in and only public has a ClusterIssuer.
func exposeClasses(trait string) []oam.ClusterClass {
	from := func(namespace string) []oam.ClusterTrafficSource {
		return []oam.ClusterTrafficSource{{Namespace: namespace}}
	}
	if trait == "httproute" {
		const gateway = "gateway.networking.k8s.io/v1/Gateway"
		return []oam.ClusterClass{
			{Type: gateway, Name: "gw", Namespace: "gateways", TLS: "gateway", Serves: []string{"public"}, Default: true, TrafficFrom: from("edge")},
			{Type: gateway, Name: "gw-private", Namespace: "private", TLS: "gateway", Serves: []string{"internal"}, TrafficFrom: from("vpn")},
		}
	}
	const ingressClass = "networking.k8s.io/v1/IngressClass"
	return []oam.ClusterClass{
		{Type: ingressClass, Name: "nginx", Controller: oam.IngressControllerNginx, Serves: []string{"public"}, Default: true, TrafficFrom: from("edge"), Auth: &oam.ClusterAuth{
			URL:             "https://auth.example.org/oauth2/auth",
			SigninURL:       "https://auth.example.org/signin",
			ResponseHeaders: []string{"X-User"},
		}},
		{Type: ingressClass, Name: "haproxy", Serves: []string{"internal"}, TrafficFrom: from("vpn")},
		{Type: "cert-manager.io/v1/ClusterIssuer", Name: "letsencrypt", Serves: []string{"public"}},
	}
}

// exposeSwitches are the keys of expose that declare no place because they
// choose what the rule emits, each with the reason.
var exposeSwitches = map[string]string{"classType": "chooses the type of the class, and with it the trait that is emitted"}

// The expose map and schema hold the same keys. Every place has no member and no
// condition, the type of the class following from the classes and `classType`,
// and names a trait the rule declares it lowers into.
func TestLoweringKeys_EveryTraitSchemaKeyHasAnEntry(t *testing.T) {
	d, ok := keyedTraitRules()["expose"]
	if !ok {
		t.Fatal(`trait rule "expose" does not implement oam.LoweringKeyDeclarer`)
	}
	schema := d.(oam.PropertySchemaProvider).PropertySchema()
	keys := d.LoweringKeys()
	if got, want := slices.Sorted(maps.Keys(keys)), slices.Sorted(maps.Keys(schema)); !slices.Equal(got, want) {
		t.Errorf("key map keys = %v\nschema keys  = %v", got, want)
	}
	targets := d.(oam.LoweringTargetDeclarer).LoweringTargets()
	for key, places := range keys {
		if reason, chooses := exposeSwitches[key]; chooses != (len(places) == 0) {
			t.Errorf("%q declares %d places; a key has none exactly when it is in exposeSwitches (%q)", key, len(places), reason)
		}
		for _, p := range places {
			if p.Member != "" {
				t.Errorf("%s: a trait place names the member %q, want none", key, p.Member)
			}
			if !slices.Contains(targets.TraitTypes, p.Trait) {
				t.Errorf("%s: trait %q is not a trait type the rule lowers into (%v)", key, p.Trait, targets.TraitTypes)
			}
			if len(p.When) != 0 {
				t.Errorf("%s: %v is conditional, and no property chooses the trait", key, p)
			}
			// The rule hands a value on as written only under the key's own name.
			if p.Unchanged != (p.Path == key) {
				t.Errorf("%s: %v: Unchanged = %v, want %v", key, p, p.Unchanged, p.Path == key)
			}
		}
	}
	if got := newTransformer().TraitLoweringKeys()["expose"]; !reflect.DeepEqual(got, keys) {
		t.Errorf("Transformer.TraitLoweringKeys()[\"expose\"] = %v, the rule declares %v", got, keys)
	}
}

// recordingExpose is the expose rule with its answer kept aside, so a test reads
// the trait the rule emits under a set of classes, which only a transform hands
// a rule.
type recordingExpose struct {
	traits.ExposeRule
	ran    *bool
	result *oam.LoweringResult
	err    *error
}

func (r recordingExpose) LowerTrait(trait *oam.Trait, lctx oam.LoweringContext) (oam.LoweringResult, error) {
	res, err := r.ExposeRule.LowerTrait(trait, lctx)
	*r.ran, *r.result, *r.err = true, res, err
	return res, err
}

// lowerExpose transforms a webservice with an expose trait of props under
// classes and returns what the rule answered. What the transform does with the
// emitted trait afterwards is not read.
func lowerExpose(t *testing.T, props map[string]any, classes []oam.ClusterClass) (oam.LoweringResult, error) {
	t.Helper()
	var (
		ran     bool
		result  oam.LoweringResult
		ruleErr error
	)
	tr := oam.NewTransformer(registry.ComponentHandlers(), nil)
	for _, r := range registry.ComponentLoweringRules() {
		tr.RegisterBuiltinComponentLowering(r)
	}
	for name, h := range registry.TraitHandlers() {
		tr.RegisterBuiltinTrait(name, h)
	}
	for name, h := range registry.PolicyHandlers() {
		tr.RegisterPolicy(name, h)
	}
	tr.RegisterBuiltinTraitLowering(recordingExpose{ran: &ran, result: &result, err: &ruleErr})
	comp := oam.Component{Name: "app", Type: "webservice", Properties: map[string]any{"image": "ghcr.io/org/app:v1"},
		Traits: []oam.Trait{{Type: "expose", Properties: props}}}
	_, _, err := probe.RunWith(tr, []oam.Component{comp}, probe.NoPolicy(), classes...)
	if !ran {
		t.Fatalf("the expose rule did not run for %v: %v", props, err)
	}
	return result, ruleErr
}

// exposeLeaves lowers an expose trait with the authored properties props under
// the classes that lead to the trait trait, and returns every leaf of the trait
// the rule emits. The leaves have no member: the emitted trait stays on
// whichever member holds it.
func exposeLeaves(trait string) func(*testing.T, map[string]any) (map[reportedAt]any, map[string]map[string]any) {
	return func(t *testing.T, props map[string]any) (map[reportedAt]any, map[string]map[string]any) {
		t.Helper()
		res, err := lowerExpose(t, props, exposeClasses(trait))
		if err != nil {
			t.Fatalf("LowerTrait(%v): %v", props, err)
		}
		if len(res.Traits) != 1 || len(res.Components) != 0 || res.Traits[0].Type != trait {
			t.Fatalf("LowerTrait(%v) emits %d traits and %d components, want one %s trait", props, len(res.Traits), len(res.Components), trait)
		}
		leaves := map[reportedAt]any{}
		flattenLeaves(leaves, "", trait, "", res.Traits[0].Properties)
		return leaves, map[string]map[string]any{"": res.Traits[0].Properties}
	}
}

func exposeLoweredType(trait string) loweredType {
	return loweredType{lower: exposeLeaves(trait), variants: exposeKeyVariants(trait)}
}

// exposeKeyVariants holds the variants of every expose schema key that has a
// place on the trait trait. The properties are the authored ones.
func exposeKeyVariants(trait string) map[string][]keyVariant {
	with := func(base map[string]any, more ...any) map[string]any {
		out := maps.Clone(base)
		for i := 0; i < len(more); i += 2 {
			out[more[i].(string)] = more[i+1]
		}
		return out
	}
	var (
		hosts = []any{"a.example.org"}
		// expose refuses a document with neither "hostnames" nor "rules", so the
		// one without the key writes an empty list of rules, which the rule
		// takes and only the emitted trait refuses.
		bare   = map[string]any{"rules": []any{}}
		hosted = map[string]any{"hostnames": hosts}
		rules  = []any{map[string]any{"host": "a.example.org", "paths": []any{map[string]any{}}}}
		routes = []any{map[string]any{"backendRefs": []any{map[string]any{"name": "other", "port": 80}}}}
		at     = func(paths ...string) []reportedAt {
			out := make([]reportedAt, len(paths))
			for i, path := range paths {
				out[i] = reportedAt{trait: trait, path: path}
			}
			return out
		}
		// A key the rule hands to the trait under its own name.
		same = func(key string, value any) []keyVariant {
			return []keyVariant{{name: trait, base: hosted, value: value, moves: at(key)}}
		}
	)
	out := map[string][]keyVariant{
		// Read only where classType has no place, to hand it to the other trait.
		"classType":   same("classType", "ingress"),
		"annotations": same("annotations", map[string]any{"example.org/a": "b"}),
		"servicePort": same("servicePort", 8080),
		"serviceName": same("serviceName", "other"),
		"name":        same("name", "web"),
		"path":        {{name: trait, base: hosted, value: "/api", moves: at("rules")}},
		"stripPath":   {{name: trait, base: with(hosted, "path", "/api"), value: true, moves: at("rules")}},
		// A redirect takes the class's traffic source off the trait.
		"redirectTo": {{name: trait, base: hosted, value: "www.example.org",
			moves: at("rules", "platformRedirect", "networkPolicy.trafficSources")}},
	}
	if trait == "ingress" {
		// On an Ingress the redirect is an annotation.
		out["redirectTo"][0].moves = at("rules", "platformRedirect", "platformAnnotations", "networkPolicy.trafficSources")
		// The path becomes a pattern in the Ingress itself, not on the trait.
		out["stripPath"][0].moves = at("platformStripPath", "platformAnnotations")
	}
	if trait == "httproute" {
		out["class"] = []keyVariant{{name: "the other gateway", base: hosted, value: "internal",
			moves: at("platformClass", "networkPolicy.trafficSources")}}
		out["rules"] = []keyVariant{{name: "gateway", base: bare, value: routes, moves: at("rules")}}
		out["hostnames"] = []keyVariant{
			{name: "gateway", base: bare, replaces: "rules", value: hosts, moves: at("hostnames", "rules")},
			{name: "gateway beside rules", base: map[string]any{"rules": routes}, value: hosts,
				moves: at("hostnames"), idle: at("rules")},
		}
		return out
	}
	internal := with(bare, "class", "internal")
	out["class"] = []keyVariant{{name: "a class with no issuer", base: hosted, value: "internal",
		moves: at("platformClass", "platformAnnotations", "managedTLS", "networkPolicy.trafficSources")}}
	// An own certificate needs a host, so its base routes another one.
	other := []any{map[string]any{"host": "c.example.org", "paths": []any{map[string]any{}}}}
	out["rules"] = []keyVariant{
		{name: "with an issuer", base: bare, value: rules, moves: at("rules", "managedTLS.hosts", "platformAnnotations"), idle: at("tls")},
		{name: "without one", base: internal, value: rules, moves: at("rules"), idle: at("managedTLS.hosts", "tls", "platformAnnotations")},
		{name: "with an own certificate", base: with(map[string]any{"hostnames": []any{"c.example.org"}}, "certificateSecret", "own-tls"),
			replaces: "hostnames", value: rules, moves: at("rules", "tls"), idle: at("managedTLS.hosts", "platformAnnotations")},
	}
	out["hostnames"] = []keyVariant{
		{name: "with an issuer", base: bare, replaces: "rules", value: hosts, moves: at("rules", "managedTLS.hosts", "platformAnnotations"), idle: at("tls")},
		{name: "without one", base: internal, replaces: "rules", value: hosts, moves: at("rules"), idle: at("managedTLS.hosts", "tls", "platformAnnotations")},
		{name: "with an own certificate", base: map[string]any{"rules": other, "certificateSecret": "own-tls"},
			replaces: "rules", value: hosts, moves: at("rules", "tls"), idle: at("managedTLS.hosts", "platformAnnotations")},
		{name: "beside rules", base: map[string]any{"rules": rules}, value: []any{"b.example.org"},
			idle: at("rules", "managedTLS.hosts", "tls", "platformAnnotations")},
	}
	out["certificateSecret"] = []keyVariant{{name: trait, base: hosted, value: "own-tls", moves: at("tls", "managedTLS", "platformAnnotations")}}
	out["secretName"] = []keyVariant{{name: trait, base: hosted, value: "tls-a", moves: at("managedTLS.secretName")}}
	out["httpsRedirect"] = []keyVariant{
		{name: "with an issuer", base: hosted, value: false, moves: at("platformAnnotations")},
		{name: "without one", base: with(hosted, "class", "internal"), value: false, idle: at("platformAnnotations")},
	}
	out["allowedGroups"] = []keyVariant{{name: trait, base: hosted, value: []any{"ops"}, moves: at("platformAnnotations")}}
	return out
}

// exposePlaces returns the places of places on the trait trait.
func exposePlaces(places []oam.LoweredKey, trait string) []oam.LoweredKey {
	var out []oam.LoweredKey
	for _, p := range places {
		if p.Trait == trait {
			out = append(out, p)
		}
	}
	return out
}

// A key with no place on a trait reaches no such trait of a document that
// builds: handed the key under a class that leads there, the rule refuses, or
// emits the same trait. The refused ones are listed, so a key that joins or
// leaves them fails.
func TestLoweringKeys_ExposeKeyWithNoPlaceReachesNoTrait(t *testing.T) {
	d, ok := keyedTraitRules()["expose"]
	if !ok {
		t.Fatal(`trait rule "expose" does not implement oam.LoweringKeyDeclarer`)
	}
	keys := d.LoweringKeys()
	wantRefused := map[string][]string{
		"httproute": {"allowedGroups", "certificateSecret", "classType", "secretName"},
	}
	for _, trait := range exposeRoutes {
		var refused []string
		for _, key := range slices.Sorted(maps.Keys(keys)) {
			if len(exposePlaces(keys[key], trait)) != 0 {
				continue
			}
			other := "ingress"
			variants := exposeKeyVariants(other)[key]
			if len(variants) == 0 {
				t.Fatalf("no variant gives a value for %q", key)
			}
			// What the key needs beside it stands on both sides, as path does for
			// stripPath: without it a missing path would be refused, not the class.
			from := variants[0].base
			with := maps.Clone(from)
			with[key] = variants[0].value
			got, err := lowerExpose(t, with, exposeClasses(trait))
			if err != nil {
				refused = append(refused, key)
				continue
			}
			plain, err := lowerExpose(t, from, exposeClasses(trait))
			if err != nil {
				t.Fatalf("LowerTrait(%v): %v", from, err)
			}
			if !reflect.DeepEqual(got.Traits[0].Properties, plain.Traits[0].Properties) {
				t.Errorf("%s: %q has no place and changes the emitted trait: %v", trait, key, got.Traits[0].Properties)
			}
		}
		if !slices.Equal(refused, wantRefused[trait]) {
			t.Errorf("%s: keys the rule refuses = %v, want %v", trait, refused, wantRefused[trait])
		}
	}
}

// TestLoweringKeys_AuthoredValueReachesTheDeclaredPlaces for the trait rule: the
// expose variants run through the same loweredVariants, once for each trait the
// key has a place on.
func TestLoweringKeys_TraitValueReachesTheDeclaredPlaces(t *testing.T) {
	d, ok := keyedTraitRules()["expose"]
	if !ok {
		t.Fatal(`trait rule "expose" does not implement oam.LoweringKeyDeclarer`)
	}
	keys := d.LoweringKeys()
	for _, trait := range exposeRoutes {
		for _, key := range slices.Sorted(maps.Keys(d.(oam.PropertySchemaProvider).PropertySchema())) {
			places := exposePlaces(keys[key], trait)
			if len(places) == 0 {
				continue
			}
			t.Run("expose/"+trait+"/"+key, func(t *testing.T) {
				loweredVariants(t, "expose", key, exposeLoweredType(trait), places)
			})
		}
	}
}

// The report names an expose trait's places under whichever member of the
// component holds the emitted trait, so a trait place is matched by component,
// trait and path. What the class supplies reads as rendered by the rule: the
// IngressClass name, and the namespace of the Gateway, both in platformClass.
func TestLoweringKeys_ExposeInTheReport(t *testing.T) {
	d, ok := keyedTraitRules()["expose"]
	if !ok {
		t.Fatal(`trait rule "expose" does not implement oam.LoweringKeyDeclarer`)
	}
	keys := d.LoweringKeys()
	const image = "ghcr.io/org/app:v1"
	annotations := map[string]any{"example.org/a": "b"}
	// supplied is one path of each trait that only the class can have supplied.
	supplied := map[string]string{"ingress": "platformClass.name", "httproute": "platformClass.namespace"}
	components := map[string]struct {
		typ    string
		props  map[string]any
		expose map[string]any
		member string
	}{
		"webservice": {typ: "webservice", props: map[string]any{"image": image}, member: "service"},
		"worker": {typ: "worker", props: map[string]any{"image": image},
			expose: map[string]any{"servicePort": 80}, member: "role-deployment"},
		"worker with an account": {typ: "worker", props: map[string]any{"image": image, "serviceAccountName": "existing"},
			expose: map[string]any{"servicePort": 80}, member: ""},
		"own certificate": {typ: "webservice", props: map[string]any{"image": image},
			expose: map[string]any{"certificateSecret": "own-tls"}, member: "service"},
	}
	for _, trait := range exposeRoutes {
		for _, name := range slices.Sorted(maps.Keys(components)) {
			c := components[name]
			// A Gateway class refuses an own certificate. The Secret takes an
			// entry of `tls`, and a signed one the managed entry: never both.
			_, own := c.expose["certificateSecret"]
			if own && trait == "httproute" {
				continue
			}
			unwritten := "tls"
			if own {
				unwritten = "managedTLS"
			}
			t.Run(trait+"/"+name, func(t *testing.T) {
				authored := map[string]any{"hostnames": []any{"a.example.org"}, "annotations": annotations}
				maps.Copy(authored, c.expose)
				comp := oam.Component{Name: "app", Type: c.typ, Properties: c.props,
					Traits: []oam.Trait{{Type: "expose", Properties: authored}}}
				prov, _, err := probe.RunWith(newTransformer(), []oam.Component{comp}, probe.NoPolicy(), exposeClasses(trait)...)
				if err != nil {
					t.Fatalf("transform: %v", err)
				}
				var sawSupplied bool
				for _, e := range prov.Entries {
					if e.Trait != trait && slices.Contains(exposeRoutes, e.Trait) {
						t.Errorf("the report holds %q under %q, which these classes do not lead to", e.Path, e.Trait)
					}
					if e.Trait != trait {
						continue
					}
					if e.Member != c.member {
						t.Errorf("entry %q of %q is under member %q, want %q", e.Path, e.Trait, e.Member, c.member)
					}
					if e.Path == supplied[trait] {
						sawSupplied = true
						if want := (oam.Source{Kind: oam.SourceRendered, Ref: "trait/expose@v1alpha1"}); e.Source != want {
							t.Errorf("%s = %+v, want %+v", e.Path, e.Source, want)
						}
					}
				}
				if !sawSupplied {
					t.Errorf("the report holds no %s under the %s trait", supplied[trait], trait)
				}
				// The keys whose every place of this trait holds an entry here.
				landed := append(slices.Collect(maps.Keys(c.expose)), "annotations", "class", "hostnames")
				for _, key := range landed {
					places := exposePlaces(keys[key], trait)
					if len(places) == 0 {
						t.Errorf("%q has no place on the %s trait: %v", key, trait, keys[key])
					}
					for _, p := range places {
						if p.Path == unwritten || strings.HasPrefix(p.Path, unwritten+".") {
							continue
						}
						// The entry's member is left out of the match: it was
						// checked above, and the place names none.
						var found, copied bool
						for _, e := range prov.Entries {
							if e.Component == "app" && within(reportedAt{p.Member, e.Trait, e.Path}, p) {
								found = true
								copied = copied || e.Source.Kind == oam.SourceCopied
							}
						}
						switch {
						case !found:
							t.Errorf("%q: the report holds no entry at the place %v", key, p)
						case p.Unchanged && !copied:
							t.Errorf("%q: no entry at the unchanged place %v is copied", key, p)
						}
					}
				}
			})
		}
	}
}
