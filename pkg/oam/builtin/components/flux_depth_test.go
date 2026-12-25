package components_test

import (
	"encoding/json"
	"fmt"
	"maps"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-kure/kure/pkg/stack"
	"sigs.k8s.io/yaml"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin/registry"
)

// fluxAPIKinds are the component types of a Flux or Flux Operator API type.
func fluxAPIKinds(t *testing.T) []string {
	t.Helper()
	var out []string
	for kind, types := range enumKindTypes(t) {
		pkg := types[0].PkgPath()
		if strings.HasPrefix(pkg, "github.com/fluxcd/") || strings.HasPrefix(pkg, "github.com/controlplaneio-fluxcd/") {
			out = append(out, kind)
		}
	}
	slices.Sort(out)
	if len(out) != 15 {
		t.Fatalf("%d Flux kinds, want 15: %v", len(out), out)
	}
	return out
}

// buildAsWritten is what the handler builds from props with no schema check
// before it: what the document built while its schema left a node open.
func buildAsWritten(t *testing.T, kind string, props map[string]any) string {
	t.Helper()
	config, err := registry.ComponentHandlers()[kind].ToApplicationConfig(&oam.Component{Name: "web", Type: kind, Properties: props}, "data")
	if err != nil {
		t.Fatalf("%s: %v", kind, err)
	}
	objects, err := config.Generate(stack.NewApplication("web", "data", config))
	if err != nil {
		t.Fatalf("%s: %v", kind, err)
	}
	data, err := json.Marshal(objects)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// buildChecked is buildAsWritten of what the schema check returns.
func buildChecked(t *testing.T, kind string, props map[string]any) string {
	t.Helper()
	handler := registry.ComponentHandlers()[kind]
	app, err := oam.NewTransformer(map[string]oam.ComponentHandler{kind: handler}, nil).ValidateAuthoredProperties(&oam.Application{Spec: oam.ApplicationSpec{
		Components: []oam.Component{{Name: "web", Type: kind, Properties: props}},
	}})
	if err != nil {
		t.Fatalf("%s: %v", kind, err)
	}
	return buildAsWritten(t, kind, app.Spec.Components[0].Properties)
}

// fluxStringMapsLeftOpen are the maps of strings published without a value
// type, because the schema check drops a null entry of a typed map and the
// build writes "" for it.
var fluxStringMapsLeftOpen = map[string][]string{
	"fluxcd-kustomization": {"commonMetadata/annotations", "commonMetadata/labels", "postBuild/substitute"},
	"helmrelease":          {"chart/metadata/annotations", "chart/metadata/labels", "commonMetadata/annotations", "commonMetadata/labels"},
	"helmrepository":       {"accessFrom/namespaceSelectors[]/matchLabels"},
}

// externalSecretKinds are the component types of an External Secrets API type.
var externalSecretKinds = []string{"clusterexternalsecret", "clustersecretstore", "externalsecret", "secretstore"}

// cloudNativePGKinds are the component types of a CloudNativePG or Barman Cloud
// plugin API type.
var cloudNativePGKinds = []string{
	"cnpg-backup", "cnpg-cluster", "cnpg-clusterimagecatalog", "cnpg-database",
	"cnpg-databaserole", "cnpg-imagecatalog", "cnpg-objectstore", "cnpg-pooler",
	"cnpg-publication", "cnpg-scheduledbackup", "cnpg-subscription",
}

// prometheusOperatorKinds are the component types of a Prometheus Operator API
// type.
var prometheusOperatorKinds = []string{
	"alertmanager", "podmonitor", "prometheus", "prometheus-probe", "prometheusrule",
	"servicemonitor", "thanosruler",
}

// completedKinds are the kinds whose documents are completed with what each
// parent requires, and whose published schema is held strictly to the build.
var completedKinds = slices.Concat(externalSecretKinds, cloudNativePGKinds, prometheusOperatorKinds)

// depthKinds are the kinds whose full depth is held to what they build.
func depthKinds(t *testing.T) []string {
	t.Helper()
	return append(fluxAPIKinds(t), completedKinds...)
}

// completedRoots holds, by kind, the schema completedDocument reads.
var completedRoots sync.Map

// completedDocument is a document of kind that holds what each parent of path
// requires, for the kinds whose build refuses a parent without it.
func completedDocument(kind string, path []string) map[string]any {
	base := enumBase(kind)
	if isStoreProviderPath(kind, strings.TrimSuffix(path[0], "[]")) {
		base = map[string]any{}
	}
	// Fetched once per kind: PropertySchema answers a copy of the whole tree,
	// and completed only reads it.
	cached, ok := completedRoots.Load(kind)
	if !ok {
		cached, _ = completedRoots.LoadOrStore(kind, oam.PropertySchema{Type: oam.PropertyTypeObject, Properties: registry.ComponentHandlers()[kind].(oam.PropertySchemaProvider).PropertySchema()})
	}
	props := completed(base, cached.(oam.PropertySchema), path[:len(path)-1]).(map[string]any)
	// The build asks a store for these, which the API would default.
	for _, d := range [][]string{
		{"provider", "vault", "version", "v2"},
		{"provider", "openBao", "version", "v2"},
		{"provider", "vault", "auth", "cert", "path", "cert"},
		{"provider", "onepasswordSDK", "cache", "ttl", "5m"},
	} {
		parent, key := props, d[len(d)-2]
		for _, name := range d[:len(d)-2] {
			parent, _ = parent[name].(map[string]any)
		}
		if parent != nil && parent[key] == nil {
			parent[key] = d[len(d)-1]
		}
	}
	// The Cluster CRD takes an addressing style only beside S3 credentials.
	if slices.Contains(path, "s3AddressingStyle") {
		if store, ok := valueAtPath(props, path[:len(path)-1]); ok {
			store.(map[string]any)["s3Credentials"] = map[string]any{"inheritFromIAMRole": true}
		}
	}
	// A publication object is the tables of a schema or one table, never both.
	if kind == "cnpg-publication" && slices.Contains(path[:len(path)-1], "table") {
		object, _ := valueAtPath(props, []string{"target", "objects[]"})
		delete(object.(map[string]any), "tablesInSchema")
	}
	// A claim template that is the volume in use is refused with a parent of
	// its storage request nulled, so an emptyDir stands before it.
	if slices.Contains(prometheusOperatorKinds, kind) && len(path) > 1 && path[0] == "storage" && path[1] != "emptyDir" {
		if storage, ok := props["storage"].(map[string]any); ok {
			storage["emptyDir"] = map[string]any{}
		}
	}
	// A patch of a container the operator generates names no image, and the
	// build then asks for the version of the one it patches.
	if len(path) == 2 && path[1] == "image" {
		generated := map[string]string{
			"alertmanager containers[]":     "alertmanager",
			"alertmanager initContainers[]": "init-config-reloader",
			"prometheus containers[]":       "prometheus",
			"prometheus initContainers[]":   "init-config-reloader",
			"thanosruler containers[]":      "thanos-ruler",
		}[kind+" "+path[0]]
		if list, ok := props[strings.TrimSuffix(path[0], "[]")].([]any); ok && generated != "" {
			list[0].(map[string]any)["name"] = generated
			if kind == "alertmanager" {
				props["version"] = "v0.35.1"
			}
		}
	}
	monitoringSiblings(kind, path, props)
	return props
}

// monitoringSiblings writes into a document of a Prometheus operator kind what
// its build asks beside the field at path, and leaves what the document holds.
func monitoringSiblings(kind string, path []string, props map[string]any) {
	if !slices.Contains(prometheusOperatorKinds, kind) {
		return
	}
	set := func(at string, value any) {
		keys := strings.Split(at, ".")
		object := props
		for _, key := range keys[:len(keys)-1] {
			name, list := strings.CutSuffix(key, "[]")
			if list {
				object = object[name].([]any)[0].(map[string]any)
				continue
			}
			next, ok := object[name].(map[string]any)
			if !ok {
				next = map[string]any{}
				object[name] = next
			}
			object = next
		}
		if _, held := object[keys[len(keys)-1]]; !held {
			object[keys[len(keys)-1]] = value
		}
	}
	secretKey := func() map[string]any { return map[string]any{"name": "a", "key": "a"} }
	at := strings.Join(path, ".")
	has := func(at string) bool {
		_, ok := valueAtPath(props, strings.Split(at, "."))
		return ok
	}
	// A server takes each credential as a file path or as a reference, and a
	// client as a reference alone; the other choice is the one a null leaves.
	served := func(of string) {
		switch {
		case at == of+".certFile":
			set(of+".cert", map[string]any{"secret": secretKey()})
		case !has(of+".cert.secret") && !has(of+".cert.configMap"):
			set(of+".certFile", "/c")
		}
		switch {
		case at == of+".keyFile":
			set(of+".keySecret", secretKey())
		case !has(of + ".keySecret"):
			set(of+".keyFile", "/k")
		}
	}
	claim := func(of string) {
		set(of+".spec.accessModes", []any{"ReadWriteOnce"})
		set(of+".spec.resources.requests.storage", "1Gi")
	}
	switch {
	case strings.HasPrefix(at, "clusterTLS."):
		served("clusterTLS.server")
		if !has("clusterTLS.client.cert.secret") && !has("clusterTLS.client.cert.configMap") {
			set("clusterTLS.client.cert", map[string]any{})
			set("clusterTLS.client.cert.secret", secretKey())
		}
		set("clusterTLS.client.keySecret", secretKey())
	case strings.HasPrefix(at, "web.tlsConfig."):
		served("web.tlsConfig")
	case at == "storage.emptyDir", strings.HasPrefix(at, "storage.ephemeral."):
		claim("storage.ephemeral.volumeClaimTemplate")
	case strings.HasPrefix(at, "storage.volumeClaimTemplate."):
		claim("storage.volumeClaimTemplate")
	case strings.HasPrefix(at, "remoteWrite[].azureAd."):
		for _, method := range []string{"managedIdentity", "oauth", "sdk"} {
			if has("remoteWrite[].azureAd." + method) {
				return
			}
		}
		if path[2] == "managedIdentity" {
			set("remoteWrite[].azureAd.sdk", map[string]any{"tenantId": "a"})
		} else {
			set("remoteWrite[].azureAd.managedIdentity", map[string]any{"clientId": "a"})
		}
	// The operator reads an Alertmanager API version for Prometheus 2 alone.
	case at == "alerting.alertmanagers[].apiVersion":
		set("version", "v2.55.0")
	}
}

// validated is props as the schema check of kind leaves them, or its refusal.
func validated(kind string, props map[string]any) (map[string]any, error) {
	handler := registry.ComponentHandlers()[kind]
	app, err := oam.NewTransformer(map[string]oam.ComponentHandler{kind: handler}, nil).ValidateAuthoredProperties(&oam.Application{Spec: oam.ApplicationSpec{
		Components: []oam.Component{{Name: "web", Type: kind, Properties: props}},
	}})
	if err != nil {
		return nil, err
	}
	return app.Spec.Components[0].Properties, nil
}

// outcome is what a document of kind builds, or the refusal of its build.
// checked runs the schema check first, and reports its refusal apart.
func outcome(kind string, props map[string]any, checked bool) (built string, checkErr, buildErr error) {
	handler := registry.ComponentHandlers()[kind]
	if checked {
		var err error
		if props, err = validated(kind, props); err != nil {
			return "", err, nil
		}
	}
	config, err := handler.ToApplicationConfig(&oam.Component{Name: "web", Type: kind, Properties: props}, "data")
	if err != nil {
		return "", nil, err
	}
	objects, err := config.Generate(stack.NewApplication("web", "data", config))
	if err != nil {
		return "", nil, err
	}
	data, err := json.Marshal(objects)
	return string(data), nil, err
}

// uncheckedBuilds builds each document of one kind once. A build is a function of its document,
// and the walk below asks for the same one often: sibling paths share their completed document,
// and what the schema check leaves of a null is often that document too.
type uncheckedBuilds struct {
	kind string
	seen map[string][]uncheckedBuild
}

type uncheckedBuild struct {
	props any
	built string
	err   error
}

func (b *uncheckedBuilds) of(props map[string]any) (string, error) {
	// %#v writes 1 and 1.0 alike, so it only narrows the search.
	key := fmt.Sprintf("%#v", props)
	for _, done := range b.seen[key] {
		if reflect.DeepEqual(done.props, any(props)) {
			return done.built, done.err
		}
	}
	// A copy taken first: a build that wrote into its input would leave the memory wrong.
	done := uncheckedBuild{props: mdbDeepCopy(props)}
	done.built, _, done.err = outcome(b.kind, props, false)
	b.seen[key] = append(b.seen[key], done)
	return done.built, done.err
}

// A null or empty entry of a map of strings builds as it did before the map was
// published: dropped from a selector it would select every namespace.
func TestDepth_MapEntriesBuildAsWritten(t *testing.T) {
	compared, built := 0, 0
	for _, kind := range depthKinds(t) {
		schema := registry.ComponentHandlers()[kind].(oam.PropertySchemaProvider).PropertySchema()
		typed := schemaMapPaths(schema)
		for _, path := range fluxStringMapsLeftOpen[kind] {
			if slices.Contains(typed, path) {
				t.Errorf("%s %s: declares a value type", kind, path)
			}
		}
		for _, path := range append(typed, fluxStringMapsLeftOpen[kind]...) {
			for _, entry := range []any{nil, ""} {
				compared++
				value := map[string]any{"k": entry}
				document := func() map[string]any {
					if !slices.Contains(completedKinds, kind) {
						return nullMapDocument(kind, path, value)
					}
					keys := strings.Split(path, "/")
					props := completedDocument(kind, keys)
					setAtPath(props, keys, maps.Clone(value))
					return props
				}
				want, _, buildErr := outcome(kind, document(), false)
				got, checkErr, checkedBuildErr := outcome(kind, document(), true)
				switch {
				case buildErr != nil:
					if checkErr == nil && checkedBuildErr == nil {
						t.Errorf("%s %s: %v is refused as written (%v) and builds after the schema check", kind, path, value, buildErr)
					}
				case checkErr != nil || checkedBuildErr != nil:
					t.Errorf("%s %s: %v builds as written and is refused after the schema check: %v %v", kind, path, value, checkErr, checkedBuildErr)
				case got != want:
					t.Errorf("%s %s: %v builds\n%s\nand built\n%s", kind, path, value, got, want)
				default:
					built++
				}
			}
		}
	}
	// A walk that finds no map passes every case above.
	if compared < 60 || built < 50 {
		t.Errorf("compared %d maps and built %d, want the typed maps of the kinds and the open ones", compared, built)
	}
}

// A full document of the widest kinds builds the same object whether its schema
// check runs or not.
func TestDepth_FullDocumentsBuildAsWritten(t *testing.T) {
	for kind, document := range map[string]string{
		"fluxcd-kustomization": `
interval: 10m
path: ./apps
prune: true
sourceRef: {kind: GitRepository, name: platform}
dependsOn: [{name: infrastructure}]
decryption: {provider: sops, secretRef: {name: sops-keys}}
kubeConfig: {secretRef: {name: remote, key: value}}
commonMetadata: {labels: {team: platform, unset: null}, annotations: {unset: null}}
postBuild:
  substitute: {region: eu, unset: null}
  substituteFrom: [{kind: ConfigMap, name: cluster-vars, optional: true}]
patches: [{patch: "- op: remove\n  path: /metadata/labels/env\n", target: {kind: Deployment}}]
images: [{name: podinfo, newTag: 6.7.0}]
healthChecks: [{apiVersion: apps/v1, kind: Deployment, name: podinfo}]
healthCheckExprs: [{apiVersion: example.com/v1, kind: Database, current: "true"}]
ignore: [{paths: [/spec/replicas], target: {kind: Deployment}}]
`,
		"helmrelease": `
interval: 10m
chart:
  spec:
    chart: podinfo
    version: 6.7.0
    sourceRef: {kind: HelmRepository, name: podinfo}
    verify: {provider: cosign, secretRef: {name: cosign-keys}}
dependsOn: [{name: database}]
kubeConfig: {secretRef: {name: remote}}
commonMetadata: {labels: {team: platform, unset: null}, annotations: {unset: null}}
driftDetection: {mode: enabled, ignore: [{paths: [/spec/replicas]}]}
install: {strategy: {name: RetryOnFailure}}
upgrade: {strategy: {name: RetryOnFailure}}
test: {enable: true, filters: [{name: smoke, exclude: true}]}
waitStrategy: {name: poller}
valuesFrom: [{kind: ConfigMap, name: podinfo-values}]
postRenderers:
  - kustomize:
      patches: [{patch: "- op: remove\n  path: /metadata/labels/env\n", target: {kind: Deployment}}]
      images: [{name: podinfo, newTag: 6.7.0}]
healthCheckExprs: [{apiVersion: example.com/v1, kind: Database, current: "true"}]
values: {replicaCount: 2}
`,
		"externalsecret": `
secretStoreRef: {name: vault, kind: ClusterSecretStore}
refreshPolicy: Periodic
refreshInterval: 1h
syncWindows: {kind: allow, windows: [{schedule: "0 3 * * *", duration: 1h}]}
target:
  name: app
  creationPolicy: Owner
  deletionPolicy: Retain
  immutable: false
  template:
    engineVersion: v2
    mergePolicy: Replace
    type: Opaque
    metadata: {labels: {team: platform, unset: null, empty: ""}, annotations: {unset: null}}
    data: {config: "{{ .password }}", unset: null}
    templateFrom: [{configMap: {name: tpl, items: [{key: a, templateAs: Values}]}, target: Data}]
data:
  - secretKey: password
    remoteRef: {key: app/db, property: password, version: "2", conversionStrategy: Default, decodingStrategy: None, metadataPolicy: None}
    sourceRef: {storeRef: {name: other, kind: SecretStore}}
dataFrom:
  - extract: {key: app/all}
    rewrite: [{regexp: {source: "(.*)", target: "p_$1"}}, {merge: {into: all, conflictPolicy: Ignore, strategy: Extract}}]
  - find: {path: app, name: {regexp: ".*"}, tags: {team: platform, unset: null}}
`,
		"secretstore": `
controller: main
refreshInterval: 5m
retrySettings: {maxRetries: 3, retryInterval: 10s}
conditions: [{namespaceSelector: {matchLabels: {team: platform, unset: null, empty: ""}}, namespaces: [apps]}]
provider:
  vault:
    server: https://vault.example.com
    path: secret
    version: v2
    auth: {kubernetes: {mountPath: kubernetes, role: reader, serviceAccountRef: {name: reader}}}
    headers: {X-Team: platform, unset: null}
`,
		"clusterexternalsecret": `
externalSecretName: app
externalSecretMetadata: {labels: {team: platform, unset: null}, annotations: {unset: null}}
externalSecretSpec:
  secretStoreRef: {name: vault, kind: ClusterSecretStore}
  data: [{secretKey: k, remoteRef: {key: app}}]
namespaceSelectors: [{matchLabels: {team: platform, empty: ""}, matchExpressions: [{key: env, operator: In, values: [prod]}]}]
refreshTime: 1m
`,
		"cnpg-cluster": `
instances: 3
description: orders
inheritedMetadata: {labels: {team: platform, unset: null}, annotations: {unset: null}}
storage: {size: 10Gi, storageClass: fast, pvcTemplate: {accessModes: [ReadWriteOnce]}}
walStorage: {size: 2Gi}
tablespaces: [{name: hot, storage: {size: 1Gi}, owner: {name: app}, temporary: false}]
postgresql:
  parameters: {shared_buffers: 256MB, unset: null}
  pg_hba: [host all all all scram-sha-256]
  synchronous: {method: any, number: 1, dataDurability: preferred}
bootstrap:
  initdb:
    database: app
    owner: app
    secret: {name: app-user}
    postInitSQL: [SELECT 1]
externalClusters: [{name: origin, connectionParameters: {host: origin, unset: null}, password: {name: origin, key: password}}]
managed:
  roles: [{name: reader, ensure: present, login: true, inRoles: [pg_monitor]}]
  services: {disabledDefaultServices: [ro]}
affinity: {enablePodAntiAffinity: true, topologyKey: kubernetes.io/hostname, nodeSelector: {disk: ssd, unset: null}}
resources: {requests: {cpu: 500m, memory: 1Gi}, limits: {memory: 1Gi}}
monitoring: {enablePodMonitor: false}
`,
		"cnpg-pooler": `
cluster: {name: db}
instances: 2
type: rw
pgbouncer: {poolMode: transaction, parameters: {max_client_conn: "500", unset: null}, pg_hba: [host all all all md5]}
serviceTemplate: {metadata: {labels: {team: platform, unset: null}}, spec: {type: ClusterIP}}
`,
	} {
		props := func() map[string]any {
			var out map[string]any
			if err := yaml.Unmarshal([]byte(document), &out); err != nil {
				t.Fatal(err)
			}
			return out
		}
		if want, got := buildAsWritten(t, kind, props()), buildChecked(t, kind, props()); got != want {
			t.Errorf("%s builds\n%s\nand built\n%s", kind, got, want)
		}
	}
}

// refusedAsRequired reports whether err says that the field at path, the names
// of a walk joined by "/", is required: as `parent: "field" is required`, the
// schema check's words, as `parent.field: required`, the build's, or as one of
// the fields `parent: one of ... is required` names.
func refusedAsRequired(err error, path string) bool {
	dotted := strings.ReplaceAll(strings.ReplaceAll(path, "[]", ""), "/", ".")
	at := strings.LastIndex(dotted, ".")
	parent, field := dotted[:at], dotted[at+1:]
	// A refusal writes a list's index and a map's key in brackets.
	said := strings.ReplaceAll(listIndex.ReplaceAllString(err.Error(), ""), "[k]", ".k")
	_, choices, _ := strings.Cut(said, parent+": one of ")
	choices, _, oneOf := strings.Cut(choices, " is required")
	return saysAt(said, dotted+": required") || saysAt(said, parent+`: "`+field+`" is required`) ||
		saysAt(said, parent+": one of ") && oneOf &&
			slices.Contains(strings.FieldsFunc(choices, func(r rune) bool { return r == ' ' || r == ':' || r == ',' }), field)
}

// saysAt reports whether message holds want where a path starts: at the
// beginning or after a space, with or without "properties.". A longer path
// that ends in want names another field.
func saysAt(message, want string) bool {
	return regexp.MustCompile(`(^| )(properties\.)?` + regexp.QuoteMeta(want)).MatchString(message)
}

// nullRefusedWith is, by kind and path, the refusal of a null that names a pair
// or an entry and not the field, so the field is not published required: a
// client's certificate and key stand together, and an init container the
// operator merges into nothing names an image.
var nullRefusedWith = map[string]string{
	"alertmanager clusterTLS/client/cert":        "client key specified without client cert",
	"alertmanager clusterTLS/client/cert/secret": "client key specified without client cert",
	"alertmanager clusterTLS/client/keySecret":   "client cert specified without client key",
	"thanosruler initContainers[]/image":         "names no image",
}

// A null at a published path does not turn a refused document into one that
// builds, and does not change what it builds. The inert fields of a HelmChart
// template are the exception, held by TestFluxDepth_InertChartFields.
func TestDepth_NullFieldsBuildAsWritten(t *testing.T) {
	chartBases := []func() map[string]any{
		func() map[string]any {
			return map[string]any{"chart": map[string]any{"spec": map[string]any{"chart": "c", "sourceRef": map[string]any{"kind": "HelmRepository", "name": "r"}}}}
		},
		func() map[string]any {
			return map[string]any{"chart": map[string]any{"kind": "OCIRepository", "spec": map[string]any{"url": "oci://example.com/charts/c"}}}
		},
	}
	var compared atomic.Int64
	// One subtest per kind, in parallel: a server kind has thousands of paths.
	compare := func(t *testing.T, kind string) {
		var paths []string
		var walk func(path string, node oam.PropertySchema)
		walk = func(path string, node oam.PropertySchema) {
			for name, field := range node.Properties {
				paths = append(paths, path+"/"+name)
				walk(path+"/"+name, field)
			}
			if node.Items != nil {
				walk(path+"[]", *node.Items)
			}
			// "k" is the key completedDocument writes in a typed map.
			if node.AdditionalPropertiesSchema != nil {
				walk(path+"/k", *node.AdditionalPropertiesSchema)
			}
		}
		// A top-level field was declared before, so its null was dropped before.
		for name, field := range registry.ComponentHandlers()[kind].(oam.PropertySchemaProvider).PropertySchema() {
			// A Pooler's template is declared by the kind, as before.
			if kind == "cnpg-pooler" && name == "template" {
				continue
			}
			walk(name, field)
		}
		slices.Sort(paths)
		bases := []func() map[string]any{func() map[string]any { return maps.Clone(enumBase(kind)) }}
		if kind == "helmrelease" {
			bases = chartBases
		}
		builds := &uncheckedBuilds{kind: kind, seen: map[string][]uncheckedBuild{}}
		for _, base := range bases {
			for _, path := range paths {
				if strings.HasPrefix(path, "chart") && kind != "helmrelease" && kind != "helmchart" {
					continue
				}
				// A HelmChart template refuses a null handed to the handler
				// directly, which the schema check drops first. A template of
				// kind OCIRepository reads these fields, and is compared.
				if _, inert := fluxInertChartFields[strings.TrimPrefix(path, "chart/spec/")]; inert && kind == "helmrelease" && helmChartTemplate(base()) {
					continue
				}
				document := func() map[string]any {
					keys := strings.Split(path, "/")
					props := base()
					if slices.Contains(completedKinds, kind) {
						props = completedDocument(kind, keys)
					}
					setAtPath(props, keys, nil)
					return props
				}
				compared.Add(1)
				// A null compares nothing where the document is refused without it.
				// A store's choice of provider is all its document holds, and the
				// build refuses a generator in a data entry whatever it holds.
				choice := isStoreProviderPath(kind, "provider") && strings.Count(path, "/") == 1 && strings.HasPrefix(path, "provider/")
				if slices.Contains(completedKinds, kind) && !choice && !strings.Contains(path, "data[]/sourceRef/generatorRef") {
					if _, err := builds.of(completedDocument(kind, strings.Split(path, "/"))); err != nil {
						t.Errorf("%s %s: the document without the null is refused: %v", kind, path, err)
					}
				}
				want, _, buildErr := outcome(kind, document(), false)
				var got string
				var checkedBuildErr error
				props, checkErr := validated(kind, document())
				if checkErr == nil {
					got, checkedBuildErr = builds.of(props)
				}
				switch {
				case checkErr != nil && buildErr == nil && slices.Contains(completedKinds, kind):
					t.Errorf("%s %s: a null builds as written and the schema check refuses it: %v", kind, path, checkErr)
				case checkErr != nil || checkedBuildErr != nil && buildErr != nil:
					// A refused null says why: that field, at its path, is
					// required. That holds for the fields completedDocument
					// supplies too, since the null overwrites them.
					if slices.Contains(completedKinds, kind) && !choice && !strings.Contains(path, "data[]/sourceRef/generatorRef") {
						err := checkErr
						if err == nil {
							err = checkedBuildErr
						}
						with := nullRefusedWith[kind+" "+path]
						if named := with != "" && strings.Contains(err.Error(), with); !named && !refusedAsRequired(err, path) {
							t.Errorf("%s %s: a null is refused for another reason than that the field is required: %v", kind, path, err)
						}
					}
				case checkedBuildErr != nil:
					t.Errorf("%s %s: a null builds as written and is refused after the schema check: %v", kind, path, checkedBuildErr)
				case buildErr != nil:
					t.Errorf("%s %s: a null is refused as written (%v) and builds after the schema check", kind, path, buildErr)
				case got != want:
					t.Errorf("%s %s: a null builds\n%s\nand built\n%s", kind, path, got, want)
				}
			}
		}
	}
	t.Run("kinds", func(t *testing.T) {
		for _, kind := range depthKinds(t) {
			t.Run(kind, func(t *testing.T) {
				t.Parallel()
				compare(t, kind)
			})
		}
	})
	// A walk that finds no path passes every case above.
	if n := compared.Load(); n < 500 {
		t.Errorf("compared %d paths, want every nested path of the kinds", n)
	}
}

// helmChartTemplate reports whether props writes a chart template of kind
// HelmChart, the default.
func helmChartTemplate(props map[string]any) bool {
	chart, ok := props["chart"].(map[string]any)
	return ok && chart["kind"] == nil
}

// fluxInertChartFields are the fields below chart.spec that a chart template of
// kind HelmChart refuses, each with the zero of its type.
var fluxInertChartFields = map[string]any{
	"certSecretRef": map[string]any{}, "ignore": "", "insecure": false, "layerSelector": map[string]any{},
	"provider": "", "proxySecretRef": map[string]any{}, "ref": map[string]any{}, "secretRef": map[string]any{},
	"serviceAccountName": "", "suspend": false, "timeout": "0s", "url": "",
	"verify/matchOIDCIdentity": []any{}, "verify/trustedRootSecretRef": map[string]any{},
}

// An empty value of an inert chart field is refused, and a null is absent: it
// builds what the document builds without the line.
func TestFluxDepth_InertChartFields(t *testing.T) {
	const kind = "helmrelease"
	if len(fluxInertChartFields) != 14 {
		t.Fatalf("%d inert chart fields, want 14", len(fluxInertChartFields))
	}
	for _, field := range slices.Sorted(maps.Keys(fluxInertChartFields)) {
		base := func() map[string]any {
			return map[string]any{"chart": map[string]any{"spec": map[string]any{"chart": "c", "sourceRef": map[string]any{"kind": "HelmRepository", "name": "r"}}}}
		}
		with := func(value any) map[string]any {
			props := base()
			setAtPath(props, strings.Split("chart/spec/"+field, "/"), value)
			return props
		}
		name := "chart.spec." + strings.ReplaceAll(field, "/", ".")
		if checkErr, buildErr := buildDocument(kind, with(fluxInertChartFields[field])); !strings.Contains(fmt.Sprint(checkErr, buildErr), name) {
			t.Errorf("%s empty: check %v, build %v, want a refusal naming it", name, checkErr, buildErr)
		}
		// verify/x writes a verify object around the null, so it is compared
		// with that object left empty.
		omitted := base()
		if parent, _, nested := strings.Cut(field, "/"); nested {
			setAtPath(omitted, []string{"chart", "spec", parent}, map[string]any{})
		}
		if want, got := buildChecked(t, kind, omitted), buildChecked(t, kind, with(nil)); got != want {
			t.Errorf("%s: a null builds\n%s\nand built\n%s", name, got, want)
		}
	}
}

// A YAML date written where a selector takes a string builds as it did while
// the selector was open.
func TestFluxDepth_DateInASelectorBuildsAsWritten(t *testing.T) {
	props := func() map[string]any {
		var out map[string]any
		if err := yaml.Unmarshal([]byte("type: ExternalArtifact\nselectors: [{name: 2026-12-24, namespace: 2026-12-24}]\n"), &out); err != nil {
			t.Fatal(err)
		}
		// The document loader reads an unquoted date as a time.Time.
		date := time.Date(2026, time.December, 24, 0, 0, 0, 0, time.UTC)
		out["selectors"] = []any{map[string]any{"name": date, "namespace": date}}
		return out
	}
	const kind = "resourcesetinputprovider"
	if want, got := buildAsWritten(t, kind, props()), buildChecked(t, kind, props()); got != want {
		t.Errorf("%s builds\n%s\nand built\n%s", kind, got, want)
	}
}

// What the published sets and lists refuse: a value outside a set, and a null
// list element, named by its index.
func TestDepth_Refused(t *testing.T) {
	chartTemplate := func() map[string]any {
		return map[string]any{"chart": map[string]any{"spec": map[string]any{"chart": "c", "sourceRef": map[string]any{"kind": "HelmRepository", "name": "r"}}}}
	}
	ociTemplate := func() map[string]any {
		return map[string]any{"chart": map[string]any{"kind": "OCIRepository", "spec": map[string]any{"url": "oci://example.com/charts/c"}}}
	}
	commit := func(signingKey map[string]any) map[string]any {
		return map[string]any{"commit": map[string]any{"author": map[string]any{"email": "a@example.com"}, "signingKey": signingKey}}
	}
	nullElement := []any{nil}
	for _, c := range []struct {
		kind  string
		base  func() map[string]any
		path  string
		value any
		want  string
	}{
		{"fluxcd-kustomization", nil, "postBuild/substituteFrom", []any{map[string]any{"kind": "Pod", "name": "a"}}, "postBuild.substituteFrom[0].kind: value Pod not in allowed set"},
		{"fluxcd-kustomization", nil, "ignore[]/paths", nullElement, "ignore[0].paths[0]: null is not a valid array element"},
		{"helmchart", nil, "verify", map[string]any{"provider": "cosign", "matchOIDCIdentity": nullElement}, "verify.matchOIDCIdentity[0]: null is not a valid array element"},
		{"helmrelease", chartTemplate, "chart/spec/sourceRef/kind", "OCIRepository", "chart.spec.sourceRef.kind: value OCIRepository not in allowed set"},
		{"helmrelease", chartTemplate, "chart/spec/reconcileStrategy", "Always", "chart.spec.reconcileStrategy: value Always not in allowed set"},
		{"helmrelease", chartTemplate, "chart/spec/verify", map[string]any{"provider": "gpg"}, "chart.spec.verify.provider: value gpg not in allowed set"},
		{"helmrelease", ociTemplate, "chart/spec/provider", "gcs", "chart.spec.provider: value gcs not in allowed set"},
		{"helmrelease", ociTemplate, "chart/spec/layerSelector", map[string]any{"operation": "unpack"}, "chart.spec.layerSelector.operation: value unpack not in allowed set"},
		{"helmrelease", nil, "postRenderers[]/kustomize/images", nullElement, "postRenderers[0].kustomize.images[0]: null is not a valid array element"},
		{"helmrepository", nil, "accessFrom/namespaceSelectors", nullElement, "accessFrom.namespaceSelectors[0]: null is not a valid array element"},
		{"imagepolicy", nil, "policy", map[string]any{"alphabetical": map[string]any{"order": "up"}}, "policy.alphabetical.order: value up not in allowed set"},
		{"imagepolicy", nil, "policy", map[string]any{"numerical": map[string]any{"order": "up"}}, "policy.numerical.order: value up not in allowed set"},
		{"imageupdateautomation", nil, "git", commit(map[string]any{"type": "x509", "secretRef": map[string]any{"name": "key"}}), "git.commit.signingKey.type: value x509 not in allowed set"},
		{"externalsecret", nil, "data[]/remoteRef/conversionStrategy", "Upper", "data[0].remoteRef.conversionStrategy: value Upper not in allowed set"},
		{"externalsecret", nil, "target/template/engineVersion", "v1", "target.template.engineVersion: value v1 not in allowed set"},
		// The object would leave an authored "" out and the API server apply its
		// default, so the handler refuses it, and the schema does too.
		{"externalsecret", nil, "target/template/engineVersion", "", "target.template.engineVersion: value  not in allowed set"},
		{"externalsecret", nil, "refreshPolicy", "Never", "refreshPolicy: value Never not in allowed set"},
		{"externalsecret", nil, "target/creationPolicy", "Adopt", "target.creationPolicy: value Adopt not in allowed set"},
		{"externalsecret", nil, "dataFrom", []any{map[string]any{"sourceRef": map[string]any{"generatorRef": map[string]any{"kind": "Deployment", "name": "g"}}}}, "dataFrom[0].sourceRef.generatorRef.kind: value Deployment not in allowed set"},
		// The CRD requires both marks of a generator in a data entry, which the
		// build refuses whatever it holds.
		{"externalsecret", nil, "data[]/sourceRef", map[string]any{"generatorRef": map[string]any{"name": "g"}}, `"kind" is required`},
		{"externalsecret", nil, "data[]/sourceRef", map[string]any{"generatorRef": map[string]any{"kind": "Password"}}, `"name" is required`},
		{"clusterexternalsecret", nil, "externalSecretSpec/data[]/sourceRef", map[string]any{"generatorRef": map[string]any{"kind": "Password"}}, `"name" is required`},
		{"clusterexternalsecret", nil, "externalSecretSpec/data[]/sourceRef", map[string]any{"generatorRef": map[string]any{"name": "g"}}, `"kind" is required`},
		{"secretstore", nil, "provider", map[string]any{"aws": map[string]any{"region": "eu-west-1", "service": "S3"}}, "provider.aws.service: value S3 not in allowed set"},
		{"secretstore", nil, "provider", map[string]any{"azurekv": map[string]any{"vaultUrl": "https://v.example.com", "authType": "Password"}}, "provider.azurekv.authType: value Password not in allowed set"},
		{"clustersecretstore", nil, "provider", map[string]any{"doppler": map[string]any{"auth": map[string]any{}, "format": "xml"}}, "provider.doppler.format: value xml not in allowed set"},
		{"externalsecret", nil, "dataFrom", []any{map[string]any{"rewrite": []any{map[string]any{"merge": map[string]any{"conflictPolicy": "Never"}}}}}, "dataFrom[0].rewrite[0].merge.conflictPolicy: value Never not in allowed set"},
		{"externalsecret", nil, "dataFrom", nullElement, "dataFrom[0]: null is not a valid array element"},
		{"clusterexternalsecret", nil, "externalSecretSpec/data[]/remoteRef/decodingStrategy", "Hex", "externalSecretSpec.data[0].remoteRef.decodingStrategy: value Hex not in allowed set"},
		{"secretstore", nil, "provider", map[string]any{"vault": map[string]any{"server": "https://vault.example.com", "version": "v3"}}, "provider.vault.version: value v3 not in allowed set"},
		{"clustersecretstore", nil, "conditions", []any{map[string]any{"namespaces": nullElement}}, "conditions[0].namespaces[0]: null is not a valid array element"},
		{"cnpg-cluster", nil, "backup/target", "replica", "backup.target: value replica not in allowed set"},
		{"cnpg-cluster", nil, "bootstrap", map[string]any{"initdb": map[string]any{"import": map[string]any{"type": "logical", "databases": []any{"a"}, "source": map[string]any{"externalCluster": "o"}}}}, "bootstrap.initdb.import.type: value logical not in allowed set"},
		{"cnpg-cluster", nil, "postgresql", map[string]any{"synchronous": map[string]any{"method": "all", "number": 1}}, "postgresql.synchronous.method: value all not in allowed set"},
		{"cnpg-cluster", nil, "managed", map[string]any{"roles": []any{map[string]any{"name": "a", "ensure": "gone"}}}, "managed.roles[0].ensure: value gone not in allowed set"},
		{"cnpg-cluster", nil, "postgresql", map[string]any{"pg_hba": nullElement}, "postgresql.pg_hba[0]: null is not a valid array element"},
		{"cnpg-database", nil, "schemas", []any{map[string]any{"name": "s", "ensure": "gone"}}, "schemas[0].ensure: value gone not in allowed set"},
		{"cnpg-objectstore", nil, "configuration/data", map[string]any{"compression": "zip"}, "configuration.data.compression: value zip not in allowed set"},
		{"cnpg-objectstore", nil, "instanceSidecarConfiguration", map[string]any{"logLevel": "loud"}, "instanceSidecarConfiguration.logLevel: value loud not in allowed set"},
	} {
		base := c.base
		if base == nil {
			base = func() map[string]any { return maps.Clone(enumBase(c.kind)) }
		}
		props := base()
		setAtPath(props, strings.Split(c.path, "/"), c.value)
		checkErr, buildErr := buildDocument(c.kind, props)
		if checkErr == nil || !strings.Contains(checkErr.Error(), c.want) {
			t.Errorf("%s %s: check %v (build %v), want %q", c.kind, c.path, checkErr, buildErr, c.want)
		}
	}
}
