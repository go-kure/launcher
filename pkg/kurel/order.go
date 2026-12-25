package kurel

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam/model"
)

// The components of a package come in the order their reads give. Transform
// orders by the dependency policy only, so the reads become one.

// policyLink is one "component comes after after" of the package, and how the
// package says it.
type policyLink struct {
	component, after, said string
}

// checkPolicyOrder refuses a rule of a dependency policy that closes a cycle with
// a read: the read is built in, so the rule would reverse it. A cycle of rules
// alone is left to Transform.
func checkPolicyOrder(policies []packagePolicy, reads []model.ComponentOrder) error {
	after := map[string][]policyLink{}
	add := func(l policyLink) { after[l.component] = append(after[l.component], l) }
	read := func(r model.ComponentOrder) policyLink {
		return policyLink{r.Component, r.After, strconv.Quote(r.Component) + " reads components." + r.After + " (" + r.Path + ")"}
	}
	for _, r := range reads {
		add(read(r))
	}
	for i, p := range policies {
		for j, r := range p.rules {
			at := indexed(indexed("spec.policies", i)+".properties.rules", j)
			for _, dep := range r.dependsOn {
				add(policyLink{r.component, dep, fmt.Sprintf("%s says %q depends on %q", at, r.component, dep)})
			}
		}
	}
	for _, r := range reads {
		if back := linkPath(after, r.After, r.Component); back != nil {
			said := []string{read(r).said}
			for _, l := range back {
				said = append(said, l.said)
			}
			return errors.Errorf("a dependency policy cannot reverse a read: %s", strings.Join(said, ", "))
		}
	}
	return nil
}

// linkPath is the shortest chain of links that puts from after to, or nil.
func linkPath(after map[string][]policyLink, from, to string) []policyLink {
	reached := map[string]policyLink{}
	for queue := []string{from}; len(queue) > 0; queue = queue[1:] {
		for _, l := range after[queue[0]] {
			if _, seen := reached[l.after]; seen || l.after == from {
				continue
			}
			reached[l.after] = l
			queue = append(queue, l.after)
		}
	}
	var path []policyLink
	for at := to; at != from; {
		l, ok := reached[at]
		if !ok {
			return nil
		}
		path = append(path, l)
		at = l.component
	}
	slices.Reverse(path)
	return path
}

// readPolicy is the dependency policy the reads come to, under a name no policy
// of the package has. reads holds the pairs of one reading entry together.
func readPolicy(policies []packagePolicy, reads []model.ComponentOrder) packagePolicy {
	taken := func(name string) bool {
		return slices.ContainsFunc(policies, func(p packagePolicy) bool { return p.name == name })
	}
	policy := packagePolicy{name: "reads", typ: dependencyType}
	for i := 2; taken(policy.name); i++ {
		policy.name = "reads-" + strconv.Itoa(i)
	}
	for _, r := range reads {
		if n := len(policy.rules); n == 0 || policy.rules[n-1].component != r.Component {
			policy.rules = append(policy.rules, dependencyRule{component: r.Component})
		}
		last := &policy.rules[len(policy.rules)-1]
		last.dependsOn = append(last.dependsOn, r.After)
	}
	return policy
}
