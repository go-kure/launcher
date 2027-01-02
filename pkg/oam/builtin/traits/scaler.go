package traits

import (
	"strings"

	"github.com/go-kure/kure/pkg/kubernetes"
	"github.com/go-kure/kure/pkg/stack"
	autoscalingv2 "k8s.io/api/autoscaling/v2"
	policyv1 "k8s.io/api/policy/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/intstr"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam"
)

// ScalerHandler handles OAM scaler traits.
type ScalerHandler struct{}

// CanHandle returns true for scaler trait type.
func (h *ScalerHandler) CanHandle(traitType string) bool {
	return traitType == "scaler"
}

// scalerDerivedNames holds the derived marks of the trait's properties.
var scalerDerivedNames = map[string]string{
	"hpaName": "<component>-hpa. Shortened past 253 characters.",
	"pdbName": "<component>-pdb, only with enablePDB. Shortened past 253 characters.",
}

// PropertySchema declares the scaler trait's user-facing properties.
func (h *ScalerHandler) PropertySchema() map[string]oam.PropertySchema {
	return oam.DeclareDerived(oam.DeclareBounds(map[string]oam.PropertySchema{
		// minReplicas/maxReplicas are not schema-required: an EnvironmentPolicy may
		// supply them via DefaultScalerMinReplicas/DefaultScalerMaxReplicas. When
		// neither the trait nor a policy default provides a value, ApplyPolicy errors.
		"minReplicas":       {Type: oam.PropertyTypeInteger, Description: "Minimum replica count for the HorizontalPodAutoscaler; may instead come from an EnvironmentPolicy scaler default."},
		"maxReplicas":       {Type: oam.PropertyTypeInteger, Description: "Maximum replica count for the HorizontalPodAutoscaler; may instead come from an EnvironmentPolicy scaler default."},
		"cpuUtilization":    {Type: oam.PropertyTypeInteger, Default: 80, Description: "Target average CPU utilization percentage (1-100) that triggers scaling."},
		"memoryUtilization": {Type: oam.PropertyTypeInteger, Description: "Target average memory utilization percentage (1-100) that triggers scaling."},
		"enablePDB":         {Type: oam.PropertyTypeBoolean, Default: false, Description: "When true, also generate a PodDisruptionBudget (requires minReplicas >= 2)."},
		"hpaName":           {Type: oam.PropertyTypeString, Description: "Name of the HorizontalPodAutoscaler, used as written or refused; defaults to <component>-hpa."},
		"pdbName":           {Type: oam.PropertyTypeString, Description: "Name of the PodDisruptionBudget, used as written or refused; needs enablePDB. Defaults to <component>-pdb."},
	}, map[string][]oam.RefusalClass{"maxReplicas": {oam.RefusalReplicaMaximum}}), scalerDerivedNames, nil)
}

// Apply creates HPA and optionally PDB resources for the component.
func (h *ScalerHandler) Apply(trait *oam.Trait, app *stack.Application, bundle *stack.Bundle) error {
	config, err := h.parseProperties(trait.Properties, app)
	if err != nil {
		return err
	}
	config.selectorLabels = trait.SelectorLabels(app.Name)
	// Only the budget selects pods, so only it needs the part resolved.
	if config.EnablePDB {
		if config.podSelector, err = trait.PartSelectorLabels(app.Name); err != nil {
			return err
		}
	}
	if err := config.resolveNames(trait, app.Namespace); err != nil {
		return err
	}
	config.TargetName = trait.ComponentObjectName()
	if err := config.setScaleTarget(trait.ComponentType(), app.Name); err != nil {
		return err
	}
	subAppName, err := resolveSubApplicationName(trait, app.Name+"-scaler")
	if err != nil {
		return err
	}

	scalerApp := stack.NewApplication(
		subAppName,
		app.Namespace,
		config,
	)
	bundle.Applications = append(bundle.Applications, scalerApp)
	return nil
}

