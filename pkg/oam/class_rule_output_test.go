package oam

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/go-kure/kure/pkg/stack"
)

// Where the classes meet what a rule builds and what reads a profile
// (go-kure/launcher#2074).

// claimSeen is what the filler of one component found in its context.
type claimSeen struct {
	capability, class bool
}

type claimFillerHandler struct{ seen map[string]claimSeen }

func (claimFillerHandler) CanHandle(t string) bool { return t == "claim" }
func (claimFillerHandler) ToApplicationConfig(_ *Component, _ string) (stack.ApplicationConfig, error) {
	return &imagedConfig{}, nil
}
func (h claimFillerHandler) FillCapabilityDefaults(props map[string]any, lctx LoweringContext) (map[string]any, error) {
	_, capability := lctx.Capability("store")
	_, class := lctx.DefaultStorageClass("storageClassName")
	h.seen[props["who"].(string)] = claimSeen{capability: capability, class: class}
	return props, nil
}

// claimEmittingRule declares a schema, so what it emits is rule output.
type claimEmittingRule struct{}

func (claimEmittingRule) ComponentType() string { return "claimer" }
func (claimEmittingRule) PropertySchema() map[string]PropertySchema {
	return map[string]PropertySchema{}
}
func (claimEmittingRule) LowerComponent(_ *Component, _ LoweringContext) (LoweringResult, error) {
	return LoweringResult{Components: []Component{{Name: "emitted", Type: "claim", Properties: map[string]any{"who": "emitted"}}}}, nil
}

// A claim a rule builds takes the default class as an authored one does, and
// still reads no capability binding.
func TestClass_RuleBuiltClaimTakesTheDefaultClass(t *testing.T) {
	seen := map[string]claimSeen{}
	tr := NewTransformer(map[string]ComponentHandler{"claim": claimFillerHandler{seen}}, map[string]TraitHandler{})
	tr.RegisterComponentLowering(claimEmittingRule{})

	authored := makeComponent("authored", "claim")
	authored.Properties = map[string]any{"who": "authored"}
	app := makeApp("myapp", authored, makeComponent("m", "claimer"))
	app.APIVersion, app.Kind = SupportedAPIVersion, terminalDocumentKind
	_, res, err := tr.TransformWithPolicy(app, TransformContext{
		Capabilities: map[string]CapabilityBinding{"store": {Rendering: map[string]any{"a": "b"}}},
		Classes:      []ClusterClass{{Name: "standard", Type: storageClassKind, Default: true}},
	})
	if err != nil {
		t.Fatalf("TransformWithPolicy: %v", err)
	}
	if got, want := seen["authored"], (claimSeen{capability: true, class: true}); got != want {
		t.Errorf("authored claim saw %+v, want %+v", got, want)
	}
	got, filled := seen["emitted"]
	if !filled {
		t.Fatal("the filler was not run for the claim the rule built")
	}
	if want := (claimSeen{class: true}); got != want {
		t.Errorf("rule-built claim saw %+v, want %+v", got, want)
	}
	found := false
	for _, c := range res.Classes {
		found = found || c.Component == "emitted" && c.Class == "standard" && c.How == ClassDefaulted
	}
	if !found {
		t.Errorf("Classes = %+v, want the default reported for the rule-built claim", res.Classes)
	}
}

// namingRawRule hands a trait a StorageClass name, which a document cannot hold.
type namingRawRule struct{}

func (namingRawRule) Kind() string                         { return "Naming" }
func (namingRawRule) DecodeDocument(_ []byte) (any, error) { return struct{}{}, nil }
func (namingRawRule) LowerDocument(_ any, _ LoweringContext) (LoweringResult, error) {
	trait := Trait{Type: "claim"}
	trait.SetStorageClassName("hand-picked")
	return LoweringResult{Documents: []Application{{
		APIVersion: SupportedAPIVersion, Kind: terminalDocumentKind, Metadata: Metadata{Name: "out"},
		Spec: ApplicationSpec{Components: []Component{{Name: "w", Type: "widget", Traits: []Trait{trait}}}},
	}}}, nil
}

func TestClass_RawRuleCannotCarryAStorageClassName(t *testing.T) {
	tr := NewTransformer(map[string]ComponentHandler{}, map[string]TraitHandler{})
	tr.RegisterRawDocumentLowering(namingRawRule{})
	raw := []byte(`{"apiVersion":"` + SupportedAPIVersion + `","kind":"Naming","metadata":{"name":"in"}}`)
	_, err := tr.LowerRaws([]json.RawMessage{raw}, TransformContext{})
	if err == nil || !strings.Contains(err.Error(), "SetStorageClassName") {
		t.Fatalf("err = %v, want a refusal naming SetStorageClassName", err)
	}
}

