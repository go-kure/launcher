package components

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"

	"github.com/go-kure/kure/pkg/kubernetes/victoriametrics"
	vmv1alpha1 "github.com/go-kure/kure/pkg/kubernetes/victoriametrics/api/v1alpha1"
	vmv1beta1 "github.com/go-kure/kure/pkg/kubernetes/victoriametrics/api/v1beta1"
	"github.com/go-kure/kure/pkg/stack"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam"
)

// VMDistributedHandler handles OAM vm-distributed components: the kind-named
// projection of an operator.victoriametrics.com/v1alpha1 VMDistributed, the
// object with which the operator runs one database and one agent for each zone
// behind one VMAuth (go-kure/launcher#1820).
//
// Its properties are exactly the top-level fields of VMDistributedSpec, decoded
// and emitted as VMSingleHandler's are (vmsingle.go). The operator builds each
// zone's objects from zoneCommon with the zone's own settings merged over it
// (vm_distributed_merge.go), so the environment policy holds each part as it is
// written (the walk of vm_common.go, which reaches zoneCommon, every zone, the
// remote write and the VMAuth) and, for each zone, what the merge leaves: the
// replica counts, the images and the resources the operator fills where the
// merged spec leaves them unset, as the kinds of the standalone objects are
// held, and the cluster-wide permissions the operator creates for a zone's agent
// or single-node database. A VMAuth the document disables, or builds none for
// (no zones), is held to the explicit-secret rule alone: its pods, resources,
// replicas and images are those of an object the operator never builds
// (distributedAuthBuilt, go-kure/launcher#1904). The label selectors of the open
// settings of a zone's database and agent are read on each zone's built settings
// (validateVMZoneSelectors), since a list a zone writes merges into zoneCommon's
// element by element.
//
// Two narrowings keep that reading exact. The operator writes a zone's name
// unescaped into the JSON text of zoneCommon, so a name with a quote or a brace
// could add a key to any part of that zone, and a %ZONE% in the name of a key
// would make a key that differs for each zone; the checks of keys (reserved
// metadata keys, the component label, credential flag names) read the written
// text and could not see either. A zone name must therefore be a DNS-1123
// subdomain, which the operator needs for the objects it names after the zone,
// and %ZONE% is refused in a key (refuseUnreadableRendering). Rendering then makes
// no key, so the key set the checks read is the key set the operator builds.
//
// The operator runs a config reloader beside a zone's agent where a remote
// write names a Secret, though it forces the agent's ingestOnlyMode
// (factory/vmagent/vmagent.go:735, api/operator/v1beta1/vmagent_types.go:721-742),
// and chooses the reloader's image and default resources (build/defaults.go:659-670,
// called for a VMAgent at :365), which a zone's agent spec has no field to name
// (api/operator/v1alpha1/vmdistributed_types.go:220-286). A policy with a registry
// allowlist or a cpu or memory maximum cannot hold them, so such a document is
// refused under it (refuseVMZoneReloader): a limit of the kind, stated in its
// refusal. The agent's useDefaultResources, which the spec does carry (the inline
// CommonAppsParams, :286), turns the default resources off for the reloader too
// (build/defaults.go:365 and :670 into build/container.go:132-140), and so lifts
// the maximum half of the refusal. All paths are operator v0.76.0.
type VMDistributedHandler struct{}

// CanHandle returns true for the vm-distributed component type.
func (h *VMDistributedHandler) CanHandle(componentType string) bool {
	return componentType == "vm-distributed"
}

// vmDistributedBoundsExtra are the classes of the properties the walk does not
// reach: the checks of each zone's merged spec and of the VMAuth. The refusal of
// the operator's cluster-wide permissions is of the object kind class, which is
// about the kind as a whole, so no property declares it.
var vmDistributedBoundsExtra = map[string][]oam.RefusalClass{
	"zoneCommon": vmDistributedPartClasses,
	"zones":      vmDistributedPartClasses,
	"vmauth":     vmDistributedPartClasses,
}

// vmDistributedPartClasses are the classes of the merged checks.
var vmDistributedPartClasses = []oam.RefusalClass{oam.RefusalReplicaMaximum, oam.RefusalHostNamespace, oam.RefusalRegistry, oam.RefusalResourceMaximum}

