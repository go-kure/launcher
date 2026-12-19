package traits

import (
	"reflect"
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// The target fields of the traits that write into a workload (go-kure/launcher#102, work
// item 2): `workload` is <Kind>/<name>, `container` a container name, each one name or a
// list. These cases run the parse and the resolution over objects a test spells out.

func podOf(names ...string) corev1.PodSpec {
	var ps corev1.PodSpec
	for _, n := range names {
		ps.Containers = append(ps.Containers, corev1.Container{Name: n, Image: "ghcr.io/org/" + n + ":v1"})
	}
	return ps
}

func deploymentObj(name string, ps corev1.PodSpec) client.Object {
	return &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "default"},
		Spec:       appsv1.DeploymentSpec{Template: corev1.PodTemplateSpec{Spec: ps}},
	}
}

func jobObj(name string, ps corev1.PodSpec) client.Object {
	return &batchv1.Job{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "default"},
		Spec:       batchv1.JobSpec{Template: corev1.PodTemplateSpec{Spec: ps}},
	}
}

func asObjects(objs ...client.Object) []*client.Object {
	out := make([]*client.Object, len(objs))
	for i := range objs {
		out[i] = &objs[i]
	}
	return out
}

func TestParseTargets(t *testing.T) {
	for _, tc := range []struct {
		name  string
		props map[string]any
		takes bool
		want  targetSpec
		err   string
	}{
		{name: "nothing is left out", props: map[string]any{}, takes: true, want: targetSpec{takesContainer: true}},
		{name: "one name each", takes: true,
			props: map[string]any{"workload": "Deployment/api", "container": "app"},
			want:  targetSpec{workloads: []string{"Deployment/api"}, containers: []string{"app"}, takesContainer: true}},
		{name: "a list of strings", takes: true,
			props: map[string]any{"workload": []string{"Deployment/a", "Job/b"}, "container": []string{"x", "y"}},
			want:  targetSpec{workloads: []string{"Deployment/a", "Job/b"}, containers: []string{"x", "y"}, takesContainer: true}},
		{name: "a list decoded from YAML", takes: true,
			props: map[string]any{"container": []any{"x", "y"}},
			want:  targetSpec{containers: []string{"x", "y"}, takesContainer: true}},
		{name: "a null is a name left out", takes: true,
			props: map[string]any{"workload": nil, "container": nil},
			want:  targetSpec{takesContainer: true}},
		{name: "a trait with no container field never reads one", takes: false,
			props: map[string]any{"workload": "Deployment/api", "container": "ignored"},
			want:  targetSpec{workloads: []string{"Deployment/api"}}},

		{name: "a number", takes: true, props: map[string]any{"workload": 3},
			err: `env: workload must be a name or a list of names, got int`},
		{name: "an empty string", takes: true, props: map[string]any{"container": ""},
			err: `env: container must not hold an empty name`},
		{name: "an empty list", takes: true, props: map[string]any{"container": []any{}},
			err: `env: container is an empty list; name a container or leave it out`},
		{name: "a non-string element", takes: true, props: map[string]any{"container": []any{"x", 4}},
			err: `env: container[1] must be a name, got int`},
		{name: "no slash", takes: true, props: map[string]any{"workload": "Deployment"},
			err: `env: workload "Deployment" must be <Kind>/<name>, for example Deployment/web`},
		{name: "two slashes", takes: true, props: map[string]any{"workload": "a/b/c"},
			err: `env: workload "a/b/c" must be <Kind>/<name>, for example Deployment/web`},
		{name: "empty kind", takes: true, props: map[string]any{"workload": "/x"},
			err: `env: workload "/x" must be <Kind>/<name>, for example Deployment/web`},
		{name: "empty name", takes: true, props: map[string]any{"workload": "Deployment/"},
			err: `env: workload "Deployment/" must be <Kind>/<name>, for example Deployment/web`},
		{name: "a workload used twice", takes: true,
			props: map[string]any{"workload": []any{"Deployment/a", "Deployment/a"}},
			err:   `env: workload lists "Deployment/a" twice; list each name once`},
		{name: "a container used twice", takes: true,
			props: map[string]any{"container": []any{"app", "proxy", "app"}},
			err:   `env: container lists "app" twice; list each name once`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parseTargets("env", tc.props, tc.takes)
			if tc.err != "" {
				if err == nil || err.Error() != tc.err {
					t.Fatalf("parseTargets error = %v, want %q", err, tc.err)
				}
				return
			}
			if err != nil {
				t.Fatalf("parseTargets: %v", err)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("parseTargets = %#v, want %#v", got, tc.want)
			}
		})
	}
}

