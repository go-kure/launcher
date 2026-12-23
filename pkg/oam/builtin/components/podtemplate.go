package components

import (
	"github.com/go-kure/kure/pkg/kubernetes"
	"github.com/go-kure/kure/pkg/stack"
	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/go-kure/launcher/pkg/oam"
)

// PodTemplateHandler handles OAM podtemplate components: the kind-named
// projection of a v1 PodTemplate (go-kure/launcher#790).
//
// A PodTemplate has no spec: beside its identity it holds one field,
// `template`, and that is the component's one property, decoded strictly
// (decodeKindSpec). It emits the PodTemplate, named after the component in the
// build namespace, with the authored template. The handler adds nothing: no
// label, no annotation and no default of launcher's.
//
// A PodTemplate is stored, not run: no controller creates pods from it. So the
// handler puts no selector label on the template (a transform stamps them on
// it, as on everything it generates), the component is not a target of the traits
// that change a pod spec, and it reports no ServiceAccount. Its pod spec is
// still held to what a pod may hold and to the environment policy, since
// whatever reads the template creates pods from it.
// TestCoreKindSchemas_CoverSpec keeps the published key set equal to the
// upstream json tags, less the object's own identity.
type PodTemplateHandler struct{}

// CanHandle returns true for the podtemplate component type.
func (h *PodTemplateHandler) CanHandle(componentType string) bool {
	return componentType == "podtemplate"
}

// podTemplateProperties is what a podtemplate component authors of a
// corev1.PodTemplate: its `template` field. The object's kind, apiVersion and
// metadata are launcher's to set, so the strict decode refuses them as unknown
// keys. TestPodTemplateProperties_MatchUpstream holds the field to the upstream
// one.
type podTemplateProperties struct {
	Template corev1.PodTemplateSpec `json:"template,omitempty"`
}

// PropertySchema declares the one authorable corev1.PodTemplate field by its
// json name: an open object, closed by the strict decode, with the fields of the
// template declared (go-kure/launcher#1946).
func (h *PodTemplateHandler) PropertySchema() map[string]oam.PropertySchema {
	return derivedSchema("podtemplate", h.schema)
}

// schema derives what PropertySchema publishes.
func (h *PodTemplateHandler) schema() map[string]oam.PropertySchema {
	template := podTemplateSchema("Required. PodTemplate template: the pod the template describes. Its spec is held to what the pod kind holds its own to (containers required, the image rule, ephemeralContainers, priority and overhead refused) and to the environment policy. metadata is carried as authored; a transform adds launcher's own labels to what it generates.")
	template.Required = true
	return withAPIDepth("podtemplate", oam.DeclareBounds(map[string]oam.PropertySchema{"template": template}, podTemplateBounds(false)))
}

// ToApplicationConfig decodes an OAM podtemplate component into a
// PodTemplateConfig, under the package's null contract and the strict decode
// every spec-projecting kind uses. What a pod may not hold is refused here,
// whatever the environment policy: see validateAuthoredPodSpec,
// podTemplateDefaultedZeros and podTemplateLabelSelectorRequired.
func (h *PodTemplateHandler) ToApplicationConfig(component *oam.Component, namespace string) (stack.ApplicationConfig, error) {
	// The images are held to the component's level, which the config keeps for
	// Generate, where the refusals repeat (go-kure/launcher#1644).
	level := component.ImageLevel()
	authored, props, err := decodeKindSpec[podTemplateProperties](component.Properties, "v1 PodTemplate (a podtemplate component authors its `template` only)")
	if err != nil {
		return nil, err
	}
	if err := refuseUncarriedSpecValues(props, authored, podTemplateDefaultedZeros(&authored.Template)); err != nil {
		return nil, err
	}
	if err := refuseUnauthoredRequired(props, podTemplateLabelSelectorRequired()); err != nil {
		return nil, err
	}
	cfg := &PodTemplateConfig{Name: component.Name, ObjectName: componentObjectName(component), Metadata: component.ObjectMetadata(), Namespace: namespace, Template: authored.Template, imageLevel: level}
	if err := cfg.validate(); err != nil {
		return nil, err
	}
	return cfg, nil
}

// PodTemplateConfig implements stack.ApplicationConfig for podtemplate
// components. Template is the decoded PodTemplateSpec exactly as authored.
//
// It does not implement oam.ServiceAccountNamer: a PodTemplate runs no pods,
// so there is no account of its own for a trait to bind.
type PodTemplateConfig struct {
	Name string
	// ObjectName names the PodTemplate (oam.Component.ObjectName). Empty for
	// the application's name.
	ObjectName string
	// Metadata is the labels and annotations authored for the PodTemplate
	// (oam.Component.ObjectMetadata). They go on the PodTemplate's own
	// metadata: its pod template keeps the labels of the kind.
	Metadata  oam.ObjectMetadata
	Namespace string
	Template  corev1.PodTemplateSpec

	// imageLevel is the level the images were held to at parse, which validate
	// holds them to again; unset is oam.ImageLevelTagged.
	imageLevel oam.ImageReferenceLevel
}

// validate refuses a template the PodTemplate cannot be emitted from: what a
// pod authored through a kind component may not hold
// (validateAuthoredPodSpec), an unauthored template included, which has no
// containers. activeDeadlineSeconds is allowed, unlike on a controller's
// template: the API server accepts it on a PodTemplate. The API's other value
// rules are left to the API server.
func (c *PodTemplateConfig) validate() error {
	return validateAuthoredPodSpecAt("template.spec.", &c.Template.Spec, false, imageLevelOrTagged(c.imageLevel))
}

// ApplyPolicy holds the template's pod spec to the environment policy, through
// the check the rendered-object check runs on a PodTemplate a chart renders, a
// passthrough component holds or a manifests source yields
// (enforcePodTemplatePolicy). It fills no default. A nil policy checks
// nothing.
func (c *PodTemplateConfig) ApplyPolicy(p oam.EnvironmentPolicy) error {
	if p == nil {
		return nil
	}
	return enforcePodTemplatePolicy("template.spec", &c.Template.Spec, p)
}

// Generate emits the PodTemplate: kure's identity-only constructor and a deep
// copy of the template. The parse-time refusals the typed template can show are
// repeated, since the config is exported.
func (c *PodTemplateConfig) Generate(app *stack.Application) ([]*client.Object, error) {
	if err := c.validate(); err != nil {
		return nil, err
	}
	pt := kubernetes.CreatePodTemplate(kindObjectName(c.ObjectName, app.Name), app.Namespace)
	c.Template.DeepCopyInto(&pt.Template)
	return kindObject(pt, c.Metadata)
}
