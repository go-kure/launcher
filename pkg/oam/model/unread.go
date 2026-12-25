package model

import (
	"maps"
	"slices"
	"strings"

	"github.com/go-kure/launcher/pkg/oam"
)

// UnreadInputs returns the paths, such as `inputs.database.size`, of the declared
// inputs and object fields that no expression of the package reads, sorted, the
// topmost of each unread part only. A declaration used whole is read with all
// below it, and one a read only passes through is looked at field by field. The
// switch of a feature is never named.
func (p *Package) UnreadInputs() []string { return slices.Clone(p.unread) }

// unreadInputs holds the declarations against the reads of every expression of c,
// those of a component that a build would skip included.
func unreadInputs(inputs map[string]oam.PropertySchema, c *Compiled) []string {
	var reads [][]string
	for _, s := range c.sites {
		reads = append(reads, s.inputChains...)
	}
	var unread []string
	var walk func(path []string, s oam.PropertySchema)
	walk = func(path []string, s oam.PropertySchema) {
		passed := false
		for _, read := range reads {
			n := min(len(read), len(path))
			if !slices.Equal(read[:n], path[:n]) {
				continue
			}
			if len(read) <= len(path) {
				return
			}
			passed = true
		}
		if !passed {
			unread = append(unread, inputsPrefix+strings.Join(path, "."))
			return
		}
		if s.Type != oam.PropertyTypeObject {
			return
		}
		for _, key := range slices.Sorted(maps.Keys(s.Properties)) {
			if len(path) == 1 && s.EnabledByDefault != nil && key == switchField {
				continue
			}
			walk(append(slices.Clip(path), key), s.Properties[key])
		}
	}
	for _, name := range slices.Sorted(maps.Keys(inputs)) {
		walk([]string{name}, inputs[name])
	}
	return unread
}
