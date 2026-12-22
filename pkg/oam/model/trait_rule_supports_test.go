package model_test

import (
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/model"
)

// These tests pin the `supports` check of a `kind: Trait` document (go-kure/launcher#1921): the
// rule matches the list against the type the author wrote and against the member type the trait
// lands on, `*` matches any type, and a refusal names the list.

// withSupports is the trait document of stampParts with the given spec.supports list.
func withSupports(list string) string {
	return strings.Replace(traitHeader, `["*"]`, list, 1) + stampParts
}

// webCarrier is a webservice that carries the trait. The webservice rule sends the trait to its
// role-deployment member, so the rule runs on a component of that type.
func webCarrier() []oam.Component {
	return []oam.Component{{
		Name: "web", Type: "webservice",
		Properties: map[string]any{"image": "ghcr.io/org/app:v1", "port": 8080},
		Traits:     []oam.Trait{{Type: stampType, Properties: map[string]any{}}},
	}}
}

func TestTraitSupports_Webservice(t *testing.T) {
	for _, tc := range []struct {
		name, list string
		refused    bool
	}{
		{"authored type", `[webservice]`, false},
		{"member type", `[role-deployment]`, false},
		{"any entry", `["*"]`, false},
		{"one of several", `[worker, webservice]`, false},
		{"another member of the carrier", `[service]`, true},
		{"neither type", `[worker, deployment]`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tr, _ := registeredTrait(t, withSupports(tc.list))
			_, err := objects(t, tr, webCarrier(), nil)
			if !tc.refused {
				if err != nil {
					t.Fatalf("supports %s: refused: %v", tc.list, err)
				}
				return
			}
			if err == nil {
				t.Fatalf("supports %s: accepted, want a refusal", tc.list)
			}
			list := strings.Trim(tc.list, "[]")
			for _, want := range []string{"does not support this trait", `component "web" of Component Kind "webservice" (member "role-deployment")`, "supported Component Kinds: " + list} {
				if !strings.Contains(err.Error(), want) {
					t.Fatalf("supports %s: error %q does not hold %q", tc.list, err, want)
				}
			}
		})
	}
}

// A carrier no component rule claims has one type: the message names it once.
func TestTraitSupports_CarrierNoRuleClaims(t *testing.T) {
	for _, tc := range []struct {
		list    string
		refused bool
	}{
		{`[configmap]`, false},
		{`["*"]`, false},
		{`[service]`, true},
	} {
		t.Run(tc.list, func(t *testing.T) {
			tr, _ := registeredTrait(t, withSupports(tc.list))
			_, err := objects(t, tr, stamped("orders", nil), nil)
			if !tc.refused {
				if err != nil {
					t.Fatalf("supports %s: refused: %v", tc.list, err)
				}
				return
			}
			if err == nil {
				t.Fatalf("supports %s: accepted, want a refusal", tc.list)
			}
			if want := `component "orders" of Component Kind "configmap" does not support this trait; supported Component Kinds: service`; !strings.Contains(err.Error(), want) {
				t.Fatalf("error %q does not hold %q", err, want)
			}
		})
	}
}

// A refused trait lowers to nothing: no part and no carrier trait is built.
func TestTraitSupports_RefusedEmitsNothing(t *testing.T) {
	tr, _ := registeredTrait(t, withSupports(`[service]`))
	objs, err := objects(t, tr, stamped("orders", nil), nil)
	if err == nil {
		t.Fatalf("supports [service] on a configmap: accepted")
	}
	if len(objs) != 0 {
		t.Fatalf("a refused trait left objects behind: %v", names(objs, "ConfigMap"))
	}
}

// pinRule records the two types a trait rule sees on its carrier, and emits one harmless trait.
type pinRule struct{ authored, member *string }

func (pinRule) TraitType() string { return "pin-carrier" }
func (r pinRule) LowerTrait(_ *oam.Trait, lctx oam.LoweringContext) (oam.LoweringResult, error) {
	*r.authored, *r.member = lctx.Origin.ComponentType, lctx.Component.Type
	return oam.LoweringResult{Traits: []oam.Trait{{Type: "metadata", Properties: map[string]any{"labels": map[string]any{"pin": "1"}}}}}, nil
}

