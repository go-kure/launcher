package kurel

import (
	"bytes"
	"maps"
	"reflect"
	"strings"
	"testing"

	"sigs.k8s.io/yaml"
)

// These tests pin the pvc trait as the persistentvolumeclaim kind's twin
// (go-kure/launcher#741): the same properties build the same claim on both
// paths, through the real `kurel build` entry point. Only the ownership fields
// may differ — the claim's component label names the owning component on the trait
// path and the claim itself on the kind path — and the owner's delivery traits
// cover the trait's claim as the kind's own cover its claim.

// jobOwnerProps is the properties of the job component that owns a twin's claim.
func jobOwnerProps() map[string]any { return rawJobProps("ghcr.io/example/job:v1.0.0") }

// pvcTwinApp returns an Application holding the claim both ways: the kind
// path as a persistentvolumeclaim component named name, or the trait path as a
// pvc trait of that name on a job component named "owner". ownerTraits are
// trait types added to the component that owns the claim on either path.
func pvcTwinApp(t *testing.T, viaTrait bool, name string, props map[string]any, ownerTraits ...string) string {
	t.Helper()
	var decs []any
	for _, d := range ownerTraits {
		decs = append(decs, map[string]any{"type": d})
	}
	var comp map[string]any
	if viaTrait {
		traitProps := map[string]any{"name": strings.TrimPrefix(name, "owner-")}
		for k, v := range props {
			traitProps[k] = v
		}
		comp = map[string]any{
			"name":       "owner",
			"type":       "job",
			"properties": jobOwnerProps(),
			"traits":     append([]any{map[string]any{"type": "pvc", "properties": traitProps}}, decs...),
		}
	} else {
		comp = map[string]any{"name": name, "type": "persistentvolumeclaim", "properties": props}
		if len(decs) > 0 {
			comp["traits"] = decs
		}
	}
	app := map[string]any{
		"apiVersion": "launcher.gokure.dev/v1alpha1",
		"kind":       "Application",
		"metadata":   map[string]any{"name": "my-app", "namespace": "default"},
		"spec":       map[string]any{"components": []any{comp}},
	}
	out, err := yaml.Marshal(app)
	if err != nil {
		t.Fatalf("marshal app: %v", err)
	}
	return string(out)
}

// buildPVCDocs runs `kurel build` on appYAML and returns stdout split into one
// decoded object per document. Stderr is kept apart, since a force-replace
// claim prints a data-loss warning there.
func buildPVCDocs(t *testing.T, appYAML string) ([]map[string]any, string, error) {
	t.Helper()
	return buildPVCDocsWithProfile(t, appYAML, testClusterYAML)
}

// buildPVCDocsWithProfile is buildPVCDocs against the ClusterProfile profileYAML.
func buildPVCDocsWithProfile(t *testing.T, appYAML, profileYAML string) ([]map[string]any, string, error) {
	t.Helper()
	dir := t.TempDir()
	appPath := writeTempFile(t, dir, "app.yaml", appYAML)
	profilePath := writeTempFile(t, dir, "cluster.yaml", profileYAML)

	var out, errOut bytes.Buffer
	if err := buildInto(&out, &errOut, appPath, profilePath); err != nil {
		return nil, errOut.String(), err
	}
	return decodeDocs(t, out.String()), errOut.String(), nil
}

// decodeDocs decodes the documents of a build's output.
func decodeDocs(t *testing.T, output string) []map[string]any {
	t.Helper()
	var docs []map[string]any
	for _, raw := range strings.Split(output, "\n---\n") {
		if strings.TrimSpace(raw) == "" {
			continue
		}
		var obj map[string]any
		if err := yaml.Unmarshal([]byte(raw), &obj); err != nil {
			t.Fatalf("decoding output document: %v\n%s", err, raw)
		}
		docs = append(docs, obj)
	}
	return docs
}

// claimDoc returns the PersistentVolumeClaim named name among docs.
func claimDoc(t *testing.T, docs []map[string]any, name string) map[string]any {
	t.Helper()
	for _, d := range docs {
		md, _ := d["metadata"].(map[string]any)
		if d["kind"] == "PersistentVolumeClaim" && md["name"] == name {
			return d
		}
	}
	t.Fatalf("no PersistentVolumeClaim %q among %d documents", name, len(docs))
	return nil
}

