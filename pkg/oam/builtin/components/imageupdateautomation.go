package components

import (
	autov1 "github.com/fluxcd/image-automation-controller/api/v1"
	"github.com/go-kure/kure/pkg/kubernetes/fluxcd"
	"github.com/go-kure/kure/pkg/stack"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/internal/fluxduration"
)

// imageUpdateAutomationType is the component type of the
// ImageUpdateAutomation kind.
const imageUpdateAutomationType = "imageupdateautomation"

// ImageUpdateAutomationHandler handles OAM imageupdateautomation components:
// the kind-named projection of an image.toolkit.fluxcd.io/v1
// ImageUpdateAutomation (go-kure/launcher#790).
//
// Its properties are exactly the top-level fields of
// autov1.ImageUpdateAutomationSpec, under their json names, decoded strictly
// (decodeKindSpec). It emits the ImageUpdateAutomation, named after the
// component unless `objectName` names it, in the Flux namespace when one is
// set and else in the build namespace, and nothing else. No environment policy
// applies: see fluxKind, and the README for what `sourceRef` reaches and what
// the object makes its controller write. TestCoreKindSchemas_CoverSpec keeps
// the published key set equal to the upstream json tags.
type ImageUpdateAutomationHandler struct{}

// CanHandle returns true for the imageupdateautomation component type.
func (h *ImageUpdateAutomationHandler) CanHandle(componentType string) bool {
	return componentType == imageUpdateAutomationType
}

// ContractMetadata implements oam.ContractDescriber.
func (h *ImageUpdateAutomationHandler) ContractMetadata() oam.ContractMetadata {
	return contract(imageUpdateAutomationType)
}

// ComponentObject declares the imageupdateautomation kind's
// ImageUpdateAutomation, which lands in the Flux namespace when one is set.
func (h *ImageUpdateAutomationHandler) ComponentObject() (schema.GroupKind, oam.ObjectScope) {
	return schema.GroupKind{Group: autov1.GroupVersion.Group, Kind: autov1.ImageUpdateAutomationKind}, oam.ObjectScopeFlux
}

// PropertySchema declares every top-level autov1.ImageUpdateAutomationSpec
// field by its json name.
func (h *ImageUpdateAutomationHandler) PropertySchema() map[string]oam.PropertySchema {
	return derivedSchema("imageupdateautomation", h.schema)
}

// schema derives what PropertySchema publishes.
func (h *ImageUpdateAutomationHandler) schema() map[string]oam.PropertySchema {
	return withAPIDepth("imageupdateautomation", publishNestedRequired("imageupdateautomation", h.declaredSchema()))
}

// declaredSchema is PropertySchema before publishNestedRequired.
func (h *ImageUpdateAutomationHandler) declaredSchema() map[string]oam.PropertySchema {
	const spec = "ImageUpdateAutomation spec."
	return map[string]oam.PropertySchema{
		"sourceRef": {
			Type: oam.PropertyTypeObject, Required: true, AdditionalProperties: true,
			Description: "Required. " + spec + "sourceRef: the GitRepository that gives access to the repository the automation commits to (`kind`, which is `GitRepository`, and `name`, both required; `apiVersion`, `namespace`). It may name another namespace: nothing holds it to the application's own.",
			Properties: map[string]oam.PropertySchema{
				"kind": withEnum(oam.PropertySchema{Type: oam.PropertyTypeString, Description: "The kind of the source."}, orEmpty(gitRepositoryKinds)...),
			},
		},
		"git": fluxSourceObject(spec + "git: how the repository is checked out (`checkout.ref`), committed to (`commit`, with its `author.email`, required once `git` is written; `signingKey`, `messageTemplate`, `messageTemplateValues`) and pushed to (`push.branch`, `push.refspec`, `push.options`). The Secret `commit.signingKey.secretRef` names is one of the namespace the object lands in."),
		"interval": {
			Type: oam.PropertyTypeString, Required: true,
			Description: "Required. " + spec + "interval: the least time between two runs of the automation, as a Flux duration.",
		},
		"policyChangeDelay": {
			Type:        oam.PropertyTypeString,
			Description: spec + "policyChangeDelay: how long a run an ImagePolicy change triggers waits, so that the image updates that arrive within it are committed together, as a Flux duration; with `policySelector` set, only a change to a selected policy triggers one. Unset, the automation runs as soon as a policy changes.",
		},
		"policySelector": fluxSourceObject(spec + "policySelector: a label selector over the ImagePolicies of the object's namespace whose selections are applied; every one of them when unset."),
		"update":         fluxSourceObject(spec + "update: how the files are updated: `strategy` (`Setters`, the API's default) and the `path` of the directory to update, the root of the repository when unset."),
		"suspend":        fluxSourceBool(spec + "suspend: stop running this automation."),
	}
}

