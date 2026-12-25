package traits

import (
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"

	"github.com/go-kure/kure/pkg/stack"
	"k8s.io/apimachinery/pkg/util/validation"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin/components"
)

// The `secret` trait's other form: the Secret of a helm component's
// secretValues, whose values a lowering rule hands over beside the properties
// (oam.Trait.SetLiteralSecretData). No document can write it.

// declaresNoKey reports whether the value of keys is nothing, a null or an empty
// list or array. It goes by the value and not by its Go type, which a rule
// chooses.
func declaresNoKey(v any) bool {
	if v == nil {
		return true
	}
	list := reflect.ValueOf(v)
	return (list.Kind() == reflect.Slice || list.Kind() == reflect.Array) && list.Len() == 0
}

// applyLiteral appends the Secret holding data to the bundle. Its name is the
// whole name the rule set, else `<component>-<name>`, and it mounts nothing
// into the owner's workload.
//
// The Secret is written into the build output with its values base64-encoded,
// not encrypted. An environment policy may forbid it
// (oam.ExplicitSecretPolicy); the violation names the component. No error
// raised here carries a value.
func (h *SecretHandler) applyLiteral(trait *oam.Trait, app *stack.Application, bundle *stack.Bundle, data map[string]any) error {
	name, ok := trait.Properties["name"].(string)
	if !ok || name == "" {
		return errors.New("required property 'name' missing or not a string")
	}
	if errs := validation.IsDNS1123Subdomain(name); len(errs) > 0 {
		return errors.Errorf("secret trait: name %q is not a valid DNS-1123 subdomain: %s", name, strings.Join(errs, "; "))
	}
	// Nothing else is read beside the values, so a property a rule set as well
	// would be lost without a word.
	for _, key := range slices.Sorted(maps.Keys(trait.Properties)) {
		if key == "name" || (key == "keys" && declaresNoKey(trait.Properties[key])) || oam.IsEngineTraitProperty(key) {
			continue
		}
		return errors.Errorf("secret trait %q: a trait given literal values takes no property %q", name, key)
	}
	objectName, err := traitObjectName(trait, app.Name, name)
	if err != nil {
		return err
	}
	// The name is claimed in the namespace the Secret lands in: the Flux
	// namespace when the component's Flux object reads it (FluxNamespaceInput),
	// else the application's. The trait generates it.
	if err := trait.ClaimGeneratedObjectName(secretKind, app.Namespace, objectName, "name", "Secret", objectName); err != nil {
		return err
	}

	secret, err := components.ParseSecretProperties(map[string]any{"stringData": data})
	if err != nil {
		return errors.Wrapf(err, "secret trait %q", name)
	}
	cfg := &SecretConfig{
		Name:           objectName,
		componentName:  app.Name,
		selectorLabels: trait.SelectorLabels(app.Name),
		Secret:         secret,
	}
	subAppName, err := resolveSubApplicationName(trait, objectName)
	if err != nil {
		return err
	}
	bundle.Applications = append(bundle.Applications, stack.NewApplication(subAppName, app.Namespace, cfg))
	return nil
}

// SecretConfig is the config of a Secret whose values the build carries: a helm
// component's secretValues.
type SecretConfig struct {
	// selectorLabels is oam.Trait.SelectorLabels, read at Apply.
	selectorLabels map[string]string
	// Name is the Secret's name.
	Name          string
	componentName string
	// Secret carries the entries, type and immutable as
	// components.ParseSecretProperties parses them.
	Secret components.SecretConfig
}

// ComponentName returns the OAM component this sub-app belongs to, for resource
// provenance attribution.
func (c *SecretConfig) ComponentName() string { return c.componentName }

// FluxNamespaceInput names the Secret, so it follows its component's Flux
// object to the Flux namespace when that object reads it (a helmrelease's
// valuesFrom). Satisfies pkg/oam.fluxNamespaceInput.
func (c *SecretConfig) FluxNamespaceInput() (kind, name string) { return "Secret", c.Name }

// ProducesFluxNamespaceInput is true: the trait creates the Secret it names.
// Satisfies pkg/oam.fluxNamespaceProducer.
func (c *SecretConfig) ProducesFluxNamespaceInput() bool { return true }

// IsFluxNamespaceInputObject is true: the Secret is the trait's own object,
// with the content the author gave it, not one a controller makes.
// Satisfies pkg/oam.fluxNamespaceInputObject.
func (c *SecretConfig) IsFluxNamespaceInputObject() bool { return true }

// ApplyPolicy refuses the Secret under a policy that forbids explicit secrets
// (oam.ExplicitSecretPolicy). A policy that does not implement that interface
// allows it. The transform reports the refusal as a violation naming the
// component.
func (c *SecretConfig) ApplyPolicy(policy oam.EnvironmentPolicy) error {
	if !oam.ExplicitSecretsAllowed(policy) {
		return oam.NewPolicyRefusal(oam.RefusalExplicitSecret, fmt.Sprintf("secret %q: the environment policy forbids explicit secrets; reference a Secret created out of band instead", c.Name))
	}
	return nil
}

// Generate builds the Secret through components.GenerateSecret, under the
// trait's name and with the owning component's labels. The name is Name, not
// the sub-application's: a consumer may name the sub-application apart
// (go-kure/launcher#787), and every reference goes by Name (a helmrelease's
// valuesFrom, FluxNamespaceInput). A config built directly without one is
// named after its application.
func (c *SecretConfig) Generate(app *stack.Application) ([]*client.Object, error) {
	name := c.Name
	if name == "" {
		name = app.Name
	}
	return components.GenerateSecret(c.Secret, name, app.Namespace, componentLabels(c.selectorLabels, c.componentName))
}

var _ oam.Enforceable = (*SecretConfig)(nil)
