package traits

import "testing"

// Capability-injected fields must NOT be marked user-required in a handler's
// PropertySchema: they are supplied by capability rendering (CapabilityRequired),
// not by the OAM author, and are validated in ValidateAndApplyDefaults. Marking
// them required makes a consumer's schema preflight reject every valid use of the
// trait (regression guard for a bug shipped in v0.1.0-alpha.9 on
// expose.controllerType).
func TestCapabilityInjectedFieldsNotUserRequired(t *testing.T) {
	exposeSchema := (&ExposeRule{}).PropertySchema()
	if exposeSchema["controllerType"].Required {
		t.Error("expose: controllerType is capability-injected and must not be user-required")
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