// TestPVCTwin_SameClaimBothWays builds each intent as a persistentvolumeclaim
// component and as a pvc trait and requires the two claims to be identical
// apart from the one ownership field the trait path changes: the component label,
// which names the owner there.
func TestPVCTwin_SameClaimBothWays(t *testing.T) {
	cases := []struct {
		name  string
		props map[string]any
		// trait is the trait's spelling of the intent, where it differs.
		trait       map[string]any
		ownerTraits []string
	}{
		{name: "size only", props: map[string]any{"size": "5Gi"}},
		{name: "storage class", props: map[string]any{"size": "5Gi", "storageClassName": "fast-csi"},
			trait: map[string]any{"size": "5Gi", "class": "fast"}},
		{name: "null storage class", props: map[string]any{"size": "1Gi", "storageClassName": nil},
			trait: map[string]any{"size": "1Gi", "class": nil}},
		{name: "access modes", props: map[string]any{"size": "1Gi", "accessModes": []any{"ReadWriteMany", "ReadOnlyMany"}}},
		{name: "read write once pod alone", props: map[string]any{"size": "1Gi", "accessModes": []any{"ReadWriteOncePod"}}},
		{name: "null access modes", props: map[string]any{"size": "1Gi", "accessModes": nil}},
		{name: "block volume mode", props: map[string]any{"size": "1Gi", "volumeMode": "Block"}},
		{name: "null volume mode", props: map[string]any{"size": "1Gi", "volumeMode": nil}},
		{name: "selector", props: map[string]any{"size": "1Gi", "selector": map[string]any{
			"matchLabels":      map[string]any{"tier": "archive"},
			"matchExpressions": []any{map[string]any{"key": "zone", "operator": "In", "values": []any{"a", "b"}}},
		}}},
		{name: "data source ref", props: map[string]any{"size": "1Gi", "dataSourceRef": map[string]any{
			"apiGroup": "snapshot.storage.k8s.io", "kind": "VolumeSnapshot", "name": "nightly",
		}}},
		{name: "volume name", props: map[string]any{"size": "1Gi", "volumeName": "pv-archive-0"}},
		{name: "volume attributes class", props: map[string]any{"size": "1Gi", "volumeAttributesClassName": "gold"}},
		{name: "null claim spec fields", props: map[string]any{
			"size": "1Gi", "selector": nil, "dataSourceRef": nil, "volumeName": nil, "volumeAttributesClassName": nil,
		}},
		{name: "force-replace on the owner", props: map[string]any{"size": "1Gi"}, ownerTraits: []string{"force-replace"}},
		{name: "prune-protection on the owner", props: map[string]any{"size": "1Gi"}, ownerTraits: []string{"prune-protection"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.trait == nil {
				tc.trait = tc.props
			}
			kindDocs, kindErr, err := buildPVCDocsWithProfile(t, pvcTwinApp(t, false, "owner-data", tc.props, tc.ownerTraits...), twinClassClusterYAML)
			if err != nil {
				t.Fatalf("kind path: %v\n%s", err, kindErr)
			}
			traitDocs, traitErr, err := buildPVCDocsWithProfile(t, pvcTwinApp(t, true, "owner-data", tc.trait, tc.ownerTraits...), twinClassClusterYAML)
			if err != nil {
				t.Fatalf("trait path: %v\n%s", err, traitErr)
			}
			kindClaim := claimDoc(t, kindDocs, "owner-data")
			traitClaim := claimDoc(t, traitDocs, "owner-data")

			// The ownership field: the component label names whoever owns the
			// claim (go-kure/launcher#788).
			if got := labelOf(kindClaim, kurelComponentLabel); got != "owner-data" {
				t.Errorf("kind claim component label = %q, want %q", got, "owner-data")
			}
			if got := labelOf(traitClaim, kurelComponentLabel); got != "owner" {
				t.Errorf("trait claim component label = %q, want the owner %q", got, "owner")
			}
			for _, claim := range []map[string]any{kindClaim, traitClaim} {
				labels := claim["metadata"].(map[string]any)["labels"].(map[string]any)
				delete(labels, kurelComponentLabel)
				delete(labels, kurelPartLabel)
			}

			if !reflect.DeepEqual(kindClaim, traitClaim) {
				k, _ := yaml.Marshal(kindClaim)
				tr, _ := yaml.Marshal(traitClaim)
				t.Errorf("claims differ beyond the owner's labels\nkind:\n%s\ntrait:\n%s", k, tr)
			}
			// A delivery trait must actually cover the claim, not merely leave
			// both paths alike. It writes nothing on the claim: it sets an intent
			// on the application that holds it (go-kure/launcher#782), which on
			// the trait path is a sub-application the engine carries the owner's
			// intent to.
			assertTwinDeliveryIntent(t, "owner-data", tc.ownerTraits,
				pvcTwinApp(t, false, "owner-data", tc.props, tc.ownerTraits...),
				pvcTwinApp(t, true, "owner-data", tc.trait, tc.ownerTraits...))
			assertNoFluxObjectKeys(t, kindClaim, traitClaim)
		})
	}
}

