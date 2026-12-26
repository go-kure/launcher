package components_test

import (
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"

	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin/registry"
)

// The test below holds every component type to publishing its fields to the full
// depth (go-kure/launcher#2069). A kind that projects a Go type is compared with
// that type; any other type, and a property a Go type has no field for, is held
// by its schema alone: no object without declared fields or a value schema, and
// no list without items.
//
// No path is open but one that is open for good, and each of those is named with
// its reason: in fullDepthFree where the schema publishes it open, in
// fullDepthLeftOut where the kind does not publish it.

// fullDepthFree are the paths published open for good, per "<component> <path>".
var fullDepthFree = map[string]string{
	"helm values":               freeHelmValues,
	"helm secretValues":         freeHelmValues,
	"helmtemplate values":       freeHelmValues,
	"helmtemplate secretValues": freeHelmValues,
	"passthrough object":        "one Kubernetes object of any kind: past apiVersion and kind, its fields are the kind's own",

	"helm endpoints[].selector.matchLabels":         freeSelectorLabels,
	"helmrelease endpoints[].selector.matchLabels":  freeSelectorLabels,
	"helmtemplate endpoints[].selector.matchLabels": freeSelectorLabels,

	"hardened-cronjob jobTemplate.spec.scheduling.disruptionMode.all":     freeChoice,
	"hardened-cronjob jobTemplate.spec.scheduling.disruptionMode.single":  freeChoice,
	"hardened-cronjob jobTemplate.spec.scheduling.schedulingPolicy.basic": freeChoice,
	"hardened-job scheduling.disruptionMode.all":                          freeChoice,
	"hardened-job scheduling.disruptionMode.single":                       freeChoice,
	"hardened-job scheduling.schedulingPolicy.basic":                      freeChoice,
}

const (
	freeHelmValues     = "the keys of a Helm value tree are the chart's own"
	freeSelectorLabels = "a null entry is refused, and a typed map drops it first, which would widen the selector"
	freeChoice         = "a choice written as {}: it has no field"
)

// fullDepthOwnShape are the component types whose schema is launcher's own
// although enumKindTypes names types for them: the schema alone holds them.
var fullDepthOwnShape = map[string]bool{"role-deployment": true}

