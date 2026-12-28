package components

import (
	"encoding/json"
	"fmt"
	"strings"

	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"
	exactjson "sigs.k8s.io/json"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam"
)

// This file holds the host access check of the typed kinds, run on a raw object
// of the kind (go-kure/launcher#2246). A kind launcher has a typed component
// for, whose check refuses host network, host PID, host IPC, a privileged
// container or a hostPath volume, is held to that same check when a raw object
// of it is carried: by manifests, by passthrough, or rendered from a chart. The
// check is the typed kind's own enforce, never a copy.

// rawHostAccessCheck is the host access check of one typed kind.
type rawHostAccessCheck struct {
	// component is the typed component's type.
	component string
	// version is the API version the typed component reads.
	version schema.GroupVersion
	// check holds the spec of a raw object of the kind to the typed kind's
	// check under p: see hostRow.
	check func(spec map[string]any, p oam.EnvironmentPolicy) error
}

// hostRow is the row of one kind: its spec is read as the API server reads it,
// field names matched exactly and unknown fields ignored, and held to the typed
// kind's enforce under a view of the policy that limits nothing but host access
// (hostAccessOnly). A refusal of another class is dropped. A spec that does not
// decode, or whose check ends in an error that is no refusal, is refused as
// unreadable: what it asks for cannot be told.
func hostRow[T any](component, kind, upstream string, enforce func(*T, oam.EnvironmentPolicy) error) (schema.GroupKind, rawHostAccessCheck) {
	version := schema.FromAPIVersionAndKind(strings.Fields(upstream)[0], kind).GroupVersion()
	return schema.GroupKind{Group: version.Group, Kind: kind}, rawHostAccessCheck{component: component, version: version, check: func(spec map[string]any, p oam.EnvironmentPolicy) error {
		decoded := new(T)
		data, err := json.Marshal(spec)
		if err == nil {
			err = exactjson.UnmarshalCaseSensitivePreserveInts(data, decoded)
		}
		if err != nil {
			// The decode error is not carried: it can quote the value it failed on.
			return hostAccessUnreadable(component, "it does not decode as the component reads it")
		}
		err = enforce(decoded, p)
		if err == nil {
			return nil
		}
		var refusal *oam.PolicyRefusal
		if !errors.As(err, &refusal) {
			return hostAccessUnreadable(component, "the component's check of it did not finish")
		}
		switch refusal.Class {
		case oam.RefusalHostNamespace, oam.RefusalPrivileged, oam.RefusalHostPath:
			return errors.Wrap(err, "spec")
		default:
			return nil
		}
	}}
}

func hostAccessUnreadable(component, why string) error {
	return oam.NewPolicyRefusal(oam.RefusalUnreadableObject, fmt.Sprintf("spec: %s (%s), so the host access it may ask for cannot be told, and the environment policy bounds that", why, component))
}

