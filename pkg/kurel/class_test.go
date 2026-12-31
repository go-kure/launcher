package kurel

import (
	"slices"
	"strings"
	"testing"

	"sigs.k8s.io/yaml"

	"github.com/go-kure/launcher/pkg/oam"
)

// These tests pin how a `class` alias of a document is resolved against the
// Cluster Profile's StorageClass classes, and how every claim launcher builds
// takes the default class (go-kure/launcher#2074).

const classProfileHead = `apiVersion: launcher.gokure.dev/v1alpha1
kind: ClusterProfile
metadata:
  name: test-cluster
spec:
`

// classProfile serves fast and shared, and has a default class.
const classProfile = classProfileHead + `  classes:
    - {name: local-nvme, type: storage.k8s.io/v1/StorageClass, serves: [fast]}
    - {name: standard, type: storage.k8s.io/v1/StorageClass, default: true}
    - {name: nfs, type: storage.k8s.io/v1/StorageClass, serves: [shared]}
`

// localProfile serves local beside its default class.
const localProfile = classProfileHead + `  classes:
    - {name: standard, type: storage.k8s.io/v1/StorageClass, default: true}
    - {name: node-disk, type: storage.k8s.io/v1/StorageClass, serves: [local]}
`

// defaultOnlyProfile serves no alias.
const defaultOnlyProfile = classProfileHead + `  classes:
    - {name: standard, type: storage.k8s.io/v1/StorageClass, default: true}
`

// classlessProfile states no class at all.
const classlessProfile = classProfileHead + `  classes: []
`

// noDefaultProfile has a class and no default.
const noDefaultProfile = classProfileHead + `  classes:
    - {name: local-nvme, type: storage.k8s.io/v1/StorageClass, serves: [fast]}
`

// classApp is an Application with one job component "owner" holding traits.
func classApp(traits string) string {
	return `apiVersion: launcher.gokure.dev/v1alpha1
kind: Application
metadata:
  name: my-app
  namespace: default
spec:
  components:
    - name: owner
      type: job
      properties:
        template:
          spec:
            restartPolicy: Never
            containers: [{name: app, image: "ghcr.io/example/job:v1.0.0"}]
      traits:
` + traits
}

func claimTrait(props string) string {
	return classApp("        - type: pvc\n          properties: {name: data, size: 1Gi" + props + "}\n")
}

// claimSpec builds app and returns the spec of the claim named name, with the
// warnings the build wrote.
func claimSpec(t *testing.T, app, profile, name string) (map[string]any, string) {
	t.Helper()
	docs, warnings, err := buildPVCDocsWithProfile(t, app, profile)
	if err != nil {
		t.Fatalf("build: %v\n%s", err, warnings)
	}
	return claimDoc(t, docs, name)["spec"].(map[string]any), warnings
}

func wantStorageClass(t *testing.T, spec map[string]any, want string) {
	t.Helper()
	got, present := spec["storageClassName"]
	if want == "" {
		if present {
			t.Errorf("storageClassName = %v, want none", got)
		}
		return
	}
	if got != want {
		t.Errorf("storageClassName = %v (present %v), want %q", got, present, want)
	}
}

func wantModes(t *testing.T, spec map[string]any, want ...string) {
	t.Helper()
	var got []string
	for _, m := range spec["accessModes"].([]any) {
		got = append(got, m.(string))
	}
	if !slices.Equal(got, want) {
		t.Errorf("accessModes = %v, want %v", got, want)
	}
}

func TestClass_PVCTraitResolution(t *testing.T) {
	cases := []struct {
		name    string
		props   string
		profile string
		class   string
		modes   []string
		warn    string
	}{
		{name: "served", props: ", class: fast", profile: classProfile, class: "local-nvme"},
		{name: "local served", props: ", class: local", profile: localProfile, class: "node-disk"},
		{name: "local not served", props: ", class: local", profile: classProfile, class: "standard", warn: `"local"`},
		{name: "not served", props: ", class: bulk", profile: classProfile, class: "standard", warn: `"bulk"`},
		{name: "unwritten", profile: classProfile, class: "standard"},
		{name: "null", props: ", class: null", profile: classProfile, class: "standard"},
		{name: "shared", props: ", class: shared", profile: classProfile, class: "nfs", modes: []string{"ReadWriteMany"}},
		{name: "shared with a written mode", props: ", class: shared, accessModes: [ReadOnlyMany]", profile: classProfile, class: "nfs", modes: []string{"ReadOnlyMany"}},
		{name: "no class, ReadWriteMany", props: ", accessModes: [ReadWriteMany]", profile: classProfile, class: "standard", modes: []string{"ReadWriteMany"}},
		{name: "no classes, unwritten", profile: classlessProfile},
		{name: "no classes, fast", props: ", class: fast", profile: classlessProfile, warn: `"fast"`},
		{name: "no default, bulk", props: ", class: bulk", profile: noDefaultProfile, warn: `"bulk"`},
		{name: "volume name takes the default", props: ", volumeName: pv-0", profile: classProfile, class: "standard"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			spec, warnings := claimSpec(t, claimTrait(tc.props), tc.profile, "owner-data")
			wantStorageClass(t, spec, tc.class)
			modes := tc.modes
			if modes == nil {
				modes = []string{"ReadWriteOnce"}
			}
			wantModes(t, spec, modes...)
			switch {
			case tc.warn == "" && warnings != "":
				t.Errorf("unexpected warning: %s", warnings)
			case tc.warn != "" && !strings.Contains(warnings, tc.warn):
				t.Errorf("warnings %q do not name %s", warnings, tc.warn)
			}
		})
	}
}

