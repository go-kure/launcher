package kurel

import (
	"strings"
	"testing"
)

// These tests pin the `scaling` and `replicas` inputs of the shipped workload model
// (go-kure/launcher#1757): a caller who sets neither gets one replica, `replicas` alone is
// written as it was, `scaling` alone builds a HorizontalPodAutoscaler and leaves the count off
// the workload, and the two together, or `scaling` in `job` mode, are refused.

// deploymentReplicas returns the spec.replicas of the one Deployment in docs, and whether the
// Deployment carries the key at all.
func deploymentReplicas(t *testing.T, docs []map[string]any) (any, bool) {
	t.Helper()
	deps := objectsOf(docs, "Deployment")
	if len(deps) != 1 {
		t.Fatalf("%d Deployments in %v, want 1", len(deps), kindsOf(docs))
	}
	spec, _ := deps[0]["spec"].(map[string]any)
	v, ok := spec["replicas"]
	return v, ok
}

// hpaMetricNames returns the resource name of each metric of the one HorizontalPodAutoscaler.
func hpaMetricNames(t *testing.T, hpa map[string]any) []string {
	t.Helper()
	spec, _ := hpa["spec"].(map[string]any)
	metrics, _ := spec["metrics"].([]any)
	var names []string
	for _, m := range metrics {
		res, _ := m.(map[string]any)["resource"].(map[string]any)
		name, _ := res["name"].(string)
		names = append(names, name)
	}
	return names
}

// TestShippedWorkloadReplicas: with neither input the model writes one replica, as it did when
// `replicas` had a default; `replicas` alone is written as given.
func TestShippedWorkloadReplicas(t *testing.T) {
	for _, mode := range []string{"service", "worker"} {
		t.Run(mode+" neither set", func(t *testing.T) {
			docs := mustBuildWorkload(t, workloadComponent("orders", "        mode: "+mode+"\n        image: reg/orders:1\n"))
			if got, ok := deploymentReplicas(t, docs); !ok || got != 1 {
				t.Errorf("spec.replicas = %v (present %v), want 1", got, ok)
			}
			requireKinds(t, docs, nil, []string{"HorizontalPodAutoscaler"})
		})
		t.Run(mode+" replicas only", func(t *testing.T) {
			docs := mustBuildWorkload(t, workloadComponent("orders", "        mode: "+mode+"\n        image: reg/orders:1\n        replicas: 3\n"))
			if got, ok := deploymentReplicas(t, docs); !ok || got != 3 {
				t.Errorf("spec.replicas = %v (present %v), want 3", got, ok)
			}
			requireKinds(t, docs, nil, []string{"HorizontalPodAutoscaler"})
		})
	}
}

// TestShippedWorkloadScaling: `scaling` writes a HorizontalPodAutoscaler for the workload in each
// mode that has one, and the Deployment carries no count.
func TestShippedWorkloadScaling(t *testing.T) {
	const scaling = "        scaling: {enabled: true, minReplicas: 2, maxReplicas: 5}\n"
	tests := []struct {
		name, props string
		present     []string
	}{
		{"service", "        image: reg/orders:1\n" + scaling, []string{"Deployment", "Service", "ServiceAccount", "HorizontalPodAutoscaler"}},
		{"worker", "        mode: worker\n        image: reg/orders:1\n" + scaling, []string{"Deployment", "ServiceAccount", "HorizontalPodAutoscaler"}},
		{"service with exposure", "        image: reg/orders:1\n        exposure: {enabled: true, hostnames: [orders.example.org]}\n" + scaling,
			[]string{"Deployment", "Service", "ServiceAccount", "Ingress", "HorizontalPodAutoscaler"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			docs := mustBuildWorkload(t, workloadComponent("orders", tt.props))
			requireKinds(t, docs, tt.present, kindsWithout(append(allWorkloadKinds, "HorizontalPodAutoscaler"), tt.present...))
			if got, ok := deploymentReplicas(t, docs); ok {
				t.Errorf("spec.replicas = %v under scaling, want the key absent", got)
			}
			hpa := objectsOf(docs, "HorizontalPodAutoscaler")[0]
			spec, _ := hpa["spec"].(map[string]any)
			if spec["minReplicas"] != 2 || spec["maxReplicas"] != 5 {
				t.Errorf("HPA bounds = %v..%v, want 2..5", spec["minReplicas"], spec["maxReplicas"])
			}
			// Only the CPU metric: the memory key was left out, and no null reached the trait.
			if got := hpaMetricNames(t, hpa); len(got) != 1 || got[0] != "cpu" {
				t.Errorf("HPA metrics = %v, want [cpu]", got)
			}
		})
	}
}

