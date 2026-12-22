package traits_test

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/go-kure/kure/pkg/stack"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin/traits"
)

// The volume trait through the engine (go-kure/launcher#102, work item 4). The webservice is the
// real component type: its pod has one container named after the application ("web").

// allowHostPathPolicy is the policy that lets a hostPath volume through; NoopPolicy refuses it.
type allowHostPathPolicy struct{ oam.NoopPolicy }

func (*allowHostPathPolicy) AllowHostPathVolumes() bool { return true }

// generatePods transforms comp under policy (nil for none) and generates it, and returns the
// pod spec of every Deployment and StatefulSet as "<Kind>/<name>".
func generatePods(t *testing.T, comp oam.Component, policy oam.EnvironmentPolicy, capabilities map[string]oam.CapabilityBinding) (map[string]corev1.PodSpec, error) {
	t.Helper()
	app := &oam.Application{
		APIVersion: oam.SupportedAPIVersion,
		Kind:       "Application",
		Metadata:   oam.Metadata{Name: "pkg", Namespace: "default"},
		Spec:       oam.ApplicationSpec{Components: []oam.Component{comp}},
	}
	ctx := oam.TransformContext{Namespace: "default", Capabilities: capabilities}
	if policy != nil {
		ctx.Policy = policy
	}
	cluster, err := disruptionTransformer().Transform(app, ctx)
	if err != nil {
		return nil, err
	}
	generated, err := oam.GenerateApplications(cluster)
	if err != nil {
		return nil, err
	}
	pods := map[string]corev1.PodSpec{}
	for _, g := range generated {
		for _, o := range g.Objects {
			switch obj := (*o).(type) {
			case *appsv1.Deployment:
				pods["Deployment/"+obj.Name] = obj.Spec.Template.Spec
			case *appsv1.StatefulSet:
				pods["StatefulSet/"+obj.Name] = obj.Spec.Template.Spec
			}
		}
	}
	return pods, nil
}

func volumeTrait(props map[string]any) oam.Trait { return envTrait("volume", props) }

// mountsOf returns the mounts of the named container, init containers included.
func mountsOf(t *testing.T, ps corev1.PodSpec, container string) []corev1.VolumeMount {
	t.Helper()
	for _, c := range append(append([]corev1.Container{}, ps.Containers...), ps.InitContainers...) {
		if c.Name == container {
			return c.VolumeMounts
		}
	}
	t.Fatalf("no container %q in %+v", container, ps)
	return nil
}

func TestVolumeTrait_AddsEachSourceOnceWithItsMount(t *testing.T) {
	for name, tc := range map[string]struct {
		props map[string]any
		check func(t *testing.T, v corev1.Volume)
	}{
		"emptyDir": {
			map[string]any{"name": "scratch", "type": "emptyDir", "mountPath": "/scratch", "sizeLimit": "1Gi", "readOnly": false},
			func(t *testing.T, v corev1.Volume) {
				if v.EmptyDir == nil || v.EmptyDir.SizeLimit == nil || v.EmptyDir.SizeLimit.String() != "1Gi" {
					t.Errorf("source = %+v, want an emptyDir of 1Gi", v.VolumeSource)
				}
			},
		},
		"configMap": {
			map[string]any{"name": "cfg", "type": "configMap", "mountPath": "/etc/cfg", "configMapName": "app-config", "readOnly": true, "subPath": "app.yaml"},
			func(t *testing.T, v corev1.Volume) {
				if v.ConfigMap == nil || v.ConfigMap.Name != "app-config" {
					t.Errorf("source = %+v, want the ConfigMap app-config", v.VolumeSource)
				}
			},
		},
		"secret": {
			map[string]any{"name": "creds", "type": "secret", "mountPath": "/etc/creds", "secretName": "db-creds"},
			func(t *testing.T, v corev1.Volume) {
				if v.Secret == nil || v.Secret.SecretName != "db-creds" {
					t.Errorf("source = %+v, want the Secret db-creds", v.VolumeSource)
				}
			},
		},
		"projected": {
			map[string]any{"name": "bundle", "type": "projected", "mountPath": "/etc/bundle", "projected": map[string]any{
				"sources": []any{map[string]any{"configMap": map[string]any{"name": "app-config"}}},
			}},
			func(t *testing.T, v corev1.Volume) {
				if v.Projected == nil || len(v.Projected.Sources) != 1 || v.Projected.Sources[0].ConfigMap == nil {
					t.Errorf("source = %+v, want a projected ConfigMap source", v.VolumeSource)
				}
			},
		},
	} {
		t.Run(name, func(t *testing.T) {
			pods, err := generatePods(t, webComponent(nil, volumeTrait(tc.props)), nil, nil)
			if err != nil {
				t.Fatalf("transform: %v", err)
			}
			pod := pods["Deployment/web"]
			if len(pod.Volumes) != 1 || pod.Volumes[0].Name != tc.props["name"] {
				t.Fatalf("volumes = %+v, want exactly %q", pod.Volumes, tc.props["name"])
			}
			tc.check(t, pod.Volumes[0])
			mounts := mountsOf(t, pod, "web")
			if len(mounts) != 1 || mounts[0].Name != tc.props["name"] || mounts[0].MountPath != tc.props["mountPath"] {
				t.Errorf("mounts = %+v, want one at %v", mounts, tc.props["mountPath"])
			}
			if tc.props["readOnly"] == true && !mounts[0].ReadOnly {
				t.Error("the mount is not read-only")
			}
			if tc.props["subPath"] != nil && mounts[0].SubPath != tc.props["subPath"] {
				t.Errorf("subPath = %q, want %q", mounts[0].SubPath, tc.props["subPath"])
			}
		})
	}
}

