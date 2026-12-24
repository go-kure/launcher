package model_test

import (
	"encoding/json"
	"errors"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/go-kure/kure/pkg/stack"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/model"
)

// These tests pin the lowering rule of a `kind: Trait` document and its registration
// (go-kure/launcher#1920): a trait registers as a trait lowering rule, lowers on the component
// that carries it, and its identity is identity-only.

const (
	traitHeader = "apiVersion: launcher.gokure.dev/v1alpha1\nkind: Trait\nmetadata:\n  name: stamp.acme.example\n  version: v1\nspec:\n  supports: [\"*\"]\n"
	stampType   = "stamp.acme.example@v1"
	// stampParts is a component part that reads self and a carrier trait that stamps the carrier.
	stampParts = `  inputs:
    tier:
      type: string
      default: web
  components:
    - id: extra
      name: extra
      type: configmap@v1
      properties:
        data:
          app: "${ self.selector['gokure.dev/component'] }"
          carrier: "${ self.name }"
  carrierTraits:
    - id: stamp
      type: metadata.launcher.gokure.dev@v1
      properties:
        labels:
          tier: "${ inputs.tier }"
`
)

// registeredTrait returns a Transformer that holds the trait in doc, registered through a Registry.
func registeredTrait(t *testing.T, doc string) (*oam.Transformer, *model.Registry) {
	t.Helper()
	tr := expandTransformer(t)
	reg := model.NewRegistry(tr)
	tt, err := model.LoadTrait([]byte(doc))
	if err != nil {
		t.Fatalf("LoadTrait: %v", err)
	}
	if err := reg.RegisterTrait(tt); err != nil {
		t.Fatalf("RegisterTrait: %v", err)
	}
	return tr, reg
}

// stamped is a configmap component named name that carries the trait.
func stamped(name string, props map[string]any) []oam.Component {
	return []oam.Component{{
		Name: name, Type: "configmap@v1",
		Properties: map[string]any{"data": map[string]any{"k": "v"}},
		Traits:     []oam.Trait{{Type: stampType, Properties: props}},
	}}
}

func TestTraitRule_EmitsComponentAndTrait(t *testing.T) {
	tr, _ := registeredTrait(t, traitHeader+stampParts)
	objs := objectsOK(t, tr, stamped("orders", nil), nil)
	extra, ok := objs[[2]string{"ConfigMap", "orders-extra"}]
	if !ok {
		t.Fatalf("the trait emitted no ConfigMap named orders-extra: %v", names(objs, "ConfigMap"))
	}
	if got := prop(t, extra, "data", "carrier"); got != "orders" {
		t.Fatalf("self.name = %v, want the carrier's name orders", got)
	}
	// The carrier trait is the metadata trait: it stamps the carrier's own object.
	carrier, ok := objs[[2]string{"ConfigMap", "orders"}]
	if !ok {
		t.Fatalf("the carrier's ConfigMap is missing: %v", names(objs, "ConfigMap"))
	}
	if got := prop(t, carrier, "metadata", "labels", "tier"); got != "web" {
		t.Fatalf("carrier label tier = %v, want the input's default web", got)
	}
}

func TestTraitRule_InputOverridesTheDefault(t *testing.T) {
	tr, _ := registeredTrait(t, traitHeader+stampParts)
	objs := objectsOK(t, tr, stamped("orders", map[string]any{"tier": "db"}), nil)
	if got := prop(t, objs[[2]string{"ConfigMap", "orders"}], "metadata", "labels", "tier"); got != "db" {
		t.Fatalf("carrier label tier = %v, want db", got)
	}
}

