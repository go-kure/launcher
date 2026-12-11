package components

import (
	"encoding/json"
	"reflect"
	"strconv"
	"strings"

	"github.com/go-kure/kure/pkg/kubernetes/garage"
	"github.com/go-kure/kure/pkg/stack"
	garagev1beta1 "github.com/rajsinghtech/garage-operator/api/v1beta1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin"
	"github.com/go-kure/launcher/pkg/oam/internal/requiredfields"
)

// This file holds the two kind components of the Garage operator's API
// (go-kure/launcher#1781): garage-bucket and garage-key, the kind-named
// projections of a garage.rajsingh.info/v1beta1 GarageBucket and GarageKey.
// The operator (github.com/rajsinghtech/garage-operator) takes the
// certificate of its admission webhooks from cert-manager, as its chart
// installs it. Its other kinds have no component.
//
// Each kind's properties are the top-level fields of the upstream spec, decoded
// strictly. What the operator's webhook refuses of a new object and that reads
// the object alone is refused at build by the operator's own validation
// (ValidateGarageBucketSpec, ValidateGarageKeySpec), run on the built object,
// since it reads the object's name and namespace. What the webhook decides by
// reading the cluster (a GarageReferenceGrant, a bucket claimed twice) and the
// rules on an update are the cluster's.

// GarageBucketHandler handles OAM garage-bucket components: one bucket in a
// GarageCluster. It emits the GarageBucket, named after the component unless
// `objectName` names it, in the build namespace, and nothing else.
type GarageBucketHandler struct{}

// GarageKeyHandler handles OAM garage-key components: one access key of a
// GarageCluster. It emits the GarageKey, named after the component unless
// `objectName` names it, in the build namespace, and nothing else: the operator
// writes the Secret with the credentials.
type GarageKeyHandler struct{}

// CanHandle returns true for the garage-bucket component type.
func (h *GarageBucketHandler) CanHandle(componentType string) bool {
	return componentType == "garage-bucket"
}

// CanHandle returns true for the garage-key component type.
func (h *GarageKeyHandler) CanHandle(componentType string) bool {
	return componentType == "garage-key"
}

// ContractMetadata implements oam.ContractDescriber.
func (h *GarageBucketHandler) ContractMetadata() oam.ContractMetadata {
	return contract("garage-bucket")
}

// ContractMetadata implements oam.ContractDescriber.
func (h *GarageKeyHandler) ContractMetadata() oam.ContractMetadata { return contract("garage-key") }

// garageKind is the group and kind of one object of the Garage operator's API.
func garageKind(kind string) schema.GroupKind {
	return schema.GroupKind{Group: garagev1beta1.GroupVersion.Group, Kind: kind}
}

// ComponentObject declares the garage-bucket kind's GarageBucket.
func (h *GarageBucketHandler) ComponentObject() (schema.GroupKind, oam.ObjectScope) {
	return garageKind("GarageBucket"), oam.ObjectScopeNamespaced
}

// ComponentObject declares the garage-key kind's GarageKey.
func (h *GarageKeyHandler) ComponentObject() (schema.GroupKind, oam.ObjectScope) {
	return garageKind("GarageKey"), oam.ObjectScopeNamespaced
}

// garageClusterRefText is what both kinds say of clusterRef.
const garageClusterRefText = "the GarageCluster the object belongs to: name (required) and namespace (unset, the object's own; another namespace needs a GarageReferenceGrant there). kubeConfigSecretRef is refused by the operator. The API refuses a change once the object exists."

// PropertySchema declares every top-level garagev1beta1.GarageBucketSpec field
// by its json name. Structured fields are open objects whose content is checked
// by the strict decode, not by this schema.
func (h *GarageBucketHandler) PropertySchema() map[string]oam.PropertySchema {
	return publishNestedRequired("garage-bucket", h.declaredSchema())
}

