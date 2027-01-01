package oam

import (
	"slices"
	"testing"
)

// givesDomain says what a build does: a host name is asked of a class only if a
// request that names no class, or one of the words the class could serve, takes
// it.
func TestGivesDomainAgreesWithABuild(t *testing.T) {
	class := func(kind, name string, isDefault bool, serves ...string) ClusterClass {
		return ClusterClass{Name: name, Type: kind, Default: isDefault, Serves: serves}
	}
	gw := func(serves ...string) ClusterClass { return class(gatewayKind, "gw", false, serves...) }
	web := func(isDefault bool, serves ...string) ClusterClass {
		return class(ingressClassKind, "web", isDefault, serves...)
	}
	// The class asked about is the first one.
	for name, classes := range map[string][]ClusterClass{
		"no word, the default of the other type serves both": {gw(), web(true, "public", "internal")},
		"no word, the default of the other type serves one":  {gw(), web(true, "public")},
		"no word, no default":                                {gw(), web(false, "public", "internal")},
		"one word the default of the other type takes":       {gw("public"), web(true, "public")},
		"a word of its own beside one the default takes":     {gw("public", "internal"), web(true, "public")},
		"one word both types serve, no default":              {gw("public"), web(false, "public")},
		"itself the default":                                 {class(gatewayKind, "gw", true), web(false, "public", "internal")},
		"the default is of its own type":                     {gw("public"), class(gatewayKind, "main", true, "internal")},
		"alone":                                              {gw()},
	} {
		t.Run(name, func(t *testing.T) {
			c := classes[0]
			words := c.Serves
			if len(words) == 0 {
				words = []string{"public", "internal"}
			}
			written := slices.Clone(classes)
			written[0].Serves = words
			want := false
			for _, alias := range append([]string{""}, words...) {
				taken, _, err := lookupClass(written, RouteClassTypes(), alias)
				// Two types that serve a word are settled by a default, which
				// can be this class: make it one and look again.
				if err != nil {
					chosen := slices.Clone(written)
					chosen[0].Default = true
					taken, _, err = lookupClass(chosen, RouteClassTypes(), alias)
				}
				want = want || err == nil && taken.Name == c.Name && taken.Type == c.Type
			}
			o := &openFinder{spec: ClusterProfileSpec{Classes: classes}}
			if got := o.givesDomain(c); got != want {
				t.Errorf("givesDomain = %t, a build takes the class: %t", got, want)
			}
		})
	}
}