// self.selector holds the labels that the carrier's objects carry, the component label in the
// shortened form for a name over 63 characters.
func TestTraitRule_SelectorForALongName(t *testing.T) {
	tr, _ := registeredTrait(t, traitHeader+stampParts)
	for _, name := range []string{"orders", strings.Repeat("a", 70)} {
		t.Run(strconv.Itoa(len(name)), func(t *testing.T) {
			objs := objectsOK(t, tr, stamped(name, nil), nil)
			want := oam.ComponentLabelValue(name)
			if len(name) > 63 && want == name {
				t.Fatalf("the label value of a %d-character name is not shortened", len(name))
			}
			extra := objs[[2]string{"ConfigMap", name + "-extra"}]
			if extra == nil {
				t.Fatalf("no ConfigMap %s-extra: %v", name, names(objs, "ConfigMap"))
			}
			if got := prop(t, extra, "data", "app"); got != want {
				t.Fatalf("self.selector component = %v, want %s", got, want)
			}
			if got := prop(t, objs[[2]string{"ConfigMap", name}], "metadata", "labels", "gokure.dev/component"); got != want {
				t.Fatalf("the carrier's component label is %v, want %s, the value self.selector gives", got, want)
			}
		})
	}
}

// A model reads self.selector as a trait does.
func TestScope_SelectorInModels(t *testing.T) {
	m, err := model.Load([]byte(modelHeader + `
    - id: cfg
      name: cfg
      type: configmap@v1
      properties:
        data:
          app: "${ self.selector['gokure.dev/component'] }"
`))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if _, err := model.Compile(m); err != nil {
		t.Fatalf("Compile of a model that reads self.selector: %v", err)
	}
}

// The capability binding of the trait's Trait Kind merges into its inputs as the engine does
// for any trait rule (decision 7 of the design page).
func TestTraitRule_CapabilityBinding(t *testing.T) {
	const reserved = `  inputs:
    host:
      type: string
      required: true
      platformReserved: true
  components:
    - id: extra
      name: extra
      type: configmap@v1
      properties:
        data:
          host: "${ inputs.host }"
`
	const required = `  inputs:
    note:
      type: string
      required: true
  components:
    - id: extra
      name: extra
      type: configmap@v1
      properties:
        data:
          note: "${ inputs.note }"
`
	// A binding is keyed by the type the trait is registered under, which is its identity with the
	// version in the canonical form (Trait.Key): the engine matches no other spelling.
	bound := func(rendering map[string]any) map[string]oam.CapabilityBinding {
		return map[string]oam.CapabilityBinding{"stamp.acme.example@v1.0.0": {Rendering: rendering}}
	}
	for _, tc := range []struct {
		name  string
		body  string
		props map[string]any
		caps  map[string]oam.CapabilityBinding
		want  func(*testing.T, map[[2]string]map[string]any, error)
	}{
		{"reserved input authored is refused", reserved, map[string]any{"host": "a.example"}, bound(map[string]any{"host": "p.example"}),
			func(t *testing.T, _ map[[2]string]map[string]any, err error) {
				if !errors.Is(err, oam.ErrPlatformReserved) {
					t.Fatalf("want ErrPlatformReserved, got %v", err)
				}
			}},
		{"reserved input from the profile is accepted", reserved, nil, bound(map[string]any{"host": "p.example"}),
			func(t *testing.T, objs map[[2]string]map[string]any, err error) {
				if err != nil {
					t.Fatalf("Transform: %v", err)
				}
				if got := prop(t, objs[[2]string{"ConfigMap", "orders-extra"}], "data", "host"); got != "p.example" {
					t.Fatalf("host = %v, want the profile's value", got)
				}
			}},
		{"reserved input given by neither is refused", reserved, nil, nil,
			func(t *testing.T, _ map[[2]string]map[string]any, err error) {
				if err == nil || !strings.Contains(err.Error(), "host") {
					t.Fatalf("want a refusal naming host, got %v", err)
				}
			}},
		{"no binding runs on the authored inputs", required, map[string]any{"note": "n"}, nil,
			func(t *testing.T, objs map[[2]string]map[string]any, err error) {
				if err != nil {
					t.Fatalf("Transform: %v", err)
				}
				if got := prop(t, objs[[2]string{"ConfigMap", "orders-extra"}], "data", "note"); got != "n" {
					t.Fatalf("note = %v, want the authored value", got)
				}
			}},
		{"a top-level required key is checked after the merge", required, nil, bound(map[string]any{"note": "from-profile"}),
			func(t *testing.T, objs map[[2]string]map[string]any, err error) {
				if err != nil {
					t.Fatalf("a required key the profile supplies is refused: %v", err)
				}
				if got := prop(t, objs[[2]string{"ConfigMap", "orders-extra"}], "data", "note"); got != "from-profile" {
					t.Fatalf("note = %v, want the profile's value", got)
				}
			}},
		{"a required key given by neither is refused", required, nil, nil,
			func(t *testing.T, _ map[[2]string]map[string]any, err error) {
				if err == nil || !strings.Contains(err.Error(), "note") {
					t.Fatalf("want a refusal naming note, got %v", err)
				}
			}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tr, _ := registeredTrait(t, traitHeader+tc.body)
			objs, err := objectsBound(t, tr, stamped("orders", tc.props), tc.caps)
			tc.want(t, objs, err)
		})
	}
}

