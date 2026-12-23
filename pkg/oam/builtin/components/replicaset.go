package components

import (
	"github.com/go-kure/kure/pkg/kubernetes"
	"github.com/go-kure/kure/pkg/stack"
	appsv1 "k8s.io/api/apps/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/go-kure/launcher/pkg/oam"
)

// ReplicaSetHandler handles OAM replicaset components: the kind-named
// projection of an apps/v1 ReplicaSet (go-kure/launcher#790).
//
// Its properties are the top-level json fields of appsv1.ReplicaSetSpec,
// decoded strictly (decodeKindSpec). It emits the ReplicaSet, named after the
// component in the build namespace, with the authored spec. The selector labels are
// added on the pod template, beside the authored labels, which every workload
// kind gives its pods and launcher's traits and Services select on
// (podTemplateSelectorLabels). A selector left out is derived from those labels
// (podSelector); an authored one stays as written. The object itself gets no
// label, no annotation and no default of launcher's.
// TestCoreKindSchemas_CoverSpec keeps the published key set equal to the
// upstream json tags.
type ReplicaSetHandler struct{}

// CanHandle returns true for the replicaset component type.
func (h *ReplicaSetHandler) CanHandle(componentType string) bool {
	return componentType == "replicaset"
}

// PropertySchema declares every top-level appsv1.ReplicaSetSpec field by its
// json name. Structured fields are open objects, closed by the strict decode; of them
// only `template` declares its fields (go-kure/launcher#1946).
func (h *ReplicaSetHandler) PropertySchema() map[string]oam.PropertySchema {
	return derivedSchema("replicaset", h.schema)
}

// schema derives what PropertySchema publishes.
func (h *ReplicaSetHandler) schema() map[string]oam.PropertySchema {
	selector := podObjectSchema("ReplicaSet spec.selector: the label selector over the pods the ReplicaSet owns, matching the template's labels; immutable once the object exists. Left out, it is `matchLabels` with the application, component and part labels launcher adds to the template. An authored one that does not match the labels the template ends with is refused.", "LabelSelector")
	template := podTemplateSchema("Required. ReplicaSet spec.template: the pods the ReplicaSet creates. Its spec is held to what the pod kind holds its own to (containers required, the image rule, ephemeralContainers, priority and overhead refused) and to the environment policy; activeDeadlineSeconds is refused. metadata.labels gains the application, component and part labels; an authored value of any of them that differs is refused.", "activeDeadlineSeconds")
	template.Required = true
	selector.Derived, selector.DerivedKind = derivedSelector, oam.DerivedValue
	return withAPIDepth("replicaset", oam.DeclareBounds(map[string]oam.PropertySchema{
		"replicas":        {Type: oam.PropertyTypeInteger, Description: "ReplicaSet spec.replicas: the number of pods. The API server defaults it to 1. Held to the environment policy's replica maximum; no policy default is filled."},
		"minReadySeconds": {Type: oam.PropertyTypeInteger, Description: "ReplicaSet spec.minReadySeconds: seconds a new pod must be ready, without a container crashing, to count as available. The API server defaults it to 0."},
		"selector":        selector,
		"template":        template,
	}, podTemplateBounds(true)))
}

// ToApplicationConfig decodes an OAM replicaset component into a
// ReplicaSetConfig, under the package's null contract and the strict decode
// every spec-projecting kind uses. What the ReplicaSet may not hold is refused
// here, whatever the environment policy: see ReplicaSetConfig.validate,
// podTemplateDefaultedZeros and podTemplateLabelSelectorRequired. `selector`
// is not in that list: validate refuses an expression of it without a key or
// an operator, with every other selector apimachinery cannot read
// (refuseSelectorAgainstPodLabels).
func (h *ReplicaSetHandler) ToApplicationConfig(component *oam.Component, namespace string) (stack.ApplicationConfig, error) {
	// The images are held to the component's level, which the config keeps for
	// Generate, where the refusals repeat (go-kure/launcher#1644).
	level := component.ImageLevel()
	spec, props, err := decodeKindSpec[appsv1.ReplicaSetSpec](component.Properties, "apps/v1 ReplicaSetSpec")
	if err != nil {
		return nil, err
	}
	if err := refuseUncarriedSpecValues(props, spec, podTemplateDefaultedZeros(&spec.Template)); err != nil {
		return nil, err
	}
	if err := refuseUnauthoredRequired(props, podTemplateLabelSelectorRequired()); err != nil {
		return nil, err
	}
	cfg := &ReplicaSetConfig{Name: component.Name, ObjectName: componentObjectName(component), Metadata: component.ObjectMetadata(), Namespace: namespace, Spec: *spec, imageLevel: level}
	cfg.selectorLabels = component.PartSelectorLabels()
	if _, err := cfg.validate(component.Name); err != nil {
		return nil, err
	}
	return cfg, nil
}

