package traits

import (
	"maps"
	"strings"

	"github.com/go-kure/kure/pkg/stack"
	"k8s.io/apimachinery/pkg/util/validation"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin/components"
)

// PVCHandler handles OAM pvc traits, generating a standalone PersistentVolumeClaim.
// It is the persistentvolumeclaim kind's twin (go-kure/launcher#741): every
// claim field is read, defaulted and built by the kind's own
// components.ParseClaimProperties, ApplyClaimPolicy and GenerateClaim. The
// trait adds only what ownership means: the claim's name (its `name`
// property), the owner's labels and namespace, the owner's bundle, and the
// optional mount into the owner's workload (pvc_mount.go).
type PVCHandler struct{}

// CanHandle returns true for the pvc trait type.
func (h *PVCHandler) CanHandle(traitType string) bool {
	return traitType == "pvc"
}

// classInsteadHint says what the trait takes where a claim's StorageClass name,
// or a `scope`, is written on it.
const classInsteadHint = "the pvc trait names no StorageClass: write `class` (fast, bulk, local or shared), which the Cluster Profile's classes resolve"

// UnsupportedFieldHint points a written storageClassName at `class`, and else
// gives the document check the reason the persistentvolumeclaim kind refuses
// key with: the trait reads a claim through that kind's parser, so its refusals
// are the trait's.
func (h *PVCHandler) UnsupportedFieldHint(key string) string {
	if key == "storageClassName" {
		return classInsteadHint
	}
	return (&components.PersistentVolumeClaimHandler{}).UnsupportedFieldHint(key)
}

// PropertySchema declares the pvc trait's user-facing properties: the
// persistentvolumeclaim kind's with a `class` alias in place of
// storageClassName, plus the claim's `name` and the mount's `mountPath`,
// `workload` and `container`.
func (h *PVCHandler) PropertySchema() map[string]oam.PropertySchema {
	schema := maps.Clone((&components.PersistentVolumeClaimHandler{}).PropertySchema())
	delete(schema, "storageClassName")
	schema["class"] = oam.PropertySchema{
		Type: oam.PropertyTypeClass, Of: []string{"storage.k8s.io/v1/StorageClass"},
		Description: "The kind of storage the claim needs. Unwritten takes the Cluster Profile's default StorageClass class; shared also makes the claim ReadWriteMany.",
	}
	schema["name"] = oam.PropertySchema{Type: oam.PropertyTypeString, Required: true, Description: "Name of the trait's object (a DNS-1123 subdomain): the PersistentVolumeClaim is named <component>-<name>, and a reference writes that whole name. With mountPath, the volume is named <name>, which then has to be a DNS-1123 label."}
	schema["mountPath"] = oam.PropertySchema{Type: oam.PropertyTypeString, Description: "Path at which the claim is mounted; when set, the named containers of the named workloads get the volume mount. workload and container say where; they apply only with mountPath, never to the claim itself. A ReadWriteOnce or ReadWriteOncePod claim that does not also ask for ReadWriteMany holds a Deployment it is mounted into to one replica and the Recreate strategy."}
	maps.Copy(schema, targetProperties(true))
	// The trait's own bound: the kind this schema is taken from declares none.
	return oam.DeclareBounds(schema, map[string][]oam.RefusalClass{"size": {oam.RefusalStorageMaximum}})
}

// Apply parses the trait properties and appends a standalone PVC to the bundle.
func (h *PVCHandler) Apply(trait *oam.Trait, app *stack.Application, bundle *stack.Bundle) error {
	config, err := h.parseProperties(trait, app)
	if err != nil {
		return err
	}
	config.selectorLabels = trait.SelectorLabels(app.Name)
	written, _ := trait.Properties["name"].(string)
	// No Flux object reads a claim, so it stays in the application's namespace.
	if err := claimOwnObjectName(trait, pvcKind, app.Namespace, config.Name, written); err != nil {
		return err
	}

	subAppName, err := resolveSubApplicationName(trait, config.Name)
	if err != nil {
		return err
	}
	pvcApp := stack.NewApplication(
		subAppName,
		app.Namespace,
		config,
	)
	mountPath, _ := trait.Properties["mountPath"].(string)
	spec, err := parseTargets("pvc", trait.Properties, true)
	if err != nil {
		return err
	}
	if mountPath == "" {
		if err := refuseIdleTarget("pvc", spec, "mountPath"); err != nil {
			return err
		}
	} else if err := checkMountableClaim(written, config.Claim); err != nil {
		return errors.Wrapf(err, "PVC %q", config.Name)
	}
	bundle.Applications = append(bundle.Applications, pvcApp)
	if mountPath != "" {
		app.Config = newPVCMountDecorator(app, pvcApp, config, written, mountPath, spec, trait.ComponentType())
	}
	return nil
}