// objectsBound is objects under a ClusterProfile's capability bindings.
func objectsBound(t *testing.T, tr *oam.Transformer, comps []oam.Component, caps map[string]oam.CapabilityBinding) (map[[2]string]map[string]any, error) {
	t.Helper()
	app := &oam.Application{
		APIVersion: oam.SupportedAPIVersion, Kind: "Application",
		Metadata: oam.Metadata{Name: "shop", Namespace: "demo"},
		Spec:     oam.ApplicationSpec{Components: comps},
	}
	cluster, err := tr.Transform(app, oam.TransformContext{Namespace: "demo", Capabilities: caps})
	if err != nil {
		return nil, err
	}
	apps, err := oam.GenerateApplications(cluster)
	if err != nil {
		return nil, err
	}
	out := map[[2]string]map[string]any{}
	for _, a := range apps {
		for _, o := range a.Objects {
			obj := *o
			kind := obj.GetObjectKind().GroupVersionKind().Kind
			if kind == "" {
				kind = reflect.TypeOf(obj).Elem().Name()
			}
			raw, err := json.Marshal(obj)
			if err != nil {
				t.Fatalf("marshal %s %s: %v", kind, obj.GetName(), err)
			}
			var m map[string]any
			if err := json.Unmarshal(raw, &m); err != nil {
				t.Fatalf("unmarshal %s %s: %v", kind, obj.GetName(), err)
			}
			out[[2]string{kind, obj.GetName()}] = m
		}
	}
	return out, nil
}

// forbidding is a policy that forbids the Trait Kinds it lists.
type forbidding struct {
	oam.NoopPolicy
	types []string
}

func (p *forbidding) ForbiddenCapabilities() []string { return p.types }

func transformUnder(t *testing.T, tr *oam.Transformer, comps []oam.Component, policy oam.EnvironmentPolicy) error {
	t.Helper()
	app := &oam.Application{
		APIVersion: oam.SupportedAPIVersion, Kind: "Application",
		Metadata: oam.Metadata{Name: "shop", Namespace: "demo"},
		Spec:     oam.ApplicationSpec{Components: comps},
	}
	_, _, err := tr.TransformWithPolicy(app, oam.TransformContext{Namespace: "demo", Policy: policy})
	return err
}

// The policy lists judge the built-in traits a trait document asks for, as a carrier trait and
// as a trait on an emitted component, because the document is not launcher's own rule
// (decision 8 of the design page).
func TestTraitRule_PolicyJudgesTheTraitsItAsksFor(t *testing.T) {
	for name, parts := range map[string]string{
		"carrier trait": `  components:
    - id: extra
      name: extra
      type: configmap@v1
      properties:
        data: {k: v}
  carrierTraits:
    - id: asked
      type: metadata.launcher.gokure.dev@v1
      properties:
        labels: {x: y}
`,
		"trait on an emitted component": `  components:
    - id: extra
      name: extra
      type: configmap@v1
      properties:
        data: {k: v}
      traits:
        - type: metadata.launcher.gokure.dev@v1
          properties:
            labels: {x: y}
`,
	} {
		t.Run(name, func(t *testing.T) {
			tr, _ := registeredTrait(t, traitHeader+parts)
			if err := transformUnder(t, tr, stamped("orders", nil), &oam.NoopPolicy{}); err != nil {
				t.Fatalf("a policy that forbids nothing refuses the document: %v", err)
			}
			err := transformUnder(t, tr, stamped("orders", nil), &forbidding{types: []string{"metadata"}})
			var ve *oam.ViolationError
			if !errors.As(err, &ve) || ve.Class != oam.RefusalTraitCapability {
				t.Fatalf("a policy that forbids metadata did not refuse the document with RefusalTraitCapability: %v", err)
			}
		})
	}
}

