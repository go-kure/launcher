package components

import (
	"maps"

	"github.com/go-kure/kure/pkg/stack"
	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin"
)

// PersistentVolumeClaimHandler handles OAM persistentvolumeclaim components:
// the kind-named projection of corev1.PersistentVolumeClaim
// (go-kure/launcher#702).
//
// It emits the claim and nothing else. The component name is the claim's
// name, so a workload volume's `claimName` names it. The claim is built by the
// same BuildPVC as a workload's `pvc` volume, and the `pvc` trait is this
// kind's twin: it runs the same ParseClaimProperties, ApplyClaimPolicy and
// GenerateClaim (go-kure/launcher#741). A claim that names no StorageClass
// takes the Cluster Profile's default class (FillClassDefaults); the trait
// names one by `class`, the kind by storageClassName.
type PersistentVolumeClaimHandler struct{}

// CanHandle returns true for the persistentvolumeclaim component type.
func (h *PersistentVolumeClaimHandler) CanHandle(componentType string) bool {
	return componentType == "persistentvolumeclaim"
}

// FillClassDefaults gives a claim that leaves storageClassName unauthored
// (absent or null) the name of the Cluster Profile's default StorageClass class
// (oam.ComponentClassFiller). An authored value, "" included, wins.
func (h *PersistentVolumeClaimHandler) FillClassDefaults(props map[string]any, lctx oam.LoweringContext) (map[string]any, error) {
	if _, present := authoredValue(props, "storageClassName"); present {
		return props, nil
	}
	class, ok := lctx.DefaultStorageClass("storageClassName")
	if !ok {
		return props, nil
	}
	out := maps.Clone(props)
	if out == nil {
		out = map[string]any{}
	}
	out["storageClassName"] = class
	return out, nil
}

// DeclaredClaim implements oam.ComponentClaimer.
func (h *PersistentVolumeClaimHandler) DeclaredClaim(component *oam.Component) (string, string) {
	class, _ := component.Properties["storageClassName"].(string)
	return component.ObjectName(), class
}

// PropertySchema declares the persistentvolumeclaim component's user-facing
// properties.
func (h *PersistentVolumeClaimHandler) PropertySchema() map[string]oam.PropertySchema {
	return derivedSchema("persistentvolumeclaim", h.schema)
}

// schema derives what PropertySchema publishes.
func (h *PersistentVolumeClaimHandler) schema() map[string]oam.PropertySchema {
	modes := make([]any, 0, len(validAccessModes))
	for _, m := range []corev1.PersistentVolumeAccessMode{corev1.ReadWriteOnce, corev1.ReadOnlyMany, corev1.ReadWriteMany, corev1.ReadWriteOncePod} {
		modes = append(modes, string(m))
	}
	schema := map[string]oam.PropertySchema{
		"size": {
			Type:        oam.PropertyTypeString,
			Description: "Requested storage as a positive Kubernetes quantity (e.g. 10Gi). May instead come from an EnvironmentPolicy storage default.",
		},
		"storageClassName": {
			Type:        oam.PropertyTypeString,
			Description: "StorageClass backing the claim. Unset takes the Cluster Profile's default StorageClass class, else the cluster's own default; an empty string requests no class (no dynamic provisioning).",
		},
		"accessModes": {
			Type:        oam.PropertyTypeArray,
			Default:     []any{string(corev1.ReadWriteOnce)},
			Description: "Access modes requested for the claim. ReadWriteOncePod must be the only mode.",
			Items:       &oam.PropertySchema{Type: oam.PropertyTypeString, Enum: modes, Description: "A volume access mode."},
		},
		"volumeMode": {
			Type:        oam.PropertyTypeString,
			Enum:        []any{string(corev1.PersistentVolumeFilesystem), string(corev1.PersistentVolumeBlock)},
			Description: "The claim's volumeMode. Unset leaves it to the API server, which defaults it to Filesystem; Block provisions a raw block device.",
		},
	}
	maps.Copy(schema, schemaClaimSpec())
	return withAPIDepth("persistentvolumeclaim", oam.DeclareBounds(schema, map[string][]oam.RefusalClass{"size": {oam.RefusalStorageMaximum}}))
}

// ToApplicationConfig converts an OAM persistentvolumeclaim component to a
// PersistentVolumeClaimConfig.
func (h *PersistentVolumeClaimHandler) ToApplicationConfig(component *oam.Component, namespace string) (stack.ApplicationConfig, error) {
	c, err := parsePersistentVolumeClaim(component)
	if err != nil {
		return nil, err
	}
	c.Namespace = namespace
	c.selectorLabels = component.SelectorLabels()
	return c, nil
}

// PersistentVolumeClaimConfig implements stack.ApplicationConfig for
// persistentvolumeclaim components.
type PersistentVolumeClaimConfig struct {
	// selectorLabels is oam.Component.SelectorLabels, read at parse.
	selectorLabels map[string]string
	Name           string
	// ObjectName names the PersistentVolumeClaim (oam.Component.ObjectName);
	// its labels keep Name. Empty for the application's name.
	ObjectName string
	// Metadata is the labels and annotations authored for the
	// PersistentVolumeClaim (oam.Component.ObjectMetadata).
	Metadata  oam.ObjectMetadata
	Namespace string
	// Claim carries the claim's fields; its Name is unused, since Generate
	// names the claim by ObjectName or after the Application. Claim.Size is "" until a policy
	// default fills an unauthored size.
	Claim PVCConfig
	// PolicyDefaultLog holds the defaults ApplyPolicy applied (oam.PolicyDefaultReporter).
	oam.PolicyDefaultLog
}