func TestVolumeTrait_MountsTheVolumeInEachNamedContainerOfOnePod(t *testing.T) {
	comp := webComponent(map[string]any{
		"sidecars":       []any{map[string]any{"name": "side", "image": "ghcr.io/org/side:v1"}},
		"initContainers": []any{map[string]any{"name": "prep", "image": "ghcr.io/org/prep:v1"}},
	}, volumeTrait(map[string]any{
		"name": "shared", "type": "emptyDir", "mountPath": "/shared",
		"container": []any{"web", "side", "prep"},
	}))
	pods, err := generatePods(t, comp, nil, nil)
	if err != nil {
		t.Fatalf("transform: %v", err)
	}
	pod := pods["Deployment/web"]
	if len(pod.Volumes) != 1 {
		t.Fatalf("volumes = %+v, want the volume once", pod.Volumes)
	}
	for _, container := range []string{"web", "side", "prep"} {
		if mounts := mountsOf(t, pod, container); len(mounts) != 1 || mounts[0].Name != "shared" || mounts[0].MountPath != "/shared" {
			t.Errorf("container %q mounts = %+v, want one of shared at /shared", container, mounts)
		}
	}
}

func TestVolumeTrait_LeavesTheContainersItDoesNotNameAlone(t *testing.T) {
	comp := webComponent(map[string]any{
		"sidecars": []any{map[string]any{"name": "side", "image": "ghcr.io/org/side:v1"}},
	}, volumeTrait(map[string]any{"name": "scratch", "type": "emptyDir", "mountPath": "/scratch", "container": "side"}))
	pods, err := generatePods(t, comp, nil, nil)
	if err != nil {
		t.Fatalf("transform: %v", err)
	}
	pod := pods["Deployment/web"]
	if got := mountsOf(t, pod, "web"); len(got) != 0 {
		t.Errorf("the main container has mounts %+v, want none", got)
	}
	if got := mountsOf(t, pod, "side"); len(got) != 1 {
		t.Errorf("the sidecar has mounts %+v, want one", got)
	}
}

func TestVolumeTrait_HostPathFollowsThePolicy(t *testing.T) {
	comp := func() oam.Component {
		return webComponent(nil, volumeTrait(map[string]any{"name": "host", "type": "hostPath", "mountPath": "/host", "path": "/var/log"}))
	}
	_, err := generatePods(t, comp(), &oam.NoopPolicy{}, nil)
	var violation *oam.ViolationError
	if err == nil || !errors.As(err, &violation) || violation.Class != oam.RefusalHostPath {
		t.Fatalf("error = %v, want a hostPath policy violation", err)
	}
	pods, err := generatePods(t, comp(), &allowHostPathPolicy{}, nil)
	if err != nil {
		t.Fatalf("transform under a policy that allows hostPath: %v", err)
	}
	if v := pods["Deployment/web"].Volumes; len(v) != 1 || v[0].HostPath == nil || v[0].HostPath.Path != "/var/log" {
		t.Errorf("volumes = %+v, want the hostPath volume", v)
	}
}