// vmDistributedNotes say what the policy does to a property of a distributed kind.
func vmDistributedNotes(auth string) map[string]string {
	return map[string]string{
		"zoneCommon": "The settings every zone starts from: " + auth + " and the settings of each zone merged over them (the merge is of JSON: the zone's settings are written as JSON first, a key absent from it keeps the zoneCommon value, a key it holds replaces the value and an object is merged key by key; a list is then read element by element, so an element keeps the keys it leaves out of the zoneCommon element at the same position and the zoneCommon elements past the end of a non-empty zone list are dropped; an unset or empty field is absent from the zone's JSON when its type has omitempty; %ZONE% becomes the zone's name). Each part is held as written and the merged result of each zone is held to the replica maximum, the registry allowlist and the cpu and memory maxima, an unset value included.",
		"zones":      "Each zone's own settings, merged over zoneCommon. The merged result of each zone is held as zoneCommon is.",
		"vmauth":     "The load balancer in front of the zones. Held as a component section where enabled is not false and there is a zone; otherwise the operator builds none and only the explicit-secret rule reads it.",
	}
}

// PropertySchema declares every field of a VMDistributedSpec by its json name, to
// the full depth.
func (h *VMDistributedHandler) PropertySchema() map[string]oam.PropertySchema {
	return vmDepthSchema("vm-distributed", h.declaredSchema)
}

// declaredSchema is what PropertySchema adds the fields of the API type to.
func (h *VMDistributedHandler) declaredSchema() map[string]oam.PropertySchema {
	return publishNestedRequired("vm-distributed", oam.DeclareBounds(
		vmSchema("VMDistributed", reflect.TypeFor[vmv1alpha1.VMDistributedSpec](), vmDistributedNotes("a VMCluster or VMSingle (backendType), a VMAgent and the remote write")),
		vmBounds(reflect.TypeFor[vmv1alpha1.VMDistributedSpec](), vmDistributedBoundsExtra)))
}

// vmDistributedPrefixed returns the images, each by its path below at.
func vmDistributedPrefixed(at string, images []vmImage) []vmImage {
	for i := range images {
		images[i].field = at + "." + images[i].field
	}
	return images
}

// vmZoneAgentImages are the images of a zone's agent: its spec has no
// componentVersion and no config reloader to name.
func vmZoneAgentImages(a *vmv1alpha1.VMDistributedZoneAgentSpec) []vmImage {
	return vmCommonImages(&a.CommonAppsParams, nil, "", a.License, false)
}

// vmDistributedImages are the images the operator builds, each by its path: the
// VMAuth's, where the operator builds one (distributedAuthBuilt), and, for each
// zone, the database's and the agent's, as buildVMDistributed builds them (a tag
// a zone overrides alone makes an image no written part shows). A document that
// cannot be built lists none: validation refuses it first (validateVMDistributed).
func vmDistributedImages(spec *vmv1alpha1.VMDistributedSpec) []vmImage {
	built, err := buildVMDistributed(spec)
	if err != nil {
		return nil
	}
	var images []vmImage
	if distributedAuthBuilt(spec.VMAuth.Enabled, len(built.zones)) {
		images = vmDistributedPrefixed("vmauth.spec", vmAuthImages(built.auth))
	}
	for i, z := range built.zones {
		at := fmt.Sprintf("zones[%d]", i)
		if z.single != nil {
			images = append(images, vmDistributedPrefixed(at+".vmsingle.spec", vmSingleImages(z.single))...)
		} else {
			images = append(images, vmDistributedPrefixed(at+".vmcluster.spec", vmClusterImages(z.cluster))...)
		}
		images = append(images, vmDistributedPrefixed(at+".vmagent.spec", vmZoneAgentImages(z.agent))...)
	}
	return images
}

