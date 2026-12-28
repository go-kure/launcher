package oam_test

import (
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
)

const (
	storageKind = "storage.k8s.io/v1/StorageClass"
	gatewayKind = "gateway.networking.k8s.io/v1/Gateway"
	ingressKind = "networking.k8s.io/v1/IngressClass"
)

// go-kure/launcher#2131: the refusal of an alias no class serves says which
// classes of those kinds there are.
func TestMissingClassRefusalListsTheClasses(t *testing.T) {
	storage := func(name string, def bool, serves ...string) oam.ClusterClass {
		return oam.ClusterClass{Name: name, Type: storageKind, Default: def, Serves: serves}
	}
	for _, tc := range []struct {
		name    string
		kinds   []string
		alias   string
		classes []oam.ClusterClass
		want    string
	}{
		{
			name: "one kind", kinds: []string{storageKind}, alias: "shared",
			classes: []oam.ClusterClass{storage("standard", true), storage("fast", false, "encrypted", "replicated")},
			want:    `; the Cluster Profile lists these StorageClass classes: "standard" (default), "fast" (serves "encrypted", "replicated")`,
		},
		{
			name: "no class of the kind", kinds: []string{storageKind}, alias: "shared",
			classes: []oam.ClusterClass{{Name: "nginx", Type: ingressKind, Default: true}},
			want:    `; the Cluster Profile lists no StorageClass class`,
		},
		{
			name: "two kinds", kinds: []string{gatewayKind, ingressKind}, alias: "public",
			classes: []oam.ClusterClass{
				{Name: "office", Type: gatewayKind, Default: true, Serves: []string{"internal"}},
				storage("standard", true),
				{Name: "nginx", Type: ingressKind},
			},
			want: `; the Cluster Profile lists these Gateway or IngressClass classes: Gateway "office" (default, serves "internal"), IngressClass "nginx"`,
		},
		{
			name: "more than five", kinds: []string{storageKind}, alias: "shared",
			classes: []oam.ClusterClass{
				storage("a", false), storage("b", false), storage("c", false), storage("d", false),
				storage("e", false), storage("f", false), storage("g", false),
			},
			want: `; the Cluster Profile lists these StorageClass classes: "a", "b", "c", "d", "e" and 2 more`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, _, err := oam.ClassFor(tc.classes, tc.kinds, tc.alias)
			if err == nil || !strings.HasSuffix(err.Error(), tc.want) {
				t.Errorf("error = %v\nwant it to end %s", err, tc.want)
			}
		})
	}
}
