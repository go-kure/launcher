package components

import (
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
)

// Tests of go-kure/launcher#1904: vm-distributed and vl-distributed read what the
// operator builds, not what the document writes, for the images of a VMAuth the
// operator does not build and for the label selectors of the settings that a
// zone's merge replaces.

// vlDistClean is a vl-distributed document that passes vmDistStrict: the
// counterpart of vmDistClean.
func vlDistClean() map[string]any {
	auth := vmDistSection("vmauth")
	auth["configReloaderImage"] = "registry.example/config-reloader:v1.0.0"
	auth["configReloaderResources"] = map[string]any{"limits": map[string]any{"cpu": "100m", "memory": "64Mi"}}
	return map[string]any{
		"vmauth": map[string]any{"spec": auth},
		"zoneCommon": map[string]any{
			"vlcluster": map[string]any{"spec": map[string]any{
				"vlstorage": vmDistSection("vlstorage"),
				"vlselect":  vmDistSection("vlselect"),
				"vlinsert":  vmDistSection("vlinsert"),
			}},
			"vlagent": map[string]any{"spec": vmDistSection("vlagent")},
		},
		"zones": []any{map[string]any{"name": "east"}, map[string]any{"name": "west"}},
	}
}

// vmDistKind is one distributed kind under test: the document it starts from and
// the paths, below a place (zoneCommon or zones[n]), of a database section and of
// the agent.
type vmDistKind struct {
	name    string
	handler oam.ComponentHandler
	clean   func() map[string]any
	// part names the database part (vmcluster) and agent the agent part.
	part, agent string
	// section is the database section a pod selector is written in, below the
	// part's spec.
	section string
}

var vmDistKinds = []vmDistKind{
	{name: "vm-distributed", handler: &VMDistributedHandler{}, clean: vmDistClean, part: "vmcluster", agent: "vmagent", section: "vmstorage"},
	{name: "vl-distributed", handler: &VLDistributedHandler{}, clean: vlDistClean, part: "vlcluster", agent: "vlagent", section: "vlstorage"},
}

// err builds a component of doc of the kind and holds it to the strict policy,
// and returns the first refusal of either step.
func (k vmDistKind) err(t *testing.T, doc map[string]any) error {
	t.Helper()
	cfg, err := k.handler.ToApplicationConfig(&oam.Component{Name: "web", Type: k.name, Properties: doc}, "default")
	if err != nil {
		return err
	}
	return cfg.(interface {
		ApplyPolicy(oam.EnvironmentPolicy) error
	}).ApplyPolicy(vmDistStrict())
}

// antiAffinity is a pod anti-affinity whose one term selects by expr.
func vmDistAntiAffinity(expr map[string]any) map[string]any {
	return map[string]any{"podAntiAffinity": map[string]any{"requiredDuringSchedulingIgnoredDuringExecution": []any{
		map[string]any{"topologyKey": "kubernetes.io/hostname", "labelSelector": map[string]any{"matchExpressions": []any{expr}}},
	}}}
}

var (
	// vmDistWhole is an expression with its key and operator.
	vmDistWhole = map[string]any{"key": "tier", "operator": "Exists"}
	// vmDistNoOperator and vmDistNoKey leave one of the two out.
	vmDistNoOperator = map[string]any{"key": "tier"}
	vmDistNoKey      = map[string]any{"operator": "Exists"}
)

// TestDistributed_NotBuiltVMAuthHoldsNoImages: the operator builds a VMAuth for the
// zones only, and none where vmauth.enabled is false or the document has no zones,
// so such a VMAuth's images are held to nothing, as its pods are. One that is
// built, an unset enabled included, is held to the image level.
func TestDistributed_NotBuiltVMAuthHoldsNoImages(t *testing.T) {
	for _, k := range vmDistKinds {
		t.Run(k.name, func(t *testing.T) {
			base := k.clean()
			latest := map[string]any{"repository": "registry.example/vmauth", "tag": "latest"}
			untagged := map[string]any{"repository": "registry.example/vmauth"}
			for name, doc := range map[string]map[string]any{
				"disabled, latest":  vmDistSet(t, vmDistSet(t, base, "vmauth.spec.image", latest), "vmauth.enabled", false),
				"disabled, no tag":  vmDistSet(t, vmDistSet(t, base, "vmauth.spec.image", untagged), "vmauth.enabled", false),
				"no zones, latest":  vmDistSet(t, vmDistSet(t, base, "vmauth.spec.image", latest), "zones", []any{}),
				"no zones, no tag":  vmDistSet(t, vmDistSet(t, base, "vmauth.spec.image", untagged), "zones", []any{}),
				"no zones, enabled": vmDistSet(t, vmDistSet(t, vmDistSet(t, base, "vmauth.spec.image", latest), "zones", []any{}), "vmauth.enabled", true),
			} {
				if err := k.err(t, doc); err != nil {
					t.Errorf("%s: err = %v, want none: the operator builds no VMAuth", name, err)
				}
			}
			// A VMAuth that is built is held, whether enabled is true or unset.
			for name, doc := range map[string]map[string]any{
				"enabled unset, latest": vmDistSet(t, base, "vmauth.spec.image", latest),
				"enabled, latest":       vmDistSet(t, vmDistSet(t, base, "vmauth.spec.image", latest), "vmauth.enabled", true),
				"enabled unset, no tag": vmDistSet(t, base, "vmauth.spec.image", untagged),
			} {
				err := k.err(t, doc)
				if err == nil || !strings.Contains(err.Error(), "vmauth.spec") {
					t.Errorf("%s: err = %v, want the image level to refuse it at vmauth.spec", name, err)
				}
			}
		})
	}
}

