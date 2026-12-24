package components

import "github.com/go-kure/launcher/pkg/errors"

// What a package build refuses of the built-in component types
// (oam.PackageBuildRefuser): Helm in any form, and a source that is fetched at
// build time.

func refuseHelmRender() error { return errors.New("kurel renders no Helm chart") }

func refuseFluxHelm() error {
	return errors.New("a package holds no object of Flux's Helm API")
}

// refuseFetch refuses a manifest source with a url; an explicit null reads as
// omitted, as parseManifestSource reads it.
func refuseFetch(props map[string]any) error {
	if v, ok := props["url"]; ok && !isExplicitNull(v) {
		return errors.New("a package build does not fetch; copy the content into the package")
	}
	return nil
}

// RefusePackageBuild implements oam.PackageBuildRefuser.
func (h *HelmTemplateHandler) RefusePackageBuild(map[string]any) error { return refuseHelmRender() }

// RefusePackageBuild implements oam.PackageBuildRefuser.
func (h *HelmReleaseHandler) RefusePackageBuild(map[string]any) error { return refuseFluxHelm() }

// RefusePackageBuild implements oam.PackageBuildRefuser.
func (h *HelmRepositoryHandler) RefusePackageBuild(map[string]any) error { return refuseFluxHelm() }

// RefusePackageBuild implements oam.PackageBuildRefuser.
func (h *HelmChartHandler) RefusePackageBuild(map[string]any) error { return refuseFluxHelm() }

// RefusePackageBuild implements oam.PackageBuildRefuser.
func (h *ManifestsHandler) RefusePackageBuild(props map[string]any) error { return refuseFetch(props) }

// RefusePackageBuild implements oam.PackageBuildRefuser.
func (h *CRDHandler) RefusePackageBuild(props map[string]any) error { return refuseFetch(props) }
