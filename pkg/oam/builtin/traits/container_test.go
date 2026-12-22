package traits_test

import (
	"errors"
	"slices"
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin/traits"
)

// The sidecar and init-container traits through the engine (go-kure/launcher#102, work
// item 5). The webservice is the real component type; the chart cases use a manifests
// source that yields the typed objects a chart would render, as the target tests do.

const cronJobOnly = `apiVersion: batch/v1
kind: CronJob
metadata:
  name: nightly
spec:
  schedule: "0 2 * * *"
  jobTemplate:
    spec:
      template:
        spec:
          restartPolicy: Never
          containers:
          - name: run
            image: ghcr.io/org/run:v1
`

const barePod = `apiVersion: v1
kind: Pod
metadata:
  name: solo
spec:
  containers:
  - name: main
    image: ghcr.io/org/main:v1
`

const configMapOnly = `apiVersion: v1
kind: ConfigMap
metadata:
  name: settings
data:
  k: v
`

// buildPods transforms comp under policy (nil for none) and generates it, and returns the pod
// of every workload as "<Kind>/<name>".
func buildPods(t *testing.T, comp oam.Component, policy oam.EnvironmentPolicy) (map[string]*corev1.PodSpec, error) {
	t.Helper()
	app := &oam.Application{
		APIVersion: oam.SupportedAPIVersion,
		Kind:       "Application",
		Metadata:   oam.Metadata{Name: "pkg", Namespace: "default"},
		Spec:       oam.ApplicationSpec{Components: []oam.Component{comp}},
	}
	cluster, err := disruptionTransformer().Transform(app, oam.TransformContext{Namespace: "default", Policy: policy})
	if err != nil {
		return nil, err
	}
	generated, err := oam.GenerateApplications(cluster)
	if err != nil {
		return nil, err
	}
	pods := map[string]*corev1.PodSpec{}
	for _, g := range generated {
		for _, o := range g.Objects {
			switch w := (*o).(type) {
			case *appsv1.Deployment:
				pods["Deployment/"+w.Name] = &w.Spec.Template.Spec
			case *batchv1.Job:
				pods["Job/"+w.Name] = &w.Spec.Template.Spec
			case *batchv1.CronJob:
				pods["CronJob/"+w.Name] = &w.Spec.JobTemplate.Spec.Template.Spec
			case *corev1.Pod:
				pods["Pod/"+w.Name] = &w.Spec
			}
		}
	}
	return pods, nil
}

func sidecarTrait(props map[string]any) oam.Trait {
	p := map[string]any{"name": "shipper", "image": "ghcr.io/org/shipper:v1"}
	for k, v := range props {
		p[k] = v
	}
	return oam.Trait{Type: "sidecar", Properties: p}
}

func initTrait(props map[string]any) oam.Trait {
	p := map[string]any{"name": "setup", "image": "ghcr.io/org/setup:v1"}
	for k, v := range props {
		p[k] = v
	}
	return oam.Trait{Type: "init-container", Properties: p}
}

func containerNamed(list []corev1.Container, name string) *corev1.Container {
	for i := range list {
		if list[i].Name == name {
			return &list[i]
		}
	}
	return nil
}

// wantRefusal checks err is non-nil and holds every part.
func wantRefusal(t *testing.T, err error, parts ...string) {
	t.Helper()
	if err == nil {
		t.Fatalf("accepted; want a refusal naming %q", parts)
	}
	for _, part := range parts {
		if !strings.Contains(err.Error(), part) {
			t.Errorf("error %q does not contain %q", err, part)
		}
	}
}

func wantClass(t *testing.T, err error, class oam.RefusalClass) {
	t.Helper()
	var v *oam.ViolationError
	if !errors.As(err, &v) || v.Class != class {
		t.Fatalf("error %v is not a ViolationError of class %q: %#v", err, class, v)
	}
}

// blockAndScratch declares a raw block device and an emptyDir on a webservice.
func blockAndScratch() map[string]any {
	return map[string]any{"volumes": []any{
		map[string]any{"name": "raw", "type": "pvc", "size": "1Gi", "volumeMode": "Block", "devicePath": "/dev/xvda"},
		map[string]any{"name": "scratch", "type": "emptyDir", "mountPath": "/scratch"},
	}}
}

