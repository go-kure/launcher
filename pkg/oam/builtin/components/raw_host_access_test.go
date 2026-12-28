package components_test

import (
	"maps"
	"slices"
	"testing"

	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/yaml"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin/components"
	"github.com/go-kure/launcher/pkg/oam/builtin/registry"
)

// A raw object of a kind whose typed component refuses host access is refused
// for the same field with the same words (go-kure/launcher#2246).

// rawHostOnly allows the one kind of host access the named field asks for, so
// a view of the policy that drops an Allow method refuses.
type rawHostOnly struct {
	*oam.NoopPolicy
	field string
}

func (p rawHostOnly) AllowHostNetwork() bool { return p.field == "hostNetwork" }
func (p rawHostOnly) AllowHostPID() bool     { return p.field == "hostPID" }
func (p rawHostOnly) AllowHostIPC() bool     { return p.field == "hostIPC" }
func (p rawHostOnly) AllowPrivileged() bool {
	return p.field == "privileged" || p.field == "hostProcess"
}
func (p rawHostOnly) AllowHostPathVolumes() bool { return p.field == "hostPath" }

// rawHostField is one spec that asks for host access, with the class it is
// refused as.
type rawHostField struct {
	name  string
	class oam.RefusalClass
	ask   map[string]any
}

type rawHostCase struct {
	component  string
	handler    oam.ComponentHandler
	apiVersion string
	kind       string
	// base is a spec both the component and the API take.
	base   map[string]any
	fields []rawHostField
}

func rawHostNetwork(under func(map[string]any) map[string]any) rawHostField {
	return rawHostField{"hostNetwork", oam.RefusalHostNamespace, under(map[string]any{"hostNetwork": true})}
}

func rawHostPath(under func(map[string]any) map[string]any) rawHostField {
	return rawHostField{"hostPath", oam.RefusalHostPath, under(map[string]any{"volumes": []any{
		map[string]any{"name": "node", "hostPath": map[string]any{"path": "/var/log"}},
	}})}
}

func rawPrivileged(under func(map[string]any) map[string]any) rawHostField {
	return rawHostField{"privileged", oam.RefusalPrivileged, under(map[string]any{"containers": []any{
		map[string]any{"name": "side", "image": "example.com/side:1.0", "securityContext": map[string]any{"privileged": true}},
	}})}
}

func rawAtRoot(m map[string]any) map[string]any { return m }

func rawUnder(keys ...string) func(map[string]any) map[string]any {
	return func(m map[string]any) map[string]any {
		for i := len(keys) - 1; i >= 0; i-- {
			m = map[string]any{keys[i]: m}
		}
		return m
	}
}

func rawAllThree(under func(map[string]any) map[string]any) []rawHostField {
	return []rawHostField{rawHostNetwork(under), rawHostPath(under), rawPrivileged(under)}
}

// rawMerge is base with over, maps merged key by key.
func rawMerge(base, over map[string]any) map[string]any {
	out := maps.Clone(base)
	if out == nil {
		out = map[string]any{}
	}
	for k, v := range over {
		under, ok := out[k].(map[string]any)
		add, isMap := v.(map[string]any)
		if ok && isMap {
			out[k] = rawMerge(under, add)
			continue
		}
		out[k] = v
	}
	return out
}

const (
	rawVMv1       = "operator.victoriametrics.com/v1"
	rawVMv1beta1  = "operator.victoriametrics.com/v1beta1"
	rawVMv1alpha1 = "operator.victoriametrics.com/v1alpha1"
	rawMariaDB    = "k8s.mariadb.com/v1alpha1"
	rawVolsync    = "volsync.backube/v1alpha1"
	rawMonitoring = "monitoring.coreos.com/v1"
)