// setScaleTarget sets the workload the HorizontalPodAutoscaler scales from the
// settled type of the component (oam.ScalerTargetFor), go-kure/launcher#1268. A
// trait with no component type (Apply called outside a transform) keeps the
// default, a Deployment. Inside a transform a type with no row in the table is
// an error naming the component and the type, with no silent Deployment
// fallback: admission refuses such a type, but a transformer that registers no
// lowering rules skips validation and still calls Apply.
func (c *ScalerConfig) setScaleTarget(componentType, componentName string) error {
	if componentType == "" {
		return nil
	}
	target, ok := oam.ScalerTargetFor(componentType)
	if !ok {
		return errors.Errorf("trait %q: component %q has Component Kind %q, which has no workload a HorizontalPodAutoscaler scales; supported Component Kinds: %s",
			"scaler", componentName, componentType, strings.Join(oam.ScalerComponentTypes(), ", "))
	}
	c.targetAPIVersion, c.targetKind = target.APIVersion, target.Kind
	return nil
}

// resolveNames resolves the name of each object the trait generates
// (go-kure/launcher#787): the authored one parseProperties stored, else the
// consumer hook's, else the default. A PodDisruptionBudget is named only when
// the trait generates one.
func (c *ScalerConfig) resolveNames(trait *oam.Trait, namespace string) error {
	hpa, defaulted, err := resolveObjectName(trait, oam.NameRoleHPA,
		schema.GroupKind{Group: autoscalingv2.GroupName, Kind: "HorizontalPodAutoscaler"},
		namespace, "hpaName", c.HPAName, c.defaultHPAName())
	if err != nil {
		return err
	}
	c.HPAName, c.hpaNameFilled = hpa, defaulted
	if !c.EnablePDB {
		return nil
	}
	pdb, defaulted, err := resolveObjectName(trait, oam.NameRolePDB,
		schema.GroupKind{Group: policyv1.GroupName, Kind: "PodDisruptionBudget"},
		namespace, "pdbName", c.PDBName, c.defaultPDBName())
	if err != nil {
		return err
	}
	c.PDBName, c.pdbNameFilled = pdb, defaulted
	return nil
}

func (c *ScalerConfig) defaultHPAName() string {
	return oam.ShortenNameWithSuffix(c.componentName, "-hpa", oam.ShortenLimitSubdomain)
}

func (c *ScalerConfig) defaultPDBName() string {
	return oam.ShortenNameWithSuffix(c.componentName, "-pdb", oam.ShortenLimitSubdomain)
}

func (h *ScalerHandler) parseProperties(props map[string]any, app *stack.Application) (*ScalerConfig, error) {
	config := &ScalerConfig{
		componentName: app.Name,
		component:     app,
	}

	// minReplicas/maxReplicas are optional at parse time: a policy default may
	// supply them. When present they must be int32 whole numbers (coerceInt32); the
	// effective-value checks (>=1, max>=min, PDB) run in validateEffective after ApplyPolicy.
	// A present null reads as an absent key: a model writes `${ inputs.x }` for a property, and
	// an input that is not set is a null (go-kure/launcher#1759).
	set := func(key string) bool {
		v, exists := props[key]
		return exists && !oam.IsNullValue(v)
	}
	if set("minReplicas") {
		minReplicas, err := coerceInt32(props["minReplicas"])
		if err != nil {
			return nil, errors.Errorf("minReplicas: %w", err)
		}
		config.MinReplicas = minReplicas
		config.explicitMinReplicas = true
	}

	if set("maxReplicas") {
		maxReplicas, err := coerceInt32(props["maxReplicas"])
		if err != nil {
			return nil, errors.Errorf("maxReplicas: %w", err)
		}
		config.MaxReplicas = maxReplicas
		config.explicitMaxReplicas = true
	}

	if set("cpuUtilization") {
		cpu, err := coerceInt32(props["cpuUtilization"])
		if err != nil {
			return nil, errors.Errorf("cpuUtilization: %w", err)
		}
		if cpu < 1 || cpu > 100 {
			return nil, errors.Errorf("cpuUtilization must be between 1 and 100, got %d", cpu)
		}
		config.CPUUtilization = &cpu
	}

	if set("memoryUtilization") {
		mem, err := coerceInt32(props["memoryUtilization"])
		if err != nil {
			return nil, errors.Errorf("memoryUtilization: %w", err)
		}
		if mem < 1 || mem > 100 {
			return nil, errors.Errorf("memoryUtilization must be between 1 and 100, got %d", mem)
		}
		config.MemoryUtilization = &mem
	}

	if config.CPUUtilization == nil && config.MemoryUtilization == nil {
		defaultCPU := int32(80)
		config.CPUUtilization = &defaultCPU
		config.cpuFilled = true
	}

	if pdb, ok := props["enablePDB"].(bool); ok {
		config.EnablePDB = pdb
	}
	// The enablePDB/minReplicas cross-check runs in validateEffective, since
	// minReplicas may still be filled by a policy default.

	// An authored name is used as written or refused (go-kure/launcher#787). A
	// present string is checked, the empty one included; left out or null, the
	// object keeps its default name.
	if name, ok := props["hpaName"].(string); ok {
		if err := checkAuthoredObjectName("hpaName", "the HorizontalPodAutoscaler", name); err != nil {
			return nil, err
		}
		config.HPAName = name
	}
	if name, ok := props["pdbName"].(string); ok {
		if err := checkAuthoredObjectName("pdbName", "the PodDisruptionBudget", name); err != nil {
			return nil, err
		}
		// A name for an object the trait does not generate can be neither used
		// nor ignored without the author being wrong about the output.
		if !config.EnablePDB {
			return nil, errors.Errorf("pdbName %q names no object: the trait generates a PodDisruptionBudget only with enablePDB: true; set it, or leave pdbName out", name)
		}
		config.PDBName = name
	}

	return config, nil
}

