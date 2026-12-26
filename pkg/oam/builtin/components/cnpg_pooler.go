package components

import (
	"maps"
	"reflect"
	"slices"

	cnpgv1 "github.com/cloudnative-pg/cloudnative-pg/api/v1"
	kurecnpg "github.com/go-kure/kure/pkg/kubernetes/cnpg"
	"github.com/go-kure/kure/pkg/stack"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/apimachinery/pkg/util/validation"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/netpol"
)

// cnpgPoolerRefusedEmpty are the paths of the template's fields with a fixed set
// on which the Pooler refuses "": its defaulted-zero fields, and the action and
// exit code operator of a restart rule (refuseOmittedRestartRuleFields).
// Elsewhere it asks that a field be written, not what it holds.
func cnpgPoolerRefusedEmpty() map[string]string {
	refused := maps.Clone(cnpgPoolerDefaultedZeroFields)
	for _, list := range []string{"containers", "initContainers"} {
		rule := "template.spec." + list + "[].restartPolicyRules[]."
		refused[rule+"action"], refused[rule+"exitCodes.operator"] = "", ""
	}
	return refused
}

// setEmptyEnums returns s with "" listed in every enum at or below it, path
// being the path of s, and in none at a path refused names. Nothing of s is
// written.
func setEmptyEnums(s oam.PropertySchema, path string, refused map[string]string) oam.PropertySchema {
	if len(s.Enum) > 0 {
		enum := slices.DeleteFunc(slices.Clone(s.Enum), func(v any) bool { return v == "" })
		if _, no := refused[path]; !no {
			enum = append(enum, "")
		}
		s.Enum = enum
	}
	if s.Items != nil {
		item := setEmptyEnums(*s.Items, path+"[]", refused)
		s.Items = &item
	}
	if s.Properties != nil {
		properties := make(map[string]oam.PropertySchema, len(s.Properties))
		for name, property := range s.Properties {
			properties[name] = setEmptyEnums(property, path+"."+name, refused)
		}
		s.Properties = properties
	}
	return s
}

// validateCnpgPoolerName refuses a component name CloudNativePG cannot use as
// the Pooler's name: the operator creates a Service with the Pooler's own
// name, so it must be a valid Service name (validateServiceName): a DNS-1123
// label (at most 63 characters, no dot); the version limit that rule carries for
// a leading digit is checked on the generated Pooler, not here
// (oam.ownedConfig.checkServiceNames). CloudNativePG's own Pooler webhook checks no
// name syntax. The name is also copied into the cnpg.io/poolerName endpoint
// selector, a label value with the same 63-character limit.
func validateCnpgPoolerName(name string) error {
	if len(validation.IsDNS1123Label(name)) > 0 {
		return errors.Errorf("cnpg-pooler name %q: must be a DNS-1123 label of at most %d characters (CloudNativePG names the pooler's Service after it)", name, validation.DNS1123LabelMaxLength)
	}
	return nil
}

// refusePoolerNamedAsCluster refuses a Pooler whose cluster reference is the
// Pooler's own name. It is the one text of that refusal: for the object
// (CnpgPoolerConfig.validate) and wherever a pooler's endpoint is answered
// (CnpgPoolerHandler.Endpoints, PostgresqlRule.EndpointsNamed), so no caller
// is handed a selector for a pooler the build refuses.
func refusePoolerNamedAsCluster(pooler, cluster string) error {
	if cluster == pooler {
		return errors.Errorf("cluster.name %q: a pooler cannot have the same name as its cluster", pooler)
	}
	return nil
}

// CnpgPoolerHandler handles OAM cnpg-pooler components: the kind-named,
// full-fidelity projection of a CloudNativePG postgresql.cnpg.io/v1 Pooler.
//
// Its properties are exactly the top-level fields of cnpgv1.PoolerSpec, under
// their json names, and the handler adds nothing to what was authored: unlike
// postgresql's pooler it writes no type, instance count or pool mode of its
// own, so the operator's defaults apply to whatever is omitted. The schema
// publishes the fields below them to full depth (apiDepthKinds); template the
// kind declares itself, as an open object (podTemplateFields). The handler
// decodes the whole map strictly into the typed structs (decodeKindSpec), as in
// cnpg-cluster.
// TestCnpgPoolerSchema_CoversPoolerSpec keeps the published key set equal to
// the upstream json tags.
type CnpgPoolerHandler struct{}