// declaredSchema is PropertySchema before publishNestedRequired.
func (h *GarageBucketHandler) declaredSchema() map[string]oam.PropertySchema {
	const spec = "GarageBucket spec."
	object := func(desc string) oam.PropertySchema {
		return oam.PropertySchema{Type: oam.PropertyTypeObject, AdditionalProperties: true, Description: spec + desc}
	}
	list := func(desc, item string) oam.PropertySchema {
		return oam.PropertySchema{
			Type: oam.PropertyTypeArray, Description: spec + desc,
			Items: &oam.PropertySchema{Type: oam.PropertyTypeObject, AdditionalProperties: true, Description: item},
		}
	}
	text := func(desc string) oam.PropertySchema {
		return oam.PropertySchema{Type: oam.PropertyTypeString, Description: spec + desc}
	}
	clusterRef := object("clusterRef: " + garageClusterRefText)
	clusterRef.Required, clusterRef.Description = true, "Required. "+clusterRef.Description
	return map[string]oam.PropertySchema{
		"clusterRef":      clusterRef,
		"deletionPolicy":  withEnum(text("deletionPolicy: what happens to the Garage bucket when the object is deleted: Delete or Retain. Unset, the API's default applies: Delete."), garageDeletionPolicies...),
		"globalAlias":     text("globalAlias: the bucket's name in Garage. Unset, the object's name. 3 to 63 lowercase letters, digits, dots and hyphens."),
		"localAliases":    list("localAliases: bucket names seen by one key only.", "One alias: keyRef (the GarageKey's name, in the object's namespace) and alias."),
		"quotas":          object("quotas: maxSize (a quantity, such as 10Gi) and maxObjects. Leave one out for no limit: Garage enforces 0 as a limit that refuses every write."),
		"website":         object("website: static website hosting: enabled, indexDocument (unset, index.html) and errorDocument."),
		"keyPermissions":  list("keyPermissions: what keys may do with this bucket.", "One grant: keyRef (name, and namespace) and at least one of read, write and owner set to true."),
		"bucketId":        text("bucketId: adopts the existing Garage bucket of this ID; the operator then creates none."),
		"websiteExposure": object("websiteExposure: an Ingress (ingress) or a Gateway API HTTPRoute (gateway) for a website-enabled bucket, with hostnames and backendRef."),
		"lifecycle":       object("lifecycle: rules that expire objects or abort incomplete multipart uploads. Each rule has an id and at least one action."),
	}
}

// PropertySchema declares every top-level garagev1beta1.GarageKeySpec field by
// its json name. Structured fields are open objects whose content is checked by
// the strict decode, not by this schema.
func (h *GarageKeyHandler) PropertySchema() map[string]oam.PropertySchema {
	return oam.DeclareBounds(publishNestedRequired("garage-key", h.declaredSchema()), map[string][]oam.RefusalClass{
		"importKey":      {oam.RefusalExplicitSecret},
		"secretTemplate": {oam.RefusalExplicitSecret},
	})
}

// declaredSchema is PropertySchema before publishNestedRequired.
func (h *GarageKeyHandler) declaredSchema() map[string]oam.PropertySchema {
	const spec = "GarageKey spec."
	object := func(desc string) oam.PropertySchema {
		return oam.PropertySchema{Type: oam.PropertyTypeObject, AdditionalProperties: true, Description: spec + desc}
	}
	clusterRef := object("clusterRef: " + garageClusterRefText)
	clusterRef.Required, clusterRef.Description = true, "Required. "+clusterRef.Description
	return map[string]oam.PropertySchema{
		"clusterRef":     clusterRef,
		"name":           {Type: oam.PropertyTypeString, Description: spec + "name: the key's friendly name in Garage. Unset, the object's name."},
		"importKey":      object("importKey: imports existing credentials: secretRef (a Secret of the object's namespace, with accessKeyIdKey and secretAccessKeyKey) or accessKeyId and secretAccessKey written here. An inline secretAccessKey is refused under an EnvironmentPolicy that forbids explicit secrets."),
		"secretTemplate": object("secretTemplate: the Secret the operator writes: name (unset, the object's), labels, annotations, type, the data key names, what to include, and additionalData, which an EnvironmentPolicy that forbids explicit secrets refuses."),
		"bucketPermissions": {
			Type: oam.PropertyTypeArray, Description: spec + "bucketPermissions: what the key may do with buckets.",
			Items: &oam.PropertySchema{
				Type: oam.PropertyTypeObject, AdditionalProperties: true,
				Description: "One grant: exactly one of bucketRef (name, and namespace), bucketId and globalAlias, and at least one of read, write and owner set to true.",
			},
		},
		"allBuckets":  object("allBuckets: read, write and owner flags; each one set holds on every bucket of the cluster, those no object manages among them. A cluster in another namespace takes it only under a grant with bucketScope: Cluster."),
		"permissions": object("permissions: createBucket, whether the key may create buckets through the S3 API."),
		"expiresAt":   {Type: oam.PropertyTypeString, Description: spec + "expiresAt: when Garage stops accepting the key, in RFC 3339 form, to the second. Not with neverExpires: true."},
		"neverExpires": {
			Type:        oam.PropertyTypeBoolean,
			Description: spec + "neverExpires: true clears any expiry of the key, and is refused beside expiresAt.",
		},
	}
}

