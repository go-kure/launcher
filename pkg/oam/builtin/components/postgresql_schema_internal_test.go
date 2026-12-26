package components

import (
	"fmt"
	"maps"
	"slices"
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
)

// Each block the parser reads key by key publishes exactly those keys and no
// other (go-kure/launcher#2069): a key added to the parser's list and not to
// the schema is refused by the document check, and one declared and not listed
// is refused by the parser.
func TestPostgresqlSchema_DeclaresReadKeys(t *testing.T) {
	schema := PostgresqlRule{}.PropertySchema()
	at := func(path ...string) oam.PropertySchema {
		node := schema[path[0]]
		for _, name := range path[1:] {
			if node.Items != nil {
				node = *node.Items
			}
			node = node.Properties[name]
		}
		if node.Items != nil {
			node = *node.Items
		}
		return node
	}
	for _, c := range []struct {
		path []string
		keys []string
	}{
		{[]string{"storage"}, postgresqlStorageKeys},
		{[]string{"monitoring"}, postgresqlMonitoringKeys},
		{[]string{"monitoring", "customQueries"}, postgresqlCustomQueryKeys},
		{[]string{"pooler"}, postgresqlPoolerKeys},
		{[]string{"replication"}, postgresqlReplicationKeys},
		{[]string{"replication", "synchronous"}, postgresqlSynchronousKeys},
		{[]string{"postgresql"}, postgresqlServerKeys},
		{[]string{"inheritedMetadata"}, postgresqlInheritedMetadataKeys},
		{[]string{"affinity"}, postgresqlAffinityKeys},
		{[]string{"externalClusters"}, postgresqlExternalClusterKeys},
		{[]string{"managedRoles"}, postgresqlManagedRoleKeys},
		{[]string{"databases"}, postgresqlDatabaseKeys},
		{[]string{"databases", "extensions"}, postgresqlExtensionKeys},
	} {
		node := at(c.path...)
		want := slices.Sorted(slices.Values(c.keys))
		if got := slices.Sorted(maps.Keys(node.Properties)); !slices.Equal(got, want) {
			t.Errorf("%v declares %v, the parser reads %v", c.path, got, want)
		}
		if node.AdditionalProperties {
			t.Errorf("%v is open: an undeclared key passes the document check", c.path)
		}
	}
}

// In both object stores, a part of a Secret reference is marked required where
// the parser refuses it left out, and on the SSE-C reference, which the document
// check alone refuses; a field the parser holds to a fixed set publishes that
// set.
func TestPostgresqlSchema_ObjectStoresFollowTheParser(t *testing.T) {
	schema := PostgresqlRule{}.PropertySchema()
	for path, store := range map[string]oam.PropertySchema{
		"backup.objectStore":              schema["backup"].Properties["objectStore"],
		postgresqlRecoveryObjectStorePath: schema["recovery"].Properties["source"].Properties["objectStore"],
	} {
		var marked []string
		var walk func(prefix string, node oam.PropertySchema)
		walk = func(prefix string, node oam.PropertySchema) {
			for name, child := range node.Properties {
				if child.Required {
					marked = append(marked, prefix+"."+name)
				}
				walk(prefix+"."+name, child)
			}
		}
		walk("endpointCA", store.Properties["endpointCA"])
		walk("s3Credentials", store.Properties["s3Credentials"])
		slices.Sort(marked)
		want := append(slices.Collect(maps.Keys(postgresqlSecretKeyRefsRequired)),
			"s3Credentials.sseCustomerKey.key", "s3Credentials.sseCustomerKey.name")
		slices.Sort(want)
		if !slices.Equal(marked, want) {
			t.Errorf("%s marks %v required, want %v", path, marked, want)
		}

		for _, c := range []struct {
			block, key string
			set        []string
		}{
			{"wal", "compression", postgresqlWALCompressions},
			{"wal", "encryption", postgresqlEncryptions},
			{"data", "compression", postgresqlDataCompressions},
			{"data", "encryption", postgresqlEncryptions},
		} {
			var got []string
			for _, v := range store.Properties[c.block].Properties[c.key].Enum {
				got = append(got, fmt.Sprint(v))
			}
			if !slices.Equal(got, c.set) {
				t.Errorf("%s.%s.%s publishes the set %v, the parser takes %v", path, c.block, c.key, got, c.set)
			}
		}
	}
}
