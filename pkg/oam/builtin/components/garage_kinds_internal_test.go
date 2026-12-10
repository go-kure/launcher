package components

import (
	"context"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"

	garagev1beta1 "github.com/rajsinghtech/garage-operator/api/v1beta1"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// garageModulePath and garageCRDs locate the CRDs the Garage operator's module
// ships.
const (
	garageModulePath = "github.com/rajsinghtech/garage-operator"
	garageCRDs       = "config/crd/bases/garage.rajsingh.info_"
)

// garageGrantDefaults are the three permission flags of a grant at prefix,
// which the type writes and the CRD defaults to false.
func garageGrantDefaults(prefix string) map[string]string {
	const reason = "the type writes false where it is not authored, which is the CRD's own default"
	return map[string]string{prefix + "owner": reason, prefix + "read": reason, prefix + "write": reason}
}

// garageKeyWrittenDefaults are the flags of a GarageKeySpec the type writes and
// the CRD defaults to false.
func garageKeyWrittenDefaults() map[string]string {
	out := garageGrantDefaults("allBuckets.")
	maps.Copy(out, garageGrantDefaults("bucketPermissions[]."))
	out["permissions.createBucket"] = out["allBuckets.read"]
	return out
}

// TestGarageKinds_NoDefaultIsLost: a string the CRD defaults to another value
// than "" is left out of the object when authored "", so each is in its kind's
// defaulted-zero list, and nothing else is. A string pointer carries "".
func TestGarageKinds_NoDefaultIsLost(t *testing.T) {
	for _, kind := range []struct {
		component string
		typ       reflect.Type
		defaulted defaultedZeroFields
	}{
		{"garage-bucket", reflect.TypeFor[garagev1beta1.GarageBucketSpec](), garageBucketDefaultedZeros},
		{"garage-key", reflect.TypeFor[garagev1beta1.GarageKeySpec](), garageKeyDefaultedZeros},
	} {
		fields := ciliumBGPTypeFields(kind.typ)
		root := generatedKindCRDOf(t, kind.component).Spec.Versions
		i := slices.IndexFunc(root, func(v apiextensionsv1.CustomResourceDefinitionVersion) bool { return v.Name == "v1beta1" })
		if i < 0 {
			t.Fatalf("%s: the CRD serves no v1beta1", kind.component)
		}
		derived := map[string]string{}
		walkCiliumBGPSchema(root[i].Schema.OpenAPIV3Schema.Properties["spec"], "", func(path string, s apiextensionsv1.JSONSchemaProps) {
			if s.Default == nil {
				return
			}
			raw := strings.TrimSpace(string(s.Default.Raw))
			f, ok := fields[path]
			if ok && f.field.Type.Kind() == reflect.String && raw != `""` {
				derived[path] = raw
			}
		})
		if len(derived) == 0 {
			t.Errorf("%s: no defaulted string was read from the CRD", kind.component)
		}
		for _, path := range garageWebhookNamed(t, kind.component) {
			derived[path] = garageObjectName
		}
		if !maps.Equal(derived, kind.defaulted.fields) {
			t.Errorf("%s: the CRD and the webhook default %v\nthe kind's defaulted-zero list holds %v", kind.component, derived, kind.defaulted.fields)
		}
	}
}

// garageWebhookNamed are the strings the operator's own defaulter fills with
// the object's name where they are empty.
func garageWebhookNamed(t *testing.T, component string) []string {
	t.Helper()
	const name = "named-object"
	filled := map[string]string{}
	switch component {
	case "garage-bucket":
		bucket := &garagev1beta1.GarageBucket{ObjectMeta: metav1.ObjectMeta{Name: name}}
		if err := (&garagev1beta1.GarageBucketDefaulter{}).Default(context.Background(), bucket); err != nil {
			t.Fatal(err)
		}
		filled["globalAlias"] = bucket.Spec.GlobalAlias
	case "garage-key":
		key := &garagev1beta1.GarageKey{ObjectMeta: metav1.ObjectMeta{Name: name}}
		key.Spec.SecretTemplate = &garagev1beta1.SecretTemplate{}
		if err := (&garagev1beta1.GarageKeyDefaulter{}).Default(context.Background(), key); err != nil {
			t.Fatal(err)
		}
		filled["name"], filled["secretTemplate.name"] = key.Spec.Name, key.Spec.SecretTemplate.Name
	}
	var paths []string
	for _, path := range slices.Sorted(maps.Keys(filled)) {
		if filled[path] != name {
			t.Errorf("%s: the operator's defaulter no longer fills %s with the object's name", component, path)
			continue
		}
		paths = append(paths, path)
	}
	if len(paths) == 0 {
		t.Errorf("%s: no field the defaulter fills was read", component)
	}
	return paths
}