func TestVolumeTrait_RefusesAClaimAndAnImageByName(t *testing.T) {
	for name, tc := range map[string]struct {
		props map[string]any
		want  string
	}{
		"a generated claim": {
			map[string]any{"name": "data", "type": "pvc", "mountPath": "/data", "size": "1Gi"},
			"type pvc is not supported in a trait",
		},
		"a referenced claim": {
			map[string]any{"name": "data", "type": "pvc", "mountPath": "/data", "claimName": "existing"},
			"type pvc is not supported in a trait",
		},
		"a block device": {
			map[string]any{"name": "data", "type": "pvc", "devicePath": "/dev/xvda", "volumeMode": "Block", "claimName": "existing"},
			"type pvc is not supported in a trait",
		},
		"an image": {
			map[string]any{"name": "tools", "type": "image", "mountPath": "/tools", "image": map[string]any{"reference": "ghcr.io/org/tools:v1"}},
			"type image is not supported in a trait",
		},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := generatePods(t, webComponent(nil, volumeTrait(tc.props)), nil, nil)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestVolumeTrait_RefusesARepeatedVolumeName(t *testing.T) {
	for name, comp := range map[string]oam.Component{
		"the component's own volume": webComponent(
			map[string]any{"volumes": []any{map[string]any{"name": "data", "type": "emptyDir", "mountPath": "/a"}}},
			volumeTrait(map[string]any{"name": "data", "type": "emptyDir", "mountPath": "/b"}),
		),
		"an earlier volume trait": webComponent(nil,
			volumeTrait(map[string]any{"name": "data", "type": "emptyDir", "mountPath": "/a"}),
			volumeTrait(map[string]any{"name": "data", "type": "emptyDir", "mountPath": "/b"}),
		),
	} {
		t.Run(name, func(t *testing.T) {
			_, err := generatePods(t, comp, nil, nil)
			if err == nil || !strings.Contains(err.Error(), `volume "data" already exists on the workload`) {
				t.Fatalf("error = %v, want the repeated volume refused", err)
			}
		})
	}
}

func TestVolumeTrait_RefusesARepeatedMountPath(t *testing.T) {
	for name, comp := range map[string]oam.Component{
		"the component's own mount": webComponent(
			map[string]any{"volumes": []any{map[string]any{"name": "data", "type": "emptyDir", "mountPath": "/data"}}},
			volumeTrait(map[string]any{"name": "other", "type": "emptyDir", "mountPath": "/data"}),
		),
		"an earlier volume trait": webComponent(nil,
			volumeTrait(map[string]any{"name": "one", "type": "emptyDir", "mountPath": "/data"}),
			volumeTrait(map[string]any{"name": "two", "type": "emptyDir", "mountPath": "/data"}),
		),
		"a sidecar of the pod": webComponent(
			map[string]any{"sidecars": []any{map[string]any{"name": "side", "image": "ghcr.io/org/side:v1", "volumeMounts": []any{map[string]any{"name": "x", "mountPath": "/data"}}}}},
			volumeTrait(map[string]any{"name": "other", "type": "emptyDir", "mountPath": "/data", "container": "side"}),
		),
	} {
		t.Run(name, func(t *testing.T) {
			_, err := generatePods(t, comp, nil, nil)
			if err == nil || !strings.Contains(err.Error(), `mountPath "/data" is already used`) {
				t.Fatalf("error = %v, want the repeated mount path refused", err)
			}
		})
	}
}

// A mount path is checked in each container the trait names, not in the first one only: the same
// path is free in the main container and used in the sidecar.
func TestVolumeTrait_ChecksTheMountPathOfEveryNamedContainer(t *testing.T) {
	comp := webComponent(map[string]any{
		"sidecars": []any{map[string]any{"name": "side", "image": "ghcr.io/org/side:v1", "volumeMounts": []any{map[string]any{"name": "x", "mountPath": "/data"}}}},
	}, volumeTrait(map[string]any{"name": "other", "type": "emptyDir", "mountPath": "/data", "container": []any{"web", "side"}}))
	if _, err := generatePods(t, comp, nil, nil); err == nil || !strings.Contains(err.Error(), `container "side"`) {
		t.Fatalf("error = %v, want the sidecar's mount path refused, naming it", err)
	}
}

func TestVolumeTrait_RefusesABidirectionalMountOnAContainerThatIsNotPrivileged(t *testing.T) {
	_, err := generatePods(t, webComponent(nil, volumeTrait(map[string]any{
		"name": "host", "type": "emptyDir", "mountPath": "/host", "mountPropagation": "Bidirectional",
	})), nil, nil)
	if err == nil || !strings.Contains(err.Error(), "Bidirectional is available only to a container with securityContext.privileged: true") {
		t.Fatalf("error = %v, want the Bidirectional refusal", err)
	}
}

func TestVolumeTrait_RefusesANameTakenByAClaimTemplateOfTheTargetStatefulSet(t *testing.T) {
	statefulset := func(volumeName string) oam.Component {
		return oam.Component{
			Name: "db", Type: "statefulset",
			Properties: rawStatefulsetProps("db", "ghcr.io/org/db:v1", map[string]any{
				"serviceName":          "db-headless",
				"volumeClaimTemplates": []any{rawClaimTemplate("data", "1Gi")},
			}),
			Traits: []oam.Trait{volumeTrait(map[string]any{
				"name": volumeName, "type": "emptyDir", "mountPath": "/scratch", "workload": "StatefulSet/db", "container": "app",
			})},
		}
	}
	_, err := generatePods(t, statefulset("data"), nil, nil)
	if err == nil || !strings.Contains(err.Error(), `volume "data" already exists on the workload as a claim template of StatefulSet "db"`) {
		t.Fatalf("error = %v, want the claim template refusal", err)
	}
	pods, err := generatePods(t, statefulset("scratch"), nil, nil)
	if err != nil {
		t.Fatalf("a volume the claim templates do not name: %v", err)
	}
	if v := pods["StatefulSet/db"].Volumes; len(v) != 1 || v[0].Name != "scratch" {
		t.Errorf("volumes = %+v, want the one volume", v)
	}
}

// The claim template check reads the StatefulSet the trait writes to, never another one the
// component also generates.
func TestVolumeTrait_AClaimTemplateOfAnotherStatefulSetDoesNotBlockIt(t *testing.T) {
	statefulset := func(name string) client.Object {
		return &appsv1.StatefulSet{
			ObjectMeta: metav1.ObjectMeta{Name: name},
			Spec: appsv1.StatefulSetSpec{
				Template:             corev1.PodTemplateSpec{Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: "app"}}}},
				VolumeClaimTemplates: []corev1.PersistentVolumeClaim{{ObjectMeta: metav1.ObjectMeta{Name: "data"}}},
			},
		}
	}
	apply := func(workload string) error {
		cfg := &stubObjectsConfig{objects: []client.Object{statefulset("first"), statefulset("second")}}
		cfg.objects[1].(*appsv1.StatefulSet).Spec.VolumeClaimTemplates = nil
		app := stack.NewApplication("pair", "default", cfg)
		if err := (&traits.VolumeHandler{}).Apply(&oam.Trait{Type: "volume", Properties: map[string]any{
			"name": "data", "type": "emptyDir", "mountPath": "/data", "workload": workload, "container": "app",
		}}, app, newBundle()); err != nil {
			return err
		}
		_, err := app.Config.Generate(app)
		return err
	}
	if err := apply("StatefulSet/second"); err != nil {
		t.Errorf("the target holds no claim template of that name, but the trait was refused: %v", err)
	}
	if err := apply("StatefulSet/first"); err == nil || !strings.Contains(err.Error(), "as a claim template of StatefulSet") {
		t.Errorf("error = %v, want the target's own claim template refused", err)
	}
}

