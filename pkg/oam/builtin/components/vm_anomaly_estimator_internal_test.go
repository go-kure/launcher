package components

import (
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
)

// Tests of the vm-anomaly and vm-estimator kinds against what the operator
// fills where a document leaves it unset (go-kure/launcher#1883) and the
// credentials a literal environment value can carry (go-kure/launcher#1877).

// TestVMAnomaly_DefaultsHeldToMaxima: under a cpu maximum a VMAnomaly that
// names neither a cpu request nor a cpu limit is refused unless
// useDefaultResources is false, and an unset replicaCount runs one pod
// (operator v0.76.0 build/defaults.go addVMAnomalyDefaults).
func TestVMAnomaly_DefaultsHeldToMaxima(t *testing.T) {
	h := &VMAnomalyHandler{}
	cpu := &vmMaximaPolicy{maxCPU: "100m"}
	zero, one := int32(0), int32(1)
	vmWantRefusal(t, "no resources", vmApply(t, h, "vm-anomaly", vmAnomalyRequired(), cpu), oam.RefusalResourceMaximum, "resources: cpu unset")
	vmWantRefusal(t, "unset replicaCount under a maximum of 0",
		vmApply(t, h, "vm-anomaly", with(vmAnomalyRequired(), map[string]any{"useDefaultResources": false}), &vmMaximaPolicy{maxReplicas: &zero}),
		oam.RefusalReplicaMaximum, "replicaCount: replicas 1 exceeds enforced maximum 0")
	for name, props := range map[string]map[string]any{
		"useDefaultResources false": with(vmAnomalyRequired(), map[string]any{"useDefaultResources": false}),
		"a cpu limit written":       with(vmAnomalyRequired(), map[string]any{"resources": map[string]any{"limits": map[string]any{"cpu": "50m"}}}),
	} {
		if err := vmApply(t, h, "vm-anomaly", props, cpu); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	if err := vmApply(t, h, "vm-anomaly", with(vmAnomalyRequired(), map[string]any{"useDefaultResources": false}), &vmMaximaPolicy{maxReplicas: &one}); err != nil {
		t.Errorf("an unset replicaCount under a maximum of 1: %v", err)
	}
}

// TestVMEstimator_DefaultsHeldToMaxima: the storage section the operator
// creates where the spec leaves it out takes its default resources and one pod
// (operator v0.76.0 build/defaults.go addVMEstimatorDefaults), and its config
// reloader takes the section's useDefaultResources and its own block.
func TestVMEstimator_DefaultsHeldToMaxima(t *testing.T) {
	h := &VMEstimatorHandler{}
	cpu := &vmMaximaPolicy{maxCPU: "100m"}
	zero, one := int32(0), int32(1)
	named := map[string]any{"resources": map[string]any{"limits": map[string]any{"cpu": "50m"}}}
	vmWantRefusal(t, "storage left out", vmApply(t, h, "vm-estimator", map[string]any{}, cpu), oam.RefusalResourceMaximum, "storage.resources: cpu unset")
	vmWantRefusal(t, "storage reloader with no block of its own", vmApply(t, h, "vm-estimator", map[string]any{"storage": named}, cpu),
		oam.RefusalResourceMaximum, "storage.configReloaderResources: cpu unset")
	vmWantRefusal(t, "select with no resources",
		vmApply(t, h, "vm-estimator", map[string]any{"storage": map[string]any{"useDefaultResources": false}, "select": map[string]any{}}, cpu),
		oam.RefusalResourceMaximum, "select.resources: cpu unset")
	// Storage left out wholly: the one pod the operator runs of it is held, and a
	// maximum of 1 admits it.
	vmWantRefusal(t, "storage left out, under a replica maximum of 0",
		vmApply(t, h, "vm-estimator", map[string]any{}, &vmMaximaPolicy{maxReplicas: &zero}),
		oam.RefusalReplicaMaximum, "storage.replicaCount: replicas 1 exceeds enforced maximum 0")
	if err := vmApply(t, h, "vm-estimator", map[string]any{}, &vmMaximaPolicy{maxReplicas: &one}); err != nil {
		t.Errorf("storage left out, under a replica maximum of 1: %v", err)
	}
	vmWantRefusal(t, "select unset replicaCount",
		vmApply(t, h, "vm-estimator", map[string]any{"storage": map[string]any{"useDefaultResources": false, "replicaCount": 0}, "select": map[string]any{"useDefaultResources": false}}, &vmMaximaPolicy{maxReplicas: &zero}),
		oam.RefusalReplicaMaximum, "select.replicaCount: replicas 1 exceeds enforced maximum 0")
	for name, props := range map[string]map[string]any{
		"useDefaultResources false": {"storage": map[string]any{"useDefaultResources": false}},
		"both blocks written":       {"storage": with(map[string]any{"configReloaderResources": map[string]any{"limits": map[string]any{"cpu": "10m"}}}, named)},
	} {
		if err := vmApply(t, h, "vm-estimator", props, cpu); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// TestVMV1Instances_EnvironmentURLs (go-kure/launcher#1877): a URL with a
// password in a literal environment value is refused where the policy forbids
// explicit secrets, in a VMAnomaly and in each section of a VMEstimator, without
// quoting it.
func TestVMV1Instances_EnvironmentURLs(t *testing.T) {
	const proxy = "https://user:" + vmSecretProbe + "@proxy.example:3128"
	env := []any{map[string]any{"name": "HTTPS_PROXY", "value": proxy}}
	forbid, allow := &vmTestPolicy{forbidSecrets: true}, &vmTestPolicy{}
	for _, tc := range []struct {
		name  string
		h     oam.ComponentHandler
		typ   string
		props map[string]any
		want  string
	}{
		{"vm-anomaly", &VMAnomalyHandler{}, "vm-anomaly", with(vmAnomalyRequired(), map[string]any{"extraEnvs": env}), "extraEnvs[0]: value"},
		{"vm-estimator storage", &VMEstimatorHandler{}, "vm-estimator", map[string]any{"storage": map[string]any{"extraEnvs": env}}, "storage.extraEnvs[0]: value"},
		{"vm-estimator select", &VMEstimatorHandler{}, "vm-estimator", map[string]any{"select": map[string]any{"extraEnvs": env}}, "select.extraEnvs[0]: value"},
	} {
		err := vmApply(t, tc.h, tc.typ, tc.props, forbid)
		if err == nil || !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), "explicit secrets") || strings.Contains(err.Error(), vmSecretProbe) {
			t.Errorf("%s: err = %v, want an explicit-secret refusal naming %q that does not quote the password", tc.name, err, tc.want)
		}
		if err := vmApply(t, tc.h, tc.typ, tc.props, allow); err != nil {
			t.Errorf("%s, secrets allowed: %v", tc.name, err)
		}
	}
}
