package traits_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/go-kure/kure/pkg/stack"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/go-kure/launcher/pkg/oam"
)

// The HorizontalPodAutoscaler owns the replica count of the Deployment it
// scales, so a scaler builds that Deployment without spec.replicas
// (go-kure/launcher#1179). A component that authors `replicas` beside a scaler
// is refused at validation (pkg/oam/scaler_replicas_validate_test.go); these
// tests cover what is left: the count the kind or the environment policy would
// have written.

func scaledDeploymentTrait() oam.Trait {
	return scalerTrait(map[string]any{"minReplicas": 2, "maxReplicas": 5})
}

// clusterObjects runs Generate on every application in the cluster.
func clusterObjects(t *testing.T, cluster *stack.Cluster) []client.Object {
	t.Helper()
	var out []client.Object
	var walk func(node *stack.Node)
	walk = func(node *stack.Node) {
		if node == nil {
			return
		}
		if node.Bundle != nil {
			for _, a := range node.Bundle.Applications {
				objs, err := a.Generate()
				if err != nil {
					t.Fatalf("Generate: %v", err)
				}
				for _, o := range objs {
					out = append(out, *o)
				}
			}
		}
		for _, child := range node.Children {
			walk(child)
		}
	}
	walk(cluster.Node)
	return out
}

func generatedDeployments(t *testing.T, cluster *stack.Cluster) []*appsv1.Deployment {
	t.Helper()
	var deps []*appsv1.Deployment
	for _, o := range clusterObjects(t, cluster) {
		if dep, ok := o.(*appsv1.Deployment); ok {
			deps = append(deps, dep)
		}
	}
	return deps
}

// oneDeployment returns the only Deployment the cluster generates.
func oneDeployment(t *testing.T, cluster *stack.Cluster) *appsv1.Deployment {
	t.Helper()
	deps := generatedDeployments(t, cluster)
	if len(deps) != 1 {
		t.Fatalf("generated %d Deployments, want 1", len(deps))
	}
	return deps[0]
}

// appProps is the smallest properties of a component named app of the given
// kind: the raw `deployment` takes a DeploymentSpec, every other kind here an
// image.
func appProps(kind string) map[string]any {
	if kind == "deployment" {
		return rawDeploymentProps("app", "ghcr.io/org/app:v1")
	}
	return map[string]any{"image": "ghcr.io/org/app:v1"}
}

func TestScaler_OmitsSpecReplicasOnTheScaledDeployment(t *testing.T) {
	for _, kind := range []string{"webservice", "worker", "role-deployment", "deployment"} {
		props := appProps(kind)
		t.Run(kind, func(t *testing.T) {
			cluster, err := transformCluster(t, kind, props, nil, scaledDeploymentTrait())
			if err != nil {
				t.Fatalf("transform: %v", err)
			}
			if got := oneDeployment(t, cluster).Spec.Replicas; got != nil {
				t.Errorf("spec.replicas = %d under a scaler, want it unset", *got)
			}
			if hpas := generatedHPAs(t, cluster); len(hpas) != 1 {
				t.Errorf("generated %d HPAs, want 1", len(hpas))
			}

			// Control: the same component without a scaler keeps the kind's default.
			// The raw `deployment` fills none: its replicas stay as authored, unset.
			cluster, err = transformCluster(t, kind, props, nil)
			if err != nil {
				t.Fatalf("transform without scaler: %v", err)
			}
			got := oneDeployment(t, cluster).Spec.Replicas
			if kind == "deployment" {
				if got != nil {
					t.Errorf("spec.replicas = %d without a scaler on the raw kind, want it unset (no default is filled)", *got)
				}
			} else if got == nil || *got != 1 {
				t.Errorf("spec.replicas = %v without a scaler, want 1", got)
			}
		})
	}
}

func TestScaler_OmitsAnEnvironmentPolicyDefaultCount(t *testing.T) {
	three := int32(3)
	policy := &replicasPolicy{defaultReplicas: &three}
	props := map[string]any{"image": "ghcr.io/org/app:v1"}

	cluster, err := transformCluster(t, "webservice", props, policy, scaledDeploymentTrait())
	if err != nil {
		t.Fatalf("transform: %v", err)
	}
	if got := oneDeployment(t, cluster).Spec.Replicas; got != nil {
		t.Errorf("spec.replicas = %d under a scaler with a policy default, want it unset", *got)
	}

	// Control: the policy default still reaches a Deployment no scaler scales.
	cluster, err = transformCluster(t, "webservice", props, policy)
	if err != nil {
		t.Fatalf("transform without scaler: %v", err)
	}
	if got := oneDeployment(t, cluster).Spec.Replicas; got == nil || *got != 3 {
		t.Errorf("spec.replicas = %v without a scaler, want the policy default 3", got)
	}
}