// fullDepthLeftOut are the fields a kind does not publish for good, per
// "<component>.<path>", beyond those its table row or its pod template excludes.
var fullDepthLeftOut = map[string]string{
	"alertmanager.storage.volumeClaimTemplate.status":        "written by the cluster",
	"prometheus.storage.volumeClaimTemplate.status":          "written by the cluster",
	"prometheus.thanos.volumeMounts[].bindMountOptions":      "not carried to the sidecar",
	"prometheus.thanos.volumeMounts[].mountPropagation":      "not carried to the sidecar",
	"prometheus.thanos.volumeMounts[].readOnly":              "not carried to the sidecar",
	"prometheus.thanos.volumeMounts[].recursiveReadOnly":     "not carried to the sidecar",
	"prometheus.thanos.volumeMounts[].subPath":               "not carried to the sidecar",
	"prometheus.thanos.volumeMounts[].subPathExpr":           "not carried to the sidecar",
	"prometheus.thanos.baseImage":                            "refused whenever set",
	"prometheus.thanos.sha":                                  "refused whenever set",
	"prometheus.thanos.tag":                                  "refused whenever set",
	"thanosruler.storage.volumeClaimTemplate.status":         "written by the cluster",
	"thanosruler.remoteWrite[].azureAd.scope":                "passed to Thanos at no version",
	"thanosruler.remoteWrite[].azureAd.workloadIdentity":     "passed to Thanos at no version",
	"thanosruler.remoteWrite[].mode":                         "passed to Thanos at no version",
	"thanosruler.remoteWrite[].queueConfig.maxRetries":       "passed to Thanos at no version",
	"thanosruler.remoteWrite[].queueConfig.shardByLabels":    "passed to Thanos at no version",
	"thanosruler.securityContext.windowsOptions.hostProcess": "needs hostNetwork, which a ruler does not have",
	"configmap.binaryData":                                   leftOutNullEntry,
	"configmap.data":                                         leftOutNullEntry,
	"secret.data":                                            leftOutNullEntry,
	"secret.stringData":                                      leftOutNullEntry,
	"configmap.apiVersion":                                   leftOutTypeMeta,
	"configmap.kind":                                         leftOutTypeMeta,
	"configmap.metadata":                                     leftOutMetadata,
	"secret.apiVersion":                                      leftOutTypeMeta,
	"secret.kind":                                            leftOutTypeMeta,
	"secret.metadata":                                        leftOutMetadata,
	"serviceaccount.apiVersion":                              leftOutTypeMeta,
	"serviceaccount.kind":                                    leftOutTypeMeta,
	"serviceaccount.metadata":                                leftOutMetadata,
	"serviceaccount.secrets":                                 "refused (serviceAccountRejectedKeys)",
	"service.clusterIPs":                                     "refused: the cluster allocates them",
	"service.externalIPs":                                    "refused: deprecated, and it routes traffic the cluster does not manage",
	"persistentvolumeclaim.dataSource":                       "refused: dataSourceRef takes its place",
	"persistentvolumeclaim.resources":                        "refused: the request is authored as size",
	"role.rules[].nonResourceURLs":                           "refused: a Role takes no non-resource URL",
	"cnpg-objectstore.configuration.serverName":              "refused: the plugin's CRD forbids it on an ObjectStore",
	"statefulset.volumeClaimTemplates[].status":              "written by the cluster",

	// The status of a claim template of the VictoriaMetrics kinds (apiFields).
	"vl-agent.claimTemplates[].status":                                                      "written by the cluster",
	"vl-agent.storage.volumeClaimTemplate.status":                                           "written by the cluster",
	"vl-cluster.vlstorage.claimTemplates[].status":                                          "written by the cluster",
	"vl-cluster.vlstorage.storage.volumeClaimTemplate.status":                               "written by the cluster",
	"vl-distributed.zoneCommon.vlagent.spec.claimTemplates[].status":                        "written by the cluster",
	"vl-distributed.zoneCommon.vlagent.spec.storage.volumeClaimTemplate.status":             "written by the cluster",
	"vl-distributed.zoneCommon.vlcluster.spec.vlstorage.claimTemplates[].status":            "written by the cluster",
	"vl-distributed.zoneCommon.vlcluster.spec.vlstorage.storage.volumeClaimTemplate.status": "written by the cluster",
	"vl-distributed.zones[].vlagent.spec.claimTemplates[].status":                           "written by the cluster",
	"vl-distributed.zones[].vlagent.spec.storage.volumeClaimTemplate.status":                "written by the cluster",
	"vl-distributed.zones[].vlcluster.spec.vlstorage.claimTemplates[].status":               "written by the cluster",
	"vl-distributed.zones[].vlcluster.spec.vlstorage.storage.volumeClaimTemplate.status":    "written by the cluster",
	"vm-agent.claimTemplates[].status":                                                      "written by the cluster",
	"vm-agent.statefulStorage.volumeClaimTemplate.status":                                   "written by the cluster",
	"vm-alertmanager.claimTemplates[].status":                                               "written by the cluster",
	"vm-alertmanager.storage.volumeClaimTemplate.status":                                    "written by the cluster",
	"vm-anomaly.claimTemplates[].status":                                                    "written by the cluster",
	"vm-anomaly.storage.volumeClaimTemplate.status":                                         "written by the cluster",
	"vm-cluster.vmselect.claimTemplates[].status":                                           "written by the cluster",
	"vm-cluster.vmselect.storage.volumeClaimTemplate.status":                                "written by the cluster",
	"vm-cluster.vmstorage.claimTemplates[].status":                                          "written by the cluster",
	"vm-cluster.vmstorage.storage.volumeClaimTemplate.status":                               "written by the cluster",
	"vm-distributed.zoneCommon.vmagent.spec.claimTemplates[].status":                        "written by the cluster",
	"vm-distributed.zoneCommon.vmagent.spec.statefulStorage.volumeClaimTemplate.status":     "written by the cluster",
	"vm-distributed.zoneCommon.vmcluster.spec.vmselect.claimTemplates[].status":             "written by the cluster",
	"vm-distributed.zoneCommon.vmcluster.spec.vmselect.storage.volumeClaimTemplate.status":  "written by the cluster",
	"vm-distributed.zoneCommon.vmcluster.spec.vmstorage.claimTemplates[].status":            "written by the cluster",
	"vm-distributed.zoneCommon.vmcluster.spec.vmstorage.storage.volumeClaimTemplate.status": "written by the cluster",
	"vm-distributed.zones[].vmagent.spec.claimTemplates[].status":                           "written by the cluster",
	"vm-distributed.zones[].vmagent.spec.statefulStorage.volumeClaimTemplate.status":        "written by the cluster",
	"vm-distributed.zones[].vmcluster.spec.vmselect.claimTemplates[].status":                "written by the cluster",
	"vm-distributed.zones[].vmcluster.spec.vmselect.storage.volumeClaimTemplate.status":     "written by the cluster",
	"vm-distributed.zones[].vmcluster.spec.vmstorage.claimTemplates[].status":               "written by the cluster",
	"vm-distributed.zones[].vmcluster.spec.vmstorage.storage.volumeClaimTemplate.status":    "written by the cluster",
	"vt-agent.claimTemplates[].status":                                                      "written by the cluster",
	"vt-agent.storage.volumeClaimTemplate.status":                                           "written by the cluster",
	"vt-cluster.storage.claimTemplates[].status":                                            "written by the cluster",
	"vt-cluster.storage.storage.volumeClaimTemplate.status":                                 "written by the cluster",

	"resourcesetinputprovider.defaultValues": leftOutAnyJSON,

	// The open values of the VictoriaMetrics kinds.
	"vl-distributed.vmauth.spec.httpRoute.extraRules":                 leftOutAnyJSONEntries,
	"vm-alertmanager-config.receivers[].jira_configs[].custom_fields": leftOutAnyJSONEntries,
	"vm-alertmanager-config.route.routes":                             leftOutAnyJSONEntries,
	"vm-auth.httpRoute.extraRules":                                    leftOutAnyJSONEntries,
	"vm-distributed.vmauth.spec.httpRoute.extraRules":                 leftOutAnyJSONEntries,

	// Published without a value type (apiUntypedMaps).
	"fluxcd-kustomization.commonMetadata.annotations":            leftOutNullWritten,
	"fluxcd-kustomization.commonMetadata.labels":                 leftOutNullWritten,
	"fluxcd-kustomization.postBuild.substitute":                  leftOutNullWritten,
	"helmrelease.chart.metadata.annotations":                     leftOutNullWritten,
	"helmrelease.chart.metadata.labels":                          leftOutNullWritten,
	"helmrelease.commonMetadata.annotations":                     leftOutNullWritten,
	"helmrelease.commonMetadata.labels":                          leftOutNullWritten,
	"helmrepository.accessFrom.namespaceSelectors[].matchLabels": leftOutNullWritten,

	"clusterissuer.acme.solvers[].dns01.webhook.config": leftOutAnyJSON,
	"issuer.acme.solvers[].dns01.webhook.config":        leftOutAnyJSON,

	"cilium-clusterwidenetworkpolicy.spec.labels":    leftOutLabels,
	"cilium-clusterwidenetworkpolicy.specs[].labels": leftOutLabels,
	"cilium-networkpolicy.spec.labels":               leftOutLabels,
	"cilium-networkpolicy.specs[].labels":            leftOutLabels,

	"cilium-networkpolicy.spec.nodeSelector":    leftOutNodeSelector,
	"cilium-networkpolicy.specs[].nodeSelector": leftOutNodeSelector,

	// The user of a secret volume's files (volsyncUnpublished).
	"replicationdestination.rclone.moverVolumes[].volumeSource.secret.defaultUser":    leftOutSecretUser,
	"replicationdestination.rclone.moverVolumes[].volumeSource.secret.items[].user":   leftOutSecretUser,
	"replicationdestination.restic.moverVolumes[].volumeSource.secret.defaultUser":    leftOutSecretUser,
	"replicationdestination.restic.moverVolumes[].volumeSource.secret.items[].user":   leftOutSecretUser,
	"replicationdestination.rsyncTLS.moverVolumes[].volumeSource.secret.defaultUser":  leftOutSecretUser,
	"replicationdestination.rsyncTLS.moverVolumes[].volumeSource.secret.items[].user": leftOutSecretUser,
	"replicationsource.rclone.moverVolumes[].volumeSource.secret.defaultUser":         leftOutSecretUser,
	"replicationsource.rclone.moverVolumes[].volumeSource.secret.items[].user":        leftOutSecretUser,
	"replicationsource.restic.moverVolumes[].volumeSource.secret.defaultUser":         leftOutSecretUser,
	"replicationsource.restic.moverVolumes[].volumeSource.secret.items[].user":        leftOutSecretUser,
	"replicationsource.rsyncTLS.moverVolumes[].volumeSource.secret.defaultUser":       leftOutSecretUser,
	"replicationsource.rsyncTLS.moverVolumes[].volumeSource.secret.items[].user":      leftOutSecretUser,
	"replicationsource.syncthing.moverVolumes[].volumeSource.secret.defaultUser":      leftOutSecretUser,
	"replicationsource.syncthing.moverVolumes[].volumeSource.secret.items[].user":     leftOutSecretUser,
}

