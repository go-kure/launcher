package components

import (
	"slices"
	"strconv"
	"strings"

	helmv2 "github.com/fluxcd/helm-controller/api/v2"
	autov1 "github.com/fluxcd/image-automation-controller/api/v1"
	imagev1 "github.com/fluxcd/image-reflector-controller/api/v1"
	kustv1 "github.com/fluxcd/kustomize-controller/api/v1"
	notificationv1 "github.com/fluxcd/notification-controller/api/v1"
	sourcev1 "github.com/fluxcd/source-controller/api/v1"
	"github.com/go-kure/kure/pkg/kubernetes/fluxcd"
	"github.com/go-kure/kure/pkg/stack"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/internal/fluxduration"
)

// fluxcdReceiverType is the component type of the Receiver kind. It takes the
// prefix of `fluxcd-alert` and `fluxcd-provider`: a bare `receiver` names
// nothing.
const fluxcdReceiverType = "fluxcd-receiver"

// FluxcdReceiverHandler handles OAM fluxcd-receiver components: the kind-named
// projection of a notification.toolkit.fluxcd.io/v1 Receiver
// (go-kure/launcher#790).
//
// Its properties are exactly the top-level fields of
// notificationv1.ReceiverSpec, under their json names, decoded strictly
// (decodeKindSpec). It emits the Receiver, named after the component unless
// `objectName` names it, in the Flux namespace when one is set and else in the
// build namespace, and nothing else. No environment policy applies: see
// fluxKind, and the README for what `resources` reaches and the inbound path a
// Receiver opens. TestCoreKindSchemas_CoverSpec keeps the published key set
// equal to the upstream json tags.
type FluxcdReceiverHandler struct{}

// CanHandle returns true for the fluxcd-receiver component type.
func (h *FluxcdReceiverHandler) CanHandle(componentType string) bool {
	return componentType == fluxcdReceiverType
}

// ContractMetadata implements oam.ContractDescriber.
func (h *FluxcdReceiverHandler) ContractMetadata() oam.ContractMetadata {
	return contract(fluxcdReceiverType)
}

// ComponentObject declares the fluxcd-receiver kind's Receiver, which lands in
// the Flux namespace when one is set.
func (h *FluxcdReceiverHandler) ComponentObject() (schema.GroupKind, oam.ObjectScope) {
	return schema.GroupKind{Group: notificationv1.GroupVersion.Group, Kind: notificationv1.ReceiverKind}, oam.ObjectScopeFlux
}

// PropertySchema declares every top-level notificationv1.ReceiverSpec field by
// its json name.
func (h *FluxcdReceiverHandler) PropertySchema() map[string]oam.PropertySchema {
	return derivedSchema("fluxcd-receiver", h.schema)
}

// schema derives what PropertySchema publishes.
func (h *FluxcdReceiverHandler) schema() map[string]oam.PropertySchema {
	return withAPIDepth("fluxcd-receiver", publishNestedRequired("fluxcd-receiver", h.declaredSchema()))
}

// declaredSchema is PropertySchema before publishNestedRequired.
func (h *FluxcdReceiverHandler) declaredSchema() map[string]oam.PropertySchema {
	const spec = "Receiver spec."
	return map[string]oam.PropertySchema{
		"type":     withEnum(fluxSourceRequiredString("Required. "+spec+"type: the sender of the webhook, such as `github`, `gitlab`, `generic-hmac` or `generic-oidc`, which decides how a request is validated; the API lists the values it takes."), orEmpty(fluxReceiverTypes)...),
		"interval": fluxSourceString(spec + "interval: how often the Receiver is reconciled with its Secret, as a Flux duration; the API defaults it to 10m."),
		"events": {
			Type: oam.PropertyTypeArray, Description: spec + "events: the event types handled, such as `push` for GitHub or `Push Hook` for GitLab.",
			Items: &oam.PropertySchema{Type: oam.PropertyTypeString, Description: "One event type."},
		},
		"resources": {
			Type: oam.PropertyTypeArray, Required: true,
			Description: "Required. " + spec + "resources: the Flux objects a webhook makes the controller reconcile. An entry may name another namespace, and with the name `*` every object of a kind there, or with `matchLabels` every one that carries those labels: nothing holds it to the application's own namespace.",
			Items: &oam.PropertySchema{
				Type: oam.PropertyTypeObject, AdditionalProperties: true,
				Description: "One resource: `kind` and `name` (`*` for every object of the kind), both required, `apiVersion`, required unless the kind is one the notification controller defaults it for (" + strings.Join(receiverDefaultAPIVersionKinds, ", ") + "), `namespace`, `matchLabels`, which narrows the name `*` to the objects that carry those labels and which the API documents as needing that name, and `filter`, a CEL expression the controller evaluates.",
				Properties: map[string]oam.PropertySchema{
					"kind": withEnum(oam.PropertySchema{Type: oam.PropertyTypeString, Description: "The kind of the objects."}, orEmpty(fluxObjectKinds)...),
				},
			},
		},
		"resourceFilter": fluxSourceString(spec + "resourceFilter: a CEL expression the controller evaluates for each resource when a webhook is received; launcher writes it as authored and does not parse it."),
		"secretRef":      fluxSourceObject(spec + "secretRef: the Secret (`name`) that holds the token a request is validated with, in the namespace the object lands in; the API requires it for every type but `generic-oidc`, which must not set it."),
		"oidcProviders": {
			Type: oam.PropertyTypeArray, Description: spec + "oidcProviders: the OIDC issuers a `generic-oidc` Receiver authenticates requests with.",
			Items: &oam.PropertySchema{
				Type: oam.PropertyTypeObject, AdditionalProperties: true,
				Description: "One issuer: `issuerURL` and `validations` (each an `expression` and a `message`), both required, `audience` and `variables` (each a `name` and an `expression`); the expressions are CEL the controller evaluates.",
			},
		},
		"suspend": fluxSourceBool(spec + "suspend: stop handling events for this Receiver."),
	}
}

