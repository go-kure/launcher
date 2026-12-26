package kurel

import (
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"

	"k8s.io/client-go/kubernetes/scheme"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/jsonschema"
)

// The platform needs a built-in declares are the API groups its output needs the
// platform to serve (oam.ContractMetadata.PlatformNeeds, go-kure/launcher#2035).
// The one list of declarations is platformNeedsByKind in
// pkg/oam/builtin/components; these tests tie it to what the built-ins emit, in
// both directions, so a kind that emits a custom resource of a group it does not
// declare fails, and so does a declaration the kind does not emit.
//
// A trait declares its groups the same way (go-kure/launcher#2036), and
// Transformer.platformNeeds reads the traits of each lowered component beside the
// component's own; TestBuiltins_TraitPlatformNeedsFollowWhatTheyEmit ties them to
// what each trait adds to its host's output, with the same base-group test.

// fluxBaseGroups are the Flux API groups. A launcher package is delivered
// through Flux, so Flux is part of the base a package assumes, like core
// Kubernetes: no kind declares them, and these tests read them as base, not as
// missing.
var fluxBaseGroups = map[string]bool{
	"source.toolkit.fluxcd.io":       true,
	"helm.toolkit.fluxcd.io":         true,
	"kustomize.toolkit.fluxcd.io":    true,
	"notification.toolkit.fluxcd.io": true,
	"image.toolkit.fluxcd.io":        true, // image reflector and image automation
	"source.extensions.fluxcd.io":    true, // artifactgenerator (source-watcher)
	"fluxcd.controlplane.io":         true, // Flux Operator
}

// isBaseGroup reports whether a package may assume the group without declaring
// it: the groups the Kubernetes API server itself serves (client-go's scheme,
// plus the two it leaves out) and the Flux groups.
func isBaseGroup(group string) bool {
	switch group {
	case "", "apiextensions.k8s.io", "apiregistration.k8s.io":
		return true
	}
	return scheme.Scheme.IsGroupRegistered(group) || fluxBaseGroups[group]
}

// objectGroup is the API group of an emitted document: "" for a core object.
func objectGroup(doc map[string]any) string {
	apiVersion, _ := doc["apiVersion"].(string)
	group, _, versioned := strings.Cut(apiVersion, "/")
	if !versioned {
		return ""
	}
	return group
}

// customGroups is the sorted set of the groups of docs that are not base.
func customGroups(docs []map[string]any) []string {
	set := map[string]bool{}
	for _, doc := range docs {
		if g := objectGroup(doc); !isBaseGroup(g) {
			set[g] = true
		}
	}
	return slices.Sorted(maps.Keys(set))
}

// declaredGroups is the sorted set of capabilities a built-in declares.
func declaredGroups(meta oam.ContractMetadata) []string {
	set := map[string]bool{}
	for _, need := range meta.PlatformNeeds {
		set[need.Capability] = true
	}
	return slices.Sorted(maps.Keys(set))
}

// TestBuiltins_BaseGroupsAreRead pins the base test on the groups it must tell
// apart, so a scheme that gains or loses one is seen here and not as a wrong
// declaration somewhere else.
func TestBuiltins_BaseGroupsAreRead(t *testing.T) {
	for group, want := range map[string]bool{
		"": true, "apps": true, "batch": true, "rbac.authorization.k8s.io": true,
		"networking.k8s.io": true, "admissionregistration.k8s.io": true,
		"apiextensions.k8s.io": true, "apiregistration.k8s.io": true,
		"source.toolkit.fluxcd.io": true, "helm.toolkit.fluxcd.io": true,
		"gateway.networking.k8s.io": false, "cert-manager.io": false, "postgresql.cnpg.io": false,
		"monitoring.coreos.com": false, "cilium.io": false,
	} {
		if got := isBaseGroup(group); got != want {
			t.Errorf("isBaseGroup(%q) = %t, want %t", group, got, want)
		}
	}
}