// garageDeletionPolicies are the values of deletionPolicy.
var garageDeletionPolicies = []garagev1beta1.BucketDeletionPolicy{garagev1beta1.BucketDeletionPolicyDelete, garagev1beta1.BucketDeletionPolicyRetain}

// garageObjectName states, in a defaulted-zero list, the default the
// operator's webhook fills: the object's name.
const garageObjectName = "of the object's name"

// garageBucketDefaultedZeros and garageKeyDefaultedZeros are the strings of
// the two specs whose encoding omits "" and to which the CRD or the operator's
// webhook gives another value. TestGarageKinds_NoDefaultIsLost holds each
// list to its CRD and to the webhook's own defaulter.
var (
	garageBucketDefaultedZeros = defaultedZeroFields{
		api:       "Garage operator",
		defaulter: "API server",
		fields: map[string]string{
			"deletionPolicy":           `"Delete"`,
			"globalAlias":              garageObjectName,
			"website.indexDocument":    `"index.html"`,
			"lifecycle.rules[].status": `"Enabled"`,
		},
	}
	garageKeyDefaultedZeros = defaultedZeroFields{
		api:       "Garage operator",
		defaulter: "API server",
		fields: map[string]string{ //nolint:gosec // G101: the data key names the CRD defaults, no credential
			"name":                                  garageObjectName,
			"secretTemplate.name":                   garageObjectName,
			"secretTemplate.accessKeyIdKey":         `"access-key-id"`,
			"secretTemplate.bucketNameKey":          `"bucket"`,
			"secretTemplate.credentialsFileKey":     `"credentials"`,
			"secretTemplate.credentialsFileProfile": `"default"`,
			"secretTemplate.endpointKey":            `"endpoint"`,
			"secretTemplate.hostKey":                `"host"`,
			"secretTemplate.regionKey":              `"region"`,
			"secretTemplate.schemeKey":              `"scheme"`,
			"secretTemplate.secretAccessKeyKey":     `"secret-access-key"`,
			"secretTemplate.type":                   `"Opaque"`,
			"secretTemplate.websiteUrlKey":          `"website-url"`,
		},
	}
)

// garageBucketKind is the garage-bucket kind: see policyFreeKind. A bucket runs
// no pod, names no image and holds no secret.
var garageBucketKind = &policyFreeKind[garagev1beta1.GarageBucketSpec]{
	upstream:       "garage.rajsingh.info/v1beta1 GarageBucketSpec",
	required:       generatedKindRequired("garage-bucket"),
	defaultedZeros: garageBucketDefaultedZeros,
	validate:       validateGarageBucket,
	build: func(name, namespace string, spec *garagev1beta1.GarageBucketSpec) client.Object {
		bucket := garage.CreateGarageBucket(name, namespace)
		spec.DeepCopyInto(&bucket.Spec)
		return bucket
	},
	checkObject: func(obj client.Object) error {
		bucket, ok := obj.(*garagev1beta1.GarageBucket)
		if !ok {
			return errors.Errorf("internal: the garage-bucket kind built a %T", obj)
		}
		return garageRefusal(garagev1beta1.ValidateGarageBucketSpec(bucket), unreadableStrings(bucket.Spec))
	},
}

