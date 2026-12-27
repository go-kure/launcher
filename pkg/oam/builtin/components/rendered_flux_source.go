package components

import (
	"encoding/json"
	"fmt"
	"maps"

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
	// secret is the component's refusal of a credential in the address, run on a
	// manifests or passthrough object under a policy that forbids explicit
	// secrets; a zero check where the component has none.
	secret rawExplicitSecretCheck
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

// withSecretCheck returns row with the secret check of its kind: refuse, the
// component's own refusal of a credential in the address, run as rawCheck runs
// a typed kind's check. It decodes strictly, unlike the registry check: a
// second spelling of the address field, which the exact decode drops, is
// emitted with an object written as authored.
func withSecretCheck[T any](kind string, row renderedFluxSourceCheck, refuse func(*T) error) renderedFluxSourceCheck {
	free := &policyFreeKind[T]{upstream: row.version.String() + " " + kind + "Spec"}
	row.secret = rawCheck(row.component, kind, free, func(spec *T, _ oam.EnvironmentPolicy) error {
		if err := refuse(spec); err != nil {
			// The component refuses this under every policy, a raw object only
			// under this one, so the text says which.
			return oam.NewPolicyRefusal(oam.RefusalExplicitSecret, err.Error()+", and the environment policy forbids explicit secrets")
		}
		return nil
	})
	return row
}

// unread returns row with key left out of the spec its secret check reads:
// free-form content, where that check reads the address only and its strict
// decode refuses a null inside a list. The object emitted keeps it.
func unread(key string, row renderedFluxSourceCheck) renderedFluxSourceCheck {
	check := row.secret.check
	row.secret.check = func(spec map[string]any, p oam.EnvironmentPolicy) error {
		read := maps.Clone(spec)
		delete(read, key)
		return check(read, p)
	}
	return row
}

// renderedFluxSourceChecks are the kinds whose component holds an address of the
// spec to the allowed registries, by the group and kind of an object. Each has
// the component's secret check too, but Bucket: the bucket component takes a
// user and a password in `endpoint`.
var renderedFluxSourceChecks = map[schema.GroupKind]renderedFluxSourceCheck{
	{Group: sourcev1.GroupVersion.Group, Kind: sourcev1.HelmRepositoryKind}: withSecretCheck(sourcev1.HelmRepositoryKind,
		renderedFluxSourceRow("helmrepository", sourcev1.GroupVersion,
			func(s sourcev1.HelmRepositorySpec, p oam.EnvironmentPolicy) error {
				return (&HelmRepositoryConfig{Spec: s}).ApplyPolicy(p)
			}),
		refuseHelmRepositoryUserinfo),
	{Group: sourcev1.GroupVersion.Group, Kind: sourcev1.OCIRepositoryKind}: withSecretCheck(sourcev1.OCIRepositoryKind,
		renderedFluxSourceRow("ocirepository", sourcev1.GroupVersion,
			func(s sourcev1.OCIRepositorySpec, p oam.EnvironmentPolicy) error {
				return (&OCIRepositoryConfig{Spec: s}).ApplyPolicy(p)
			}),
		refuseOCIRepositoryUserinfo),
	{Group: sourcev1.GroupVersion.Group, Kind: sourcev1.GitRepositoryKind}: withSecretCheck(sourcev1.GitRepositoryKind,
		renderedFluxSourceRow("gitrepository", sourcev1.GroupVersion,
			func(s sourcev1.GitRepositorySpec, p oam.EnvironmentPolicy) error {
				return (&GitRepositoryConfig{Spec: s}).ApplyPolicy(p)
			}),
		refuseGitRepositoryUserinfo),
	{Group: sourcev1.GroupVersion.Group, Kind: sourcev1.BucketKind}: renderedFluxSourceRow("bucket", sourcev1.GroupVersion,
		func(s sourcev1.BucketSpec, p oam.EnvironmentPolicy) error {
			return (&BucketConfig{Spec: s}).ApplyPolicy(p)
		}),
	{Group: helmv2.GroupVersion.Group, Kind: helmv2.HelmReleaseKind}: unread("values", withSecretCheck(helmv2.HelmReleaseKind,
		renderedFluxSourceRow("helmrelease", helmv2.GroupVersion,
			func(s helmv2.HelmReleaseSpec, p oam.EnvironmentPolicy) error {
				return (&HelmReleaseConfig{Spec: s}).ApplyPolicy(p)
			}),
		refuseHelmReleaseChartURLUserinfo)),
	{Group: fluxoperatorv1.GroupVersion.Group, Kind: fluxoperatorv1.ResourceSetInputProviderKind}: unread("defaultValues", withSecretCheck(fluxoperatorv1.ResourceSetInputProviderKind,
		renderedFluxSourceRow(resourceSetInputProviderType, fluxoperatorv1.GroupVersion,
			func(s fluxoperatorv1.ResourceSetInputProviderSpec, p oam.EnvironmentPolicy) error {
				return enforceResourceSetInputProviderURL(&s, p)
			}),
		refuseResourceSetInputProviderUserinfo)),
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