// CanHandle returns true for the cnpg-pooler component type.
func (h *CnpgPoolerHandler) CanHandle(componentType string) bool {
	return componentType == "cnpg-pooler"
}

// Endpoints implements oam.EndpointProvider: the Pooler's PgBouncer pods,
// labelled cnpg.io/poolerName=<pooler name> (the component's object name: the
// OAM component name unless `objectName` or the naming hook names the Pooler
// otherwise), on the PostgreSQL port. It is the pooler endpoint postgresql publishes, which names
// its Pooler <component name>-pooler unless the author or the consumer's naming
// hook names it otherwise: a cnpg-pooler component of that name
// declares an identical selector, so a synthesized ingress allow does not
// change when a pooler moves from one to the other. A pooler whose authored
// `cluster.name` is its own name has no endpoint: it is refused here as the
// build refuses it (refusePoolerNamedAsCluster).
func (h *CnpgPoolerHandler) Endpoints(component *oam.Component) ([]netpol.Endpoint, error) {
	// Endpoints are collected separately from the build, so the build's own
	// decode and validation run here too: the Pooler's name, the decode of its
	// spec, and the cluster reference that is the Pooler's own name among
	// them. The namespace takes no part in them.
	query := component.WithImageLevel(oam.ImageLevelAny)
	if _, err := h.ToApplicationConfig(&query, ""); err != nil {
		return nil, err
	}
	return []netpol.Endpoint{{
		PodSelector: &metav1.LabelSelector{MatchLabels: map[string]string{cnpgPoolerNameLabel: component.ObjectName()}},
		Ports:       []intstr.IntOrString{intstr.FromInt32(postgresqlPort)},
	}}, nil
}

// PropertySchema declares every top-level cnpgv1.PoolerSpec field by its json
// name, with the fields of each below it (withAPIDepth); the template declares
// its own (podTemplateFields).
func (h *CnpgPoolerHandler) PropertySchema() map[string]oam.PropertySchema {
	return derivedSchema("cnpg-pooler", h.schema)
}

// schema derives what PropertySchema publishes.
func (h *CnpgPoolerHandler) schema() map[string]oam.PropertySchema {
	return withAPIDepth("cnpg-pooler", publishNestedRequired("cnpg-pooler", h.declaredSchema()))
}

// declaredSchema is PropertySchema before publishNestedRequired.
func (h *CnpgPoolerHandler) declaredSchema() map[string]oam.PropertySchema {
	const ref = " Decoded strictly into the CloudNativePG API type: see the PoolerSpec reference in the CloudNativePG documentation for its fields."
	obj := func(desc string) oam.PropertySchema {
		return oam.PropertySchema{Type: oam.PropertyTypeObject, AdditionalProperties: true, Description: desc + ref}
	}
	// required marks a property the kind refuses a component without.
	required := func(s oam.PropertySchema) oam.PropertySchema { s.Required = true; return s }
	// No field below the template carries a Gate, so the template names the gated
	// paths itself. It decodes into cnpgv1.PodTemplateSpec, whose spec is a corev1.PodSpec,
	// so it takes the same gated paths as the pod template kinds
	// (go-kure/launcher#1321), and the same value-gated paths (go-kure/launcher#1330).
	template := obj("Pod template for the PgBouncer pods. Environment policy applies to it: host namespaces, hostPath volumes, privilege, capabilities, image registries and cpu/memory maxima.")
	template.GatedPaths = podTemplateGatedPaths()
	template.ValueGatedPaths = podTemplateValueGatedPaths()
	// Its metadata takes name, labels and annotations, as cnpgv1.Metadata does,
	// and its spec the pod's fields less the ones the Pooler's Deployment refuses.
	template.Properties, template.GoValue = podTemplateFields("activeDeadlineSeconds"), true
	template.Properties["metadata"].Properties["name"] = oam.PropertySchema{Type: oam.PropertyTypeString, GoValue: true, Description: apiFieldDoc(reflect.TypeFor[cnpgv1.Metadata](), "name")}
	template = setEmptyEnums(template, "template", cnpgPoolerRefusedEmpty())
	return oam.DeclareBounds(map[string]oam.PropertySchema{
		"cluster":            required(obj("Required. Reference to the CloudNativePG Cluster the pooler serves: {name: <cluster>}. The name must differ from this pooler's own.")),
		"type":               withEnum(oam.PropertySchema{Type: oam.PropertyTypeString, Description: "Service the pooler forwards to: rw, ro or r. The operator's default (rw) applies when omitted."}, cnpgPoolerTypes...),
		"instances":          {Type: oam.PropertyTypeInteger, Description: "Number of PgBouncer pods. The operator's default (1) applies when omitted. Not subject to the environment's replica policy."},
		"template":           template,
		"pgbouncer":          required(obj("Required. PgBouncer configuration: poolMode, parameters, pg_hba, authentication secrets, image. An empty object selects PgBouncer's defaults. A policy registry allowlist applies to an authored image.")),
		"deploymentStrategy": withTypeEnum(obj("Deployment strategy used to replace the PgBouncer pods."), orEmpty(deploymentUpdates)...),
		"monitoring":         obj("Monitoring configuration of the pooler."),
		"serviceTemplate":    obj("Template for the Service created for the pooler."),
		"serviceAccountName": {Type: oam.PropertyTypeString, Description: "Existing ServiceAccount for the pooler pods instead of a generated one."},
	}, cnpgPoolerBounds())
}

