package oam

// vmGroup is the API group of the VictoriaMetrics operator's kinds
// (go-kure/launcher#1820).
const vmGroup = "operator.victoriametrics.com"

// reservedKeyInVMManagedMetadata is spec.managedMetadata of a VictoriaMetrics
// operator kind: labels and annotations the operator puts on every object it
// creates for the custom resource, its pods excepted (the pod template takes
// spec.podMetadata alone, VMSingle PodLabels and PodAnnotations in operator
// v0.76.0).
const reservedKeyInVMManagedMetadata ReservedKeyHolder = "spec.managedMetadata"

// vmHolders returns the rows of the VictoriaMetrics operator kinds whose
// metadata is authored:
//
//   - spec.podMetadata is the metadata of the pods, held to both checks;
//   - spec.managedMetadata, the metadata of the extra Service
//     (spec.serviceSpec.metadata) and that of the claims (a VMSingle's
//     spec.storageMetadata, a VMAgent's spec.statefulStorage.volumeClaimTemplate
//     and spec.claimTemplates, a VMAlertmanager's
//     spec.storage.volumeClaimTemplate and spec.claimTemplates) reach no pod, and
//     are held to the consumer's reserved keys alone, as the Prometheus
//     operator's claim templates are.
func vmHolders() []operatorMetadataKind {
	var rows []operatorMetadataKind
	for _, kind := range []string{"VMAgent", "VMAlert", "VMAlertmanager", "VMSingle"} {
		rows = append(rows,
			operatorMetadataKind{vmGroup, kind, metadataHolder{path: []string{"spec", "podMetadata"}, in: ReservedKeyInPodMetadata}},
			operatorMetadataKind{vmGroup, kind, metadataHolder{path: []string{"spec", "managedMetadata"}, in: reservedKeyInVMManagedMetadata, noPods: true}},
			operatorMetadataKind{vmGroup, kind, metadataHolder{path: []string{"spec", "serviceSpec", "metadata"}, in: ReservedKeyInServiceTemplate, noPods: true}})
	}
	claim := func(kind string, path ...string) operatorMetadataKind {
		return operatorMetadataKind{vmGroup, kind, metadataHolder{path: path, in: ReservedKeyInVolumeClaimTemplate, noPods: true}}
	}
	return append(rows,
		claim("VMSingle", "spec", "storageMetadata"),
		claim("VMAgent", "spec", "statefulStorage", "volumeClaimTemplate", "metadata"),
		claim("VMAgent", "spec", "claimTemplates", listStep, "metadata"),
		claim("VMAlertmanager", "spec", "storage", "volumeClaimTemplate", "metadata"),
		claim("VMAlertmanager", "spec", "claimTemplates", listStep, "metadata"))
}
