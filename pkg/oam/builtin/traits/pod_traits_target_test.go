package traits_test

import (
	"slices"
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin/traits"
)

// The five traits that write into a pod name their target (go-kure/launcher#2023, work item 7 of
// go-kure/launcher#102): configmap and external-secret take workload and container, the other three
// take workload only. Each case runs the real transformer on a real component.

// appContainer names the container "app" for a test that builds a decorator by hand, on a
// component that is not a webservice or a worker and so has no main container to default to.
var appContainer = inContainers("app")

// inContainers is a Target naming containers, for the same tests.
func inContainers(names ...string) traits.Target {
	return traits.Target{Containers: names}
}

// podView is a generated workload's pod template.
type podView struct {
	spec corev1.PodSpec
	meta metav1.ObjectMeta
}

// generatePodViews transforms comp and returns the pod template of every Deployment, StatefulSet and Job
// as "<Kind>/<name>".
func generatePodViews(t *testing.T, comp oam.Component) (map[string]podView, error) {
	t.Helper()
	app := &oam.Application{
		APIVersion: oam.SupportedAPIVersion,
		Kind:       "Application",
		Metadata:   oam.Metadata{Name: "pkg", Namespace: "default"},
		Spec:       oam.ApplicationSpec{Components: []oam.Component{comp}},
	}
	// The external-secret cases name the store "aws".
	classes := []oam.ClusterClass{{Name: "aws", Type: "external-secrets.io/v1/ClusterSecretStore"}}
	cluster, err := disruptionTransformer().Transform(app, oam.TransformContext{Namespace: "default", Classes: classes})
	if err != nil {
		return nil, err
	}
	generated, err := oam.GenerateApplications(cluster)
	if err != nil {
		return nil, err
	}
	views := map[string]podView{}
	for _, g := range generated {
		for _, o := range g.Objects {
			switch obj := (*o).(type) {
			case *appsv1.Deployment:
				views["Deployment/"+obj.Name] = podView{obj.Spec.Template.Spec, obj.Spec.Template.ObjectMeta}
			case *appsv1.StatefulSet:
				views["StatefulSet/"+obj.Name] = podView{obj.Spec.Template.Spec, obj.Spec.Template.ObjectMeta}
			case *batchv1.Job:
				views["Job/"+obj.Name] = podView{obj.Spec.Template.Spec, obj.Spec.Template.ObjectMeta}
			}
		}
	}
	return views, nil
}

// podTrait is one of the five traits with a way to tell whether it wrote.
type podTrait struct {
	name string
	// takesContainer is whether the trait has a container property.
	takesContainer bool
	// deploymentOnly is whether the trait writes Deployments and refuses another kind.
	deploymentOnly bool
	// props are the trait's own properties.
	props map[string]any
	// wrote reports whether the trait wrote to the pod and, for a trait that takes a container, to the
	// named container.
	wrote func(p podView, container string) bool
}

func hasMountAt(p podView, container, path string) bool {
	for _, c := range append(append([]corev1.Container{}, p.spec.Containers...), p.spec.InitContainers...) {
		if c.Name != container {
			continue
		}
		for _, m := range c.VolumeMounts {
			if m.MountPath == path {
				return true
			}
		}
	}
	return false
}

func podTraits() []podTrait {
	return []podTrait{
		{
			name: "configmap", takesContainer: true,
			props: map[string]any{"name": "cfg", "data": map[string]any{"k": "v"}, "mountPath": "/etc/cfg"},
			wrote: func(p podView, c string) bool { return hasMountAt(p, c, "/etc/cfg") },
		},
		{
			name: "external-secret", takesContainer: true,
			props: map[string]any{"secretName": "db", "store": "aws", "envFrom": true, "mountPath": "/etc/db",
				"data": []any{map[string]any{"secretKey": "PASSWORD", "remoteRef": map[string]any{"key": "prod/db"}}}},
			wrote: func(p podView, c string) bool {
				for _, ct := range append(append([]corev1.Container{}, p.spec.Containers...), p.spec.InitContainers...) {
					if ct.Name == c {
						return len(ct.EnvFrom) == 1 && hasMountAt(p, c, "/etc/db")
					}
				}
				return false
			},
		},
		{
			name:  "security-context",
			props: map[string]any{"psaLevel": "baseline", "runAsNonRoot": true},
			wrote: func(p podView, _ string) bool {
				return p.spec.SecurityContext != nil && p.spec.SecurityContext.RunAsNonRoot != nil && *p.spec.SecurityContext.RunAsNonRoot
			},
		},
		{
			name:  "metadata",
			props: map[string]any{"podMetadata": map[string]any{"labels": map[string]any{"tier": "web"}}},
			wrote: func(p podView, _ string) bool { return p.meta.Labels["tier"] == "web" },
		},
		{
			name: "topology-spread", deploymentOnly: true,
			props: map[string]any{},
			wrote: func(p podView, _ string) bool { return len(p.spec.TopologySpreadConstraints) > 0 },
		},
	}
}