func rawHostCases() []rawHostCase {
	remote := map[string]any{"remoteWrite": []any{map[string]any{"url": "https://logs.example.com/insert"}}}
	db := map[string]any{"mariaDbRef": map[string]any{"name": "db"}}
	claim := map[string]any{"resources": map[string]any{"requests": map[string]any{"storage": "1Gi"}}}
	backup := rawMerge(db, map[string]any{"storage": map[string]any{"persistentVolumeClaim": claim}})
	stagingPath := rawHostField{"hostPath", oam.RefusalHostPath, map[string]any{"stagingStorage": map[string]any{
		"volume": map[string]any{"hostPath": map[string]any{"path": "/var/lib/staging"}},
	}}}
	rootPrivileged := rawHostField{"privileged", oam.RefusalPrivileged, map[string]any{"securityContext": map[string]any{"privileged": true}}}
	hostProcess := rawHostField{"hostProcess", oam.RefusalPrivileged, map[string]any{"restic": map[string]any{
		"moverSecurityContext": map[string]any{"windowsOptions": map[string]any{"hostProcess": true}},
	}}}
	template := rawUnder("template", "spec")
	return []rawHostCase{
		{"alertmanager", &components.AlertmanagerHandler{}, rawMonitoring, "Alertmanager", map[string]any{}, rawAllThree(rawAtRoot)},
		{"prometheus", &components.PrometheusHandler{}, rawMonitoring, "Prometheus", map[string]any{}, rawAllThree(rawAtRoot)},
		{"thanosruler", &components.ThanosRulerHandler{}, rawMonitoring, "ThanosRuler", map[string]any{"queryEndpoints": []any{"http://query:9090"}},
			[]rawHostField{rawHostPath(rawAtRoot), rawPrivileged(rawAtRoot)}},
		{"vl-agent", &components.VLAgentHandler{}, rawVMv1, "VLAgent", remote, rawAllThree(rawAtRoot)},
		{"vl-single", &components.VLSingleHandler{}, rawVMv1, "VLSingle", map[string]any{}, rawAllThree(rawAtRoot)},
		{"vt-agent", &components.VTAgentHandler{}, rawVMv1, "VTAgent", remote, rawAllThree(rawAtRoot)},
		{"vt-single", &components.VTSingleHandler{}, rawVMv1, "VTSingle", map[string]any{}, rawAllThree(rawAtRoot)},
		{"vm-agent", &components.VMAgentHandler{}, rawVMv1beta1, "VMAgent", remote, rawAllThree(rawAtRoot)},
		{"vm-alert", &components.VMAlertHandler{}, rawVMv1beta1, "VMAlert", map[string]any{
			"datasource": map[string]any{"url": "https://metrics.example.com"}, "notifier": map[string]any{"url": "https://alerts.example.com"},
		}, rawAllThree(rawAtRoot)},
		{"vm-alertmanager", &components.VMAlertmanagerHandler{}, rawVMv1beta1, "VMAlertmanager", map[string]any{}, rawAllThree(rawAtRoot)},
		{"vm-anomaly", &components.VMAnomalyHandler{}, rawVMv1, "VMAnomaly", map[string]any{
			"reader": map[string]any{"datasourceURL": "https://metrics.example.com", "samplingPeriod": "1m"},
			"writer": map[string]any{"datasourceURL": "https://metrics.example.com"},
		}, rawAllThree(rawAtRoot)},
		{"vm-auth", &components.VMAuthHandler{}, rawVMv1beta1, "VMAuth", map[string]any{}, rawAllThree(rawAtRoot)},
		{"vm-single", &components.VMSingleHandler{}, rawVMv1beta1, "VMSingle", map[string]any{"retentionPeriod": "1"}, rawAllThree(rawAtRoot)},
		{"vl-cluster", &components.VLClusterHandler{}, rawVMv1, "VLCluster", map[string]any{}, rawAllThree(rawUnder("vlinsert"))},
		{"vt-cluster", &components.VTClusterHandler{}, rawVMv1, "VTCluster", map[string]any{}, rawAllThree(rawUnder("insert"))},
		{"vm-cluster", &components.VMClusterHandler{}, rawVMv1beta1, "VMCluster", map[string]any{"retentionPeriod": "1"}, rawAllThree(rawUnder("vminsert"))},
		{"vm-estimator", &components.VMEstimatorHandler{}, rawVMv1, "VMEstimator", map[string]any{}, rawAllThree(rawUnder("storage"))},
		// The operator builds a VMAuth only for a document with a zone.
		{"vl-distributed", &components.VLDistributedHandler{}, rawVMv1alpha1, "VLDistributed", map[string]any{"zones": []any{map[string]any{"name": "east"}}}, rawAllThree(rawUnder("vmauth", "spec"))},
		{"vm-distributed", &components.VMDistributedHandler{}, rawVMv1alpha1, "VMDistributed", map[string]any{"zones": []any{map[string]any{"name": "east"}}}, rawAllThree(rawUnder("vmauth", "spec"))},
		{"cnpg-pooler", &components.CnpgPoolerHandler{}, "postgresql.cnpg.io/v1", "Pooler", minimalPooler(), append(rawAllThree(template),
			rawHostField{"hostPID", oam.RefusalHostNamespace, template(map[string]any{"hostPID": true})},
			rawHostField{"hostIPC", oam.RefusalHostNamespace, template(map[string]any{"hostIPC": true})},
		)},
		{"cnpg-cluster", &components.CnpgClusterHandler{}, "postgresql.cnpg.io/v1", "Cluster", map[string]any{"instances": 1, "storage": map[string]any{"size": "1Gi"}},
			[]rawHostField{rootPrivileged}},
		{"mariadb", &components.MariadbHandler{}, rawMariaDB, "MariaDB", map[string]any{}, []rawHostField{rawHostPath(rawAtRoot), rootPrivileged}},
		{"mariadb-backup", &components.MariadbBackupHandler{}, rawMariaDB, "Backup", backup, []rawHostField{stagingPath, rootPrivileged}},
		{"mariadb-physicalbackup", &components.MariadbPhysicalBackupHandler{}, rawMariaDB, "PhysicalBackup", backup, []rawHostField{stagingPath, rootPrivileged}},
		{"mariadb-restore", &components.MariadbRestoreHandler{}, rawMariaDB, "Restore", rawMerge(db, map[string]any{"backupRef": map[string]any{"name": "nightly"}}),
			[]rawHostField{stagingPath, rootPrivileged}},
		{"mariadb-sqljob", &components.MariadbSqlJobHandler{}, rawMariaDB, "SqlJob", rawMerge(db, map[string]any{
			"username": "app", "passwordSecretKeyRef": map[string]any{"name": "app", "key": "password"}, "sql": "SELECT 1",
		}), []rawHostField{rootPrivileged}},
		{"replicationsource", &components.ReplicationSourceHandler{}, rawVolsync, "ReplicationSource", map[string]any{}, []rawHostField{hostProcess}},
		{"replicationdestination", &components.ReplicationDestinationHandler{}, rawVolsync, "ReplicationDestination", map[string]any{}, []rawHostField{hostProcess}},
	}
}