// A trait on an emitted part of a trait document is sealed at trait position, so it takes no
// capability step: a binding of the profile is not merged into it and a missing binding is not
// refused. This pins the engine as it is (the document says so in the model README), as the
// trait rule does not change it; a part's trait that needs no capability (metadata) is not
// affected.
func TestTraitRule_PartTraitsAreSealed(t *testing.T) {
	for name, caps := range map[string]map[string]oam.CapabilityBinding{
		"no binding": nil,
		"a binding":  boundCapabilities(),
	} {
		t.Run(name, func(t *testing.T) {
			tr, bound := boundTransformer(t)
			reg := model.NewRegistry(tr)
			tt, err := model.LoadTrait([]byte(traitHeader + `  components:
    - id: app
      name: app
      type: ` + webType + `
      properties:
        image: registry.example/app:1
        port: 8080
      traits:
        - type: ` + boundIdentity + `
          properties:
            scope: internal
`))
			if err != nil {
				t.Fatalf("LoadTrait: %v", err)
			}
			if err := reg.RegisterTrait(tt); err != nil {
				t.Fatalf("RegisterTrait: %v", err)
			}
			if _, err := objectsBound(t, tr, stamped("orders", nil), caps); err != nil {
				t.Fatalf("Transform: %v", err)
			}
			if bound.applied == nil {
				t.Fatal("the part's trait was not applied")
			}
			if owner, merged := bound.applied["owner"]; merged {
				t.Errorf("a binding was merged into the part's trait: owner = %v", owner)
			}
		})
	}
}

// A trait document's trait on a component of a model that names no traitsTo is refused, as any
// trait that is not object-wide is (go-kure/launcher#2051).
func TestTraitRule_TraitOnModelComponentStillRefused(t *testing.T) {
	tr, reg := registeredTrait(t, traitHeader+stampParts)
	m, err := model.Load([]byte(modelHeader + `
    - id: cfg
      name: cfg
      type: configmap@v1
      properties: {}
`))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if err := reg.Register(m); err != nil {
		t.Fatalf("Register: %v", err)
	}
	err = transformUnder(t, tr, []oam.Component{{Name: "orders", Type: webappType, Traits: []oam.Trait{{Type: stampType}}}}, &oam.NoopPolicy{})
	if !errors.Is(err, model.ErrTraitsUnsupported) {
		t.Fatalf("a trait on a model component: want ErrTraitsUnsupported, got %v", err)
	}
}

// A trait document that emits only carrier traits builds; one whose every part and carrier trait
// is off emits nothing, which is an error.
func TestTraitRule_OnlyCarrierTraits(t *testing.T) {
	const body = `  components: []
  carrierTraits:
    - id: stamp
      type: metadata.launcher.gokure.dev@v1
      when: "${ %s }"
      properties:
        labels: {x: y}
`
	tr, _ := registeredTrait(t, traitHeader+strings.Replace(body, "%s", "true", 1))
	objs := objectsOK(t, tr, stamped("orders", nil), nil)
	if got := prop(t, objs[[2]string{"ConfigMap", "orders"}], "metadata", "labels", "x"); got != "y" {
		t.Fatalf("carrier label x = %v, want y", got)
	}
	off, _ := registeredTrait(t, traitHeader+strings.Replace(body, "%s", "false", 1))
	_, err := objects(t, off, stamped("orders", nil), nil)
	if !errors.Is(err, model.ErrInvalid) {
		t.Fatalf("a trait that emits nothing: want ErrInvalid, got %v", err)
	}
}