func TestSidecar_IsAddedToTheOnlyWorkload(t *testing.T) {
	pods, err := buildPods(t, webComponent(nil, sidecarTrait(map[string]any{
		"command": []any{"ship"}, "args": []any{"--all"}, "env": []any{map[string]any{"name": "MODE", "value": "fast"}},
	})), nil)
	if err != nil {
		t.Fatalf("transform: %v", err)
	}
	ps := pods["Deployment/web"]
	if got := len(ps.Containers); got != 2 || ps.Containers[0].Name != "web" || ps.Containers[1].Name != "shipper" {
		t.Fatalf("containers = %v, want [web shipper]", ps.Containers)
	}
	c := ps.Containers[1]
	if c.Image != "ghcr.io/org/shipper:v1" || !slices.Equal(c.Command, []string{"ship"}) || !slices.Equal(c.Args, []string{"--all"}) || len(c.Env) != 1 {
		t.Errorf("the sidecar is not the entry written: %#v", c)
	}
	if len(ps.InitContainers) != 0 {
		t.Errorf("init containers = %v, want none", ps.InitContainers)
	}
}

// The container is built as the component builds a sidecar: the intrinsic requests and the
// memory limit are there, and nothing the policy would default.
func TestSidecar_IsBuiltWithTheComponentsOwnFills(t *testing.T) {
	pods, err := buildPods(t, webComponent(nil, sidecarTrait(nil)), nil)
	if err != nil {
		t.Fatalf("transform: %v", err)
	}
	c := containerNamed(pods["Deployment/web"].Containers, "shipper")
	if c.Resources.Requests.Cpu().IsZero() || c.Resources.Requests.Memory().IsZero() || c.Resources.Limits.Memory().IsZero() {
		t.Errorf("resources = %#v, want the component's intrinsic requests and memory limit", c.Resources)
	}
	if _, ok := c.Resources.Limits[corev1.ResourceCPU]; ok {
		t.Errorf("cpu limit = %v, want none: a trait applies no policy default", c.Resources.Limits.Cpu())
	}
}

func TestSidecar_NamesTheWorkloadOfAChart(t *testing.T) {
	pods, err := buildPods(t, chartComponent("store", deploymentAndJob, sidecarTrait(map[string]any{"workload": "Deployment/store-api"})), nil)
	if err != nil {
		t.Fatalf("transform: %v", err)
	}
	if containerNamed(pods["Deployment/store-api"].Containers, "shipper") == nil {
		t.Error("the Deployment did not get the sidecar")
	}
	if containerNamed(pods["Job/store-migrate"].Containers, "shipper") != nil {
		t.Error("the Job got the sidecar it was not named for")
	}
}

func TestSidecar_BareChartNeedsAWorkloadName(t *testing.T) {
	_, err := buildPods(t, chartComponent("store", deploymentAndJob, sidecarTrait(nil)), nil)
	wantRefusal(t, err, `sidecar: component "store" builds 2 workloads (Deployment/store-api, Job/store-migrate); set workload to one of them`)
	_, err = buildPods(t, chartComponent("store", deploymentAndJob, sidecarTrait(map[string]any{"workload": "Deployment/store-gone"})), nil)
	wantRefusal(t, err, `component "store" has no workload Deployment/store-gone; it has Deployment/store-api, Job/store-migrate`)
}

func TestSidecar_APodTakesARegularSidecar(t *testing.T) {
	pods, err := buildPods(t, chartComponent("solo", barePod, sidecarTrait(nil)), nil)
	if err != nil {
		t.Fatalf("transform: %v", err)
	}
	if containerNamed(pods["Pod/solo"].Containers, "shipper") == nil {
		t.Error("the Pod did not get the sidecar")
	}
}