// The scaler keeps the rest of the component's output: a webservice still
// generates its Service and ServiceAccount.
func TestScaler_OmittingReplicasKeepsTheComponentsOtherObjects(t *testing.T) {
	cluster, err := transformCluster(t, "webservice",
		map[string]any{"image": "ghcr.io/org/app:v1", "port": 8080}, nil, scaledDeploymentTrait())
	if err != nil {
		t.Fatalf("transform: %v", err)
	}
	kinds := map[string]int{}
	for _, o := range clusterObjects(t, cluster) {
		switch o.(type) {
		case *appsv1.Deployment:
			kinds["Deployment"]++
		case *corev1.Service:
			kinds["Service"]++
		case *corev1.ServiceAccount:
			kinds["ServiceAccount"]++
		}
	}
	for _, kind := range []string{"Deployment", "Service", "ServiceAccount"} {
		if kinds[kind] != 1 {
			t.Errorf("generated %d %s objects, want 1 (all: %v)", kinds[kind], kind, kinds)
		}
	}
}

// The omission is part of how the kind builds the Deployment, so the output does
// not depend on which of the scaler and topology-spread traits is declared
// first: both orders build byte-identical objects, and spec.replicas is unset.
//
// The topology-spread trait cannot read a count from the Deployment, which has
// none under a scaler, so it spreads by the scaler's minReplicas (here 2: the
// hostname constraint only), whatever an environment policy default of 3 would
// have given the Deployment (go-kure/launcher#1196).
func TestScaler_OutputIsIdenticalInBothOrdersWithTopologySpread(t *testing.T) {
	spread := oam.Trait{Type: "topology-spread", Properties: map[string]any{}}
	three := int32(3)
	for _, kind := range []string{"deployment", "webservice", "worker"} {
		for policyName, policy := range map[string]oam.EnvironmentPolicy{
			"no policy":        nil,
			"policy default 3": &replicasPolicy{defaultReplicas: &three},
		} {
			t.Run(kind+"/"+policyName, func(t *testing.T) {
				props := appProps(kind)
				render := func(trs ...oam.Trait) (string, *appsv1.Deployment) {
					cluster, err := transformCluster(t, kind, props, policy, trs...)
					if err != nil {
						t.Fatalf("transform: %v", err)
					}
					out, err := json.Marshal(clusterObjects(t, cluster))
					if err != nil {
						t.Fatalf("marshal: %v", err)
					}
					return string(out), oneDeployment(t, cluster)
				}
				// webservice and worker synthesize their own topology-spread
				// trait, and a second one is refused (the Deployment would carry
				// constraints twice), so only the deployment kind authors it.
				var scalerFirst, spreadFirst string
				var depA, depB *appsv1.Deployment
				if kind == "deployment" {
					scalerFirst, depA = render(scaledDeploymentTrait(), spread)
					spreadFirst, depB = render(spread, scaledDeploymentTrait())
				} else {
					scalerFirst, depA = render(scaledDeploymentTrait())
					spreadFirst, depB = scalerFirst, depA
				}
				if scalerFirst != spreadFirst {
					t.Errorf("output depends on trait order:\nscaler first:          %s\ntopology-spread first: %s", scalerFirst, spreadFirst)
				}
				for _, dep := range []*appsv1.Deployment{depA, depB} {
					if dep.Spec.Replicas != nil {
						t.Errorf("spec.replicas = %d, want it unset", *dep.Spec.Replicas)
					}
					got := gotSpread(dep.Spec.Template.Spec.TopologySpreadConstraints)
					if want := wantSpread(2); fmt.Sprint(got) != fmt.Sprint(want) {
						t.Errorf("spread constraints = %v under a scaler with minReplicas 2, want %v", got, want)
					}
				}
			})
		}
	}
}

// generateErr runs Generate on every application in the cluster and returns the
// first error, for the checks that run at Generate rather than at Transform.
func generateErr(cluster *stack.Cluster) error {
	var walk func(node *stack.Node) error
	walk = func(node *stack.Node) error {
		if node == nil {
			return nil
		}
		if node.Bundle != nil {
			for _, a := range node.Bundle.Applications {
				if _, err := a.Generate(); err != nil {
					return err
				}
			}
		}
		for _, child := range node.Children {
			if err := walk(child); err != nil {
				return err
			}
		}
		return nil
	}
	return walk(cluster.Node)
}