// TestRawHostAccess_RefusedAsTheComponentRefuses: for each kind and field, the
// component refuses, each route, a chart render included, refuses with the
// component's words, and a policy that allows that access builds.
func TestRawHostAccess_RefusedAsTheComponentRefuses(t *testing.T) {
	routes := append(slices.Clone(rawRoutes), rawRoute{name: "chart", build: func(t *testing.T, object map[string]any, p oam.EnvironmentPolicy) ([]client.Object, error) {
		t.Helper()
		doc, err := yaml.Marshal(object)
		if err != nil {
			t.Fatalf("encoding the test object: %v", err)
		}
		return htTransform(startMinimalHelmChartServer(t, "testchart", "0.1.0", map[string]string{"templates/o.yaml": string(doc)}), p)
	}})
	for _, tc := range rawHostCases() {
		for _, field := range tc.fields {
			spec := rawMerge(tc.base, field.ask)
			t.Run(tc.component+"/"+field.name, func(t *testing.T) {
				_, err := pvTransform(tc.component, tc.handler, rawMerge(nil, spec), &oam.NoopPolicy{})
				rcWantClass(t, err, field.class)
				want := policyRefusalText(t, err)
				for _, route := range routes {
					t.Run(route.name, func(t *testing.T) {
						object := rawObject(tc.apiVersion, tc.kind, spec)
						_, err := route.build(t, object, &oam.NoopPolicy{})
						rcWantClass(t, err, field.class)
						if got := policyRefusalText(t, err); got != want {
							t.Errorf("refusal %q, want the component's %q", got, want)
						}
						objs, err := route.build(t, object, rawHostOnly{&oam.NoopPolicy{}, field.name})
						rawWantBuilt(t, objs, err)
					})
				}
			})
		}
	}
}