// TestBuiltins_ComponentPlatformNeedsFollowWhatTheyEmit renders the fixture of
// every component type (componentLabelFixtures, complete against the registries)
// and requires the type to declare exactly the custom groups the output holds: a
// kind declares the one group of its object, and none where the object is a base
// kind. A rule declares the groups of the kinds it may lower into
// (TestBuiltins_RulePlatformNeedsAreTheirTargets). The four types whose emitted
// object depends on their input declare none, by name.
func TestBuiltins_ComponentPlatformNeedsFollowWhatTheyEmit(t *testing.T) {
	contracts := NewBuiltinTransformer().HandlerContracts().Components
	rules := builtinComponentLoweringRules()
	for _, typ := range slices.Sorted(maps.Keys(componentLabelFixtures)) {
		t.Run(typ, func(t *testing.T) {
			meta, ok := contracts[typ]
			if !ok {
				t.Fatalf("component type %q has a fixture and no published contract", typ)
			}
			got := declaredGroups(meta)
			if reason, input := noObjectNameTypes[typ]; input {
				// The emitted object is whatever the input authors.
				if len(got) != 0 {
					t.Errorf("%s emits what its input authors (%s) and declares %v, want none", typ, reason, got)
				}
				return
			}
			if loweringOnlyTypes[typ] {
				// A member the role rules lower into: a Deployment, a built-in Kubernetes kind.
				if len(got) != 0 {
					t.Errorf("%s declares %v, want none", typ, got)
				}
				return
			}
			fx := componentLabelFixtures[typ]
			name, props := fx.directly(t, "widget")
			emitted := customGroups(renderLabelInvariant(t, labelInvariantApp(name, typ, props, "", nil)))
			if _, isRule := rules[typ]; isRule {
				// A rule declares the superset of what it may emit: the one
				// fixture emits some of it, never more.
				for _, g := range emitted {
					if !slices.Contains(got, g) {
						t.Errorf("rule %s emits a %s object and declares %v", typ, g, got)
					}
				}
				return
			}
			if !slices.Equal(got, emitted) {
				t.Errorf("%s declares platform needs %v, its output holds custom resources of %v", typ, got, emitted)
			}
			for _, need := range meta.PlatformNeeds {
				if need.When != "" {
					t.Errorf("%s declares %q only when %q; a kind's one group is always needed", typ, need.Capability, need.When)
				}
			}
		})
	}
}

// TestBuiltins_RulePlatformNeedsAreTheirTargets: a lowering rule declares what
// the kinds it lowers into declare, nothing more and nothing less, so a rule that
// lowers into a kind needing a group needs it too (postgresql, tls-certificate).
// A target type that is a trait is left out here:
// TestBuiltins_TraitRulePlatformNeedsAreTheirTargets reads the trait rules.
func TestBuiltins_RulePlatformNeedsAreTheirTargets(t *testing.T) {
	contracts := NewBuiltinTransformer().HandlerContracts().Components
	for _, name := range slices.Sorted(maps.Keys(builtinComponentLoweringRules())) {
		rule := builtinComponentLoweringRules()[name]
		declarer, ok := rule.(oam.LoweringTargetDeclarer)
		if !ok {
			t.Errorf("rule %q does not declare its targets", name)
			continue
		}
		union := map[string]bool{}
		for _, target := range declarer.LoweringTargets().ComponentTypes {
			meta, ok := contracts[target]
			if !ok {
				t.Errorf("rule %q lowers into %q, which publishes no contract", name, target)
				continue
			}
			for _, g := range declaredGroups(meta) {
				union[g] = true
			}
		}
		want := slices.Sorted(maps.Keys(union))
		if got := declaredGroups(contracts[name]); !slices.Equal(got, want) {
			t.Errorf("rule %q declares platform needs %v, the kinds it lowers into declare %v", name, got, want)
		}
	}
}

