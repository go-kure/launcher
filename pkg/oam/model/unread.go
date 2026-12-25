package model

import (
	"slices"
	"strconv"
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
			unread = append(unread, unreadPath(path))
			return
		}
		if s.Type != oam.PropertyTypeObject {
			return
		}
		for key, field := range s.Properties {
			if len(path) == 1 && s.EnabledByDefault != nil && key == switchField {
				continue
			}
			walk(append(slices.Clip(path), key), field)
		}
	}
	for name, s := range inputs {
		walk([]string{name}, s)
	}
	slices.Sort(unread)
	return unread
}

// unreadPath writes the path of a declaration. A key that holds a dot or a `[`
// stands quoted in brackets, so that two declarations get two paths.
func unreadPath(path []string) string {
	out := inputsPrefix + path[0]
	for _, key := range path[1:] {
		if strings.ContainsAny(key, ".[") {
			out += "[" + strconv.Quote(key) + "]"
		} else {
			out += "." + key
		}
	}
	return out
}
