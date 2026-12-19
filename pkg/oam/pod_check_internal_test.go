package oam

import (
	"testing"

	"github.com/go-kure/kure/pkg/stack"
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
