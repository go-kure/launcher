package components_test

import (
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin/components"
)

// TestPostgresql_UnknownKeyRefused holds every block of postgresql that reads
// its keys one by one to refusing a key it does not read, named by its path:
// such a key used to be dropped, and the build came out as without it. `backup`,
// `recovery` and `bootstrap` refuse theirs already.
func TestPostgresql_UnknownKeyRefused(t *testing.T) {
	entry := func(kv map[string]any) []any { return []any{kv} }
	cases := []struct {
		name  string
		props map[string]any
		want  string
	}{
		{"monitoring", map[string]any{"monitoring": map[string]any{"zz": 1}}, `monitoring: unrecognized key "zz"`},
		{"custom query", map[string]any{"monitoring": map[string]any{"enabled": true, "customQueries": entry(map[string]any{"name": "q", "key": "k", "zz": 1})}}, `monitoring.customQueries[0]: unrecognized key "zz"`},
		{"pooler", map[string]any{"pooler": map[string]any{"enabled": true, "zz": 1}}, `pooler: unrecognized key "zz"`},
		{"replication", map[string]any{"replication": map[string]any{"zz": 1}}, `replication: unrecognized key "zz"`},
		{"synchronous", map[string]any{"replication": map[string]any{"synchronous": map[string]any{"method": "any", "zz": 1}}}, `replication.synchronous: unrecognized key "zz"`},
		{"postgresql", map[string]any{"postgresql": map[string]any{"zz": 1}}, `postgresql: unrecognized key "zz"`},
		{"inheritedMetadata", map[string]any{"inheritedMetadata": map[string]any{"zz": 1}}, `inheritedMetadata: unrecognized key "zz"`},
		{"affinity", map[string]any{"affinity": map[string]any{"zz": 1}}, `affinity: unrecognized key "zz"`},
		{"external cluster", map[string]any{"externalClusters": entry(map[string]any{"name": "c", "zz": 1})}, `externalClusters[0]: unrecognized key "zz"`},
		{"managed role", map[string]any{"managedRoles": entry(map[string]any{"name": "r", "zz": 1})}, `managedRoles[0]: unrecognized key "zz"`},
		{"database", map[string]any{"databases": entry(map[string]any{"name": "d", "owner": "o", "zz": 1})}, `databases[0]: unrecognized key "zz"`},
		{"extension", map[string]any{"databases": entry(map[string]any{"name": "d", "owner": "o", "extensions": entry(map[string]any{"name": "e", "zz": 1})})}, `databases[0].extensions[0]: unrecognized key "zz"`},
		// A key in another letter case was dropped too, and a null one names
		// nothing the block reads either.
		{"letter case", map[string]any{"monitoring": map[string]any{"Enabled": true}}, `monitoring: unrecognized key "Enabled"`},
		{"null value", map[string]any{"affinity": map[string]any{"zz": nil}}, `affinity: unrecognized key "zz"`},
		// The removed in-tree source keeps the message that names its
		// replacement.
		{"barmanObjectStore", map[string]any{"externalClusters": entry(map[string]any{"name": "c", "barmanObjectStore": map[string]any{}, "zz": 1})}, `externalClusters[0].barmanObjectStore: removed (in-tree Barman Cloud, gone in CloudNativePG 1.31); use recovery.source`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := components.PostgresqlRule{}.Parse(&oam.Component{Name: "db", Type: "postgresql", Properties: tc.props})
			if err == nil {
				t.Fatalf("Parse accepted it, want %q", tc.want)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("Parse: %v, want %q", err, tc.want)
			}
		})
	}
}

// An SSE-C reference without its name or its key names nothing, and the parser
// would write the missing part empty: the document check refuses it, as
// cnpg-objectstore does (go-kure/launcher#2069).
func TestPostgresql_SSECustomerKeyReferenceNeedsBothParts(t *testing.T) {
	for _, part := range []string{"name", "key"} {
		ref := map[string]any{"name": "sse", "key": "k"}
		delete(ref, part)
		store := map[string]any{
			"destinationPath": "s3://bucket",
			"s3Credentials":   map[string]any{"inheritFromIAMRole": true, "sseCustomerKey": ref},
		}
		for path, props := range map[string]map[string]any{
			"backup.objectStore":          {"backup": map[string]any{"objectStore": store}},
			"recovery.source.objectStore": {"recovery": map[string]any{"source": map[string]any{"serverName": "old", "objectStore": store}}},
		} {
			wantErrContaining(t, postgresqlDocumentCheck(props), path+`.s3Credentials.sseCustomerKey: "`+part+`" is required`)
		}
	}
}

// The document check, which a build runs first, refuses the removed in-tree
// source with the same words.
func TestPostgresql_BarmanObjectStoreRefusedByTheDocumentCheck(t *testing.T) {
	err := postgresqlDocumentCheck(map[string]any{"externalClusters": []any{map[string]any{"name": "c", "barmanObjectStore": map[string]any{}}}})
	wantErrContaining(t, err, "externalClusters[].barmanObjectStore: removed (in-tree Barman Cloud, gone in CloudNativePG 1.31); use recovery.source")
}