const (
	leftOutNullEntry   = "a null entry must be refused, and a typed map drops it"
	leftOutNullWritten = "a null entry is written as \"\", and a typed map drops it"
	leftOutTypeMeta    = "the kind writes apiVersion and kind"
	leftOutMetadata    = "authored on the component, not in properties"
	leftOutAnyJSON     = "any JSON value: a node of type object would refuse a scalar the API takes"
	// The list or map itself could be published; an entry has no one type.
	leftOutAnyJSONEntries = "the build takes an entry of any JSON type but null, which no one node type holds"
	leftOutLabels         = "a label is an object or a short string, and a union holds no object member"
	leftOutNodeSelector   = "refused: a CiliumNetworkPolicy takes no node selector"
	leftOutSecretUser     = "refused by the API server: the VolSync CRD does not declare it"
)

// fullDepthPodLeftOut are the paths the pod templates leave out, per component.
var fullDepthPodLeftOut = map[string][]string{
	"deployment":            controllerLeftOut,
	"statefulset":           controllerLeftOut,
	"daemonset":             controllerLeftOut,
	"replicaset":            controllerLeftOut,
	"replicationcontroller": controllerLeftOut,
	"cnpg-pooler":           controllerLeftOut,
	"job":                   jobLeftOut,
	"podtemplate":           jobLeftOut,
	"cronjob":               cronJobLeftOut,
}