// validateVMDistributed refuses a document that cannot be built, what the API
// server would drop in the database spec of a zone, and holds each image the
// operator builds to level.
func validateVMDistributed(spec *vmv1alpha1.VMDistributedSpec, level oam.ImageReferenceLevel) error {
	built, err := buildVMDistributed(spec)
	if err != nil {
		return err
	}
	for i, z := range built.zones {
		if err := validateVMZoneSelectors(z, fmt.Sprintf("zones[%d]", i)); err != nil {
			return err
		}
		if z.cluster != nil {
			if err := validateVMCluster(z.cluster, level); err != nil {
				return errors.Wrapf(err, "zones[%d].vmcluster.spec", i)
			}
		}
	}
	return validateVMImages(vmDistributedImages(spec), level)
}

// enforceVMZoneAgent holds a zone's merged agent spec: the replica count (one
// where unset), the autoscaler, the host network and the resources and images
// the operator fills. The operator makes the agent ingest only and gives it the
// remote writes of the zones, so launcher does not apply the cluster-wide
// permission test of a standalone VMAgent (enforceVMDistributed holds that for
// the whole object).
func enforceVMZoneAgent(spec *vmv1alpha1.VMDistributedZoneAgentSpec, p oam.EnvironmentPolicy) error {
	if err := enforceMaxReplicas(vmReplicaCount(spec.ReplicaCount), p.MaxReplicas()); err != nil {
		return errors.Wrap(err, "replicaCount")
	}
	if err := enforceVMHPA(spec.HPA, p); err != nil {
		return err
	}
	if err := enforceHostNamespaces(PodSpecConfig{PodSpec: corev1.PodSpec{HostNetwork: spec.HostNetwork}}, p); err != nil {
		return err
	}
	if err := refuseVMDefaultResources(vmCommonResources(&spec.CommonAppsParams, nil, false), p); err != nil {
		return err
	}
	if err := enforceVMImages(vmZoneAgentImages(spec), p); err != nil {
		return err
	}
	return enforceVMWalk(spec, p)
}

// distributedAuthBuilt says whether the operator builds the VMAuth of a
// distributed object: it builds one for the zones, so none for a document with no
// zones, and none where vmauth.enabled is false. An unset enabled is enabled.
func distributedAuthBuilt(enabled *bool, zones int) bool {
	return (enabled == nil || *enabled) && zones > 0
}

// enforceDistributedAuth holds the VMAuth of a distributed object, as the
// operator builds it (the built spec, which carries the licence it is given). One
// the operator does not build (distributedAuthBuilt) is held by the walk of the
// written spec for its credentials and nothing more is asked of it.
func enforceDistributedAuth(enabled *bool, auth *vmv1beta1.VMAuthSpec, zones int, p oam.EnvironmentPolicy) error {
	if !distributedAuthBuilt(enabled, zones) {
		return nil
	}
	return errors.Wrap(enforceVMAuth(auth, p), "vmauth.spec")
}

// enforceVMDistributed holds a VMDistributed to the policy: every part as it is
// written, at the place it is written (the walk), and everything else as the
// operator builds it (buildVMDistributed): the cluster-wide permission rule, the
// VMAuth, and for each zone its database, its agent and its remote write.
func enforceVMDistributed(spec *vmv1alpha1.VMDistributedSpec, p oam.EnvironmentPolicy) error {
	built, err := buildVMDistributed(spec)
	if err != nil {
		return err
	}
	if err := refuseVMClusterRBAC(built.clusterRBAC.CreatesClusterRBAC(), p); err != nil {
		return err
	}
	written := spec
	if len(built.zones) == 0 {
		// No VMAuth is built, so its written spec is held for credentials alone.
		off := false
		written = spec.DeepCopy()
		written.VMAuth.Enabled = &off
	}
	if err := enforceVMWalk(written, p); err != nil {
		return err
	}
	if err := enforceDistributedAuth(spec.VMAuth.Enabled, built.auth, len(built.zones), p); err != nil {
		return err
	}
	// The remote write of each zone, merged, is given to the agent of every zone.
	var agent vmv1beta1.VMAgentSpec
	for j, z := range built.zones {
		if err := enforceVMWalk(z.remote, p); err != nil {
			return errors.Wrapf(err, "zones[%d].remoteWrite", j)
		}
		agent.RemoteWrite = append(agent.RemoteWrite, vmv1beta1.VMAgentRemoteWriteSpec{
			BasicAuth: z.remote.BasicAuth, BearerTokenSecret: z.remote.BearerTokenSecret, OAuth2: z.remote.OAuth2, TLSConfig: z.remote.TLSConfig,
		})
	}
	reloaderStarts := agent.HasRemoteWriteSecrets()
	for i, z := range built.zones {
		if err := enforceVMZone(z, fmt.Sprintf("zones[%d]", i), reloaderStarts, p); err != nil {
			return err
		}
	}
	return nil
}

