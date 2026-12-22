package components

import (
	"errors"
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
)

// Tests of what the VictoriaMetrics operator fills where a document leaves it
// unset, held to the policy's maxima (go-kure/launcher#1883): its default
// resources, which its own configuration chooses, and the one pod an unset
// replica count runs.

// vmMaximaPolicy bounds cpu, memory and the replica count only.
type vmMaximaPolicy struct {
	oam.NoopPolicy
	maxCPU, maxMemory string
	maxReplicas       *int32
}

func (p *vmMaximaPolicy) MaxCPU() string             { return p.maxCPU }
func (p *vmMaximaPolicy) MaxMemory() string          { return p.maxMemory }
func (p *vmMaximaPolicy) MaxReplicas() *int32        { return p.maxReplicas }
func (p *vmMaximaPolicy) AllowHostPathVolumes() bool { return true }

// vmWantRefusal fails unless err is a resource- or replica-maximum refusal
// whose text holds want.
func vmWantRefusal(t *testing.T, name string, err error, class oam.RefusalClass, want string) {
	t.Helper()
	var refusal *oam.PolicyRefusal
	if err == nil || !errors.As(err, &refusal) || refusal.Class != class || !strings.Contains(err.Error(), want) {
		t.Errorf("%s: err = %v, want a %s refusal naming %q", name, err, class, want)
	}
}

// TestVMSingle_DefaultResourcesUnderMaximum: under a cpu (memory) maximum, a
// section that writes neither the request nor the limit of cpu (memory) is
// refused where useDefaultResources is not false, since the operator then sets
// its own default request and limit, which its configuration chooses. The issue's
// example comes first.
func TestVMSingle_DefaultResourcesUnderMaximum(t *testing.T) {
	h := &VMSingleHandler{}
	cpu := &vmMaximaPolicy{maxCPU: "100m"}
	memory := &vmMaximaPolicy{maxMemory: "64Mi"}
	for _, tc := range []struct {
		name  string
		props map[string]any
		p     oam.EnvironmentPolicy
		want  string
	}{
		{"useDefaultResources true, no resources", map[string]any{"useDefaultResources": true}, cpu, "resources: cpu unset"},
		{"useDefaultResources unset, no resources", map[string]any{}, cpu, "resources: cpu unset"},
		{"only a memory request, under a cpu maximum", map[string]any{"resources": map[string]any{"requests": map[string]any{"memory": "32Mi"}}}, cpu, "resources: cpu unset"},
		{"only a cpu limit, under a memory maximum", map[string]any{"resources": map[string]any{"limits": map[string]any{"cpu": "50m"}}}, memory, "resources: memory unset"},
		{"a started reloader with no resources of its own",
			map[string]any{"ingestOnlyMode": false, "resources": map[string]any{"requests": map[string]any{"cpu": "50m"}}}, cpu,
			"configReloaderResources: cpu unset"},
		{"a backup with no resources of its own",
			map[string]any{"resources": map[string]any{"limits": map[string]any{"memory": "32Mi"}}, "vmBackup": map[string]any{"destination": "s3://bucket/vm"}}, memory,
			"vmBackup.resources: memory unset"},
	} {
		vmWantRefusal(t, tc.name, vmApply(t, h, "vm-single", tc.props, tc.p), oam.RefusalResourceMaximum, tc.want)
	}
	for _, tc := range []struct {
		name  string
		props map[string]any
		p     oam.EnvironmentPolicy
	}{
		{"useDefaultResources false", map[string]any{"useDefaultResources": false, "ingestOnlyMode": false, "vmBackup": map[string]any{"destination": "s3://bucket/vm"}}, cpu},
		{"a cpu limit written, under a cpu maximum", map[string]any{"resources": map[string]any{"limits": map[string]any{"cpu": "50m"}}}, cpu},
		{"a cpu request written, under a cpu maximum", map[string]any{"resources": map[string]any{"requests": map[string]any{"cpu": "50m"}}}, cpu},
		{"no maximum", map[string]any{}, &vmMaximaPolicy{}},
		{"the reloader resources written",
			map[string]any{"ingestOnlyMode": false, "resources": map[string]any{"requests": map[string]any{"cpu": "50m"}}, "configReloaderResources": map[string]any{"limits": map[string]any{"cpu": "10m"}}}, cpu},
	} {
		if err := vmApply(t, h, "vm-single", tc.props, tc.p); err != nil {
			t.Errorf("%s: %v", tc.name, err)
		}
	}
	// The refusal names the field and the maximum, and the way out.
	err := vmApply(t, h, "vm-single", map[string]any{}, cpu)
	for _, want := range []string{`"100m"`, "useDefaultResources to false"} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("err = %v, want it to name %s", err, want)
		}
	}
}

