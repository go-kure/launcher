package components_test

import (
	"testing"

	"sigs.k8s.io/yaml"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin/registry"
)

// The distributed kinds publish the fields of a zone, of the common settings and
// of the load balancer (go-kure/launcher#2069). The tests below hold the schema
// check, which now reads those, to what a document built without it.

// vmDistributedFamily is the names one distributed kind gives the parts of a zone.
type vmDistributedFamily struct{ kind, cluster, agent, store string }

var vmDistributedFamilies = []vmDistributedFamily{
	{"vm-distributed", "vmcluster", "vmagent", "vmstorage"},
	{"vl-distributed", "vlcluster", "vlagent", "vlstorage"},
}

// zone is a document of one zone with spec as the spec of one of its parts.
func (vmDistributedFamily) zone(part, spec string) string {
	return "zones:\n- name: a\n  " + part + ":\n    spec: " + spec + "\n"
}

func vmDistributedDocument(t *testing.T, doc string) map[string]any {
	t.Helper()
	props := map[string]any{}
	if err := yaml.Unmarshal([]byte(doc), &props); err != nil {
		t.Fatal(err)
	}
	return props
}

func TestDistributedKinds_BuildWhatTheyBuilt(t *testing.T) {
	t.Parallel()
	for _, f := range vmDistributedFamilies {
		for name, doc := range map[string]string{
			"plain":      "zones:\n- name: a\n",
			"null entry": f.zone(f.cluster, "{"+f.store+": {nodeSelector: {k: null, j: x}}}"),
			"null over a common value": "zoneCommon: {" + f.cluster + ": {spec: {" + f.store + ": {nodeSelector: {k: c}}}}}\n" +
				f.zone(f.cluster, "{"+f.store+": {nodeSelector: {k: null}}}"),
			"null argument":        f.zone(f.agent, "{extraArgs: {k: null}}"),
			"null pod label":       f.zone(f.agent, "{podMetadata: {labels: {k: null}}}"),
			"null common argument": "zoneCommon: {" + f.agent + ": {spec: {extraArgs: {k: null}}}}\nzones:\n- name: a\n",
			"null section": "zoneCommon: {" + f.cluster + ": {spec: {" + f.store + ": {replicaCount: 2}}}}\n" +
				f.zone(f.cluster, "{"+f.store+": null}"),
			"null on the load balancer":               "vmauth: {spec: {nodeSelector: {k: null}}}\nzones:\n- name: a\n",
			"other letter case":                       "zones:\n- name: a\n  " + f.cluster + ":\n    Spec: {" + f.store + ": {ReplicaCount: 2}}\n",
			"a required field in another letter case": "zones:\n- Name: a\n",
			"a whole float":                           f.zone(f.cluster, "{"+f.store+": {replicaCount: 2.0}}"),
			"the zone placeholder":                    "zoneCommon: {" + f.agent + ": {spec: {logLevel: \"%ZONE%\", nodeSelector: {z: \"%ZONE%\"}}}}\nzones:\n- name: a\n",
			"values outside the CRD":                  f.zone(f.agent, "{logLevel: loud, logFormat: xml}"),
			"a claim status":                          f.zone(f.agent, "{claimTemplates: [{metadata: {name: d}, status: {phase: Odd}}]}"),
			"an empty common name":                    "zoneCommon: {" + f.cluster + ": {name: x}}\nzones:\n- name: a\n- name: b\n",
		} {
			t.Run(f.kind+"/"+name, func(t *testing.T) {
				written := buildAsWritten(t, f.kind, vmDistributedDocument(t, doc))
				if checked := buildChecked(t, f.kind, vmDistributedDocument(t, doc)); checked != written {
					t.Errorf("the schema check changes the output:\n%s\n%s", written, checked)
				}
			})
		}
	}
}

// A number above the signed range is an integer to the schema check too.
func TestDistributedKinds_BuildAHugeInteger(t *testing.T) {
	props := func() map[string]any {
		rule := map[string]any{"outputs": []any{"total"}, "interval": "1m", "input_relabel_configs": []any{
			map[string]any{"action": "hashmod", "modulus": uint64(1) << 63, "source_labels": []any{"a"}, "target_label": "b"},
		}}
		single := map[string]any{"spec": map[string]any{"streamAggrConfig": map[string]any{"rules": []any{rule}}}}
		return map[string]any{"backendType": "VMSingle", "zones": []any{map[string]any{"name": "a", "vmsingle": single}}}
	}
	written := buildAsWritten(t, "vm-distributed", props())
	if checked := buildChecked(t, "vm-distributed", props()); checked != written {
		t.Errorf("the schema check changes the output:\n%s\n%s", written, checked)
	}
}

// The schema check refuses these, in its own words. The decode refused the null
// list element and the string for an integer; the value outside the set of
// trafficMode built, and only the API server refused it.
func TestDistributedKinds_RefuseAtTheSchemaCheck(t *testing.T) {
	for _, f := range vmDistributedFamilies {
		for name, tc := range map[string]struct{ doc, want string }{
			"a value outside a set, the key in another letter case": {
				doc:  "zones:\n- name: a\n  TrafficMode: sideways\n",
				want: `component "web" (type "` + f.kind + `"): properties.zones[0].TrafficMode: value not in allowed set [read-write read-only write-only maintenance ]`,
			},
			"a null list element": {
				doc:  f.zone(f.agent, "{tolerations: [null]}"),
				want: `component "web" (type "` + f.kind + `"): properties.zones[0].` + f.agent + `.spec.tolerations[0]: null is not a valid array element`,
			},
			"a string for an integer": {
				doc:  f.zone(f.cluster, "{"+f.store+`: {replicaCount: "2"}}`),
				want: `component "web" (type "` + f.kind + `"): properties.zones[0].` + f.cluster + `.spec.` + f.store + `.replicaCount: expected integer, got string`,
			},
		} {
			t.Run(f.kind+"/"+name, func(t *testing.T) {
				handler := registry.ComponentHandlers()[f.kind]
				_, err := oam.NewTransformer(map[string]oam.ComponentHandler{f.kind: handler}, nil).ValidateAuthoredProperties(&oam.Application{Spec: oam.ApplicationSpec{
					Components: []oam.Component{{Name: "web", Type: f.kind, Properties: vmDistributedDocument(t, tc.doc)}},
				}})
				if err == nil || err.Error() != tc.want {
					t.Errorf("err = %v\nwant %s", err, tc.want)
				}
			})
		}
	}
}