// with returns the trait with the target properties added to its own.
func (pt podTrait) with(target map[string]any) oam.Trait {
	props := map[string]any{}
	for k, v := range pt.props {
		props[k] = v
	}
	for k, v := range target {
		props[k] = v
	}
	return oam.Trait{Type: pt.name, Properties: props}
}

// appProxyDeployment is a raw deployment named api with the containers app and proxy.
func appProxyDeployment(trs ...oam.Trait) oam.Component {
	props := rawDeploymentProps("api", "ghcr.io/org/api:v1", map[string]any{
		"replicas": 3,
		"template": map[string]any{"spec": map[string]any{"containers": []any{
			map[string]any{"name": "app", "image": "ghcr.io/org/api:v1"},
			map[string]any{"name": "proxy", "image": "ghcr.io/org/proxy:v1"},
		}}},
	})
	return oam.Component{Name: "api", Type: "deployment", Properties: props, Traits: trs}
}

// apiAndMigrateJob is a manifests component that builds Deployment/api (container app) and Job/migrate
// (container migrate): the shape a chart with a migration Job has.
func apiAndMigrateJob(trs ...oam.Trait) oam.Component {
	inline := "apiVersion: apps/v1\nkind: Deployment\nmetadata:\n  name: api\nspec:\n  replicas: 3\n" +
		"  selector:\n    matchLabels:\n      app: api\n" +
		"  template:\n    metadata:\n      labels:\n        app: api\n    spec:\n      containers:\n      - name: app\n        image: ghcr.io/org/api:v1\n" +
		"---\napiVersion: batch/v1\nkind: Job\nmetadata:\n  name: migrate\nspec:\n  template:\n    spec:\n      restartPolicy: Never\n" +
		"      containers:\n      - name: migrate\n        image: ghcr.io/org/api:v1\n"
	return oam.Component{Name: "api", Type: "manifests", Properties: map[string]any{"inline": inline}, Traits: trs}
}

func wantTargetRefusal(t *testing.T, err error, parts ...string) {
	t.Helper()
	if err == nil {
		t.Fatalf("want a refusal naming %q, got none", parts)
	}
	for _, p := range parts {
		if !strings.Contains(err.Error(), p) {
			t.Errorf("refusal %q does not name %q", err, p)
		}
	}
}

// A webservice with no names: the one workload and, for a trait with a container, the main container.
func TestPodTraits_WebserviceNeedsNoNames(t *testing.T) {
	for _, pt := range podTraits() {
		if pt.deploymentOnly {
			continue // a webservice carries its own topology spread
		}
		t.Run(pt.name, func(t *testing.T) {
			views, err := generatePodViews(t, webComponent(map[string]any{
				"sidecars": []any{map[string]any{"name": "side", "image": "ghcr.io/org/side:v1"}},
			}, pt.with(nil)))
			if err != nil {
				t.Fatalf("transform: %v", err)
			}
			p := views["Deployment/web"]
			if !pt.wrote(p, "web") {
				t.Errorf("%s wrote nothing to the main container", pt.name)
			}
			if pt.takesContainer && pt.wrote(p, "side") {
				t.Errorf("%s wrote to the sidecar, which nothing named", pt.name)
			}
		})
	}
}

