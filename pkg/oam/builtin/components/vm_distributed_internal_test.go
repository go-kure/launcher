package components

import (
	"encoding/json"
	"maps"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	vmv1 "github.com/go-kure/kure/pkg/kubernetes/victoriametrics/api/v1"
	vmv1alpha1 "github.com/go-kure/kure/pkg/kubernetes/victoriametrics/api/v1alpha1"
	vmv1beta1 "github.com/go-kure/kure/pkg/kubernetes/victoriametrics/api/v1beta1"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/go-kure/launcher/pkg/oam"
)

// Tests of the vm-distributed and vl-distributed kinds (go-kure/launcher#1820):
// the operator builds, for each zone, one database and one agent from the
// zoneCommon settings with the zone's own merged over them, so the policy holds
// each written part alone (the walk) and the merged result of each zone (the
// effective spec), which is where an unset value shows.

// vmDistOpen returns the open nodes of a distributed CRD: the VMAuth spec's, the
// database specs of zoneCommon and of every zone, which the CRD leaves open
// whole, and the pod nodes of the agent spec in both places.
func vmDistOpen(db []string, agent string, agentNodes []string) map[string]string {
	paths := vmDistributedAuthPaths(maps.Keys(vmAuthOpenNodes))
	for _, at := range []string{"zoneCommon", "zones[]"} {
		paths = append(paths, at+".remoteWrite")
		for _, part := range db {
			paths = append(paths, at+"."+part+".spec")
		}
		for _, path := range agentNodes {
			paths = append(paths, at+"."+agent+".spec."+path)
		}
	}
	return vmOpen(paths...)
}

// vmDistributedAuthPaths are the paths of the VMAuth spec of a distributed kind.
func vmDistributedAuthPaths(paths func(func(string) bool)) []string {
	var out []string
	for path := range paths {
		out = append(out, "vmauth.spec."+path)
	}
	return out
}

// The nodes of each distributed CRD the type goes below (apiSetKind.open).
var (
	vmDistributedOpenNodes = vmDistOpen([]string{"vmcluster", "vmsingle"}, "vmagent", vmDistributedAgentOpen)
	vlDistributedOpenNodes = vmDistOpen([]string{"vlcluster", "vlsingle"}, "vlagent", vmDistributedAgentOpen)
	// The agent spec of a zone: the pod nodes its CRD does not describe.
	vmDistributedAgentOpen = []string{
		"affinity", "containers[]", "dnsConfig", "extraEnvs[]", "initContainers[]", "livenessProbe", "readinessProbe",
		"securityContext", "startupProbe", "topologySpreadConstraints[]", "volumes[]",
	}
	// The fields of the VMAuth spec the CRD does not list: see vmAuthUnlistedFields.
	vmDistributedUnlisted = func() []string {
		var out []string
		for _, f := range vmAuthUnlistedFields {
			out = append(out, "vmauth.spec."+f)
		}
		return out
	}()
)

// vmDistributedBases returns, for the selector paths of the standalone kinds that
// need a base beside them (an autoscaler metric names what it measures), the
// same paths below each place a distributed object writes the kind: zoneCommon
// and every zone, where the base is the object of that place whole. vmauth holds
// the VMAuth spec's bases, cluster those of the database part, and agent those of
// the agent part (none for a part that has no autoscaler).
func vmDistributedBases(paths []string, clusterPart, agentPart string, cluster, agent map[string]map[string]any) map[string]map[string]any {
	out := map[string]map[string]any{}
	// A zone the API requires a name of holds every selector written in it, and
	// one of zoneCommon is read on what a zone builds from it, so it needs a zone.
	// A single-node part is built only under its backend, so its selectors are
	// written under it.
	for _, path := range paths {
		if strings.HasPrefix(path, "zones[].") || strings.HasPrefix(path, "zoneCommon.") {
			out[path] = map[string]any{"zones": []any{map[string]any{"name": "east"}}}
			for part, backend := range map[string]string{".vmsingle.spec.": "VMSingle", ".vlsingle.spec.": "VLSingle"} {
				if strings.Contains(path, part) {
					out[path]["backendType"] = backend
				}
			}
		}
	}
	for path, base := range vmAgentHPAMetricBases {
		out["vmauth.spec."+path] = map[string]any{"vmauth": map[string]any{"spec": base}}
	}
	for _, place := range []string{"zoneCommon", "zones[]"} {
		for part, bases := range map[string]map[string]map[string]any{clusterPart: cluster, agentPart: agent} {
			for path, base := range bases {
				whole := map[string]any{part: map[string]any{"spec": base}}
				if place == "zones[]" {
					out[place+"."+part+".spec."+path] = map[string]any{"zones": []any{map[string]any{"name": "east", part: map[string]any{"spec": base}}}}
					continue
				}
				out[place+"."+part+".spec."+path] = map[string]any{"zoneCommon": whole, "zones": []any{map[string]any{"name": "east"}}}
			}
		}
	}
	return out
}

// vmDistributedBuiltRefusal is labelSelectorKind.refusedAs of a distributed kind:
// a selector of the database or the agent, under zoneCommon or a zone, is read on
// what the first zone builds, so its refusal names that zone's part, and the
// field below it, instead of the written path. lists are the selectors read that
// way; the others (the VMAuth's, and those the CRD describes for the agent) are
// refused on the written tree as before.
func vmDistributedBuiltRefusal(lists ...[]string) func(path, want string) string {
	built := slices.Concat(lists...)
	return func(path, want string) string {
		for _, place := range []string{"zoneCommon.", "zones[]."} {
			rest, ok := strings.CutPrefix(path, place)
			if !ok {
				continue
			}
			part, below, found := strings.Cut(rest, ".spec.")
			if !found || !slices.Contains(built, below) {
				return want
			}
			written := strings.TrimPrefix(want, strings.Replace(place, "[]", "[0]", 1)+part+".spec.")
			return "zones[0]." + part + ".spec: " + written
		}
		return want
	}
}

// vmDistributedExcluded are the selector paths of the cluster part that the kind
// refuses whole, in each place.
func vmDistributedExcluded(part string) map[string]string {
	out := map[string]string{}
	for _, place := range []string{"zoneCommon", "zones[]"} {
		out[place+"."+part+".spec.vmselect.claimTemplates[].spec.selector"] = "the kind refuses vmselect.claimTemplates whole: the API server drops what is set there"
	}
	return out
}

// vmDistPolicy is a policy with a registry allowlist, the maxima, and the
// explicit-secret and cluster-scope switches.
type vmDistPolicy struct {
	oam.NoopPolicy
	allowed       []string
	maxCPU        string
	maxMemory     string
	maxReplicas   *int32
	forbidSecrets bool
	noCluster     bool
}

func (p *vmDistPolicy) AllowedRegistries() []string { return p.allowed }
func (p *vmDistPolicy) MaxCPU() string              { return p.maxCPU }
func (p *vmDistPolicy) MaxMemory() string           { return p.maxMemory }
func (p *vmDistPolicy) MaxReplicas() *int32         { return p.maxReplicas }
func (p *vmDistPolicy) AllowHostPathVolumes() bool  { return true }

