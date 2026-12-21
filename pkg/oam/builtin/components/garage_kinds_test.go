package components_test

import (
	"encoding/json"
	"strings"
	"testing"

	garagev1beta1 "github.com/rajsinghtech/garage-operator/api/v1beta1"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin/components"
)

// garageClusterRef is the reference both Garage kinds require.
func garageClusterRef() map[string]any { return map[string]any{"name": "garage"} }

// garageProps is clusterRef with the given pairs of property name and value.
func garageProps(pairs ...any) map[string]any {
	props := map[string]any{"clusterRef": garageClusterRef()}
	for i := 0; i < len(pairs); i += 2 {
		props[pairs[i].(string)] = pairs[i+1]
	}
	return props
}

// TestGarageBucketKind_Build: the properties are the GarageBucketSpec, and the
// object is named after the component, in the build namespace, with nothing
// the author did not write.
func TestGarageBucketKind_Build(t *testing.T) {
	objs, err := pvTransform("garage-bucket", &components.GarageBucketHandler{}, garageProps(
		"quotas", map[string]any{"maxSize": "10Gi", "maxObjects": 1000},
		"keyPermissions", []any{map[string]any{"keyRef": map[string]any{"name": "app"}, "read": true}},
	), nil)
	if err != nil {
		t.Fatalf("transform: %v", err)
	}
	if len(objs) != 1 {
		t.Fatalf("generated %d objects, want one", len(objs))
	}
	bucket, ok := objs[0].(*garagev1beta1.GarageBucket)
	if !ok {
		t.Fatalf("generated a %T, want the GarageBucket", objs[0])
	}
	if bucket.APIVersion != "garage.rajsingh.info/v1beta1" || bucket.Kind != "GarageBucket" {
		t.Errorf("type = %s %s", bucket.APIVersion, bucket.Kind)
	}
	if bucket.Name != "web" || bucket.Namespace == "" {
		t.Errorf("name = %q, namespace = %q", bucket.Name, bucket.Namespace)
	}
	spec := bucket.Spec
	if spec.ClusterRef.Name != "garage" || spec.Quotas == nil || spec.Quotas.MaxSize.String() != "10Gi" ||
		len(spec.KeyPermissions) != 1 || !spec.KeyPermissions[0].Read || spec.KeyPermissions[0].Write {
		t.Errorf("spec = %+v", spec)
	}
	if spec.DeletionPolicy != "" || spec.GlobalAlias != "" {
		t.Errorf("a default was written: deletionPolicy %q, globalAlias %q", spec.DeletionPolicy, spec.GlobalAlias)
	}
}

