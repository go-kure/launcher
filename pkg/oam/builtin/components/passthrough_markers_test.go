package components_test

import (
	"errors"
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin/components"
)

// The error texts of ParsePodSpecPath are those of the pod spec paths it read before field
// markers shared it (go-kure/launcher#1818): a marker path is read by the same function and
// the same words.
func TestParsePodSpecPath_ErrorTexts(t *testing.T) {
	for path, want := range map[string]string{
		"template.spec": "a pod spec path must start with spec. and name a node below it",
		"spec":          "a pod spec path must start with spec. and name a node below it",
		"spec.a[b].c":   `segment "a[b]" of a pod spec path is not a key with an optional [] or {}`,
		"spec[].x":      "a pod spec path must start with spec. and name a node below it",
	} {
		_, err := components.ParsePodSpecPath(path)
		if err == nil || err.Error() != want {
			t.Errorf("%q: error %v, want %q", path, err, want)
		}
	}
}

// numberPolicy is NoopPolicy with a replica and a storage maximum.
type numberPolicy struct {
	*oam.NoopPolicy
	maxReplicas *int32
	maxStorage  string
}

func (p *numberPolicy) MaxReplicas() *int32    { return p.maxReplicas }
func (p *numberPolicy) MaxStorageSize() string { return p.maxStorage }

// markedConfig is a passthrough object of a kind outside kure's scheme with one marker of the class
// at spec.field, and every class stated.
func markedConfig(t *testing.T, class components.MarkerClass, value any) *components.PassthroughConfig {
	t.Helper()
	c := podSpecConfig(t, podSpecObject(map[string]any{"field": value}))
	c.Markers = &components.FieldMarkers{
		Stated: components.MarkerClasses(),
		Fields: []components.FieldMarker{{Path: "spec.field", Class: class}},
	}
	return c
}

// encoding/json files two keys that differ in case under one field, and keeps the later one: a
// volume with hostPath and a null hostpath would read as one with no hostPath while the object
// emitted keeps the hostPath the API server reads. The marker refuses the object, as the strict
// decode of the built-in kinds refuses folded keys.
func TestFieldMarkers_HostPathKeysThatFoldTogetherAreRefused(t *testing.T) {
	path := map[string]any{"path": "/etc"}
	for name, volume := range map[string]map[string]any{
		"a null key beside hostPath":      {"name": "v", "hostPath": path, "hostpath": nil},
		"a second hostPath by case":       {"name": "v", "hostPath": path, "hostpath": map[string]any{"path": "/x"}},
		"a key a volume does not declare": {"name": "v", "hostPath": path, "extra": true},
		// U+017F, the long s, folds to s in encoding/json and not under strings.ToLower.
		"a null key that folds by Unicode": {"name": "v", "hostPath": path, "hoſtPath": nil},
	} {
		t.Run(name, func(t *testing.T) {
			err := markedConfig(t, components.MarkerHostPath, []any{volume}).ApplyPolicy(&numberPolicy{NoopPolicy: &oam.NoopPolicy{}})
			if err == nil {
				t.Fatal("accepted under a policy that denies hostPath volumes")
			}
			var refusal *oam.PolicyRefusal
			if !errors.As(err, &refusal) || refusal.Class != oam.RefusalUnreadableObject {
				t.Errorf("err = %v, want a refusal of class unreadable-object", err)
			}
		})
	}
}

// A volume of any source a Volume declares is read, and only hostPath is refused: the exact-name
// check of the keys leaves every field of a Volume alone.
func TestFieldMarkers_VolumesOfOtherSourcesAreAccepted(t *testing.T) {
	volumes := []any{
		map[string]any{"name": "scratch", "emptyDir": map[string]any{}},
		map[string]any{"name": "creds", "secret": map[string]any{"secretName": "creds"}},
		map[string]any{"name": "cfg", "configMap": map[string]any{"name": "cfg"}},
		map[string]any{"name": "data", "persistentVolumeClaim": map[string]any{"claimName": "data"}},
		map[string]any{"name": "gone", "hostPath": nil},
	}
	if err := markedConfig(t, components.MarkerHostPath, volumes).ApplyPolicy(&numberPolicy{NoopPolicy: &oam.NoopPolicy{}}); err != nil {
		t.Errorf("refused: %v", err)
	}
}

// A number is compared with the maximum before it is narrowed or limited, so a count past int32 is
// over a maximum of int32's own largest value, a number beyond int64 is over any maximum with the
// class of that maximum, and what is no whole count is refused as unreadable.
func TestFieldMarkers_NumbersAreComparedBeforeTheyAreNarrowed(t *testing.T) {
	top := int32(2147483647)
	three := int32(3)
	cases := []struct {
		name   string
		class  components.MarkerClass
		value  any
		policy *numberPolicy
		want   oam.RefusalClass // "" accepts
	}{
		{"replicas at the largest int32 maximum", components.MarkerReplicas, int64(2147483647), &numberPolicy{maxReplicas: &top}, ""},
		{"replicas one past int32 as an integer", components.MarkerReplicas, int64(2147483648), &numberPolicy{maxReplicas: &top}, oam.RefusalReplicaMaximum},
		{"replicas one past int32 as a float", components.MarkerReplicas, float64(2147483648), &numberPolicy{maxReplicas: &top}, oam.RefusalReplicaMaximum},
		{"replicas beyond int64", components.MarkerReplicas, float64(1e20), &numberPolicy{maxReplicas: &three}, oam.RefusalReplicaMaximum},
		{"replicas beyond int64 with no maximum", components.MarkerReplicas, float64(1e20), &numberPolicy{}, ""},
		{"replicas over a small maximum", components.MarkerReplicas, int64(5), &numberPolicy{maxReplicas: &three}, oam.RefusalReplicaMaximum},
		{"replicas under it", components.MarkerReplicas, int64(3), &numberPolicy{maxReplicas: &three}, ""},
		{"replicas that is no whole number", components.MarkerReplicas, float64(1.5), &numberPolicy{maxReplicas: &three}, oam.RefusalUnreadableObject},
		{"replicas that is no number", components.MarkerReplicas, "three", &numberPolicy{maxReplicas: &three}, oam.RefusalUnreadableObject},
		{"storage beyond int64", components.MarkerStorage, float64(1e20), &numberPolicy{maxStorage: "10Gi"}, oam.RefusalStorageMaximum},
		{"storage as a decimal under the maximum", components.MarkerStorage, float64(1.5), &numberPolicy{maxStorage: "10Gi"}, ""},
		{"storage as an integer over the maximum", components.MarkerStorage, int64(21474836480), &numberPolicy{maxStorage: "10Gi"}, oam.RefusalStorageMaximum},
		{"storage that is no quantity", components.MarkerStorage, true, &numberPolicy{maxStorage: "10Gi"}, oam.RefusalUnreadableObject},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			c.policy.NoopPolicy = &oam.NoopPolicy{}
			err := markedConfig(t, c.class, c.value).ApplyPolicy(c.policy)
			if c.want == "" {
				if err != nil {
					t.Fatalf("refused: %v", err)
				}
				return
			}
			var refusal *oam.PolicyRefusal
			if !errors.As(err, &refusal) || refusal.Class != c.want {
				t.Fatalf("err = %v, want a refusal of class %q", err, c.want)
			}
		})
	}
}