// TestBuiltins_TraitPlatformNeedsFollowWhatTheyEmit renders every trait fixture
// (traitLabelFixtures, complete against the registries) on its host and on the
// host alone, and requires the trait to declare exactly the custom groups it adds
// to the host's output: the custom resource a trait emits is of one group it
// declares, and a trait whose objects are of a base group declares none. A trait
// rule declares the superset of what it may lower into
// (TestBuiltins_TraitRulePlatformNeedsAreTheirTargets), so the one render only has
// to stay inside it.
func TestBuiltins_TraitPlatformNeedsFollowWhatTheyEmit(t *testing.T) {
	contracts := NewBuiltinTransformer().HandlerContracts().Traits
	rules := builtinTraitLoweringRules()
	for _, trait := range slices.Sorted(maps.Keys(traitLabelFixtures)) {
		t.Run(trait, func(t *testing.T) {
			meta, ok := contracts[trait]
			if !ok {
				t.Fatalf("trait type %q has a fixture and no published contract", trait)
			}
			got := declaredGroups(meta)
			fx := traitLabelFixtures[trait]
			host, hostProps := fx.host, fx.hostProps
			if host == "" {
				host, hostProps = webserviceHost()
			}
			emitted := traitAddedGroups(t, host, hostProps, trait, fx.props)
			if _, isRule := rules[trait]; isRule {
				for _, g := range emitted {
					if !slices.Contains(got, g) {
						t.Errorf("rule %s adds a %s object and declares %v", trait, g, got)
					}
				}
				return
			}
			if !slices.Equal(got, emitted) {
				t.Errorf("%s declares platform needs %v, its output adds custom resources of %v", trait, got, emitted)
			}
			for _, need := range meta.PlatformNeeds {
				// The secret trait writes its ExternalSecret only where the
				// profile has a secret store (TestSecretTrait_NoStore).
				if need.When != "" && trait != "secret" {
					t.Errorf("%s declares %q only when %q; a trait's one group is always needed", trait, need.Capability, need.When)
				}
			}
		})
	}
}

// traitAddedGroups is the custom groups the render of a trait on its host holds
// beyond the render of the host alone.
func traitAddedGroups(t *testing.T, host string, hostProps map[string]any, trait string, traitProps map[string]any) []string {
	t.Helper()
	const name = "widget"
	alone := customGroups(renderLabelInvariant(t, labelInvariantApp(name, host, hostProps, "", nil)))
	with := customGroups(renderLabelInvariant(t, labelInvariantApp(name, host, hostProps, trait, traitProps)))
	return slices.DeleteFunc(with, func(g string) bool { return slices.Contains(alone, g) })
}

// TestBuiltins_TraitOptionalObjectsAreDeclared: the objects a trait writes only
// for one property are of the group it declares for every use, so the second
// object of volsync (a ReplicationDestination, with restore) and the rule of
// monitoring (a VMRule, with alerts) need no group of their own.
func TestBuiltins_TraitOptionalObjectsAreDeclared(t *testing.T) {
	contracts := NewBuiltinTransformer().HandlerContracts().Traits
	volsync := traitLabelFixtures["volsync"]
	restore := maps.Clone(volsync.props)
	restore["restore"] = map[string]any{"capacity": "10Gi"}
	webHost, webProps := webserviceHost()
	for _, tc := range []struct {
		trait, kind string
		host        string
		hostProps   map[string]any
		props       map[string]any
	}{
		{"volsync", "ReplicationDestination", volsync.host, volsync.hostProps, restore},
		{"monitoring", "VMRule", webHost, webProps, map[string]any{"rules": []any{map[string]any{
			"name": "alerts", "rules": []any{map[string]any{"alert": "Down", "expr": "up == 0"}}}}}},
	} {
		t.Run(tc.trait+" "+tc.kind, func(t *testing.T) {
			declared := declaredGroups(contracts[tc.trait])
			docs := renderLabelInvariant(t, labelInvariantApp("widget", tc.host, tc.hostProps, tc.trait, tc.props))
			var found bool
			for _, d := range docs {
				if d["kind"] != tc.kind {
					continue
				}
				found = true
				if g := objectGroup(d); !slices.Contains(declared, g) {
					t.Errorf("%s emits a %s of group %q and declares %v", tc.trait, tc.kind, g, declared)
				}
			}
			if !found {
				t.Fatalf("the render holds no %s", tc.kind)
			}
		})
	}
}

// customKinds adds to set each document of docs whose group is not base, as
// group/version/Kind.
func customKinds(set map[string]bool, docs []map[string]any) {
	for _, doc := range docs {
		if !isBaseGroup(objectGroup(doc)) {
			apiVersion, _ := doc["apiVersion"].(string)
			kind, _ := doc["kind"].(string)
			set[apiVersion+"/"+kind] = true
		}
	}
}