// TestGarageKinds_OperatorValidation: what the operator's own validation of a
// new object refuses is refused at build, and what it accepts is built. The
// validation reads the object's name and namespace, so it runs on the object.
func TestGarageKinds_OperatorValidation(t *testing.T) {
	bucket, key := &components.GarageBucketHandler{}, &components.GarageKeyHandler{}
	ref := map[string]any{"name": "app"}
	cases := map[string]struct {
		typ     string
		handler oam.ComponentHandler
		props   map[string]any
		refusal string // "" for an accepted document
	}{
		"bucket: an alias that is too short": {"garage-bucket", bucket, garageProps("globalAlias", "ab"),
			"globalAlias must contain between 3 and 63 characters"},
		"bucket: a permission that grants nothing": {"garage-bucket", bucket, garageProps("keyPermissions", []any{map[string]any{"keyRef": ref}}),
			"at least one permission"},
		"bucket: an exposure without a website": {"garage-bucket", bucket, garageProps("websiteExposure", map[string]any{"ingress": map[string]any{}}),
			"websiteExposure requires spec.website.enabled: true"},
		"bucket: a lifecycle rule with no action": {"garage-bucket", bucket, garageProps("lifecycle", map[string]any{"rules": []any{map[string]any{"id": "old"}}}),
			"at least one of expirationDays"},
		// The operator's API types no longer carry clusterRef.kubeConfigSecretRef
		// (v0.10.0), so the strict decode refuses it and names the field.
		"bucket: a kubeConfigSecretRef": {"garage-bucket", bucket, map[string]any{"clusterRef": map[string]any{"name": "garage", "kubeConfigSecretRef": map[string]any{"name": "remote", "key": "config"}}},
			`json: unknown field "kubeConfigSecretRef"`},
		"key: a kubeConfigSecretRef": {"garage-key", key, map[string]any{"clusterRef": map[string]any{"name": "garage", "kubeConfigSecretRef": map[string]any{"name": "remote", "key": "config"}}},
			`json: unknown field "kubeConfigSecretRef"`},
		"bucket: an ingress to a cluster of the build namespace, named": {"garage-bucket", bucket, map[string]any{
			"clusterRef":      map[string]any{"name": "garage", "namespace": "demo"},
			"website":         map[string]any{"enabled": true},
			"websiteExposure": map[string]any{"ingress": map[string]any{}},
		}, ""},
		"key: expiresAt beside neverExpires": {"garage-key", key, garageProps("expiresAt", "2030-01-01T00:00:00Z", "neverExpires", true),
			"expiresAt and neverExpires are mutually exclusive"},
		"key: two bucket references": {"garage-key", key, garageProps("bucketPermissions", []any{map[string]any{"bucketRef": ref, "globalAlias": "app-data", "read": true}}),
			"specify only one of bucketRef, bucketId, or globalAlias"},
		"key: half an imported key": {"garage-key", key, garageProps("importKey", map[string]any{"accessKeyId": "GK0123456789"}),
			"secretAccessKey is required"},
		"key: one data key twice": {"garage-key", key, garageProps("secretTemplate", map[string]any{"accessKeyIdKey": "k", "secretAccessKeyKey": "k"}),
			"both use Secret data key"},
		"key: a bucket permission": {"garage-key", key, garageProps("bucketPermissions", []any{map[string]any{"bucketRef": ref, "read": true, "write": true}}), ""},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := pvTransform(tc.typ, tc.handler, tc.props, nil)
			switch {
			case tc.refusal == "" && err != nil:
				t.Errorf("refused: %v", err)
			case tc.refusal != "" && (err == nil || !strings.Contains(err.Error(), tc.refusal)):
				t.Errorf("got %v, want a refusal holding %q", err, tc.refusal)
			}
		})
	}
}

// TestGarageKinds_RefusalShowsNoUnreadableValue: the operator's message quotes
// the value it refuses; a value that is not readable is not passed on.
func TestGarageKinds_RefusalShowsNoUnreadableValue(t *testing.T) {
	const value = "https://user:" + esSentinel + "@example.test/"
	_, err := pvTransform("garage-key", &components.GarageKeyHandler{},
		garageProps("secretTemplate", map[string]any{"labels": map[string]any{"team": value}}), nil)
	if err == nil || !strings.Contains(err.Error(), "secretTemplate.labels") {
		t.Fatalf("got %v, want the label refusal", err)
	}
	if strings.Contains(err.Error(), esSentinel) {
		t.Errorf("the refusal carries the value: %v", err)
	}
}

// TestGarageKinds_RefusalShowsNoSecretValue: a value that is a secret by the
// field it sits in is not passed on, however readable it is and wherever else
// the document repeats it.
func TestGarageKinds_RefusalShowsNoSecretValue(t *testing.T) {
	// Readable, and long enough for the operator to take it as a secret key.
	const secret = esSentinel
	_, err := pvTransform("garage-key", &components.GarageKeyHandler{}, garageProps(
		"importKey", map[string]any{"accessKeyId": "GK0123456789", "secretAccessKey": secret},
		"secretTemplate", map[string]any{"accessKeyIdKey": secret, "secretAccessKeyKey": secret},
	), nil)
	if err == nil || !strings.Contains(err.Error(), "both use Secret data key") {
		t.Fatalf("got %v, want the data key refusal", err)
	}
	if strings.Contains(err.Error(), secret) {
		t.Errorf("the refusal carries the secret access key: %v", err)
	}
}

// TestGarageKinds_RefusalShowsNoPartOfALongerSecret: where one secret holds
// another, nothing of the longer one is passed on.
func TestGarageKinds_RefusalShowsNoPartOfALongerSecret(t *testing.T) {
	const longer = "head-" + esSentinel + "-tail"
	_, err := pvTransform("garage-key", &components.GarageKeyHandler{}, garageProps(
		"importKey", map[string]any{"accessKeyId": "GK0123456789", "secretAccessKey": esSentinel},
		"secretTemplate", map[string]any{
			"accessKeyIdKey": longer, "secretAccessKeyKey": longer,
			"additionalData": map[string]any{"token": longer},
		},
	), nil)
	if err == nil || !strings.Contains(err.Error(), "both use Secret data key") {
		t.Fatalf("got %v, want the data key refusal", err)
	}
	for _, part := range []string{esSentinel, "head-", "-tail"} {
		if strings.Contains(err.Error(), part) {
			t.Errorf("the refusal carries %q of a secret: %v", part, err)
		}
	}
}

