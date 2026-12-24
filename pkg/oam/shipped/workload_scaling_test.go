package shipped_test

import (
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	autoscalingv2 "k8s.io/api/autoscaling/v2"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/shipped"
)

// A scaling range of the workload model is built under an environment policy that gives a default
// replica count (go-kure/launcher#1757): the HorizontalPodAutoscaler owns the count, so the
// Deployment carries none and the policy default does not reach it. kurel's own build has no
// such policy, so the case runs on a transformer.

// defaultCountPolicy is a policy whose default replica count is three.
type defaultCountPolicy struct{ oam.NoopPolicy }

func (*defaultCountPolicy) DefaultReplicas() *int32 {
	three := int32(3)
	return &three
}

// buildWorkloadObjects transforms one workload@v1 component and returns the Deployments and
// HorizontalPodAutoscalers it generates.
func buildWorkloadObjects(t *testing.T, props map[string]any) ([]*appsv1.Deployment, []*autoscalingv2.HorizontalPodAutoscaler) {
	t.Helper()
	tr := scopeTransformer(t)
	if _, err := shipped.Load(tr); err != nil {
		t.Fatalf("shipped.Load: %v", err)
	}
	app := &oam.Application{
		APIVersion: oam.SupportedAPIVersion,
		Kind:       "Application",
		Metadata:   oam.Metadata{Name: "shop", Namespace: "default"},
		Spec:       oam.ApplicationSpec{Components: []oam.Component{{Name: "orders", Type: "workload@v1", Properties: props}}},
	}
	cluster, err := tr.Transform(app, oam.TransformContext{Policy: &defaultCountPolicy{}})
	if err != nil {
		t.Fatalf("Transform: %v", err)
	}
	generated, err := oam.GenerateApplications(cluster)
	if err != nil {
		t.Fatalf("GenerateApplications: %v", err)
	}
	var deps []*appsv1.Deployment
	var hpas []*autoscalingv2.HorizontalPodAutoscaler
	for _, g := range generated {
		for _, o := range g.Objects {
			switch obj := (*o).(type) {
			case *appsv1.Deployment:
				deps = append(deps, obj)
			case *autoscalingv2.HorizontalPodAutoscaler:
				hpas = append(hpas, obj)
			}
		}
	}
	return deps, hpas
}

func TestWorkloadScalingIgnoresAPolicyDefaultCount(t *testing.T) {
	for _, mode := range []string{"service", "worker"} {
		t.Run(mode, func(t *testing.T) {
			deps, hpas := buildWorkloadObjects(t, map[string]any{
				"mode":    mode,
				"image":   "reg/orders:1",
				"scaling": map[string]any{"enabled": true, "minReplicas": 2, "maxReplicas": 5},
			})
			if len(deps) != 1 || len(hpas) != 1 {
				t.Fatalf("%d Deployments and %d HorizontalPodAutoscalers, want one of each", len(deps), len(hpas))
			}
			if got := deps[0].Spec.Replicas; got != nil {
				t.Errorf("spec.replicas = %d under scaling with a policy default of 3, want it unset", *got)
			}

			// Control: without scaling the model writes one replica, as it always did, and the
			// policy default does not move it.
			deps, hpas = buildWorkloadObjects(t, map[string]any{"mode": mode, "image": "reg/orders:1"})
			if len(deps) != 1 || len(hpas) != 0 {
				t.Fatalf("%d Deployments and %d HorizontalPodAutoscalers without scaling, want one and none", len(deps), len(hpas))
			}
			if got := deps[0].Spec.Replicas; got == nil || *got != 1 {
				t.Errorf("spec.replicas = %v without scaling, want 1", got)
			}
		})
	}
}
