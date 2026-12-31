package oam

import (
	"slices"
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/errors"
)

// A repair offers an alias only where asking for it gets past the lookup.
func TestUnservedAliasHelp_OffersOnlyWhatResolves(t *testing.T) {
	const (
		ingress = "networking.k8s.io/v1/IngressClass"
		gateway = "gateway.networking.k8s.io/v1/Gateway"
		storage = "storage.k8s.io/v1/StorageClass"
	)
	for name, tc := range map[string]struct {
		classes []ClusterClass
		kinds   []string
		alias   string
	}{
		// Two classes serve "internal" and neither is the default.
		"an ambiguous alias": {
			classes: []ClusterClass{{Name: "nginx", Type: ingress, Serves: []string{"internal"}}, {Name: "edge", Type: gateway, Serves: []string{"internal"}}},
			kinds:   []string{ingress, gateway},
			alias:   "public",
		},
		// Another alias is no stand-in for storage that many nodes write.
		"shared storage": {
			classes: []ClusterClass{{Name: "ssd", Type: storage, Default: true, Serves: []string{"fast"}}},
			kinds:   []string{storage},
			alias:   sharedAlias,
		},
	} {
		t.Run(name, func(t *testing.T) {
			_, _, err := lookupClass(tc.classes, tc.kinds, tc.alias)
			_, help := errors.HelpOf(err)
			if help == nil {
				t.Fatalf("no help: %v", err)
			}
			if strings.Contains(help.Repair, "ask for") {
				t.Errorf("repair = %q", help.Repair)
			}
		})
	}
}

// A platform-reserved property is no name an author can write.
func TestUnsupportedField_AllowedNamesAreWritable(t *testing.T) {
	err := newUnsupportedField("properties.extra", "extra", map[string]PropertySchema{
		"host":          {Type: PropertyTypeString},
		"platformClass": {Type: PropertyTypeString, PlatformReserved: true},
	})
	if _, keys := err.Allowed(); !slices.Equal(keys, []string{"host"}) {
		t.Errorf("allowed = %v", keys)
	}
}
