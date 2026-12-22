package registry_test

import (
	"errors"
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin/registry"
)

// capabilityListsPolicy is a policy that holds only the three trait-type lists.
type capabilityListsPolicy struct {
	oam.NoopPolicy
	forbidden, allowed, required []string
}

func (p *capabilityListsPolicy) ForbiddenCapabilities() []string { return p.forbidden }
func (p *capabilityListsPolicy) AllowedCapabilities() []string   { return p.allowed }
func (p *capabilityListsPolicy) RequiredCapabilities() []string  { return p.required }

// transformWithMetadataTrait transforms one webservice that carries the built-in metadata trait,
// written as written (the plain name or the full identity), on a transformer whose built-ins
// declare their identities.
func transformWithMetadataTrait(t *testing.T, written string, policy oam.EnvironmentPolicy) error {
	t.Helper()
	tr := newTransformer()
	if err := registry.DeclareTypes(tr); err != nil {
		t.Fatalf("DeclareTypes: %v", err)
	}
	comp := workload("app", "webservice", nil)
	comp.Traits = []oam.Trait{{Type: written, Properties: map[string]any{"labels": map[string]any{"team": "a"}}}}
	app := &oam.Application{
		APIVersion: oam.SupportedAPIVersion,
		Kind:       "Application",
		Metadata:   oam.Metadata{Name: "pkg", Namespace: "default"},
		Spec:       oam.ApplicationSpec{Components: []oam.Component{comp}},
	}
	_, _, err := tr.TransformWithPolicy(app, oam.TransformContext{Namespace: "default", Policy: policy})
	return err
}

// An environment policy that forbids the full identity of the built-in metadata trait refuses a
// component that carries it, as the plain entry does (go-kure/launcher#1931). The identity entry
// used to forbid nothing, with no message.
func TestCapabilityEntry_FullIdentityOfABuiltinTraitActsAsItsPlainName(t *testing.T) {
	id := registry.TraitTypeIDs()["metadata"]
	for _, entry := range []string{"metadata", id.String(), id.Canonical().String()} {
		for _, written := range []string{"metadata", id.String()} {
			t.Run(entry+" written "+written, func(t *testing.T) {
				var ve *oam.ViolationError
				err := transformWithMetadataTrait(t, written, &capabilityListsPolicy{forbidden: []string{entry}})
				if !errors.As(err, &ve) || ve.Class != oam.RefusalTraitCapability {
					t.Fatalf("a forbid entry %q must refuse the metadata trait: %v", entry, err)
				}
				if err := transformWithMetadataTrait(t, written, &capabilityListsPolicy{allowed: []string{entry}}); err != nil {
					t.Fatalf("an allow entry %q must allow the metadata trait: %v", entry, err)
				}
				if err := transformWithMetadataTrait(t, written, &capabilityListsPolicy{required: []string{entry}}); err != nil {
					t.Fatalf("a require entry %q must be met by the metadata trait: %v", entry, err)
				}
			})
		}
	}
	// Control: a forbid entry for another built-in forbids nothing here.
	other := registry.TraitTypeIDs()["certificate"].String()
	if err := transformWithMetadataTrait(t, "metadata", &capabilityListsPolicy{forbidden: []string{other}}); err != nil {
		t.Fatalf("a forbid entry for another trait must not refuse the metadata trait: %v", err)
	}
}