// cnpgPoolerDefaultedZeroFields lists the PoolerSpec fields on which an
// authored 0, false or "" would be silently replaced, keyed and valued as
// cnpgClusterDefaultedZeroFields is. TestCnpgKindsDefaultedZeroFields_MatchCRD
// derives it from the linked CloudNativePG module.
var cnpgPoolerDefaultedZeroFields = map[string]string{
	"monitoring.podMonitorMetricRelabelings[].action":      `"replace"`,
	"monitoring.podMonitorRelabelings[].action":            `"replace"`,
	"pgbouncer.poolMode":                                   `"session"`,
	"serviceTemplate.spec.ports[].protocol":                `"TCP"`,
	"template.spec.containers[].ports[].protocol":          `"TCP"`,
	"template.spec.ephemeralContainers[].ports[].protocol": `"TCP"`,
	"template.spec.initContainers[].ports[].protocol":      `"TCP"`,
	"template.spec.volumes[].iscsi.iscsiInterface":         `"default"`,
	"template.spec.volumes[].rbd.keyring":                  `"/etc/ceph/keyring"`,
	"template.spec.volumes[].rbd.pool":                     `"rbd"`,
	"template.spec.volumes[].rbd.user":                     `"admin"`,
	"template.spec.volumes[].scaleIO.fsType":               `"xfs"`,
	"template.spec.volumes[].scaleIO.storageMode":          `"ThinProvisioned"`,
	"type": `"rw"`,
}

// ToApplicationConfig decodes an OAM cnpg-pooler component into a
// CnpgPoolerConfig, under the same null contract and strict decode as
// cnpg-cluster. The fields the Pooler CRD requires must be authored:
// cluster.name, and pgbouncer, which the Go type would otherwise encode as
// null; and under an authored parent, every field of cnpgPoolerRequired, those
// of the template's pod spec included, which the type writes unauthored.
// The template is read further than that: by validate, by ApplyPolicy, by the
// refusal of a zero the type cannot carry and by the cluster profile's gates.
// Its other rules are the API server's by the CRD, and the operator's.
func (h *CnpgPoolerHandler) ToApplicationConfig(component *oam.Component, namespace string) (stack.ApplicationConfig, error) {
	name := component.ObjectName()
	if err := validateCnpgPoolerName(name); err != nil {
		return nil, err
	}
	spec, props, err := decodeKindSpec[cnpgv1.PoolerSpec](component.Properties, cnpgPoolerUpstream)
	if err != nil {
		return nil, err
	}
	if err := refuseUncarriedSpecValues(props, spec, cnpgDefaultedZeros(cnpgPoolerDefaultedZeroFields)); err != nil {
		return nil, err
	}
	cfg := &CnpgPoolerConfig{Name: component.Name, ObjectName: componentObjectName(component), Metadata: component.ObjectMetadata(), Namespace: namespace, Spec: *spec, imageLevel: component.ImageLevel()}
	if err := cfg.validate(name); err != nil {
		return nil, err
	}
	if err := refuseUnauthoredRequired(props, cnpgPoolerRequired); err != nil {
		return nil, err
	}
	return cfg, nil
}