func TestComponentSchemas_FullDepth(t *testing.T) {
	typesOf := enumKindTypes(t)
	excluded := map[string]map[string]string{}
	for _, row := range coreKindSchemas {
		excluded[row.component] = row.excluded
	}
	for _, row := range cnpgKindSchemas {
		excluded[row.component] = row.excluded
	}

	schemas := map[string]any{}
	for kind, h := range registry.ComponentHandlers() {
		schemas[kind] = h
	}
	for kind, r := range registry.ComponentLoweringRules() {
		schemas[kind] = r
	}

	var open []string
	usedLeftOut := map[string]bool{}
	usedFree := map[string]bool{}
	for _, kind := range slices.Sorted(maps.Keys(schemas)) {
		p, ok := schemas[kind].(oam.PropertySchemaProvider)
		if !ok {
			open = append(open, kind+" (no schema)")
			continue
		}
		w := &depthWalk{t: t, kind: kind, leftOut: map[string]bool{}, used: map[string]bool{}}
		for path := range excluded[kind] {
			w.leftOut[path] = true
		}
		for _, path := range fullDepthPodLeftOut[kind] {
			w.leftOut[path] = true
		}
		for key := range fullDepthLeftOut {
			if path, ok := strings.CutPrefix(key, kind+"."); ok {
				w.leftOut[path] = true
			}
		}
		schema := p.PropertySchema()
		for _, name := range slices.Sorted(maps.Keys(schema)) {
			w.typed(name, schema[name])
		}
		types := typesOf[kind]
		if len(types) != 1 || fullDepthOwnShape[kind] {
			if len(types) > 1 && !fullDepthOwnShape[kind] {
				t.Errorf("%s: %d types, and the walk compares with one", kind, len(types))
			}
			for _, name := range slices.Sorted(maps.Keys(schema)) {
				w.shape(name, schema[name])
			}
		} else {
			// The descriptions are held on the kinds of the Kubernetes API, of
			// the Gateway API, of cert-manager, of External Secrets, of
			// CloudNativePG, of the mariadb-operator, of the Prometheus operator,
			// Cilium, MetalLB, the Garage operator, the VictoriaMetrics operator
			// and VolSync.
			w.described = strings.HasPrefix(types[0].PkgPath(), "k8s.io/") || strings.HasPrefix(types[0].PkgPath(), "sigs.k8s.io/gateway-api/") ||
				strings.HasPrefix(types[0].PkgPath(), "github.com/backube/") ||
				strings.HasPrefix(types[0].PkgPath(), "github.com/cert-manager/") ||
				strings.HasPrefix(types[0].PkgPath(), "github.com/external-secrets/") ||
				strings.HasPrefix(types[0].PkgPath(), "github.com/cloudnative-pg/") ||
				strings.HasPrefix(types[0].PkgPath(), "github.com/go-kure/kure/pkg/kubernetes/victoriametrics/") ||
				strings.HasPrefix(types[0].PkgPath(), "github.com/mariadb-operator/") ||
				strings.HasPrefix(types[0].PkgPath(), "github.com/prometheus-operator/") ||
				strings.HasPrefix(types[0].PkgPath(), "github.com/cilium/") ||
				strings.HasPrefix(types[0].PkgPath(), "go.universe.tf/metallb/") ||
				strings.HasPrefix(types[0].PkgPath(), "github.com/rajsinghtech/garage-operator/")
			props := map[string]oam.PropertySchema{}
			for name, node := range schema {
				if _, renamed := coreKindRenamedFields[kind][name]; !renamed {
					props[name] = node
				}
			}
			for name, field := range coreKindRenamedFields[kind] {
				props[field] = schema[name]
			}
			w.fields("", types[0], props)
		}
		for _, path := range fullDepthPodLeftOut[kind] {
			if !w.used[path] {
				t.Errorf("%s: the pod template leaves out %s, which the walk did not reach", kind, path)
			}
		}
		for path := range w.used {
			usedLeftOut[kind+"."+path] = true
		}
		for _, path := range w.open {
			line := kind + " " + path
			if _, free := fullDepthFree[line]; free {
				usedFree[line] = true
				continue
			}
			open = append(open, line)
		}
	}
	for line := range fullDepthFree {
		if !usedFree[line] {
			t.Errorf("fullDepthFree names %q, which is not open", line)
		}
	}
	for key := range fullDepthLeftOut {
		if !usedLeftOut[key] {
			t.Errorf("fullDepthLeftOut names %s, which the walk did not reach", key)
		}
	}

	slices.Sort(open)
	for _, line := range open {
		t.Errorf("open: %q; publish it, or, where it stays open for good, add a row with its reason "+
			"to fullDepthFree (published open) or to fullDepthLeftOut as <component>.<path> (not published)", line)
	}
}

