package oam

import (
	"reflect"
	"slices"
	"strings"
	"testing"
)

// What a trait rule reads of the classes and writes to the report through its
// LoweringContext (go-kure/launcher#2076).

// routeSeen is what routeProbeRule got from its context.
type routeSeen struct {
	class       ClusterClass
	classFound  bool
	issuer      ClusterClass
	issuerFound bool
	written     string // TraitAlias of the route class
	property    any    // what the class property holds
}

// routeProbeRule is a trait rule with a route class property that asks for an
// issuer class as a rule with no property for it does.
type routeProbeRule struct {
	alias string
	seen  *routeSeen
}

func (routeProbeRule) TraitType() string { return "route" }
func (routeProbeRule) PropertySchema() map[string]PropertySchema {
	return map[string]PropertySchema{"class": {Type: PropertyTypeClass, Of: []string{gatewayKind, ingressClassKind}}}
}

func (r routeProbeRule) LowerTrait(trait *Trait, lctx LoweringContext) (LoweringResult, error) {
	r.seen.class, r.seen.classFound = lctx.TraitClass("class")
	r.seen.written, r.seen.property = lctx.TraitAlias("class"), trait.Properties["class"]
	var err error
	if r.seen.issuer, r.seen.issuerFound, err = lctx.ResolveClass("issuer", []string{clusterIssuerKind}, r.alias); err != nil {
		return LoweringResult{}, err
	}
	lctx.Warnf("%d host not checked", 1)
	return LoweringResult{Components: []Component{{Name: "extra", Type: "claim", Properties: map[string]any{"who": "extra"}}}}, nil
}

func transformRoute(t *testing.T, alias string, written any, classes []ClusterClass) (routeSeen, *PolicyResult, []string, error) {
	t.Helper()
	var seen routeSeen
	var lines []string
	tr := NewTransformer(map[string]ComponentHandler{"claim": claimFillerHandler{map[string]claimSeen{}}}, map[string]TraitHandler{})
	tr.RegisterTraitLowering(routeProbeRule{alias: alias, seen: &seen})
	tr.SetWarningHandler(func(line string) { lines = append(lines, line) })
	w := makeComponent("w", "claim")
	w.Properties = map[string]any{"who": "w"}
	trait := Trait{Type: "route", Properties: map[string]any{}}
	if written != nil {
		trait.Properties["class"] = written
	}
	w.Traits = []Trait{trait}
	app := makeApp("myapp", w)
	app.APIVersion, app.Kind = SupportedAPIVersion, terminalDocumentKind
	_, res, err := tr.TransformWithPolicy(app, TransformContext{Classes: classes})
	return seen, res, lines, err
}

func TestLoweringContext_TraitClass(t *testing.T) {
	// One name for two classes: the rule needs the entry, not the name.
	gateway := ClusterClass{Name: "edge", Type: gatewayKind, Namespace: "gw", TLS: "gateway", Serves: []string{"public"}}
	ingress := ClusterClass{Name: "edge", Type: ingressClassKind, Serves: []string{"internal"}, Default: true}
	for _, tc := range []struct {
		name    string
		written any
		classes []ClusterClass
		want    ClusterClass
		found   bool
	}{
		{"an alias", "public", []ClusterClass{gateway, ingress}, gateway, true},
		{"unwritten", nil, []ClusterClass{gateway, ingress}, ingress, true},
		{"no class of the kinds", nil, nil, ClusterClass{}, false},
	} {
		seen, _, _, err := transformRoute(t, "", tc.written, tc.classes)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if seen.classFound != tc.found || !reflect.DeepEqual(seen.class, tc.want) {
			t.Errorf("%s: TraitClass = %+v, %v; want %+v, %v", tc.name, seen.class, seen.classFound, tc.want, tc.found)
		}
	}
	if c, ok := (LoweringContext{}).TraitClass("class"); ok {
		t.Errorf("an empty context gave the class %+v", c)
	}
}

// storeProbeRule is a trait rule with a property that names a class by its name.
type storeProbeRule struct {
	of   []string
	seen *routeSeen
}

func (storeProbeRule) TraitType() string { return "store" }
func (r storeProbeRule) PropertySchema() map[string]PropertySchema {
	return map[string]PropertySchema{"store": {Type: PropertyTypeString, Of: r.of}}
}

func (r storeProbeRule) LowerTrait(_ *Trait, lctx LoweringContext) (LoweringResult, error) {
	r.seen.class, r.seen.classFound = lctx.TraitClass("store")
	return LoweringResult{Components: []Component{{Name: "extra", Type: "claim", Properties: map[string]any{"who": "extra"}}}}, nil
}

