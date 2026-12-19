package oam

import (
	"errors"
	"strings"
	"testing"

	"github.com/go-kure/kure/pkg/stack"
	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// uncomparableConfig is a config whose value cannot be compared: a comparison of two of
// them in an interface panics.
type uncomparableConfig struct {
	stack.ApplicationConfig
	m map[string]int
}

func TestConfigReplaced(t *testing.T) {
	p := &struct{ stack.ApplicationConfig }{}
	cases := []struct {
		name string
		a, b stack.ApplicationConfig
		want bool
	}{
		{"one pointer", p, p, false},
		{"two pointers", p, &struct{ stack.ApplicationConfig }{}, true},
		{"two types", p, uncomparableConfig{}, true},
		{"values that cannot be compared count as replaced", uncomparableConfig{m: map[string]int{}}, uncomparableConfig{m: map[string]int{}}, true},
	}
	for _, tc := range cases {
		if got := configReplaced(tc.a, tc.b); got != tc.want {
			t.Errorf("%s: configReplaced = %v, want %v", tc.name, got, tc.want)
		}
	}
}

// A sibling group's member is not wrapped by the ownership wrapper, so the refusal of its pod comes
// out of podLayers.withhold: a component that renders a sensitive value never has it repeated.
func TestPodLayersWithholdHidesARefusalOfASensitiveComponent(t *testing.T) {
	refusal := errors.New("image " + wrToken + ".example is outside the allowed registries")
	for _, tc := range []struct {
		name      string
		sensitive bool
		want      string
	}{
		{"sensitive", true, "withheld"},
		{"plain", false, wrToken},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l := &podLayers{layers: []podLayer{{before: &sensitiveObjects{build: func(string) client.Object { return &corev1.ConfigMap{} }, plain: "x", sensitive: tc.sensitive}, component: Component{Name: "web"}}}}
			got := l.withhold(refusal)
			if got == nil || !strings.Contains(got.Error(), tc.want) {
				t.Fatalf("withhold = %v, want it to contain %q", got, tc.want)
			}
			if tc.sensitive && strings.Contains(got.Error(), wrToken) {
				t.Fatalf("withhold repeated the secret: %v", got)
			}
		})
	}
}
