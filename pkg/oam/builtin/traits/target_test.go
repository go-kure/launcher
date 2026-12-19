package traits_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin/traits"
)

// The target fields through the engine (go-kure/launcher#102, work item 2): a probe trait
// that stands for the traits of items 3 to 5 reads `workload` and `container`, and the
// webservice and worker are the real component types, and the "chart" cases use a manifests
// source that yields the objects a chart would render. The omit rule keys on the type
// a webservice and a worker settle to, so these cases fail if the engine's type changes.

// probeTargets transforms comp with the probe trait and returns what the probe resolved.
func probeTargets(t *testing.T, probe traits.TargetProbe, comp oam.Component) ([]string, error) {
	t.Helper()
	var got []string
	probe.Got = &got
	tr := disruptionTransformer()
	tr.RegisterBuiltinTrait("targetprobe", probe)
	app := &oam.Application{
		APIVersion: oam.SupportedAPIVersion,
		Kind:       "Application",
		Metadata:   oam.Metadata{Name: "pkg", Namespace: "default"},
		Spec:       oam.ApplicationSpec{Components: []oam.Component{comp}},
	}
	cluster, err := tr.Transform(app, oam.TransformContext{Namespace: "default"})
	if err != nil {
		return nil, err
	}
	if _, err := oam.GenerateApplications(cluster); err != nil {
		return nil, err
	}
	return got, nil
}

func probeTrait(props map[string]any) oam.Trait {
	return oam.Trait{Type: "targetprobe", Properties: props}
}

const twoContainerDeployment = `apiVersion: apps/v1
kind: Deployment
metadata:
  name: shop
spec:
  selector:
    matchLabels:
      app: shop
  template:
    metadata:
      labels:
        app: shop
    spec:
      containers:
      - name: app
        image: ghcr.io/org/app:v1
      - name: proxy
        image: ghcr.io/org/proxy:v1
`

const deploymentAndJob = `apiVersion: apps/v1
kind: Deployment
metadata:
  name: store-api
spec:
  selector:
    matchLabels:
      app: store-api
  template:
    metadata:
      labels:
        app: store-api
    spec:
      containers:
      - name: api
        image: ghcr.io/org/api:v1
---
apiVersion: batch/v1
kind: Job
metadata:
  name: store-migrate
spec:
  template:
    spec:
      restartPolicy: Never
      containers:
      - name: migrate
        image: ghcr.io/org/migrate:v1
`

// chartComponent is a manifests source that yields the typed objects a chart would render. These
// cases prove the resolution over such objects; they do not render a chart, which needs a fetched
// chart. workloadRefs reads a helmtemplate render and a manifests source through the same typed
// objects.
func chartComponent(name, inline string, trs ...oam.Trait) oam.Component {
	return oam.Component{Name: name, Type: "manifests", Properties: map[string]any{"inline": inline}, Traits: trs}
}

func TestTargets_WebserviceAndWorkerNeedNoNames(t *testing.T) {
	sidecar := map[string]any{"sidecars": []any{map[string]any{"name": "proxy", "image": "ghcr.io/org/proxy:v1"}}}
	for _, tc := range []struct {
		name string
		typ  string
		more map[string]any
	}{
		{"webservice without a sidecar", "webservice", nil},
		{"webservice with a sidecar", "webservice", sidecar},
		{"worker without a sidecar", "worker", nil},
		{"worker with a sidecar", "worker", sidecar},
	} {
		t.Run(tc.name, func(t *testing.T) {
			props := map[string]any{"image": "ghcr.io/org/web:v1"}
			if tc.typ == "webservice" {
				props["port"] = 8080
			}
			for k, v := range tc.more {
				props[k] = v
			}
			got, err := probeTargets(t, traits.TargetProbe{}, oam.Component{
				Name: "web", Type: tc.typ, Properties: props, Traits: []oam.Trait{probeTrait(map[string]any{})},
			})
			if err != nil {
				t.Fatalf("transform: %v", err)
			}
			if want := []string{"Deployment/web:web"}; !reflect.DeepEqual(got, want) {
				t.Fatalf("resolved %v, want %v: the main container is the one named after the component, never the first or the last", got, want)
			}
		})
	}
}

