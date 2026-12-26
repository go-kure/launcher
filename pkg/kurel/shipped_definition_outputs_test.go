package kurel

import (
	"os"
	"path/filepath"
	"testing"
)

// shippedDefinitionDocuments are one application per family of shipped definitions, with values
// at depth: an int above what a float holds, an int-or-string field written as a number, a null
// under a nullable field, fields of no declared type and maps of any key.
var shippedDefinitionDocuments = map[string]string{
	"mariadb": `
    - name: app
      type: mariadb-user
      properties:
        mariaDbRef: {name: mdb, namespace: db, waitForIt: true}
        passwordSecretKeyRef: {name: app-password, key: password}
        maxUserConnections: 20
        host: "%"
        cleanupPolicy: Delete
        requeueInterval: 1m
    - name: app-grant
      type: mariadb-grant
      properties:
        mariaDbRef: {name: mdb}
        privileges: [SELECT, INSERT]
        username: app
        database: shop
        table: "*"
        grantOption: true
`,
	"victoriametrics": `
    - name: pods
      type: vm-pod-scrape
      properties:
        selector: {matchLabels: {app: shop}}
        sampleLimit: 9007199254740993
        podMetricsEndpoints:
          - port: metrics
            targetPort: 9100
            interval: 30s
            params: {module: [a, b]}
            bearerTokenSecret: null
            relabelConfigs:
              - {action: replace, regex: "(.*)", targetLabel: app, sourceLabels: [a]}
              - {action: keep, regex: [a, b]}
    - name: targets
      type: vm-scrape-config
      properties:
        interval: 10s
        staticConfigs:
          - {targets: ["a:9100", "b:9100"], labels: {env: prod}}
        httpSDConfigs:
          - {url: "http://sd.example/targets"}
        relabelConfigs:
          - {action: labeldrop, regex: pod}
`,
	"volumesnapshot": `
    - name: snap
      type: volume-snapshot
      properties:
        source: {persistentVolumeClaimName: data}
        volumeSnapshotClassName: fast
    - name: class
      type: volume-snapshot-class
      properties:
        driver: csi.example
        deletionPolicy: Retain
        parameters: {tier: fast, zone: a}
`,
	"nodefeaturerule": `
    - name: avx
      type: nfd-node-feature-rule
      properties:
        rules:
          - name: avx2
            labels: {example.com/avx2: "true"}
            matchFeatures:
              - feature: cpu.cpuid
                matchExpressions:
                  AVX2: {op: Exists}
                  SSE4: {op: In, value: ["1", "2"]}
`,
}

// TestShippedDefinitionOutputs holds what a document of each family builds: publishing the fields
// below a property changes no output (go-kure/launcher#2069).
// UPDATE_DEFINITION_GOLDEN=1 writes the files.
func TestShippedDefinitionOutputs(t *testing.T) {
	const head = `apiVersion: launcher.gokure.dev/v1alpha1
kind: Application
metadata:
  name: shop
  namespace: default
spec:
  components:`
	for family, components := range shippedDefinitionDocuments {
		t.Run(family, func(t *testing.T) {
			got, err := buildModelApp(t, head+components)
			if err != nil {
				t.Fatalf("build: %v", err)
			}
			path := filepath.Join("testdata", "definition_outputs_"+family+".golden.yaml")
			if os.Getenv("UPDATE_DEFINITION_GOLDEN") != "" {
				if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
					t.Fatalf("write %s: %v", path, err)
				}
			}
			want, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("read %s: %v", path, err)
			}
			if got != string(want) {
				t.Errorf("the build differs from %s:\n%s", path, got)
			}
		})
	}
}