// receiverIssuerRemedy completes refuseHostedFieldUserinfo's message for an
// OIDC provider's `issuerURL`, which is written to the object in plain text.
const receiverIssuerRemedy = ", which would be written in plain text into the Receiver; an issuer URL names the issuer and carries no credential"

// refuseReceiverUserinfo refuses a user or a password in the `issuerURL` of
// each OIDC provider (refuseHostedFieldUserinfo): the API takes only an http
// or https URL there, so one with no host that holds an `@` is refused too,
// and the refusal does not name the value.
func refuseReceiverUserinfo(spec *notificationv1.ReceiverSpec) error {
	for i, p := range spec.OIDCProviders {
		if err := refuseHostedFieldUserinfo(fluxcdReceiverType, "oidcProviders["+strconv.Itoa(i)+"].issuerURL", p.IssuerURL, receiverIssuerRemedy); err != nil {
			return err
		}
	}
	return nil
}

// receiverDefaultAPIVersionKinds lists the kinds for which the notification
// controller fills in an omitted `apiVersion` of a resource: the keys of
// defaultFluxAPIVersions in internal/server/receiver_handlers.go of
// notification-controller v1.9.4, the version go.mod pins
// (go-kure/launcher#984). For any other kind, an omitted apiVersion makes the
// controller fail each webhook request with "apiVersion must be specified".
// It is the one copy production code reads: the refusal and the schema
// description both read it, as does
// TestReceiverDefaultAPIVersionKinds_AcceptedUnversioned. A Flux upgrade that
// changes the list also edits the other copies:
// TestReceiverDefaultAPIVersionKinds_PinsTheControllerDefaults keeps a
// deliberate second copy, and the prose docs name the kinds (this package's
// README, in the fluxcd-receiver catalog row and the apiVersion paragraph, and
// docs/oam/design-kurel-package.md, in the fluxcd-receiver row).
var receiverDefaultAPIVersionKinds = []string{
	"Bucket",            // source.toolkit.fluxcd.io/v1
	"GitRepository",     // source.toolkit.fluxcd.io/v1
	"HelmChart",         // source.toolkit.fluxcd.io/v1
	"HelmRepository",    // source.toolkit.fluxcd.io/v1
	"OCIRepository",     // source.toolkit.fluxcd.io/v1
	"ImageRepository",   // image.toolkit.fluxcd.io/v1
	"ArtifactGenerator", // source.extensions.fluxcd.io/v1beta1
}

// receiverKindAPIVersions gives the apiVersion the refusal of an unversioned
// resource suggests for its kind: for each kind the Receiver API's `kind` enum
// admits and receiverDefaultAPIVersionKinds leaves out, the GroupVersion of the
// Flux API module go.mod pins for that kind (go-kure/launcher#1010). It holds
// no defaulted kind, so the default list stays the one copy;
// TestReceiverKindAPIVersions_CoverTheEnum holds the two together to the enum
// marker of the pinned notification-controller API.
var receiverKindAPIVersions = map[string]string{
	"Kustomization":         kustv1.GroupVersion.String(),
	"HelmRelease":           helmv2.GroupVersion.String(),
	"ImagePolicy":           imagev1.GroupVersion.String(),
	"ImageUpdateAutomation": autov1.GroupVersion.String(),
	"ExternalArtifact":      sourcev1.GroupVersion.String(),
}