func TestTargets_WebserviceSidecarByName(t *testing.T) {
	got, err := probeTargets(t, traits.TargetProbe{}, oam.Component{
		Name: "web", Type: "webservice",
		Properties: map[string]any{"image": "ghcr.io/org/web:v1", "port": 8080,
			"sidecars": []any{map[string]any{"name": "proxy", "image": "ghcr.io/org/proxy:v1"}}},
		Traits: []oam.Trait{probeTrait(map[string]any{"container": []any{"proxy", "web"}})},
	})
	if err != nil {
		t.Fatalf("transform: %v", err)
	}
	if want := []string{"Deployment/web:proxy,web"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("resolved %v, want %v", got, want)
	}
}

func TestTargets_ATwoContainerDeploymentFromAChartNeedsAContainer(t *testing.T) {
	_, err := probeTargets(t, traits.TargetProbe{}, chartComponent("shop", twoContainerDeployment, probeTrait(map[string]any{})))
	if err == nil || !strings.Contains(err.Error(),
		"targetprobe: workload Deployment/shop has 2 containers (app, proxy); set container to one of them") {
		t.Fatalf("error = %v, want the refusal naming both containers", err)
	}
	got, err := probeTargets(t, traits.TargetProbe{}, chartComponent("shop", twoContainerDeployment,
		probeTrait(map[string]any{"container": "proxy"})))
	if err != nil {
		t.Fatalf("transform: %v", err)
	}
	if want := []string{"Deployment/shop:proxy"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("resolved %v, want %v", got, want)
	}
}

func TestTargets_ADeploymentAndAJobNeedAWorkload(t *testing.T) {
	_, err := probeTargets(t, traits.TargetProbe{NoContainer: true}, chartComponent("store", deploymentAndJob, probeTrait(map[string]any{})))
	if err == nil || !strings.Contains(err.Error(),
		`targetprobe: component "store" builds 2 workloads (Deployment/store-api, Job/store-migrate); set workload to one of them`) {
		t.Fatalf("error = %v, want the refusal listing both workloads", err)
	}
	got, err := probeTargets(t, traits.TargetProbe{NoContainer: true}, chartComponent("store", deploymentAndJob,
		probeTrait(map[string]any{"workload": "Job/store-migrate"})))
	if err != nil {
		t.Fatalf("transform: %v", err)
	}
	if want := []string{"Job/store-migrate:"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("resolved %v, want %v", got, want)
	}
}

func TestTargets_AListWithOneUnknownName(t *testing.T) {
	_, err := probeTargets(t, traits.TargetProbe{NoContainer: true}, chartComponent("store", deploymentAndJob,
		probeTrait(map[string]any{"workload": []any{"Deployment/store-api", "Job/store-gone"}})))
	if err == nil || !strings.Contains(err.Error(),
		`component "store" has no workload Job/store-gone; it has Deployment/store-api, Job/store-migrate`) {
		t.Fatalf("error = %v, want the unknown name and the real ones", err)
	}
}

func TestTargets_ANameUsedTwiceIsRefused(t *testing.T) {
	_, err := probeTargets(t, traits.TargetProbe{}, chartComponent("shop", twoContainerDeployment,
		probeTrait(map[string]any{"container": []any{"app", "app"}})))
	if err == nil || !strings.Contains(err.Error(), `targetprobe: container lists "app" twice; list each name once`) {
		t.Fatalf("error = %v, want the repeated name refused", err)
	}
}

func TestTargets_ARenamedChartWorkloadIsRefusedWithTheRealName(t *testing.T) {
	// A chart version that renames its Deployment: the name the author wrote no longer exists.
	renamed := strings.ReplaceAll(deploymentAndJob, "store-api", "store-web")
	_, err := probeTargets(t, traits.TargetProbe{NoContainer: true}, chartComponent("store", renamed,
		probeTrait(map[string]any{"workload": "Deployment/store-api"})))
	if err == nil || !strings.Contains(err.Error(), "it has Deployment/store-web, Job/store-migrate") {
		t.Fatalf("error = %v, want the refusal to list the renamed workload", err)
	}
}
