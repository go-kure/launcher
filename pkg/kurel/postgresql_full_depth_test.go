package kurel

import (
	"slices"
	"strings"
	"testing"
)

// The members a postgresql component lowers into are checked against the schemas
// of their kinds, which publish every depth (go-kure/launcher#2069): a full
// postgresql builds, and emits one object of each.
func TestPostgresqlFullDocumentPassesTheMemberSchemas(t *testing.T) {
	objs, err := buildWorkload(t, `    - name: db
      type: postgresql
      properties:
        replicas: 3
        storageSize: 5Gi
        resources: {requests: {cpu: 500m, memory: 1Gi}, limits: {memory: 2Gi}}
        inheritedMetadata: {labels: {team: shop}, annotations: {note: full}}
        postgresql: {parameters: {max_connections: "200"}}
        replication: {synchronous: {method: any, number: 1, dataDurability: preferred}}
        managedRoles:
          - {name: app, login: true}
        databases:
          - {name: orders, owner: app}
        pooler: {enabled: true, instances: 2, type: rw, poolMode: transaction, parameters: {max_client_conn: "100"}}
        backup:
          retentionPolicy: 4w
          objectStore:
            destinationPath: s3://bucket/db/
            endpointURL: https://s3.example
            endpointCA: {name: s3-ca, key: ca.crt}
            s3Credentials: {inheritFromIAMRole: true}
            wal: {compression: zstd, encryption: AES256, maxParallel: 4}
            data: {compression: lz4, encryption: "aws:kms", jobs: 2, immediateCheckpoint: true}
          schedules:
            - {name: daily, schedule: "0 0 1 * * *", target: primary, backupOwnerReference: none}
`)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	specs := map[string]map[string]any{}
	var kinds []string
	for _, obj := range objs {
		kind, _ := obj["kind"].(string)
		kinds = append(kinds, kind)
		specs[kind], _ = obj["spec"].(map[string]any)
	}
	slices.Sort(kinds)
	if want := []string{"Cluster", "Database", "ObjectStore", "Pooler", "ScheduledBackup"}; !slices.Equal(kinds, want) {
		t.Fatalf("emitted %v, want one of each of %v", kinds, want)
	}
	for _, tc := range []struct {
		kind, path string
		want       any
	}{
		{"Cluster", "instances", 3},
		{"Cluster", "storage.size", "5Gi"},
		{"Cluster", "postgresql.parameters.max_connections", "200"},
		{"Database", "name", "orders"},
		{"Database", "owner", "app"},
		{"ObjectStore", "configuration.destinationPath", "s3://bucket/db/"},
		{"ObjectStore", "configuration.wal.compression", "zstd"},
		{"ObjectStore", "configuration.data.jobs", 2},
		{"Pooler", "pgbouncer.poolMode", "transaction"},
		{"Pooler", "instances", 2},
		{"ScheduledBackup", "schedule", "0 0 1 * * *"},
		{"ScheduledBackup", "target", "primary"},
	} {
		var got any = specs[tc.kind]
		for _, key := range strings.Split(tc.path, ".") {
			node, _ := got.(map[string]any)
			got = node[key]
		}
		if got != tc.want {
			t.Errorf("%s spec.%s is %v, want %v", tc.kind, tc.path, got, tc.want)
		}
	}
}