// garageKeyKind is the garage-key kind: see policyHeldKind. The policy reaches
// the values the document writes into the object for the Secret
// (enforceGarageKeyPolicy).
var garageKeyKind = &policyHeldKind[garagev1beta1.GarageKeySpec]{
	policyFreeKind: policyFreeKind[garagev1beta1.GarageKeySpec]{
		upstream:       "garage.rajsingh.info/v1beta1 GarageKeySpec",
		required:       generatedKindRequired("garage-key"),
		defaultedZeros: garageKeyDefaultedZeros,
		validate:       validateGarageKey,
		selfDecoded:    garageKeyShapes,
		build: func(name, namespace string, spec *garagev1beta1.GarageKeySpec) client.Object {
			key := garage.CreateGarageKey(name, namespace)
			spec.DeepCopyInto(&key.Spec)
			return key
		},
		checkObject: func(obj client.Object) error {
			key, ok := obj.(*garagev1beta1.GarageKey)
			if !ok {
				return errors.Errorf("internal: the garage-key kind built a %T", obj)
			}
			// The secrets come first: one is hidden even where it is readable.
			hidden := append(garageKeySecrets(&key.Spec), unreadableStrings(key.Spec)...)
			return garageRefusal(garagev1beta1.ValidateGarageKeySpec(key), hidden)
		},
		// The operator writes the credentials into a Secret of the key's
		// namespace, named by secretTemplate.name or else the key.
		made: func(objectName string, spec *garagev1beta1.GarageKeySpec) (kind, name string, ok bool) {
			if t := spec.SecretTemplate; t != nil && t.Name != "" {
				return "Secret", t.Name, true
			}
			return "Secret", objectName, true
		},
	},
	enforce: enforceGarageKeyPolicy,
}

// refuseGarageKubeConfigRef refuses clusterRef.kubeConfigSecretRef, which the
// CRD declares and the operator does not read. The operator's validation
// refuses it too; it is refused here to name the field first.
func refuseGarageKubeConfigRef(ref garagev1beta1.ClusterReference) error {
	if ref.KubeConfigSecretRef != nil {
		return errors.New("clusterRef.kubeConfigSecretRef: not supported by the Garage operator, which reaches a GarageCluster through its own client only; leave it out")
	}
	return nil
}

// validateGarageBucket refuses kubeConfigSecretRef, and an expirationDate of
// the zero time, which metav1.Time writes as null: the rule would lose its
// action.
func validateGarageBucket(spec *garagev1beta1.GarageBucketSpec) error {
	if err := refuseGarageKubeConfigRef(spec.ClusterRef); err != nil {
		return err
	}
	if spec.Lifecycle == nil {
		return nil
	}
	for i, rule := range spec.Lifecycle.Rules {
		if rule.ExpirationDate != nil && rule.ExpirationDate.IsZero() {
			return errors.Errorf("lifecycle.rules[%d].expirationDate: the zero time cannot be carried by the Garage operator API types, which write it as no date", i)
		}
	}
	return nil
}

// validateGarageKey refuses kubeConfigSecretRef, and an expiresAt of the zero
// time, which metav1.Time writes as null: the object would carry no expiry
// value.
func validateGarageKey(spec *garagev1beta1.GarageKeySpec) error {
	if err := refuseGarageKubeConfigRef(spec.ClusterRef); err != nil {
		return err
	}
	if spec.ExpiresAt != nil && spec.ExpiresAt.IsZero() {
		return errors.New("expiresAt: the zero time cannot be carried by the Garage operator API types, which write it as no value")
	}
	return nil
}