func TestVolumeTrait_RefusesAStrayKeyFromARendering(t *testing.T) {
	_, err := generatePods(t,
		webComponent(nil, volumeTrait(map[string]any{"name": "scratch", "type": "emptyDir"})), nil,
		map[string]oam.CapabilityBinding{"volume": {Rendering: map[string]any{
			"mountPath": "/scratch", "emptyDir": map[string]any{"medium": "Memory", "stray": true},
		}}})
	if err == nil || !strings.Contains(err.Error(), "stray") {
		t.Fatalf("error = %v, want the stray key refused by name", err)
	}
}

func TestVolumeTrait_TakesMountPathFromARendering(t *testing.T) {
	pods, err := generatePods(t,
		webComponent(nil, volumeTrait(map[string]any{"name": "scratch", "type": "emptyDir"})), nil,
		map[string]oam.CapabilityBinding{"volume": {Rendering: map[string]any{"mountPath": "/scratch"}}})
	if err != nil {
		t.Fatalf("transform: %v", err)
	}
	if got := mountsOf(t, pods["Deployment/web"], "web"); len(got) != 1 || got[0].MountPath != "/scratch" {
		t.Errorf("mounts = %+v, want one at /scratch", got)
	}
}

// A null counts as absent, so a rendering that holds a declared key as null is not read as a
// key the source does not take.
func TestVolumeTrait_ReadsANullPropertyAsAbsent(t *testing.T) {
	pods, err := generatePods(t, webComponent(nil, volumeTrait(map[string]any{
		"name": "scratch", "type": "emptyDir", "mountPath": "/scratch", "secretName": nil, "readOnly": nil,
	})), nil, nil)
	if err != nil {
		t.Fatalf("transform: %v", err)
	}
	if got := mountsOf(t, pods["Deployment/web"], "web"); len(got) != 1 || got[0].MountPath != "/scratch" {
		t.Errorf("mounts = %+v, want one at /scratch", got)
	}
}