// A regular container that never exits keeps a Job from completing, and the trait cannot know
// whether the image exits.
func TestSidecar_AJobOrACronJobRefusesARegularSidecar(t *testing.T) {
	_, err := buildPods(t, chartComponent("store", deploymentAndJob, sidecarTrait(map[string]any{"workload": "Job/store-migrate"})), nil)
	wantRefusal(t, err, "sidecar:", "Job/store-migrate", "keeps a Job from completing", "init-container", "restartPolicy: Always")
	_, err = buildPods(t, chartComponent("nightly", cronJobOnly, sidecarTrait(nil)), nil)
	wantRefusal(t, err, "sidecar:", "CronJob/nightly", "keeps a Job from completing")
}

func TestSidecar_AListOfWorkloadsRefusesOnTheJobAndWritesNothing(t *testing.T) {
	_, err := buildPods(t, chartComponent("store", deploymentAndJob,
		sidecarTrait(map[string]any{"workload": []any{"Deployment/store-api", "Job/store-migrate"}})), nil)
	wantRefusal(t, err, "Job/store-migrate")
}

func TestInitContainer_NativeSidecarWithProbesAndPorts(t *testing.T) {
	pods, err := buildPods(t, webComponent(nil, initTrait(map[string]any{
		"name": "mesh", "image": "ghcr.io/org/mesh:v1", "restartPolicy": "Always",
		"ports":  []any{map[string]any{"name": "admin", "containerPort": 15000}},
		"probes": map[string]any{"readiness": map[string]any{"httpGet": map[string]any{"path": "/ready", "port": "admin"}}},
	})), nil)
	if err != nil {
		t.Fatalf("transform: %v", err)
	}
	ps := pods["Deployment/web"]
	c := containerNamed(ps.InitContainers, "mesh")
	if c == nil {
		t.Fatalf("init containers = %v, want mesh", ps.InitContainers)
	}
	if c.RestartPolicy == nil || *c.RestartPolicy != corev1.ContainerRestartPolicyAlways {
		t.Errorf("restartPolicy = %v, want Always", c.RestartPolicy)
	}
	if c.ReadinessProbe == nil || len(c.Ports) != 1 || c.Ports[0].Name != "admin" {
		t.Errorf("the native sidecar has probe %v and ports %v, want the readiness probe and the admin port", c.ReadinessProbe, c.Ports)
	}
	if len(ps.Containers) != 1 {
		t.Errorf("containers = %v, want only the main one", ps.Containers)
	}
}

func TestInitContainer_RegularOneRunsFirstOnAnyKind(t *testing.T) {
	pods, err := buildPods(t, webComponent(nil, initTrait(nil)), nil)
	if err != nil {
		t.Fatalf("transform: %v", err)
	}
	c := containerNamed(pods["Deployment/web"].InitContainers, "setup")
	if c == nil || c.RestartPolicy != nil {
		t.Fatalf("init containers = %v, want a regular setup", pods["Deployment/web"].InitContainers)
	}
	// A Job takes a regular one and a native sidecar.
	for _, props := range []map[string]any{nil, {"restartPolicy": "Always"}} {
		pods, err = buildPods(t, chartComponent("store", deploymentAndJob, initTrait(mergeProps(props, map[string]any{"workload": "Job/store-migrate"}))), nil)
		if err != nil {
			t.Fatalf("a Job refused an init container %v: %v", props, err)
		}
		if containerNamed(pods["Job/store-migrate"].InitContainers, "setup") == nil {
			t.Errorf("the Job did not get the init container %v", props)
		}
		if len(pods["Deployment/store-api"].InitContainers) != 0 {
			t.Error("the Deployment got an init container it was not named for")
		}
	}
}

func mergeProps(a, b map[string]any) map[string]any {
	out := map[string]any{}
	for k, v := range a {
		out[k] = v
	}
	for k, v := range b {
		out[k] = v
	}
	return out
}

func TestInitContainer_GoesToEveryWorkloadNamed(t *testing.T) {
	pods, err := buildPods(t, chartComponent("store", deploymentAndJob,
		initTrait(map[string]any{"workload": []any{"Deployment/store-api", "Job/store-migrate"}})), nil)
	if err != nil {
		t.Fatalf("transform: %v", err)
	}
	for _, w := range []string{"Deployment/store-api", "Job/store-migrate"} {
		if containerNamed(pods[w].InitContainers, "setup") == nil {
			t.Errorf("%s did not get the init container", w)
		}
	}
}

