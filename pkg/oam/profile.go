package oam

import (
	"fmt"

	"go.yaml.in/yaml/v3"

	"github.com/go-kure/launcher/pkg/errors"
)

// ClusterProfile states what a cluster is and offers, for the launcher runtime.
// It is a YAML document with apiVersion launcher.gokure.dev/v1alpha1, kind ClusterProfile.
//
// Fields present in the downstream runtime's ClusterProfile that are intentionally absent here:
// spec.gitops (FluxCD delivery concern), spec.catalog, spec.componentCatalog,
// spec.componentVariants (downstream-specific). See docs/oam/design-cluster-profile.md §2.
type ClusterProfile struct {
	APIVersion string                 `yaml:"apiVersion" json:"apiVersion"`
	Kind       string                 `yaml:"kind"       json:"kind"`
	Metadata   ClusterProfileMetadata `yaml:"metadata"   json:"metadata"`
	Spec       ClusterProfileSpec     `yaml:"spec"       json:"spec"`
}

// ClusterProfileMetadata holds the identifying metadata for a ClusterProfile.
// Only name is defined; namespace, labels, and annotations are not part of the schema.
type ClusterProfileMetadata struct {
	Name string `yaml:"name" json:"name"`
}

// ClusterProfileSpec holds what a cluster states about itself.
type ClusterProfileSpec struct {
	// KubernetesVersion is the Kubernetes release the cluster runs, as "1.35",
	// "v1.35" or "v1.35.2" (the form `helm template --kube-version` takes). When set,
	// a build refuses an authored field whose feature gate is off by default at that
	// release (PropertySchema.Gate), reading major.minor, and renders every chart it
	// renders itself for that release, patch level included where written
	// (TransformContext.TargetVersion and TargetPatch). Absent means unknown: nothing
	// is checked, and a chart renders for the release Helm assumes. See
	// docs/oam/design-cluster-profile.md.
	KubernetesVersion string `yaml:"kubernetesVersion,omitempty" json:"kubernetesVersion,omitempty"`
	// FeatureGates sets Kubernetes feature gates by hand, gate name to on or off, for a
	// cluster that runs a gate against the default its release implies (a managed
	// distribution that enables a beta gate early, or switches one off). A gate named
	// here is on or off as stated when a build checks the gated fields; every other
	// gate follows kubernetesVersion (go-kure/launcher#1231). A name launcher's
	// lifecycle table does not know is refused, and so is a map with no
	// kubernetesVersion: ParseClusterProfile reports both.
	FeatureGates map[string]bool `yaml:"featureGates,omitempty" json:"featureGates,omitempty"`
	// APIs lists the APIs a controller on the cluster acts on, each as group,
	// group/version or group/version/Kind. A class's type counts as served
	// without a line here; see ServesAPI.
	APIs []string `yaml:"apis,omitempty" json:"apis,omitempty"`
	// Classes lists the instances a package can be built against.
	Classes []ClusterClass `yaml:"classes,omitempty" json:"classes,omitempty"`
	// Metrics is where the metrics collector connects from.
	Metrics *ClusterMetrics `yaml:"metrics,omitempty" json:"metrics,omitempty"`
	// NetworkPolicies is "unenforced" on a cluster that stores NetworkPolicies
	// and enforces none, and empty otherwise.
	NetworkPolicies string `yaml:"networkPolicies,omitempty" json:"networkPolicies,omitempty"`
	// Facts are the cluster's facts.
	Facts *ClusterFacts `yaml:"facts,omitempty" json:"facts,omitempty"`
	// Policy is what the cluster allows that a build refuses otherwise. A
	// transform does not read it: it takes its policy from TransformContext.
	// kurel's build does (docs/kurel/design.md §5.6).
	Policy *ProfilePolicy `yaml:"policy,omitempty" json:"policy,omitempty"`
}

// ProfilePolicy is spec.policy of a Cluster Profile. Each field is named after
// the EnvironmentPolicy method it answers, and is false when not written.
type ProfilePolicy struct {
	AllowHostNetwork     bool `yaml:"allowHostNetwork,omitempty" json:"allowHostNetwork,omitempty"`
	AllowPrivileged      bool `yaml:"allowPrivileged,omitempty" json:"allowPrivileged,omitempty"`
	AllowHostPID         bool `yaml:"allowHostPID,omitempty" json:"allowHostPID,omitempty"`
	AllowHostIPC         bool `yaml:"allowHostIPC,omitempty" json:"allowHostIPC,omitempty"`
	AllowHostPathVolumes bool `yaml:"allowHostPathVolumes,omitempty" json:"allowHostPathVolumes,omitempty"`
}

// TargetVersion returns the parsed spec.kubernetesVersion, and false when the
// profile states none. A profile that came through ParseClusterProfile holds a
// value that parses; one built by hand may not, and reports false.
func (s ClusterProfileSpec) TargetVersion() (KubernetesVersion, bool) {
	if s.KubernetesVersion == "" {
		return KubernetesVersion{}, false
	}
	v, err := ParseKubernetesVersion(s.KubernetesVersion)
	return v, err == nil
}

// TargetPatch returns the patch level spec.kubernetesVersion writes, and false
// when it writes none or TargetVersion reports no version.
func (s ClusterProfileSpec) TargetPatch() (int, bool) {
	if _, ok := s.TargetVersion(); !ok {
		return 0, false
	}
	return patchLevel(s.KubernetesVersion)
}

// refuseCapabilities refuses spec.capabilities, written with any value, an empty
// map and a null included. The strict decode would refuse it as an unknown field,
// which names nothing to write instead. A document that does not parse is left to
// that decode.
func refuseCapabilities(data []byte) error {
	var written struct {
		Spec struct {
			Capabilities yaml.Node `yaml:"capabilities"`
		} `yaml:"spec"`
	}
	// a node decode builds no map, so it reads what the decode below cannot merge; the strict
	// decode reports either refusal
	var doc yaml.Node
	readable := yaml.Unmarshal(data, &doc) == nil && refuseUnhashableKeys(&doc, map[*yaml.Node]bool{}) == nil
	if !readable {
		return nil
	}
	if err := yaml.Unmarshal(data, &written); err != nil || written.Spec.Capabilities.Kind == 0 {
		return nil //nolint:nilerr // the strict decode reports what does not parse
	}
	return profileValidationError("spec.capabilities", fmt.Sprintf(
		"spec.capabilities (line %d): a Cluster Profile states no capabilities; state the cluster's instances under spec.classes, and what it serves under spec.apis and spec.facts",
		written.Spec.Capabilities.Line))
}

// ParseClusterProfile parses a ClusterProfile YAML document in strict mode.
// Unknown fields are rejected so that stale downstream fields (spec.gitops, etc.),
// metadata fields outside the launcher schema, and typos in the profile
// structure all fail the build with a clear error.
func ParseClusterProfile(data []byte) (*ClusterProfile, error) {
	if err := refuseCapabilities(data); err != nil {
		return nil, err
	}
	var profile ClusterProfile
	if err := decodeOne(data, &profile); err != nil {
		return nil, errors.Wrap(err, "parsing ClusterProfile")
	}
	if err := validateClusterProfile(&profile); err != nil {
		return nil, err
	}
	if err := refuseNulls(data); err != nil {
		return nil, err
	}
	if err := refuseEmptySettings(data); err != nil {
		return nil, err
	}
	return &profile, nil
}