// refuseVMZoneReloader refuses, where a zone's agent runs a config reloader, a
// policy whose registry allowlist or cpu or memory maximum cannot hold it. The
// operator forces ingestOnlyMode on a zone's agent, and starts the reloader
// beside it all the same where a remote write names a Secret (operator v0.76.0
// factory/vmagent/vmagent.go:735, api/operator/v1beta1/vmagent_types.go:721-742).
// It chooses the reloader's image and its default resources, and a zone's agent
// spec has no field to name either: this is a limit of the kind, not a field the
// author can set.
func refuseVMZoneReloader(useDefaultResources *bool, p oam.EnvironmentPolicy) error {
	if allowed := p.AllowedRegistries(); len(allowed) > 0 {
		return oam.NewPolicyRefusal(oam.RefusalRegistry, fmt.Sprintf("a remote write names a Secret, so the VictoriaMetrics operator runs a config reloader beside each zone's agent and chooses its image, which the allowed registries %v cannot hold, and a zone's agent spec has no field to name it; remove the Secret references from remoteWrite, or lift the registry allowlist", allowed))
	}
	if useDefaultResources != nil && !*useDefaultResources {
		return nil
	}
	for _, dim := range []struct{ name, max string }{{"cpu", p.MaxCPU()}, {"memory", p.MaxMemory()}} {
		if dim.max != "" {
			return oam.NewPolicyRefusal(oam.RefusalResourceMaximum, fmt.Sprintf("a remote write names a Secret, so the VictoriaMetrics operator runs a config reloader beside each zone's agent and sets its own default %s request and limit, which the %s maximum %q cannot hold, and a zone's agent spec has no field to name them; remove the Secret references from remoteWrite, set useDefaultResources to false on the agent, or lift the maximum", dim.name, dim.name, dim.max))
		}
	}
	return nil
}

// enforceVMZone holds what the operator builds for one zone, named at: its
// database (a VMSingle under backendType VMSingle, else a VMCluster) and its agent.
func enforceVMZone(z vmZoneBuilt, at string, reloaderStarts bool, p oam.EnvironmentPolicy) error {
	if z.single != nil {
		if err := enforceVMSingle(z.single, p); err != nil {
			return errors.Wrap(err, at+".vmsingle.spec")
		}
	} else if err := enforceVMCluster(z.cluster, p); err != nil {
		return errors.Wrap(err, at+".vmcluster.spec")
	}
	if err := enforceVMZoneAgent(z.agent, p); err != nil {
		return errors.Wrap(err, at+".vmagent.spec")
	}
	if reloaderStarts {
		return errors.Wrap(refuseVMZoneReloader(z.agent.UseDefaultResources, p), at+".vmagent.spec")
	}
	return nil
}

// vmDistributedUnder returns each of paths below each of the places a part of a
// distributed object is written: zoneCommon and every zone.
func vmDistributedUnder(part string, paths []string) []string {
	var out []string
	for _, at := range []string{"zoneCommon", "zones[]"} {
		for _, path := range paths {
			out = append(out, at+"."+part+"."+path)
		}
	}
	slices.Sort(out)
	return out
}

// vmDistributedAuthSelectors are the label selectors the VMAuth spec reaches.
func vmDistributedAuthSelectors(paths []string) []string {
	out := make([]string, len(paths))
	for i, path := range paths {
		out[i] = "vmauth.spec." + path
	}
	return out
}

