package components

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	vmv1 "github.com/go-kure/kure/pkg/kubernetes/victoriametrics/api/v1"
	vmv1alpha1 "github.com/go-kure/kure/pkg/kubernetes/victoriametrics/api/v1alpha1"
	vmv1beta1 "github.com/go-kure/kure/pkg/kubernetes/victoriametrics/api/v1beta1"
	"k8s.io/apimachinery/pkg/util/validation"

	"github.com/go-kure/launcher/pkg/errors"
)

// vmZoneBuilt is what the operator builds for one zone of a VMDistributed: the
// settings of its database, its agent and the remote write it gives every agent.
// Exactly one of cluster and single is set, as the backend says.
type vmZoneBuilt struct {
	cluster *vmv1beta1.VMClusterSpec
	single  *vmv1beta1.VMSingleSpec
	agent   *vmv1alpha1.VMDistributedZoneAgentSpec
	remote  *vmv1alpha1.VMDistributedZoneRemoteWriteSpec
}

// vmDistributedBuilt is what the operator builds from a VMDistributed.
type vmDistributedBuilt struct {
	// auth is the VMAuth's spec, with the licence the operator gives it.
	auth  *vmv1beta1.VMAuthSpec
	zones []vmZoneBuilt
	// clusterRBAC is a spec of the built zones alone, which
	// VMDistributedSpec.CreatesClusterRBAC reads in place of the written one.
	clusterRBAC *vmv1alpha1.VMDistributedSpec
}

// buildVMDistributed builds what the operator builds from spec, in the order the
// operator (v0.76.0) builds it, so that the policy reads the objects that come to
// exist and never the document that describes them. Every check of the pods, the
// credentials and the cluster-wide permissions of a VMDistributed reads this
// function's output; only the walk of the written spec, which reads each part
// where the author wrote it, reads the document.
//
//  1. The licence the document gives at the top is copied into the VMAuth, the
//     agent and the database of zoneCommon that name none
//     (internal/controller/operator/build/defaults.go:92-114, addVMDistributedDefaults).
//     An unset backendType is VMCluster (:83-85, and zone.go:112).
//  2. For each zone the database, the agent and the remote write are each built by
//     rendering %ZONE% into the JSON text of zoneCommon's part and merging the
//     zone's own over it (vmdistributed/zone.go:151, :222, :270 and :167 through
//     internal/podutil/util.go:256-268 MergeSpecs, which calls
//     k8stools/placeholders.go:12-37 RenderPlaceholders and
//     build/build.go:328-344 and :348-387 MergeDeep, whose last step decodes the
//     merged JSON into the struct the text was rendered into, so that a list
//     element the zone replaces keeps the keys it leaves out).
//  3. A VMCluster of a read-only or maintenance zone gets zero insert replicas
//     (vmdistributed/zone.go:229-232).
//
// The VMAuth is built for the zones, inside the loop over them
// (vmdistributed/vmdistributed.go, upgrade), so a VMDistributed with no zones
// builds none. auth is the spec the operator would build it from whether or not
// it builds one, so a caller reads it only where distributedAuthBuilt says the
// operator builds the VMAuth.
func buildVMDistributed(spec *vmv1alpha1.VMDistributedSpec) (*vmDistributedBuilt, error) {
	zones := make([]string, len(spec.Zones))
	for i := range spec.Zones {
		zones[i] = spec.Zones[i].Name
	}
	if err := refuseUnreadableRendering(zones, &spec.ZoneCommon); err != nil {
		return nil, err
	}
	d := spec.DeepCopy()
	vmInheritLicense(d)
	zc := &d.ZoneCommon
	single := d.BackendType == vmv1alpha1.VMDistributedBackendTypeVMSingle
	out := &vmDistributedBuilt{auth: &d.VMAuth.Spec, clusterRBAC: &vmv1alpha1.VMDistributedSpec{BackendType: d.BackendType}}
	for i := range d.Zones {
		z := &d.Zones[i]
		at := fmt.Sprintf("zones[%d]", i)
		var built vmZoneBuilt
		rendered := vmv1alpha1.VMDistributedZone{Name: z.Name}
		if single {
			var common, own *vmv1beta1.VMSingleSpec
			if zc.VMSingle != nil {
				common = zc.VMSingle.Spec
			}
			if z.VMSingle != nil {
				own = z.VMSingle.Spec
			}
			merged, err := vmDistributedMerge(common, own, z.Name)
			if err != nil {
				return nil, errors.Wrap(err, at+".vmsingle.spec")
			}
			built.single = merged
			rendered.VMSingle = &vmv1alpha1.VMDistributedZoneSingle{Spec: merged}
		} else {
			merged, err := vmDistributedMerge(&zc.VMCluster.Spec, &z.VMCluster.Spec, z.Name)
			if err != nil {
				return nil, errors.Wrap(err, at+".vmcluster.spec")
			}
			if (z.TrafficMode == vmv1alpha1.VMDistributedTrafficModeReadOnly || z.TrafficMode == vmv1alpha1.VMDistributedTrafficModeMaintenance) && merged.VMInsert != nil {
				merged.VMInsert.ReplicaCount = new(int32)
			}
			built.cluster = merged
		}
		agent, err := vmDistributedMerge(&zc.VMAgent.Spec, &z.VMAgent.Spec, z.Name)
		if err != nil {
			return nil, errors.Wrap(err, at+".vmagent.spec")
		}
		remote, err := vmDistributedMerge(&zc.RemoteWrite, &z.RemoteWrite, z.Name)
		if err != nil {
			return nil, errors.Wrap(err, at+".remoteWrite")
		}
		built.agent, built.remote = agent, remote
		rendered.VMAgent.Spec, rendered.RemoteWrite = *agent, *remote
		out.zones = append(out.zones, built)
		out.clusterRBAC.Zones = append(out.clusterRBAC.Zones, rendered)
	}
	return out, nil
}