// ReplicaSetConfig implements stack.ApplicationConfig for replicaset
// components. Spec is the decoded ReplicaSetSpec exactly as authored.
type ReplicaSetConfig struct {
	// selectorLabels is oam.Component.PartSelectorLabels, read at parse.
	selectorLabels map[string]string
	Name           string
	// ObjectName names the ReplicaSet (oam.Component.ObjectName); its labels
	// keep Name. Empty for the application's name.
	ObjectName string
	// Metadata is the labels and annotations authored for the ReplicaSet
	// (oam.Component.ObjectMetadata). They go on the ReplicaSet's own
	// metadata: its pod template keeps the labels of the kind.
	Metadata  oam.ObjectMetadata
	Namespace string
	Spec      appsv1.ReplicaSetSpec

	// imageLevel is the level the images were held to at parse, which validate
	// holds them to again; unset is oam.ImageLevelTagged.
	imageLevel oam.ImageReferenceLevel
}

// validate refuses a spec the ReplicaSet cannot be emitted from and returns
// the labels of its pod template. The template is held to
// validateControllerPodTemplateAt, its labels to podTemplateSelectorLabels, and an
// authored selector must keep matching the template once the selector labels are on
// it (refuseSelectorAgainstPodLabels, which passes an unset one). The API's other
// value rules are left to the API server.
func (c *ReplicaSetConfig) validate(component string) (map[string]string, error) {
	if err := validateControllerPodTemplateAt(&c.Spec.Template, imageLevelOrTagged(c.imageLevel)); err != nil {
		return nil, err
	}
	labelled, err := podTemplateSelectorLabels("template", componentSelectorLabels(c.selectorLabels, component), c.Spec.Template.Labels)
	if err != nil {
		return nil, err
	}
	if err := refuseSelectorAgainstPodLabels(component, c.Spec.Selector, c.Spec.Template.Labels, labelled); err != nil {
		return nil, err
	}
	return labelled, nil
}

// ServiceAccountName implements oam.ServiceAccountNamer: the account the
// ReplicaSet's pods run as, read from the template as the pod kind reads its
// spec. No account is generated, so "" means the namespace's default account.
func (c *ReplicaSetConfig) ServiceAccountName() (string, bool) {
	if name := c.Spec.Template.Spec.ServiceAccountName; name != "" {
		return name, true
	}
	return c.Spec.Template.Spec.DeprecatedServiceAccount, true
}

// ApplyPolicy holds the ReplicaSet to the environment policy, as the
// rendered-object check holds one a chart renders, a passthrough component
// holds or a manifests source yields: replicas (one when unset, the API
// server's default) to the replica maximum, and the pod template to
// enforcePodTemplatePolicy. It fills no default: an unset replicas stays
// unset. A nil policy checks nothing.
func (c *ReplicaSetConfig) ApplyPolicy(p oam.EnvironmentPolicy) error {
	if p == nil {
		return nil
	}
	replicas := int32(1)
	if c.Spec.Replicas != nil {
		replicas = *c.Spec.Replicas
	}
	if err := enforceMaxReplicas(replicas, p.MaxReplicas()); err != nil {
		return err
	}
	return enforcePodTemplatePolicy("template.spec", &c.Spec.Template.Spec, p)
}

// Generate emits the ReplicaSet: kure's identity-only constructor, a deep copy
// of the spec, the selector labels on the pod template and, where no selector is
// authored, the selector over that label. The parse-time refusals the typed spec
// can show are repeated, since the config is exported and the label is valued
// from app.Name.
func (c *ReplicaSetConfig) Generate(app *stack.Application) ([]*client.Object, error) {
	labelled, err := c.validate(app.Name)
	if err != nil {
		return nil, err
	}
	rs := kubernetes.CreateReplicaSet(kindObjectName(c.ObjectName, app.Name), app.Namespace)
	c.Spec.DeepCopyInto(&rs.Spec)
	rs.Spec.Template.Labels = labelled
	if rs.Spec.Selector == nil {
		rs.Spec.Selector = podSelector(c.selectorLabels, app.Name)
	}
	return kindObject(rs, c.Metadata)
}