// nonRWXClaimer is implemented by component configs whose Deployment carries a
// claim only one pod can hold read-write (webservice, worker, through their role-deployment member). NonRWXClaim
// names that claim, or returns "" when none constrains the workload.
// decoratorBase forwards it, so a decorating trait declared before the scaler
// does not hide it.
type nonRWXClaimer interface {
	NonRWXClaim() string
}

// replicaScaler is implemented by the config of a scaler sub-application:
// ScaledReplicas names the workload the HorizontalPodAutoscaler scales and
// the minimum replica count it holds. A config that scales nothing returns ""
// and 0, and a caller tests the returned value (go-kure/launcher#1196).
// After the transform the scaler's config sits under the ownership wrapper, so
// a caller reads it through oam.UnwrapConfig, not a type assertion on the
// application's config.
type replicaScaler interface {
	ScaledReplicas() (target string, minReplicas int32)
}

// scaleTargetKinder is implemented by the same config: the kind of the workload
// ScaledReplicas names, a separate method so that the ScaledReplicas signature
// stays what its other callers and probes assert (go-kure/launcher#1268).
type scaleTargetKinder interface {
	ScaleTargetKind() string
}

// ScalerConfig implements stack.ApplicationConfig for scaler traits.
type ScalerConfig struct {
	// selectorLabels is oam.Trait.SelectorLabels, read at Apply.
	selectorLabels map[string]string
	// podSelector is oam.Trait.PartSelectorLabels: what the budget selects.
	podSelector       map[string]string
	componentName     string
	MinReplicas       int32
	MaxReplicas       int32
	CPUUtilization    *int32
	MemoryUtilization *int32
	EnablePDB         bool

	// HPAName and PDBName are the object names (go-kure/launcher#787). Apply
	// stores the resolved name: the authored one, used as written, else the
	// consumer hook's, else the default. "" on a config built directly leaves
	// the default, <component>-hpa and <component>-pdb, each shortened to fit.
	HPAName string
	PDBName string

	// TargetName is the name of the workload the HPA scales: the component's
	// object name (oam.Trait.ComponentObjectName), stored by Apply. "" on a
	// config built directly leaves the component name. The HPA and PDB default
	// names and the PDB selector keep the component name whatever this is.
	TargetName string

	// targetAPIVersion and targetKind are the workload the HPA scales, set by
	// Apply from the settled component type (setScaleTarget). "" on a config
	// built directly, or on a trait with no component type, leaves the Deployment
	// (oam.DefaultScaleTarget).
	targetAPIVersion string
	targetKind       string

	explicitMinReplicas bool
	explicitMaxReplicas bool

	// minFromPolicy and maxFromPolicy record that ApplyPolicy filled the bound
	// from the policy default. Plain fields rather than an oam.PolicyDefaultLog,
	// so the exported ScalerConfig stays comparable.
	minFromPolicy bool
	maxFromPolicy bool

	// cpuFilled records that parseProperties set CPUUtilization because the
	// author wrote no target at all (BuiltinDefaults). A plain field, for the
	// reason above.
	cpuFilled bool

	// hpaNameFilled and pdbNameFilled say that the name is launcher's default:
	// neither the author nor the Naming hook named the object (BuiltinDefaults).
	// Plain fields, for the reason above.
	hpaNameFilled bool
	pdbNameFilled bool

	// component is the component's application, whose config names its
	// single-pod claim (nonRWXClaim); nil on a config built directly.
	component *stack.Application
}