func TestLoweringContext_TraitClassByName(t *testing.T) {
	aws := ClusterClass{Name: "aws", Type: clusterSecretStoreKind}
	vault := ClusterClass{Name: "vault", Type: clusterSecretStoreKind, Default: true}
	stores := []string{clusterSecretStoreKind}
	// Two Gateways may share a name in two namespaces, which a name alone
	// cannot tell apart.
	edges := []ClusterClass{
		{Name: "edge", Type: gatewayKind, Namespace: "gw", TLS: "gateway"},
		{Name: "edge", Type: gatewayKind, Namespace: "other", TLS: "gateway"},
	}
	for _, tc := range []struct {
		name    string
		of      []string
		classes []ClusterClass
		props   map[string]any
		want    ClusterClass
		refused string
	}{
		{name: "named", of: stores, classes: []ClusterClass{aws, vault}, props: map[string]any{"store": "aws"}, want: aws},
		{name: "unwritten", of: stores, classes: []ClusterClass{aws, vault}, props: map[string]any{}, want: vault},
		{name: "a name two classes carry", of: []string{gatewayKind}, classes: edges,
			props: map[string]any{"store": "edge"}, refused: "more than one"},
		{name: "two kinds", of: []string{gatewayKind, ingressClassKind}, classes: edges[:1],
			props: map[string]any{"store": "edge"}, refused: "exactly one class type"},
		{name: "a kind that is no class type", of: []string{"example.com/v1/Other"}, classes: []ClusterClass{vault},
			props: map[string]any{}, refused: "exactly one class type"},
	} {
		var seen routeSeen
		tr := NewTransformer(map[string]ComponentHandler{"claim": claimFillerHandler{map[string]claimSeen{}}}, map[string]TraitHandler{})
		tr.RegisterTraitLowering(storeProbeRule{of: tc.of, seen: &seen})
		w := makeComponent("w", "claim")
		w.Properties = map[string]any{"who": "w"}
		w.Traits = []Trait{{Type: "store", Properties: tc.props}}
		app := makeApp("myapp", w)
		app.APIVersion, app.Kind = SupportedAPIVersion, terminalDocumentKind
		_, _, err := tr.TransformWithPolicy(app, TransformContext{Classes: tc.classes})
		if tc.refused != "" {
			if err == nil || !strings.Contains(err.Error(), tc.refused) {
				t.Errorf("%s: err = %v, want it to say %s", tc.name, err, tc.refused)
			}
			continue
		}
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if !seen.classFound || !reflect.DeepEqual(seen.class, tc.want) {
			t.Errorf("%s: TraitClass = %+v, %v; want %+v", tc.name, seen.class, seen.classFound, tc.want)
		}
	}
}

func TestLoweringContext_TraitAlias(t *testing.T) {
	classes := []ClusterClass{{Name: "nginx", Type: ingressClassKind, Serves: []string{"public"}, Default: true}}
	for _, tc := range []struct {
		written any
		alias   string
	}{{"public", "public"}, {nil, ""}} {
		seen, _, _, err := transformRoute(t, "", tc.written, classes)
		if err != nil {
			t.Fatalf("written %v: %v", tc.written, err)
		}
		if seen.written != tc.alias || seen.property != "nginx" {
			t.Errorf("written %v: TraitAlias = %q beside %v, want %q beside nginx", tc.written, seen.written, seen.property, tc.alias)
		}
	}
	if alias := (LoweringContext{}).TraitAlias("class"); alias != "" {
		t.Errorf("an empty context gave the alias %q", alias)
	}
}