// depthWalk collects the open paths of one component type's schema. It does not
// descend below an open path.
type depthWalk struct {
	t    *testing.T
	kind string
	// described asks a description of 1 to descriptionCap bytes of each node
	// value reaches below the component's own properties: not of a left-out
	// node, and not of the item of a top-level list, which the kind describes.
	described bool
	leftOut   map[string]bool
	used      map[string]bool
	open      []string
}

// typed reports each published node, node and all below it, that declares no
// type, which no schema check holds to any.
func (w *depthWalk) typed(path string, node oam.PropertySchema) {
	if node.Type == "" && len(node.Types) == 0 {
		w.t.Errorf("%s %s: no type", w.kind, path)
	}
	for name, field := range node.Properties {
		w.typed(path+"."+name, field)
	}
	if node.AdditionalPropertiesSchema != nil {
		w.typed(path+".*", *node.AdditionalPropertiesSchema)
	}
	if node.Items != nil {
		w.typed(path+"[]", *node.Items)
	}
}

// shape holds a node to its own schema, with no Go type to compare with.
func (w *depthWalk) shape(path string, node oam.PropertySchema) {
	if node.Type == oam.PropertyTypeObject || slices.Contains(node.Types, oam.PropertyTypeObject) {
		if len(node.Properties) == 0 && node.AdditionalPropertiesSchema == nil {
			w.open = append(w.open, path)
			return
		}
		for _, name := range slices.Sorted(maps.Keys(node.Properties)) {
			w.shape(path+"."+name, node.Properties[name])
		}
		if node.AdditionalPropertiesSchema != nil {
			w.shape(path+".*", *node.AdditionalPropertiesSchema)
		}
	}
	if node.Type == oam.PropertyTypeArray || slices.Contains(node.Types, oam.PropertyTypeArray) {
		if node.Items == nil {
			w.open = append(w.open, path)
			return
		}
		w.shape(path+"[]", *node.Items)
	}
}