// ApplyPolicy fills an unauthored size from the policy's storage default and
// enforces the policy's maximum.
func (c *PersistentVolumeClaimConfig) ApplyPolicy(p oam.EnvironmentPolicy) error {
	return ApplyReportedClaimPolicy(&c.Claim, p, &c.PolicyDefaultLog)
}

// Generate creates the PersistentVolumeClaim, named and labelled after the
// Application.
func (c *PersistentVolumeClaimConfig) Generate(app *stack.Application) ([]*client.Object, error) {
	objs, err := GenerateClaim(c.Claim, kindObjectName(c.ObjectName, app.Name), app.Namespace, componentSelectorLabels(c.selectorLabels, app.Name))
	if err != nil {
		return nil, err
	}
	return kindObject(*objs[0], c.Metadata)
}

// parsePersistentVolumeClaim reads a persistentvolumeclaim component's
// properties.
func parsePersistentVolumeClaim(component *oam.Component) (*PersistentVolumeClaimConfig, error) {
	claim, err := ParseClaimProperties(component.Properties)
	if err != nil {
		return nil, err
	}
	return &PersistentVolumeClaimConfig{Name: component.Name, ObjectName: componentObjectName(component), Metadata: component.ObjectMetadata(), Claim: claim}, nil
}

// The three functions below are the kind's whole claim path: parse, policy,
// generate. The pvc trait, the kind's twin (go-kure/launcher#741), runs the
// same three, so the two build the same claim from the same properties and
// differ only in what ownership means: the claim's name, its labels, its
// namespace and the bundle it is placed in, all passed to GenerateClaim.

// ParseClaimProperties reads a claim's size, storageClassName, accessModes
// and volumeMode with the parsers a workload's `pvc` volume uses for the same
// fields, then the fields only a standalone claim authors (parseClaimSpec).
// Keys it does not know are left to the caller, such as the pvc trait's `name`.
// The returned Name is unset.
func ParseClaimProperties(props map[string]any) (PVCConfig, error) {
	var claim PVCConfig
	if size, present, err := parseStringField(props, "size", "size"); err != nil {
		return PVCConfig{}, err
	} else if present {
		// An authored size is checked now; an unauthored one waits for the
		// policy default (ApplyClaimPolicy).
		if err := validateClaimSize(size); err != nil {
			return PVCConfig{}, err
		}
		claim.Size = size
	}

	storageClass, explicitEmpty, err := parseStorageClassKey(props, "storageClassName", "storageClassName")
	if err != nil {
		return PVCConfig{}, err
	}
	claim.StorageClass = storageClass
	claim.StorageClassExplicitEmpty = explicitEmpty

	accessModes, err := parseAccessModes(props)
	if err != nil {
		return PVCConfig{}, err
	}
	claim.AccessModes = accessModes

	if vm, present, err := parseStringField(props, "volumeMode", "volumeMode"); err != nil {
		return PVCConfig{}, err
	} else if present {
		mode, err := parseVolumeModeValue(vm, "volumeMode")
		if err != nil {
			return PVCConfig{}, err
		}
		claim.VolumeMode = mode
	}

	spec, err := parseClaimSpec(props)
	if err != nil {
		return PVCConfig{}, err
	}
	claim.Spec = spec
	return claim, nil
}

// ApplyClaimPolicy fills an unauthored claim size from the policy's storage
// default and enforces the policy's maximum. Precedence: authored > policy
// default; with neither, the size is refused. A nil policy means no default
// and no cap.
func ApplyClaimPolicy(claim *PVCConfig, p oam.EnvironmentPolicy) error {
	return ApplyReportedClaimPolicy(claim, p, &oam.PolicyDefaultLog{})
}

// ApplyReportedClaimPolicy is ApplyClaimPolicy that also reports a size filled
// from the policy default to log, as the value at `size` from DefaultStorageSize.
// A config that embeds an oam.PolicyDefaultLog passes it here so the engine's
// provenance report carries the default.
func ApplyReportedClaimPolicy(claim *PVCConfig, p oam.EnvironmentPolicy, log *oam.PolicyDefaultLog) error {
	if p != nil && claim.Size == "" {
		claim.Size = p.DefaultStorageSize()
		if claim.Size != "" {
			log.ReportPolicyDefault("size", "DefaultStorageSize", "")
		}
	}
	if err := validateClaimSize(claim.Size); err != nil {
		return err
	}
	if p != nil {
		return enforceMaxStorageSize(claim.Size, p.MaxStorageSize())
	}
	return nil
}

// GenerateClaim builds the claim under name in namespace with labels. It
// checks the size again, so a config built without ApplyClaimPolicy cannot
// emit a claim with no size.
func GenerateClaim(claim PVCConfig, name, namespace string, labels map[string]string) ([]*client.Object, error) {
	if err := validateClaimSize(claim.Size); err != nil {
		return nil, err
	}
	claim.Name = name
	pvc, err := BuildPVC(claim, namespace, labels)
	if err != nil {
		return nil, err
	}
	obj := client.Object(pvc)
	return []*client.Object{&obj}, nil
}

// validateClaimSize refuses an unset or non-positive size.
func validateClaimSize(size string) error {
	if size == "" {
		return errors.New("size: required (author it, or set an EnvironmentPolicy storage default)")
	}
	qty, err := builtin.ParseQuantity(size)
	if err != nil {
		return errors.Errorf("size: invalid quantity %q: %w", size, err)
	}
	if qty.Sign() <= 0 {
		return errors.Errorf("size: must be positive, got %q", size)
	}
	return nil
}
