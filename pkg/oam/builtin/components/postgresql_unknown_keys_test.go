package components_test

import (
	"maps"
	"slices"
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

// Every key the schema publishes in one of these blocks is read: a value of a
// type no key takes is refused, by a message that names the key and that value
// or its type. A key published and allowed but never read would be dropped
// without a word.
func TestPostgresql_PublishedKeyIsRead(t *testing.T) {
	schema := components.PostgresqlRule{}.PropertySchema()
	published := func(path string) []string {
		var node oam.PropertySchema
		for i, name := range strings.Split(path, ".") {
			if i == 0 {
				node = schema[name]
			} else {
				node = node.Properties[name]
			}
			if node.Items != nil {
				node = *node.Items
			}
		}
		return slices.Sorted(maps.Keys(node.Properties))
	}
	entry := func(m map[string]any) []any { return []any{m} }
	database := func(extra map[string]any) map[string]any {
		m := map[string]any{"name": "d", "owner": "o"}
		maps.Copy(m, extra)
		return map[string]any{"databases": entry(m)}
	}
	for _, block := range []struct {
		path, label string
		// required holds what the entry needs for the parser to reach a key.
		required map[string]any
		props    func(map[string]any) map[string]any
	}{
		{"monitoring", "monitoring", nil, func(b map[string]any) map[string]any { return map[string]any{"monitoring": b} }},
		{"monitoring.customQueries", "monitoring.customQueries[0]", map[string]any{"name": "q", "key": "k"}, func(b map[string]any) map[string]any {
			return map[string]any{"monitoring": map[string]any{"enabled": true, "customQueries": entry(b)}}
		}},
		{"pooler", "pooler", map[string]any{"enabled": true}, func(b map[string]any) map[string]any { return map[string]any{"pooler": b} }},
		{"replication", "replication", nil, func(b map[string]any) map[string]any { return map[string]any{"replication": b} }},
		{"replication.synchronous", "replication.synchronous", map[string]any{"method": "any"}, func(b map[string]any) map[string]any {
			return map[string]any{"replication": map[string]any{"synchronous": b}}
		}},
		{"postgresql", "postgresql", nil, func(b map[string]any) map[string]any { return map[string]any{"postgresql": b} }},
		{"inheritedMetadata", "inheritedMetadata", nil, func(b map[string]any) map[string]any { return map[string]any{"inheritedMetadata": b} }},
		{"affinity", "affinity", nil, func(b map[string]any) map[string]any { return map[string]any{"affinity": b} }},
		{"externalClusters", "externalClusters[0]", map[string]any{"name": "c"}, func(b map[string]any) map[string]any { return map[string]any{"externalClusters": entry(b)} }},
		{"managedRoles", "managedRoles[0]", map[string]any{"name": "r"}, func(b map[string]any) map[string]any { return map[string]any{"managedRoles": entry(b)} }},
		{"databases", "databases[0]", nil, database},
		{"databases.extensions", "databases[0].extensions[0]", map[string]any{"name": "e"}, func(b map[string]any) map[string]any {
			return database(map[string]any{"extensions": entry(b)})
		}},
	} {
		keys := published(block.path)
		if len(keys) == 0 {
			t.Errorf("%s publishes no key", block.path)
		}
		for _, key := range keys {
			b := maps.Clone(block.required)
			if b == nil {
				b = map[string]any{}
			}
			b[key] = 1.5
			_, err := components.PostgresqlRule{}.Parse(&oam.Component{Name: "db", Type: "postgresql", Properties: block.props(b)})
			if err == nil {
				t.Errorf("%s.%s: 1.5 is accepted, so the key is not read", block.label, key)
				continue
			}
			msg := err.Error()
			if !strings.Contains(msg, key) || (!strings.Contains(msg, "float64") && !strings.Contains(msg, "1.5")) {
				t.Errorf("%s.%s: 1.5 gives %v, want a refusal of that key's value", block.label, key, err)
			}
		}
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