// value holds a node to the Go type it decodes into.
func (w *depthWalk) value(path string, typ reflect.Type, node oam.PropertySchema) {
	for typ.Kind() == reflect.Pointer {
		typ = typ.Elem()
	}
	// A top-level list's item is described by the kind itself, which may state
	// more than the cap holds.
	if w.described && strings.Contains(path, ".") {
		if d := strings.TrimSpace(node.Description); d == "" || len(d) > 400 {
			w.t.Errorf("%s %s: description of %d bytes, want 1 to 400", w.kind, path, len(d))
		}
	}
	switch typ {
	case reflect.TypeFor[resource.Quantity](), reflect.TypeFor[intstr.IntOrString](),
		reflect.TypeFor[metav1.Time](), reflect.TypeFor[metav1.MicroTime](), reflect.TypeFor[metav1.Duration](),
		reflect.TypeFor[metav1.ObjectMeta]():
		return
	}
	switch typ.Kind() {
	case reflect.Struct:
		// A type with no field (a choice written as `{}`) has nothing to name.
		if len(node.Properties) == 0 && len(depthFieldTypes(typ)) > 0 {
			w.open = append(w.open, path)
			return
		}
		w.fields(path+".", typ, node.Properties)
	case reflect.Slice, reflect.Array:
		if typ.Elem().Kind() == reflect.Uint8 {
			return
		}
		if node.Items == nil {
			w.open = append(w.open, path)
			return
		}
		w.value(path+"[]", typ.Elem(), *node.Items)
	case reflect.Map:
		if typ.Elem().Kind() == reflect.Interface {
			return
		}
		if node.AdditionalPropertiesSchema == nil {
			w.open = append(w.open, path)
			return
		}
		w.value(path+".*", typ.Elem(), *node.AdditionalPropertiesSchema)
	default: // A scalar has nothing below it.
	}
}

// fields holds the published fields of the struct type typ. A property typ has
// no field for is held by its shape.
func (w *depthWalk) fields(prefix string, typ reflect.Type, got map[string]oam.PropertySchema) {
	types := depthFieldTypes(typ)
	for _, name := range slices.Sorted(maps.Keys(types)) {
		path := prefix + name
		node, declared := got[name]
		if w.leftOut[path] {
			w.used[path] = true
			// A map left out is published open, with no value type; any other
			// left-out field is not published at all.
			if declared && (types[name].Kind() != reflect.Map || node.AdditionalPropertiesSchema != nil) {
				w.t.Errorf("%s %s: left out, and published", w.kind, path)
			}
			continue
		}
		if !declared {
			w.open = append(w.open, path)
			continue
		}
		w.value(path, types[name], node)
	}
	for _, name := range slices.Sorted(maps.Keys(got)) {
		if _, ok := types[name]; !ok {
			w.shape(prefix+name, got[name])
		}
	}
}

// depthFieldTypes maps each json field name of typ to its Go type, the fields of
// an embedded struct among them.
func depthFieldTypes(typ reflect.Type) map[string]reflect.Type {
	out := map[string]reflect.Type{}
	for f := range typ.Fields() {
		name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		switch {
		case name == "" && f.Anonymous:
			embedded := f.Type
			for embedded.Kind() == reflect.Pointer {
				embedded = embedded.Elem()
			}
			maps.Copy(out, depthFieldTypes(embedded))
		case name != "" && name != "-" && f.IsExported():
			out[name] = f.Type
		}
	}
	return out
}
