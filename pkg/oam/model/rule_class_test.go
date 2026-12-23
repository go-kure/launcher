package model_test

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
)

// A claim a model builds takes the default StorageClass class as an authored one
// does, and a class the model writes wins, "" included (go-kure/launcher#2074).

func claimModelParts(claimClass, templateClass string) string {
	return `
    - id: data
      name: data
      type: persistentvolumeclaim@v1
      properties:
        size: 1Gi` + claimClass + `
    - id: db
      name: db
      type: statefulset.apps@v1
      properties:
        template:
          spec:
            containers: [{name: app, image: "registry.example/db:1"}]
        volumeClaimTemplates:
          - metadata: {name: data}
            spec:
              accessModes: [ReadWriteOnce]
              resources: {requests: {storage: 1Gi}}` + templateClass + `
`
}

func TestRule_ModelClaimTakesTheDefaultClass(t *testing.T) {
	const claimPath, templatePath = "storageClassName", "volumeClaimTemplates[0].spec.storageClassName"
	cases := []struct {
		name, claim, template string
		want                  string
		resolved              []oam.ClassResolution
	}{
		{
			name: "none written", want: "standard",
			resolved: []oam.ClassResolution{
				{Component: "orders-data", Path: claimPath, Kind: "storage.k8s.io/v1/StorageClass", Class: "standard", How: oam.ClassDefaulted},
				{Component: "orders-db", Path: templatePath, Kind: "storage.k8s.io/v1/StorageClass", Class: "standard", How: oam.ClassDefaulted},
			},
		},
		{
			name:     "the model asks for no class",
			claim:    "\n        storageClassName: \"\"",
			template: "\n              storageClassName: \"\"",
			want:     "",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tr, _ := registered(t, modelHeader+claimModelParts(tc.claim, tc.template))
			app := &oam.Application{
				APIVersion: oam.SupportedAPIVersion, Kind: "Application",
				Metadata: oam.Metadata{Name: "shop", Namespace: "demo"},
				Spec:     oam.ApplicationSpec{Components: orders()},
			}
			cluster, result, prov, err := tr.TransformWithProvenance(app, oam.TransformContext{
				Namespace: "demo",
				Classes:   []oam.ClusterClass{{Name: "standard", Type: "storage.k8s.io/v1/StorageClass", Default: true}},
			})
			if err != nil {
				t.Fatalf("TransformWithProvenance: %v", err)
			}

			apps, err := oam.GenerateApplications(cluster)
			if err != nil {
				t.Fatalf("GenerateApplications: %v", err)
			}
			got := map[string]any{}
			for _, a := range apps {
				for _, o := range a.Objects {
					data, err := json.Marshal(*o)
					if err != nil {
						t.Fatalf("marshal: %v", err)
					}
					var obj struct {
						Kind     string
						Metadata struct{ Name string }
						Spec     struct {
							StorageClassName     *string
							VolumeClaimTemplates []struct {
								Spec struct{ StorageClassName *string }
							}
						}
					}
					if err := json.Unmarshal(data, &obj); err != nil {
						t.Fatalf("unmarshal: %v", err)
					}
					class := obj.Spec.StorageClassName
					switch {
					case obj.Kind == "StatefulSet" && len(obj.Spec.VolumeClaimTemplates) == 1:
						class = obj.Spec.VolumeClaimTemplates[0].Spec.StorageClassName
					case obj.Kind != "PersistentVolumeClaim":
						continue
					}
					if class != nil {
						got[obj.Kind+"/"+obj.Metadata.Name] = *class
					}
				}
			}
			want := map[string]any{"PersistentVolumeClaim/orders-data": tc.want, "StatefulSet/orders-db": tc.want}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("classes of the claims\n got %v\nwant %v", got, want)
			}

			if !reflect.DeepEqual(result.Classes, tc.resolved) {
				t.Errorf("Classes\n got %+v\nwant %+v", result.Classes, tc.resolved)
			}
			for _, e := range prov.Entries {
				if e.Path != claimPath && e.Path != templatePath {
					continue
				}
				if wantDefault := tc.want != ""; (e.Source.Kind == oam.SourceClass) != wantDefault {
					t.Errorf("%s %s: source %+v, want the class default: %v", e.Component, e.Path, e.Source, wantDefault)
				}
			}
		})
	}
}
