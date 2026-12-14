package oam

import (
	"slices"
	"testing"
)

// internalSourcePolicy is NoopPolicy that implements InternalSourcePolicy.
type internalSourcePolicy struct {
	*NoopPolicy
	hosts []string
}

func (p internalSourcePolicy) InternalSourceHosts() []string { return p.hosts }

// TestInternalSourceHostsOf: a policy names its internal hosts through the
// optional interface; one that does not implement it, NoopPolicy and one that
// names none give nil (go-kure/launcher#1994).
func TestInternalSourceHostsOf(t *testing.T) {
	if got := InternalSourceHostsOf(&NoopPolicy{}); got != nil {
		t.Errorf("NoopPolicy: got %v, want nil", got)
	}
	if got := InternalSourceHostsOf(nil); got != nil {
		t.Errorf("nil policy: got %v, want nil", got)
	}
	if got := InternalSourceHostsOf(internalSourcePolicy{NoopPolicy: &NoopPolicy{}}); got != nil {
		t.Errorf("a policy naming none: got %v, want nil", got)
	}
	want := []string{"registry.internal", "10.0.0.5"}
	if got := InternalSourceHostsOf(internalSourcePolicy{NoopPolicy: &NoopPolicy{}, hosts: want}); !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}