// refuseUnreadableRendering refuses a document whose rendering of %ZONE% could
// make something the written text does not show: the operator writes the zone's
// name unescaped into the JSON text of zoneCommon (k8stools/placeholders.go:27),
// so a name that holds a quote, a brace or a comma can close a string, open an
// object and add a key to any part of a zone's settings, and a %ZONE% in the name
// of a key makes a key that differs for each zone. The checks of keys (the
// reserved metadata keys, the component label, the names of flags and of query
// arguments that name a credential) read the written text, so they could not see
// either. With a zone name that is a DNS-1123 subdomain, which the operator needs
// for the objects it names after the zone, and no %ZONE% in a key, the keys the
// operator builds are the keys the document writes, and a %ZONE% in a value can
// change that value alone. The refusal quotes neither a name nor a key.
func refuseUnreadableRendering(zones []string, common any) error {
	for i, name := range zones {
		// An empty name renders nothing, and the API refuses it as required
		// (zones[].name), with its own words.
		if name != "" && len(validation.IsDNS1123Subdomain(name)) > 0 {
			return errors.Errorf("zones[%d].name: not a DNS-1123 subdomain (lower case letters, digits, \"-\" and \".\", beginning and ending with a letter or a digit, at most 253 characters): the operator writes it unescaped into the JSON text of zoneCommon and names the zone's objects after it", i)
		}
	}
	raw, err := json.Marshal(common)
	if err != nil {
		return errors.Wrap(err, "zoneCommon")
	}
	var node any
	if err := json.Unmarshal(raw, &node); err != nil {
		return errors.Wrap(err, "zoneCommon")
	}
	if vmKeyHoldsZone(node) {
		return errors.Errorf("zoneCommon: %s is in the name of a key, which the operator would build differently for each zone, and the checks of keys cannot read; write it in a value", vmv1alpha1.ZonePlaceholder)
	}
	return nil
}

// vmKeyHoldsZone reports whether a key of any object in node holds %ZONE%.
func vmKeyHoldsZone(node any) bool {
	switch n := node.(type) {
	case map[string]any:
		for key, value := range n {
			if strings.Contains(key, vmv1alpha1.ZonePlaceholder) || vmKeyHoldsZone(value) {
				return true
			}
		}
	case []any:
		return slices.ContainsFunc(n, vmKeyHoldsZone)
	}
	return false
}

// vmInheritLicense copies the licence of d into the parts of zoneCommon that name
// none, as the operator does (build/defaults.go:92-114).
func vmInheritLicense(d *vmv1alpha1.VMDistributedSpec) {
	if !d.License.IsProvided() {
		return
	}
	zc := &d.ZoneCommon
	if !d.VMAuth.Spec.License.IsProvided() {
		d.VMAuth.Spec.License = d.License.DeepCopy()
	}
	if !zc.VMAgent.Spec.License.IsProvided() {
		zc.VMAgent.Spec.License = d.License.DeepCopy()
	}
	if d.BackendType != vmv1alpha1.VMDistributedBackendTypeVMSingle {
		if !zc.VMCluster.Spec.License.IsProvided() {
			zc.VMCluster.Spec.License = d.License.DeepCopy()
		}
		return
	}
	if zc.VMSingle == nil {
		zc.VMSingle = &vmv1alpha1.VMDistributedZoneSingle{}
	}
	if zc.VMSingle.Spec == nil {
		zc.VMSingle.Spec = &vmv1beta1.VMSingleSpec{}
	}
	if !zc.VMSingle.Spec.License.IsProvided() {
		zc.VMSingle.Spec.License = d.License.DeepCopy()
	}
}

