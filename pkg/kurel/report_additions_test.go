package kurel

import (
	"context"
	"slices"
	"testing"
	"testing/fstest"

	"github.com/go-kure/launcher/pkg/oam"
)

// The report says each feature of the package, on or off, and who decided it:
// its default, or the values file or `--set` path that wrote `enabled`.
func TestBuild_ReportsFeatures(t *testing.T) {
	doc := buildPkgHead + `  inputs:
    database: {type: object, enabledByDefault: true, properties: {size: {type: string, default: 5Gi}}}
    cache: {type: object, enabledByDefault: false, properties: {size: {type: string, default: 1Gi}}}
    mail: {type: boolean, default: true}
  components:
` + buildWeb("web", "")

	for name, tc := range map[string]struct {
		files []string
		set   []string
		want  []BuiltFeature
	}{
		"nothing written": {
			want: []BuiltFeature{{Name: "cache", Source: "default"}, {Name: "database", On: true, Source: "default"}},
		},
		// A file that writes another field of the group did not decide.
		"only another field written": {
			files: []string{"database: {size: 9Gi}\n"},
			want:  []BuiltFeature{{Name: "cache", Source: "default"}, {Name: "database", On: true, Source: "default"}},
		},
		"switched off by a file": {
			files: []string{"database: {enabled: false}\n", "database: {size: 9Gi}\n"},
			want:  []BuiltFeature{{Name: "cache", Source: "default"}, {Name: "database", Source: "a.yaml"}},
		},
		"a later file takes the switch back with null": {
			files: []string{"database: {enabled: false}\n", "database: {enabled: null}\n"},
			want:  []BuiltFeature{{Name: "cache", Source: "default"}, {Name: "database", On: true, Source: "default"}},
		},
		"switched on by --set": {
			set:  []string{"cache.enabled=true"},
			want: []BuiltFeature{{Name: "cache", On: true, Source: "--set cache.enabled"}, {Name: "database", On: true, Source: "default"}},
		},
	} {
		t.Run(name, func(t *testing.T) {
			in := buildInput(t, doc)
			in.Values = Values{Files: files(tc.files...), Set: tc.set}
			if got := mustBuild(t, in).Report.Features; !slices.Equal(got, tc.want) {
				t.Errorf("features = %+v, want %+v", got, tc.want)
			}
		})
	}
}

// Each secret names the components that declare it, and the one ExternalSecret
// stays with the first declaration.
func TestBuild_ReportsWhoReadsASecret(t *testing.T) {
	doc := buildPkgHead + "  components:\n" +
		secretPkgComponent("worker", "", dbTrait) +
		secretPkgComponent("api", "", dbTrait)
	in := buildInput(t, doc)
	in.Profile = secretProfile(t, secretTraitProfile)
	got := mustBuild(t, in)

	if len(got.Report.Secrets) != 1 {
		t.Fatalf("secrets = %+v, want one", got.Report.Secrets)
	}
	if want := []string{"shop-api", "shop-worker"}; !slices.Equal(got.Report.Secrets[0].ReadBy, want) {
		t.Errorf("read by %q, want %q", got.Report.Secrets[0].ReadBy, want)
	}
	externals := 0
	for _, o := range got.Report.Objects {
		if o.Kind == "ExternalSecret" {
			externals++
		}
	}
	if externals != 1 {
		t.Errorf("objects = %+v, want one ExternalSecret", got.Report.Objects)
	}
}

// The report says the host names the routes answer on, by component of the
// package: a component a model emits is not named.
func TestBuild_ReportsHosts(t *testing.T) {
	expose := func(hosts string) string {
		return "{type: expose@v1, properties: {class: public, classType: gateway, hostnames: [" + hosts + "]}}"
	}
	part := checkDoc("site.example.test", "  outputs: {}\n  components:\n    - id: web\n      type: webservice@v1\n"+
		"      properties: {image: \"ghcr.io/example/site:v1.0.0\", port: 8080}\n      traits:\n        - "+expose("front.edge.example.com")+"\n")
	doc := buildPkgHead + "  components:\n" +
		buildWeb("web", "      traits:\n        - "+expose("b.edge.example.com, a.edge.example.com")+"\n") +
		"    - id: front\n      type: site.example.test@v1\n      properties: {}\n"
	pkg, err := Load(context.Background(), fstest.MapFS{
		"package.yaml": {Data: []byte(doc)},
		"models.yaml":  {Data: []byte(part)},
	})
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	// The build writes a NetworkPolicy for the Gateway's traffic.
	profile := pairProfile("edge", false) + "  apis: [networking.k8s.io/v1/NetworkPolicy]\n"
	got := mustBuild(t, BuildInput{Package: pkg, Name: "shop", Namespace: "prod", Profile: secretProfile(t, profile)}).Report.Hosts

	want := []oam.RouteHost{
		{Component: "shop-front", Host: "front.edge.example.com"},
		{Component: "shop-web", Host: "a.edge.example.com"},
		{Component: "shop-web", Host: "b.edge.example.com"},
	}
	if !slices.Equal(got, want) {
		t.Errorf("hosts = %+v, want %+v", got, want)
	}
}

// A List of a manifests component stands for its members, in the objects and in
// the API kinds alike, and a List with null items for none.
func TestBuild_ReportsTheMembersOfAList(t *testing.T) {
	list := "apiVersion: v1\nkind: List\nitems:\n" +
		"  - {apiVersion: v1, kind: ConfigMap, metadata: {name: one}, data: {a: b}}\n" +
		"  - {apiVersion: v1, kind: ConfigMap, metadata: {name: two}, data: {a: b}}\n"
	empty := "apiVersion: v1\nkind: List\nmetadata: {name: nothing}\nitems:\n"
	// The empty one comes with the other: a source with no object is refused.
	doc := buildPkgHead + "  components:\n" + buildPkgManifests("both", list+"---\n"+empty)
	got := mustBuild(t, buildInput(t, doc)).Report

	want := []BuiltObject{{APIVersion: "v1", Kind: "ConfigMap", Name: "one"}, {APIVersion: "v1", Kind: "ConfigMap", Name: "two"}}
	if !slices.Equal(got.Objects, want) {
		t.Errorf("objects = %+v, want %+v", got.Objects, want)
	}
	if apis := []string{"v1/ConfigMap"}; !slices.Equal(got.APIs, apis) {
		t.Errorf("APIs = %q, want %q", got.APIs, apis)
	}
}
