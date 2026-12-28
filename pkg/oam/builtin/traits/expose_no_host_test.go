package traits_test

import (
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
)

// go-kure/launcher#2131: an expose that names neither a host nor a rule is told
// so in the words its author writes, not in those of the trait it emits.
func TestExposeWithoutHostnamesAndRules(t *testing.T) {
	const want = `expose needs "hostnames" or "rules"`
	for name, classes := range map[string][]oam.ClusterClass{"ingress": ingressClasses(), "gateway": gatewayClasses()} {
		for written, props := range map[string]obj{
			"nothing":         {},
			"an empty list":   {"hostnames": list{}},
			"both left empty": {"hostnames": nil, "rules": nil},
		} {
			t.Run(name+"/"+written, func(t *testing.T) {
				_, _, err := silentRoute(classes, "expose", props)
				if err == nil || !strings.Contains(err.Error(), want) {
					t.Errorf("error = %v\nwant it to contain %s", err, want)
				}
			})
		}
	}
}
