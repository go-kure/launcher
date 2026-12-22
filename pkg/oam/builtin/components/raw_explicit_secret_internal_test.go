package components

import (
	"math"
	"strings"
	"testing"

	esv1 "github.com/external-secrets/external-secrets/apis/externalsecrets/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam"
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

// unregisteredObject is a typed object whose Go type kure's scheme does not
// register.
type unregisteredObject struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`
	Spec              map[string]string `json:"spec,omitempty"`
}

func (o *unregisteredObject) DeepCopyObject() runtime.Object {
	c := *o
	return &c
}

// TestEnforceTypedExplicitSecret_UnregisteredTypedObjectWithoutTypeMeta: a
// typed object with no TypeMeta whose Go type kure's scheme does not register
// cannot be told to have a row or not, so under a policy that forbids explicit
// secrets it is refused as unreadable, not passed.
func TestEnforceTypedExplicitSecret_UnregisteredTypedObjectWithoutTypeMeta(t *testing.T) {
	key := "s3cr3t"
	object := &unregisteredObject{Spec: map[string]string{"password": key}}
	object.SetName("thing")
	object.SetNamespace("demo")

	err := enforceTypedExplicitSecret(object, &rawForbidding{})
	var refusal *oam.PolicyRefusal
	if !errors.As(err, &refusal) || refusal.Class != oam.RefusalUnreadableObject {
		t.Fatalf("an unregistered typed object with no TypeMeta: err %v, want an unreadable-object refusal", err)
	}
	if strings.Contains(err.Error(), key) {
		t.Errorf("the refusal carries the value: %v", err)
	}
}

// TestRawCheck_EnforceErrorThatIsNoRefusal: a row's check fails closed. An error
// from the kind's enforce that is no policy refusal is refused as unreadable,
// with no word of the error, which can quote a value; a refusal of a class the
// raw check leaves to the typed component is dropped; nil passes.
func TestRawCheck_EnforceErrorThatIsNoRefusal(t *testing.T) {
	const value = "s3cr3t"
	spec := map[string]any{}
	for name, tc := range map[string]struct {
		err       error
		wantClass oam.RefusalClass
	}{
		"an error that is no refusal":        {err: errors.Errorf("internal: cannot read %s", value), wantClass: oam.RefusalUnreadableObject},
		"a wrapped error that is no refusal": {err: errors.Wrap(errors.Errorf("cannot read %s", value), "provider"), wantClass: oam.RefusalUnreadableObject},
		"a refusal of another class":         {err: oam.NewPolicyRefusal(oam.RefusalPrivileged, "privileged")},
		"no error":                           {},
	} {
		row := rawCheck("secretstore", "SecretStore", &secretStoreKind.policyFreeKind, func(*esv1.SecretStoreSpec, oam.EnvironmentPolicy) error { return tc.err })
		err := row.check(spec, &rawForbidding{})
		if tc.wantClass == "" {
			if err != nil {
				t.Errorf("%s: %v, want nil", name, err)
			}
			continue
		}
		var refusal *oam.PolicyRefusal
		if !errors.As(err, &refusal) || refusal.Class != tc.wantClass {
			t.Errorf("%s: err %v, want a %s refusal", name, err, tc.wantClass)
			continue
		}
		if strings.Contains(err.Error(), value) || strings.Contains(err.Error(), "internal") {
			t.Errorf("%s: the refusal carries the error's text: %v", name, err)
		}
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