// cnpgPoolerUpstream names the type the cnpg-pooler kind decodes its properties
// into, as decodeKindSpec takes it; the raw explicit-secret check reads it too.
const cnpgPoolerUpstream = "postgresql.cnpg.io/v1 PoolerSpec"

// cnpgPoolerRawKind is the cnpg-pooler kind's strict decode as the raw
// explicit-secret check reads it (rawCheck). The kind is no policy-held kind:
// its check is CnpgPoolerConfig.ApplyPolicy, which enforceCnpgPoolerSpec runs.
var cnpgPoolerRawKind = &policyFreeKind[cnpgv1.PoolerSpec]{upstream: cnpgPoolerUpstream}

// enforceCnpgPoolerSpec holds a decoded Pooler spec to p as the cnpg-pooler
// component does (CnpgPoolerConfig.ApplyPolicy).
func enforceCnpgPoolerSpec(spec *cnpgv1.PoolerSpec, p oam.EnvironmentPolicy) error {
	return (&CnpgPoolerConfig{Spec: *spec}).ApplyPolicy(p)
}

// cnpgPoolerRequired is the required list of the cnpg-pooler kind, generated
// (kind_required.go) as cnpgClusterRequired is: every field the Pooler CRD
// requires that the Go type writes whether or not it was authored, those of
// the pod spec its template embeds included. Each is refused where its parent
// is authored and it is not; an authored empty one is a value, and the API
// server's to refuse. The template's container list is not: the kind writes it
// itself (requiredWrittenExceptions).
var cnpgPoolerRequired = generatedKindRequired("cnpg-pooler")

// cnpgPoolerRequiredText is what the generated required paths of the
// cnpg-pooler kind say of themselves (requiredText): the sentences of what the
// kind refused before its list was generated, each kept byte for byte. The
// cluster reference's name and the pgbouncer block, which validate refuses as
// well; the one string the CRD requires and bounds, with a pattern, that the
// Go type writes as ""; the key and the operator of a match expression in a
// label selector of the template's pod spec (podTemplateLabelSelectorRequired);
// and the fields of that pod spec the type writes as null, which
// refuseNullPodSpecFields refuses as well.
var cnpgPoolerRequiredText = requiredFields(
	map[string]string{
		"cluster.name":                  cnpgClusterRefText,
		"pgbouncer":                     "an empty object selects PgBouncer's defaults",
		"pgbouncer.imageCatalogRef.key": "the key of the image in the catalog",
	},
	podTemplateLabelSelectorRequired(),
	nullPodSpecFieldsText("template.spec."),
)

// CnpgPoolerConfig implements stack.ApplicationConfig for cnpg-pooler
// components. Spec is the decoded PoolerSpec exactly as authored.
type CnpgPoolerConfig struct {
	Name string
	// ObjectName names the Pooler (oam.Component.ObjectName). Empty for the
	// application's name.
	ObjectName string
	// Metadata is the labels and annotations authored for the Pooler
	// (oam.Component.ObjectMetadata). They go on the Pooler's own metadata:
	// its pod template is the authored spec.template.
	Metadata  oam.ObjectMetadata
	Namespace string
	Spec      cnpgv1.PoolerSpec

	// imageLevel is the level the images were held to at parse, which validate
	// holds them to again; unset is oam.ImageLevelTagged (go-kure/launcher#1644).
	imageLevel oam.ImageReferenceLevel
}

// ImageReferences implements oam.ImageReferenced: pgbouncer.image and, in the
// template, each init and regular container's image and each image volume's
// reference, which the Transformer holds to the policy's level after the handler
// has built the config. A field that names no image is not listed, as
// validateImageRefs does not check it.
func (c *CnpgPoolerConfig) ImageReferences() []oam.ImageReference {
	var refs []oam.ImageReference
	if pgb := c.Spec.PgBouncer; pgb != nil && pgb.Image != "" {
		refs = append(refs, oam.ImageReference{Field: "pgbouncer.image", Reference: pgb.Image})
	}
	if t := c.Spec.Template; t != nil {
		refs = append(refs, podSpecImageReferences("template.spec.", &t.Spec)...)
	}
	return refs
}