func TestInitContainer_PortsNeedTheNativeForm(t *testing.T) {
	_, err := buildPods(t, webComponent(nil, initTrait(map[string]any{"ports": []any{map[string]any{"name": "admin", "containerPort": 15000}}})), nil)
	wantRefusal(t, err, "init-container:", "ports", "not restartable")
}

func TestContainerTraits_NoWorkloadIsRefused(t *testing.T) {
	for _, tr := range []oam.Trait{sidecarTrait(nil), initTrait(nil)} {
		_, err := buildPods(t, chartComponent("settings", configMapOnly, tr), nil)
		wantRefusal(t, err, tr.Type+`: component "settings" generates no workload`)
	}
}

func TestContainerTraits_ContainerIsNotAProperty(t *testing.T) {
	for _, tr := range []oam.Trait{sidecarTrait(map[string]any{"container": "web"}), initTrait(map[string]any{"container": "web"})} {
		_, err := buildPods(t, webComponent(nil, tr), nil)
		wantRefusal(t, err, tr.Type+`: unknown property "container"`)
	}
}

func TestContainerTraits_TheEntryIsHeldToTheComponentsOwnRules(t *testing.T) {
	for _, tc := range []struct {
		name  string
		props map[string]any
		want  string
	}{
		{"an unknown key", map[string]any{"bogus": 1}, `unknown property "bogus"`},
		{"a bad container name", map[string]any{"name": "Not_A_Name"}, "Not_A_Name"},
		{"a repeated port name", map[string]any{"ports": []any{
			map[string]any{"name": "a", "containerPort": 1}, map[string]any{"name": "a", "containerPort": 2}}}, `"a"`},
		{"a probe naming a port it does not declare", map[string]any{
			"probes": map[string]any{"readiness": map[string]any{"httpGet": map[string]any{"path": "/", "port": "nope"}}}}, "nope"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := buildPods(t, webComponent(nil, sidecarTrait(tc.props)), nil)
			wantRefusal(t, err, "sidecar:", tc.want)
		})
	}
}

func TestContainerTraits_ANameInThePodIsRefused(t *testing.T) {
	ownSidecar := map[string]any{"sidecars": []any{map[string]any{"name": "proxy", "image": "ghcr.io/org/proxy:v1"}}}
	for _, tc := range []struct {
		name string
		comp oam.Component
		want string
	}{
		{"the main container", webComponent(nil, sidecarTrait(map[string]any{"name": "web"})), `container name "web" is also used by`},
		{"a sidecar of the component", webComponent(ownSidecar, sidecarTrait(map[string]any{"name": "proxy"})), `container name "proxy" is also used by`},
		{"an init container of the component", webComponent(map[string]any{"initContainers": []any{
			map[string]any{"name": "setup", "image": "ghcr.io/org/setup:v1"}}}, sidecarTrait(map[string]any{"name": "setup"})), `container name "setup" is also used by`},
		{"a container of a chart", chartComponent("store", deploymentAndJob, sidecarTrait(map[string]any{"name": "api", "workload": "Deployment/store-api"})), `container name "api" is also used by`},
		{"an earlier trait", webComponent(nil, sidecarTrait(nil), sidecarTrait(nil)), `container name "shipper" is also used by`},
		{"an init container of an earlier trait", webComponent(nil, initTrait(nil), initTrait(nil)), `container name "setup" is also used by`},
		{"a sidecar by an init container trait", webComponent(nil, sidecarTrait(map[string]any{"name": "same"}), initTrait(map[string]any{"name": "same"})), `container name "same" is also used by`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := buildPods(t, tc.comp, nil)
			wantRefusal(t, err, tc.want)
		})
	}
}