// A carrier trait counts against the limit of one render as a component does, and the refusal
// says so: a document of 51 carrier traits emits no component at all.
func TestTraitRule_CarrierTraitsCountTowardTheRenderLimit(t *testing.T) {
	var doc strings.Builder
	doc.WriteString(traitHeader + "  components: []\n  carrierTraits:\n")
	for i := 0; i <= model.MaxComponents; i++ {
		doc.WriteString("    - id: c" + strconv.Itoa(i) + "\n      type: metadata.launcher.gokure.dev@v1\n      properties:\n        labels: {x: y}\n")
	}
	tr, _ := registeredTrait(t, doc.String())
	_, err := objects(t, tr, stamped("orders", nil), nil)
	if !errors.Is(err, model.ErrLimit) {
		t.Fatalf("51 carrier traits: want ErrLimit, got %v", err)
	}
	if want := "more than 50 components and carrier traits in one render"; !strings.Contains(err.Error(), want) {
		t.Fatalf("error %q does not say %q", err, want)
	}
}

// The properties of carrier traits count toward the byte limit of the build, as those of the
// components do: a document of carrier traits alone is held to it too.
func TestTraitRule_CarrierTraitBytesCountTowardTheLimit(t *testing.T) {
	var doc strings.Builder
	doc.WriteString(traitHeader + "  inputs:\n    big: {type: string}\n  carrierTraits:\n")
	for i := 0; i < 30; i++ {
		doc.WriteString("    - id: c" + strconv.Itoa(i) + "\n      type: metadata.launcher.gokure.dev@v1\n      properties:\n        labels:\n          k: \"${ inputs.big }\"\n")
	}
	tr, _ := registeredTrait(t, doc.String())
	// 30 carrier traits of 40 KiB each are 1.2 MiB, over the 1 MiB of the build.
	big := strings.Repeat("a", 40<<10)
	_, err := objects(t, tr, stamped("orders", map[string]any{"big": big}), nil)
	if !errors.Is(err, model.ErrLimit) {
		t.Fatalf("carrier traits over the byte limit: want ErrLimit, got %v", err)
	}
	// Control: the same document under the limit builds (the value is refused by the carrier's
	// own handler, never by the budget).
	small := strings.Repeat("a", 1<<10)
	if _, err := objects(t, tr, stamped("orders", map[string]any{"big": small}), nil); errors.Is(err, model.ErrLimit) {
		t.Fatalf("carrier traits under the byte limit hit it: %v", err)
	}
}

func TestRegisterTrait_RefusesADuplicate(t *testing.T) {
	_, reg := registeredTrait(t, traitHeader+stampParts)
	tt, err := model.LoadTrait([]byte(traitHeader + stampParts))
	if err != nil {
		t.Fatal(err)
	}
	if err := reg.RegisterTrait(tt); err == nil {
		t.Fatal("the same trait was registered twice")
	}
	if reg.TraitRule(tt.Key()) == nil {
		t.Error("the refused second registration removed the first rule")
	}
}

func TestRegisterTrait_RefusesADeclaredType(t *testing.T) {
	tr := expandTransformer(t)
	tt, err := model.LoadTrait([]byte(strings.Replace(traitHeader+stampParts, "stamp.acme.example", "metadata.launcher.gokure.dev", 1)))
	if err != nil {
		t.Fatal(err)
	}
	if err := model.NewRegistry(tr).RegisterTrait(tt); err == nil {
		t.Fatal("a trait of a declared type was registered")
	}
}

// The identity is the only name: the short name and the name with no version are refused with the
// identity named, and `@v1` equals `@v1.0.0`.
func TestRegisterTrait_IsIdentityOnly(t *testing.T) {
	tr, _ := registeredTrait(t, traitHeader+stampParts)
	if err := transformUnder(t, tr, stamped("orders", nil), &oam.NoopPolicy{}); err != nil {
		t.Fatalf("the full identity is refused: %v", err)
	}
	for _, ref := range []string{"stamp", "stamp.acme.example"} {
		comps := stamped("orders", nil)
		comps[0].Traits[0].Type = ref
		err := transformUnder(t, tr, comps, &oam.NoopPolicy{})
		if !errors.Is(err, oam.ErrTypeIdentityRequired) || !strings.Contains(err.Error(), stampType) {
			t.Errorf("trait %q: want ErrTypeIdentityRequired naming %s, got %v", ref, stampType, err)
		}
	}
	comps := stamped("orders", nil)
	comps[0].Traits[0].Type = "stamp.acme.example@v1.0.0"
	if err := transformUnder(t, tr, comps, &oam.NoopPolicy{}); err != nil {
		t.Errorf("@v1.0.0 does not equal @v1: %v", err)
	}
}