// validate refuses a spec the Pooler CRD or CloudNativePG's webhook would
// refuse for a reason the strict decode cannot see: no cluster reference, a
// cluster named like the pooler itself, or no pgbouncer block, and a template
// declaring a pod field the workload kinds refuse: ephemeral containers,
// activeDeadlineSeconds, priority or overhead. Of the template's pod spec it
// also refuses a field the CRD requires that the Go type leaves out when it is
// empty (refuseOmittedPodSpecFields) or writes as null when it is unauthored
// (refuseNullPodSpecFields). The images the Pooler names are held to the tag
// rule (validateImageRefs).
func (c *CnpgPoolerConfig) validate(name string) error {
	if err := requireCnpgClusterRef(c.Spec.Cluster.Name); err != nil {
		return err
	}
	if err := refusePoolerNamedAsCluster(name, c.Spec.Cluster.Name); err != nil {
		return err
	}
	if c.Spec.PgBouncer == nil {
		return errors.New("pgbouncer: required (an empty object selects PgBouncer's defaults)")
	}
	if err := c.validateImageRefs(); err != nil {
		return err
	}
	// As the workload kinds refuse them (podSpecRejectedKeys,
	// podSpecJobOnlyReason): the operator copies the template into its
	// Deployment, whose pod template admission refuses ephemeral containers and
	// activeDeadlineSeconds, and whose pods get priority and overhead from the
	// default Priority and RuntimeClass admission controllers, which refuse a
	// pod whose authored value differs from the one they derive.
	if t := c.Spec.Template; t != nil {
		ps := &t.Spec
		switch {
		case len(ps.EphemeralContainers) > 0:
			return errors.New("template.spec." + podSpecRejectedKeys["ephemeralContainers"])
		case ps.ActiveDeadlineSeconds != nil:
			return errors.New("template.spec.activeDeadlineSeconds: " + podSpecJobOnlyReason)
		case ps.Priority != nil:
			return errors.New("template.spec." + podSpecRejectedKeys["priority"])
		case len(ps.Overhead) > 0:
			return errors.New("template.spec." + podSpecRejectedKeys["overhead"])
		}
		// The Pooler CRD publishes the pod spec's schema, and with it the
		// fields that schema requires and the Go type leaves out when empty.
		if err := refuseOmittedPodSpecFields("template.spec", ps); err != nil {
			return err
		}
		// And the fields that schema requires and the Go type writes as null.
		if err := refuseNullPodSpecFields("template.spec", ps); err != nil {
			return err
		}
	}
	return nil
}

// ApplyPolicy enforces environment policy on what the Pooler runs: the pod
// template, as the workload kinds police their pod (enforcePodTemplatePolicy),
// and the registry allowlist on an authored pgbouncer.image. Under a non-empty
// allowlist it refuses a Pooler that leaves the PgBouncer image to the
// operator (refuseCnpgOperatorImage). It fills no default.
//
// The operator's own image, which it runs as the pod's bootstrap-controller
// init container, is not checked: no field names it.
//
// The instance count is deliberately not policed, neither a replica default
// nor a maximum: postgresql applies no policy to its pooler, so a maximum here
// would refuse, once postgresql is lowered onto this kind, a document that
// builds today.
func (c *CnpgPoolerConfig) ApplyPolicy(p oam.EnvironmentPolicy) error {
	if p == nil {
		return nil
	}
	if pgb := c.Spec.PgBouncer; pgb != nil && pgb.Image != "" {
		if err := enforceAllowedRegistries(pgb.Image, p.AllowedRegistries()); err != nil {
			return errors.Wrap(err, "pgbouncer.image")
		}
	}
	if t := c.Spec.Template; t != nil {
		if err := enforcePodTemplatePolicy("template.spec", &t.Spec, p); err != nil {
			return err
		}
	}
	// The path names postgresql's property too: postgresql lowers its pooler
	// onto this kind, and its pooler.image is written to pgbouncer.image.
	if !c.namesPgBouncerImage() {
		if err := refuseCnpgOperatorImage("pgbouncer.image (pooler.image on a postgresql component)", p.AllowedRegistries()); err != nil {
			return err
		}
	}
	return nil
}