// declaredKinds is the sorted set of the API kinds a built-in declares.
func declaredKinds(meta oam.ContractMetadata) []string {
	set := map[string]bool{}
	for _, need := range meta.PlatformNeeds {
		for _, kind := range need.Kinds {
			set[kind] = true
		}
	}
	return slices.Sorted(maps.Keys(set))
}

// TestBuiltins_TraitPlatformKindsAreWhatTheyEmit holds the API kinds each trait
// declares to the custom resources it can write, in both directions: the kinds
// its renders add to the host's output are exactly the declared ones. A render
// writes one choice, so the traits with a second object have a render for it. A
// trait rule declares a superset, held to its targets instead.
func TestBuiltins_TraitPlatformKindsAreWhatTheyEmit(t *testing.T) {
	contracts := NewBuiltinTransformer().HandlerContracts().Traits
	rules := builtinTraitLoweringRules()
	webHost, webProps := webserviceHost()
	workerProps := map[string]any{"image": "example.com/app:1"}
	volsync := traitLabelFixtures["volsync"]
	restore := maps.Clone(volsync.props)
	restore["restore"] = map[string]any{"capacity": "10Gi"}
	type render struct {
		host      string
		hostProps map[string]any
		props     map[string]any
	}
	more := map[string][]render{
		"volsync": {{volsync.host, volsync.hostProps, restore}},
		"monitoring": {
			{webHost, webProps, map[string]any{"rules": []any{map[string]any{
				"name": "alerts", "rules": []any{map[string]any{"alert": "Down", "expr": "up == 0"}}}}}},
			// A host with no Service is scraped through its pods.
			{"worker", workerProps, map[string]any{"port": 9090}},
		},
	}
	for _, trait := range slices.Sorted(maps.Keys(traitLabelFixtures)) {
		if _, isRule := rules[trait]; isRule {
			continue
		}
		t.Run(trait, func(t *testing.T) {
			fx := traitLabelFixtures[trait]
			first := render{fx.host, fx.hostProps, fx.props}
			if first.host == "" {
				first.host, first.hostProps = webHost, webProps
			}
			emitted := map[string]bool{}
			for _, r := range append([]render{first}, more[trait]...) {
				alone, with := map[string]bool{}, map[string]bool{}
				customKinds(alone, renderLabelInvariant(t, labelInvariantApp("widget", r.host, r.hostProps, "", nil)))
				customKinds(with, renderLabelInvariant(t, labelInvariantApp("widget", r.host, r.hostProps, trait, r.props)))
				for kind := range with {
					if !alone[kind] {
						emitted[kind] = true
					}
				}
			}
			got, want := declaredKinds(contracts[trait]), slices.Sorted(maps.Keys(emitted))
			if !slices.Equal(got, want) {
				t.Errorf("%s declares the kinds %v, its renders add %v", trait, got, want)
			}
		})
	}
	for name, rule := range rules {
		declarer, ok := rule.(oam.LoweringTargetDeclarer)
		if !ok {
			continue // TestBuiltins_TraitRulePlatformNeedsAreTheirTargets fails on it
		}
		union := map[string]bool{}
		for _, target := range declarer.LoweringTargets().TraitTypes {
			for _, kind := range declaredKinds(contracts[target]) {
				union[kind] = true
			}
		}
		if got, want := declaredKinds(contracts[name]), slices.Sorted(maps.Keys(union)); !slices.Equal(got, want) {
			t.Errorf("trait rule %q declares the kinds %v, the traits it lowers into declare %v", name, got, want)
		}
	}
}