func TestClass_PVCTraitRefusals(t *testing.T) {
	cases := []struct {
		name    string
		props   string
		profile string
		want    []string
	}{
		{name: "wrong case", props: ", class: Fast", want: []string{`"Fast"`, `"fast"`}},
		{name: "unknown", props: ", class: gold", want: []string{"unknown class alias", "fast", "bulk", "local", "shared"}},
		{name: "empty", props: `, class: ""`, want: []string{`unknown class alias ""`, "fast"}},
		{name: "a real class name", props: ", class: local-nvme", want: []string{"unknown class alias", "fast"}},
		{name: "alias of another kind", props: ", class: public", want: []string{"unknown class alias", "fast"}},
		{name: "not a string", props: ", class: 3", want: []string{"expected string"}},
		{name: "shared, not served", props: ", class: shared", profile: defaultOnlyProfile, want: []string{`"shared"`, "StorageClass"}},
		{name: "ReadWriteMany with fast", props: ", class: fast, accessModes: [ReadWriteMany]", want: []string{"ReadWriteMany", `"shared"`}},
		{name: "ReadWriteMany with local", props: ", class: local, accessModes: [ReadWriteMany]", profile: localProfile, want: []string{"ReadWriteMany", `"shared"`, `not "local"`}},
		{name: "storageClassName", props: ", storageClassName: standard", want: []string{"storageClassName", "class"}},
		{name: "empty storageClassName", props: `, storageClassName: ""`, want: []string{"storageClassName", "class"}},
		{name: "scope", props: ", scope: fast", want: []string{"scope", "class"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			profile := tc.profile
			if profile == "" {
				profile = classProfile
			}
			_, _, err := buildPVCDocsWithProfile(t, claimTrait(tc.props), profile)
			if err == nil {
				t.Fatal("build succeeded, want a refusal")
			}
			for _, want := range tc.want {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error %q does not name %s", err, want)
				}
			}
		})
	}
}

// transformClass transforms app with a context built in Go, as a consumer does,
// without the document check of the authored properties.
func transformClass(t *testing.T, app string, ctx oam.TransformContext) (*oam.PolicyResult, error) {
	t.Helper()
	tr := NewBuiltinTransformer()
	parsed, err := oam.ParseWithExtraTypes([]byte(app), nil, tr.LowerableTypes())
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	_, result, err := tr.TransformWithPolicy(parsed, ctx)
	return result, err
}

func storageClasses() []oam.ClusterClass {
	const kind = "storage.k8s.io/v1/StorageClass"
	return []oam.ClusterClass{
		{Name: "local-nvme", Type: kind, Serves: []string{"fast"}},
		{Name: "standard", Type: kind, Default: true},
	}
}

func TestClass_TransformContextBuiltInGo(t *testing.T) {
	t.Run("authored storageClassName is refused without the document check", func(t *testing.T) {
		_, err := transformClass(t, claimTrait(", storageClassName: standard"), oam.TransformContext{Classes: storageClasses()})
		if err == nil || !strings.Contains(err.Error(), "class") {
			t.Errorf("err = %v, want a refusal", err)
		}
	})
	t.Run("an unknown alias is refused without the document check", func(t *testing.T) {
		_, err := transformClass(t, claimTrait(", class: local-nvme"), oam.TransformContext{Classes: storageClasses()})
		if err == nil || !strings.Contains(err.Error(), "unknown class alias") {
			t.Errorf("err = %v, want a refusal", err)
		}
	})
	t.Run("invalid classes are refused", func(t *testing.T) {
		classes := append(storageClasses(), oam.ClusterClass{Name: "other", Type: "storage.k8s.io/v1/StorageClass", Default: true})
		_, err := transformClass(t, claimTrait(""), oam.TransformContext{Classes: classes})
		if err == nil || !strings.Contains(err.Error(), "default") {
			t.Errorf("err = %v, want a refusal of the second default", err)
		}
	})
	t.Run("the result lists each resolution", func(t *testing.T) {
		const kind = "storage.k8s.io/v1/StorageClass"
		for _, tc := range []struct {
			props string
			want  oam.ClassResolution
		}{
			{", class: fast", oam.ClassResolution{Component: "owner", Trait: "pvc", Path: "class", Alias: "fast", Kind: kind, Class: "local-nvme", How: oam.ClassServes}},
			{", class: bulk", oam.ClassResolution{Component: "owner", Trait: "pvc", Path: "class", Alias: "bulk", Kind: kind, Class: "standard", How: oam.ClassFellBack}},
			{"", oam.ClassResolution{Component: "owner", Trait: "pvc", Path: "class", Kind: kind, Class: "standard", How: oam.ClassDefaulted}},
		} {
			result, err := transformClass(t, claimTrait(tc.props), oam.TransformContext{Classes: storageClasses()})
			if err != nil {
				t.Fatalf("%q: %v", tc.props, err)
			}
			if want := []oam.ClassResolution{tc.want}; !slices.Equal(result.Classes, want) {
				t.Errorf("%q: Classes = %+v, want %+v", tc.props, result.Classes, want)
			}
		}
	})
}

