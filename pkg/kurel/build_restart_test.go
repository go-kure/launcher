package kurel

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
)

// restartPkg is a ConfigMap, a Deployment that reads it and a Job that does too.
func restartPkg(value string) string {
	return buildPkgHead + "  components:\n" +
		buildPkgManifests("settings", "apiVersion: v1\nkind: ConfigMap\nmetadata: {name: settings}\ndata: {level: "+value+"}\n") +
		buildPkgManifests("reader", `apiVersion: apps/v1
kind: Deployment
metadata: {name: reader}
spec:
  selector: {matchLabels: {app: reader}}
  template:
    metadata: {labels: {app: reader}}
    spec:
      containers:
        - name: c
          image: ghcr.io/example/api:v1.0.0
          envFrom: [{configMapRef: {name: settings}}]
---
apiVersion: batch/v1
kind: Job
metadata: {name: once}
spec:
  template:
    spec:
      restartPolicy: Never
      containers:
        - name: c
          image: ghcr.io/example/api:v1.0.0
          envFrom: [{configMapRef: {name: settings}}]`)
}

// One changed byte of a ConfigMap changes that ConfigMap and one annotation of
// each Deployment that reads it, and nothing else.
func TestBuild_RestartOnChange(t *testing.T) {
	objects := func(value string) (map[string]map[string]any, BuildReport) {
		res := mustBuild(t, buildInput(t, restartPkg(value)))
		out := map[string]map[string]any{}
		for _, o := range res.Objects {
			data, err := json.Marshal(*o)
			if err != nil {
				t.Fatal(err)
			}
			var m map[string]any
			if err := json.Unmarshal(data, &m); err != nil {
				t.Fatal(err)
			}
			out[fmt.Sprintf("%s/%s", m["kind"], (*o).GetName())] = m
		}
		return out, res.Report
	}
	before, report := objects("info")
	after, _ := objects("infp")

	if want := []oam.WorkloadRef{{Kind: "Job", Name: "once"}}; !slices.Equal(report.ReadsEachRun, want) {
		t.Errorf("reads each run = %+v, want %+v", report.ReadsEachRun, want)
	}
	take := func(objects map[string]map[string]any) string {
		template := objects["Deployment/reader"]["spec"].(map[string]any)["template"].(map[string]any)
		annotations, _ := template["metadata"].(map[string]any)["annotations"].(map[string]any)
		sum, _ := annotations["checksum/settings"].(string)
		delete(annotations, "checksum/settings")
		return sum
	}
	one, two := take(before), take(after)
	if len(one) != 64 || len(two) != 64 || one == two {
		t.Errorf("checksums %q and %q, want two different SHA-256 digests", one, two)
	}
	var changed []string
	for name := range before {
		if !reflect.DeepEqual(before[name], after[name]) {
			changed = append(changed, name)
		}
	}
	if want := []string{"ConfigMap/settings"}; len(before) != 3 || !slices.Equal(changed, want) {
		t.Errorf("of %d objects, changed beside the annotation = %q, want %q", len(before), changed, want)
	}
}

// A `secret` trait's Secret is filled outside the build, so it restarts nothing.
func TestBuild_ReportsUnrestartedSecrets(t *testing.T) {
	doc := buildPkgHead + "  components:\n" + buildWeb("web", "      traits:\n        - {type: secret@v1, properties: {"+dbTrait+"}}\n")
	in := buildInput(t, doc)
	in.Profile = secretProfile(t, secretTraitProfile)
	res := mustBuild(t, in)
	got := res.Report.UnrestartedSecrets
	want := []oam.WorkloadRef{{Kind: "Deployment", Name: "shop-web"}}
	if len(got) != 1 || got[0].SecretName != "shop-db" || !slices.Equal(got[0].Workloads, want) {
		t.Errorf("unrestarted = %+v, want shop-db on Deployment/shop-web", got)
	}
}
