package components_test

import (
	"errors"
	"slices"
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin/components"
)

// The marker classes `resources` and `claimSpec` (go-kure/launcher#1833): a node read as a
// corev1.ResourceRequirements is held to the cpu and memory maxima of the policy, and a node read
// as a corev1.PersistentVolumeClaimSpec to its storage maximum, both decoded as strictly as the
// hostPath class decodes a volume array.

// quotaPolicy is NoopPolicy with a cpu, a memory and a storage maximum.
type quotaPolicy struct {
	*oam.NoopPolicy
	cpu, memory, storage string
}

func (p *quotaPolicy) MaxCPU() string         { return p.cpu }
func (p *quotaPolicy) MaxMemory() string      { return p.memory }
func (p *quotaPolicy) MaxStorageSize() string { return p.storage }

func newQuota(cpu, memory, storage string) *quotaPolicy {
	return &quotaPolicy{NoopPolicy: &oam.NoopPolicy{}, cpu: cpu, memory: memory, storage: storage}
}

func TestMarkerClasses_ResourcesAndClaimSpec(t *testing.T) {
	for _, name := range []string{"resources", "claimSpec"} {
		class, err := components.ParseMarkerClass(name)
		if err != nil {
			t.Fatalf("ParseMarkerClass(%q): %v", name, err)
		}
		if !slices.Contains(components.MarkerClasses(), class) {
			t.Errorf("MarkerClasses() does not hold %q", name)
		}
	}
	if got := components.MarkerBounds(components.MarkerResources); !slices.Equal(got, []oam.RefusalClass{oam.RefusalResourceMaximum, oam.RefusalUnreadableObject}) {
		t.Errorf("MarkerBounds(resources) = %v", got)
	}
	if got := components.MarkerBounds(components.MarkerClaimSpec); !slices.Equal(got, []oam.RefusalClass{oam.RefusalStorageMaximum, oam.RefusalUnreadableObject}) {
		t.Errorf("MarkerBounds(claimSpec) = %v", got)
	}
}

func refusalClassOf(err error) (oam.RefusalClass, bool) {
	var refusal *oam.PolicyRefusal
	if errors.As(err, &refusal) {
		return refusal.Class, true
	}
	return "", false
}

func TestFieldMarkers_ResourcesAreHeldToTheCPUAndMemoryMaxima(t *testing.T) {
	cases := []struct {
		name   string
		value  any
		policy *quotaPolicy
		want   oam.RefusalClass // "" accepts
	}{
		{"a cpu limit over the maximum", map[string]any{"limits": map[string]any{"cpu": "4"}}, newQuota("2", "", ""), oam.RefusalResourceMaximum},
		{"a cpu request over the maximum", map[string]any{"requests": map[string]any{"cpu": "4"}}, newQuota("2", "", ""), oam.RefusalResourceMaximum},
		{"a memory limit over the maximum", map[string]any{"limits": map[string]any{"memory": "8Gi"}}, newQuota("", "4Gi", ""), oam.RefusalResourceMaximum},
		{"a memory request over the maximum", map[string]any{"requests": map[string]any{"memory": "8Gi"}}, newQuota("", "4Gi", ""), oam.RefusalResourceMaximum},
		{"a cpu given as a number over the maximum", map[string]any{"limits": map[string]any{"cpu": int64(4)}}, newQuota("2", "", ""), oam.RefusalResourceMaximum},
		{"values under both maxima", map[string]any{"limits": map[string]any{"cpu": "1", "memory": "1Gi"}, "requests": map[string]any{"cpu": "500m"}}, newQuota("2", "4Gi", ""), ""},
		{"a resource no maximum bounds", map[string]any{"limits": map[string]any{"ephemeral-storage": "100Gi"}}, newQuota("2", "4Gi", ""), ""},
		{"an empty node", map[string]any{}, newQuota("2", "4Gi", ""), ""},
		{"no value", nil, newQuota("2", "4Gi", ""), ""},
		{"a node that is no object", "4", newQuota("2", "4Gi", ""), oam.RefusalUnreadableObject},
		{"a quantity that is none", map[string]any{"limits": map[string]any{"cpu": "many"}}, newQuota("2", "", ""), oam.RefusalUnreadableObject},
		{"a key resource requirements do not declare", map[string]any{"limit": map[string]any{"cpu": "4"}}, newQuota("2", "", ""), oam.RefusalUnreadableObject},
		// encoding/json files keys that differ in case, or by Unicode folding, under one field and keeps
		// the later in key order: U+017F (the long s) folds to s and sorts after it, so a null limitſ
		// after limits would clear what the object still emits.
		{"a null key that folds onto limits", map[string]any{"limits": map[string]any{"cpu": "4"}, "limitſ": nil}, newQuota("2", "", ""), oam.RefusalUnreadableObject},
		{"a second requests by folding", map[string]any{"requests": map[string]any{"cpu": "4"}, "requestſ": map[string]any{"cpu": "1"}}, newQuota("2", "", ""), oam.RefusalUnreadableObject},
		{"a claims item with a key it does not declare", map[string]any{"claims": []any{map[string]any{"name": "gpu", "extra": 1}}}, newQuota("2", "", ""), oam.RefusalUnreadableObject},
		{"the policy bounds neither, so the node is not read", map[string]any{"limits": map[string]any{"cpu": "many"}}, newQuota("", "", ""), ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := markedConfig(t, components.MarkerResources, c.value).ApplyPolicy(c.policy)
			if c.want == "" {
				if err != nil {
					t.Fatalf("refused: %v", err)
				}
				return
			}
			if got, ok := refusalClassOf(err); !ok || got != c.want {
				t.Fatalf("err = %v, want a refusal of class %q", err, c.want)
			}
		})
	}
}