// Under a scaler the Deployment's own count is unused (the HPA owns it), so the
// non-RWX replica check must not refuse an environment-policy default of 3 that
// no Deployment will carry. Before this the workaround was to author
// `replicas: 1`, which the scaler now refuses (go-kure/launcher#1179). The webservice
// and worker rows reach the Deployment through a lowering rule that forwards the
// scaler, so they prove the signal survives the fixpoint. The raw `deployment`
// kind has no claim guard and fills no replica default, so the member both
// lowerings emit, `role-deployment`, stands in for it.
func TestScaler_NonRWXClaim_UnusedPolicyDefaultCountIsNotChecked(t *testing.T) {
	three := int32(3)
	policy := &replicasPolicy{defaultReplicas: &three}
	for _, kind := range []string{"role-deployment", "webservice", "worker"} {
		t.Run(kind, func(t *testing.T) {
			one := scalerTrait(map[string]any{"minReplicas": 1, "maxReplicas": 1})
			cluster, err := transformCluster(t, kind, claimProps(kind, "ReadWriteOnce"), policy, one)
			if err != nil {
				t.Fatalf("transform: %v", err)
			}
			if err := generateErr(cluster); err != nil {
				t.Fatalf("a scaled single-pod Deployment with a non-RWX claim was refused: %v", err)
			}
			dep := oneDeployment(t, cluster)
			if dep.Spec.Replicas != nil {
				t.Errorf("spec.replicas = %d, want it unset", *dep.Spec.Replicas)
			}
			if dep.Spec.Strategy.Type != appsv1.RecreateDeploymentStrategyType {
				t.Errorf("strategy.type = %q, want Recreate: the claim's strategy guard stays", dep.Spec.Strategy.Type)
			}

			// Control: without the scaler the default count is the Deployment's
			// own, and the claim refuses it.
			cluster, err = transformCluster(t, kind, claimProps(kind, "ReadWriteOnce"), policy)
			if err != nil {
				t.Fatalf("transform without scaler: %v", err)
			}
			err = generateErr(cluster)
			if err == nil || !strings.Contains(err.Error(), "at most one replica") {
				t.Errorf("without a scaler: error = %v, want the non-RWX replica refusal", err)
			}

			// Control: the HPA-bound check still guards the pod count.
			two := scalerTrait(map[string]any{"minReplicas": 1, "maxReplicas": 2})
			err = transformOne(t, kind, claimProps(kind, "ReadWriteOnce"), policy, two)
			if err == nil || !strings.Contains(err.Error(), nonRWXClaimName(kind)) {
				t.Errorf("maxReplicas 2 with a claim: error = %v, want the scaler refusal naming the claim", err)
			}
		})
	}
}

// ceilingPolicy supplies a default replica count and a replica ceiling.
type ceilingPolicy struct {
	oam.NoopPolicy
	defaultReplicas *int32
	maxReplicas     *int32
}

func (p *ceilingPolicy) DefaultReplicas() *int32 { return p.defaultReplicas }
func (p *ceilingPolicy) MaxReplicas() *int32     { return p.maxReplicas }

// Under a scaler the Deployment's own count is unused, so the policy's replica
// default and ceiling must not act on it: a default of 3 above a ceiling of 2
// would otherwise refuse a scaler bounded 1 to 2 over a count no object carries.
// The ceiling still holds on the scaler's own maxReplicas. The cases run the
// whole transformer (ToApplicationConfig, then ApplyPolicy), so they prove the
// scaler is known to the kind before its policy runs, in either trait order.
func TestScaler_PolicyDefaultAndCeilingSkipTheUnusedCount(t *testing.T) {
	three, two := int32(3), int32(2)
	policy := &ceilingPolicy{defaultReplicas: &three, maxReplicas: &two}
	spread := oam.Trait{Type: "topology-spread", Properties: map[string]any{}}
	within := scalerTrait(map[string]any{"minReplicas": 1, "maxReplicas": 2})
	over := scalerTrait(map[string]any{"minReplicas": 1, "maxReplicas": 3})

	for _, kind := range []string{"deployment", "role-deployment", "webservice", "worker"} {
		props := appProps(kind)
		t.Run(kind, func(t *testing.T) {
			orders := map[string][]oam.Trait{
				"scaler only":  {within},
				"scaler first": {within, spread},
				"spread first": {spread, within},
			}
			for name, trs := range orders {
				t.Run(name, func(t *testing.T) {
					cluster, err := transformCluster(t, kind, props, policy, trs...)
					if err != nil {
						t.Fatalf("a scaler bounded 1 to 2 under a ceiling of 2 was refused: %v", err)
					}
					if err := generateErr(cluster); err != nil {
						t.Fatalf("generate: %v", err)
					}
					if dep := oneDeployment(t, cluster); dep.Spec.Replicas != nil {
						t.Errorf("spec.replicas = %d, want it unset", *dep.Spec.Replicas)
					}
					hpas := generatedHPAs(t, cluster)
					if len(hpas) != 1 || hpas[0].Spec.MaxReplicas != 2 {
						t.Errorf("HPAs = %v, want one with maxReplicas 2", hpas)
					}
				})
			}

			// Control: the ceiling still holds on the scaler's own maximum.
			err := transformOne(t, kind, props, policy, over)
			if err == nil || !strings.Contains(err.Error(), "exceeds enforced maximum 2") {
				t.Errorf("scaler maxReplicas 3 over a ceiling of 2: error = %v, want the replica-maximum refusal", err)
			}

			// Control: without a scaler the default count is the Deployment's
			// own and the ceiling refuses it.
			// The raw `deployment` fills no default, so its unset count reads as 1
			// and passes the ceiling.
			err = transformOne(t, kind, props, policy)
			if kind == "deployment" {
				if err != nil {
					t.Errorf("raw deployment, no scaler, no default filled: error = %v, want none", err)
				}
			} else if err == nil || !strings.Contains(err.Error(), "exceeds enforced maximum 2") {
				t.Errorf("no scaler, default 3 over a ceiling of 2: error = %v, want the replica-maximum refusal", err)
			}
		})
	}
}