// A two-container deployment: a name is needed for a trait with a container, and a name is honoured.
func TestPodTraits_TwoContainerDeployment(t *testing.T) {
	for _, pt := range podTraits() {
		if !pt.takesContainer {
			continue
		}
		t.Run(pt.name+"/no container is refused", func(t *testing.T) {
			_, err := generatePodViews(t, appProxyDeployment(pt.with(nil)))
			wantTargetRefusal(t, err, pt.name, "app, proxy", "set container")
		})
		t.Run(pt.name+"/one container", func(t *testing.T) {
			views, err := generatePodViews(t, appProxyDeployment(pt.with(map[string]any{"container": "proxy"})))
			if err != nil {
				t.Fatalf("transform: %v", err)
			}
			p := views["Deployment/api"]
			if !pt.wrote(p, "proxy") || pt.wrote(p, "app") {
				t.Errorf("%s: wrote proxy=%v app=%v, want proxy only", pt.name, pt.wrote(p, "proxy"), pt.wrote(p, "app"))
			}
		})
		t.Run(pt.name+"/a list of containers", func(t *testing.T) {
			views, err := generatePodViews(t, appProxyDeployment(pt.with(map[string]any{"container": []any{"app", "proxy"}})))
			if err != nil {
				t.Fatalf("transform: %v", err)
			}
			p := views["Deployment/api"]
			if !pt.wrote(p, "proxy") || !pt.wrote(p, "app") {
				t.Errorf("%s: wrote proxy=%v app=%v, want both", pt.name, pt.wrote(p, "proxy"), pt.wrote(p, "app"))
			}
		})
		t.Run(pt.name+"/unknown container is refused with the real ones", func(t *testing.T) {
			_, err := generatePodViews(t, appProxyDeployment(pt.with(map[string]any{"container": "nope"})))
			wantTargetRefusal(t, err, `"nope"`, "app, proxy")
		})
	}
}

// The traits that write the whole pod take no container: the authored-property check, which kurel
// build runs first, refuses it by name.
func TestPodTraits_PodLevelTraitsTakeNoContainer(t *testing.T) {
	for _, pt := range podTraits() {
		if pt.takesContainer {
			continue
		}
		t.Run(pt.name, func(t *testing.T) {
			app := &oam.Application{
				APIVersion: oam.SupportedAPIVersion, Kind: "Application",
				Metadata: oam.Metadata{Name: "pkg", Namespace: "default"},
				Spec:     oam.ApplicationSpec{Components: []oam.Component{appProxyDeployment(pt.with(map[string]any{"container": "proxy"}))}},
			}
			_, err := disruptionTransformer().ValidateAuthoredProperties(app)
			wantTargetRefusal(t, err, pt.name, "container")
		})
	}
}

// A chart with a Deployment and a Job: a trait with no workload is refused naming both, and a named
// workload is written alone.
func TestPodTraits_DeploymentAndJob(t *testing.T) {
	for _, pt := range podTraits() {
		t.Run(pt.name+"/no workload is refused", func(t *testing.T) {
			_, err := generatePodViews(t, apiAndMigrateJob(pt.with(nil)))
			wantTargetRefusal(t, err, pt.name, "Deployment/api", "Job/migrate", "set workload")
		})
		t.Run(pt.name+"/the Deployment alone", func(t *testing.T) {
			target := map[string]any{"workload": "Deployment/api"}
			if pt.takesContainer {
				target["container"] = "app"
			}
			views, err := generatePodViews(t, apiAndMigrateJob(pt.with(target)))
			if err != nil {
				t.Fatalf("transform: %v", err)
			}
			if !pt.wrote(views["Deployment/api"], "app") {
				t.Errorf("%s did not write the Deployment", pt.name)
			}
			if pt.wrote(views["Job/migrate"], "migrate") {
				t.Errorf("%s wrote the Job, which nothing named", pt.name)
			}
		})
		t.Run(pt.name+"/an unknown workload is refused with the real ones", func(t *testing.T) {
			_, err := generatePodViews(t, apiAndMigrateJob(pt.with(map[string]any{"workload": "Deployment/nope"})))
			wantTargetRefusal(t, err, "Deployment/nope", "Deployment/api, Job/migrate")
		})
		if pt.deploymentOnly {
			t.Run(pt.name+"/a Job is refused", func(t *testing.T) {
				_, err := generatePodViews(t, apiAndMigrateJob(pt.with(map[string]any{"workload": "Job/migrate"})))
				wantTargetRefusal(t, err, pt.name, "Job/migrate", "not a Deployment")
			})
			continue
		}
		t.Run(pt.name+"/the Job alone", func(t *testing.T) {
			target := map[string]any{"workload": "Job/migrate"}
			if pt.takesContainer {
				target["container"] = "migrate"
			}
			views, err := generatePodViews(t, apiAndMigrateJob(pt.with(target)))
			if err != nil {
				t.Fatalf("transform: %v", err)
			}
			if !pt.wrote(views["Job/migrate"], "migrate") {
				t.Errorf("%s did not write the Job", pt.name)
			}
			if pt.wrote(views["Deployment/api"], "app") {
				t.Errorf("%s wrote the Deployment, which nothing named", pt.name)
			}
		})
	}
}