// resolved names each target as "<Kind>/<name>:<container>,<container>" for a compact assertion.
func resolved(ts []resolvedTarget) []string {
	var out []string
	for _, t := range ts {
		var names []string
		for _, c := range t.containers {
			names = append(names, c.Name)
		}
		out = append(out, t.workload.kind+"/"+t.workload.name+":"+strings.Join(names, ","))
	}
	return out
}

func TestResolveTargets(t *testing.T) {
	twoContainers := func() []*client.Object { return asObjects(deploymentObj("shop", podOf("app", "proxy"))) }
	chart := func() []*client.Object {
		return asObjects(deploymentObj("store-api", podOf("api")), jobObj("store-migrate", podOf("migrate")))
	}
	withInit := func() []*client.Object {
		ps := podOf("app")
		ps.InitContainers = []corev1.Container{{Name: "setup", Image: "ghcr.io/org/setup:v1"}}
		return asObjects(deploymentObj("shop", ps))
	}
	role := targetContext{trait: "env", component: "web", componentType: roleWorkloadType, mainContainer: "web"}
	other := targetContext{trait: "env", component: "store", componentType: "manifests", what: []string{"env"}}

	for _, tc := range []struct {
		name    string
		spec    targetSpec
		ctx     targetContext
		objects func() []*client.Object
		want    []string
		err     string
	}{
		{name: "a webservice with nothing named: its one workload and its main container",
			spec: targetSpec{takesContainer: true}, ctx: role,
			objects: func() []*client.Object {
				return asObjects(deploymentObj("web", podOf("web", "shipper")))
			},
			want: []string{"Deployment/web:web"}},
		{name: "a webservice naming its own main container",
			spec: targetSpec{containers: []string{"web"}, takesContainer: true}, ctx: role,
			objects: func() []*client.Object { return asObjects(deploymentObj("web", podOf("web", "shipper"))) },
			want:    []string{"Deployment/web:web"}},
		{name: "a webservice naming its sidecar",
			spec: targetSpec{containers: []string{"shipper"}, takesContainer: true}, ctx: role,
			objects: func() []*client.Object { return asObjects(deploymentObj("web", podOf("web", "shipper"))) },
			want:    []string{"Deployment/web:shipper"}},
		{name: "a trait with no container field resolves the workload alone",
			spec: targetSpec{workloads: []string{"Deployment/shop"}}, ctx: other, objects: twoContainers,
			want: []string{"Deployment/shop:"}},
		{name: "a two-container Deployment, one named",
			spec: targetSpec{containers: []string{"proxy"}, takesContainer: true}, ctx: other, objects: twoContainers,
			want: []string{"Deployment/shop:proxy"}},
		{name: "a two-container Deployment, container left out",
			spec: targetSpec{takesContainer: true}, ctx: other, objects: twoContainers,
			err: `env: workload Deployment/shop has 2 containers (app, proxy); set container to one of them (it may be left out only on a webservice or worker)`},
		{name: "one container, container left out: the rule is by type and not by count",
			spec: targetSpec{takesContainer: true}, ctx: other,
			objects: func() []*client.Object { return asObjects(deploymentObj("api", podOf("api"))) },
			err:     `env: workload Deployment/api has 1 container (api); set container to one of them (it may be left out only on a webservice or worker)`},
		{name: "no component type (Apply called outside a transform), container left out",
			spec: targetSpec{takesContainer: true}, ctx: targetContext{trait: "env", component: "x"},
			objects: twoContainers,
			err:     `env: workload Deployment/shop has 2 containers (app, proxy); set container to one of them (it may be left out only on a webservice or worker)`},
		{name: "an init container is a container name",
			spec: targetSpec{containers: []string{"setup"}, takesContainer: true}, ctx: other, objects: withInit,
			want: []string{"Deployment/shop:setup"}},
		{name: "an unknown container lists the real ones, init containers marked",
			spec: targetSpec{containers: []string{"nope"}, takesContainer: true}, ctx: other, objects: withInit,
			err: `env: workload Deployment/shop has no container "nope"; it has app, setup (init)`},
		{name: "a chart with a Deployment and a Job: workload left out",
			spec: targetSpec{}, ctx: other, objects: chart,
			err: `env: component "store" builds 2 workloads (Deployment/store-api, Job/store-migrate); set workload to one of them`},
		{name: "a chart with a Deployment and a Job: workload named",
			spec: targetSpec{workloads: []string{"Job/store-migrate"}, containers: []string{"migrate"}, takesContainer: true}, ctx: other, objects: chart,
			want: []string{"Job/store-migrate:migrate"}},
		{name: "an unknown workload lists the real ones",
			spec: targetSpec{workloads: []string{"Deployment/api"}}, ctx: other, objects: chart,
			err: `env: component "store" has no workload Deployment/api; it has Deployment/store-api, Job/store-migrate`},
		{name: "a wrong-case kind is unknown",
			spec: targetSpec{workloads: []string{"deployment/store-api"}}, ctx: other, objects: chart,
			err: `env: component "store" has no workload deployment/store-api; it has Deployment/store-api, Job/store-migrate`},
		{name: "an object that is no workload is unknown",
			spec: targetSpec{workloads: []string{"Service/api"}}, ctx: other, objects: chart,
			err: `env: component "store" has no workload Service/api; it has Deployment/store-api, Job/store-migrate`},
		{name: "a list with one unknown name",
			spec: targetSpec{workloads: []string{"Deployment/store-api", "Job/gone"}}, ctx: other, objects: chart,
			err: `env: component "store" has no workload Job/gone; it has Deployment/store-api, Job/store-migrate`},
		{name: "a list of workloads, in the order written",
			spec: targetSpec{workloads: []string{"Job/store-migrate", "Deployment/store-api"}}, ctx: other, objects: chart,
			want: []string{"Job/store-migrate:", "Deployment/store-api:"}},
		{name: "every listed container in every listed workload",
			spec: targetSpec{workloads: []string{"Deployment/a", "Deployment/b"}, containers: []string{"app", "proxy"}, takesContainer: true}, ctx: other,
			objects: func() []*client.Object {
				return asObjects(deploymentObj("a", podOf("app", "proxy")), deploymentObj("b", podOf("proxy", "app")))
			},
			want: []string{"Deployment/a:app,proxy", "Deployment/b:app,proxy"}},
		{name: "a listed container one workload lacks",
			spec: targetSpec{workloads: []string{"Deployment/a", "Deployment/b"}, containers: []string{"app", "proxy"}, takesContainer: true}, ctx: other,
			objects: func() []*client.Object {
				return asObjects(deploymentObj("a", podOf("app", "proxy")), deploymentObj("b", podOf("app")))
			},
			err: `env: workload Deployment/b has no container "proxy"; it has app`},
		{name: "one name for two objects of different namespaces",
			spec: targetSpec{workloads: []string{"Deployment/api"}}, ctx: other,
			objects: func() []*client.Object {
				a, b := deploymentObj("api", podOf("api")), deploymentObj("api", podOf("api"))
				b.SetNamespace("other")
				return asObjects(a, b)
			},
			err: `env: workload Deployment/api matches 2 workloads of component "store" (namespaces default and other); a name cannot tell them apart`},
		{name: "one name for two objects of the same namespace",
			spec: targetSpec{workloads: []string{"Deployment/api"}}, ctx: other,
			objects: func() []*client.Object {
				return asObjects(deploymentObj("api", podOf("api")), deploymentObj("api", podOf("api")))
			},
			err: `env: workload Deployment/api matches 2 workloads of component "store" (all in namespace default); a name cannot tell them apart`},
		{name: "a webservice whose only container of the main name is an init container",
			spec: targetSpec{takesContainer: true}, ctx: role,
			objects: func() []*client.Object {
				ps := podOf("other")
				ps.InitContainers = []corev1.Container{{Name: "web", Image: "ghcr.io/org/setup:v1"}}
				return asObjects(deploymentObj("web", ps))
			},
			err: `env: workload Deployment/web has no main container "web"; it has other, web (init)`},
		{name: "a webservice with a sidecar before the main container",
			spec: targetSpec{takesContainer: true}, ctx: role,
			objects: func() []*client.Object { return asObjects(deploymentObj("web", podOf("shipper", "web"))) },
			want:    []string{"Deployment/web:web"}},
		{name: "a component with no workload",
			spec: targetSpec{}, ctx: other,
			objects: func() []*client.Object {
				return asObjects(&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "cm"}})
			},
			err: `env: component "store" generates no workload the trait can act on, so env applies to nothing`},
		{name: "a webservice whose main container is not in the pod",
			spec: targetSpec{takesContainer: true}, ctx: role,
			objects: func() []*client.Object { return asObjects(deploymentObj("web", podOf("other"))) },
			err:     `env: workload Deployment/web has no main container "web"; it has other`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := tc.spec.resolve(tc.ctx, tc.objects())
			if tc.err != "" {
				if err == nil || !strings.HasPrefix(err.Error(), tc.err) {
					t.Fatalf("resolve error = %v, want it to start %q", err, tc.err)
				}
				return
			}
			if err != nil {
				t.Fatalf("resolve: %v", err)
			}
			if names := resolved(got); !reflect.DeepEqual(names, tc.want) {
				t.Fatalf("resolve = %v, want %v", names, tc.want)
			}
		})
	}
}