// The label selectors a VMDistributed spec reaches, by path: see
// vmSingleOpenSelectors. The CRD leaves the database specs of zoneCommon and of
// every zone, and the remote write, open whole, so every selector of the cluster
// and the single-node kinds is in the hand list, below the place it is written;
// it describes the VMAuth spec and the zone agent spec, where it describes them.
var vmDistributedOpenSelectors = slices.Concat(
	vmDistributedAuthSelectors(vmAuthOpenSelectors),
	vmDistributedUnder("vmcluster.spec", vmDistributedClusterSelectors),
	vmDistributedUnder("vmsingle.spec", vmDistributedSingleSelectors),
	vmDistributedUnder("vmagent.spec", vmDistributedAgentSelectors),
)

// The selectors of each part of a zone, by path below the part's spec. The part
// is merged for each zone (a list a zone writes merges into zoneCommon's element
// by element, and the operator builds nothing from a part of the backend not in
// use), so they are
// read on the built zones (validateVMZoneSelectors) and not on the written tree,
// which only the VMAuth's selectors still are.
var (
	vmDistributedClusterSelectors = slices.Concat(vmClusterOpenSelectors, vmClusterCRDSelectors)
	vmDistributedSingleSelectors  = slices.Concat(vmSingleOpenSelectors, vmSingleCRDSelectors)
	vmDistributedAgentSelectors   = slices.DeleteFunc(slices.Clone(vmAgentOpenSelectors), vmZoneAgentLacks)

	vmDistributedClusterRequired = labelSelectorRequired(vmDistributedClusterSelectors...)
	vmDistributedSingleRequired  = labelSelectorRequired(vmDistributedSingleSelectors...)
	vmDistributedAgentRequired   = labelSelectorRequired(vmDistributedAgentSelectors...)
)

// validateVMZoneSelectors refuses, in what the operator builds for the zone named
// at, a label selector expression of the database or the agent that has no key or
// no operator. The CRD leaves those settings open, so the API server asks nothing
// of them, and the Go type writes both fields whether or not they were authored
// (labelSelectorRequired); read on the written zoneCommon the requirement refused
// an expression every zone replaces.
func validateVMZoneSelectors(z vmZoneBuilt, at string) error {
	if z.single != nil {
		if err := refuseUnsetSelectorFields(z.single, vmDistributedSingleRequired); err != nil {
			return errors.Wrap(err, at+".vmsingle.spec")
		}
	} else if err := refuseUnsetSelectorFields(z.cluster, vmDistributedClusterRequired); err != nil {
		return errors.Wrap(err, at+".vmcluster.spec")
	}
	return errors.Wrap(refuseUnsetSelectorFields(z.agent, vmDistributedAgentRequired), at+".vmagent.spec")
}

// refuseUnsetSelectorFields refuses the required fields of the selectors that the
// built part leaves empty. A built part is a Go value that writes an empty string
// for a key or an operator nobody wrote, so an empty one reads as unauthored.
func refuseUnsetSelectorFields(part any, required map[string]string) error {
	raw, err := json.Marshal(part)
	if err != nil {
		return errors.Wrap(err, "the built settings")
	}
	var tree map[string]any
	if err := json.Unmarshal(raw, &tree); err != nil {
		return errors.Wrap(err, "the built settings")
	}
	dropEmptyExpressionFields(tree)
	return refuseUnauthoredRequired(tree, required)
}

// dropEmptyExpressionFields removes an empty key or operator from every element
// of every matchExpressions list under node.
func dropEmptyExpressionFields(node any) {
	switch n := node.(type) {
	case map[string]any:
		if list, ok := n["matchExpressions"].([]any); ok {
			for _, item := range list {
				if expr, ok := item.(map[string]any); ok {
					for _, field := range []string{"key", "operator"} {
						if expr[field] == "" {
							delete(expr, field)
						}
					}
				}
			}
		}
		for _, value := range n {
			dropEmptyExpressionFields(value)
		}
	case []any:
		for _, item := range n {
			dropEmptyExpressionFields(item)
		}
	}
}

// vmZoneAgentLacks says a selector of a VMAgent has no field in a zone's agent
// spec, which carries no service scrape spec and no network policy.
func vmZoneAgentLacks(path string) bool {
	return strings.HasPrefix(path, "serviceScrapeSpec.") || strings.HasPrefix(path, "networkPolicy.")
}

