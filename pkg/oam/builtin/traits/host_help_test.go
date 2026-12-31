package traits

import (
	"slices"
	"testing"
)

// The hosts offered are those that the hostnames of the class and the zones of
// the issuer both take.
func TestUsableHosts(t *testing.T) {
	for name, tc := range map[string]struct {
		hostnames, zones, want []string
	}{
		"hostnames alone":          {hostnames: []string{"*.a.test", "b.test"}, want: []string{"any name under a.test", "b.test"}},
		"zones alone":              {zones: []string{"a.test"}, want: []string{"a.test, and any name under it"}},
		"every name in the zones":  {hostnames: []string{"*"}, zones: []string{"a.test"}, want: []string{"a.test, and any name under it"}},
		"a name in no zone":        {hostnames: []string{"app.a.test", "app.other.test"}, zones: []string{"a.test"}, want: []string{"app.a.test"}},
		"a wildcard in a zone":     {hostnames: []string{"*.x.a.test"}, zones: []string{"a.test"}, want: []string{"any name under x.a.test"}},
		"a wildcard of a zone":     {hostnames: []string{"*.a.test"}, zones: []string{"a.test"}, want: []string{"any name under a.test"}},
		"a zone below a wildcard":  {hostnames: []string{"*.a.test"}, zones: []string{"x.a.test"}, want: []string{"x.a.test, and any name under it"}},
		"nothing that both accept": {hostnames: []string{"a.test"}, zones: []string{"other.test"}},
		"the case does not count":  {hostnames: []string{"App.A.test"}, zones: []string{"a.TEST"}, want: []string{"App.A.test"}},
	} {
		t.Run(name, func(t *testing.T) {
			if got := usableHosts(tc.hostnames, tc.zones); !slices.Equal(got, tc.want) {
				t.Errorf("usableHosts = %q, want %q", got, tc.want)
			}
		})
	}
}
