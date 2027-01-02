package traits_test

import (
	"maps"
	"reflect"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/go-kure/launcher/pkg/oam"
)

// The volume trait mounting an existing claim (go-kure/launcher#102).

// claimTrait is a volume trait that mounts the existing claim `claim` at /<name>.
func claimTrait(name, claim string, extra map[string]any) oam.Trait {
	props := map[string]any{"name": name, "type": "pvc", "claimName": claim, "mountPath": "/" + name}
	maps.Copy(props, extra)
	return volumeTrait(props)
}

// buildClaim transforms one component with every registered handler and generates it.
func buildClaim(kind string, props map[string]any, trs ...oam.Trait) ([]client.Object, error) {
	cluster, err := disruptionTransformer().Transform(mountApplication(kind, props, trs...), oam.TransformContext{Namespace: "default"})
	if err != nil {
		return nil, err
	}
	apps, err := oam.GenerateApplications(cluster)
	if err != nil {
		return nil, err
	}
	var out []client.Object
	for _, a := range apps {
		for _, o := range a.Objects {
			out = append(out, *o)
		}
	}
	return out, nil
}

func TestVolumeTrait_MountsAnExistingClaim(t *testing.T) {
	props := mountProps(map[string]any{
		"sidecars":       []any{map[string]any{"name": "side", "image": "ghcr.io/org/side:v1"}},
		"initContainers": []any{map[string]any{"name": "prep", "image": "ghcr.io/org/prep:v1"}},
	})
	objs, err := buildClaim("webservice", props, claimTrait("data", "existing", map[string]any{
		"readOnly": true, "container": []any{"app", "prep"},
	}))
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	pod := mountedDeployment(t, objs).Spec.Template.Spec
	if len(pod.Volumes) != 1 || pod.Volumes[0].PersistentVolumeClaim == nil {
		t.Fatalf("volumes = %+v, want one claim volume", pod.Volumes)
	}
	if got := *pod.Volumes[0].PersistentVolumeClaim; got.ClaimName != "existing" || !got.ReadOnly {
		t.Errorf("claim source = %+v, want existing, read-only", got)
	}
	for _, container := range []string{"app", "prep"} {
		if got := mountsOf(t, pod, container); len(got) != 1 || got[0].Name != "data" || got[0].MountPath != "/data" || !got[0].ReadOnly {
			t.Errorf("container %q mounts = %+v, want data at /data, read-only", container, got)
		}
	}
	if got := mountsOf(t, pod, "side"); len(got) != 0 {
		t.Errorf("the sidecar has mounts %+v, want none", got)
	}
	for _, o := range objs {
		if _, ok := o.(*corev1.PersistentVolumeClaim); ok {
			t.Errorf("a claim %q was generated, want none", o.GetName())
		}
	}
}

func TestVolumeTrait_ASingleWriterClaimHoldsADeploymentToOnePod(t *testing.T) {
	recreate := appsv1.DeploymentStrategy{Type: appsv1.RecreateDeploymentStrategyType}
	modes := func(mode string) map[string]any { return map[string]any{"accessModes": []any{mode}} }
	for name, tc := range map[string]struct {
		kind  string
		props map[string]any
		trait oam.Trait
		want  appsv1.DeploymentStrategy
	}{
		"modes unwritten":  {"webservice", mountProps(nil), claimTrait("data", "existing", nil), recreate},
		"worker":           {"worker", mountProps(nil), claimTrait("data", "existing", nil), recreate},
		"ReadWriteOncePod": {"webservice", mountProps(nil), claimTrait("data", "existing", modes("ReadWriteOncePod")), recreate},
		"deployment": {"deployment", rawDeploymentProps("app", "ghcr.io/org/app:v1"),
			claimTrait("data", "existing", map[string]any{"container": "app"}), recreate},
		"shareable": {"webservice", mountProps(map[string]any{"replicas": 3}),
			claimTrait("data", "existing", modes("ReadWriteMany")), appsv1.DeploymentStrategy{}},
		// The component's rule: only a claim that one pod writes holds the Deployment.
		"ReadOnlyMany": {"webservice", mountProps(map[string]any{"replicas": 3}),
			claimTrait("data", "existing", modes("ReadOnlyMany")), appsv1.DeploymentStrategy{}},
	} {
		t.Run(name, func(t *testing.T) {
			objs, err := buildClaim(tc.kind, tc.props, tc.trait)
			if err != nil {
				t.Fatalf("build: %v", err)
			}
			if got := mountedDeployment(t, objs).Spec.Strategy; !reflect.DeepEqual(got, tc.want) {
				t.Errorf("strategy = %+v, want %+v", got, tc.want)
			}
		})
	}
}

