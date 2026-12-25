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

	for _, key := range []string{own, own + ".lan"} {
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
