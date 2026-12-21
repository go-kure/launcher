package kurel

import (
	"errors"
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
)

// assertNoSentinel fails when err is nil or carries the sensitive value.
func assertNoSentinel(t *testing.T, err error) {
	t.Helper()
	if err == nil {
		t.Fatal("got no error")
	}
	if strings.Contains(err.Error(), secretSentinel) {
		t.Errorf("the error carries the sensitive value: %v", err)
	}
}

// assertViolation fails unless err is a policy violation naming component.
func assertViolation(t *testing.T, err error, component string) {
	t.Helper()
	var v *oam.ViolationError
	if !errors.As(err, &v) {
		t.Fatalf("error is %T, want it to wrap *oam.ViolationError: %v", err, err)
	}
	if v.Component != component {
		t.Errorf("violation names component %q, want %q", v.Component, component)
	}
	if !strings.Contains(err.Error(), "the environment policy forbids explicit secrets") {
		t.Errorf("error %q is not the explicit-secret refusal", err)
	}
}

// generateSecretApp transforms one component under policy and fluxNS and
// generates every application once.
func generateSecretApp(fluxNS string, policy oam.Policy, comp oam.Component) ([]oam.GeneratedApplication, error) {
	app := &oam.Application{
		APIVersion: oam.SupportedAPIVersion,
		Kind:       "Application",
		Metadata:   oam.Metadata{Name: "app", Namespace: "default"},
		Spec:       oam.ApplicationSpec{Components: []oam.Component{comp}},
	}
	cluster, _, err := NewBuiltinTransformer().TransformWithPolicy(app, oam.TransformContext{FluxNamespace: fluxNS, Domain: kurelDomain, Policy: policy})
	if err != nil {
		return nil, err
	}
	return oam.GenerateApplications(cluster)
}

// helmSecretComponent is a helm component referencing an existing
// HelmRepository, with plain values, a sensitive value and one authored
// valuesFrom entry; mutate adjusts its properties.
func helmSecretComponent(password string, mutate func(props map[string]any)) oam.Component {
	props := map[string]any{
		"chart":        "podinfo",
		"source":       map[string]any{"kind": "HelmRepository", "name": "podinfo"},
		"values":       map[string]any{"replicaCount": 2, "auth": map[string]any{"user": "admin"}},
		"secretValues": map[string]any{"auth": map[string]any{"password": password}},
		"valuesFrom":   []any{map[string]any{"kind": "Secret", "name": "creds"}},
	}
	if mutate != nil {
		mutate(props)
	}
	return oam.Component{Name: "podinfo", Type: "helm", Properties: props}
}

// noExplicitSecrets is NoopPolicy forbidding explicit secrets.
type noExplicitSecrets struct{ *oam.NoopPolicy }

func (noExplicitSecrets) AllowExplicitSecrets() bool { return false }

// secretSentinel is the sensitive value the tests look for.
const secretSentinel = "s3cr3t-sentinel-value"