// refuseReceiverUnversionedResources refuses a resource with no `apiVersion`
// whose kind is not in receiverDefaultAPIVersionKinds: the API admits it, and
// the Receiver then fails on every webhook it receives instead of at build
// time. The refusal suggests the kind's own apiVersion
// (receiverKindAPIVersions), and for a kind outside the enum the HelmRelease
// one as an example.
func refuseReceiverUnversionedResources(spec *notificationv1.ReceiverSpec) error {
	for i, r := range spec.Resources {
		if r.APIVersion != "" || slices.Contains(receiverDefaultAPIVersionKinds, r.Kind) {
			continue
		}
		hint := "such as " + helmv2.GroupVersion.String() + " for a HelmRelease"
		if gv, ok := receiverKindAPIVersions[r.Kind]; ok {
			hint = "such as " + gv
		}
		return errors.Errorf("%s: resources[%d].apiVersion: required for kind %q, which the notification controller has no default version for; set apiVersion, %s", fluxcdReceiverType, i, r.Kind, hint)
	}
	return nil
}

// validateReceiver refuses what the strict decode admits and the Receiver
// cannot carry: an unversioned resource of a kind with no default
// (refuseReceiverUnversionedResources) and a credential in an issuer URL
// (refuseReceiverUserinfo).
func validateReceiver(spec *notificationv1.ReceiverSpec) error {
	if err := refuseReceiverUnversionedResources(spec); err != nil {
		return err
	}
	return refuseReceiverUserinfo(spec)
}

// fluxcdReceiverKind is the fluxcd-receiver kind: see fluxKind. The API
// requires `type` and `resources`, of a resource its `kind` and `name`, of an
// authored `secretRef` its `name`, and of an OIDC provider its `issuerURL` and
// `validations` with the fields of each validation and variable; the type would
// write each one empty. The list is generated (fluxcdReceiverRequired) from
// the markers of the upstream source. The API's expression rules, which tie
// `secretRef` and `oidcProviders` to `type`, are left to the API server
// (fluxRulesLeft). A resource with no `apiVersion` of a kind the controller
// has no default version for is refused, and so is a user or a password in an
// issuer URL (validateReceiver). The object reads the Secret of `secretRef`
// from its own namespace.
var fluxcdReceiverKind = &fluxKind[notificationv1.ReceiverSpec]{
	policyFreeKind: policyFreeKind[notificationv1.ReceiverSpec]{
		upstream: "notification.toolkit.fluxcd.io/v1 ReceiverSpec",
		validate: validateReceiver,
		required: fluxcdReceiverRequired,
		build: func(name, namespace string, spec *notificationv1.ReceiverSpec) client.Object {
			receiver := fluxcd.CreateReceiver(name, namespace)
			spec.DeepCopyInto(&receiver.Spec)
			return receiver
		},
	},
	reads: func(spec *notificationv1.ReceiverSpec, r *fluxReads) {
		r.secretRef(spec.SecretRef)
	},
	// A Receiver has status conditions, and its token Secret is what a request
	// is validated with.
	requiredReads: func(spec *notificationv1.ReceiverSpec, r *fluxReads) {
		if !spec.Suspend {
			r.secretRef(spec.SecretRef)
		}
	},
	durations: []fluxDurationField[notificationv1.ReceiverSpec]{
		{path: []string{"interval"}, form: fluxduration.Interval, get: func(s *notificationv1.ReceiverSpec) *metav1.Duration { return s.Interval }},
	},
}

// fluxcdReceiverRequired is the required list of the fluxcd-receiver kind,
// generated (kind_required.go) as fluxcdAlertRequired is.
var fluxcdReceiverRequired = generatedKindRequired(fluxcdReceiverType)

// fluxcdReceiverRequiredText is what the generated required paths of the
// fluxcd-receiver kind say of themselves (requiredText): the sentences of the
// list the kind kept by hand before its list was generated, byte for byte.
var fluxcdReceiverRequiredText = map[string]string{
	"type":                        "the sender of the webhook, such as `github` or `generic-hmac`",
	"resources":                   "the Flux objects a webhook makes the controller reconcile",
	"resources[].kind":            "the kind of the objects, such as GitRepository or OCIRepository",
	"resources[].name":            "the name of the object, or `*` for every object of the kind, or with `matchLabels` every one that carries those labels",
	"secretRef.name":              "the name of the Secret that holds the token a request is validated with",
	"oidcProviders[].issuerURL":   "the URL of the OIDC issuer, which must match the `iss` claim of its tokens",
	"oidcProviders[].validations": "the CEL expressions a token's claims must satisfy",
	"oidcProviders[].validations[].expression": "the CEL expression evaluated against the token's claims",
	"oidcProviders[].validations[].message":    "the message returned when the expression is false",
	"oidcProviders[].variables[].name":         "the name of the variable, a CEL identifier",
	"oidcProviders[].variables[].expression":   "the CEL expression that defines the variable",
}

// ToApplicationConfig decodes an OAM fluxcd-receiver component into its config.
func (h *FluxcdReceiverHandler) ToApplicationConfig(component *oam.Component, _ string) (stack.ApplicationConfig, error) {
	return fluxcdReceiverKind.config(component)
}