// TestClass_DocumentKeepsTheAlias: resolution writes the class into a copy.
func TestClass_DocumentKeepsTheAlias(t *testing.T) {
	tr := NewBuiltinTransformer()
	app, err := oam.ParseWithExtraTypes([]byte(claimTrait(", class: fast")), nil, tr.LowerableTypes())
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if _, _, err := tr.TransformWithPolicy(app, oam.TransformContext{Classes: storageClasses()}); err != nil {
		t.Fatalf("transform: %v", err)
	}
	props := app.Spec.Components[0].Traits[0].Properties
	if props["class"] != "fast" {
		t.Errorf("document class = %v, want the alias", props["class"])
	}
}

// TestClass_EveryClaimTakesTheDefaultClass covers the claims that are not a
// pvc trait an author wrote.
func TestClass_EveryClaimTakesTheDefaultClass(t *testing.T) {
	component := func(body string) string {
		return `apiVersion: launcher.gokure.dev/v1alpha1
kind: Application
metadata:
  name: my-app
  namespace: default
spec:
  components:
` + body
	}
	volume := func(typ, class string) string {
		return component("    - name: web\n      type: " + typ + "\n      properties:\n        image: ghcr.io/example/web:v1.0.0\n        volumes:\n          - {name: data, type: pvc, size: 1Gi, mountPath: /data" + class + "}\n")
	}

	for _, typ := range []string{"webservice", "worker"} {
		t.Run(typ+" volume", func(t *testing.T) {
			spec, _ := claimSpec(t, volume(typ, ""), classProfile, "web-data")
			wantStorageClass(t, spec, "standard")
		})
		t.Run(typ+" volume with a written class", func(t *testing.T) {
			spec, _ := claimSpec(t, volume(typ, ", storageClass: hand-picked"), classProfile, "web-data")
			wantStorageClass(t, spec, "hand-picked")
		})
		t.Run(typ+" volume asking for no class", func(t *testing.T) {
			spec, _ := claimSpec(t, volume(typ, `, storageClass: ""`), classProfile, "web-data")
			if got, present := spec["storageClassName"]; !present || got != "" {
				t.Errorf("storageClassName = %v (present %v), want an empty string", got, present)
			}
		})
	}
	t.Run("persistentvolumeclaim component", func(t *testing.T) {
		app := component("    - name: data\n      type: persistentvolumeclaim\n      properties: {size: 1Gi}\n")
		spec, _ := claimSpec(t, app, classProfile, "data")
		wantStorageClass(t, spec, "standard")
	})
	t.Run("statefulset claim template", func(t *testing.T) {
		app := component(`    - name: db
      type: statefulset
      properties:
        template:
          spec:
            containers: [{name: app, image: "ghcr.io/example/db:v1.0.0"}]
        volumeClaimTemplates:
          - metadata: {name: data}
            spec:
              accessModes: [ReadWriteOnce]
              resources: {requests: {storage: 1Gi}}
`)
		docs, warnings, err := buildPVCDocsWithProfile(t, app, classProfile)
		if err != nil {
			t.Fatalf("build: %v\n%s", err, warnings)
		}
		for _, d := range docs {
			if d["kind"] != "StatefulSet" {
				continue
			}
			out, err := yaml.Marshal(d["spec"].(map[string]any)["volumeClaimTemplates"])
			if err != nil {
				t.Fatalf("marshal: %v", err)
			}
			if !strings.Contains(string(out), "storageClassName: standard") {
				t.Errorf("claim templates:\n%s\nwant storageClassName standard", out)
			}
			return
		}
		t.Fatal("no StatefulSet in the output")
	})
}

// A profile states no capabilities: the field is refused, an empty one too.
func TestBuild_ProfileCapabilitiesRefused(t *testing.T) {
	for name, written := range map[string]string{
		"empty":   "  capabilities: {}\n",
		"binding": "  capabilities:\n    expose: {rendering: {ingressClassName: nginx}}\n",
	} {
		t.Run(name, func(t *testing.T) {
			_, _, err := buildPVCDocsWithProfile(t, exposeTrait("hostnames: [app.example.com]"), routeProfile+written)
			requireRefused(t, err, "spec.capabilities", "states no capabilities", "spec.classes")
		})
	}
}