// twinClassClusterYAML is testClusterYAML plus a default StorageClass class and
// one that serves `fast`.
const twinClassClusterYAML = testClusterYAML + `    - name: platform-ssd
      type: storage.k8s.io/v1/StorageClass
      default: true
    - name: fast-csi
      type: storage.k8s.io/v1/StorageClass
      serves: [fast]
`

// TestPVCTwin_DefaultClassBothWays requires the kind and the trait to take the
// same storageClassName from the ClusterProfile's classes (go-kure/launcher#2074):
// the default class fills an unset or null value on both paths, and the trait's
// alias names the class the kind writes.
func TestPVCTwin_DefaultClassBothWays(t *testing.T) {
	cases := []struct {
		name        string
		kind, trait map[string]any
		want        string // the claim's spec.storageClassName
	}{
		{name: "unset takes the default class", kind: map[string]any{"size": "1Gi"}, trait: map[string]any{"size": "1Gi"}, want: "platform-ssd"},
		{name: "null takes the default class", kind: map[string]any{"size": "1Gi", "storageClassName": nil}, trait: map[string]any{"size": "1Gi", "class": nil}, want: "platform-ssd"},
		{name: "a named class wins", kind: map[string]any{"size": "1Gi", "storageClassName": "fast-csi"}, trait: map[string]any{"size": "1Gi", "class": "fast"}, want: "fast-csi"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var claims []map[string]any
			for _, viaTrait := range []bool{false, true} {
				props := tc.kind
				if viaTrait {
					props = tc.trait
				}
				docs, stderr, err := buildPVCDocsWithProfile(t, pvcTwinApp(t, viaTrait, "owner-data", props), twinClassClusterYAML)
				if err != nil {
					t.Fatalf("viaTrait=%v: %v\n%s", viaTrait, err, stderr)
				}
				claim := claimDoc(t, docs, "owner-data")
				spec, _ := claim["spec"].(map[string]any)
				got, present := spec["storageClassName"]
				if !present {
					got = nil
				}
				if got != tc.want {
					t.Errorf("viaTrait=%v: spec.storageClassName = %#v (present %v), want %#v", viaTrait, got, present, tc.want)
				}
				labels := claim["metadata"].(map[string]any)["labels"].(map[string]any)
				delete(labels, kurelComponentLabel)
				delete(labels, kurelPartLabel)
				claims = append(claims, claim)
			}
			if !reflect.DeepEqual(claims[0], claims[1]) {
				k, _ := yaml.Marshal(claims[0])
				tr, _ := yaml.Marshal(claims[1])
				t.Errorf("claims differ beyond the owner's labels\nkind:\n%s\ntrait:\n%s", k, tr)
			}
		})
	}
}

// roleVolumeTwinApp returns an Application with one role component "api" of
// kind that mounts the claim "api-data" at /data either way: as a pvc volume
// "data" describing the claim, or as an authored pvc trait "data" the
// volume references by claimName "api-data". props are the claim fields as the chosen way
// names them.
func roleVolumeTwinApp(t *testing.T, kind string, viaTrait bool, props map[string]any) string {
	t.Helper()
	vol := map[string]any{"name": "data", "type": "pvc", "mountPath": "/data"}
	comp := map[string]any{"name": "api", "type": kind}
	if viaTrait {
		traitProps := map[string]any{"name": "data"}
		maps.Copy(traitProps, props)
		vol["claimName"] = "api-data"
		comp["traits"] = []any{map[string]any{"type": "pvc", "properties": traitProps}}
	} else {
		maps.Copy(vol, props)
	}
	comp["properties"] = map[string]any{"image": "ghcr.io/example/api:v1.0.0", "volumes": []any{vol}}
	app := map[string]any{
		"apiVersion": "launcher.gokure.dev/v1alpha1",
		"kind":       "Application",
		"metadata":   map[string]any{"name": "my-app", "namespace": "default"},
		"spec":       map[string]any{"components": []any{comp}},
	}
	out, err := yaml.Marshal(app)
	if err != nil {
		t.Fatalf("marshal app: %v", err)
	}
	return string(out)
}