// TestVMDistributed_NotBuiltVMAuthListsNoImageReference: the image references the
// Transformer reads at its own level are those of the built objects, so a VMAuth
// that is not built lists none and one that is built lists its image.
func TestVMDistributed_NotBuiltVMAuthListsNoImageReference(t *testing.T) {
	base := vmDistClean()
	refs := func(doc map[string]any) []string {
		spec := vmDistSpec(t, doc)
		var out []string
		for _, ref := range vmImageReferences(vmDistributedImages(&spec)) {
			out = append(out, ref.Field)
		}
		return out
	}
	has := func(fields []string) bool {
		for _, f := range fields {
			if strings.HasPrefix(f, "vmauth.spec") {
				return true
			}
		}
		return false
	}
	if !has(refs(base)) {
		t.Errorf("a built VMAuth lists no image reference: %v", refs(base))
	}
	if got := refs(vmDistSet(t, base, "vmauth.enabled", false)); has(got) {
		t.Errorf("a disabled VMAuth lists an image reference: %v", got)
	}
	if got := refs(vmDistSet(t, base, "zones", []any{})); has(got) {
		t.Errorf("a VMAuth of a document with no zones lists an image reference: %v", got)
	}
}

// TestDistributed_SelectorsReadOnTheBuiltZones: the CRD leaves the settings of a
// zone's database and agent open, and launcher asks the key and the operator of
// every expression of a selector in them. The operator builds each zone from
// zoneCommon with the zone's own merged over it, a list element by element, so a
// requirement is read on what each zone builds: an expression zoneCommon leaves
// without an operator is fine where every zone replaces it, and a refusal names
// the zone that builds it.
func TestDistributed_SelectorsReadOnTheBuiltZones(t *testing.T) {
	for _, k := range vmDistKinds {
		t.Run(k.name, func(t *testing.T) {
			base := k.clean()
			// The places a selector is written in, below the zone, for the database
			// section and for the agent.
			for _, where := range []struct{ name, below, at string }{
				{"a database section", k.part + ".spec." + k.section + ".affinity", "zones[%d]." + k.part + ".spec"},
				{"the agent", k.agent + ".spec.affinity", "zones[%d]." + k.agent + ".spec"},
			} {
				at := func(n int) string { return strings.Replace(where.at, "%d", string(rune('0'+n)), 1) }
				common := vmDistSet(t, base, "zoneCommon."+where.below, vmDistAntiAffinity(vmDistNoOperator))
				replaced := func(doc map[string]any, n int) map[string]any {
					return vmDistSet(t, doc, "zones["+string(rune('0'+n))+"]."+where.below, vmDistAntiAffinity(vmDistWhole))
				}
				// Every zone replaces what zoneCommon leaves out: nothing is built from it.
				both := replaced(replaced(common, 0), 1)
				if err := k.err(t, both); err != nil {
					t.Errorf("%s, every zone replaces the expression: err = %v, want none", where.name, err)
				}
				// A zone that does not is refused, named.
				err := k.err(t, replaced(common, 0))
				if err == nil || !strings.Contains(err.Error(), at(1)) || !strings.Contains(err.Error(), "operator: required") {
					t.Errorf("%s, zone 1 builds the expression of zoneCommon: err = %v, want a refusal naming %s and the operator", where.name, err, at(1))
				}
				// No zone builds it.
				if err := k.err(t, vmDistSet(t, common, "zones", []any{})); err != nil {
					t.Errorf("%s, no zones: err = %v, want none", where.name, err)
				}
				// A zone's own expression is held too.
				own := vmDistSet(t, base, "zones[1]."+where.below, vmDistAntiAffinity(vmDistNoKey))
				err = k.err(t, own)
				if err == nil || !strings.Contains(err.Error(), at(1)) || !strings.Contains(err.Error(), "key: required") {
					t.Errorf("%s, zone 1 writes an expression with no key: err = %v, want a refusal naming %s and the key", where.name, err, at(1))
				}
			}
		})
	}
}

// TestDistributed_SelectorsOfTheBackendNotInUse: the operator builds the database
// of the backend the document names and none of the other, so a selector in the
// other part builds nothing and is not asked for (the settings of the other part
// are still read for credentials).
func TestDistributed_SelectorsOfTheBackendNotInUse(t *testing.T) {
	for _, tc := range []struct {
		kind   vmDistKind
		unused string
	}{
		{vmDistKinds[0], "vmsingle"},
		{vmDistKinds[1], "vlsingle"},
	} {
		doc := vmDistSet(t, tc.kind.clean(), "zoneCommon."+tc.unused+".spec.affinity", vmDistAntiAffinity(vmDistNoOperator))
		if err := tc.kind.err(t, doc); err != nil {
			t.Errorf("%s, a selector in %s under the cluster backend: err = %v, want none", tc.kind.name, tc.unused, err)
		}
	}
	// Under the single-node backend the single part is built, so it is held.
	single := vmDistSet(t, vmDistCleanSingle(), "zoneCommon.vmsingle.spec.affinity", vmDistAntiAffinity(vmDistNoOperator))
	err := vmDistErr(t, single, vmDistStrict())
	if err == nil || !strings.Contains(err.Error(), "zones[0].vmsingle.spec") || !strings.Contains(err.Error(), "operator: required") {
		t.Errorf("a selector in vmsingle under the single backend: err = %v, want a refusal naming zones[0].vmsingle.spec", err)
	}
	replaced := vmDistSet(t, vmDistSet(t, single, "zones[0].vmsingle.spec.affinity", vmDistAntiAffinity(vmDistWhole)), "zones[1].vmsingle.spec.affinity", vmDistAntiAffinity(vmDistWhole))
	if err := vmDistErr(t, replaced, vmDistStrict()); err != nil {
		t.Errorf("a selector in vmsingle that every zone replaces: err = %v, want none", err)
	}
}
