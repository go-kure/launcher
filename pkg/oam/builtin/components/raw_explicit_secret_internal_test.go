package components

import (
	"testing"

	esv1 "github.com/external-secrets/external-secrets/apis/externalsecrets/v1"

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