// vlZoneBuilt is what the operator builds for one zone of a VLDistributed.
type vlZoneBuilt struct {
	cluster *vmv1.VLClusterSpec
	single  *vmv1.VLSingleSpec
	agent   *vmv1alpha1.VLDistributedZoneAgentSpec
	remote  *vmv1alpha1.VLDistributedZoneRemoteWriteSpec
}

// vlDistributedBuilt is what the operator builds from a VLDistributed.
type vlDistributedBuilt struct {
	auth  *vmv1beta1.VMAuthSpec
	zones []vlZoneBuilt
}

// buildVLDistributed is buildVMDistributed for a VLDistributed, in the same order
// (build/defaults.go:142-164 for the licence and :133-135 for the backend;
// vldistributed/zone.go for the zones, :218 for the database and :225-228 for the
// insert replicas of a read-only or maintenance zone). A VLDistributed creates no
// ClusterRole, so it builds no spec for that rule.
func buildVLDistributed(spec *vmv1alpha1.VLDistributedSpec) (*vlDistributedBuilt, error) {
	zones := make([]string, len(spec.Zones))
	for i := range spec.Zones {
		zones[i] = spec.Zones[i].Name
	}
	if err := refuseUnreadableRendering(zones, &spec.ZoneCommon); err != nil {
		return nil, err
	}
	d := spec.DeepCopy()
	vlInheritLicense(d)
	zc := &d.ZoneCommon
	single := d.BackendType == vmv1alpha1.VLDistributedBackendTypeVLSingle
	out := &vlDistributedBuilt{auth: &d.VMAuth.Spec}
	for i := range d.Zones {
		z := &d.Zones[i]
		at := fmt.Sprintf("zones[%d]", i)
		var built vlZoneBuilt
		if single {
			var common, own *vmv1.VLSingleSpec
			if zc.VLSingle != nil {
				common = zc.VLSingle.Spec
			}
			if z.VLSingle != nil {
				own = z.VLSingle.Spec
			}
			merged, err := vmDistributedMerge(common, own, z.Name)
			if err != nil {
				return nil, errors.Wrap(err, at+".vlsingle.spec")
			}
			built.single = merged
		} else {
			merged, err := vmDistributedMerge(&zc.VLCluster.Spec, &z.VLCluster.Spec, z.Name)
			if err != nil {
				return nil, errors.Wrap(err, at+".vlcluster.spec")
			}
			if (z.TrafficMode == vmv1alpha1.VLDistributedTrafficModeReadOnly || z.TrafficMode == vmv1alpha1.VLDistributedTrafficModeMaintenance) && merged.VLInsert != nil {
				merged.VLInsert.ReplicaCount = new(int32)
			}
			built.cluster = merged
		}
		agent, err := vmDistributedMerge(&zc.VLAgent.Spec, &z.VLAgent.Spec, z.Name)
		if err != nil {
			return nil, errors.Wrap(err, at+".vlagent.spec")
		}
		remote, err := vmDistributedMerge(&zc.RemoteWrite, &z.RemoteWrite, z.Name)
		if err != nil {
			return nil, errors.Wrap(err, at+".remoteWrite")
		}
		built.agent, built.remote = agent, remote
		out.zones = append(out.zones, built)
	}
	return out, nil
}

// vlInheritLicense is vmInheritLicense for a VLDistributed (build/defaults.go:142-164).
func vlInheritLicense(d *vmv1alpha1.VLDistributedSpec) {
	if !d.License.IsProvided() {
		return
	}
	zc := &d.ZoneCommon
	if !d.VMAuth.Spec.License.IsProvided() {
		d.VMAuth.Spec.License = d.License.DeepCopy()
	}
	if !zc.VLAgent.Spec.License.IsProvided() {
		zc.VLAgent.Spec.License = d.License.DeepCopy()
	}
	if d.BackendType != vmv1alpha1.VLDistributedBackendTypeVLSingle {
		if !zc.VLCluster.Spec.License.IsProvided() {
			zc.VLCluster.Spec.License = d.License.DeepCopy()
		}
		return
	}
	if zc.VLSingle == nil {
		zc.VLSingle = &vmv1alpha1.VLDistributedZoneSingle{}
	}
	if zc.VLSingle.Spec == nil {
		zc.VLSingle.Spec = &vmv1.VLSingleSpec{}
	}
	if !zc.VLSingle.Spec.License.IsProvided() {
		zc.VLSingle.Spec.License = d.License.DeepCopy()
	}
}
