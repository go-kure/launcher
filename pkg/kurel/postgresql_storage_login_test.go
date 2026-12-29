package kurel

import (
	"slices"
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
)

// These tests pin `storage.class` and `credentialsSecret` of a postgresql
// component (go-kure/launcher#2079).

// postgresqlApp is an Application with one postgresql component "db"; props are
// what its properties hold beside the version.
func postgresqlApp(props string) string {
	return oneComponent("db", "postgresql", `{version: "17"`+props+`}`)
}

// clusterSpec builds app and returns the spec of its Cluster, with the warnings
// the build wrote.
func clusterSpec(t *testing.T, app, profile string) (map[string]any, string) {
	t.Helper()
	docs, warnings, err := buildPVCDocsWithProfile(t, app, profile)
	if err != nil {
		t.Fatalf("build: %v\n%s", err, warnings)
	}
	clusters := kindDocs(docs, "Cluster")
	if len(clusters) != 1 {
		t.Fatalf("Clusters = %d, want 1", len(clusters))
	}
	return clusters[0]["spec"].(map[string]any), warnings
}

func TestPostgresqlStorageClass(t *testing.T) {
	for _, tc := range []struct {
		name    string
		props   string
		profile string
		class   string
		warn    string
	}{
		{name: "served", props: ", storage: {class: fast}", profile: classProfile, class: "local-nvme"},
		{name: "shared", props: ", storage: {class: shared}", profile: classProfile, class: "nfs"},
		{name: "not served", props: ", storage: {class: bulk}", profile: classProfile, class: "standard", warn: `"bulk"`},
		{name: "unwritten", profile: classProfile, class: "standard"},
		{name: "null storage", props: ", storage: null", profile: classProfile, class: "standard"},
		{name: "empty storage", props: ", storage: {}", profile: classProfile, class: "standard"},
		{name: "null class", props: ", storage: {class: null}", profile: classProfile, class: "standard"},
		{name: "no classes, unwritten", profile: classlessProfile},
		{name: "no classes, fast", props: ", storage: {class: fast}", profile: classlessProfile, warn: `"fast"`},
		{name: "no default, unwritten", profile: noDefaultProfile},
		{name: "no default, bulk", props: ", storage: {class: bulk}", profile: noDefaultProfile, warn: `"bulk"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			spec, warnings := clusterSpec(t, postgresqlApp(tc.props+", storageSize: 5Gi"), tc.profile)
			want := "{size: 5Gi}"
			if tc.class != "" {
				want = "{size: 5Gi, storageClass: " + tc.class + "}"
			}
			wantYAML(t, "storage", spec["storage"], want)
			switch {
			case tc.warn == "" && warnings != "":
				t.Errorf("unexpected warning: %s", warnings)
			case tc.warn != "" && !strings.Contains(warnings, tc.warn):
				t.Errorf("warnings %q do not name %s", warnings, tc.warn)
			}
		})
	}
}

func TestPostgresqlStorageClassRefusals(t *testing.T) {
	for _, tc := range []struct {
		name    string
		props   string
		profile string
		want    []string
	}{
		{name: "wrong case", props: ", storage: {class: Fast}", want: []string{"storage.class", `"Fast"`, `"fast"`}},
		{name: "unknown", props: ", storage: {class: gold}", want: []string{"storage.class", "unknown class alias", "bulk"}},
		{name: "empty", props: `, storage: {class: ""}`, want: []string{"storage.class", `unknown class alias ""`}},
		{name: "a real class name", props: ", storage: {class: local-nvme}", want: []string{"unknown class alias", "fast"}},
		{name: "not a string", props: ", storage: {class: 3}", want: []string{"storage.class"}},
		{name: "unknown key", props: ", storage: {size: 5Gi}", want: []string{"storage", "size"}},
		{name: "not an object", props: ", storage: fast", want: []string{"storage"}},
		{name: "shared, not served", props: ", storage: {class: shared}", profile: defaultOnlyProfile, want: []string{`"shared"`, "StorageClass"}},
		{name: "shared, no classes", props: ", storage: {class: shared}", profile: classlessProfile, want: []string{`"shared"`, "StorageClass"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			profile := tc.profile
			if profile == "" {
				profile = classProfile
			}
			_, _, err := buildPVCDocsWithProfile(t, postgresqlApp(tc.props), profile)
			requireRefused(t, err, tc.want...)
		})
	}
}

// The report lists the class of a postgresql as it lists a pvc trait's.
func TestPostgresqlStorageClassReport(t *testing.T) {
	const kind = "storage.k8s.io/v1/StorageClass"
	for _, tc := range []struct {
		props string
		want  oam.ClassResolution
	}{
		{", storage: {class: fast}", oam.ClassResolution{Component: "db", Path: "storage.class", Alias: "fast", Kind: kind, Class: "local-nvme", How: oam.ClassServes}},
		{", storage: {class: bulk}", oam.ClassResolution{Component: "db", Path: "storage.class", Alias: "bulk", Kind: kind, Class: "standard", How: oam.ClassFellBack}},
		{"", oam.ClassResolution{Component: "db", Path: "storage.class", Kind: kind, Class: "standard", How: oam.ClassDefaulted}},
	} {
		result, err := transformClass(t, postgresqlApp(tc.props), oam.TransformContext{Classes: storageClasses()})
		if err != nil {
			t.Fatalf("%q: %v", tc.props, err)
		}
		if want := []oam.ClassResolution{tc.want}; !slices.Equal(result.Classes, want) {
			t.Errorf("%q: Classes = %+v, want %+v", tc.props, result.Classes, want)
		}
	}
}

func TestPostgresqlCredentialsSecret(t *testing.T) {
	for _, tc := range []struct {
		name      string
		props     string
		bootstrap string
	}{
		{name: "alone", props: ", credentialsSecret: shop-login", bootstrap: "{initdb: {secret: {name: shop-login}}}"},
		{
			name:      "with database and owner",
			props:     ", credentialsSecret: shop-login, bootstrap: {initdb: {database: notes, owner: notes}}",
			bootstrap: "{initdb: {database: notes, owner: notes, secret: {name: shop-login}}}",
		},
		{name: "null", props: ", credentialsSecret: null"},
		{name: "left out"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			spec, _ := clusterSpec(t, postgresqlApp(tc.props), classlessProfile)
			if tc.bootstrap == "" {
				if got, present := spec["bootstrap"]; present {
					t.Errorf("bootstrap = %v, want none", got)
				}
				return
			}
			wantYAML(t, "bootstrap", spec["bootstrap"], tc.bootstrap)
		})
	}
}

func TestPostgresqlCredentialsSecretRefusals(t *testing.T) {
	const external = ", externalClusters: [{name: old, connectionParameters: {host: old-rw}}]"
	for _, tc := range []struct {
		name, props string
		want        []string
	}{
		{name: "empty", props: `, credentialsSecret: ""`, want: []string{"credentialsSecret", "empty"}},
		{name: "not a string", props: ", credentialsSecret: {name: x}", want: []string{"credentialsSecret"}},
		{
			name:  "with recovery",
			props: ", credentialsSecret: shop-login, recovery: {source: {serverName: old, objectStoreName: old-store}}",
			want:  []string{"credentialsSecret", "recovery.secret.name"},
		},
		{
			name:  "with pg_basebackup",
			props: ", credentialsSecret: shop-login, bootstrap: {pg_basebackup: {source: old}}" + external,
			want:  []string{"credentialsSecret", "bootstrap.pg_basebackup"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, _, err := buildPVCDocsWithProfile(t, postgresqlApp(tc.props), classlessProfile)
			requireRefused(t, err, tc.want...)
		})
	}
}
