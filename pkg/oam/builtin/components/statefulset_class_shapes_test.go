package components_test

import (
	"encoding/json"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin/components"
)

// shapedClaimRule builds a statefulset whose claim templates are whatever Go
// value it was given.
type shapedClaimRule struct{ templates any }

func (shapedClaimRule) ComponentType() string { return "claimer" }
func (shapedClaimRule) PropertySchema() map[string]oam.PropertySchema {
	return map[string]oam.PropertySchema{}
}
func (r shapedClaimRule) LowerComponent(_ *oam.Component, _ oam.LoweringContext) (oam.LoweringResult, error) {
	return oam.LoweringResult{Components: []oam.Component{{Name: "db", Type: "statefulset", Properties: map[string]any{
		"template": map[string]any{"spec": map[string]any{
			"containers": []any{map[string]any{"name": "app", "image": "registry.example/db:1"}},
		}},
		"volumeClaimTemplates": r.templates,
	}}}}, nil
}

// A claim template a rule builds takes the default StorageClass class in every
// Go shape the engine accepts from it, not only the shape a parsed document has
// (go-kure/launcher#2074).
func TestStatefulset_DefaultClassInEveryShapeARuleBuilds(t *testing.T) {
	typed := corev1.PersistentVolumeClaim{
		ObjectMeta: metav1.ObjectMeta{Name: "data"},
		Spec: corev1.PersistentVolumeClaimSpec{
			AccessModes: []corev1.PersistentVolumeAccessMode{corev1.ReadWriteOnce},
			Resources: corev1.VolumeResourceRequirements{
				Requests: corev1.ResourceList{corev1.ResourceStorage: resource.MustParse("1Gi")},
			},
		},
	}
	generic := func() map[string]any {
		return map[string]any{
			"metadata": map[string]any{"name": "data"},
			"spec": map[string]any{
				"accessModes": []any{"ReadWriteOnce"},
				"resources":   map[string]any{"requests": map[string]any{"storage": "1Gi"}},
			},
		}
	}
	shapes := map[string]any{
		"list of any":                  []any{generic()},
		"list of maps":                 []map[string]any{generic()},
		"list of typed claims":         []corev1.PersistentVolumeClaim{typed},
		"typed claim in a list of any": []any{typed},
		"typed spec":                   []any{map[string]any{"metadata": map[string]any{"name": "data"}, "spec": typed.Spec}},
	}
	for name, templates := range shapes {
		t.Run(name, func(t *testing.T) {
			tr := oam.NewTransformer(map[string]oam.ComponentHandler{"statefulset": &components.StatefulsetHandler{}}, map[string]oam.TraitHandler{})
			tr.RegisterComponentLowering(shapedClaimRule{templates})
			app := &oam.Application{
				APIVersion: oam.SupportedAPIVersion, Kind: "Application",
				Metadata: oam.Metadata{Name: "shop", Namespace: "demo"},
				Spec:     oam.ApplicationSpec{Components: []oam.Component{{Name: "c", Type: "claimer"}}},
			}
			cluster, result, prov, err := tr.TransformWithProvenance(app, oam.TransformContext{
				Namespace: "demo",
				Classes:   []oam.ClusterClass{{Name: "standard", Type: "storage.k8s.io/v1/StorageClass", Default: true}},
			})
			if err != nil {
				// A refusal loses no class, but a shape that starts to be refused
				// no longer proves anything here: list it, with why.
				t.Fatalf("refused: %v", err)
			}
			apps, err := oam.GenerateApplications(cluster)
			if err != nil {
				t.Fatalf("GenerateApplications: %v", err)
			}
			var out strings.Builder
			for _, a := range apps {
				for _, o := range a.Objects {
					data, err := json.Marshal(*o)
					if err != nil {
						t.Fatalf("marshal: %v", err)
					}
					out.Write(data)
				}
			}
			if !strings.Contains(out.String(), `"storageClassName":"standard"`) {
				t.Errorf("no claim template took the default class:\n%s", out.String())
			}
			if len(result.Classes) != 1 {
				t.Errorf("Classes = %+v, want one defaulted claim", result.Classes)
			}
			for _, e := range prov.Entries {
				if e.Source.Kind == oam.SourceClass && !strings.HasSuffix(e.Path, ".storageClassName") {
					t.Errorf("%s is reported as coming from the class: %+v", e.Path, e.Source)
				}
			}
		})
	}
}
