package kurel

import (
	"slices"

	kustv1 "github.com/fluxcd/kustomize-controller/api/v1"
	"github.com/go-kure/launcher/pkg/oam"
)

const (
	ociKustomizationKindName = "Kustomization.kustomize.toolkit.fluxcd.io"
	ociRepositoryKindName    = "OCIRepository.source.toolkit.fluxcd.io"
)

// ociKustomizationRefs lists what each generated Kustomization reads, as
// "<application>: Kustomization/<name>-><kind>/<name>", in order.
func ociKustomizationRefs(apps []oam.GeneratedApplication) []string {
	var out []string
	for _, a := range apps {
		for _, p := range a.Objects {
			if p == nil {
				continue
			}
			if k, ok := (*p).(*kustv1.Kustomization); ok {
				out = append(out, a.Name+": Kustomization/"+k.Name+"->"+k.Spec.SourceRef.Kind+"/"+k.Spec.SourceRef.Name)
			}
		}
	}
	return out
}

// ociNamesComponent is an oci component on artifact; source is appended under
// its `source` and props under its properties, each a block of YAML lines at
// the right indent.
func ociNamesComponent(name, artifact, source, props string) string {
	return `    - name: ` + name + `
      type: oci
      properties:
        version: 1.4.0
        source:
          url: oci://registry.example.com/org/` + artifact + `
` + source + props
}

// sameSet reports whether a and b hold the same strings, in any order.
func sameSet(a, b []string) bool {
	a, b = slices.Clone(a), slices.Clone(b)
	slices.Sort(a)
	slices.Sort(b)
	return slices.Equal(a, b)
}