// TestBuiltinTransformer_CanFill: what a profile lacks for a built-in trait
// (go-kure/launcher#2074).
func TestBuiltinTransformer_CanFill(t *testing.T) {
	const storageClass = "storage.k8s.io/v1/StorageClass"
	tr := NewBuiltinTransformer()
	classed := oam.ClusterProfileSpec{Classes: []oam.ClusterClass{{Name: "gp3", Type: storageClass}}}
	monitored := oam.ClusterProfileSpec{APIs: []string{"operator.victoriametrics.com"}}
	for name, tc := range map[string]struct {
		trait   string
		profile oam.ClusterProfileSpec
		want    []oam.FillGap
	}{
		"pvc without a StorageClass class": {"pvc", oam.ClusterProfileSpec{APIs: []string{"storage.k8s.io"}},
			[]oam.FillGap{{Property: "class", Kinds: []string{storageClass}}}},
		"pvc with one": {"pvc", classed, nil},
		"monitoring without its API": {"monitoring", classed, []oam.FillGap{
			{Capability: "operator.victoriametrics.com", Kinds: []string{"operator.victoriametrics.com/v1beta1/VMPodScrape"}},
			{Capability: "operator.victoriametrics.com", Kinds: []string{"operator.victoriametrics.com/v1beta1/VMRule"}},
			{Capability: "operator.victoriametrics.com", Kinds: []string{"operator.victoriametrics.com/v1beta1/VMServiceScrape"}},
		}},
		"monitoring with its API": {"monitoring", monitored, nil},
		// Each kind is asked for by itself: one exact entry serves one of the three.
		"monitoring with one of its kinds": {"monitoring", oam.ClusterProfileSpec{APIs: []string{"operator.victoriametrics.com/v1beta1/VMServiceScrape"}}, []oam.FillGap{
			{Capability: "operator.victoriametrics.com", Kinds: []string{"operator.victoriametrics.com/v1beta1/VMPodScrape"}},
			{Capability: "operator.victoriametrics.com", Kinds: []string{"operator.victoriametrics.com/v1beta1/VMRule"}},
		}},
		// expose fills its class from either of two types; the need of its API
		// group holds for one of them and is not asked for.
		"expose on an empty profile": {"expose", oam.ClusterProfileSpec{}, []oam.FillGap{{Property: "class", Kinds: []string{
			"gateway.networking.k8s.io/v1/Gateway", "networking.k8s.io/v1/IngressClass"}}}},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := tr.CanFill(tc.trait, tc.profile)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("CanFill(%q) = %+v, want %+v", tc.trait, got, tc.want)
			}
		})
	}
	// Every name an application may write for the trait answers: the short name
	// above, and the identity a published schema names it by.
	id, err := tr.ResolveTraitType("pvc")
	if err != nil {
		t.Fatal(err)
	}
	for _, written := range []string{id.String(), id.Name} {
		got, err := tr.CanFill(written, oam.ClusterProfileSpec{})
		if err != nil || len(got) != 1 || got[0].Property != "class" {
			t.Errorf("CanFill(%q) = %+v, %v, want the class gap of pvc", written, got, err)
		}
	}
	for _, unknown := range []string{"nosuch", "nosuch@v1", "pvc@v9"} {
		if _, err := tr.CanFill(unknown, classed); err == nil {
			t.Errorf("CanFill(%q) answers for a trait type that is not registered", unknown)
		}
	}
}

// TestBuiltinTransform_TraitSchemasPublishTheirAPIKinds: a trait's exported
// schema carries the API kinds it can write outside Kubernetes' own groups, and
// has no key where there is none or its only need is of one use.
func TestBuiltinTransform_TraitSchemasPublishTheirAPIKinds(t *testing.T) {
	all, err := jsonschema.Types(NewBuiltinTransformer())
	if err != nil {
		t.Fatal(err)
	}
	for trait, want := range map[string]any{
		"monitoring": []any{
			"operator.victoriametrics.com/v1beta1/VMPodScrape",
			"operator.victoriametrics.com/v1beta1/VMRule",
			"operator.victoriametrics.com/v1beta1/VMServiceScrape",
		},
		"expose": nil,
		"pvc":    nil,
	} {
		schema, found := all.Traits[trait]
		if !found {
			t.Fatalf("no schema for the trait %s", trait)
		}
		// A trait with no kinds has no key at all, not a key holding null.
		got, stated := schema[jsonschema.KeyAPIKinds]
		if stated != (want != nil) || !reflect.DeepEqual(got, want) {
			t.Errorf("%s: %s = %v (stated %t), want %v", trait, jsonschema.KeyAPIKinds, got, stated, want)
		}
	}
}

