package definition_test

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin/components"
	"github.com/go-kure/launcher/pkg/oam/definition"
)

// The validation case of pod spec recognition (go-kure/launcher#1833). The Argo Rollouts Rollout
// embeds a full pod template at spec.template, as the deployment kind does, and its definition
// lists no podSpecs: recognition finds the pod. The pod is then held to what the Go kind
// `deployment` holds its own to, which is the test: the same violations draw the same refusal class
// from both. The CRD is test data, kept as published (SOURCE in testdata/upstream/argo-rollouts):
//
//	repository  github.com/argoproj/argo-rollouts, tag v1.10.2
//	path        manifests/crds/rollout-crd.yaml
//	sha256      1562decc7b3720c31cbe382eeb62b6fbfd236f8e81a1f98644a9774d1e7d7933
//	licence     Apache-2.0 (LICENSE at the same tag)
//
// No Go kind changes behaviour for this.

const (
	rolloutDefinition = "testdata/rollout/rollout.yaml"
	rolloutCRD        = "testdata/upstream/argo-rollouts/manifests/crds/rollout-crd.yaml"
)

// loadRollout copies the Rollout definition and its CRD to one directory, as the loader reads a
// definition (the CRD is a path inside the definition's directory), and loads it.
func loadRollout(t *testing.T) *definition.Handler {
	t.Helper()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "crds"), 0o755); err != nil {
		t.Fatal(err)
	}
	for from, to := range map[string]string{rolloutDefinition: "rollout.yaml", rolloutCRD: "crds/rollout-crd.yaml"} {
		data, err := os.ReadFile(from)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, filepath.FromSlash(to)), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	h, err := definition.Load(filepath.Join(dir, "rollout.yaml"))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	return h
}

// deploymentSpec is the spec of a component of either kind: a Rollout and a Deployment both take a
// selector and a pod template.
func deploymentSpec(t *testing.T, podSpec string) map[string]any {
	t.Helper()
	spec := podProps(t, podSpec)
	template := spec["template"].(map[string]any)
	template["metadata"] = map[string]any{"labels": map[string]any{"app": "web"}}
	spec["selector"] = map[string]any{"matchLabels": map[string]any{"app": "web"}}
	return spec
}

// refusalClass is the class of the policy refusal err carries, from a transform's violation or from a
// kind's own policy check.
func refusalClass(err error) (oam.RefusalClass, bool) {
	if c, ok := classOf(err); ok {
		return c, true
	}
	var refusal *oam.PolicyRefusal
	if errors.As(err, &refusal) {
		return refusal.Class, true
	}
	return oam.RefusalUnclassified, false
}

// buildDeployment is the component of the Go kind `deployment`, read and held to the policy as
// its handler does.
func buildDeployment(spec map[string]any, policy oam.Policy) error {
	cfg, err := (&components.DeploymentHandler{}).ToApplicationConfig(&oam.Component{Name: "web", Type: "deployment", Properties: spec}, "demo")
	if err != nil {
		return err
	}
	return cfg.(*components.DeploymentConfig).ApplyPolicy(policy)
}

func TestRollout_LoadsWholeAndPublishesThePodClasses(t *testing.T) {
	h := loadRollout(t)
	if got := h.Identity(); got.Name != "rollout.argoproj.io" || got.Version != "v1alpha1" {
		t.Errorf("Identity = %+v, want rollout.argoproj.io@v1alpha1", got)
	}
	declared := h.PropertySchema()["template"].BoundedBy
	for _, class := range components.PodSpecBounds() {
		if !slices.Contains(declared, class) {
			t.Errorf("the property template does not publish %q, the classes are %v", class, declared)
		}
	}
}

// What a Deployment's pod is refused, a Rollout's pod is refused, with the same class, though the
// definition lists no pod spec: recognition found spec.template.spec.
func TestRollout_RecognizedPodIsHeldToWhatADeploymentIsHeldTo(t *testing.T) {
	h := loadRollout(t)
	const image = "image: registry.example/team/app:1.2.3\n"
	rows := []struct {
		name  string
		pod   string
		class oam.RefusalClass
	}{
		{"host network", cleanPod + "hostNetwork: true\n", oam.RefusalHostNamespace},
		{"privileged container", "containers:\n  - name: app\n    " + image + "    securityContext:\n      privileged: true\n", oam.RefusalPrivileged},
		{"hostPath volume", cleanPod + "volumes:\n  - name: host\n    hostPath:\n      path: /var/lib\n", oam.RefusalHostPath},
		{"forbidden capability", "containers:\n  - name: app\n    " + image + "    securityContext:\n      capabilities:\n        add: [NET_ADMIN]\n", oam.RefusalContainerCapability},
		{"registry outside the list", "containers:\n  - name: app\n    image: other.example/team/app:1.2.3\n", oam.RefusalRegistry},
		{"init container from outside the list", cleanPod + "initContainers:\n  - name: init\n    image: other.example/team/init:1\n", oam.RefusalRegistry},
		{"cpu limit over the maximum", "containers:\n  - name: app\n    " + image + "    resources:\n      limits:\n        cpu: \"4\"\n", oam.RefusalResourceMaximum},
		{"ephemeral volume over the storage maximum", cleanPod + "volumes:\n  - name: scratch\n    ephemeral:\n      volumeClaimTemplate:\n        spec:\n          accessModes: [ReadWriteOnce]\n          resources:\n            requests:\n              storage: 100Gi\n", oam.RefusalStorageMaximum},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			spec := func() map[string]any { return deploymentSpec(t, row.pod) }
			deployErr := buildDeployment(spec(), strictPolicy())
			if got, ok := refusalClass(deployErr); !ok || got != row.class {
				t.Fatalf("the deployment kind: class = %q (refusal %v), want %q: %v", got, ok, row.class, deployErr)
			}
			rolloutErr := buildComponent(h, strictPolicy(), spec())
			if got, ok := refusalClass(rolloutErr); !ok || got != row.class {
				t.Errorf("the rollout: class = %q (refusal %v), want %q: %v", got, ok, row.class, rolloutErr)
			}
			if rolloutErr != nil && !strings.Contains(rolloutErr.Error(), "spec.template.spec") {
				t.Errorf("error %q does not name the node spec.template.spec", rolloutErr)
			}
		})
	}

	t.Run("a clean pod is accepted by both", func(t *testing.T) {
		if err := buildDeployment(deploymentSpec(t, cleanPod), strictPolicy()); err != nil {
			t.Fatalf("the deployment kind refused a clean pod: %v", err)
		}
		if err := buildComponent(h, strictPolicy(), deploymentSpec(t, cleanPod)); err != nil {
			t.Errorf("the rollout refused a clean pod: %v", err)
		}
	})
}
