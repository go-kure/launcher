package registry_test

import (
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
)

// These tests hold the provenance report to the fills of a decorating trait
// (go-kure/launcher#1580): a trait that wraps its component's config adds no
// sub-application, so the runtime reads its fills once the build is done, under
// the trait's own owner. The topology-spread trait fills the constraints a
// Deployment gets from its replica count.

const spreadPath = "topologySpreadConstraints"

func spreadDeployment(props map[string]any, traits ...oam.Trait) oam.Component {
	return oam.Component{Name: "app", Type: "deployment", Properties: rawDeploymentProps("app", "registry.example/app:1", props), Traits: traits}
}

func spreadTrait() oam.Trait {
	return oam.Trait{Type: "topology-spread", Properties: map[string]any{}}
}

func TestDecoratorFills_TopologySpreadReportsTheConstraintsItWrites(t *testing.T) {
	scaler := oam.Trait{Type: "scaler", Properties: map[string]any{"minReplicas": 2, "maxReplicas": 5}}
	cases := []struct {
		name string
		comp oam.Component
		want bool
	}{
		{"three replicas", spreadDeployment(map[string]any{"replicas": 3}, spreadTrait()), true},
		{"two replicas", spreadDeployment(map[string]any{"replicas": 2}, spreadTrait()), true},
		// BuildTopologySpreadConstraints returns nil at one replica: nothing is filled.
		{"one replica", spreadDeployment(map[string]any{"replicas": 1}, spreadTrait()), false},
		// The count is the scaler's minimum, a trait that comes after this one.
		{"scaler minimum of two, applied after the trait", spreadDeployment(nil, spreadTrait(), scaler), true},
		{"scaler minimum of two, applied before the trait", spreadDeployment(nil, scaler, spreadTrait()), true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			prov, _ := policyProvenanceFor(t, &oam.NoopPolicy{}, tc.comp)
			got, ok := entriesOf(prov, owner{component: "app", trait: "topology-spread"})[spreadPath]
			want := oam.Source{Kind: oam.SourceBuiltin, Ref: "topology-spread.topologySpreadConstraints"}
			switch {
			case tc.want && got != want:
				t.Errorf("%s = %+v (held: %v), want %+v", spreadPath, got, ok, want)
			case !tc.want && ok:
				t.Errorf("%s = %+v, want no entry: the trait writes no constraint", spreadPath, got)
			}
		})
	}
}

// The component's own fills are not read a second time under a trait that
// leaves the component's config alone: the scaler adds a sub-application and
// reports its own fills, and none of the workload's. The workload is a worker:
// the raw deployment, statefulset and daemonset fill nothing
// (go-kure/launcher#1629), so one of them would have no fill to leak and the
// check would hold nothing. The worker's fills are reported on its deployment
// member.
func TestDecoratorFills_ATraitThatDoesNotWrapReportsNothingOfTheComponents(t *testing.T) {
	scaler := oam.Trait{Type: "scaler", Properties: map[string]any{"minReplicas": 2, "maxReplicas": 5}}
	worker := workload("app", "worker", nil)
	worker.Traits = []oam.Trait{scaler}
	prov, _ := policyProvenanceFor(t, &oam.NoopPolicy{}, worker)
	if own := entriesOf(prov, workerOwner); own["resources.requests.cpu"].Kind != oam.SourceBuiltin {
		t.Fatalf("control: the worker's own fill is not reported: %v", own)
	}
	got := entriesOf(prov, owner{component: "app", member: "role-deployment", trait: "scaler"})
	if _, ok := got["resources.requests.cpu"]; ok {
		t.Errorf("the deployment's fill was read under the scaler: %v", got)
	}
	if _, ok := got["cpuUtilization"]; !ok {
		t.Errorf("the scaler's own fill is gone: %v", got)
	}
}

// The report changes nothing the transform produces: the objects generated
// with it on equal those generated with it off, so reading a decorator's fills
// leaves its config as it was.
func TestDecoratorFills_ReportDoesNotChangeTheOutput(t *testing.T) {
	scaler := oam.Trait{Type: "scaler", Properties: map[string]any{"minReplicas": 2, "maxReplicas": 5}}
	for name, comp := range map[string]oam.Component{
		"three replicas": spreadDeployment(map[string]any{"replicas": 3}, spreadTrait()),
		"one replica":    spreadDeployment(map[string]any{"replicas": 1}, spreadTrait()),
		"under a scaler": spreadDeployment(nil, spreadTrait(), scaler),
	} {
		t.Run(name, func(t *testing.T) {
			p := &oam.NoopPolicy{}
			app := &oam.Application{
				APIVersion: oam.SupportedAPIVersion,
				Kind:       "Application",
				Metadata:   oam.Metadata{Name: "probe", Namespace: "default"},
				Spec:       oam.ApplicationSpec{Components: []oam.Component{comp}},
			}
			cluster, _, err := newTransformer().TransformWithPolicy(app, oam.TransformContext{Namespace: "default", Policy: p})
			if err != nil {
				t.Fatalf("TransformWithPolicy: %v", err)
			}
			_, reported := policyProvenanceFor(t, p, comp)
			if string(manifestsOf(t, cluster)) != string(reported) {
				t.Errorf("the generated objects differ with the report on")
			}
		})
	}
}

// Generate stops at the first Deployment it refuses and the build fails, so a
// later Deployment that would get constraints reports nothing.
func TestDecoratorFills_ARefusedDeploymentReportsNothing(t *testing.T) {
	inline := "apiVersion: apps/v1\nkind: Deployment\nmetadata:\n  name: a\nspec:\n  replicas: 3\n  selector:\n    matchLabels:\n      app: a\n" +
		"  template:\n    metadata:\n      labels:\n        app: a\n    spec:\n      containers:\n      - name: a\n        image: registry.example/a:1\n" +
		"      topologySpreadConstraints:\n      - maxSkew: 1\n        topologyKey: zone\n        whenUnsatisfiable: DoNotSchedule\n        labelSelector:\n          matchLabels:\n            app: a\n" +
		"---\n" +
		"apiVersion: apps/v1\nkind: Deployment\nmetadata:\n  name: b\nspec:\n  replicas: 3\n  selector:\n    matchLabels:\n      app: b\n" +
		"  template:\n    metadata:\n      labels:\n        app: b\n    spec:\n      containers:\n      - name: b\n        image: registry.example/b:1\n"
	comp := oam.Component{Name: "app", Type: "manifests", Properties: map[string]any{"inline": inline}, Traits: []oam.Trait{spreadTrait()}}
	// The transform itself accepts the document: only generating it fails, so
	// the report is read without generating, as TransformWithProvenance does.
	app := &oam.Application{
		APIVersion: oam.SupportedAPIVersion,
		Kind:       "Application",
		Metadata:   oam.Metadata{Name: "probe", Namespace: "default"},
		Spec:       oam.ApplicationSpec{Components: []oam.Component{comp}},
	}
	_, _, prov, err := newTransformer().TransformWithProvenance(app, oam.TransformContext{Namespace: "default", Policy: &oam.NoopPolicy{}})
	if err != nil {
		t.Fatalf("TransformWithProvenance: %v", err)
	}
	if got, ok := entriesOf(prov, owner{component: "app", trait: "topology-spread"})[spreadPath]; ok {
		t.Errorf("%s = %+v, want no entry: Generate refuses the first Deployment", spreadPath, got)
	}
}