func TestContainerTraits_APortNameInThePodIsRefused(t *testing.T) {
	ownSidecar := map[string]any{"sidecars": []any{map[string]any{"name": "proxy", "image": "ghcr.io/org/proxy:v1",
		"ports": []any{map[string]any{"name": "metrics", "containerPort": 9100}}}}}
	metrics := map[string]any{"ports": []any{map[string]any{"name": "metrics", "containerPort": 9101}}}
	_, err := buildPods(t, webComponent(ownSidecar, sidecarTrait(metrics)), nil)
	wantRefusal(t, err, `port name "metrics" is also declared by container "proxy"`)
	// A native sidecar's port counts too, and so does an earlier trait's.
	native := mergeProps(metrics, map[string]any{"restartPolicy": "Always", "name": "mesh"})
	_, err = buildPods(t, webComponent(nil, sidecarTrait(metrics), initTrait(native)), nil)
	wantRefusal(t, err, `port name "metrics" is also declared by container "shipper"`)
	// A port an earlier init-container trait declared is read too, whichever list it sits in.
	_, err = buildPods(t, webComponent(nil, initTrait(native), sidecarTrait(metrics)), nil)
	wantRefusal(t, err, `port name "metrics" is also declared by container "mesh"`)
	// A different name is fine.
	if _, err := buildPods(t, webComponent(ownSidecar, sidecarTrait(map[string]any{"ports": []any{map[string]any{"name": "other", "containerPort": 9102}}})), nil); err != nil {
		t.Errorf("a port name the pod does not have was refused: %v", err)
	}
}

func TestContainerTraits_VolumeModesAreCheckedAgainstThePod(t *testing.T) {
	mount := func(name string) map[string]any {
		return map[string]any{"volumeMounts": []any{map[string]any{"name": name, "mountPath": "/data"}}}
	}
	device := func(name string) map[string]any {
		return map[string]any{"volumeDevices": []any{map[string]any{"name": name, "devicePath": "/dev/xvdb"}}}
	}
	for _, tc := range []struct {
		name  string
		props map[string]any
		want  string // "" is accepted
	}{
		{"a filesystem volume mounted", mount("scratch"), ""},
		{"a block device attached", device("raw"), ""},
		{"a volume a later trait adds", mount("added-later"), ""},
		{"a block device mounted", mount("raw"), `volume "raw" is a Block volume and has no filesystem to mount`},
		{"a filesystem volume attached as a device", device("scratch"), `volume "scratch" is not a Block volume`},
		{"a device no volume declares", device("nowhere"), `volume "nowhere" is not declared`},
	} {
		for _, tr := range []func(map[string]any) oam.Trait{sidecarTrait, initTrait} {
			name := tc.name + " by " + tr(nil).Type
			t.Run(name, func(t *testing.T) {
				_, err := buildPods(t, webComponent(blockAndScratch(), tr(tc.props)), nil)
				if tc.want == "" {
					if err != nil {
						t.Fatalf("refused: %v", err)
					}
					return
				}
				wantRefusal(t, err, tc.want)
			})
		}
	}
}

func TestContainerTraits_ARawBlockDeviceIsNotReadAsAFilesystem(t *testing.T) {
	comp := webComponent(blockAndScratch(), sidecarTrait(map[string]any{
		"volumeMounts": []any{map[string]any{"name": "raw", "mountPath": "/raw"}}}))
	_, err := buildPods(t, comp, nil)
	wantRefusal(t, err, "sidecar:", "Deployment/web", `volume "raw" is a Block volume`)
}

func TestContainerTraits_FileKeyRefAndUnlimitedAreRefusedByName(t *testing.T) {
	fileKey := []any{map[string]any{"name": "TOKEN", "valueFrom": map[string]any{"fileKeyRef": map[string]any{"volumeName": "scratch", "path": "env", "key": "TOKEN"}}}}
	for _, tr := range []func(map[string]any) oam.Trait{sidecarTrait, initTrait} {
		typ := tr(nil).Type
		t.Run(typ+" fileKeyRef", func(t *testing.T) {
			_, err := buildPods(t, webComponent(blockAndScratch(), tr(map[string]any{"env": fileKey})), nil)
			wantRefusal(t, err, typ+":", "fileKeyRef is not supported in a trait")
		})
		for _, res := range []string{"cpu", "memory"} {
			t.Run(typ+" unlimited "+res, func(t *testing.T) {
				_, err := buildPods(t, webComponent(nil, tr(map[string]any{"resources": map[string]any{"limits": map[string]any{res: "unlimited"}}})), nil)
				wantRefusal(t, err, typ+":", `"unlimited" is not supported in a trait`, "set it on the component")
			})
		}
	}
}