// The mode is often the default and not written, so a refusal names the claim and the way out.
func TestVolumeTrait_TheOnePodRefusalsNameTheWayOut(t *testing.T) {
	trait := claimTrait("data", "existing", nil)
	const wayOut = "accessModes: [ReadWriteMany]"
	t.Run("two replicas", func(t *testing.T) {
		_, err := buildClaim("webservice", mountProps(map[string]any{"replicas": 2}), trait)
		wantError(t, err, `"existing"`, "at most one replica, got 2", wayOut)
	})
	t.Run("rolling update", func(t *testing.T) {
		_, err := buildClaim("webservice", mountProps(map[string]any{"strategy": map[string]any{"type": "RollingUpdate"}}), trait)
		wantError(t, err, `"existing"`, "strategy.type must be Recreate", wayOut)
	})
	five := scalerTrait(map[string]any{"minReplicas": 1, "maxReplicas": 5})
	for name, trs := range map[string][]oam.Trait{"volume first": {trait, five}, "scaler first": {five, trait}} {
		t.Run(name, func(t *testing.T) {
			_, err := buildClaim("webservice", mountProps(nil), trs...)
			wantError(t, err, `trait "scaler"`, "maxReplicas 5", `"existing"`, "accessModes")
		})
	}
}

func TestVolumeTrait_RefusesAClaimItCannotMount(t *testing.T) {
	blockVolume := func(extra map[string]any) map[string]any {
		v := map[string]any{"name": "raw", "type": "pvc", "volumeMode": "Block", "devicePath": "/dev/xvda"}
		maps.Copy(v, extra)
		return map[string]any{"volumes": []any{v}}
	}
	for name, tc := range map[string]struct {
		props map[string]any
		trait oam.Trait
		wants []string
	}{
		"no claimName": {nil, volumeTrait(map[string]any{"name": "data", "type": "pvc", "mountPath": "/data", "size": "1Gi"}),
			[]string{"claimName", "the pvc trait", "mountPath"}},
		"a block device": {nil, claimTrait("data", "existing", map[string]any{"devicePath": "/dev/xvda", "volumeMode": "Block"}),
			[]string{"raw block device"}},
		"volumeMode Block": {nil, claimTrait("data", "existing", map[string]any{"volumeMode": "Block"}),
			[]string{"raw block device"}},
		"size": {nil, claimTrait("data", "existing", map[string]any{"size": "1Gi"}),
			[]string{"size cannot be set with claimName"}},
		"storageClass": {nil, claimTrait("data", "existing", map[string]any{"storageClass": "fast"}),
			[]string{"storageClass cannot be set with claimName"}},
		"claimObjectName": {nil, claimTrait("data", "existing", map[string]any{"claimObjectName": "other"}),
			[]string{"claimObjectName cannot be set with claimName"}},
		"an empty claimName": {nil, claimTrait("data", "", nil), []string{"invalid claimName"}},
		"a claim the component generates as a block device": {
			blockVolume(map[string]any{"size": "1Gi"}), claimTrait("data", "app-raw", nil),
			[]string{`"app-raw"`, "block device"},
		},
		"a claim the component attaches as a block device": {
			blockVolume(map[string]any{"claimName": "existing"}), claimTrait("data", "existing", nil),
			[]string{`"existing"`, "block device"},
		},
		// The pvc trait refuses a Block claim a mountPath, so it is not the way on here.
		"a block device without claimName": {nil, volumeTrait(map[string]any{
			"name": "data", "type": "pvc", "volumeMode": "Block", "devicePath": "/dev/xvda", "size": "1Gi",
		}), []string{"raw block device", "on the component"}},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := buildClaim("webservice", mountProps(tc.props), tc.trait)
			wantError(t, err, tc.wants...)
		})
	}
}