// TestVMV1Kinds_DefaultResourcesUnderMaximum: the VictoriaLogs and
// VictoriaTraces kinds are held alike, a cluster per section, its enabled load
// balancer included.
func TestVMV1Kinds_DefaultResourcesUnderMaximum(t *testing.T) {
	memory := &vmMaximaPolicy{maxMemory: "64Mi"}
	cpu := &vmMaximaPolicy{maxCPU: "100m"}
	remoteWrite := []any{map[string]any{"url": "http://vt.example:10428/insert"}}
	vmWantRefusal(t, "vl-single", vmApply(t, &VLSingleHandler{}, "vl-single", map[string]any{}, memory), oam.RefusalResourceMaximum, "resources: memory unset")
	vmWantRefusal(t, "vt-agent", vmApply(t, &VTAgentHandler{}, "vt-agent", map[string]any{"remoteWrite": remoteWrite}, memory), oam.RefusalResourceMaximum, "resources: memory unset")
	if err := vmApply(t, &VTAgentHandler{}, "vt-agent", map[string]any{"remoteWrite": remoteWrite, "useDefaultResources": false}, memory); err != nil {
		t.Errorf("vt-agent, useDefaultResources false: %v", err)
	}
	vmWantRefusal(t, "vl-cluster vlstorage", vmApply(t, &VLClusterHandler{}, "vl-cluster", map[string]any{"vlstorage": map[string]any{}}, memory),
		oam.RefusalResourceMaximum, "vlstorage.resources: memory unset")
	balancer := map[string]any{
		"vlstorage":            map[string]any{"useDefaultResources": false},
		"requestsLoadBalancer": map[string]any{"enabled": true},
	}
	vmWantRefusal(t, "vl-cluster load balancer", vmApply(t, &VLClusterHandler{}, "vl-cluster", balancer, cpu),
		oam.RefusalResourceMaximum, "requestsLoadBalancer.spec.resources: cpu unset")
}

// TestVMKinds_UnsetReplicaCountIsOne: an unset replicaCount runs one pod (the
// API server's default for the Deployment or StatefulSet the operator builds),
// which is held to the replica maximum, as the deployment and statefulset kinds
// hold an unset replicas.
func TestVMKinds_UnsetReplicaCountIsOne(t *testing.T) {
	zero, one := int32(0), int32(1)
	off := map[string]any{"useDefaultResources": false}
	vmWantRefusal(t, "vm-single", vmApply(t, &VMSingleHandler{}, "vm-single", off, &vmMaximaPolicy{maxReplicas: &zero}),
		oam.RefusalReplicaMaximum, "replicaCount: replicas 1 exceeds enforced maximum 0")
	if err := vmApply(t, &VMSingleHandler{}, "vm-single", off, &vmMaximaPolicy{maxReplicas: &one}); err != nil {
		t.Errorf("vm-single under a maximum of 1: %v", err)
	}
	vmWantRefusal(t, "vm-cluster vmselect", vmApply(t, &VMClusterHandler{}, "vm-cluster", map[string]any{"vmselect": off}, &vmMaximaPolicy{maxReplicas: &zero}),
		oam.RefusalReplicaMaximum, "vmselect.replicaCount: replicas 1 exceeds enforced maximum 0")
}