// nonRWXClaim is the component's single-pod claim (see nonRWXClaimer), "" when
// it has none. Read when it is needed, not at Apply: a pvc trait listed after
// the scaler mounts its claim then too.
func (c *ScalerConfig) nonRWXClaim() string {
	if c.component == nil {
		return ""
	}
	if n, ok := c.component.Config.(nonRWXClaimer); ok {
		return n.NonRWXClaim()
	}
	return ""
}

// ComponentName returns the OAM component this sub-app belongs to, for resource
// provenance attribution.
func (c *ScalerConfig) ComponentName() string { return c.componentName }

// GeneratesPDB reports whether the scaler also generates a PodDisruptionBudget
// (enablePDB). The disruption trait reads it to refuse a second budget.
func (c *ScalerConfig) GeneratesPDB() bool { return c.EnablePDB }

// targetName is the name of the workload the HorizontalPodAutoscaler scales:
// TargetName, else the component name.
func (c *ScalerConfig) targetName() string {
	if c.TargetName == "" {
		return c.componentName
	}
	return c.TargetName
}

// scaleTarget is the apiVersion and kind the HorizontalPodAutoscaler scales: the
// ones setScaleTarget stored, else a Deployment.
func (c *ScalerConfig) scaleTarget() oam.ScaleTarget {
	if c.targetKind == "" {
		return oam.DefaultScaleTarget
	}
	return oam.ScaleTarget{APIVersion: c.targetAPIVersion, Kind: c.targetKind}
}

// ScaleTargetKind implements scaleTargetKinder: the kind of the workload the HPA
// scales, "Deployment" or "StatefulSet". topology-spread reads it so that the
// scaler of a StatefulSet is not taken for the scaler of a same-name Deployment.
func (c *ScalerConfig) ScaleTargetKind() string { return c.scaleTarget().Kind }

// ScaledReplicas implements replicaScaler: the workload the HPA scales and
// its effective minReplicas, final once ApplyPolicy ran. A minimum of 0 is a
// config built without ApplyPolicy and counts as no value.
func (c *ScalerConfig) ScaledReplicas() (string, int32) {
	return c.targetName(), c.MinReplicas
}

// PolicyDefaults implements oam.PolicyDefaultReporter: the bounds ApplyPolicy
// filled from the policy defaults, at the paths the author would have written.
func (c *ScalerConfig) PolicyDefaults() []oam.PolicyDefault {
	var out []oam.PolicyDefault
	if c.minFromPolicy {
		out = append(out, oam.PolicyDefault{Path: "minReplicas", Accessor: "DefaultScalerMinReplicas"})
	}
	if c.maxFromPolicy {
		out = append(out, oam.PolicyDefault{Path: "maxReplicas", Accessor: "DefaultScalerMaxReplicas"})
	}
	return out
}

// ApplyPolicy fills minReplicas/maxReplicas from the policy defaults when the
// trait omitted them, validates the effective values, and enforces the policy
// replica ceiling. Precedence: authored > policy default > (error, no handler
// default for scaler bounds). A nil policy means no defaults and no caps.
func (c *ScalerConfig) ApplyPolicy(p oam.EnvironmentPolicy) error {
	if p != nil {
		c.minFromPolicy = !c.explicitMinReplicas && p.DefaultScalerMinReplicas() != nil
		c.maxFromPolicy = !c.explicitMaxReplicas && p.DefaultScalerMaxReplicas() != nil
		c.MinReplicas = applyDefaultReplicas(c.MinReplicas, c.explicitMinReplicas, p.DefaultScalerMinReplicas())
		c.MaxReplicas = applyDefaultReplicas(c.MaxReplicas, c.explicitMaxReplicas, p.DefaultScalerMaxReplicas())
	}
	if err := c.validateEffective(); err != nil {
		return err
	}
	if p != nil {
		if err := enforceMaxReplicas(c.MaxReplicas, p.MaxReplicas()); err != nil {
			return err
		}
	}
	return nil
}

