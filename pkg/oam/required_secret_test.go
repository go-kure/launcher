package oam

import "testing"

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
