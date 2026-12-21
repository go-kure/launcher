package kurel

import (
	"testing"

	helmv2 "github.com/fluxcd/helm-controller/api/v2"

	"github.com/go-kure/launcher/pkg/oam"
)

// componentRelease returns the HelmRelease generated for component, whatever
// the object is named.
func componentRelease(t *testing.T, apps []oam.GeneratedApplication, component string) *helmv2.HelmRelease {
	t.Helper()
	for _, a := range apps {
		if a.Name != component {
			continue
		}
		for _, p := range a.Objects {
			if p == nil {
				continue
			}
			if hr, ok := (*p).(*helmv2.HelmRelease); ok {
				return hr
			}
		}
	}
	t.Fatalf("no HelmRelease generated for component %q", component)
	return nil
}