func TestContainerTraits_ThePropertiesDeclareAWorkloadAndNoContainer(t *testing.T) {
	for name, h := range map[string]interface {
		PropertySchema() map[string]oam.PropertySchema
	}{"sidecar": &traits.SidecarHandler{}, "init-container": &traits.InitContainerHandler{}} {
		props := h.PropertySchema()
		if _, ok := props["workload"]; !ok {
			t.Errorf("%s declares no workload", name)
		}
		if _, ok := props["container"]; ok {
			t.Errorf("%s declares a container property", name)
		}
		if !props["image"].Required || !props["name"].Required {
			t.Errorf("%s: name and image must be required", name)
		}
	}
	if _, ok := (&traits.InitContainerHandler{}).PropertySchema()["restartPolicy"]; !ok {
		t.Error("init-container declares no restartPolicy")
	}
	if _, ok := (&traits.SidecarHandler{}).PropertySchema()["restartPolicy"]; ok {
		t.Error("sidecar declares a restartPolicy")
	}
}

// The pod check holds what a trait added to the environment policy, and names the trait.
func TestContainerTraits_ThePodCheckHoldsTheContainerToThePolicy(t *testing.T) {
	yes := map[string]any{"privileged": true}
	for _, tr := range []func(map[string]any) oam.Trait{sidecarTrait, initTrait} {
		typ := tr(nil).Type
		t.Run(typ+" registry", func(t *testing.T) {
			_, err := buildPods(t, webComponent(map[string]any{"image": "ghcr.io/org/web:v1"}, tr(map[string]any{"image": "evil.example/shipper:1"})), &podCheckPolicy{})
			wantRefusal(t, err, `trait "`+typ+`"`, "evil.example")
			wantClass(t, err, oam.RefusalRegistry)
		})
		t.Run(typ+" privileged", func(t *testing.T) {
			_, err := buildPods(t, webComponent(nil, tr(map[string]any{"securityContext": yes})), &podCheckPolicy{})
			wantRefusal(t, err, `trait "`+typ+`"`, "privileged")
			wantClass(t, err, oam.RefusalPrivileged)
		})
		t.Run(typ+" resource maximum", func(t *testing.T) {
			_, err := buildPods(t, webComponent(nil, tr(map[string]any{"resources": map[string]any{"limits": map[string]any{"cpu": "4"}}})), &maxCPUPolicy{})
			wantRefusal(t, err, `trait "`+typ+`"`)
			wantClass(t, err, oam.RefusalResourceMaximum)
		})
		t.Run(typ+" within the policy", func(t *testing.T) {
			if _, err := buildPods(t, webComponent(nil, tr(map[string]any{"resources": map[string]any{"limits": map[string]any{"cpu": "500m"}}})), &maxCPUPolicy{}); err != nil {
				t.Fatalf("refused a container within the maximum: %v", err)
			}
		})
	}
}

type maxCPUPolicy struct{ oam.NoopPolicy }

func (*maxCPUPolicy) MaxCPU() string { return "1" }

// levelPolicy holds an image reference to a level the component's parse holds its own to.
type levelPolicy struct {
	oam.NoopPolicy
	level oam.ImageReferenceLevel
}

func (p *levelPolicy) ImageReferenceLevel() oam.ImageReferenceLevel { return p.level }