// TestBuiltins_TraitRulePlatformNeedsAreTheirTargets: a trait lowering rule
// declares what the trait types it lowers into declare, nothing more and nothing
// less, so `expose` needs the Gateway API group that its httproute target does,
// though a cluster that exposes through an IngressClass never emits it. The report of
// an application reads the lowered traits, so it stays exact per input.
func TestBuiltins_TraitRulePlatformNeedsAreTheirTargets(t *testing.T) {
	contracts := NewBuiltinTransformer().HandlerContracts().Traits
	for _, name := range slices.Sorted(maps.Keys(builtinTraitLoweringRules())) {
		declarer, ok := builtinTraitLoweringRules()[name].(oam.LoweringTargetDeclarer)
		if !ok {
			t.Errorf("trait rule %q does not declare its targets", name)
			continue
		}
		union := map[string]bool{}
		for _, target := range declarer.LoweringTargets().TraitTypes {
			meta, ok := contracts[target]
			if !ok {
				t.Errorf("trait rule %q lowers into %q, which publishes no contract", name, target)
				continue
			}
			for _, g := range declaredGroups(meta) {
				union[g] = true
			}
		}
		want := slices.Sorted(maps.Keys(union))
		if got := declaredGroups(contracts[name]); !slices.Equal(got, want) {
			t.Errorf("trait rule %q declares platform needs %v, the traits it lowers into declare %v", name, got, want)
		}
	}
	// The rule's need is a superset: only the gateway target emits it, and the
	// contract says so in its When, which the trait itself leaves empty.
	needs := contracts["expose"].PlatformNeeds
	if len(needs) != 1 || needs[0].When != "a Gateway class" {
		t.Errorf("expose declares platform needs %+v, want the Gateway API group once, with When %q", needs, "a Gateway class")
	}
}

// TestBuiltinTransform_TraitPlatformNeeds: a real build reports the need of a
// trait beside its component's (go-kure/launcher#2036), once where both declare
// it, and none for a trait of a base group.
func TestBuiltinTransform_TraitPlatformNeeds(t *testing.T) {
	const header = `apiVersion: launcher.gokure.dev/v1alpha1
kind: Application
metadata:
  name: shop
  namespace: shop
spec:
  components:
    - name: api
      type: webservice
      properties:
        image: ghcr.io/example/api:v1.0.0
        port: 9090
`
	const route = `        - type: httproute
          properties:
            parentRefs:
              - name: gw
            rules:
              - backendRefs:
                  - name: api
                    port: 9090
`
	tests := []struct {
		name string
		app  string
		want []string
	}{
		{name: "no trait", app: header, want: nil},
		{name: "a trait of a custom group", app: header + "      traits:\n" + route, want: []string{"gateway.networking.k8s.io"}},
		{
			name: "a trait of a base group",
			app:  header + "      traits:\n        - type: configmap\n          properties:\n            name: cfg\n            data:\n              K: v\n",
			want: nil,
		},
		{
			// The httproute component and the httproute trait declare one group.
			name: "the group a component and its trait both declare",
			app: header + "      traits:\n" + route +
				"    - name: web-route\n      type: httproute\n      properties:\n        parentRefs:\n          - name: gw\n        hostnames: [web.example.com]\n        rules:\n          - backendRefs:\n              - name: api\n                port: 9090\n",
			want: []string{"gateway.networking.k8s.io"},
		},
		{
			name: "a trait group beside a component group",
			app: header + "      traits:\n" + route +
				"    - name: db\n      type: postgresql\n      properties:\n        replicas: 1\n",
			want: []string{"gateway.networking.k8s.io", "postgresql.cnpg.io"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, result, err := transformWithBuiltins(t, tc.app)
			if err != nil {
				t.Fatalf("transforming: %v", err)
			}
			if !slices.Equal(result.PlatformNeeds, tc.want) {
				t.Errorf("PlatformNeeds = %#v, want %#v", result.PlatformNeeds, tc.want)
			}
		})
	}
}
