package kurel

import (
	"testing"

	"github.com/go-kure/kure/pkg/stack"
	"github.com/go-kure/launcher/pkg/oam"
)

// allBundles returns every bundle under node: each node's bundle and, below an
// umbrella, its children.
func allBundles(node *stack.Node) []*stack.Bundle {
	var out []*stack.Bundle
	var walkBundle func(b *stack.Bundle)
	walkBundle = func(b *stack.Bundle) {
		if b == nil {
			return
		}
		out = append(out, b)
		for _, c := range b.Children {
			walkBundle(c)
		}
	}
	var walk func(n *stack.Node)
	walk = func(n *stack.Node) {
		if n == nil {
			return
		}
		walkBundle(n.Bundle)
		for _, c := range n.Children {
			walk(c)
		}
	}
	walk(node)
	return out
}

// assertNoDeliveryFields fails for every Flux delivery field a bundle of cluster
// carries.
func assertNoDeliveryFields(t *testing.T, cluster *stack.Cluster) {
	t.Helper()
	bundles := allBundles(cluster.Node)
	if len(bundles) == 0 {
		t.Fatal("the cluster has no bundle to check")
	}
	for _, b := range bundles {
		set := map[string]bool{
			"HealthChecks":  len(b.HealthChecks) > 0,
			"Interval":      b.Interval != "",
			"RetryInterval": b.RetryInterval != "",
			"Timeout":       b.Timeout != "",
			"Prune":         b.Prune != nil,
			"Wait":          b.Wait != nil,
			"Force":         b.Force != nil,
			"Suspend":       b.Suspend != nil,
			"Patches":       len(b.Patches) > 0,
			"PostBuild":     b.PostBuild != nil,
		}
		for field, isSet := range set {
			if isSet {
				t.Errorf("bundle %q: launcher set the Flux delivery field %s", b.Name, field)
			}
		}
	}
}

// permissivePolicy admits what NoopPolicy's default-deny refuses, so every example
// transforms: example 12 mounts a hostPath volume.
type permissivePolicy struct{ *oam.NoopPolicy }

func (permissivePolicy) AllowHostNetwork() bool { return true }

func (permissivePolicy) AllowPrivileged() bool { return true }

func (permissivePolicy) AllowHostPID() bool { return true }

func (permissivePolicy) AllowHostIPC() bool { return true }

func (permissivePolicy) AllowHostPathVolumes() bool { return true }