// imageUpdateAutomationKind is the imageupdateautomation kind: see fluxKind.
// The API requires `sourceRef` with its `kind` and `name`, and `interval`; of
// an authored `git` its `commit` with the author's `email`, of an authored
// checkout its `ref`, and of an authored signing key its `secretRef` with its
// `name`; the type would write each one empty. The API defaults
// `sourceRef.kind`, and it is required here all the same: the type writes it
// empty, which is a value and not the default. Of a match expression of
// `policySelector` it requires the key and the operator
// (labelSelectorRequired), fields of a Kubernetes type with no +required
// marker. The list is generated (imageUpdateAutomationRequired) from the
// markers of the upstream source, and the two of an expression from the source
// of metav1.LabelSelectorRequirement by the schema generators' rule.
// `interval` and `policyChangeDelay` are held to the form their pattern
// takes. The object reads one
// Secret from its own namespace, the signing key's.
var imageUpdateAutomationKind = &fluxKind[autov1.ImageUpdateAutomationSpec]{
	policyFreeKind: policyFreeKind[autov1.ImageUpdateAutomationSpec]{
		upstream:       "image.toolkit.fluxcd.io/v1 ImageUpdateAutomationSpec",
		defaultedZeros: fluxDefaultedZeros(map[string]string{"update.strategy": `"Setters"`}),
		required:       imageUpdateAutomationRequired,
		build: func(name, namespace string, spec *autov1.ImageUpdateAutomationSpec) client.Object {
			automation := fluxcd.CreateImageUpdateAutomation(name, namespace)
			spec.DeepCopyInto(&automation.Spec)
			return automation
		},
	},
	reads: func(spec *autov1.ImageUpdateAutomationSpec, r *fluxReads) {
		if spec.GitSpec != nil && spec.GitSpec.Commit.SigningKey != nil {
			r.secretRef(&spec.GitSpec.Commit.SigningKey.SecretRef)
		}
	},
	requiredReads: func(spec *autov1.ImageUpdateAutomationSpec, r *fluxReads) {
		if !spec.Suspend && spec.GitSpec != nil && spec.GitSpec.Commit.SigningKey != nil {
			r.secretRef(&spec.GitSpec.Commit.SigningKey.SecretRef)
		}
	},
	requiredSource: func(spec *autov1.ImageUpdateAutomationSpec) (field, kind, name, namespace string) {
		if spec.Suspend {
			return "", "", "", ""
		}
		return "sourceRef", spec.SourceRef.Kind, spec.SourceRef.Name, spec.SourceRef.Namespace
	},
	durations: []fluxDurationField[autov1.ImageUpdateAutomationSpec]{
		{path: []string{"interval"}, form: fluxduration.Interval, get: func(s *autov1.ImageUpdateAutomationSpec) *metav1.Duration { return &s.Interval }},
		{path: []string{"policyChangeDelay"}, form: fluxduration.Interval, get: func(s *autov1.ImageUpdateAutomationSpec) *metav1.Duration { return s.PolicyChangeDelay }},
	},
}

// imageUpdateAutomationRequired is the required list of the
// imageupdateautomation kind, generated (kind_required.go) as
// fluxcdAlertRequired is.
var imageUpdateAutomationRequired = generatedKindRequired(imageUpdateAutomationType)

// imageUpdateAutomationRequiredText is what the generated required paths of
// the imageupdateautomation kind say of themselves (requiredText): the
// sentences of the list the kind kept by hand before its list was generated,
// byte for byte, and what labelSelectorRequired says of the key and the
// operator of a match expression of `policySelector`.
var imageUpdateAutomationRequiredText = requiredFields(map[string]string{
	"sourceRef":                            "the GitRepository that gives access to the repository the automation commits to",
	"sourceRef.kind":                       "the kind of the source: `GitRepository`, the API's default, which the object would otherwise write empty",
	"sourceRef.name":                       "the name of the GitRepository",
	"interval":                             "the least time between two runs of the automation, such as `30m`",
	"git.checkout.ref":                     "the branch, tag or commit to clone",
	"git.commit":                           "how the automation commits",
	"git.commit.author":                    "the author of the commits",
	"git.commit.author.email":              "the email address of the author of the commits",
	"git.commit.signingKey.secretRef":      "the Secret that holds the signing key",
	"git.commit.signingKey.secretRef.name": "the name of the Secret that holds the signing key, in the namespace the object lands in",
}, labelSelectorRequired("policySelector"))

// ToApplicationConfig decodes an OAM imageupdateautomation component into its
// config.
func (h *ImageUpdateAutomationHandler) ToApplicationConfig(component *oam.Component, _ string) (stack.ApplicationConfig, error) {
	return imageUpdateAutomationKind.config(component)
}