func TestFieldMarkers_ClaimSpecsAreHeldToTheStorageMaximum(t *testing.T) {
	requests := func(storage any) map[string]any {
		return map[string]any{"accessModes": []any{"ReadWriteOnce"}, "resources": map[string]any{"requests": map[string]any{"storage": storage}}}
	}
	cases := []struct {
		name   string
		value  any
		policy *quotaPolicy
		want   oam.RefusalClass // "" accepts
	}{
		{"a storage request over the maximum", requests("100Gi"), newQuota("", "", "10Gi"), oam.RefusalStorageMaximum},
		{"a storage request as a number over the maximum", requests(int64(21474836480)), newQuota("", "", "10Gi"), oam.RefusalStorageMaximum},
		{"a storage request under the maximum", requests("5Gi"), newQuota("", "", "10Gi"), ""},
		{"no storage request", map[string]any{"accessModes": []any{"ReadWriteOnce"}}, newQuota("", "", "10Gi"), ""},
		{"no value", nil, newQuota("", "", "10Gi"), ""},
		{"every other field of a claim spec", map[string]any{"storageClassName": "fast", "volumeMode": "Filesystem", "volumeName": "pv", "selector": map[string]any{"matchLabels": map[string]any{"a": "b"}}}, newQuota("", "", "10Gi"), ""},
		{"a node that is no object", []any{}, newQuota("", "", "10Gi"), oam.RefusalUnreadableObject},
		{"a quantity that is none", requests("lots"), newQuota("", "", "10Gi"), oam.RefusalUnreadableObject},
		{"a key a claim spec does not declare", map[string]any{"size": "100Gi"}, newQuota("", "", "10Gi"), oam.RefusalUnreadableObject},
		{"a second resources by folding, with a smaller request", map[string]any{"resources": map[string]any{"requests": map[string]any{"storage": "100Gi"}}, "resourceſ": map[string]any{"requests": map[string]any{"storage": "1Gi"}}}, newQuota("", "", "10Gi"), oam.RefusalUnreadableObject},
		{"a null key that folds onto requests below resources", map[string]any{"resources": map[string]any{"requests": map[string]any{"storage": "100Gi"}, "requestſ": nil}}, newQuota("", "", "10Gi"), oam.RefusalUnreadableObject},
		{"the policy bounds no storage, so the node is not read", requests("lots"), newQuota("1", "1Gi", ""), ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := markedConfig(t, components.MarkerClaimSpec, c.value).ApplyPolicy(c.policy)
			if c.want == "" {
				if err != nil {
					t.Fatalf("refused: %v", err)
				}
				return
			}
			if got, ok := refusalClassOf(err); !ok || got != c.want {
				t.Fatalf("err = %v, want a refusal of class %q", err, c.want)
			}
		})
	}
}

// A definition that does not state a class the policy bounds is refused whether or not any marker
// of the class exists, so a policy that gains a cpu maximum shows as a refusal, never as a pass.
func TestFieldMarkers_ANewClassTheDefinitionDoesNotStateIsRefused(t *testing.T) {
	for _, c := range []struct {
		name   string
		class  components.MarkerClass
		policy *quotaPolicy
	}{
		{"resources under a cpu maximum", components.MarkerResources, newQuota("2", "", "")},
		{"resources under a memory maximum", components.MarkerResources, newQuota("", "4Gi", "")},
		{"claimSpec under a storage maximum", components.MarkerClaimSpec, newQuota("", "", "10Gi")},
	} {
		t.Run(c.name, func(t *testing.T) {
			cfg := markedConfig(t, c.class, nil)
			var stated []components.MarkerClass
			for _, class := range components.MarkerClasses() {
				if class != c.class {
					stated = append(stated, class)
				}
			}
			cfg.Markers = &components.FieldMarkers{Stated: stated}
			err := cfg.ApplyPolicy(c.policy)
			if got, ok := refusalClassOf(err); !ok || got != oam.RefusalMarkerClassUnstated {
				t.Fatalf("err = %v, want a refusal of class %q", err, oam.RefusalMarkerClassUnstated)
			}
		})
	}
}