// rawHostAccessChecks are the typed kinds whose check refuses host access, by
// group and kind: every component whose published bounds declare
// host-namespace, privileged or host-path, other than those that hold a pod
// spec (enforceRenderedObjectPolicy reads it) or carry raw objects
// (TestRawHostAccess_CasesCoverEveryDeclaredClass).
var rawHostAccessChecks = func() map[schema.GroupKind]rawHostAccessCheck {
	out := map[schema.GroupKind]rawHostAccessCheck{}
	add := func(gk schema.GroupKind, row rawHostAccessCheck) { out[gk] = row }
	add(hostRow("alertmanager", "Alertmanager", alertmanagerKind.upstream, alertmanagerKind.enforce))
	add(hostRow("prometheus", "Prometheus", prometheusKind.upstream, prometheusKind.enforce))
	add(hostRow("thanosruler", "ThanosRuler", thanosRulerKind.upstream, thanosRulerKind.enforce))
	add(hostRow("vl-agent", "VLAgent", vlAgentKindValue.upstream, vlAgentKindValue.enforce))
	add(hostRow("vl-cluster", "VLCluster", vlClusterKindValue.upstream, vlClusterKindValue.enforce))
	add(hostRow("vl-distributed", "VLDistributed", vlDistributedKindValue.upstream, vlDistributedKindValue.enforce))
	add(hostRow("vl-single", "VLSingle", vlSingleKindValue.upstream, vlSingleKindValue.enforce))
	add(hostRow("vt-agent", "VTAgent", vtAgentKindValue.upstream, vtAgentKindValue.enforce))
	add(hostRow("vt-cluster", "VTCluster", vtClusterKindValue.upstream, vtClusterKindValue.enforce))
	add(hostRow("vt-single", "VTSingle", vtSingleKindValue.upstream, vtSingleKindValue.enforce))
	add(hostRow("vm-agent", "VMAgent", vmAgentKindValue.upstream, vmAgentKindValue.enforce))
	add(hostRow("vm-alert", "VMAlert", vmAlertKindValue.upstream, vmAlertKindValue.enforce))
	add(hostRow("vm-alertmanager", "VMAlertmanager", vmAlertmanagerKindValue.upstream, vmAlertmanagerKindValue.enforce))
	add(hostRow("vm-anomaly", "VMAnomaly", vmAnomalyKindValue.upstream, vmAnomalyKindValue.enforce))
	add(hostRow("vm-auth", "VMAuth", vmAuthKindValue.upstream, vmAuthKindValue.enforce))
	add(hostRow("vm-cluster", "VMCluster", vmClusterKindValue.upstream, vmClusterKindValue.enforce))
	add(hostRow("vm-distributed", "VMDistributed", vmDistributedKindValue.upstream, vmDistributedKindValue.enforce))
	add(hostRow("vm-estimator", "VMEstimator", vmEstimatorKindValue.upstream, vmEstimatorKindValue.enforce))
	add(hostRow("vm-single", "VMSingle", vmSingleKindValue.upstream, vmSingleKindValue.enforce))
	add(hostRow("cnpg-pooler", "Pooler", cnpgPoolerRawKind.upstream, enforceCnpgPoolerSpec))
	add(hostRow("cnpg-cluster", "Cluster", cnpgClusterUpstream, enforceCnpgClusterSecurity))
	add(hostRow("mariadb", "MariaDB", mariadbKindValue.upstream, mariadbKindValue.enforce))
	add(hostRow("mariadb-backup", "Backup", mariadbBackupKind.upstream, mariadbBackupKind.enforce))
	add(hostRow("mariadb-physicalbackup", "PhysicalBackup", mariadbPhysicalBackupKind.upstream, mariadbPhysicalBackupKind.enforce))
	add(hostRow("mariadb-restore", "Restore", mariadbRestoreKind.upstream, mariadbRestoreKind.enforce))
	add(hostRow("mariadb-sqljob", "SqlJob", mariadbSqlJobKind.upstream, mariadbSqlJobKind.enforce))
	add(hostRow("replicationsource", "ReplicationSource", replicationSourceKind.upstream, replicationSourceKind.enforce))
	add(hostRow("replicationdestination", "ReplicationDestination", replicationDestinationKind.upstream, replicationDestinationKind.enforce))
	return out
}()

// enforceTypedHostAccess holds a raw object to the host access check of the
// typed kind of its group and kind. An object of a kind with no row, one in
// another API version than the typed component reads, and every object under a
// policy that allows every host access, pass unread. Every caller yields
// objects that state their apiVersion and kind.
func enforceTypedHostAccess(obj client.Object, p oam.EnvironmentPolicy) error {
	if p.AllowHostNetwork() && p.AllowHostPID() && p.AllowHostIPC() && p.AllowPrivileged() && p.AllowHostPathVolumes() {
		return nil
	}
	gvk := obj.GetObjectKind().GroupVersionKind()
	row, ok := rawHostAccessChecks[gvk.GroupKind()]
	if !ok || gvk.GroupVersion() != row.version {
		return nil
	}
	spec, ok := rawObjectSpec(obj)
	if !ok {
		return hostAccessUnreadable(row.component, "it is no JSON object")
	}
	return row.check(spec, &hostAccessOnly{policy: p})
}

// hostAccessOnly is a view of an environment policy that limits nothing but
// host access: no maximum, no allowlist, explicit secrets allowed, and each
// host access switch as the viewed policy answers it.
type hostAccessOnly struct {
	oam.NoopPolicy
	policy oam.EnvironmentPolicy
}

func (v *hostAccessOnly) AllowHostNetwork() bool     { return v.policy.AllowHostNetwork() }
func (v *hostAccessOnly) AllowPrivileged() bool      { return v.policy.AllowPrivileged() }
func (v *hostAccessOnly) AllowHostPID() bool         { return v.policy.AllowHostPID() }
func (v *hostAccessOnly) AllowHostIPC() bool         { return v.policy.AllowHostIPC() }
func (v *hostAccessOnly) AllowHostPathVolumes() bool { return v.policy.AllowHostPathVolumes() }