// No pod names the claim yet, so the trait reads it among the component's objects.
func TestVolumeTrait_RefusesAGeneratedBlockClaimNoPodNames(t *testing.T) {
	const inline = `apiVersion: v1
kind: PersistentVolumeClaim
metadata: {name: raw}
spec:
  accessModes: [ReadWriteOnce]
  volumeMode: Block
  resources: {requests: {storage: 1Gi}}
---
apiVersion: apps/v1
kind: Deployment
metadata: {name: app}
spec:
  selector: {matchLabels: {app: app}}
  template:
    metadata: {labels: {app: app}}
    spec:
      containers: [{name: app, image: "ghcr.io/org/app:v1"}]
`
	_, err := buildClaim("manifests", map[string]any{"inline": inline},
		claimTrait("data", "raw", map[string]any{"workload": "Deployment/app", "container": "app"}))
	wantError(t, err, `"raw"`, "block device")
}

// Two claims in one Deployment: the first trait sets the strategy and reports it, and the
// second accepts the Recreate it finds.
func TestVolumeTrait_TwoSingleWriterClaims(t *testing.T) {
	trs := []oam.Trait{claimTrait("data", "first", nil), claimTrait("logs", "second", nil)}
	objs, err := buildClaim("webservice", mountProps(nil), trs...)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	dep := mountedDeployment(t, objs)
	if got := dep.Spec.Strategy.Type; got != appsv1.RecreateDeploymentStrategyType {
		t.Errorf("strategy.type = %q, want Recreate", got)
	}
	if got := dep.Spec.Template.Spec.Volumes; len(got) != 2 {
		t.Errorf("volumes = %+v, want both claims", got)
	}
	if got, want := claimFillReports(t, mountProps(nil), trs...), map[string]int{"accessModes": 2, "strategy.type": 1}; !reflect.DeepEqual(got, want) {
		t.Errorf("reported fills = %v, want %v", got, want)
	}
}

func TestVolumeTrait_ReportsOnlyTheFillsItMade(t *testing.T) {
	written := claimTrait("data", "existing", map[string]any{"accessModes": []any{"ReadWriteOnce"}})
	recreate := mountProps(map[string]any{"strategy": map[string]any{"type": "Recreate"}})
	if got := claimFillReports(t, recreate, written); len(got) != 0 {
		t.Errorf("reported fills = %v, want none", got)
	}
}

// claimFillReports counts the builtin defaults the volume traits report, by path, and holds
// each to the ref of its path.
func claimFillReports(t *testing.T, props map[string]any, trs ...oam.Trait) map[string]int {
	t.Helper()
	_, _, prov, err := disruptionTransformer().TransformWithProvenance(
		mountApplication("webservice", props, trs...), oam.TransformContext{Namespace: "default"})
	if err != nil {
		t.Fatalf("TransformWithProvenance: %v", err)
	}
	got := map[string]int{}
	for _, e := range prov.Entries {
		if e.Trait != "volume" || e.Source.Kind != oam.SourceBuiltin {
			continue
		}
		if want := "volume." + e.Path; e.Source.Ref != want {
			t.Errorf("%s ref = %q, want %q", e.Path, e.Source.Ref, want)
		}
		got[e.Path]++
	}
	return got
}
