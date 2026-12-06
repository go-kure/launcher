package oam

import "slices"

// vmGroup is the API group of the VictoriaMetrics operator's kinds
// (go-kure/launcher#1820).
const vmGroup = "operator.victoriametrics.com"

// reservedKeyInVMManagedMetadata is spec.managedMetadata of a VictoriaMetrics
// operator kind: labels and annotations the operator puts on every object it
// creates for the custom resource, its pods excepted (the pod template takes
// spec.podMetadata alone, VMSingle PodLabels and PodAnnotations in operator
// v0.76.0).
const reservedKeyInVMManagedMetadata ReservedKeyHolder = "spec.managedMetadata"

// reservedKeyInVMRouting is the metadata of the Ingress or HTTPRoute the
// operator creates for a VMAuth.
const reservedKeyInVMRouting ReservedKeyHolder = "spec.ingress or spec.httpRoute"

// vmHolders returns the rows of the VictoriaMetrics operator kinds whose
// metadata is authored:
//
//   - spec.podMetadata is the metadata of the pods, held to both checks;
//   - spec.managedMetadata, the metadata of the extra Service
//     (spec.serviceSpec.metadata) and that of the claims (a VMSingle's
//     spec.storageMetadata, a VMAgent's spec.statefulStorage.volumeClaimTemplate
//     and spec.claimTemplates, a VMAlertmanager's
//     spec.storage.volumeClaimTemplate and spec.claimTemplates, and the same of
//     the VictoriaLogs and VictoriaTraces kinds) reach no pod, and are held to
//     the consumer's reserved keys alone, as the Prometheus operator's claim
//     templates are.
func vmHolders() []operatorMetadataKind {
	var rows []operatorMetadataKind
	for _, kind := range []string{"VLAgent", "VLSingle", "VMAgent", "VMAlert", "VMAlertmanager", "VMAuth", "VMSingle", "VTAgent", "VTSingle"} {
		rows = append(rows,
			operatorMetadataKind{vmGroup, kind, metadataHolder{path: []string{"spec", "podMetadata"}, in: ReservedKeyInPodMetadata}},
			operatorMetadataKind{vmGroup, kind, metadataHolder{path: []string{"spec", "managedMetadata"}, in: reservedKeyInVMManagedMetadata, noPods: true}},
			operatorMetadataKind{vmGroup, kind, metadataHolder{path: []string{"spec", "serviceSpec", "metadata"}, in: ReservedKeyInServiceTemplate, noPods: true}})
	}
	claim := func(kind string, path ...string) operatorMetadataKind {
		return operatorMetadataKind{vmGroup, kind, metadataHolder{path: path, in: ReservedKeyInVolumeClaimTemplate, noPods: true}}
	}
	// The Ingress and the HTTPRoute the operator creates for a VMAuth carry the
	// metadata written beside their rules.
	for _, section := range []string{"ingress", "httpRoute"} {
		rows = append(rows, operatorMetadataKind{vmGroup, "VMAuth", metadataHolder{path: []string{"spec", section}, in: reservedKeyInVMRouting, noPods: true}})
	}
	// A VMCluster repeats the same places in each of its pod sections.
	rows = append(rows, operatorMetadataKind{vmGroup, "VMCluster", metadataHolder{path: []string{"spec", "managedMetadata"}, in: reservedKeyInVMManagedMetadata, noPods: true}})
	for _, section := range [][]string{{"vmstorage"}, {"vmselect"}, {"vminsert"}, {"requestsLoadBalancer", "spec"}} {
		at := append([]string{"spec"}, section...)
		rows = append(rows,
			operatorMetadataKind{vmGroup, "VMCluster", metadataHolder{path: append(slices.Clone(at), "podMetadata"), in: ReservedKeyInPodMetadata}},
			operatorMetadataKind{vmGroup, "VMCluster", metadataHolder{path: append(slices.Clone(at), "serviceSpec", "metadata"), in: ReservedKeyInServiceTemplate, noPods: true}})
	}
	rows = append(rows,
		claim("VMCluster", "spec", "vmstorage", "storage", "volumeClaimTemplate", "metadata"),
		claim("VMCluster", "spec", "vmstorage", "claimTemplates", listStep, "metadata"),
		claim("VMCluster", "spec", "vmselect", "storage", "volumeClaimTemplate", "metadata"))
	// A VLCluster and a VTCluster: the same, with claims on their storage alone.
	for kind, sections := range map[string][]string{"VLCluster": {"vlinsert", "vlselect", "vlstorage"}, "VTCluster": {"insert", "select", "storage"}} {
		rows = append(rows, operatorMetadataKind{vmGroup, kind, metadataHolder{path: []string{"spec", "managedMetadata"}, in: reservedKeyInVMManagedMetadata, noPods: true}})
		for _, section := range [][]string{{sections[0]}, {sections[1]}, {sections[2]}, {"requestsLoadBalancer", "spec"}} {
			at := append([]string{"spec"}, section...)
			rows = append(rows,
				operatorMetadataKind{vmGroup, kind, metadataHolder{path: append(slices.Clone(at), "podMetadata"), in: ReservedKeyInPodMetadata}},
				operatorMetadataKind{vmGroup, kind, metadataHolder{path: append(slices.Clone(at), "serviceSpec", "metadata"), in: ReservedKeyInServiceTemplate, noPods: true}})
		}
		rows = append(rows,
			claim(kind, "spec", sections[2], "storage", "volumeClaimTemplate", "metadata"),
			claim(kind, "spec", sections[2], "claimTemplates", listStep, "metadata"))
	}
	// The kinds of operator/v1: a single instance's claim, an agent's claims.
	for _, kind := range []string{"VLSingle", "VTSingle"} {
		rows = append(rows, claim(kind, "spec", "storageMetadata"))
	}
	for _, kind := range []string{"VLAgent", "VMAnomaly", "VTAgent"} {
		rows = append(rows,
			claim(kind, "spec", "storage", "volumeClaimTemplate", "metadata"),
			claim(kind, "spec", "claimTemplates", listStep, "metadata"))
	}
	// A VMAnomaly: the pods' and the managed metadata; it has no extra Service.
	rows = append(rows,
		operatorMetadataKind{vmGroup, "VMAnomaly", metadataHolder{path: []string{"spec", "podMetadata"}, in: ReservedKeyInPodMetadata}},
		operatorMetadataKind{vmGroup, "VMAnomaly", metadataHolder{path: []string{"spec", "managedMetadata"}, in: reservedKeyInVMManagedMetadata, noPods: true}})
	// A VMEstimator: its two pod sections, with no claim of their own.
	rows = append(rows, operatorMetadataKind{vmGroup, "VMEstimator", metadataHolder{path: []string{"spec", "managedMetadata"}, in: reservedKeyInVMManagedMetadata, noPods: true}})
	for _, section := range []string{"storage", "select"} {
		rows = append(rows,
			operatorMetadataKind{vmGroup, "VMEstimator", metadataHolder{path: []string{"spec", section, "podMetadata"}, in: ReservedKeyInPodMetadata}},
			operatorMetadataKind{vmGroup, "VMEstimator", metadataHolder{path: []string{"spec", section, "serviceSpec", "metadata"}, in: ReservedKeyInServiceTemplate, noPods: true}})
	}
	// A VMUser, a shipped definition: the metadata of the Secret the operator
	// creates for the user.
	rows = append(rows, operatorMetadataKind{vmGroup, "VMUser", metadataHolder{path: []string{"spec", "managedMetadata"}, in: reservedKeyInVMManagedMetadata, noPods: true}})
	return append(rows,
		claim("VMSingle", "spec", "storageMetadata"),
		claim("VMAgent", "spec", "statefulStorage", "volumeClaimTemplate", "metadata"),
		claim("VMAgent", "spec", "claimTemplates", listStep, "metadata"),
		claim("VMAlertmanager", "spec", "storage", "volumeClaimTemplate", "metadata"),
		claim("VMAlertmanager", "spec", "claimTemplates", listStep, "metadata"))
}