// refuseGarageExpiryFraction refuses an expiresAt with a fraction of a second
// other than zero: metav1.Time writes the time to the second. It reads the
// text, as refuseCnpgValidUntilFraction does, since the decode keeps nine
// digits of a fraction only, and reads it from the properties' JSON form, which
// is what the decode reads, so that a Go caller's value of another type is
// held too.
func refuseGarageExpiryFraction(props map[string]any) error {
	data, err := json.Marshal(props)
	if err != nil {
		return errors.Wrap(err, "properties do not serialize to JSON")
	}
	var read struct {
		ExpiresAt any `json:"expiresAt"`
	}
	if err := json.Unmarshal(data, &read); err != nil {
		return errors.Wrap(err, "internal: read the properties' own JSON")
	}
	text, ok := read.ExpiresAt.(string)
	if !ok {
		return nil
	}
	if m := cnpgValidUntilFraction.FindStringSubmatch(text); m != nil && strings.Trim(m[1], "0") != "" {
		return errors.New("expiresAt: a fraction of a second cannot be carried by the Garage operator API types, which write the time to the second")
	}
	return nil
}

// enforceGarageKeyPolicy holds a GarageKey's spec to the environment policy:
// under one that forbids explicit secrets (oam.ExplicitSecretPolicy) an
// imported secret access key written into the object is refused, and so is a
// non-empty value of secretTemplate.additionalData, which the operator copies
// into the Secret. Neither message quotes a value or a key.
func enforceGarageKeyPolicy(spec *garagev1beta1.GarageKeySpec, p oam.Policy) error {
	if oam.ExplicitSecretsAllowed(p) {
		return nil
	}
	if spec.ImportKey != nil && spec.ImportKey.SecretAccessKey != "" {
		return oam.NewPolicyRefusal(oam.RefusalExplicitSecret, "importKey.secretAccessKey: holds the secret access key in the object, and the environment policy forbids explicit secrets; name a Secret created out of band in importKey.secretRef instead")
	}
	if t := spec.SecretTemplate; t != nil {
		for _, value := range t.AdditionalData {
			if value != "" {
				return oam.NewPolicyRefusal(oam.RefusalExplicitSecret, "secretTemplate.additionalData: writes values of the document into the Secret, and the environment policy forbids explicit secrets; leave it out")
			}
		}
	}
	return nil
}

// garageUnreadableValue replaces, in a message of the operator's validation, a
// value of the spec that is not passed on.
const garageUnreadableValue = requiredfields.UnreadableValue

// garageKeySecrets are the values of spec that are secrets by the field they
// sit in.
func garageKeySecrets(spec *garagev1beta1.GarageKeySpec) []string {
	var secrets []string
	if k := spec.ImportKey; k != nil && k.SecretAccessKey != "" {
		secrets = append(secrets, k.SecretAccessKey)
	}
	if t := spec.SecretTemplate; t != nil {
		for _, value := range t.AdditionalData {
			if len(value) >= 3 {
				secrets = append(secrets, value)
			}
		}
	}
	return secrets
}

// garageRefusal is err, the operator's validation of an object, as a build
// refusal. The operator quotes the value it refuses, so each of hidden is
// replaced: a value that is not readable (go-kure/launcher#1878), or a secret.
func garageRefusal(err error, hidden []string) error {
	if err == nil {
		return nil
	}
	return errors.Errorf("refused by the Garage operator's validation: %s", maskMatches(err.Error(), hidden))
}

// maskMatches replaces with garageUnreadableValue every part of message that a
// value of hidden covers, as it is or as strconv.Quote writes it. Every match is
// found in message as it came, so that no replacement keeps another value from
// being found; matches that overlap or touch are replaced once.
func maskMatches(message string, hidden []string) string {
	covered := make([]bool, len(message))
	for _, value := range hidden {
		quoted := strconv.Quote(value)
		for _, form := range []string{value, quoted[1 : len(quoted)-1]} {
			if form == "" {
				continue
			}
			// From one byte past each match, so that a value that overlaps
			// itself is found too.
			for from := 0; ; from++ {
				i := strings.Index(message[from:], form)
				if i < 0 {
					break
				}
				from += i
				for j := range len(form) {
					covered[from+j] = true
				}
			}
		}
	}
	var out strings.Builder
	for i := range len(message) {
		switch {
		case !covered[i]:
			out.WriteByte(message[i])
		case i == 0 || !covered[i-1]:
			out.WriteString(garageUnreadableValue)
		}
	}
	return out.String()
}