func TestContainerTraits_TheImageIsHeldToThePolicysReferenceLevel(t *testing.T) {
	for _, tr := range []func(map[string]any) oam.Trait{sidecarTrait, initTrait} {
		typ := tr(nil).Type
		for _, tc := range []struct {
			name  string
			level oam.ImageReferenceLevel
			image string
			ok    bool
		}{
			{"the default level is tagged: a tag passes", "", "ghcr.io/org/x:v1", true},
			{"the default level is tagged: no tag is refused", "", "ghcr.io/org/x", false},
			{"any takes no tag", oam.ImageLevelAny, "ghcr.io/org/x", true},
			{"digest refuses a tag", oam.ImageLevelDigest, "ghcr.io/org/x:v1", false},
			{"digest takes a digest", oam.ImageLevelDigest, "ghcr.io/org/x@sha256:" + strings.Repeat("a", 64), true},
		} {
			t.Run(typ+" "+tc.name, func(t *testing.T) {
				// The main container meets the level at the component's parse, so it carries a digest.
				main := map[string]any{"image": "ghcr.io/org/web@sha256:" + strings.Repeat("b", 64)}
				_, err := buildPods(t, webComponent(main, tr(map[string]any{"image": tc.image})), &levelPolicy{level: tc.level})
				if tc.ok {
					if err != nil {
						t.Fatalf("refused: %v", err)
					}
					return
				}
				wantRefusal(t, err, `trait "`+typ+`"`, "image", tc.image)
			})
		}
	}
}

// A container of the component's own `sidecars` is held to the same level at parse, so the
// trait's refusal is the one the component gives.
func TestContainerTraits_TheComponentsOwnSidecarMeetsTheSameLevel(t *testing.T) {
	main := map[string]any{"image": "ghcr.io/org/web@sha256:" + strings.Repeat("b", 64)}
	own := mergeProps(main, map[string]any{"sidecars": []any{map[string]any{"name": "shipper", "image": "ghcr.io/org/shipper:v1"}}})
	if _, err := buildPods(t, webComponent(main), &levelPolicy{level: oam.ImageLevelDigest}); err != nil {
		t.Fatalf("the control, a webservice whose image is a digest, was refused: %v", err)
	}
	_, err := buildPods(t, webComponent(own), &levelPolicy{level: oam.ImageLevelDigest})
	wantRefusal(t, err, "shipper", "digest")
	_, err = buildPods(t, webComponent(main, sidecarTrait(nil)), &levelPolicy{level: oam.ImageLevelDigest})
	wantRefusal(t, err, `trait "sidecar"`, "digest")
}

// cpuLimitPolicy defaults a cpu limit, which a trait does not apply.
type cpuLimitPolicy struct{ oam.NoopPolicy }

func (*cpuLimitPolicy) DefaultCPULimit() string { return "500m" }

func TestContainerTraits_APolicyThatDefaultsACPULimitNeedsOneWritten(t *testing.T) {
	for _, tr := range []func(map[string]any) oam.Trait{sidecarTrait, initTrait} {
		typ := tr(nil).Type
		t.Run(typ+" without a limit", func(t *testing.T) {
			_, err := buildPods(t, webComponent(nil, tr(nil)), &cpuLimitPolicy{})
			wantRefusal(t, err, `trait "`+typ+`"`, `"`+tr(nil).Properties["name"].(string)+`"`, "set resources.limits.cpu")
			wantClass(t, err, oam.RefusalResourceDefaultLimit)
		})
		t.Run(typ+" with a limit", func(t *testing.T) {
			pods, err := buildPods(t, webComponent(nil, tr(map[string]any{"resources": map[string]any{"limits": map[string]any{"cpu": "250m"}}})), &cpuLimitPolicy{})
			if err != nil {
				t.Fatalf("refused a container with a cpu limit: %v", err)
			}
			if len(pods["Deployment/web"].Containers)+len(pods["Deployment/web"].InitContainers) != 2 {
				t.Errorf("the container was not added: %#v", pods["Deployment/web"])
			}
		})
		t.Run(typ+" with a zero limit", func(t *testing.T) {
			_, err := buildPods(t, webComponent(nil, tr(map[string]any{"resources": map[string]any{"limits": map[string]any{"cpu": "0"}}})), &cpuLimitPolicy{})
			wantRefusal(t, err, `trait "`+typ+`"`, "set resources.limits.cpu to a positive quantity")
			wantClass(t, err, oam.RefusalResourceDefaultLimit)
		})
		t.Run(typ+" under a policy with no default", func(t *testing.T) {
			if _, err := buildPods(t, webComponent(nil, tr(nil)), nil); err != nil {
				t.Fatalf("refused a container with no cpu limit where the policy defaults none: %v", err)
			}
		})
	}
}

