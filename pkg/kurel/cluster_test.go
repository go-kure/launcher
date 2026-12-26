package kurel_test

import (
	"context"
	"reflect"
	"testing"

	"github.com/go-kure/launcher/pkg/kurel"
	"github.com/go-kure/launcher/pkg/oam"
)

const platformSpec = `  locals:
    - name: image
      expr: "${ 'registry.' + platform.domain('public', 'localtest.me') + '/' + platform.fact('custom/team', 'none') + ':v1' }"
  components:
    - id: web
      type: webservice@v1
      when: "${ platform.hasAPI('postgresql.cnpg.io') || !platform.hasClass('storage.k8s.io/v1/StorageClass') }"
      properties:
        image: "${ locals.image }"
        port: 8080
        env:
          - name: CLUSTER
            value: "${ platform.fact('clusterName', 'laptop') }"
          - name: REGION
            value: "${ platform.fact('region', 'here') }"
`

// The expressions of a package ask the profile, and a fact that the profile does
// not state is that of the values.
func TestExpand_Platform(t *testing.T) {
	profile := kurel.ProfileSource{Name: "prod.yaml", Profile: &oam.ClusterProfile{Spec: oam.ClusterProfileSpec{
		APIs: []string{"postgresql.cnpg.io"},
		Classes: []oam.ClusterClass{{
			Name: "edge", Type: "gateway.networking.k8s.io/v1/Gateway",
			Serves: []string{"public"}, Hostnames: []string{"*.example.com"},
		}},
		Facts: &oam.ClusterFacts{ClusterName: "prod-eu-1", Custom: map[string]string{"team": "shop"}},
	}}}
	values := kurel.Values{Files: []kurel.ValuesFile{{Name: "values.yaml", Data: []byte("facts:\n  region: eu-west\n")}}}
	pkg := load(t, map[string]string{"package.yaml": packageHead + platformSpec})
	for _, tc := range []struct {
		name                   string
		profile                kurel.ProfileSource
		values                 kurel.Values
		image, cluster, region string
	}{
		{"a profile", profile, values, "registry.example.com/shop:v1", "prod-eu-1", "eu-west"},
		{"no profile", kurel.ProfileSource{}, kurel.Values{}, "registry.localtest.me/none:v1", "laptop", "here"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := kurel.Expand(context.Background(), kurel.NewBuiltinTransformer(), pkg, "shop", "apps", tc.values, tc.profile)
			if err != nil {
				t.Fatalf("Expand: %v", err)
			}
			want := []oam.Component{{Name: "shop-web", Type: "webservice@v1", ID: "web", Properties: map[string]any{
				"image": tc.image, "port": 8080,
				"env": []any{
					map[string]any{"name": "CLUSTER", "value": tc.cluster},
					map[string]any{"name": "REGION", "value": tc.region},
				},
			}}}
			if !reflect.DeepEqual(got.Application.Spec.Components, want) {
				t.Errorf("components = %#v, want %#v", got.Application.Spec.Components, want)
			}
		})
	}
}