// TestRawHostAccess_PartSpecs: a spec read in part does not panic and hides
// nothing: empty, the field alone, and the field beside another mistake.
func TestRawHostAccess_PartSpecs(t *testing.T) {
	for _, tc := range rawHostCases() {
		t.Run(tc.component, func(t *testing.T) {
			for _, route := range rawRoutes {
				objs, err := route.build(t, rawObject(tc.apiVersion, tc.kind, map[string]any{}), &oam.NoopPolicy{})
				rawWantBuilt(t, objs, err)
				for _, field := range tc.fields {
					alone := field.ask
					if zones, ok := tc.base["zones"]; ok {
						alone = rawMerge(alone, map[string]any{"zones": zones})
					}
					_, err := route.build(t, rawObject(tc.apiVersion, tc.kind, alone), &oam.NoopPolicy{})
					rcWantClass(t, err, field.class)
					// The operator check of a VLAgent refuses an unknown field itself.
					want := field.class
					if tc.kind == "VLAgent" {
						want = oam.RefusalUnreadableObject
					}
					unknown := rawMerge(alone, map[string]any{"fieldOfALaterRelease": true})
					_, err = route.build(t, rawObject(tc.apiVersion, tc.kind, unknown), &oam.NoopPolicy{})
					rcWantClass(t, err, want)
				}
			}
		})
	}
	// A component's check that does not finish refuses the object, and one
	// access allowed does not allow another.
	for _, route := range rawRoutes {
		spec := map[string]any{"zones": []any{map[string]any{"name": "EAST"}}}
		_, err := route.build(t, rawObject(rawVMv1alpha1, "VMDistributed", spec), &oam.NoopPolicy{})
		rcWantClass(t, err, oam.RefusalUnreadableObject)
		host := rawObject(rawVMv1beta1, "VMAgent", map[string]any{"hostNetwork": true})
		_, err = route.build(t, host, rawHostOnly{&oam.NoopPolicy{}, "hostPath"})
		rcWantClass(t, err, oam.RefusalHostNamespace)
	}
}

// TestRawHostAccess_Unchanged: what is refused today keeps its words, and an
// API version launcher does not know is not read.
func TestRawHostAccess_Unchanged(t *testing.T) {
	credential := map[string]any{"remoteWrite": []any{map[string]any{"url": "https://metrics.example.com/api/v1/write", "headers": []any{"Authorization: Bearer " + esSentinel}}}}
	host := rawMerge(credential, map[string]any{"hostNetwork": true})
	for _, route := range rawRoutes {
		t.Run(route.name, func(t *testing.T) {
			_, err := route.build(t, rawObject(rawVMv1beta1, "VMAgent", credential), esForbidding())
			rcWantClass(t, err, oam.RefusalExplicitSecret)
			want := err.Error()
			_, err = route.build(t, rawObject(rawVMv1beta1, "VMAgent", host), esForbidding())
			rcWantClass(t, err, oam.RefusalExplicitSecret)
			if got := err.Error(); got != want {
				t.Errorf("error %q, want %q", got, want)
			}
			objs, err := route.build(t, rawObject("operator.victoriametrics.com/v9", "VMAgent", host), &oam.NoopPolicy{})
			rawWantBuilt(t, objs, err)
		})
	}
}

// TestRawHostAccess_CasesCoverEveryDeclaredClass: every component whose bounds
// declare a host access class has a case for that class, or is held elsewhere.
func TestRawHostAccess_CasesCoverEveryDeclaredClass(t *testing.T) {
	// Held by the check of rendered objects, or a carrier of raw objects.
	elsewhere := []string{
		"cronjob", "daemonset", "deployment", "job", "pod", "podtemplate", "replicaset",
		"replicationcontroller", "statefulset", "role-deployment", "persistentvolume",
		"manifests", "passthrough", "helmtemplate",
	}
	host := []oam.RefusalClass{oam.RefusalHostNamespace, oam.RefusalPrivileged, oam.RefusalHostPath}
	cases := map[string][]oam.RefusalClass{}
	for _, tc := range rawHostCases() {
		for _, field := range tc.fields {
			cases[tc.component] = append(cases[tc.component], field.class)
		}
	}
	declares := map[string]map[oam.RefusalClass]bool{}
	var walk func(typ string, s oam.PropertySchema)
	walk = func(typ string, s oam.PropertySchema) {
		for _, class := range s.BoundedBy {
			if slices.Contains(host, class) {
				if declares[typ] == nil {
					declares[typ] = map[oam.RefusalClass]bool{}
				}
				declares[typ][class] = true
			}
		}
		for _, child := range s.Properties {
			walk(typ, child)
		}
		if s.Items != nil {
			walk(typ, *s.Items)
		}
	}
	for typ, props := range oam.NewTransformer(registry.ComponentHandlers(), nil).HandlerSchemas().Components {
		for _, s := range props {
			walk(typ, s)
		}
	}
	for typ, classes := range declares {
		if slices.Contains(elsewhere, typ) {
			continue
		}
		for class := range classes {
			if !slices.Contains(cases[typ], class) {
				t.Errorf("component %q declares %s and has no case for it", typ, class)
			}
		}
	}
}
