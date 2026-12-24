package components

import (
	esv1 "github.com/external-secrets/external-secrets/apis/externalsecrets/v1"
	"github.com/go-kure/kure/pkg/kubernetes/externalsecrets"
	"github.com/go-kure/kure/pkg/stack"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/go-kure/launcher/pkg/oam"
)

// ExternalSecretHandler handles OAM externalsecret components: the kind-named
// projection of an external-secrets.io/v1 ExternalSecret
// (go-kure/launcher#790).
//
// Its properties are exactly the top-level fields of esv1.ExternalSecretSpec,
// under their json names, decoded strictly (decodeKindSpec). It emits the
// ExternalSecret, named after the component unless `objectName` names it, in
// the build namespace, and nothing else: no store is created or looked up, and
// the store reference is the author's, where the `external-secret` trait can
// take its from the cluster profile. TestCoreKindSchemas_CoverSpec keeps the
// published key set equal to the upstream json tags.
type ExternalSecretHandler struct{}

// CanHandle returns true for the externalsecret component type.
func (h *ExternalSecretHandler) CanHandle(componentType string) bool {
	return componentType == "externalsecret"
}

// PropertySchema declares every top-level esv1.ExternalSecretSpec field by its
// json name, with the fields of each below it (withAPIDepth).
// ToApplicationConfig also decodes the whole map strictly into the spec.
func (h *ExternalSecretHandler) PropertySchema() map[string]oam.PropertySchema {
	return derivedSchema("externalsecret", h.schema)
}

// schema derives what PropertySchema publishes.
func (h *ExternalSecretHandler) schema() map[string]oam.PropertySchema {
	return withAPIDepth("externalsecret", oam.DeclareBounds(publishNestedRequired("externalsecret", externalSecretSchema()), targetManifestBounds("target")))
}

// externalSecretKind is the externalsecret kind: see policyHeldKind. validate
// refuses the one authored value the object cannot carry
// (refuseDataGeneratorRef); enforce, a target.manifest of a kind the
// environment policy checks (enforceTargetManifest). The API's other rules are
// left to the API server.
var externalSecretKind = &policyHeldKind[esv1.ExternalSecretSpec]{
	policyFreeKind: policyFreeKind[esv1.ExternalSecretSpec]{
		upstream:       "external-secrets.io/v1 ExternalSecretSpec",
		required:       externalSecretRequired,
		defaultedZeros: externalSecretDefaultedZeros(""),
		validate:       validateExternalSecret,
		build: func(name, namespace string, spec *esv1.ExternalSecretSpec) client.Object {
			secret := externalsecrets.CreateExternalSecret(name, namespace)
			spec.DeepCopyInto(&secret.Spec)
			return secret
		},
		made: externalSecretMadeObject,
	},
	enforce: enforceExternalSecretPolicy,
}

// externalSecretMadeObject reports the Secret the External Secrets Operator
// creates for an ExternalSecret named objectName: target.name, else the
// ExternalSecret's own name, under every creationPolicy that creates it
// (Owner, the default, Orphan and CreateOrMerge), as the external-secret
// trait's rule. Under Merge it only updates a Secret that exists apart from
// it, under None it writes no Secret at all, and a target.manifest makes
// another kind of object, so it makes none the check can prove.
func externalSecretMadeObject(objectName string, spec *esv1.ExternalSecretSpec) (kind, name string, ok bool) {
	target := spec.Target
	if target.Manifest != nil || target.CreationPolicy == esv1.CreatePolicyMerge || target.CreationPolicy == esv1.CreatePolicyNone {
		return "", "", false
	}
	if target.Name != "" {
		return "Secret", target.Name, true
	}
	return "Secret", objectName, true
}

// ToApplicationConfig decodes an OAM externalsecret component into its config.
// The namespace is taken from the application at Generate time.
func (h *ExternalSecretHandler) ToApplicationConfig(component *oam.Component, _ string) (stack.ApplicationConfig, error) {
	return externalSecretKind.config(component)
}