// unreadableStrings are the strings of value's JSON form, map keys among them,
// that are not readable. One of fewer than three bytes is left out: it holds
// nothing to hide, and replacing it would garble the message.
func unreadableStrings(value any) []string {
	data, err := json.Marshal(value)
	if err != nil {
		return nil
	}
	var tree any
	if err := json.Unmarshal(data, &tree); err != nil {
		return nil
	}
	var found []string
	add := func(s string) {
		if len(s) >= 3 && !requiredfields.Readable(s) {
			found = append(found, s)
		}
	}
	var walk func(any)
	walk = func(v any) {
		switch v := v.(type) {
		case string:
			add(v)
		case []any:
			for _, e := range v {
				walk(e)
			}
		case map[string]any:
			for k, e := range v {
				add(k)
				walk(e)
			}
		}
	}
	walk(tree)
	return found
}

// garageKeyShapes are the types of GarageKeySpec that decode themselves, with
// the plain shape each reads: the strict decode drops an unknown key inside
// one, so the kind and the raw-object check look for it
// (builtin.UnknownJSONFieldPathIn, policyFreeKind.selfDecoded).
var garageKeyShapes = builtin.SelfDecodedShapes{
	reflect.TypeFor[garagev1beta1.BucketRef](): reflect.TypeFor[struct {
		Name      string `json:"name"`
		Namespace string `json:"namespace,omitempty"`
	}](),
}

// refuseGarageCOSIMarks refuses the marks of the operator's COSI driver with
// which the operator writes no Secret for a new key, while the component
// declares one as made: a provisioning state of pending, an account id, which
// the operator takes only beside a status it wrote itself, and the managed
// label beside a reservation owner. marks are the component's own labels and
// annotations; one a trait adds to the object is not read.
func refuseGarageCOSIMarks(marks oam.ObjectMetadata) error {
	if marks.Annotations[garagev1beta1.AnnotationCOSIProvisioningState] == garagev1beta1.COSIProvisioningStatePending {
		return errors.Errorf("annotations: %s %q is the operator's mark of a key its COSI driver is still importing; it writes no Secret for one",
			garagev1beta1.AnnotationCOSIProvisioningState, garagev1beta1.COSIProvisioningStatePending)
	}
	if marks.Annotations[garagev1beta1.AnnotationCOSIAccountID] != "" {
		return errors.Errorf("annotations: %s pins the identity of a key the operator's COSI driver manages; the operator takes it only beside a status it wrote itself, and writes no Secret for a new key that carries it",
			garagev1beta1.AnnotationCOSIAccountID)
	}
	if marks.Labels[garagev1beta1.LabelCOSIManaged] == "true" && marks.Annotations[garagev1beta1.AnnotationCOSIReservationOwner] != "" {
		return errors.Errorf("labels: %s beside the annotation %s marks a key the operator's COSI driver manages; it writes no Secret for one",
			garagev1beta1.LabelCOSIManaged, garagev1beta1.AnnotationCOSIReservationOwner)
	}
	return nil
}

// ToApplicationConfig decodes an OAM garage-bucket component into its config.
// The object takes the namespace of the application it is generated in.
func (h *GarageBucketHandler) ToApplicationConfig(component *oam.Component, _ string) (stack.ApplicationConfig, error) {
	return garageBucketKind.config(component)
}

// ToApplicationConfig decodes an OAM garage-key component into its config. The
// object takes the namespace of the application it is generated in.
func (h *GarageKeyHandler) ToApplicationConfig(component *oam.Component, _ string) (stack.ApplicationConfig, error) {
	cfg, err := garageKeyKind.config(component)
	if err != nil {
		return nil, err
	}
	if path := builtin.UnknownJSONFieldPathIn[garagev1beta1.GarageKeySpec](component.Properties, garageKeyKind.selfDecoded); path != "" {
		return nil, errors.Errorf("properties do not decode into a %s: unknown field %s", garageKeyKind.upstream, path)
	}
	if err := refuseGarageExpiryFraction(component.Properties); err != nil {
		return nil, err
	}
	if err := refuseGarageCOSIMarks(component.ObjectMetadata()); err != nil {
		return nil, err
	}
	return cfg, nil
}
