package definition_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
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
// from both. The CRD is test data, whole but for its descriptions, which recognition never reads,
// and written as compact JSON (SOURCE in testdata/upstream/argo-rollouts has the command):
//
//	repository  github.com/argoproj/argo-rollouts, tag v1.10.2
//	path        manifests/crds/rollout-crd.yaml
//	sha256      498b562cdc09735e674a23e85833534c5efd3a80d70db00f94e28bb28e910117 (upstream's: 1562decc7b3720c31cbe382eeb62b6fbfd236f8e81a1f98644a9774d1e7d7933)
//	licence     Apache-2.0 (LICENSE at the same tag)
//
// No Go kind changes behaviour for this.

const (
	rolloutDefinition = "testdata/rollout/rollout.yaml"
	rolloutCRD        = "testdata/upstream/argo-rollouts/manifests/crds/rollout-crd.yaml"
)

// loadRollout copies the Rollout definition and its CRD to one directory, as the loader reads a
// definition (the CRD is a path inside the definition's directory), and loads it.
func loadRollout(t *testing.T) *definition.Handler { return loadRolloutWith(t, nil) }

// loadRolloutWith is loadRollout with the properties of spec.template.spec in the CRD edited first,
// when edit is not nil.
func loadRolloutWith(t *testing.T, edit func(podProps map[string]any)) *definition.Handler {
	t.Helper()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "crds"), 0o755); err != nil {
		t.Fatal(err)
	}
	crd, err := os.ReadFile(rolloutCRD)
	if err != nil {
		t.Fatal(err)
	}
	def, err := os.ReadFile(rolloutDefinition)
	if err != nil {
		t.Fatal(err)
	}
	if edit != nil {
		// The definition pins the sha256 of its CRD, so it pins the edited one.
		before := sha256.Sum256(crd)
		crd = editRolloutCRD(t, crd, edit)
		after := sha256.Sum256(crd)
		def = bytes.ReplaceAll(def, []byte(hex.EncodeToString(before[:])), []byte(hex.EncodeToString(after[:])))
	}
	for to, data := range map[string][]byte{"rollout.yaml": def, "crds/rollout-crd.yaml": crd} {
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

// editRolloutCRD hands edit the properties of spec.template.spec of the CRD, which is JSON, and
// returns the CRD with what edit left.
func editRolloutCRD(t *testing.T, data []byte, edit func(podProps map[string]any)) []byte {
	t.Helper()
	var crd map[string]any
	if err := json.Unmarshal(data, &crd); err != nil {
		t.Fatal(err)
	}
	node := crd["spec"].(map[string]any)["versions"].([]any)[0].(map[string]any)["schema"].(map[string]any)["openAPIV3Schema"].(map[string]any)
	for _, key := range []string{"spec", "template", "spec"} {
		node = node["properties"].(map[string]any)[key].(map[string]any)
	}
	edit(node["properties"].(map[string]any))
	out, err := json.Marshal(crd)
	if err != nil {
		t.Fatal(err)
	}
	return out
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
func buildDeployment(spec map[string]any, policy oam.EnvironmentPolicy) error {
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

// A pod the CRD defaults below a field the pod spec has (securityContext, which the author leaves
// empty) is read too: the default is added after the authored object was checked, so the walk must
// go on below the pod spec it lists (go-kure/launcher#1833).
func TestRollout_ADefaultedPodBelowACoreFieldIsRead(t *testing.T) {
	h := loadRolloutWith(t, func(podProps map[string]any) {
		var nested map[string]any
		raw, err := json.Marshal(map[string]any{"type": "object", "properties": podProps})
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(raw, &nested); err != nil {
			t.Fatal(err)
		}
		props := nested["properties"].(map[string]any)
		props["hostNetwork"] = map[string]any{"type": "boolean", "default": true}
		props["containers"].(map[string]any)["default"] = []any{map[string]any{"name": "app", "image": "registry.example/team/app:1.2.3"}}
		podProps["securityContext"] = nested
	})
	spec := deploymentSpec(t, cleanPod)
	spec["template"].(map[string]any)["spec"].(map[string]any)["securityContext"] = map[string]any{}
	err := buildComponent(h, strictPolicy(), spec)
	if got, ok := refusalClass(err); !ok || got != oam.RefusalHostNamespace {
		t.Fatalf("class = %q (refusal %v), want %q: %v", got, ok, oam.RefusalHostNamespace, err)
	}
	if !strings.Contains(err.Error(), "spec.template.spec.securityContext") {
		t.Errorf("error %q does not name the node spec.template.spec.securityContext", err)
	}
}

// A CRD that gives a field core/v1 declares another kind (restartPolicy as an object) is no pod spec
// recognition lists: the pod decode would refuse the authored object, which the CRD accepts
// (go-kure/launcher#1833).
func TestRollout_AFieldOfAnotherKindIsNotRecognizedAsAPod(t *testing.T) {
	h := loadRolloutWith(t, func(podProps map[string]any) {
		podProps["restartPolicy"] = map[string]any{"type": "object", "properties": map[string]any{"mode": map[string]any{"type": "string"}}}
	})
	spec := deploymentSpec(t, cleanPod)
	spec["template"].(map[string]any)["spec"].(map[string]any)["restartPolicy"] = map[string]any{"mode": "Always"}
	if err := buildComponent(h, strictPolicy(), spec); err != nil {
		t.Errorf("the rollout whose CRD types restartPolicy as an object was refused: %v", err)
	}
}

// A property of the CRD's own on a pod spec holds a second pod, and the CRD defaults hostNetwork on
// it. The outer node is no longer a pod spec recognition lists, since the pod checks would refuse
// the property as a key the pod spec does not declare; the pod inside it is still found, and held to
// the pod policy with its default applied (go-kure/launcher#1833).
func TestRollout_APodInAPropertyOfAnotherIsStillRead(t *testing.T) {
	h := loadRolloutWith(t, func(podProps map[string]any) {
		var sidecar map[string]any
		raw, err := json.Marshal(map[string]any{"type": "object", "properties": podProps})
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(raw, &sidecar); err != nil {
			t.Fatal(err)
		}
		sidecar["properties"].(map[string]any)["hostNetwork"] = map[string]any{"type": "boolean", "default": true}
		podProps["sidecar"] = sidecar
	})
	spec := deploymentSpec(t, cleanPod)
	spec["template"].(map[string]any)["spec"].(map[string]any)["sidecar"] = podProps(t, cleanPod)["template"].(map[string]any)["spec"]
	err := buildComponent(h, strictPolicy(), spec)
	if got, ok := refusalClass(err); !ok || got != oam.RefusalHostNamespace {
		t.Fatalf("class = %q (refusal %v), want %q: %v", got, ok, oam.RefusalHostNamespace, err)
	}
	if !strings.Contains(err.Error(), "spec.template.spec.sidecar") {
		t.Errorf("error %q does not name the node spec.template.spec.sidecar", err)
	}
}