// DeclaredClaim implements oam.TraitClaimer.
func (h *PVCHandler) DeclaredClaim(trait *oam.Trait, component string) (string, string) {
	name, _ := trait.Properties["name"].(string)
	claim, err := traitObjectName(trait, component, name)
	if name == "" || err != nil {
		return "", ""
	}
	// "" for a class left out, and for one the trait is refused for where it is
	// applied. Read as the class is resolved, a named string type included.
	alias, _ := oam.CheckClassAlias(h.PropertySchema()["class"], trait.Properties["class"], "properties.class")
	return claim, alias
}

// claimProperties returns the trait's properties as the claim parser reads them:
// the StorageClass name the engine resolved `class` to, or the one a lowering
// rule set (oam.Trait.SetStorageClassName), as storageClassName.
func claimProperties(trait *oam.Trait) (map[string]any, error) {
	for _, key := range []string{"storageClassName", "scope"} {
		if _, written := trait.Properties[key]; written {
			return nil, errors.Errorf("%s: %s", key, classInsteadHint)
		}
	}
	props := maps.Clone(trait.Properties)
	if props == nil {
		props = map[string]any{}
	}
	class, written := props["class"]
	delete(props, "class")
	// The mount is the trait's own, not the claim's.
	delete(props, "mountPath")
	delete(props, "workload")
	delete(props, "container")
	if written && !oam.IsNullValue(class) {
		props["storageClassName"] = class
	} else if name, set := trait.StorageClassName(); set {
		props["storageClassName"] = name
	}
	return props, nil
}

func (h *PVCHandler) parseProperties(trait *oam.Trait, app *stack.Application) (*PVCTraitConfig, error) {
	props, err := claimProperties(trait)
	if err != nil {
		return nil, err
	}
	name, _ := props["name"].(string)
	if name == "" {
		return nil, errors.New("required property 'name' missing or not a string")
	}
	// The kind's claim name is its component name, which document validation
	// holds to the same rule.
	if errs := validation.IsDNS1123Subdomain(name); len(errs) > 0 {
		return nil, errors.Errorf("PVC name %q is not a valid DNS-1123 subdomain: %s", name, strings.Join(errs, "; "))
	}
	// Composed before the claim is read, so that a refusal of it and a policy's
	// refusal name one claim.
	object, err := traitObjectName(trait, app.Name, name)
	if err != nil {
		return nil, err
	}
	claim, err := components.ParseClaimProperties(props)
	if err != nil {
		return nil, errors.Wrapf(err, "PVC %q", object)
	}
	config := &PVCTraitConfig{Name: object, componentName: app.Name, Claim: claim}
	if components.ClaimAccessModesOmitted(props) {
		reportFill(&config.BuiltinDefaultLog, "pvc", "accessModes")
	}
	return config, nil
}

// PVCTraitConfig implements stack.ApplicationConfig for standalone PVC traits.
type PVCTraitConfig struct {
	// selectorLabels is oam.Trait.SelectorLabels, read at Apply.
	selectorLabels map[string]string
	// Name is the claim's name.
	Name          string
	componentName string
	// Claim carries the claim's fields as the persistentvolumeclaim kind
	// parses them. Claim.Size is "" until a policy default fills an
	// unauthored size.
	Claim components.PVCConfig
	// PolicyDefaultLog holds the defaults ApplyPolicy applied (oam.PolicyDefaultReporter).
	oam.PolicyDefaultLog
	// BuiltinDefaultLog holds the values parseProperties filled
	// (oam.BuiltinDefaultReporter).
	oam.BuiltinDefaultLog
}

// ComponentName returns the OAM component this sub-app belongs to, for resource
// provenance attribution.
func (c *PVCTraitConfig) ComponentName() string { return c.componentName }

// ApplyPolicy applies the kind's storage policy: an unauthored size takes the
// policy default, and the effective size must be positive and within the
// policy maximum. A nil policy means no default and no cap.
func (c *PVCTraitConfig) ApplyPolicy(p oam.EnvironmentPolicy) error {
	if err := components.ApplyReportedClaimPolicy(&c.Claim, p, &c.PolicyDefaultLog); err != nil {
		return errors.Wrapf(err, "PVC %q", c.Name)
	}
	return nil
}

// Generate builds the claim through the kind's GenerateClaim, under the
// trait's name and with the owning component's labels.
func (c *PVCTraitConfig) Generate(app *stack.Application) ([]*client.Object, error) {
	objs, err := components.GenerateClaim(c.Claim, c.Name, app.Namespace, componentLabels(c.selectorLabels, c.componentName))
	if err != nil {
		return nil, errors.Wrapf(err, "PVC %q", c.Name)
	}
	return objs, nil
}