// AllowExplicitSecrets implements oam.ExplicitSecretPolicy.
func (p *vmDistPolicy) AllowExplicitSecrets() bool { return !p.forbidSecrets }

// The object kind rules (oam.ObjectKindPolicy).
func (p *vmDistPolicy) AllowedObjectKinds() []schema.GroupKind   { return nil }
func (p *vmDistPolicy) ForbiddenObjectKinds() []schema.GroupKind { return nil }
func (p *vmDistPolicy) AllowClusterScopedObjects() bool          { return !p.noCluster }

// vmDistStrict holds every rule the kinds hold at once.
func vmDistStrict() *vmDistPolicy {
	three := int32(3)
	return &vmDistPolicy{allowed: []string{"registry.example"}, maxCPU: "1", maxMemory: "1Gi", maxReplicas: &three, forbidSecrets: true, noCluster: true}
}

// vmDistSection is a pod section that passes vmDistStrict: an image of the
// allowed registry, one replica and the resources.
func vmDistSection(repo string) map[string]any {
	return map[string]any{
		"image":        map[string]any{"repository": "registry.example/" + repo, "tag": "v1.0.0"},
		"replicaCount": 1,
		"resources":    map[string]any{"limits": map[string]any{"cpu": "500m", "memory": "512Mi"}},
	}
}

// vmDistClean is a vm-distributed document that passes vmDistStrict: a cluster
// backend, an agent and a vmauth held in zoneCommon, two zones that set nothing.
func vmDistClean() map[string]any {
	auth := vmDistSection("vmauth")
	auth["configReloaderImage"] = "registry.example/config-reloader:v1.0.0"
	auth["configReloaderResources"] = map[string]any{"limits": map[string]any{"cpu": "100m", "memory": "64Mi"}}
	return map[string]any{
		"vmauth": map[string]any{"spec": auth},
		"zoneCommon": map[string]any{
			"vmcluster": map[string]any{"spec": map[string]any{
				"vmstorage": vmDistSection("vmstorage"),
				"vmselect":  vmDistSection("vmselect"),
				"vminsert":  vmDistSection("vminsert"),
			}},
			"vmagent": map[string]any{"spec": vmDistSection("vmagent")},
		},
		"zones": []any{map[string]any{"name": "east"}, map[string]any{"name": "west"}},
	}
}

// vmDistCleanSingle is vmDistClean under the single-node backend.
func vmDistCleanSingle() map[string]any {
	doc := vmDistClean()
	doc["backendType"] = "VMSingle"
	zc := doc["zoneCommon"].(map[string]any)
	zc["vmsingle"] = map[string]any{"spec": vmDistSingle()}
	return doc
}

// vmDistSingle is a single-node spec that passes vmDistStrict: its reloader is
// not started (ingest only), so the reloader names nothing.
func vmDistSingle() map[string]any {
	s := vmDistSection("vmsingle")
	s["ingestOnlyMode"] = true
	s["serviceAccountName"] = "vm"
	return s
}

