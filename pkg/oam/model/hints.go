package model

import (
	"slices"
	"strconv"
)

// This file answers what a validation of a package asks of its compiled
// expressions, without evaluating any of them.

// ReadFiles returns the paths of the data files the expressions of the package
// read, sorted, each once.
func (p *Package) ReadFiles() []string {
	paths := make([]string, len(p.reads))
	for i, r := range p.reads {
		paths[i] = r.path
	}
	slices.Sort(paths)
	return slices.Compact(paths)
}

// ForeignImages returns the indexes in spec.components of the entries whose
// property `image` is a text that reads none of imageInputs. An entry whose
// text reads a local, another entry, its loop variable or `inputs` whole is left
// out: the text does not say where its value comes from.
func (p *Package) ForeignImages(imageInputs []string) []int {
	var found []int
	for i, c := range p.compiled.components {
		if _, text := c.Properties["image"].(string); !text {
			continue
		}
		s := p.componentSite(i, ".properties.image")
		if s == nil || s.open() {
			continue
		}
		if !slices.ContainsFunc(s.inputChains, func(chain []string) bool { return slices.Contains(imageInputs, chain[0]) }) {
			found = append(found, i)
		}
	}
	return found
}

// NamesWithoutSelf returns the indexes in spec.components of the entries that
// state a name which does not read `self.name`. It leaves out the entries
// ForeignImages leaves out for what their text reads.
func (p *Package) NamesWithoutSelf() []int {
	var found []int
	for i := range p.compiled.components {
		if s := p.componentSite(i, ".name"); s != nil && !s.open() && !s.readsSelfName {
			found = append(found, i)
		}
	}
	return found
}

// componentSite is the compiled site at suffix of entry i, or nil.
func (p *Package) componentSite(i int, suffix string) *site {
	return p.compiled.sites["spec.components["+strconv.Itoa(i)+"]"+suffix]
}

// open says whether the value of the site can come from somewhere its text does
// not say.
func (s *site) open() bool {
	return s.readsLoop || s.readsOther ||
		slices.ContainsFunc(s.inputChains, func(chain []string) bool { return len(chain) == 0 })
}
