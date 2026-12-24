package shipped_test

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/go-kure/kure/pkg/stack"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/shipped"
)

// The workload model names its workload parts in spec.traitsTo, so a trait on a workload component
// lands on the part its mode emits (go-kure/launcher#2051).

// workloadObject is one generated object, read back as JSON.
type workloadObject struct {
	Kind     string `json:"kind"`
	Metadata struct {
		Name   string            `json:"name"`
		Labels map[string]string `json:"labels"`
	} `json:"metadata"`
	Spec struct {
		Replicas *int `json:"replicas"`
		Template struct {
			Spec struct {
				Containers []struct {
					Env []struct {
						Name string `json:"name"`
					} `json:"env"`
				} `json:"containers"`
			} `json:"spec"`
		} `json:"template"`
	} `json:"spec"`
}

// transformWorkload transforms one workload@v1 component that carries traits.
func transformWorkload(t *testing.T, props map[string]any, traits ...oam.Trait) (*stack.Cluster, error) {
	t.Helper()
	tr := scopeTransformer(t)
	if _, err := shipped.Load(tr); err != nil {
		t.Fatalf("shipped.Load: %v", err)
	}
	app := &oam.Application{
		APIVersion: oam.SupportedAPIVersion,
		Kind:       "Application",
		Metadata:   oam.Metadata{Name: "shop", Namespace: "default"},
		Spec:       oam.ApplicationSpec{Components: []oam.Component{{Name: "orders", Type: "workload@v1", Properties: props, Traits: traits}}},
	}
	return tr.Transform(app, oam.TransformContext{Capabilities: map[string]oam.CapabilityBinding{
		"expose": {Rendering: map[string]any{"controllerType": "ingress", "ingressClassName": "internal"}},
	}})
}

// traitedWorkload is the objects of a workload@v1 component that carries traits.
func traitedWorkload(t *testing.T, props map[string]any, traits ...oam.Trait) []workloadObject {
	t.Helper()
	cluster, err := transformWorkload(t, props, traits...)
	if err != nil {
		t.Fatalf("Transform: %v", err)
	}
	generated, err := oam.GenerateApplications(cluster)
	if err != nil {
		t.Fatalf("GenerateApplications: %v", err)
	}
	var out []workloadObject
	for _, g := range generated {
		for _, o := range g.Objects {
			raw, err := json.Marshal(*o)
			if err != nil {
				t.Fatalf("marshal: %v", err)
			}
			var obj workloadObject
			if err := json.Unmarshal(raw, &obj); err != nil {
				t.Fatalf("unmarshal: %v", err)
			}
			out = append(out, obj)
		}
	}
	return out
}

func workloadOf(t *testing.T, objs []workloadObject, kind string) workloadObject {
	t.Helper()
	i := slices.IndexFunc(objs, func(o workloadObject) bool { return o.Kind == kind })
	if i < 0 {
		t.Fatalf("no %s in %d objects", kind, len(objs))
	}
	return objs[i]
}

func envOf(o workloadObject) []string {
	var out []string
	for _, c := range o.Spec.Template.Spec.Containers {
		for _, e := range c.Env {
			out = append(out, e.Name)
		}
	}
	return out
}

func TestWorkloadTakesOuterTraitsInEveryMode(t *testing.T) {
	for name, tc := range map[string]struct {
		props map[string]any
		kind  string
	}{
		"service": {map[string]any{"image": "reg/orders:1", "port": 8080}, "Deployment"},
		"exposed": {map[string]any{"image": "reg/orders:1", "port": 8080, "exposure": map[string]any{"enabled": true, "hostnames": []any{"orders.example"}}}, "Deployment"},
		"worker":  {map[string]any{"image": "reg/orders:1", "mode": "worker"}, "Deployment"},
		"job":     {map[string]any{"image": "reg/orders:1", "mode": "job"}, "Job"},
	} {
		t.Run(name, func(t *testing.T) {
			env := map[string]any{"name": "MODE", "value": "blue"}
			// Outside webservice and worker the env trait takes the container by name.
			if tc.kind == "Job" {
				env["container"] = "app"
			}
			objs := traitedWorkload(t, tc.props,
				oam.Trait{Type: "env", Properties: env},
				oam.Trait{Type: "metadata", Properties: map[string]any{"labels": map[string]any{"team": "a"}}})
			if got := envOf(workloadOf(t, objs, tc.kind)); !slices.Equal(got, []string{"MODE"}) {
				t.Errorf("env of the %s = %v, want [MODE]", tc.kind, got)
			}
			for _, o := range objs {
				// The metadata trait does not stamp what another trait generates (the Ingress
				// of expose), as on a plain webservice.
				if o.Kind != "Ingress" && o.Metadata.Labels["team"] != "a" {
					t.Errorf("%s %s has no team label", o.Kind, o.Metadata.Name)
				}
			}
		})
	}
}

// An outer scaler is refused, as on a plain component that writes replicas
// (go-kure/launcher#1179): the model writes a count whether the author gave one or not. The
// scaling input is the model's way to an autoscaler.
func TestWorkloadOuterScalerIsRefused(t *testing.T) {
	for name, props := range map[string]map[string]any{
		"with replicas":    {"image": "reg/orders:1", "mode": "worker", "replicas": 3},
		"without replicas": {"image": "reg/orders:1", "mode": "worker"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := transformWorkload(t, props, oam.Trait{Type: "scaler", Properties: map[string]any{"minReplicas": 2, "maxReplicas": 5}})
			if err == nil {
				t.Fatal("Transform accepted an outer scaler beside replicas")
			}
			if want := "sets replicas and has a scaler trait"; !strings.Contains(err.Error(), want) {
				t.Errorf("error %q does not say %q", err, want)
			}
		})
	}
}