// TestPVCTwin_RoleVolumeTakesTheDefaultClass requires a webservice or worker
// pvc volume and an authored pvc trait to build the same claim on a cluster
// with classes (go-kure/launcher#2074): unset or null takes the default class,
// and a volume's storageClass is the name the trait's alias resolves to. A
// volume's "" requests no class, which the trait cannot write.
func TestPVCTwin_RoleVolumeTakesTheDefaultClass(t *testing.T) {
	cases := []struct {
		name          string
		volume, trait map[string]any // trait nil: no spelling on the trait
		want          string         // the claim's spec.storageClassName
	}{
		{name: "unset takes the default class", volume: map[string]any{"size": "1Gi"}, trait: map[string]any{"size": "1Gi"}, want: "platform-ssd"},
		{name: "null takes the default class", volume: map[string]any{"size": "1Gi", "storageClass": nil}, trait: map[string]any{"size": "1Gi", "class": nil}, want: "platform-ssd"},
		{name: "a named class wins", volume: map[string]any{"size": "1Gi", "storageClass": "fast-csi"}, trait: map[string]any{"size": "1Gi", "class": "fast"}, want: "fast-csi"},
		{name: "authored empty string wins", volume: map[string]any{"size": "1Gi", "storageClass": ""}, want: ""},
	}
	for _, kind := range []string{"webservice", "worker"} {
		for _, tc := range cases {
			t.Run(kind+"/"+tc.name, func(t *testing.T) {
				var claims []map[string]any
				for _, viaTrait := range []bool{false, true} {
					props := tc.volume
					if viaTrait {
						if tc.trait == nil {
							continue
						}
						props = tc.trait
					}
					docs, stderr, err := buildPVCDocsWithProfile(t, roleVolumeTwinApp(t, kind, viaTrait, props), twinClassClusterYAML)
					if err != nil {
						t.Fatalf("viaTrait=%v: %v\n%s", viaTrait, err, stderr)
					}
					claim := claimDoc(t, docs, "api-data")
					spec, _ := claim["spec"].(map[string]any)
					got, present := spec["storageClassName"]
					if !present {
						got = nil
					}
					if got != tc.want {
						t.Errorf("viaTrait=%v: spec.storageClassName = %#v (present %v), want %#v", viaTrait, got, present, tc.want)
					}
					claims = append(claims, claim)
				}
				if len(claims) == 2 && !reflect.DeepEqual(claims[0], claims[1]) {
					v, _ := yaml.Marshal(claims[0])
					tr, _ := yaml.Marshal(claims[1])
					t.Errorf("claims differ\nvolume:\n%s\ntrait:\n%s", v, tr)
				}
			})
		}
	}
}

// claimTemplateApp returns an Application holding one raw statefulset "db" whose
// single volumeClaimTemplates entry "data" is the raw claim the pvc trait's props
// describe: `size` is its storage request and `storageClassName` its class, which
// stays out of the spec when props has no such key.
func claimTemplateApp(t *testing.T, props map[string]any) string {
	t.Helper()
	spec := map[string]any{"accessModes": []any{"ReadWriteOnce"}}
	if size, ok := props["size"]; ok {
		spec["resources"] = map[string]any{"requests": map[string]any{"storage": size}}
	}
	if class, ok := props["storageClassName"]; ok {
		spec["storageClassName"] = class
	}
	entry := map[string]any{"metadata": map[string]any{"name": "data"}, "spec": spec}
	app := map[string]any{
		"apiVersion": "launcher.gokure.dev/v1alpha1",
		"kind":       "Application",
		"metadata":   map[string]any{"name": "my-app", "namespace": "default"},
		"spec": map[string]any{"components": []any{map[string]any{
			"name": "db", "type": "statefulset",
			"properties": rawStatefulsetPropsWith(map[string]any{"volumeClaimTemplates": []any{entry}}),
		}}},
	}
	out, err := yaml.Marshal(app)
	if err != nil {
		t.Fatalf("marshal app: %v", err)
	}
	return string(out)
}

