package kurel

import (
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
)

// dependsOn is a dependency policy ordering component after on.
func dependsOn(component, on string) []oam.ApplicationPolicy {
	return []oam.ApplicationPolicy{{Name: "order", Type: "dependency", Properties: map[string]any{
		"rules": []any{map[string]any{"component": component, "dependsOn": []any{on}}},
	}}}
}

// ociBuildWaiting is ociBuild for a delivery that makes a group Ready only once
// its Flux objects are when wait is set (TransformContext.GroupsWaitForFluxObjects).
func ociBuildWaiting(t *testing.T, fluxNS string, wait bool, policies []oam.ApplicationPolicy, comps ...oam.Component) (map[string]ociObject, error) {
	t.Helper()
	app := &oam.Application{
		APIVersion: oam.SupportedAPIVersion,
		Kind:       "Application",
		Metadata:   oam.Metadata{Name: "app", Namespace: "default"},
		Spec:       oam.ApplicationSpec{Components: comps, Policies: policies},
	}
	capabilities := map[string]oam.CapabilityBinding{
		"certificate": {Rendering: map[string]any{"issuerRef": map[string]any{"name": "letsencrypt-prod", "kind": "ClusterIssuer"}}},
	}
	cluster, err := NewBuiltinTransformer().Transform(app, oam.TransformContext{FluxNamespace: fluxNS, GroupsWaitForFluxObjects: wait, Domain: kurelDomain, Capabilities: capabilities})
	if err != nil {
		return nil, err
	}
	apps, err := oam.GenerateApplications(cluster)
	if err != nil {
		return nil, err
	}
	if err := oam.CheckInDocumentCollisions(apps); err != nil {
		return nil, err
	}
	got := map[string]ociObject{}
	for _, a := range apps {
		for _, o := range a.Objects {
			if o != nil {
				got[(*o).GetObjectKind().GroupVersionKind().Kind+" "+(*o).GetNamespace()+"/"+(*o).GetName()] = ociObject{(*o).GetNamespace(), a.Component}
			}
		}
	}
	return got, nil
}

// requireOCIObjects fails for each of want ("Kind ns/name") got lacks.
func requireOCIObjects(t *testing.T, got map[string]ociObject, want ...string) {
	t.Helper()
	for _, w := range want {
		if _, ok := got[w]; !ok {
			t.Errorf("no %s among the generated objects; got %v", w, got)
		}
	}
}

// ociObject is where a generated object landed and the component that owns
// it ("" for one the document as a whole owns).
type ociObject struct{ namespace, component string }

// ociBuild transforms comps and policies with fluxNS as the Flux namespace
// ("" for none), as kurel build does, checks the generated objects for
// in-document collisions, and returns every object keyed "Kind ns/name", as
// fluxNSBuild keys them.
func ociBuild(t *testing.T, fluxNS string, policies []oam.ApplicationPolicy, comps ...oam.Component) (map[string]ociObject, error) {
	t.Helper()
	return ociBuildWaiting(t, fluxNS, false, policies, comps...)
}