func TestLoweringContext_ResolveClass(t *testing.T) {
	public := ClusterClass{Name: "acme", Type: clusterIssuerKind, Serves: []string{"public"}}
	fallback := ClusterClass{Name: "office-ca", Type: clusterIssuerKind, Default: true}
	for _, tc := range []struct {
		name    string
		alias   string
		classes []ClusterClass
		want    string // the class, "" for none
		how     ClassHow
		warned  string
		refused string
	}{
		{name: "served", alias: "public", classes: []ClusterClass{public, fallback}, want: "acme", how: ClassServes},
		{name: "the default stands in", alias: "internal", classes: []ClusterClass{public, fallback}, want: "office-ca", how: ClassFellBack,
			warned: `no ClusterIssuer class of the Cluster Profile serves "internal"; the default class "office-ca" stands in`},
		{name: "no default to stand in", alias: "internal", classes: []ClusterClass{public}, how: ClassFellBack,
			warned: "the profile has no default class, so none is named"},
		{name: "public never falls back", alias: "public", classes: []ClusterClass{fallback}, refused: `serves "public"`},
		// An alias is held to the list as a class property's is.
		{name: "an alias in the wrong case", alias: "Public", classes: []ClusterClass{public, fallback}, refused: `write "public"`},
		{name: "no alias of the kinds", alias: "nope", classes: []ClusterClass{public, fallback}, refused: "unknown class alias"},
		{name: "no alias", classes: []ClusterClass{public, fallback}, want: "office-ca", how: ClassDefaulted},
		{name: "no alias and no default", classes: []ClusterClass{public}},
		// The cluster has no class of the kinds at all: the rule decides what
		// that means, also for an alias that never falls back.
		{name: "no class of the kinds", alias: "public", classes: []ClusterClass{{Name: "standard", Type: storageClassKind, Default: true}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			seen, res, lines, err := transformRoute(t, tc.alias, nil, tc.classes)
			if tc.refused != "" {
				if err == nil || !strings.Contains(err.Error(), tc.refused) {
					t.Fatalf("err = %v, want it to say %s", err, tc.refused)
				}
				return
			}
			if err != nil {
				t.Fatalf("TransformWithPolicy: %v", err)
			}
			if seen.issuer.Name != tc.want || seen.issuerFound != (tc.want != "") {
				t.Errorf("ResolveClass = %q, %v; want %q", seen.issuer.Name, seen.issuerFound, tc.want)
			}
			var reported []ClassResolution
			for _, r := range res.Classes {
				if r.Path == "issuer" {
					reported = append(reported, r)
				}
			}
			var want []ClassResolution
			if tc.how != "" {
				want = []ClassResolution{{Component: "w", Trait: "route", Path: "issuer", Alias: tc.alias, Kind: clusterIssuerKind, Class: tc.want, How: tc.how}}
			}
			if !reflect.DeepEqual(reported, want) {
				t.Errorf("reported %+v, want %+v", reported, want)
			}
			fellBack := slices.DeleteFunc(slices.Clone(lines), func(l string) bool { return !strings.Contains(l, "ClusterIssuer") })
			switch {
			case tc.warned == "" && len(fellBack) != 0:
				t.Errorf("report lines %v, want none of the issuer", fellBack)
			case tc.warned != "" && (len(fellBack) != 1 || !strings.HasPrefix(fellBack[0], `component "w" trait "route": `) || !strings.Contains(fellBack[0], tc.warned)):
				t.Errorf("report lines %v, want one naming the trait and saying %q", fellBack, tc.warned)
			}
		})
	}
}

func TestLoweringContext_ResolveClassDirect(t *testing.T) {
	classes := []ClusterClass{
		{Name: "standard", Type: storageClassKind, Default: true},
		{Name: "office-ca", Type: clusterIssuerKind, Default: true},
		{Name: "vault", Type: clusterSecretStoreKind, Default: true},
	}
	var lines []string
	l := LoweringContext{warn: func(line string) { lines = append(lines, line) }}.WithClasses(classes)

	// Two property sets have two defaults: no answer would be the right one.
	for _, kinds := range [][]string{{storageClassKind, clusterIssuerKind}, {"example.com/v1/Other"}, nil} {
		if c, ok, err := l.ResolveClass("p", kinds, ""); err == nil || !strings.Contains(err.Error(), "one property set") {
			t.Errorf("ResolveClass(%v) = %+v, %v, %v; want a refusal", kinds, c, ok, err)
		}
	}
	// A store takes no alias, and its default is still there to take.
	if c, ok, err := l.ResolveClass("p", []string{clusterSecretStoreKind}, ""); err != nil || !ok || c.Name != "vault" {
		t.Errorf("the default store = %+v, %v, %v; want vault", c, ok, err)
	}
	// A WithClasses copy reports nothing: its classes are not the profile's.
	if c, ok, err := l.ResolveClass("p", []string{clusterIssuerKind}, "internal"); err != nil || !ok || c.Name != "office-ca" {
		t.Errorf("internal = %+v, %v, %v; want office-ca", c, ok, err)
	}
	if len(lines) != 0 {
		t.Errorf("the copy reported %v", lines)
	}
}

func TestLoweringContext_Warnf(t *testing.T) {
	_, _, lines, err := transformRoute(t, "", nil, nil)
	if err != nil {
		t.Fatalf("TransformWithPolicy: %v", err)
	}
	if want := `component "w" trait "route": 1 host not checked`; !slices.Contains(lines, want) {
		t.Errorf("report lines %v, want %q", lines, want)
	}
	// A context no transform made has nowhere to write to.
	LoweringContext{}.Warnf("nothing")
}