// A typed nil a rendering holds is null too: the capability checks read it so.
func TestVolumeTrait_ReadsATypedNilFromARenderingAsAbsent(t *testing.T) {
	pods, err := generatePods(t,
		webComponent(nil, volumeTrait(map[string]any{"name": "scratch", "type": "emptyDir"})), nil,
		map[string]oam.CapabilityBinding{"volume": {Rendering: map[string]any{
			"mountPath": "/scratch", "secret": map[string]any(nil), "container": []string(nil),
		}}})
	if err != nil {
		t.Fatalf("transform: %v", err)
	}
	if got := mountsOf(t, pods["Deployment/web"], "web"); len(got) != 1 || got[0].MountPath != "/scratch" {
		t.Errorf("mounts = %+v, want one at /scratch", got)
	}
}

func TestVolumeTrait_RefusesAMissingMountPathByName(t *testing.T) {
	_, err := generatePods(t, webComponent(nil, volumeTrait(map[string]any{"name": "scratch", "type": "emptyDir"})), nil, nil)
	if err == nil || !strings.Contains(err.Error(), "mountPath") {
		t.Fatalf("error = %v, want the missing mountPath named", err)
	}
}

func TestVolumeTrait_RefusesAnUnknownProperty(t *testing.T) {
	_, err := generatePods(t, webComponent(nil, volumeTrait(map[string]any{
		"name": "scratch", "type": "emptyDir", "mountPath": "/scratch", "mountpath": "/typo",
	})), nil, nil)
	if err == nil || !strings.Contains(err.Error(), "mountpath") {
		t.Fatalf("error = %v, want the unknown property named", err)
	}
}

func TestVolumeTrait_RefusesAComponentWithNoWorkload(t *testing.T) {
	_, err := generatePods(t, chartComponent("cm", "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: cm\n",
		volumeTrait(map[string]any{"name": "scratch", "type": "emptyDir", "mountPath": "/scratch"}),
	), nil, nil)
	if err == nil || !strings.Contains(err.Error(), "generates no workload") {
		t.Fatalf("error = %v, want the no-workload refusal", err)
	}
}

// The schema carries the entry's own keys, the flat source keys the component's schema leaves
// open, the keys of a claim (declared so they reach the refusal), and the two target fields.
func TestVolumeTrait_PublishesTheEntryAndTheTargetFields(t *testing.T) {
	props := (&traits.VolumeHandler{}).PropertySchema()
	for _, key := range []string{"name", "type", "mountPath", "readOnly", "subPath", "path", "sizeLimit", "configMapName", "secretName", "projected", "workload", "container", "size", "claimName"} {
		if _, ok := props[key]; !ok {
			t.Errorf("no %s property", key)
		}
	}
	// mountPath is required too, but Apply checks it after the refusal of a claim, so the
	// schema does not mark it: a block-device claim has no mountPath and must reach its refusal.
	if !props["name"].Required || props["mountPath"].Required {
		t.Error("name must be required, and mountPath checked in Apply")
	}
	if got, want := props["type"].BoundedBy, []oam.RefusalClass{oam.RefusalHostPath}; !reflect.DeepEqual(got, want) {
		t.Errorf("type bounds = %v, want %v", got, want)
	}
	if got, want := props["ephemeral"].BoundedBy, []oam.RefusalClass{oam.RefusalStorageMaximum}; !reflect.DeepEqual(got, want) {
		t.Errorf("ephemeral bounds = %v, want %v", got, want)
	}
}
