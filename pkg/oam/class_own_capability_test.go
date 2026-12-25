package oam

import (
	"strings"
	"testing"
)

// A custom trait whose qualified name starts like a built-in route trait keeps
// its capability bindings (go-kure/launcher#2076).
func TestEvaluateProfile_BindingOfAnOwnTraitIsKept(t *testing.T) {
	const own = "ingress.acme.example@v1"
	tr := NewTransformer(nil, nil)
	tr.RegisterTrait(own, &stubTraitHandler{typ: own})
	tr.RegisterBuiltinTrait("ingress", &stubTraitHandler{typ: "ingress"})

	for _, key := range []string{own, own + ".lan", own + ".lan.eu"} {
		profile := &ClusterProfile{Spec: ClusterProfileSpec{Capabilities: map[string]CapabilityBinding{key: {}}}}
		if _, err := tr.EvaluateProfile(profile); err != nil {
			t.Errorf("binding %q: %v", key, err)
		}
	}
	for _, key := range []string{"ingress", "ingress.lan"} {
		profile := &ClusterProfile{Spec: ClusterProfileSpec{Capabilities: map[string]CapabilityBinding{key: {}}}}
		if _, err := tr.EvaluateProfile(profile); err == nil || !strings.Contains(err.Error(), "is not read") {
			t.Errorf("binding %q: error = %v, want the refusal", key, err)
		}
	}
}

// A built-in route trait registered without the built-in mark is no trait of the
// caller's own: its binding is refused all the same.
func TestEvaluateProfile_BindingOfAnUnmarkedBuiltinIsRefused(t *testing.T) {
	tr := NewTransformer(nil, map[string]TraitHandler{"ingress": &stubTraitHandler{typ: "ingress"}})
	for _, key := range []string{"ingress", "ingress.lan"} {
		profile := &ClusterProfile{Spec: ClusterProfileSpec{Capabilities: map[string]CapabilityBinding{key: {}}}}
		if _, err := tr.EvaluateProfile(profile); err == nil || !strings.Contains(err.Error(), "is not read") {
			t.Errorf("binding %q: error = %v, want the refusal", key, err)
		}
	}
}