// namesPgBouncerImage reports whether the Pooler names the image PgBouncer
// runs, from any of the sources the operator takes it from, in its order: the
// image of the template's regular container named "pgbouncer" (the operator
// fills that container's image only when it is empty), pgbouncer.image, and
// pgbouncer.imageCatalogRef. A catalog's images are the catalog's to hold.
func (c *CnpgPoolerConfig) namesPgBouncerImage() bool {
	if t := c.Spec.Template; t != nil {
		for _, ctr := range t.Spec.Containers {
			if ctr.Name == "pgbouncer" && ctr.Image != "" {
				return true
			}
		}
	}
	pgb := c.Spec.PgBouncer
	return pgb != nil && (pgb.Image != "" || pgb.ImageCatalogRef != nil)
}

// validateImageRefs holds the images the Pooler names to ValidateImageRef, with
// or without an environment policy: pgbouncer.image, and in the template the
// image of each init and regular container and the reference of each image
// volume. No untagged image and no :latest, as for a workload's container.
//
// A field that names no image is not checked: without a registry allowlist the
// operator supplies the PgBouncer image, so a template container without one is
// the ordinary form here, where the pod kinds refuse it
// (validateAuthoredPodSpec). Under a list, ApplyPolicy refuses a Pooler that
// names no PgBouncer image at all.
func (c *CnpgPoolerConfig) validateImageRefs() error {
	level := imageLevelOrTagged(c.imageLevel)
	if pgb := c.Spec.PgBouncer; pgb != nil && pgb.Image != "" {
		if err := ValidateImageRefAt(pgb.Image, level); err != nil {
			return errors.Wrap(err, "pgbouncer.image")
		}
	}
	t := c.Spec.Template
	if t == nil {
		return nil
	}
	for i, ctr := range t.Spec.InitContainers {
		if ctr.Image == "" {
			continue
		}
		if err := ValidateImageRefAt(ctr.Image, level); err != nil {
			return errors.Wrapf(err, "template.spec.initContainers[%d] %q", i, ctr.Name)
		}
	}
	for i, ctr := range t.Spec.Containers {
		if ctr.Image == "" {
			continue
		}
		if err := ValidateImageRefAt(ctr.Image, level); err != nil {
			return errors.Wrapf(err, "template.spec.containers[%d] %q", i, ctr.Name)
		}
	}
	return validateImageVolumeRefsAt("template.spec.", &t.Spec, level)
}

// Generate emits the Pooler: kure's identity-only constructor plus a deep copy
// of the spec. The parse-time refusals are repeated on what is emitted, since
// the config is exported and the Pooler is named by ObjectName, else from
// app.Name. The template's
// pod and container resources get admission's request/limit and hugepages
// checks (validatePodTemplateResources), as cnpg-cluster's do.
//
// A template that lists no containers is written with containers: []. The Go
// type cannot omit the template's spec and encodes an unset list as null,
// which the API server prunes before checking the CRD's required containers,
// so a metadata-only template would be refused. To the operator an empty list
// means what an omitted spec does: it adds its pgbouncer container either way.
func (c *CnpgPoolerConfig) Generate(app *stack.Application) ([]*client.Object, error) {
	name := kindObjectName(c.ObjectName, app.Name)
	if err := validateCnpgPoolerName(name); err != nil {
		return nil, err
	}
	if err := c.validate(name); err != nil {
		return nil, err
	}
	if t := c.Spec.Template; t != nil {
		if err := validatePodTemplateResources("template.spec", &t.Spec); err != nil {
			return nil, err
		}
	}
	pooler := kurecnpg.CreatePooler(name, app.Namespace)
	c.Spec.DeepCopyInto(&pooler.Spec)
	if t := pooler.Spec.Template; t != nil && t.Spec.Containers == nil {
		t.Spec.Containers = []corev1.Container{}
	}
	return kindObject(pooler, c.Metadata)
}