// TestGarageKeyKind_ExplicitSecret: an imported secret access key and the
// additional data of the Secret are values written into the object, refused
// under a policy that forbids explicit secrets, without the value. A secretRef
// holds no secret.
func TestGarageKeyKind_ExplicitSecret(t *testing.T) {
	imported := map[string]any{"accessKeyId": "GK0123456789", "secretAccessKey": esSentinel}
	for name, tc := range map[string]struct {
		props   map[string]any
		refused string // the field named under the forbidding policy
	}{
		"an inline imported key":  {garageProps("importKey", imported), "importKey.secretAccessKey"},
		"additional data":         {garageProps("secretTemplate", map[string]any{"additionalData": map[string]any{"token": esSentinel}}), "secretTemplate.additionalData"},
		"an empty additional one": {garageProps("secretTemplate", map[string]any{"additionalData": map[string]any{"token": ""}}), ""},
		"an imported reference":   {garageProps("importKey", map[string]any{"secretRef": map[string]any{"name": "old-key"}}), ""},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := pvTransform("garage-key", &components.GarageKeyHandler{}, tc.props, nil); err != nil {
				t.Fatalf("with no policy: %v", err)
			}
			_, err := pvTransform("garage-key", &components.GarageKeyHandler{}, tc.props, esForbidding())
			if tc.refused == "" {
				if err != nil {
					t.Fatalf("under the forbidding policy: %v", err)
				}
				return
			}
			htWantViolation(t, err, `component "web": `+tc.refused+": ")
			if strings.Contains(err.Error(), esSentinel) {
				t.Errorf("the refusal carries the value: %v", err)
			}
		})
	}
}

// TestGarageKeyKind_UnknownKeyInBucketRef: BucketRef decodes itself, so the
// strict decode alone would drop a misspelt key inside it.
func TestGarageKeyKind_UnknownKeyInBucketRef(t *testing.T) {
	_, err := pvTransform("garage-key", &components.GarageKeyHandler{}, garageProps("bucketPermissions", []any{
		map[string]any{"bucketRef": map[string]any{"name": "app", "namepsace": "other"}, "read": true},
	}), nil)
	if err == nil || !strings.Contains(err.Error(), "bucketPermissions[0].bucketRef.namepsace") {
		t.Fatalf("got %v, want the unknown key by its path", err)
	}
}

// TestGarageKeyKind_ExpiryFractionFromGo: a Go caller's value reaches the
// decode through its JSON form, so the fraction is read there too.
func TestGarageKeyKind_ExpiryFractionFromGo(t *testing.T) {
	const text = "2030-01-01T00:00:00.9Z"
	pointed := text
	for name, value := range map[string]any{
		"raw JSON":         json.RawMessage(`"` + text + `"`),
		"a string pointer": &pointed,
	} {
		t.Run(name, func(t *testing.T) {
			_, err := (&components.GarageKeyHandler{}).ToApplicationConfig(
				&oam.Component{Name: "web", Type: "garage-key", Properties: garageProps("expiresAt", value)}, "demo")
			if err == nil || !strings.Contains(err.Error(), "expiresAt: a fraction") {
				t.Errorf("got %v, want the fraction refusal", err)
			}
		})
	}
}

// TestGarageKeyKind_MadeSecret: the key declares the Secret the operator
// writes, by secretTemplate.name or else the object's own name.
func TestGarageKeyKind_MadeSecret(t *testing.T) {
	for name, tc := range map[string]struct {
		props map[string]any
		want  string
	}{
		"the object's name": {garageProps(), "web"},
		"the template's":    {garageProps("secretTemplate", map[string]any{"name": "app-s3"}), "app-s3"},
	} {
		t.Run(name, func(t *testing.T) {
			cfg, err := (&components.GarageKeyHandler{}).ToApplicationConfig(&oam.Component{Name: "web", Type: "garage-key", Properties: tc.props}, "default")
			if err != nil {
				t.Fatal(err)
			}
			made, ok := cfg.(interface {
				MadeObject(string) (string, string, bool)
			})
			if !ok {
				t.Fatalf("%T declares no made object", cfg)
			}
			if kind, secret, ok := made.MadeObject("web"); !ok || kind != "Secret" || secret != tc.want {
				t.Errorf("made = %q %q %v, want Secret %q", kind, secret, ok, tc.want)
			}
		})
	}
}