// vmDistributedCRDSelectors are the label selectors the VMDistributed CRD describes.
var vmDistributedCRDSelectors = slices.Concat(
	vmDistributedAuthSelectors(vmAuthCRDSelectors),
	vmDistributedUnder("vmagent.spec", []string{
		"claimTemplates[].spec.selector",
		"hpa.metrics[].external.metric.selector",
		"hpa.metrics[].object.metric.selector",
		"hpa.metrics[].pods.metric.selector",
		"statefulStorage.volumeClaimTemplate.spec.selector",
	}),
)

// vmDistributedRequiredText: see vmSingleRequiredText.
var vmDistributedRequiredText = labelSelectorRequired(vmDistributedCRDSelectors...)

// vmDistributedDefaultedZeros: the `hpa` sections (a cluster's, the agent's, the
// VMAuth's), whose empty lists the API server defaults: see vmClusterDefaultedZeros.
var vmDistributedDefaultedZeros = vmDistributedZeros(vmClusterDefaultedZeros, "vmcluster", vmAgentDefaultedZeros.fields, "vmagent")

// vmDistributedZeros re-roots the defaulted zeros of the standalone kinds below
// the places a distributed object writes them: the cluster's under the cluster
// part, the `hpa` ones of the VMAuth below its spec, and agentFields (none for a
// zone agent that has no `hpa`) under the agent part.
func vmDistributedZeros(cluster defaultedZeroFields, clusterPart string, agentFields map[string]string, agentPart string) defaultedZeroFields {
	fields := map[string]string{}
	for path, reason := range vmAgentDefaultedZeros.fields {
		fields["vmauth.spec."+path] = reason
	}
	for _, at := range []string{"zoneCommon", "zones[]"} {
		for path, reason := range cluster.fields {
			fields[at+"."+clusterPart+".spec."+path] = reason
		}
		for path, reason := range agentFields {
			fields[at+"."+agentPart+".spec."+path] = reason
		}
	}
	return defaultedZeroFields{api: cluster.api, defaulter: cluster.defaulter, fields: fields}
}

// vmDistributedKindValue is the vm-distributed kind: see policyHeldKind.
var vmDistributedKindValue = &policyHeldKind[vmv1alpha1.VMDistributedSpec]{
	policyFreeKind: policyFreeKind[vmv1alpha1.VMDistributedSpec]{
		upstream:          "operator.victoriametrics.com/v1alpha1 VMDistributedSpec",
		defaultedZeros:    vmDistributedDefaultedZeros,
		required:          labelSelectorRequired(vmDistributedAuthSelectors(vmAuthOpenSelectors)...),
		generatedRequired: generatedKindRequired("vm-distributed"),
		validateAt:        validateVMDistributed,
		validate: func(spec *vmv1alpha1.VMDistributedSpec) error {
			return validateVMDistributed(spec, oam.ImageLevelTagged)
		},
		images: func(spec *vmv1alpha1.VMDistributedSpec) []oam.ImageReference {
			return vmImageReferences(vmDistributedImages(spec))
		},
		build: func(name, namespace string, spec *vmv1alpha1.VMDistributedSpec) client.Object {
			obj := victoriametrics.CreateVMDistributed(name, namespace)
			obj.Spec = *spec.DeepCopySpec()
			return obj
		},
	},
	enforce: enforceVMDistributed,
}

// ToApplicationConfig decodes an OAM vm-distributed component into its config.
func (h *VMDistributedHandler) ToApplicationConfig(component *oam.Component, _ string) (stack.ApplicationConfig, error) {
	return vmDistributedKindValue.config(component)
}

// ContractMetadata declares the vm-distributed kind's contract.
func (h *VMDistributedHandler) ContractMetadata() oam.ContractMetadata {
	return contract("vm-distributed")
}

// ComponentObject declares the vm-distributed kind's VMDistributed.
func (h *VMDistributedHandler) ComponentObject() (schema.GroupKind, oam.ObjectScope) {
	return schema.GroupKind{Group: vmGroupName, Kind: "VMDistributed"}, oam.ObjectScopeNamespaced
}