// A target with nothing to write is refused, because it would apply to nothing.
func TestPodTraits_ATargetWithNoPodWriteIsRefused(t *testing.T) {
	for name, tc := range map[string]struct {
		trait oam.Trait
		want  []string
	}{
		"configmap without mountPath": {
			oam.Trait{Type: "configmap", Properties: map[string]any{"name": "cfg", "data": map[string]any{"k": "v"}, "workload": "Deployment/api"}},
			[]string{"configmap", "mountPath"},
		},
		"external-secret without envFrom or mountPath": {
			oam.Trait{Type: "external-secret", Properties: map[string]any{"secretName": "db", "store": "aws", "remoteRef": map[string]any{"key": "k"}, "container": "app"}},
			[]string{"external-secret", "envFrom", "mountPath"},
		},
		"metadata without podMetadata": {
			oam.Trait{Type: "metadata", Properties: map[string]any{"labels": map[string]any{"a": "b"}, "workload": "Deployment/api"}},
			[]string{"metadata", "podMetadata"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := generatePodViews(t, appProxyDeployment(tc.trait))
			wantTargetRefusal(t, err, tc.want...)
		})
	}
}

// metadata: labels and annotations still go on every object; only podMetadata takes the workload.
func TestMetadata_ObjectMetadataStillReachesEveryObject(t *testing.T) {
	trait := oam.Trait{Type: "metadata", Properties: map[string]any{
		"labels":      map[string]any{"owner": "team-a"},
		"podMetadata": map[string]any{"labels": map[string]any{"tier": "web"}},
		"workload":    "Deployment/api",
	}}
	app := &oam.Application{
		APIVersion: oam.SupportedAPIVersion, Kind: "Application",
		Metadata: oam.Metadata{Name: "pkg", Namespace: "default"},
		Spec:     oam.ApplicationSpec{Components: []oam.Component{apiAndMigrateJob(trait)}},
	}
	cluster, err := disruptionTransformer().Transform(app, oam.TransformContext{Namespace: "default"})
	if err != nil {
		t.Fatalf("transform: %v", err)
	}
	generated, err := oam.GenerateApplications(cluster)
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	var kinds []string
	for _, g := range generated {
		for _, o := range g.Objects {
			switch obj := (*o).(type) {
			case *appsv1.Deployment:
				kinds = append(kinds, "Deployment")
				if obj.Labels["owner"] != "team-a" || obj.Spec.Template.Labels["tier"] != "web" {
					t.Errorf("Deployment labels %v, template labels %v, want owner and tier", obj.Labels, obj.Spec.Template.Labels)
				}
			case *batchv1.Job:
				kinds = append(kinds, "Job")
				if obj.Labels["owner"] != "team-a" {
					t.Errorf("Job labels %v, want the object label", obj.Labels)
				}
				if obj.Spec.Template.Labels["tier"] != "" {
					t.Errorf("Job template labels %v carry podMetadata, which named the Deployment", obj.Spec.Template.Labels)
				}
			}
		}
	}
	if !slices.Contains(kinds, "Deployment") || !slices.Contains(kinds, "Job") {
		t.Fatalf("generated %v, want a Deployment and a Job", kinds)
	}
}

// topology-spread: a named StatefulSet is refused, because the trait writes Deployments only.
func TestTopologySpread_NamedStatefulSetIsRefused(t *testing.T) {
	comp := oam.Component{Name: "api", Type: "statefulset", Properties: rawStatefulsetProps("api", "ghcr.io/org/api:v1", map[string]any{"replicas": 3}),
		Traits: []oam.Trait{{Type: "topology-spread", Properties: map[string]any{"workload": "StatefulSet/api"}}}}
	_, err := generatePodViews(t, comp)
	wantTargetRefusal(t, err, "topology-spread", "StatefulSet/api", "not a Deployment")
}

// The schemas publish the target fields.
func TestPodTraits_SchemasPublishTheTargetFields(t *testing.T) {
	schemas := map[string]map[string]oam.PropertySchema{
		"configmap":        (&traits.ConfigMapHandler{}).PropertySchema(),
		"external-secret":  (&traits.ExternalSecretHandler{}).PropertySchema(),
		"security-context": (&traits.SecurityContextHandler{}).PropertySchema(),
		"metadata":         (&traits.MetadataHandler{}).PropertySchema(),
		"topology-spread":  (&traits.TopologySpreadHandler{}).PropertySchema(),
	}
	for _, pt := range podTraits() {
		s := schemas[pt.name]
		if _, ok := s["workload"]; !ok {
			t.Errorf("%s publishes no workload property", pt.name)
		}
		if _, ok := s["container"]; ok != pt.takesContainer {
			t.Errorf("%s publishes container = %v, want %v", pt.name, ok, pt.takesContainer)
		}
	}
}