// The design page read, and did not run, that a trait a component rule forwards to a member sees
// the type the author wrote in Origin.ComponentType and the member type in Component.Type. The
// supports check depends on both.
func TestTraitSupports_PinsTheTypesALoweringRuleSees(t *testing.T) {
	for _, tc := range []struct {
		name             string
		comp             oam.Component
		authored, member string
	}{
		{"forwarded to a member", webCarrier()[0], "webservice", "role-deployment"},
		{"no rule claims the carrier", oam.Component{Name: "orders", Type: "configmap", Properties: map[string]any{"data": map[string]any{"k": "v"}}}, "configmap", "configmap"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var authored, member string
			tr := expandTransformer(t)
			tr.RegisterTraitLowering(pinRule{authored: &authored, member: &member})
			tc.comp.Traits = []oam.Trait{{Type: "pin-carrier", Properties: map[string]any{}}}
			if _, err := objects(t, tr, []oam.Component{tc.comp}, nil); err != nil {
				t.Fatalf("Transform: %v", err)
			}
			if authored != tc.authored || member != tc.member {
				t.Fatalf("the rule saw authored %q and member %q, want %q and %q", authored, member, tc.authored, tc.member)
			}
		})
	}
}

// A part of a model carries the trait: the type the author wrote is the model's key, which has a
// version, and the member type is the part's own.
func TestTraitSupports_ModelPartCarrier(t *testing.T) {
	const doc = modelHeader + `    - id: cfg
      name: cfg
      type: configmap@v1
      properties:
        data:
          k: v
      traits:
        - type: ` + stampType + "\n"
	for _, tc := range []struct {
		list    string
		refused bool
	}{
		{`[webapp]`, false},
		{`[webapp.acme.example]`, false},
		{`[configmap]`, false},
		{`[service]`, true},
	} {
		t.Run(tc.list, func(t *testing.T) {
			tr, reg := registeredTrait(t, withSupports(tc.list))
			m, err := model.Load([]byte(doc))
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			if err := reg.Register(m); err != nil {
				t.Fatalf("Register: %v", err)
			}
			_, err = objects(t, tr, []oam.Component{{Name: "shop", Type: "webapp.acme.example@v1", Properties: map[string]any{}}}, nil)
			if !tc.refused {
				if err != nil {
					t.Fatalf("supports %s: refused: %v", tc.list, err)
				}
				return
			}
			if err == nil {
				t.Fatalf("supports %s: accepted, want a refusal", tc.list)
			}
			if want := `of Component Kind "webapp.acme.example@v1.0.0" (member "configmap") does not support this trait; supported Component Kinds: service`; !strings.Contains(err.Error(), want) {
				t.Fatalf("error %q does not hold %q", err, want)
			}
		})
	}
}

// A versioned type is the registry key of a model: it is matched by its name and by its short
// name, never by its version, and an empty type names nothing.
func TestTraitSupports_Match(t *testing.T) {
	for _, tc := range []struct {
		name     string
		supports []string
		types    []string
		want     bool
	}{
		{"plain type", []string{"webservice"}, []string{"webservice"}, true},
		{"plain type, other entry", []string{"worker"}, []string{"webservice"}, false},
		{"second type", []string{"role-deployment"}, []string{"webservice", "role-deployment"}, true},
		{"any entry", []string{model.SupportsAny}, []string{"webservice"}, true},
		{"any entry, no types", []string{model.SupportsAny}, []string{"", ""}, true},
		{"no types, named entry", []string{"webservice"}, []string{"", ""}, false},
		{"versioned, qualified name", []string{"redis.acme.example"}, []string{"redis.acme.example@v1.0.0", "configmap"}, true},
		{"versioned, short name", []string{"redis"}, []string{"redis.acme.example@v1.0.0", "configmap"}, true},
		{"versioned, another version spelling", []string{"redis"}, []string{"redis.acme.example@v1", "configmap"}, true},
		{"versioned, part of the qualified name", []string{"redis.acme"}, []string{"redis.acme.example@v1.0.0"}, false},
		{"versioned, the version is no name", []string{"v1.0.0"}, []string{"redis.acme.example@v1.0.0"}, false},
		{"versioned, other short name", []string{"memcached"}, []string{"redis.acme.example@v1.0.0"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := model.SupportsType(tc.supports, tc.types...); got != tc.want {
				t.Fatalf("SupportsType(%q, %q) = %v, want %v", tc.supports, tc.types, got, tc.want)
			}
		})
	}
}
