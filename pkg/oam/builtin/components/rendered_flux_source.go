package components

import (
	"encoding/json"
	"fmt"

	fluxoperatorv1 "github.com/controlplaneio-fluxcd/flux-operator/api/v1"
	helmv2 "github.com/fluxcd/helm-controller/api/v2"
	sourcev1 "github.com/fluxcd/source-controller/api/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"
	exactjson "sigs.k8s.io/json"

	"github.com/go-kure/launcher/pkg/oam"
)

// This file holds the address of a Flux source or HelmRelease that arrives as a
// finished object (rendered by a chart, in a manifests source, in a passthrough
// component) to the allowed registries (go-kure/launcher#2234). The check is the
// one of the component of the object's kind, never a copy of it.

// renderedFluxSourceCheck is the address check of one kind.
type renderedFluxSourceCheck struct {
	// component is the type of the component of the kind.
	component string
	// version is the API version the object is read in.
	version schema.GroupVersion
	// check holds the spec of an object of the kind to the component's check.
	check func(spec map[string]any, p oam.EnvironmentPolicy) error
}

// renderedFluxSourceRow is the row of one kind: its spec decoded into the
// upstream type, then the component's check. The decode reads field names as
// the API server does: exactly, a name in another case and a field the type does
// not declare being dropped, so that an object emitted as written is read the
// same way.
func renderedFluxSourceRow[T any](component string, version schema.GroupVersion, check func(T, oam.EnvironmentPolicy) error) renderedFluxSourceCheck {
	return renderedFluxSourceCheck{component: component, version: version, check: func(spec map[string]any, p oam.EnvironmentPolicy) error {
		var decoded T
		data, err := json.Marshal(spec)
		if err == nil {
			err = exactjson.UnmarshalCaseSensitivePreserveInts(data, &decoded)
		}
		if err != nil {
			// The decode error is not carried: it can quote the value it failed on.
			return oam.NewPolicyRefusal(oam.RefusalUnreadableObject, fmt.Sprintf("spec: does not decode as the %s component reads it, so its address cannot be checked against the allowed registries", component))
		}
		return check(decoded, p)
	}}
}

// renderedFluxSourceChecks are the kinds whose component holds an address of the
// spec to the allowed registries, by the group and kind of an object.
var renderedFluxSourceChecks = map[schema.GroupKind]renderedFluxSourceCheck{
	{Group: sourcev1.GroupVersion.Group, Kind: sourcev1.HelmRepositoryKind}: renderedFluxSourceRow("helmrepository", sourcev1.GroupVersion,
		func(s sourcev1.HelmRepositorySpec, p oam.EnvironmentPolicy) error {
			return (&HelmRepositoryConfig{Spec: s}).ApplyPolicy(p)
		}),
	{Group: sourcev1.GroupVersion.Group, Kind: sourcev1.OCIRepositoryKind}: renderedFluxSourceRow("ocirepository", sourcev1.GroupVersion,
		func(s sourcev1.OCIRepositorySpec, p oam.EnvironmentPolicy) error {
			return (&OCIRepositoryConfig{Spec: s}).ApplyPolicy(p)
		}),
	{Group: sourcev1.GroupVersion.Group, Kind: sourcev1.GitRepositoryKind}: renderedFluxSourceRow("gitrepository", sourcev1.GroupVersion,
		func(s sourcev1.GitRepositorySpec, p oam.EnvironmentPolicy) error {
			return (&GitRepositoryConfig{Spec: s}).ApplyPolicy(p)
		}),
	{Group: sourcev1.GroupVersion.Group, Kind: sourcev1.BucketKind}: renderedFluxSourceRow("bucket", sourcev1.GroupVersion,
		func(s sourcev1.BucketSpec, p oam.EnvironmentPolicy) error {
			return (&BucketConfig{Spec: s}).ApplyPolicy(p)
		}),
	{Group: helmv2.GroupVersion.Group, Kind: helmv2.HelmReleaseKind}: renderedFluxSourceRow("helmrelease", helmv2.GroupVersion,
		func(s helmv2.HelmReleaseSpec, p oam.EnvironmentPolicy) error {
			return (&HelmReleaseConfig{Spec: s}).ApplyPolicy(p)
		}),
	{Group: fluxoperatorv1.GroupVersion.Group, Kind: fluxoperatorv1.ResourceSetInputProviderKind}: renderedFluxSourceRow(resourceSetInputProviderType, fluxoperatorv1.GroupVersion,
		func(s fluxoperatorv1.ResourceSetInputProviderSpec, p oam.EnvironmentPolicy) error {
			return enforceResourceSetInputProviderURL(&s, p)
		}),
}

// enforceRenderedFluxSource holds obj, where it is of a kind in
// renderedFluxSourceChecks, to the check of the component of its kind. Under a
// policy that lists no registry it reads nothing. An object in another API
// version than the component's, or whose spec does not decode, is refused as
// unreadable rather than passed. Every caller yields objects that state their
// apiVersion and kind.
func enforceRenderedFluxSource(obj client.Object, p oam.EnvironmentPolicy) error {
	if len(p.AllowedRegistries()) == 0 {
		return nil
	}
	gvk := obj.GetObjectKind().GroupVersionKind()
	row, ok := renderedFluxSourceChecks[gvk.GroupKind()]
	if !ok {
		return nil
	}
	if gvk.GroupVersion() != row.version {
		return oam.NewPolicyRefusal(oam.RefusalUnreadableObject, fmt.Sprintf("apiVersion %q: the %s component reads a %s as %s only, so the address of this one cannot be checked against the allowed registries", gvk.GroupVersion(), row.component, gvk.Kind, row.version))
	}
	spec, ok := rawObjectSpec(obj)
	if !ok {
		return oam.NewPolicyRefusal(oam.RefusalUnreadableObject, fmt.Sprintf("spec: cannot be read as a JSON object, so its address cannot be checked against the allowed registries (the %s component reads one)", row.component))
	}
	return row.check(spec, p)
}
