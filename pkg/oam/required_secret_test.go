package oam

import (
	"slices"
	"testing"
)

// A second declaration of a secret adds its component to the readers and nothing
// else, and a component is listed once, however often its trait is applied.
func TestTrait_AddRequiredSecretCollectsReaders(t *testing.T) {
	var secrets []RequiredSecret
	of := func(component string) Trait {
		return Trait{requiredSecrets: &secrets, selectors: selectorScope{component: component}}
	}
	of("worker").AddRequiredSecret(RequiredSecret{Name: "db", SecretName: "first"})
	of("api").AddRequiredSecret(RequiredSecret{Name: "db", SecretName: "second"})
	of("worker").AddRequiredSecret(RequiredSecret{Name: "db"})

	if len(secrets) != 1 || secrets[0].SecretName != "first" {
		t.Fatalf("secrets = %+v, want the first declaration alone", secrets)
	}
	if want := []string{"api", "worker"}; !slices.Equal(secrets[0].ReadBy, want) {
		t.Errorf("read by %q, want %q", secrets[0].ReadBy, want)
	}
}

// A handler that keeps a declaration and reports it again shares no key list
// with what it reported before.
func TestTrait_AddRequiredSecretCopiesKeys(t *testing.T) {
	var first, second []RequiredSecret
	declared := RequiredSecret{Name: "db", Keys: []RequiredSecretKey{{Key: "password"}}}

	Trait{requiredSecrets: &first}.AddRequiredSecret(declared)
	Trait{requiredSecrets: &second}.AddRequiredSecret(declared)
	first[0].Keys[0].Key = "changed"

	if got := second[0].Keys[0].Key; got != "password" {
		t.Errorf("second result's key = %q after the first was edited, want password", got)
	}
}