// The pointers point into the pod, so a write through one is a write to the object.
func TestResolveTargetsPointsIntoThePod(t *testing.T) {
	objs := asObjects(deploymentObj("shop", podOf("app", "proxy")))
	got, err := (targetSpec{containers: []string{"proxy"}, takesContainer: true}).resolve(
		targetContext{trait: "env", component: "shop", componentType: "manifests"}, objs)
	if err != nil || len(got) != 1 || len(got[0].containers) != 1 {
		t.Fatalf("resolve = %v, %v", got, err)
	}
	got[0].containers[0].Env = append(got[0].containers[0].Env, corev1.EnvVar{Name: "A", Value: "1"})
	d := (*objs[0]).(*appsv1.Deployment)
	if len(d.Spec.Template.Spec.Containers[1].Env) != 1 || len(d.Spec.Template.Spec.Containers[0].Env) != 0 {
		t.Fatalf("the write did not reach the named container: %+v", d.Spec.Template.Spec.Containers)
	}
}

// An init container named explicitly is the one in the pod, not a copy.
func TestResolveTargetsPointsIntoTheInitContainers(t *testing.T) {
	ps := podOf("app")
	ps.InitContainers = []corev1.Container{{Name: "setup", Image: "ghcr.io/org/setup:v1"}}
	objs := asObjects(deploymentObj("shop", ps))
	got, err := (targetSpec{containers: []string{"setup"}, takesContainer: true}).resolve(
		targetContext{trait: "env", component: "shop", componentType: "manifests"}, objs)
	if err != nil || len(got) != 1 || len(got[0].containers) != 1 {
		t.Fatalf("resolve = %v, %v", got, err)
	}
	got[0].containers[0].Env = append(got[0].containers[0].Env, corev1.EnvVar{Name: "A", Value: "1"})
	d := (*objs[0]).(*appsv1.Deployment)
	if len(d.Spec.Template.Spec.InitContainers[0].Env) != 1 || len(d.Spec.Template.Spec.Containers[0].Env) != 0 {
		t.Fatalf("the write did not reach the init container: %+v", d.Spec.Template.Spec)
	}
}

// The pod check generates a layer more than once; a resolution over fresh objects is the same each time.
func TestResolveTargetsIsRepeatable(t *testing.T) {
	spec := targetSpec{workloads: []string{"Deployment/shop"}, containers: []string{"app", "proxy"}, takesContainer: true}
	ctx := targetContext{trait: "env", component: "shop", componentType: "manifests"}
	var first []string
	for i := 0; i < 2; i++ {
		got, err := spec.resolve(ctx, asObjects(deploymentObj("shop", podOf("app", "proxy"))))
		if err != nil {
			t.Fatalf("resolve %d: %v", i, err)
		}
		names := resolved(got)
		if i == 0 {
			first = names
		} else if !reflect.DeepEqual(first, names) {
			t.Fatalf("resolve %d = %v, first %v", i, names, first)
		}
	}
}
