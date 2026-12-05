package components

import (
	"maps"
	"slices"
)

// The hand-kept paths of a VMCluster, which repeat for each of its sections.

// vmClusterPodSections are the sections that describe pods.
var vmClusterPodSections = []string{"requestsLoadBalancer.spec", "vminsert", "vmselect", "vmstorage"}

// vmClusterUnder returns each of paths under each section of sections.
func vmClusterUnder(sections []string, paths ...string) []string {
	var out []string
	for _, s := range sections {
		for _, p := range paths {
			out = append(out, s+"."+p)
		}
	}
	slices.Sort(out)
	return out
}

// vmClusterDefaultedZeros: as vmAgentDefaultedZeros, for the `hpa` section of
// each pod section.
var vmClusterDefaultedZeros = vmSectionDefaultedZeros(vmClusterPodSections)

// vmSectionDefaultedZeros are vmagent's defaulted zeros under each section.
func vmSectionDefaultedZeros(sections []string) defaultedZeroFields {
	fields := map[string]string{}
	for _, s := range sections {
		for path, reason := range maps.All(vmAgentDefaultedZeros.fields) {
			fields[s+"."+path] = reason
		}
	}
	return defaultedZeroFields{api: vmAgentDefaultedZeros.api, defaulter: vmAgentDefaultedZeros.defaulter, fields: fields}
}

// vmHPASelectors and vmNetworkPolicySelectors are the label selectors of an
// `hpa` and a `networkPolicy` section.
var (
	vmHPASelectors = []string{
		"hpa.metrics[].external.metric.selector",
		"hpa.metrics[].object.metric.selector",
		"hpa.metrics[].pods.metric.selector",
	}
	vmNetworkPolicySelectors = []string{
		"networkPolicy.egress[].to[].namespaceSelector",
		"networkPolicy.egress[].to[].podSelector",
		"networkPolicy.ingress[].from[].namespaceSelector",
		"networkPolicy.ingress[].from[].podSelector",
	}
)

// The label selectors a VMCluster spec reaches, by path: see
// vmSingleOpenSelectors. Which list holds one follows its CRD, which describes
// them in some sections and leaves the node open in others.
var vmClusterOpenSelectors = slices.Concat(
	vmClusterUnder(vmClusterPodSections,
		"affinity.podAffinity.preferredDuringSchedulingIgnoredDuringExecution[].podAffinityTerm.labelSelector",
		"affinity.podAffinity.preferredDuringSchedulingIgnoredDuringExecution[].podAffinityTerm.namespaceSelector",
		"affinity.podAffinity.requiredDuringSchedulingIgnoredDuringExecution[].labelSelector",
		"affinity.podAffinity.requiredDuringSchedulingIgnoredDuringExecution[].namespaceSelector",
		"affinity.podAntiAffinity.preferredDuringSchedulingIgnoredDuringExecution[].podAffinityTerm.labelSelector",
		"affinity.podAntiAffinity.preferredDuringSchedulingIgnoredDuringExecution[].podAffinityTerm.namespaceSelector",
		"affinity.podAntiAffinity.requiredDuringSchedulingIgnoredDuringExecution[].labelSelector",
		"affinity.podAntiAffinity.requiredDuringSchedulingIgnoredDuringExecution[].namespaceSelector",
		"serviceScrapeSpec.selector",
		"topologySpreadConstraints[].labelSelector",
		"volumes[].ephemeral.volumeClaimTemplate.spec.selector",
		"volumes[].projected.sources[].clusterTrustBundle.labelSelector",
	),
	vmClusterUnder([]string{"requestsLoadBalancer.spec", "vminsert", "vmselect"}, vmHPASelectors...),
	vmClusterUnder([]string{"requestsLoadBalancer.spec"}, vmNetworkPolicySelectors...),
	[]string{
		// vmselect.claimTemplates is refused whole (validateVMCluster).
		"vmstorage.claimTemplates[].spec.selector",
		"vmstorage.storage.volumeClaimTemplate.spec.selector",
	},
)

var vmClusterCRDSelectors = slices.Concat(
	vmClusterUnder([]string{"vminsert", "vmselect", "vmstorage"}, vmNetworkPolicySelectors...),
	vmClusterUnder([]string{"vmstorage"}, vmHPASelectors...),
	[]string{"vmselect.storage.volumeClaimTemplate.spec.selector"},
)

// vmClusterRequiredText: see vmSingleRequiredText.
var vmClusterRequiredText = labelSelectorRequired(vmClusterCRDSelectors...)