// volumeRule is a trait rule with one class property. It records what it is
// handed; what it emits is only there because a rule must emit.
type volumeRule struct{ got *any }

func (volumeRule) TraitType() string { return "volume" }
func (volumeRule) PropertySchema() map[string]PropertySchema {
	return map[string]PropertySchema{"class": {Type: PropertyTypeClass, Of: []string{storageClassKind}}}
}
func (r volumeRule) LowerTrait(trait *Trait, _ LoweringContext) (LoweringResult, error) {
	*r.got = trait.Properties["class"]
	return LoweringResult{Components: []Component{{Name: "extra", Type: "claim", Properties: map[string]any{"who": "extra"}}}}, nil
}

// volumeAliasRule is volumeRule as a ClassAliasReader.
type volumeAliasRule struct{ volumeRule }

func (volumeAliasRule) ReadsClassAliases() bool { return true }

// A trait rule is handed the class name, and a ClassAliasReader the alias as
// written; a value that is no alias is refused for both, at the rule's own
// property.
func TestClass_WhatATraitRuleIsHanded(t *testing.T) {
	for _, tc := range []struct {
		name    string
		reader  bool
		written any
		want    any
		reports int
	}{
		{"a rule, an alias", false, "fast", "nvme", 1},
		{"a rule, unwritten", false, nil, "standard", 1},
		{"a reader, an alias", true, "fast", "fast", 0},
		{"a reader, unwritten", true, nil, nil, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var got any
			var rule TraitLoweringRule = volumeRule{&got}
			if tc.reader {
				rule = volumeAliasRule{volumeRule{&got}}
			}
			res, err := transformVolume(t, rule, tc.written)
			if err != nil {
				t.Fatalf("TransformWithPolicy: %v", err)
			}
			if got != tc.want {
				t.Errorf("the rule was handed %v, want %v", got, tc.want)
			}
			// The claims report their own storage defaults; only the rule's trait counts.
			reported := 0
			for _, c := range res.Classes {
				if c.Trait == "volume" {
					reported++
				}
			}
			if reported != tc.reports {
				t.Errorf("Classes = %+v, want %d reported for the trait", res.Classes, tc.reports)
			}
		})
	}
	for _, reader := range []bool{false, true} {
		var got any
		var rule TraitLoweringRule = volumeRule{&got}
		if reader {
			rule = volumeAliasRule{volumeRule{&got}}
		}
		_, err := transformVolume(t, rule, "nvme")
		if err == nil || !strings.Contains(err.Error(), "unknown class alias") || !strings.Contains(err.Error(), "properties.class") {
			t.Errorf("reader %v: err = %v, want the alias refused at properties.class", reader, err)
		}
	}
}

func transformVolume(t *testing.T, rule TraitLoweringRule, written any) (*PolicyResult, error) {
	t.Helper()
	tr := NewTransformer(map[string]ComponentHandler{"claim": claimFillerHandler{map[string]claimSeen{}}}, map[string]TraitHandler{})
	tr.RegisterTraitLowering(rule)
	w := makeComponent("w", "claim")
	w.Properties = map[string]any{"who": "w"}
	trait := Trait{Type: "volume", Properties: map[string]any{}}
	if written != nil {
		trait.Properties["class"] = written
	}
	w.Traits = []Trait{trait}
	app := makeApp("myapp", w)
	app.APIVersion, app.Kind = SupportedAPIVersion, terminalDocumentKind
	_, res, err := tr.TransformWithPolicy(app, TransformContext{Classes: []ClusterClass{
		{Name: "standard", Type: storageClassKind, Default: true},
		{Name: "nvme", Type: storageClassKind, Serves: []string{"fast"}},
	}})
	return res, err
}

func TestClass_EvaluateProfileRefusesAClaimCapability(t *testing.T) {
	tr := NewTransformer(map[string]ComponentHandler{}, map[string]TraitHandler{})
	for _, key := range []string{"pvc", "pvc.fast"} {
		profile := &ClusterProfile{}
		profile.Spec.Capabilities = map[string]CapabilityBinding{key: {Rendering: map[string]any{"storageClassName": "x"}}}
		for name, evaluate := range map[string]func(*ClusterProfile) (*ClusterProfile, error){
			"EvaluateProfile": tr.EvaluateProfile, "EvaluateProfileWithProvenance": tr.EvaluateProfileWithProvenance,
		} {
			if _, err := evaluate(profile); err == nil || !strings.Contains(err.Error(), "spec.classes") {
				t.Errorf("%s(%s): err = %v, want a refusal naming spec.classes", name, key, err)
			}
		}
	}
}
