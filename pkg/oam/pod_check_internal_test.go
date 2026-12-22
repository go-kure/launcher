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
			got := l.withhold(nil, refusal)
			if got == nil || !strings.Contains(got.Error(), tc.want) {
				t.Fatalf("withhold = %v, want it to contain %q", got, tc.want)
			}
			if tc.sensitive && strings.Contains(got.Error(), wrToken) {
				t.Fatalf("withhold repeated the secret: %v", got)
			}
		})
	}
}

// The member withholds as the ownership wrapper does: where the component's own config fails in the
// refusal's words, that failure is returned, and any other error is withheld whole.
func TestPodLayersWithholdKeepsTheComponentsOwnFailure(t *testing.T) {
	own := errors.New("component failed with " + wrToken)
	cfg := &failingSensitive{err: own}
	l := &podLayers{layers: []podLayer{{before: cfg, component: Component{Name: "web"}}}}
	// A refusal of another origin with the same words: only the component's own error survives.
	same := errors.New(own.Error())
	if got := l.withhold(&stack.Application{}, same); !errors.Is(got, own) || errors.Is(got, same) {
		t.Fatalf("withhold = %#v, want the component's own failure and not the incoming refusal", got)
	}
	got := l.withhold(&stack.Application{}, errors.New("a trait refuses "+wrToken))
	if got == nil || strings.Contains(got.Error(), wrToken) {
		t.Fatalf("withhold = %v, want a refusal that repeats nothing", got)
	}
}

// failingSensitive is a sensitive component config whose Generate fails.
type failingSensitive struct{ err error }

func (c *failingSensitive) Generate(*stack.Application) ([]*client.Object, error) { return nil, c.err }

func (c *failingSensitive) RenderWithoutSensitiveValues() ([]client.Object, bool) { return nil, true }

// causeA and causeB are two errors with the same words, as a replay of an earlier layer can produce.
type causeA struct{}

func (causeA) Error() string { return "refused: same words" }

type causeB struct{}

func (causeB) Error() string { return "refused: same words" }

// listConfig generates n configmaps.
type listConfig struct{ n int }

func (c listConfig) Generate(*stack.Application) ([]*client.Object, error) {
	out := make([]*client.Object, c.n)
	for i := range out {
		var o client.Object = &corev1.ConfigMap{}
		out[i] = &o
	}
	return out, nil
}

// The attribution reports the emitted pod's own error: its cause, not the one a replay of the layer
// produced with the same words.
func TestPodLayersVerifyReturnsTheEmittedCause(t *testing.T) {
	l := &podLayers{layers: []podLayer{{before: listConfig{n: 1}, component: Component{Name: "web"}, trait: Trait{Type: "writer"}}}}
	calls := 0
	check := func(_, _ []*client.Object, _ EnvironmentPolicy) error {
		calls++
		if calls == 1 {
			return causeB{}
		}
		return causeA{}
	}
	app := &stack.Application{}
	got := l.verifyWith(check, app, listConfig{n: 2}, nil, listConfig{n: 2}.mustGenerate())
	var b causeB
	var a causeA
	if !errors.As(got, &b) || errors.As(got, &a) {
		t.Fatalf("verify = %v, want the emitted pod's cause (causeB) and not the replay's (causeA)", got)
	}
	if calls < 2 {
		t.Fatalf("the check ran %d times, want the emitted pod and a replay", calls)
	}
}

func (c listConfig) mustGenerate() []*client.Object {
	out, _ := c.Generate(nil)
	return out
}