// TestGarageKeyKind_COSIMarks: with the marks the operator's COSI driver puts
// on a key it manages, the operator writes no Secret, while the component
// declares one as made. The two shapes that stop the Secret are refused, and a
// mark that stops nothing is written as authored.
func TestGarageKeyKind_COSIMarks(t *testing.T) {
	const prefix = "garage.rajsingh.info/"
	marked := map[string]any{prefix + "cosi-managed": "true"}
	for name, tc := range map[string]struct {
		props   map[string]any
		refused string
	}{
		"a pending provisioning": {garageProps("annotations", map[string]any{prefix + "cosi-provisioning-state": "pending"}), "cosi-provisioning-state"},
		"a reserved shadow": {garageProps("labels", marked,
			"annotations", map[string]any{prefix + "cosi-reservation-owner": "claim"}), "cosi-managed"},
		"a bound shadow": {garageProps("labels", marked,
			"annotations", map[string]any{prefix + "cosi-account-id": "GK0123"}), "cosi-account-id"},
		// The operator takes the account id only beside a status it wrote
		// itself, which a new key has none of.
		"an account id alone": {garageProps("annotations", map[string]any{prefix + "cosi-account-id": "GK0123"}), "cosi-account-id"},
		"the label alone":     {garageProps("labels", marked), ""},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := pvTransform("garage-key", &components.GarageKeyHandler{}, tc.props, nil)
			switch {
			case tc.refused == "" && err != nil:
				t.Errorf("refused: %v", err)
			case tc.refused != "" && (err == nil || !strings.Contains(err.Error(), tc.refused)):
				t.Errorf("got %v, want a refusal naming %s", err, tc.refused)
			}
		})
	}
}

// TestGarageKinds_NoLostValue: an authored value the object would not carry,
// and for which the API would put a default or nothing, is refused.
func TestGarageKinds_NoLostValue(t *testing.T) {
	for name, tc := range map[string]struct {
		typ     string
		handler oam.ComponentHandler
		props   map[string]any
		path    string
	}{
		"an empty deletionPolicy": {"garage-bucket", &components.GarageBucketHandler{}, garageProps("deletionPolicy", ""), "deletionPolicy"},
		// The operator's webhook fills the object's name into each of these.
		"an empty globalAlias":         {"garage-bucket", &components.GarageBucketHandler{}, garageProps("globalAlias", ""), "globalAlias"},
		"an empty key name":            {"garage-key", &components.GarageKeyHandler{}, garageProps("name", ""), "name"},
		"an empty Secret name":         {"garage-key", &components.GarageKeyHandler{}, garageProps("secretTemplate", map[string]any{"name": ""}), "secretTemplate.name"},
		"a fraction of an expiry":      {"garage-key", &components.GarageKeyHandler{}, garageProps("expiresAt", "2030-01-01T00:00:00.9Z"), "expiresAt"},
		"a fraction past a nanosecond": {"garage-key", &components.GarageKeyHandler{}, garageProps("expiresAt", "2030-01-01T00:00:00.0000000001Z"), "expiresAt"},
		"an empty indexDocument":       {"garage-bucket", &components.GarageBucketHandler{}, garageProps("website", map[string]any{"enabled": true, "indexDocument": ""}), "website.indexDocument"},
		"an empty data key":            {"garage-key", &components.GarageKeyHandler{}, garageProps("secretTemplate", map[string]any{"accessKeyIdKey": ""}), "secretTemplate.accessKeyIdKey"},
		"a zero expiry":                {"garage-key", &components.GarageKeyHandler{}, garageProps("expiresAt", "0001-01-01T00:00:00Z"), "expiresAt"},
		"a zero expiration date": {"garage-bucket", &components.GarageBucketHandler{}, garageProps("lifecycle", map[string]any{"rules": []any{
			map[string]any{"id": "old", "expirationDate": "0001-01-01T00:00:00Z"},
		}}), "lifecycle.rules[0].expirationDate"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := pvTransform(tc.typ, tc.handler, tc.props, nil)
			if err == nil || !strings.Contains(err.Error(), tc.path+": ") {
				t.Errorf("got %v, want a refusal at %s", err, tc.path)
			}
		})
	}
}
