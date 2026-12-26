package traits

import "testing"

// A property the Cluster Profile's classes can fill must NOT be marked user-required in
// a handler's PropertySchema: unwritten, it takes the default class. Marking it required
// makes a consumer's schema preflight reject every valid use of the trait (regression
// guard for a bug shipped in v0.1.0-alpha.9 on a filled `expose` property).
func TestClassFilledFieldsNotUserRequired(t *testing.T) {
	// Unwritten takes the profile's default class.
	if (&ExposeRule{}).PropertySchema()["class"].Required {
		t.Error("expose: class must not be user-required")
	}

	certSchema := (&CertificateHandler{}).PropertySchema()
	// Unwritten takes the profile's default class.
	if certSchema["class"].Required {
		t.Error("certificate: class must not be user-required")
	}
	// Genuinely user-facing fields stay required.
	for _, k := range []string{"name", "dnsNames"} {
		if !certSchema[k].Required {
			t.Errorf("certificate: %s is user-facing and must stay required", k)
		}
	}
}