// validateEffective owns all effective-value validation for the scaler: it runs
// after defaults are applied (from ApplyPolicy) and defensively from Generate so
// a config built without ApplyPolicy cannot emit invalid HPA bounds.
func (c *ScalerConfig) validateEffective() error {
	if c.MinReplicas < 1 {
		return errors.Errorf("minReplicas must be >= 1, got %d (set it on the trait or via an EnvironmentPolicy scaler default)", c.MinReplicas)
	}
	if c.MaxReplicas < c.MinReplicas {
		return errors.Errorf("maxReplicas (%d) must be >= minReplicas (%d)", c.MaxReplicas, c.MinReplicas)
	}
	if c.EnablePDB && c.MinReplicas < 2 {
		return errors.Errorf("enablePDB requires minReplicas >= 2 (got %d); with 1 replica PDB blocks all voluntary disruptions", c.MinReplicas)
	}
	// The component's own non-RWX guard reads only its authored replicas, but
	// the HPA scales the same Deployment up to maxReplicas, so the limit has to
	// hold here too. Checked on the effective value, after any policy default.
	if c.MaxReplicas > 1 {
		if claim := c.nonRWXClaim(); claim != "" {
			return errors.Errorf("trait %q: maxReplicas %d would scale the Deployment past one pod, but volume %q is a non-RWX claim that allows at most one replica; set maxReplicas to 1, or request ReadWriteMany in the claim's accessModes (for an existing claim, only when it has that mode)", "scaler", c.MaxReplicas, claim)
		}
	}
	return nil
}

// Generate creates HPA and optionally PDB Kubernetes resources.
func (c *ScalerConfig) Generate(app *stack.Application) ([]*client.Object, error) {
	// Defensive: reject invalid effective bounds even if ApplyPolicy was bypassed.
	if err := c.validateEffective(); err != nil {
		return nil, err
	}

	var resources []*client.Object

	// A label map per object, never one map shared between them: these leave
	// the package on objects a caller owns and edits, and a shared map turns a
	// label added to the HPA into a label on the PDB as well.
	hpa := c.buildHPA(app, componentLabels(c.selectorLabels, c.componentName))
	hpaObj := client.Object(hpa)
	resources = append(resources, &hpaObj)

	if c.EnablePDB {
		pdb := c.buildPDB(app, componentLabels(c.selectorLabels, c.componentName))
		pdbObj := client.Object(pdb)
		resources = append(resources, &pdbObj)
	}

	return resources, nil
}

func (c *ScalerConfig) buildHPA(app *stack.Application, labels map[string]string) *autoscalingv2.HorizontalPodAutoscaler {
	name := c.HPAName
	if name == "" {
		name = c.defaultHPAName()
	}
	hpa := kubernetes.CreateHorizontalPodAutoscaler(name, app.Namespace)
	hpa.Labels = labels
	hpa.Annotations = nil
	target := c.scaleTarget()
	kubernetes.SetHPAScaleTargetRef(hpa, target.APIVersion, target.Kind, c.targetName())
	kubernetes.SetHPAMinMaxReplicas(hpa, c.MinReplicas, c.MaxReplicas)
	if c.CPUUtilization != nil {
		kubernetes.AddHPACPUMetric(hpa, *c.CPUUtilization)
	}
	if c.MemoryUtilization != nil {
		kubernetes.AddHPAMemoryMetric(hpa, *c.MemoryUtilization)
	}
	return hpa
}

func (c *ScalerConfig) buildPDB(app *stack.Application, labels map[string]string) *policyv1.PodDisruptionBudget {
	name := c.PDBName
	if name == "" {
		name = c.defaultPDBName()
	}
	pdb := kubernetes.CreatePodDisruptionBudget(name, app.Namespace)
	pdb.Labels = labels
	pdb.Annotations = nil
	kubernetes.SetPDBMinAvailable(pdb, intstr.FromString("50%"))
	kubernetes.SetPDBSelector(pdb, &metav1.LabelSelector{
		MatchLabels: componentLabels(c.podSelector, c.componentName),
	})
	return pdb
}