// TestPVCTwin_ClaimTemplateTakesTheDefaultClass requires a statefulset
// volumeClaimTemplates entry to take the same storageClassName from the
// ClusterProfile's classes as an authored pvc trait (go-kure/launcher#2074):
// the default class fills an unset or null value, and an authored name, ""
// included, wins. The template's spec is compared with the trait claim's spec.
func TestPVCTwin_ClaimTemplateTakesTheDefaultClass(t *testing.T) {
	cases := []struct {
		name            string
		template, trait map[string]any // trait nil: no spelling on the trait
		want            string         // spec.storageClassName
	}{
		{name: "unset takes the default class", template: map[string]any{"size": "1Gi"}, trait: map[string]any{"size": "1Gi"}, want: "platform-ssd"},
		{name: "null takes the default class", template: map[string]any{"size": "1Gi", "storageClassName": nil}, trait: map[string]any{"size": "1Gi", "class": nil}, want: "platform-ssd"},
		{name: "a named class wins", template: map[string]any{"size": "1Gi", "storageClassName": "fast-csi"}, trait: map[string]any{"size": "1Gi", "class": "fast"}, want: "fast-csi"},
		{name: "authored empty string wins", template: map[string]any{"size": "1Gi", "storageClassName": ""}, want: ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			docs, stderr, err := buildPVCDocsWithProfile(t, claimTemplateApp(t, tc.template), twinClassClusterYAML)
			if err != nil {
				t.Fatalf("template: %v\n%s", err, stderr)
			}
			var template map[string]any
			for _, d := range docs {
				if d["kind"] != "StatefulSet" {
					continue
				}
				spec, _ := d["spec"].(map[string]any)
				templates, _ := spec["volumeClaimTemplates"].([]any)
				if len(templates) != 1 {
					t.Fatalf("StatefulSet has %d claim templates, want 1", len(templates))
				}
				template, _ = templates[0].(map[string]any)
			}
			if template == nil {
				t.Fatal("no StatefulSet in the output")
			}
			templateSpec, _ := template["spec"].(map[string]any)

			got, present := templateSpec["storageClassName"]
			if !present || got != tc.want {
				t.Errorf("template spec.storageClassName = %#v (present %v), want %q", got, present, tc.want)
			}
			if tc.trait == nil {
				return
			}
			docs, stderr, err = buildPVCDocsWithProfile(t, pvcTwinApp(t, true, "owner-data", tc.trait), twinClassClusterYAML)
			if err != nil {
				t.Fatalf("trait: %v\n%s", err, stderr)
			}
			traitSpec, _ := claimDoc(t, docs, "owner-data")["spec"].(map[string]any)
			if !reflect.DeepEqual(templateSpec, traitSpec) {
				ts, _ := yaml.Marshal(templateSpec)
				tr, _ := yaml.Marshal(traitSpec)
				t.Errorf("specs differ\ntemplate:\n%s\ntrait:\n%s", ts, tr)
			}
		})
	}
}

func labelOf(obj map[string]any, key string) string {
	md, _ := obj["metadata"].(map[string]any)
	labels, _ := md["labels"].(map[string]any)
	v, _ := labels[key].(string)
	return v
}

