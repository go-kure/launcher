package traits_test

import (
	"reflect"
	"testing"

	autoscalingv2 "k8s.io/api/autoscaling/v2"

	"github.com/go-kure/launcher/pkg/oam/builtin/traits"
)

// A model writes `${ inputs.x }` for a scaler property, and an input that is not set is a
// null. The scaler reads a present null as an absent key (go-kure/launcher#1759): the trait
// gives the same objects, or the same refusal, as with the key left out. This holds through a
// Transform and on a direct Apply.

// nullScalerResult is the HPA spec a scaler with props gives on a webservice, or the text of its
// refusal.
func nullScalerResult(t *testing.T, props map[string]any) (spec *autoscalingv2.HorizontalPodAutoscalerSpec, refusal string) {
	t.Helper()
	cluster, err := transformCluster(t, "webservice", map[string]any{"image": "ghcr.io/org/app:v1"}, nil, scalerTrait(props))
	if err != nil {
		return nil, err.Error()
	}
	hpas := generatedHPAs(t, cluster)
	if len(hpas) != 1 {
		t.Fatalf("generated %d HPAs for %v, want 1", len(hpas), props)
	}
	return &hpas[0].Spec, ""
}

func TestScaler_ANullPropertyReadsAsAbsent(t *testing.T) {
	cases := []struct {
		name     string
		withNull map[string]any
		without  map[string]any
		refused  bool // the document without the key is itself refused: both must be, alike
	}{
		// minReplicas and maxReplicas are required unless an environment policy fills them, so
		// without a policy the same refusal is the right answer for a null as for a left-out key.
		{"minReplicas", map[string]any{"minReplicas": nil, "maxReplicas": 5}, map[string]any{"maxReplicas": 5}, true},
		{"maxReplicas", map[string]any{"minReplicas": 2, "maxReplicas": nil}, map[string]any{"minReplicas": 2}, true},
		{"both utilization targets", map[string]any{"minReplicas": 2, "maxReplicas": 5, "cpuUtilization": nil, "memoryUtilization": nil}, map[string]any{"minReplicas": 2, "maxReplicas": 5}, false},
		{"one utilization target beside a set one", map[string]any{"minReplicas": 2, "maxReplicas": 5, "cpuUtilization": 70, "memoryUtilization": nil}, map[string]any{"minReplicas": 2, "maxReplicas": 5, "cpuUtilization": 70}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, gotRefusal := nullScalerResult(t, tc.withNull)
			want, wantRefusal := nullScalerResult(t, tc.without)
			if (wantRefusal != "") != tc.refused {
				t.Fatalf("test bug: the document without the key was refused = %v, want %v (%q)", wantRefusal != "", tc.refused, wantRefusal)
			}
			if gotRefusal != wantRefusal {
				t.Errorf("with a null the scaler says %q, want what it says without the key: %q", gotRefusal, wantRefusal)
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("HPA spec with a null = %+v\nwant the spec without the key  = %+v", got, want)
			}
		})
	}
}

func TestScaler_ANullPropertyReadsAsAbsentOnADirectApply(t *testing.T) {
	apply := func(props map[string]any) *autoscalingv2.HorizontalPodAutoscalerSpec {
		t.Helper()
		trait := scalerTrait(props)
		bundle := newBundle()
		if err := (&traits.ScalerHandler{}).Apply(&trait, newApp("api", sssNamespace), bundle); err != nil {
			t.Fatalf("Apply %v: %v", props, err)
		}
		objs, err := bundle.Applications[0].Generate()
		if err != nil {
			t.Fatalf("Generate %v: %v", props, err)
		}
		for _, o := range objs {
			if hpa, ok := (*o).(*autoscalingv2.HorizontalPodAutoscaler); ok {
				return &hpa.Spec
			}
		}
		t.Fatalf("no HPA generated for %v", props)
		return nil
	}
	got := apply(map[string]any{"minReplicas": 2, "maxReplicas": 5, "cpuUtilization": nil, "memoryUtilization": nil})
	want := apply(map[string]any{"minReplicas": 2, "maxReplicas": 5})
	if !reflect.DeepEqual(got, want) {
		t.Errorf("HPA spec with nulls = %+v\nwant the spec without the keys = %+v", got, want)
	}
}
