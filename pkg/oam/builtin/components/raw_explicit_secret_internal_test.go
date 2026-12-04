package components

import (
	"math"
	"strings"
	"testing"

	esv1 "github.com/external-secrets/external-secrets/apis/externalsecrets/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam"
	vmv1beta1 "github.com/go-kure/launcher/pkg/oam/internal/vmapi/v1beta1"
)

// rawForbidding is a policy that forbids explicit secrets and limits nothing
// else.
type rawForbidding struct{ oam.NoopPolicy }

func (*rawForbidding) AllowExplicitSecrets() bool { return false }

// TestEnforceTypedExplicitSecret_TypedObjectWithoutTypeMeta: a typed object that
// states no group, version and kind is read as the kind kure's scheme registers
// its Go type as, so a credential in it is refused and does not pass for want of
// a row. With no credential it passes.
func TestEnforceTypedExplicitSecret_TypedObjectWithoutTypeMeta(t *testing.T) {
	store := func(data []esv1.FakeProviderData) *esv1.SecretStore {
		s := &esv1.SecretStore{Spec: esv1.SecretStoreSpec{Provider: &esv1.SecretStoreProvider{Fake: &esv1.FakeProvider{Data: data}}}}
		s.SetName("thing")
		s.SetNamespace("demo")
		return s
	}

	err := enforceTypedExplicitSecret(store([]esv1.FakeProviderData{{Key: "prod/app", Value: "s3cr3t"}}), &rawForbidding{})
	var refusal *oam.PolicyRefusal
	if !errors.As(err, &refusal) || refusal.Class != oam.RefusalExplicitSecret {
		t.Fatalf("a SecretStore with no TypeMeta holding fake data: err %v, want an explicit-secret refusal", err)
	}

	if err := enforceTypedExplicitSecret(store(nil), &rawForbidding{}); err != nil {
		t.Errorf("a SecretStore with no TypeMeta and no credential: %v, want nil", err)
	}
}

// TestEnforceTypedExplicitSecret_UnregisteredTypedObjectWithoutTypeMeta: a
// typed object with no TypeMeta whose Go type kure's scheme does not register
// (launcher's own VMSingle) cannot be told to have a row or not, so under a
// policy that forbids explicit secrets it is refused as unreadable, not passed.
func TestEnforceTypedExplicitSecret_UnregisteredTypedObjectWithoutTypeMeta(t *testing.T) {
	key := "s3cr3t"
	single := &vmv1beta1.VMSingle{Spec: vmv1beta1.VMSingleSpec{License: &vmv1beta1.License{Key: &key}}}
	single.SetName("thing")
	single.SetNamespace("demo")

	err := enforceTypedExplicitSecret(single, &rawForbidding{})
	var refusal *oam.PolicyRefusal
	if !errors.As(err, &refusal) || refusal.Class != oam.RefusalUnreadableObject {
		t.Fatalf("a VMSingle with no TypeMeta holding a license key: err %v, want an unreadable-object refusal", err)
	}
	if strings.Contains(err.Error(), key) {
		t.Errorf("the refusal carries the value: %v", err)
	}
}

// TestEnforceTypedExplicitSecret_SpecJSONForm: the spec is read in its JSON form
// without loss: an integer at the top of int64's range stays that integer, so a
// valid Prometheus is not refused for want of precision, and a spec that is a
// nil map reads as an empty one, as a missing spec does.
func TestEnforceTypedExplicitSecret_SpecJSONForm(t *testing.T) {
	object := func(spec any) *unstructured.Unstructured {
		u := &unstructured.Unstructured{Object: map[string]any{
			"apiVersion": "monitoring.coreos.com/v1", "kind": "Prometheus",
			"metadata": map[string]any{"name": "thing", "namespace": "demo"},
			"spec":     spec,
		}}
		return u
	}
	for name, spec := range map[string]any{
		"int64 maximum": map[string]any{"enforcedSampleLimit": int64(math.MaxInt64)},
		"nil map":       map[string]any(nil),
	} {
		if err := enforceTypedExplicitSecret(object(spec), &rawForbidding{}); err != nil {
			t.Errorf("%s: %v, want nil", name, err)
		}
	}
}