// TestShippedWorkloadScalingKeys: each key of `scaling` reaches the trait, and a key left out
// is left out (no null is written).
func TestShippedWorkloadScalingKeys(t *testing.T) {
	t.Run("memory target", func(t *testing.T) {
		docs := mustBuildWorkload(t, workloadComponent("orders",
			"        image: reg/orders:1\n        scaling: {enabled: true, minReplicas: 2, maxReplicas: 5, memoryUtilization: 70}\n"))
		if got := hpaMetricNames(t, objectsOf(docs, "HorizontalPodAutoscaler")[0]); len(got) != 1 || got[0] != "memory" {
			t.Errorf("HPA metrics = %v, want [memory]", got)
		}
	})
	t.Run("both targets", func(t *testing.T) {
		docs := mustBuildWorkload(t, workloadComponent("orders",
			"        image: reg/orders:1\n        scaling: {enabled: true, minReplicas: 2, maxReplicas: 5, cpuUtilization: 60, memoryUtilization: 70}\n"))
		if got := hpaMetricNames(t, objectsOf(docs, "HorizontalPodAutoscaler")[0]); len(got) != 2 {
			t.Errorf("HPA metrics = %v, want cpu and memory", got)
		}
	})
	t.Run("only maxReplicas", func(t *testing.T) {
		// The trait wants a minimum from the caller or from a policy default; the build has no
		// policy, so it is refused with the trait's own text. A null that reached the trait as a
		// value would be refused as a type error instead.
		_, err := buildWorkload(t, workloadComponent("orders", "        image: reg/orders:1\n        scaling: {enabled: true, maxReplicas: 5}\n"))
		requireRefused(t, err, "minReplicas must be >= 1")
		if err != nil && strings.Contains(err.Error(), "coerce") {
			t.Errorf("a null reached the scaler as a value: %v", err)
		}
	})
}

// TestShippedWorkloadReplicasAndScalingAreExclusive: both set is refused, naming both.
func TestShippedWorkloadReplicasAndScalingAreExclusive(t *testing.T) {
	_, err := buildWorkload(t, workloadComponent("orders",
		"        image: reg/orders:1\n        replicas: 3\n        scaling: {enabled: true, minReplicas: 2, maxReplicas: 5}\n"))
	// The text of the engine's exclusive-group refusal, so that the unsupported-field refusal of a
	// model that does not declare `scaling` (which also names both words) does not pass this case.
	requireRefused(t, err, `"replicas" and "scaling" are mutually exclusive`)
}

// TestShippedWorkloadScalingIsRefusedInJobMode: a Job has nothing to scale, and the build says so
// and does not ignore the input. The `job` part carries the scaler trait under the same `when` as
// the other parts, and the trait refuses a component type that has no workload to scale.
func TestShippedWorkloadScalingIsRefusedInJobMode(t *testing.T) {
	_, err := buildWorkload(t, workloadComponent("orders",
		"        mode: job\n        image: reg/orders:1\n        scaling: {enabled: true, minReplicas: 2, maxReplicas: 5}\n"))
	requireRefused(t, err, `trait "scaler" is not supported on Component Kind "job"`)
}