// TestPVCTwin_SameRefusalsBothWays requires both paths to refuse the same
// malformed properties with the same message. A wrongly typed or out-of-enum
// value, an undeclared key (`dataSource` among them) and a nested object
// missing a required key are refused by the shared property schema before
// either parser runs; the rest by the kind's parser, which the trait now reads
// every claim field through.
func TestPVCTwin_SameRefusalsBothWays(t *testing.T) {
	cases := []struct {
		name  string
		props map[string]any
		want  string
		// wantEnd, when set, is what the refusal must end with.
		wantEnd string
		// kindOnly marks a property the trait does not have.
		kindOnly bool
	}{
		{name: "non-string size", props: map[string]any{"size": 5}, want: "properties.size: expected string"},
		{name: "zero size", props: map[string]any{"size": "0"}, want: "size: must be positive"},
		{name: "invalid size", props: map[string]any{"size": "lots"}, want: "size: invalid quantity"},
		{name: "non-string storage class", props: map[string]any{"size": "1Gi", "storageClassName": 3}, want: "properties.storageClassName: expected string", kindOnly: true},
		{name: "invalid storage class", props: map[string]any{"size": "1Gi", "storageClassName": "Fast_SSD"}, want: "storageClassName: invalid storageClass", kindOnly: true},
		{name: "non-array access modes", props: map[string]any{"size": "1Gi", "accessModes": "ReadWriteOnce"}, want: "properties.accessModes: expected array"},
		{name: "empty access modes", props: map[string]any{"size": "1Gi", "accessModes": []any{}}, want: "accessModes: at least one access mode is required"},
		{name: "empty access mode element", props: map[string]any{"size": "1Gi", "accessModes": []any{""}}, want: `properties.accessModes[0]: value "" not in allowed set`},
		{name: "read write once pod combined", props: map[string]any{"size": "1Gi", "accessModes": []any{"ReadWriteOncePod", "ReadOnlyMany"}}, want: "cannot be combined with other access modes"},
		{name: "empty volume mode", props: map[string]any{"size": "1Gi", "volumeMode": ""}, want: `properties.volumeMode: value "" not in allowed set`},
		{name: "unknown volume mode", props: map[string]any{"size": "1Gi", "volumeMode": "Raw"}, want: "properties.volumeMode: value not in allowed set"},
		{
			name: "data source", props: map[string]any{"size": "1Gi", "dataSource": map[string]any{"kind": "PersistentVolumeClaim", "name": "golden"}},
			want: `properties: unsupported field "dataSource"`,
			// The kind's reason follows the generic refusal on both paths: the
			// trait reads a claim through the kind's parser and gives its hint.
			wantEnd: "); dataSource: not authorable — superseded by dataSourceRef, which the apiserver mirrors back into dataSource when dataSourceRef sets no namespace (and requires dataSource to stay empty when it does); author dataSourceRef instead",
		},
		{name: "empty selector", props: map[string]any{"size": "1Gi", "selector": map[string]any{}}, want: "selector: empty selector"},
		{name: "invalid volume name", props: map[string]any{"size": "1Gi", "volumeName": "PV_Archive"}, want: `volumeName: invalid name "PV_Archive"`},
		{name: "non-string volume name", props: map[string]any{"size": "1Gi", "volumeName": 7}, want: "properties.volumeName: expected string"},
		{name: "data source ref without a name", props: map[string]any{"size": "1Gi", "dataSourceRef": map[string]any{"kind": "PersistentVolumeClaim"}}, want: `properties.dataSourceRef: "name" is required`},
		{name: "invalid volume attributes class", props: map[string]any{"size": "1Gi", "volumeAttributesClassName": "Gold_Class"}, want: `volumeAttributesClassName: invalid name "Gold_Class"`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			for _, viaTrait := range []bool{false, true} {
				if viaTrait && tc.kindOnly {
					continue
				}
				_, stderr, err := buildPVCDocs(t, pvcTwinApp(t, viaTrait, "owner-data", tc.props))
				if err == nil {
					t.Errorf("viaTrait=%v: build succeeded, want a refusal containing %q", viaTrait, tc.want)
					continue
				}
				if !strings.Contains(err.Error(), tc.want) {
					t.Errorf("viaTrait=%v: error %q does not contain %q\n%s", viaTrait, err, tc.want, stderr)
				}
				if !strings.HasSuffix(err.Error(), tc.wantEnd) {
					t.Errorf("viaTrait=%v: error %q does not end with %q", viaTrait, err, tc.wantEnd)
				}
			}
		})
	}
}

// TestPVCTrait_ClaimNameMustBeDNSSubdomain: the trait's `name` becomes the
// claim's name, so it is held to the same DNS-1123 subdomain rule the kind's
// component name is.
func TestPVCTrait_ClaimNameMustBeDNSSubdomain(t *testing.T) {
	_, _, err := buildPVCDocs(t, pvcTwinApp(t, true, "Shared_Data", map[string]any{"size": "1Gi"}))
	if err == nil || !strings.Contains(err.Error(), "Shared_Data") {
		t.Fatalf("err = %v, want a refusal naming the invalid claim name", err)
	}
}
