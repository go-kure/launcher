package oam_test

import (
	"slices"
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin/registry"
)

// Every kind a built-in kind component emits is classified: it makes no pods, or
// it is listed here. A kind in neither place would be read as one that may run
// pods, and a Service beside it would then select the whole component.
func TestPodlessKinds_CoverTheBuiltins(t *testing.T) {
	// Kinds that are pods, or that a controller makes pods for.
	mayRunPods := []string{
		"Alertmanager.monitoring.coreos.com", "Backup.k8s.mariadb.com", "Cluster.postgresql.cnpg.io",
		"CronJob.batch", "DaemonSet.apps", "Deployment.apps", "Gateway.gateway.networking.k8s.io",
		"HelmRelease.helm.toolkit.fluxcd.io", "Job.batch", "Kustomization.kustomize.toolkit.fluxcd.io",
		"MariaDB.k8s.mariadb.com", "PhysicalBackup.k8s.mariadb.com", "Pod", "Pooler.postgresql.cnpg.io",
		"Prometheus.monitoring.coreos.com", "ReplicaSet.apps", "ReplicationController",
		"ReplicationDestination.volsync.backube", "ReplicationSource.volsync.backube",
		"Restore.k8s.mariadb.com", "SqlJob.k8s.mariadb.com", "StatefulSet.apps",
		"ThanosRuler.monitoring.coreos.com",
	}
	for _, kind := range []string{
		"VLAgent", "VLCluster", "VLDistributed", "VLSingle", "VMAgent", "VMAlert", "VMAlertmanager",
		"VMAnomaly", "VMAuth", "VMCluster", "VMDistributed", "VMEstimator", "VMSingle", "VTAgent",
		"VTCluster", "VTSingle",
	} {
		mayRunPods = append(mayRunPods, kind+".operator.victoriametrics.com")
	}
	var unclassified []string
	for _, handler := range registry.ComponentHandlers() {
		provider, ok := handler.(oam.ComponentObjectProvider)
		if !ok {
			continue
		}
		kind, _ := provider.ComponentObject()
		if !oam.MakesNoPods(kind) && !slices.Contains(mayRunPods, kind.String()) {
			unclassified = append(unclassified, kind.String())
		}
	}
	slices.Sort(unclassified)
	for _, kind := range slices.Compact(unclassified) {
		t.Errorf("%s is neither known to make no pods nor listed as one that may", kind)
	}
}
