package kurel

import (
	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/model"
)

// cluster answers what the expressions of a package ask: what the profile
// states, and the facts the values add to it.
type cluster struct {
	oam.ClusterProfileSpec
	facts map[string]fact
}

var _ model.Platform = cluster{}

// newCluster is the cluster of profile, which states nothing where it has no
// Profile. facts are those resolveFacts gave.
func newCluster(profile ProfileSource, facts map[string]fact) cluster {
	c := cluster{facts: facts}
	if profile.Profile != nil {
		c.ClusterProfileSpec = profile.Profile.Spec
	}
	return c
}

// Domain is the domain of the route class that takes alias.
func (c cluster) Domain(alias string) (string, bool, error) { return c.RouteDomain(alias) }

// Fact is what the profile or the values state for name.
func (c cluster) Fact(name string) (string, bool) {
	f, ok := c.facts[name]
	return f.value, ok
}