// The main container the component built is not a trait's: it takes the policy's default and is
// never refused by the check on a trait's container.
func TestContainerTraits_TheComponentsOwnContainersAreNotHeldToTheTraitRule(t *testing.T) {
	if _, err := buildPods(t, webComponent(nil), &cpuLimitPolicy{}); err != nil {
		t.Fatalf("a webservice with no trait was refused: %v", err)
	}
	// A trait that does not add a container leaves the pod check silent on the others. The
	// container an env trait changes is a chart's own, with no cpu limit: it is changed, not
	// added, so the rule on a trait's container does not reach it.
	env := envTrait("env", map[string]any{"name": "MODE", "value": "fast", "workload": "Deployment/store-api", "container": "api"})
	if _, err := buildPods(t, chartComponent("store", deploymentAndJob, env), &cpuLimitPolicy{}); err != nil {
		t.Fatalf("an env trait was refused for a container it did not add: %v", err)
	}
	// The control: a sidecar trait on the same chart, with no cpu limit, is refused.
	_, err := buildPods(t, chartComponent("store", deploymentAndJob, sidecarTrait(map[string]any{"workload": "Deployment/store-api"})), &cpuLimitPolicy{})
	wantClass(t, err, oam.RefusalResourceDefaultLimit)
}

// The checks the component makes on its assembled pod run again with the container added: a
// container the kubelet cannot start, or a hook the API server refuses, is the trait's.
func TestContainerTraits_TheAssembledPodIsChecked(t *testing.T) {
	nonRoot := map[string]any{"podSecurityContext": map[string]any{"runAsNonRoot": true}}
	for _, tr := range []func(map[string]any) oam.Trait{sidecarTrait, initTrait} {
		typ := tr(nil).Type
		t.Run(typ+" runAsUser 0 under runAsNonRoot", func(t *testing.T) {
			_, err := buildPods(t, webComponent(nonRoot, tr(map[string]any{"securityContext": map[string]any{"runAsUser": 0}})), nil)
			wantRefusal(t, err, typ+":", "runAsUser must not be 0 when runAsNonRoot is true")
			if _, err := buildPods(t, webComponent(nonRoot, tr(map[string]any{"securityContext": map[string]any{"runAsUser": 1000}})), nil); err != nil {
				t.Errorf("a non-root user was refused: %v", err)
			}
		})
	}
	sleep := func(seconds int) map[string]any {
		return map[string]any{"lifecycle": map[string]any{"preStop": map[string]any{"sleep": map[string]any{"seconds": seconds}}}}
	}
	t.Run("sidecar preStop sleep over the grace period", func(t *testing.T) {
		_, err := buildPods(t, webComponent(nil, sidecarTrait(sleep(31))), nil)
		wantRefusal(t, err, "sidecar:", "must not exceed terminationGracePeriodSeconds (30)")
		if _, err := buildPods(t, webComponent(nil, sidecarTrait(sleep(30))), nil); err != nil {
			t.Errorf("a sleep equal to the grace period was refused: %v", err)
		}
	})
}

// A trait's published schema does not offer the two inputs it refuses.
func TestContainerTraits_TheSchemaDoesNotOfferWhatIsRefused(t *testing.T) {
	for name, h := range map[string]interface {
		PropertySchema() map[string]oam.PropertySchema
	}{"sidecar": &traits.SidecarHandler{}, "init-container": &traits.InitContainerHandler{}} {
		props := h.PropertySchema()
		fileKey := props["env"].Items.Properties["valueFrom"].Properties["fileKeyRef"].Description
		if !strings.Contains(fileKey, "Not supported in a trait") {
			t.Errorf("%s: fileKeyRef is described as %q", name, fileKey)
		}
		limits := props["resources"].Properties["limits"].Description
		if !strings.Contains(limits, "`unlimited` is not supported in a trait") || strings.Contains(limits, "opts out") {
			t.Errorf("%s: limits is described as %q", name, limits)
		}
	}
}
