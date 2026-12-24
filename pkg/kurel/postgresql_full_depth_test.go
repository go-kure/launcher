package kurel

import (
	"slices"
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
        replication: {method: any, number: 1, dataDurability: preferred}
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
	var kinds []string
	for _, obj := range objs {
		kind, _ := obj["kind"].(string)
		kinds = append(kinds, kind)
	}
	for _, want := range []string{"Cluster", "ObjectStore", "Pooler", "Database", "ScheduledBackup"} {
		if !slices.Contains(kinds, want) {
			t.Errorf("no %s among the emitted %v", want, kinds)
		}
	}
}