// A carrier trait names a Trait Kind that is declared, and a refused registration leaves no rule
// and no declaration behind.
func TestRegisterTrait_RefusesACarrierTraitThatDoesNotResolve(t *testing.T) {
	for name, typ := range map[string]string{
		"undeclared":              "nothing.acme.example@v1",
		"a component-only type":   "deployment.apps@v1",
		"a component rule's type": webType,
	} {
		t.Run(name, func(t *testing.T) {
			tr := expandTransformer(t)
			reg := model.NewRegistry(tr)
			doc := traitHeader + strings.Replace(stampParts, "metadata.launcher.gokure.dev@v1", typ, 1)
			tt, err := model.LoadTrait([]byte(doc))
			if err != nil {
				t.Fatal(err)
			}
			err = reg.RegisterTrait(tt)
			if err == nil {
				t.Fatalf("a carrier trait of type %s was registered", typ)
			}
			if !strings.Contains(err.Error(), "spec.carrierTraits[0].type") {
				t.Errorf("error %q does not name the carrier trait path", err)
			}
			if reg.TraitRule(tt.Key()) != nil {
				t.Error("a failed registration left a rule in the registry")
			}
			if _, rerr := tr.ResolveTraitType(tt.Key()); rerr == nil {
				t.Error("a failed registration left its type declared")
			}
			good, err := model.LoadTrait([]byte(traitHeader + stampParts))
			if err != nil {
				t.Fatal(err)
			}
			if err := reg.RegisterTrait(good); err != nil {
				t.Fatalf("RegisterTrait after a failed one: %v", err)
			}
		})
	}
}

// A name that is a Component Kind and a Trait Kind (configmap) is a component in parts and a
// trait in carrierTraits.
func TestRegisterTrait_ConfigmapIsBothInItsOwnList(t *testing.T) {
	doc := traitHeader + `  components:
    - id: extra
      name: extra
      type: configmap@v1
      properties:
        data: {k: v}
  carrierTraits:
    - id: mount
      type: configmap@v1
      properties:
        data: {k: v}
        mountPath: /etc/cfg
`
	registeredTrait(t, doc)
}

// plainTrait is a trait handler registered under a plain key.
type plainTrait struct{}

func (plainTrait) CanHandle(string) bool { return true }

func (plainTrait) Apply(*oam.Trait, *stack.Application, *stack.Bundle) error { return nil }

// A trait whose name is the plain key of a registered Trait Kind that no declared Kind claims is
// refused: an identity-only Kind resolves first and takes that key's authored references away.
func TestRegisterTrait_RefusesAPlainKeyOfARegisteredType(t *testing.T) {
	tr := expandTransformer(t)
	tr.RegisterTrait("stamp", plainTrait{})
	tt, err := model.LoadTrait([]byte(traitHeader + stampParts))
	if err != nil {
		t.Fatal(err)
	}
	reg := model.NewRegistry(tr)
	err = reg.RegisterTrait(tt)
	if err == nil || !strings.Contains(err.Error(), `"stamp"`) {
		t.Fatalf("want a refusal naming the plain key stamp, got %v", err)
	}
	if reg.TraitRule(tt.Key()) != nil {
		t.Error("a refused registration left a rule")
	}
}

// A part Kind that is only a Trait Kind is refused as a part, as in a model.
func TestRegisterTrait_RefusesATraitTypeAsAPart(t *testing.T) {
	tr := expandTransformer(t)
	tt, err := model.LoadTrait([]byte(traitHeader + `  components:
    - id: extra
      name: extra
      type: metadata.launcher.gokure.dev@v1
      properties: {}
`))
	if err != nil {
		t.Fatal(err)
	}
	err = model.NewRegistry(tr).RegisterTrait(tt)
	if err == nil || !strings.Contains(err.Error(), "spec.components[0].type") {
		t.Fatalf("a trait type as a part: want a refusal naming spec.components[0].type, got %v", err)
	}
}