// vmDistCopy returns a deep copy of a document.
func vmDistCopy(t *testing.T, doc map[string]any) map[string]any {
	t.Helper()
	raw, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// vmDistSet writes value at path in a copy of doc: path holds dot-separated
// keys and [n] list indexes, and a missing map on the way is created.
func vmDistSet(t *testing.T, doc map[string]any, path string, value any) map[string]any {
	t.Helper()
	out := vmDistCopy(t, doc)
	var node any = out
	steps := strings.Split(path, ".")
	for i, step := range steps {
		key, idx, listed := step, 0, false
		if open := strings.Index(step, "["); open >= 0 {
			key, listed = step[:open], true
			n, err := strconv.Atoi(strings.TrimSuffix(step[open+1:], "]"))
			if err != nil {
				t.Fatalf("path %q: %v", path, err)
			}
			idx = n
		}
		m := node.(map[string]any)
		last := i == len(steps)-1
		switch {
		case listed:
			list := m[key].([]any)
			if last {
				list[idx] = value
			} else {
				node = list[idx]
			}
		case last:
			m[key] = value
		default:
			next, ok := m[key].(map[string]any)
			if !ok {
				next = map[string]any{}
				m[key] = next
			}
			node = next
		}
	}
	return out
}

// vmDistApply builds a vm-distributed component of doc and holds it to p.
func vmDistApply(t *testing.T, doc map[string]any, p oam.EnvironmentPolicy) error {
	t.Helper()
	return vmApply(t, &VMDistributedHandler{}, "vm-distributed", doc, p)
}

// TestVMDistributed_CleanDocumentPasses: the document the other tests alter
// passes every rule at once, under both backends, and with no policy.
func TestVMDistributed_CleanDocumentPasses(t *testing.T) {
	for name, doc := range map[string]map[string]any{"cluster backend": vmDistClean(), "single backend": vmDistCleanSingle()} {
		if err := vmDistApply(t, doc, vmDistStrict()); err != nil {
			t.Errorf("%s under the strict policy: %v", name, err)
		}
		if err := vmDistApply(t, doc, &vmDistPolicy{}); err != nil {
			t.Errorf("%s under no limits: %v", name, err)
		}
	}
}

// TestVMDistributed_WalkReachesEveryPart: a credential written in zoneCommon, in
// a zone, in the remote write or in the load balancer's vmauth is refused where
// the policy forbids explicit secrets, at the path where it is written, without
// the value; the same document passes where explicit secrets are allowed.
func TestVMDistributed_WalkReachesEveryPart(t *testing.T) {
	const secret = "s3cr3t-token-value"
	base := vmDistClean()
	cred := "Authorization: Bearer " + secret
	env := []any{map[string]any{"name": "U", "value": "http://u:" + secret + "@host"}}
	container := func() []any {
		return []any{map[string]any{"name": "side", "image": "registry.example/side:v1", "env": env}}
	}
	for _, tc := range []struct {
		name, path string
		value      any
		want       string
	}{
		{"remote write header in zoneCommon", "zoneCommon.remoteWrite.headers", []any{cred}, "zoneCommon.remoteWrite.headers"},
		{"remote write header in a zone", "zones[1].remoteWrite.headers", []any{"X-Tenant: 1", cred}, "zones[1].remoteWrite.headers"},
		{"remote write proxy URL password", "zones[0].remoteWrite.proxyURL", "http://u:" + secret + "@proxy.example:3128", "zones[0].remoteWrite.proxyURL: password in the user info"},
		{"agent licence key in zoneCommon", "zoneCommon.vmagent.spec.license.key", secret, "zoneCommon.vmagent.spec.license"},
		{"cluster licence key", "license.key", secret, "license"},
		{"agent container environment URL", "zones[0].vmagent.spec.containers", container(), "zones[0].vmagent.spec.containers[0]"},
		{"cluster component environment URL", "zoneCommon.vmcluster.spec.vmselect.extraEnvs", env, "zoneCommon.vmcluster.spec.vmselect.extraEnvs[0]"},
		{"vmauth flag named for a credential", "vmauth.spec.extraArgs", map[string]any{"httpAuth.password": secret}, "vmauth.spec.extraArgs"},
		{"zone cluster licence key", "zones[1].vmcluster.spec.license.key", secret, "zones[1].vmcluster.spec.license"},
	} {
		doc := vmDistSet(t, base, tc.path, tc.value)
		err := vmDistApply(t, doc, vmDistStrict())
		vmWantRefusal(t, tc.name, err, oam.RefusalExplicitSecret, tc.want)
		if err != nil && strings.Contains(err.Error(), secret) {
			t.Errorf("%s: the refusal quotes the credential: %v", tc.name, err)
		}
		if err := vmDistApply(t, doc, &vmDistPolicy{}); err != nil {
			t.Errorf("%s where explicit secrets are allowed: %v", tc.name, err)
		}
	}
	// A Secret reference names no credential.
	named := vmDistSet(t, base, "zoneCommon.remoteWrite.bearerTokenSecret", map[string]any{"name": "tok", "key": "t"})
	named = vmDistSet(t, named, "zoneCommon.vmagent.spec.serviceAccountName", "vmagent")
	if err := vmDistApply(t, named, &vmDistPolicy{forbidSecrets: true, noCluster: true}); err != nil {
		t.Errorf("a bearer token read from a Secret: %v", err)
	}
}

// TestVMDistributed_ImagesOfTheEffectiveSpec: an image is held where the zone's
// pods run it, which is the merged result: an image left to the operator is
// refused under an allowlist, an image only zoneCommon names is held in every
// zone, a zone's own image replaces zoneCommon's, and a zone name written into
// the common text is read as the operator reads it.
func TestVMDistributed_ImagesOfTheEffectiveSpec(t *testing.T) {
	base := vmDistClean()
	policy := vmDistStrict()
	bad := map[string]any{"repository": "evil.example/vmstorage", "tag": "v1"}
	good := map[string]any{"repository": "registry.example/vmstorage", "tag": "v2"}
	for _, tc := range []struct {
		name string
		doc  map[string]any
		want string
	}{
		{"a bad image in zoneCommon that no zone replaces", vmDistSet(t, base, "zoneCommon.vmcluster.spec.vmstorage.image", bad), "vmstorage.image"},
		{"a bad image of a zone", vmDistSet(t, base, "zones[1].vmcluster.spec.vmstorage.image", bad), "zones[1].vmcluster.spec: vmstorage.image"},
		{"no image anywhere", vmDistSet(t, base, "zoneCommon.vmcluster.spec.vmselect.image", map[string]any{}), "vmselect.image.repository: unset"},
		{"a zone's tag over a bad common repository", vmDistSet(t, vmDistSet(t, base, "zoneCommon.vmagent.spec.image", bad), "zones[0].vmagent.spec.image.tag", "v9"), "zones[0].vmagent.spec"},
		{"the agent's container image", vmDistSet(t, base, "zones[0].vmagent.spec.containers", []any{map[string]any{"name": "s", "image": "evil.example/s:v1"}}), "zones[0].vmagent.spec.containers"},
		{"the load balancer's vmauth image", vmDistSet(t, base, "vmauth.spec.image.repository", "evil.example/vmauth"), "vmauth.spec: image"},
	} {
		vmWantRefusal(t, tc.name, vmDistApply(t, tc.doc, policy), oam.RefusalRegistry, tc.want)
	}
	// A zone that names an allowed image over a bad common one runs the allowed
	// one: that is what the operator builds.
	replaced := vmDistSet(t, vmDistSet(t, base, "zoneCommon.vmcluster.spec.vmstorage.image", bad), "zones[0].vmcluster.spec.vmstorage.image", good)
	replaced = vmDistSet(t, replaced, "zones[1].vmcluster.spec.vmstorage.image", good)
	if err := vmDistApply(t, replaced, policy); err != nil {
		t.Errorf("every zone replaces the bad common image: %v", err)
	}
	// A plain zone name written into the common text is rendered as it stands.
	common := vmDistSet(t, base, "zoneCommon.vmagent.spec.logLevel", "%ZONE%")
	if err := vmDistApply(t, common, policy); err != nil {
		t.Errorf("a plain zone name in %%ZONE%%: %v", err)
	}
}

// vmDistErr builds a vm-distributed component of doc and holds it to p, and
// returns the first refusal of either step.
func vmDistErr(t *testing.T, doc map[string]any, p oam.EnvironmentPolicy) error {
	t.Helper()
	cfg, err := (&VMDistributedHandler{}).ToApplicationConfig(&oam.Component{Name: "web", Type: "vm-distributed", Properties: doc}, "default")
	if err != nil {
		return err
	}
	return cfg.(interface {
		ApplyPolicy(oam.EnvironmentPolicy) error
	}).ApplyPolicy(p)
}

// TestVMDistributed_ZoneNamesAndKeys: the operator writes the zone's name into the
// JSON text of zoneCommon, unescaped, and names the zone's objects after it. A
// zone name that is a DNS-1123 subdomain holds no character that closes a JSON
// string or opens an object, so rendering can add no key to what a document
// writes; and a %ZONE% in a key is refused, since rendering would then make the
// key, which the checks of keys (the reserved metadata keys and the component
// label) cannot read from the written text. The key set the checks read is then
// the key set the operator builds. A %ZONE% in a value passes.
func TestVMDistributed_ZoneNamesAndKeys(t *testing.T) {
	base := vmDistClean()
	for _, name := range []string{`a"b`, `a}b`, `{"x":1}`, `INFO","containers":[],"z":"`, "East", "a_b", "-a", "a-", "a..b", strings.Repeat("a", 254)} {
		err := vmDistErr(t, vmDistSet(t, base, "zones[1].name", name), vmDistStrict())
		if err == nil || !strings.Contains(err.Error(), "zones[1].name") {
			t.Errorf("zone name %q: err = %v, want a refusal naming zones[1].name", name, err)
		} else if name != "" && strings.Contains(err.Error(), name) {
			t.Errorf("zone name %q: the refusal quotes it: %v", name, err)
		}
	}
	for _, name := range []string{"east", "eu-west-1", "a.b", "0", "a1"} {
		if err := vmDistErr(t, vmDistSet(t, base, "zones[1].name", name), vmDistStrict()); err != nil {
			t.Errorf("zone name %q: %v", name, err)
		}
	}
	// A %ZONE% in a key, at any depth of zoneCommon.
	for name, path := range map[string]string{
		"a label key":      "zoneCommon.vmagent.spec.podMetadata.labels",
		"an argument name": "zoneCommon.vmagent.spec.extraArgs",
	} {
		doc := vmDistSet(t, base, "zoneCommon.vmagent.spec.podMetadata", map[string]any{"labels": map[string]any{"%ZONE%": "x"}})
		if name == "an argument name" {
			doc = vmDistSet(t, base, "zoneCommon.vmagent.spec.extraArgs", map[string]any{"a-%ZONE%": "1"})
		}
		err := vmDistErr(t, doc, vmDistStrict())
		if err == nil || !strings.Contains(err.Error(), "%ZONE%") || !strings.Contains(err.Error(), "key") {
			t.Errorf("%s (%s): err = %v, want a refusal that names a %%ZONE%% in a key", name, path, err)
		}
	}
	// In a value, and in a zone's own text (which is never rendered), it passes.
	value := vmDistSet(t, base, "zoneCommon.vmagent.spec.podMetadata", map[string]any{"labels": map[string]any{"zone": "%ZONE%"}})
	if err := vmDistErr(t, value, vmDistStrict()); err != nil {
		t.Errorf("a %%ZONE%% in a label value: %v", err)
	}
}

// TestVMDistributed_ReplicaMaximum: a replica count is held where the zone runs
// it, an unset one counting as one pod, and a zone that replaces the common
// count is held to its own.
func TestVMDistributed_ReplicaMaximum(t *testing.T) {
	base := vmDistClean()
	two, zero := int32(2), int32(0)
	atTwo := &vmDistPolicy{maxReplicas: &two}
	atZero := &vmDistPolicy{maxReplicas: &zero}
	for _, tc := range []struct {
		name string
		doc  map[string]any
		p    oam.EnvironmentPolicy
		want string
	}{
		{"zoneCommon over the maximum", vmDistSet(t, base, "zoneCommon.vmcluster.spec.vmselect.replicaCount", 5), atTwo, "vmselect.replicaCount: replicas 5 exceeds enforced maximum 2"},
		{"a zone over the maximum", vmDistSet(t, base, "zones[1].vmcluster.spec.vminsert.replicaCount", 3), atTwo, "zones[1].vmcluster.spec: vminsert.replicaCount: replicas 3"},
		{"the agent's replicas", vmDistSet(t, base, "zoneCommon.vmagent.spec.replicaCount", 4), atTwo, "vmagent.spec: replicaCount: replicas 4"},
		{"the agent's autoscaler", vmDistSet(t, base, "zones[0].vmagent.spec.hpa", map[string]any{"maxReplicas": 9}), atTwo, "vmagent.spec: hpa.maxReplicas"},
		{"the vmauth replicas", vmDistSet(t, base, "vmauth.spec.replicaCount", 4), atTwo, "vmauth.spec: replicaCount: replicas 4"},
		{"an unset agent count is one pod", vmDistUnsetAgentReplicas(t, base), atZero, "zones[0].vmagent.spec: replicaCount: replicas 1 exceeds enforced maximum 0"},
	} {
		vmWantRefusal(t, tc.name, vmDistApply(t, tc.doc, tc.p), oam.RefusalReplicaMaximum, tc.want)
	}
	// A zone that sets its own count over a large common one runs its own.
	over := vmDistSet(t, base, "zoneCommon.vmcluster.spec.vmselect.replicaCount", 5)
	for _, zone := range []string{"zones[0]", "zones[1]"} {
		over = vmDistSet(t, over, zone+".vmcluster.spec.vmselect.replicaCount", 1)
	}
	if err := vmDistApply(t, over, atTwo); err != nil {
		t.Errorf("every zone replaces the common count: %v", err)
	}
}

// vmDistUnsetAgentReplicas is base with every pod count zero but the agent's,
// which it leaves unset, and the VMAuth disabled, so that a maximum of zero can
// only be broken by the agent.
func vmDistUnsetAgentReplicas(t *testing.T, base map[string]any) map[string]any {
	t.Helper()
	doc := vmDistSet(t, base, "vmauth.enabled", false)
	for _, section := range []string{"vmstorage", "vmselect", "vminsert"} {
		doc = vmDistSet(t, doc, "zoneCommon.vmcluster.spec."+section+".replicaCount", 0)
	}
	return vmDistSet(t, doc, "zoneCommon.vmagent.spec.replicaCount", nil)
}

// TestVMDistributed_BuiltAsTheOperatorBuilds: what the policy reads is what the
// operator builds for a zone, in the operator's own order (buildVMDistributed):
// the top-level licence copied into the parts that name none (build/defaults.go),
// %ZONE% rendered into the common text, the zone merged over it into the struct
// that text was decoded into (build/build.go:383), and a read-only or
// maintenance zone's insert replicas set to zero (zone.go:229-232). Each case
// shows a check that reads the written spec, or a half of that order, passing
// what the operator builds.
func TestVMDistributed_BuiltAsTheOperatorBuilds(t *testing.T) {
	base := vmDistClean()
	// The top-level licence is copied into the parts of zoneCommon that name none,
	// before any zone is built, and one a part names is kept.
	key, other := "licence-key-sentinel", "own-key-sentinel"
	spec := vmDistSpec(t, vmDistSet(t, base, "license", map[string]any{"acceptEULA": true, "key": key}))
	built, err := buildVMDistributed(&spec)
	if err != nil {
		t.Fatal(err)
	}
	if got := built.auth.License; got == nil || got.Key == nil || *got.Key != key {
		t.Errorf("the VMAuth built without the top-level licence: %+v", got)
	}
	for i, z := range built.zones {
		if got := z.agent.License; got == nil || got.Key == nil || *got.Key != key {
			t.Errorf("zones[%d]: the agent built without the top-level licence: %+v", i, got)
		}
		if got := z.cluster.License; got == nil || got.Key == nil || *got.Key != key {
			t.Errorf("zones[%d]: the cluster built without the top-level licence: %+v", i, got)
		}
	}
	own := vmDistSet(t, vmDistSet(t, base, "license", map[string]any{"acceptEULA": true, "key": key}), "zoneCommon.vmagent.spec.license", map[string]any{"acceptEULA": true, "key": other})
	spec = vmDistSpec(t, own)
	if built, err = buildVMDistributed(&spec); err != nil {
		t.Fatal(err)
	} else if got := built.zones[0].agent.License; got == nil || got.Key == nil || *got.Key != other {
		t.Errorf("a licence the agent names was replaced: %+v", got)
	}
	// The cluster-wide permission rule reads the built zones: a Secret a zone's
	// remote write names with no service account in the agent builds a ClusterRole,
	// and a service account named in zoneCommon reaches every zone.
	secret := vmDistSet(t, base, "zones[1].remoteWrite.bearerTokenSecret", map[string]any{"name": "tok", "key": "t"})
	spec = vmDistSpec(t, secret)
	if built, err = buildVMDistributed(&spec); err != nil {
		t.Fatal(err)
	} else if !built.clusterRBAC.CreatesClusterRBAC() {
		t.Error("a Secret in a zone's remote write, no service account: the built zones create no ClusterRole")
	}
	spec = vmDistSpec(t, vmDistSet(t, secret, "zoneCommon.vmagent.spec.serviceAccountName", "vmagent"))
	if built, err = buildVMDistributed(&spec); err != nil {
		t.Fatal(err)
	} else if built.clusterRBAC.CreatesClusterRBAC() {
		t.Error("a service account named in zoneCommon: the built zones still create a ClusterRole")
	}
	// F4: a read-only or maintenance zone runs no insert pod, whatever count is
	// written, so a count above the maximum builds nothing.
	nine := vmDistSet(t, base, "zones[0].vmcluster.spec.vminsert.replicaCount", 9)
	vmWantRefusal(t, "a read-write zone with nine inserts", vmDistApply(t, nine, vmDistStrict()), oam.RefusalReplicaMaximum, "zones[0].vmcluster.spec: vminsert.replicaCount: replicas 9")
	for _, mode := range []string{"read-only", "maintenance"} {
		if err := vmDistApply(t, vmDistSet(t, nine, "zones[0].trafficMode", mode), vmDistStrict()); err != nil {
			t.Errorf("a %s zone with nine inserts: %v", mode, err)
		}
	}
	// A select count in the same zone is still held.
	selects := vmDistSet(t, vmDistSet(t, base, "zones[0].vmcluster.spec.vmselect.replicaCount", 9), "zones[0].trafficMode", "read-only")
	vmWantRefusal(t, "a read-only zone with nine selects", vmDistApply(t, selects, vmDistStrict()), oam.RefusalReplicaMaximum, "vmselect.replicaCount: replicas 9")
	// F5: with no zones the operator builds no VMAuth (it reaches it only inside
	// the zone loop), so its pods are held to nothing; its credentials still are.
	none := map[string]any{"zones": []any{}}
	if err := vmDistApply(t, none, vmDistStrict()); err != nil {
		t.Errorf("no zones, no VMAuth to build: %v", err)
	}
	leak := vmDistSet(t, none, "vmauth.spec.extraArgs", map[string]any{"httpAuth.password": "s3cr3t"})
	vmWantRefusal(t, "no zones, a credential in the VMAuth", vmDistApply(t, leak, vmDistStrict()), oam.RefusalExplicitSecret, "vmauth.spec.extraArgs")
	// G3: the written walk holds the VMAuth's resources too, unless it is not built.
	heavy := vmDistSet(t, none, "vmauth.spec.resources.limits.cpu", "8")
	if err := vmDistApply(t, heavy, vmDistStrict()); err != nil {
		t.Errorf("no zones, a VMAuth with a cpu limit over the maximum: %v", err)
	}
	vmWantRefusal(t, "a zone, the same VMAuth", vmDistApply(t, vmDistSet(t, heavy, "zones", []any{map[string]any{"name": "east"}}), vmDistStrict()), oam.RefusalResourceMaximum, "vmauth.spec")
}

// vmDistSpec decodes a document into the spec the kind decodes it into.
func vmDistSpec(t *testing.T, doc map[string]any) vmv1alpha1.VMDistributedSpec {
	t.Helper()
	raw, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	var spec vmv1alpha1.VMDistributedSpec
	if err := json.Unmarshal(raw, &spec); err != nil {
		t.Fatal(err)
	}
	return spec
}

// TestVMDistributed_ImagesOfTheBuiltSpec: the image level (a tag, never :latest)
// and the image references the Transformer reads are those of the built images,
// not the written ones: a zone's override of the tag alone builds an image no
// written part shows.
func TestVMDistributed_ImagesOfTheBuiltSpec(t *testing.T) {
	base := vmDistClean()
	doc := vmDistSet(t, base, "zones[0].vmagent.spec.image.tag", "latest")
	err := vmDistErr(t, doc, vmDistStrict())
	if err == nil || !strings.Contains(err.Error(), "zones[0].vmagent.spec") || !strings.Contains(err.Error(), "latest") {
		t.Errorf("a zone's tag-only override to latest: err = %v, want the image level to refuse it at zones[0].vmagent.spec", err)
	}
	spec := vmDistSpec(t, vmDistSet(t, base, "zones[0].vmagent.spec.image.tag", "v7"))
	var refs []string
	for _, ref := range vmImageReferences(vmDistributedImages(&spec)) {
		refs = append(refs, ref.Field+"="+ref.Reference)
	}
	for _, want := range []string{"zones[0].vmagent.spec.image=registry.example/vmagent:v7", "zones[1].vmagent.spec.image=registry.example/vmagent:v1.0.0", "vmauth.spec.image=registry.example/vmauth:v1.0.0"} {
		if !slices.Contains(refs, want) {
			t.Errorf("the image references lack %q: %v", want, refs)
		}
	}
	for _, ref := range refs {
		if strings.HasPrefix(ref, "zoneCommon") {
			t.Errorf("an image of zoneCommon is listed, which is never built as written: %s", ref)
		}
	}
}

// TestVMDistributed_DefaultResources: the operator sets its own default request
// and limit where a zone's merged block writes neither, which no maximum holds
// (go-kure/launcher#1883), so a block that writes them nowhere is refused, and a
// zone that writes them, or turns the defaults off, is not.
func TestVMDistributed_DefaultResources(t *testing.T) {
	base := vmDistClean()
	cpu := &vmDistPolicy{maxCPU: "1"}
	memory := &vmDistPolicy{maxMemory: "1Gi"}
	for _, tc := range []struct {
		name string
		doc  map[string]any
		p    oam.EnvironmentPolicy
		want string
	}{
		{"the agent writes none", vmDistSet(t, base, "zoneCommon.vmagent.spec.resources", nil), cpu, "zones[0].vmagent.spec: resources: cpu unset"},
		{"a cluster section writes none", vmDistSet(t, base, "zoneCommon.vmcluster.spec.vmstorage.resources", nil), memory, "zones[0].vmcluster.spec: vmstorage.resources: memory unset"},
		{"vmauth writes none", vmDistSet(t, base, "vmauth.spec.resources", nil), cpu, "vmauth.spec: resources: cpu unset"},
		{"the common block has only a memory request, under a cpu maximum",
			vmDistSet(t, base, "zoneCommon.vmagent.spec.resources", map[string]any{"requests": map[string]any{"memory": "64Mi"}}), cpu, "vmagent.spec: resources: cpu unset"},
	} {
		vmWantRefusal(t, tc.name, vmDistApply(t, tc.doc, tc.p), oam.RefusalResourceMaximum, tc.want)
	}
	// One zone writes the resources over a common block that has none, the other
	// turns the defaults off; neither runs the operator's.
	fixed := vmDistSet(t, base, "zoneCommon.vmagent.spec.resources", nil)
	fixed = vmDistSet(t, fixed, "zones[0].vmagent.spec.resources", map[string]any{"limits": map[string]any{"cpu": "200m"}})
	fixed = vmDistSet(t, fixed, "zones[1].vmagent.spec.useDefaultResources", false)
	if err := vmDistApply(t, fixed, cpu); err != nil {
		t.Errorf("each zone writes its own or turns the defaults off: %v", err)
	}
}

// TestVMDistributed_DisabledVMAuthHoldsOnlySecrets: with vmauth.enabled false the
// operator builds no VMAuth, so its pods are held to nothing and a credential in
// its spec is still refused; an unset enabled is enabled.
func TestVMDistributed_DisabledVMAuthHoldsOnlySecrets(t *testing.T) {
	base := vmDistClean()
	strict := vmDistStrict()
	loose := vmDistSet(t, vmDistSet(t, base, "vmauth.spec", map[string]any{"image": map[string]any{"repository": "evil.example/vmauth", "tag": "v1"}, "replicaCount": 9}), "vmauth.enabled", false)
	if err := vmDistApply(t, loose, strict); err != nil {
		t.Errorf("a disabled vmauth with an unlisted image, nine replicas and no resources: %v", err)
	}
	// Held where enabled, for the first rule it breaks.
	enabled := vmDistSet(t, loose, "vmauth.enabled", true)
	vmWantRefusal(t, "an enabled vmauth", vmDistApply(t, enabled, strict), oam.RefusalReplicaMaximum, "vmauth.spec: replicaCount: replicas 9")
	unset := vmDistSet(t, loose, "vmauth.enabled", nil)
	vmWantRefusal(t, "a vmauth with enabled unset", vmDistApply(t, unset, strict), oam.RefusalReplicaMaximum, "vmauth.spec: replicaCount: replicas 9")
	unlisted := vmDistSet(t, base, "vmauth.spec.image.repository", "evil.example/vmauth")
	vmWantRefusal(t, "an enabled vmauth with an unlisted image", vmDistApply(t, unlisted, strict), oam.RefusalRegistry, "vmauth.spec: image")
	if err := vmDistApply(t, vmDistSet(t, unlisted, "vmauth.enabled", false), strict); err != nil {
		t.Errorf("the same vmauth, disabled: %v", err)
	}
	leaked := vmDistSet(t, loose, "vmauth.spec.extraArgs", map[string]any{"httpAuth.password": "s3cr3t"})
	vmWantRefusal(t, "a disabled vmauth with a credential", vmDistApply(t, leaked, strict), oam.RefusalExplicitSecret, "vmauth.spec.extraArgs")
}

// TestVMDistributed_ClusterRBAC: the operator creates a ClusterRole where a
// zone's agent has no service account and a remote write names a Secret, or a
// zone's single-node database scrapes with none, which a policy that allows no
// cluster-scoped object refuses.
func TestVMDistributed_ClusterRBAC(t *testing.T) {
	strict := vmDistStrict()
	secret := vmDistSet(t, vmDistClean(), "zoneCommon.remoteWrite.bearerTokenSecret", map[string]any{"name": "tok", "key": "t"})
	vmWantRefusal(t, "a remote write Secret and no service account", vmDistApply(t, secret, strict), oam.RefusalObjectKind, "serviceAccountName")
	if err := vmDistApply(t, secret, &vmDistPolicy{}); err != nil {
		t.Errorf("cluster-scoped objects allowed: %v", err)
	}
	named := vmDistSet(t, secret, "zoneCommon.vmagent.spec.serviceAccountName", "vmagent")
	if err := vmDistApply(t, named, &vmDistPolicy{noCluster: true}); err != nil {
		t.Errorf("a named service account in zoneCommon: %v", err)
	}
	// One zone without the name is enough.
	partial := vmDistSet(t, secret, "zones[0].vmagent.spec.serviceAccountName", "vmagent")
	vmWantRefusal(t, "a service account in one zone only", vmDistApply(t, partial, strict), oam.RefusalObjectKind, "serviceAccountName")
	scraping := vmDistSet(t, vmDistCleanSingle(), "zoneCommon.vmsingle.spec.ingestOnlyMode", false)
	scraping = vmDistSet(t, scraping, "zoneCommon.vmsingle.spec.serviceAccountName", "")
	vmWantRefusal(t, "a scraping single-node zone", vmDistApply(t, scraping, strict), oam.RefusalObjectKind, "serviceAccountName")
}

// TestVMDistributed_ZoneAgentReloader: the operator runs a config reloader beside
// a zone's agent where a remote write names a Secret (it forces ingestOnlyMode and
// starts the reloader all the same, vmagent.go:735 and HasConfigReloader), and
// chooses its image and default resources, which a zone's agent spec has no field
// to name. Under a registry allowlist or a cpu or memory maximum such a document
// is refused, and the refusal says so; with no Secret in a remote write, or no
// limit, or the defaults off, it passes.
func TestVMDistributed_ZoneAgentReloader(t *testing.T) {
	secret := map[string]any{"name": "tok", "key": "t"}
	base := vmDistSet(t, vmDistClean(), "zoneCommon.vmagent.spec.serviceAccountName", "vmagent")
	for name, doc := range map[string]map[string]any{
		"a bearer token Secret in zoneCommon": vmDistSet(t, base, "zoneCommon.remoteWrite.bearerTokenSecret", secret),
		"a basic auth password Secret in one zone": vmDistSet(t, base, "zones[1].remoteWrite.basicAuth",
			map[string]any{"username": map[string]any{"name": "u", "key": "u"}, "password": map[string]any{"name": "p", "key": "p"}}),
		"an OAuth2 client secret": vmDistSet(t, base, "zoneCommon.remoteWrite.oauth2",
			map[string]any{"client_id": map[string]any{"configMap": map[string]any{"name": "c", "key": "id"}}, "client_secret": secret, "token_url": "https://idp.example/token"}),
	} {
		err := vmDistApply(t, doc, &vmDistPolicy{allowed: []string{"registry.example"}})
		vmWantRefusal(t, name+", allowlist", err, oam.RefusalRegistry, "chooses its image")
		if err != nil && !strings.Contains(err.Error(), "has no field to name it") {
			t.Errorf("%s: the refusal does not say the spec has no field: %v", name, err)
		}
		vmWantRefusal(t, name+", cpu maximum", vmDistApply(t, doc, &vmDistPolicy{maxCPU: "1"}), oam.RefusalResourceMaximum, "default cpu request and limit")
		vmWantRefusal(t, name+", memory maximum", vmDistApply(t, doc, &vmDistPolicy{maxMemory: "1Gi"}), oam.RefusalResourceMaximum, "default memory request and limit")
		if err := vmDistApply(t, doc, &vmDistPolicy{}); err != nil {
			t.Errorf("%s, no limits: %v", name, err)
		}
		off := vmDistSet(t, doc, "zoneCommon.vmagent.spec.useDefaultResources", false)
		if err := vmDistApply(t, off, &vmDistPolicy{maxCPU: "1", maxMemory: "1Gi"}); err != nil {
			t.Errorf("%s, useDefaultResources false: %v", name, err)
		}
	}
	if err := vmDistApply(t, base, vmDistStrict()); err != nil {
		t.Errorf("no Secret in a remote write: %v", err)
	}
	// A remote write that names no Secret starts no reloader.
	plain := vmDistSet(t, base, "zoneCommon.remoteWrite.headers", []any{"X-Scope-OrgID: team"})
	if err := vmDistApply(t, plain, vmDistStrict()); err != nil {
		t.Errorf("a plain header: %v", err)
	}
}

// TestVMDistributed_BackendType: an unset backendType builds clusters (operator
// v0.76.0 vmdistributed/zone.go isVMSingle), so the single-node spec is held
// only under VMSingle and the cluster sections only otherwise; a part of the
// other backend is still read for credentials.
func TestVMDistributed_BackendType(t *testing.T) {
	strict := vmDistStrict()
	badSingle := vmDistSingle()
	badSingle["image"] = map[string]any{"repository": "evil.example/vmsingle", "tag": "v1"}
	inactive := vmDistSet(t, vmDistClean(), "zoneCommon.vmsingle.spec", badSingle)
	if err := vmDistApply(t, inactive, strict); err != nil {
		t.Errorf("an unused single-node spec under the cluster backend: %v", err)
	}
	active := vmDistSet(t, vmDistSet(t, vmDistClean(), "zoneCommon.vmsingle.spec", badSingle), "backendType", "VMSingle")
	vmWantRefusal(t, "a bad single-node image under VMSingle", vmDistApply(t, active, strict), oam.RefusalRegistry, "vmsingle.spec: image")
	leaked := vmDistSet(t, inactive, "zoneCommon.vmsingle.spec.license.key", "s3cr3t")
	vmWantRefusal(t, "a credential in the unused backend", vmDistApply(t, leaked, strict), oam.RefusalExplicitSecret, "zoneCommon.vmsingle.spec.license")
	// A single-node zone with no spec at all still builds a VMSingle with the
	// operator's defaults, so it is held for what is unset.
	empty := vmDistSet(t, vmDistCleanSingle(), "zoneCommon.vmsingle.spec", nil)
	vmWantRefusal(t, "a single-node zone with no spec", vmDistApply(t, empty, &vmDistPolicy{allowed: []string{"registry.example"}}), oam.RefusalRegistry, "image.repository: unset")
	vmWantRefusal(t, "a single-node zone with no spec, under a cpu maximum", vmDistApply(t, empty, &vmDistPolicy{maxCPU: "1"}), oam.RefusalResourceMaximum, "resources: cpu unset")
}

// TestVMDistributed_WalkPlaces pins where the walk reaches in each distributed
// kind: that each part (the VMAuth, each database, the zone agent, the remote
// write, the licence) is walked below zoneCommon and below every zone, and the
// places of the zone agent's spec and of the remote write, which are pinned whole.
// The places inside the VMAuth and each database are taken from the walk of the
// standalone type, so a change to them is pinned by the standalone kinds' own
// inventories (TestVMAuthCluster_WalkPlaces, TestVMSingle_WalkPlaces and
// TestVMV1Kinds_WalkPlaces), not by this test.
func TestVMDistributed_WalkPlaces(t *testing.T) {
	below := func(at string, places []string) []string {
		out := make([]string, len(places))
		for i, place := range places {
			out[i] = at + "." + place
		}
		return out
	}
	zoneAgent := []string{
		"claimTemplates[].spec: storage-maximum",
		"containers[]: container-capability,explicit-secret,privileged,registry",
		"containers[].resources: resource-maximum",
		"extraEnvs[]: explicit-secret",
		"initContainers[]: container-capability,explicit-secret,privileged,registry",
		"initContainers[].resources: resource-maximum",
		"license: explicit-secret",
		"livenessProbe: explicit-secret",
		"readinessProbe: explicit-secret",
		"resources: resource-maximum",
		"securityContext: container-capability,privileged",
		"startupProbe: explicit-secret",
		"volumes[]: host-path,registry,storage-maximum",
	}
	for typ, tc := range map[string]struct {
		database, single, agent  string
		agentStorage             string
		remoteWrite              []string
		databaseType, singleType reflect.Type
	}{
		"VMDistributed": {"vmcluster", "vmsingle", "vmagent", "statefulStorage.volumeClaimTemplate.spec: storage-maximum",
			[]string{"aws.ec2Endpoint: explicit-secret", "aws.stsEndpoint: explicit-secret", "headers: explicit-secret", "oauth2.proxy_url: explicit-secret",
				"oauth2.token_url: explicit-secret", "proxyURL: explicit-secret"},
			reflect.TypeFor[vmv1beta1.VMClusterSpec](), reflect.TypeFor[vmv1beta1.VMSingleSpec]()},
		"VLDistributed": {"vlcluster", "vlsingle", "vlagent", "storage.volumeClaimTemplate.spec: storage-maximum",
			[]string{"headers: explicit-secret", "oauth2.tokenURL: explicit-secret", "proxyURL: explicit-secret"},
			reflect.TypeFor[vmv1.VLClusterSpec](), reflect.TypeFor[vmv1.VLSingleSpec]()},
	} {
		want := []string{"license: explicit-secret"}
		want = append(want, below("vmauth.spec", vmWalkPlaces(reflect.TypeFor[vmv1beta1.VMAuthSpec]()))...)
		for _, at := range []string{"zoneCommon", "zones[]"} {
			want = append(want, below(at+"."+tc.database+".spec", vmWalkPlaces(tc.databaseType))...)
			want = append(want, below(at+"."+tc.single+".spec", vmWalkPlaces(tc.singleType))...)
			want = append(want, below(at+"."+tc.agent+".spec", append(slices.Clone(zoneAgent), tc.agentStorage))...)
			want = append(want, below(at+".remoteWrite", tc.remoteWrite)...)
		}
		var got []string
		if typ == "VMDistributed" {
			got = vmWalkPlaces(reflect.TypeFor[vmv1alpha1.VMDistributedSpec]())
		} else {
			got = vmWalkPlaces(reflect.TypeFor[vmv1alpha1.VLDistributedSpec]())
		}
		// Each place is held by path, so compare the places, not their order.
		slices.Sort(want)
		slices.Sort(got)
		if !slices.Equal(got, want) {
			t.Errorf("%s: the walk reaches %d places, the pin lists %d; first difference: %s", typ, len(got), len(want), vmDistFirstDifference(got, want))
		}
	}
}

// vmDistFirstDifference names the first place that only one of two sorted lists holds.
func vmDistFirstDifference(got, want []string) string {
	for _, place := range got {
		if !slices.Contains(want, place) {
			return "walked, not pinned: " + place
		}
	}
	for _, place := range want {
		if !slices.Contains(got, place) {
			return "pinned, not walked: " + place
		}
	}
	return "none"
}

// TestVMDistributed_MergeFollowsTheOperator: the effective spec of a zone is the
// zone's settings merged over zoneCommon as the operator merges them (podutil
// MergeSpecs, build MergeDeep): objects key by key, a value the zone sets
// replaces, a list element by element (a non-empty zone list sets the length,
// and an element keeps what it leaves out from the common element at its
// position; the zone's settings are marshalled first, and a field is left out
// of that JSON when it is unset or empty and its type has omitempty), %ZONE%
// becomes the zone name in zoneCommon's text only.
func TestVMDistributed_MergeFollowsTheOperator(t *testing.T) {
	type env struct {
		Name  string `json:"name,omitempty"`
		Value string `json:"value,omitempty"`
	}
	type inner struct {
		A string `json:"a,omitempty"`
		B string `json:"b,omitempty"`
	}
	type spec struct {
		Name  string `json:"name,omitempty"`
		Count *int32 `json:"count,omitempty"`
		Flag  *bool  `json:"flag,omitempty"`
		Env   []env  `json:"env,omitempty"`
		In    inner  `json:"in,omitempty"`
	}
	one, two := int32(1), int32(2)
	no := false
	for _, tc := range []struct {
		name         string
		common, zone *spec
		want         spec
	}{
		{"an object merges key by key", &spec{In: inner{A: "common", B: "common"}}, &spec{In: inner{B: "zone"}}, spec{In: inner{A: "common", B: "zone"}}},
		{"a zone value replaces", &spec{Name: "common", Count: &two}, &spec{Count: &one}, spec{Name: "common", Count: &one}},
		{"a shorter zone list cuts the common one", &spec{Env: []env{{Name: "a"}, {Name: "b"}}}, &spec{Env: []env{{Name: "z"}}}, spec{Env: []env{{Name: "z"}}}},
		// The operator decodes the merged JSON into the struct the common settings
		// were rendered into (build.MergeDeep, build/build.go:383), and encoding/json
		// decodes a list element into the element already there: a key the zone's
		// element leaves out keeps the common element's value.
		{"a zone's list element keeps what the common one holds", &spec{Env: []env{{Name: "a", Value: "v"}}}, &spec{Env: []env{{Name: "z"}}}, spec{Env: []env{{Name: "z", Value: "v"}}}},
		{"an unset zone list keeps the common one", &spec{Env: []env{{Name: "a"}}}, &spec{}, spec{Env: []env{{Name: "a"}}}},
		{"a false the zone sets replaces a true", &spec{Flag: func() *bool { b := true; return &b }()}, &spec{Flag: &no}, spec{Flag: &no}},
		{"the zone name replaces the placeholder in common", &spec{Name: "pool-%ZONE%", Env: []env{{Value: "%ZONE%"}}}, &spec{}, spec{Name: "pool-east", Env: []env{{Value: "east"}}}},
		{"the placeholder stays in the zone's own text", &spec{}, &spec{Name: "%ZONE%"}, spec{Name: "%ZONE%"}},
		{"no zone spec", &spec{Name: "common"}, nil, spec{Name: "common"}},
		{"no common spec", nil, &spec{Name: "zone"}, spec{Name: "zone"}},
	} {
		got, err := vmDistributedMerge(tc.common, tc.zone, "east")
		if err != nil {
			t.Errorf("%s: %v", tc.name, err)
			continue
		}
		if g, w := vmDistJSON(*got), vmDistJSON(tc.want); g != w {
			t.Errorf("%s: got %s, want %s", tc.name, g, w)
		}
	}
	if _, err := vmDistributedMerge(&struct {
		Name string `json:"name"`
	}{"%ZONE%"}, nil, `a"b`); err == nil {
		t.Error("a zone name that breaks the text: want an error")
	}
}

// vmDistJSON renders a value as the JSON the merge reads it as.
func vmDistJSON(v any) string {
	raw, err := json.Marshal(v)
	if err != nil {
		return err.Error()
	}
	return string(raw)
}

// TestVLDistributed_Policy: the VictoriaLogs kind is held alike: the walk reaches
// each part, the effective spec of each zone is held, the vmauth is held where
// enabled, and no cluster-scoped object is created.
func TestVLDistributed_Policy(t *testing.T) {
	vlAuth := vmDistSection("vmauth")
	vlAuth["configReloaderImage"] = "registry.example/config-reloader:v1.0.0"
	vlAuth["configReloaderResources"] = map[string]any{"limits": map[string]any{"cpu": "100m", "memory": "64Mi"}}
	clean := map[string]any{
		"vmauth": map[string]any{"spec": vlAuth},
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
	apply := func(doc map[string]any, p oam.EnvironmentPolicy) error {
		return vmApply(t, &VLDistributedHandler{}, "vl-distributed", doc, p)
	}
	strict := vmDistStrict()
	if err := apply(clean, strict); err != nil {
		t.Fatalf("the clean document: %v", err)
	}
	bad := map[string]any{"repository": "evil.example/vlstorage", "tag": "v1"}
	vmWantRefusal(t, "a bad cluster image in zoneCommon", apply(vmDistSet(t, clean, "zoneCommon.vlcluster.spec.vlstorage.image", bad), strict), oam.RefusalRegistry, "vlstorage.image")
	vmWantRefusal(t, "a bad agent image in a zone", apply(vmDistSet(t, clean, "zones[1].vlagent.spec.image", bad), strict), oam.RefusalRegistry, "zones[1].vlagent.spec: image")
	two := int32(2)
	vmWantRefusal(t, "the agent's replicas", apply(vmDistSet(t, clean, "zoneCommon.vlagent.spec.replicaCount", 5), &vmDistPolicy{maxReplicas: &two}), oam.RefusalReplicaMaximum, "vlagent.spec: replicaCount")
	vmWantRefusal(t, "the agent's default resources", apply(vmDistSet(t, clean, "zoneCommon.vlagent.spec.resources", nil), &vmDistPolicy{maxCPU: "1"}), oam.RefusalResourceMaximum, "vlagent.spec: resources: cpu unset")
	vmWantRefusal(t, "a remote write header", apply(vmDistSet(t, clean, "zoneCommon.remoteWrite.headers", []any{"Authorization: Bearer s3cr3t"}), strict), oam.RefusalExplicitSecret, "zoneCommon.remoteWrite.headers")
	vmWantRefusal(t, "a remote write proxy URL", apply(vmDistSet(t, clean, "zones[0].remoteWrite.proxyURL", "http://u:s3cr3t@proxy.example"), strict), oam.RefusalExplicitSecret, "zones[0].remoteWrite.proxyURL")
	// The remote write names a Secret and no service account: no cluster object.
	secret := vmDistSet(t, clean, "zoneCommon.remoteWrite.bearerTokenSecret", map[string]any{"name": "tok", "key": "t"})
	if err := apply(secret, strict); err != nil {
		t.Errorf("a remote write Secret under a policy with no cluster-scoped object: %v", err)
	}
	disabled := vmDistSet(t, vmDistSet(t, clean, "vmauth.spec.image.repository", "evil.example/vmauth"), "vmauth.enabled", false)
	if err := apply(disabled, strict); err != nil {
		t.Errorf("a disabled vmauth: %v", err)
	}
	// Backend VLSingle: a zone with no spec still builds a VLSingle.
	single := vmDistSet(t, clean, "backendType", "VLSingle")
	vmWantRefusal(t, "a single-node zone with no spec", apply(single, &vmDistPolicy{allowed: []string{"registry.example"}}), oam.RefusalRegistry, "image.repository: unset")
}
