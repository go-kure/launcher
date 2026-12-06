package components

import (
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"

	vmv1 "github.com/go-kure/kure/pkg/kubernetes/victoriametrics/api/v1"

	"github.com/go-kure/launcher/pkg/oam"
)

// The nodes each pod kind of operator/v1 leaves open in its CRD
// (kind_api_sets_internal_test.go, apiSetKind.open): the pod's own Kubernetes
// types, which the CRD does not describe.
var vlPodOpen = []string{
	"affinity", "containers[]", "dnsConfig", "extraEnvs[]", "initContainers[]",
	"livenessProbe", "readinessProbe", "securityContext", "serviceSpec.spec",
	"startupProbe", "topologySpreadConstraints[]", "volumes[]",
}

// vlClusterOpen is a cluster kind's open nodes: those of each component
// section, its storage claims, and the load balancer's spec whole.
func vlClusterOpen(insert, sel, storage string) map[string]string {
	pod := append(slices.Clone(vlPodOpen), "serviceScrapeSpec")
	paths := []string{"requestsLoadBalancer.spec", insert + ".hpa", sel + ".hpa",
		storage + ".claimTemplates[]", storage + ".storage.volumeClaimTemplate"}
	for _, section := range []string{insert, sel, storage} {
		for _, path := range pod {
			paths = append(paths, section+"."+path)
		}
	}
	return vmOpen(paths...)
}

var (
	vlClusterOpenNodes = vlClusterOpen("vlinsert", "vlselect", "vlstorage")
	vtClusterOpenNodes = vlClusterOpen("insert", "select", "storage")
	vlAgentOpenNodes   = vmOpen(append([]string{"serviceScrapeSpec"}, vlPodOpen...)...)
	vlSingleOpenNodes  = vmOpen(append([]string{"serviceScrapeSpec"}, vlPodOpen...)...)
	vtSingleOpenNodes  = vmOpen(append([]string{"serviceScrapeSpec"}, vlPodOpen...)...)
	// The VTAgent CRD describes serviceScrapeSpec but for three TLS blocks.
	vtAgentOpenNodes = vmOpen(append([]string{
		"serviceScrapeSpec.endpoints[].oauth2.tls_config",
		"serviceScrapeSpec.endpoints[].vm_scrape_params.proxy_client_config.oauth2.tls_config",
		"serviceScrapeSpec.endpoints[].vm_scrape_params.proxy_client_config.tls_config",
	}, vlPodOpen...)...)
)

// vlHostPolicy is vmTestPolicy with host path volumes forbidden or allowed.
type vlHostPolicy struct {
	vmTestPolicy
	hostPaths bool
}

func (p *vlHostPolicy) AllowHostPathVolumes() bool { return p.hostPaths }

// vlCollector is a VLAgent with its log collector on and a named service account.
func vlCollector(extra, collector map[string]any) map[string]any {
	collector["enabled"] = true
	return with(map[string]any{
		"remoteWrite":        []any{map[string]any{"url": "http://vl.example:9428/insert"}},
		"serviceAccountName": "collector",
		"k8sCollector":       collector,
	}, extra)
}

// TestVLAgent_CollectorHostPaths: with its log collector on, the operator mounts
// the node's /var/log and /var/lib at the default logs path, and a node directory
// for the buffer where tmpDataPath is unset (operator v0.76.0,
// factory/vlagent/vlagent.go), none of which the spec's volumes show.
func TestVLAgent_CollectorHostPaths(t *testing.T) {
	h := &VLAgentHandler{}
	forbid, allow := &vlHostPolicy{}, &vlHostPolicy{hostPaths: true}
	own := map[string]any{"tmpDataPath": "/buffer"}
	for name, tc := range map[string]struct {
		props map[string]any
		want  string
	}{
		"the default logs path": {vlCollector(own, map[string]any{}), "/var/log and /var/lib"},
		"that path written":     {vlCollector(own, map[string]any{"logsPath": "/var/log/containers"}), "/var/log and /var/lib"},
		"no tmpDataPath":        {vlCollector(nil, map[string]any{"logsPath": "/logs"}), "set tmpDataPath"},
	} {
		err := vmApply(t, h, "vl-agent", tc.props, forbid)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err = %v, want a host path refusal naming %q", name, err, tc.want)
		}
		if err := vmApply(t, h, "vl-agent", tc.props, allow); err != nil {
			t.Errorf("%s, host paths allowed: %v", name, err)
		}
	}
	for name, props := range map[string]map[string]any{
		"its own paths": vlCollector(own, map[string]any{"logsPath": "/logs"}),
		"no collector": {"remoteWrite": []any{map[string]any{"url": "http://vl.example:9428/insert"}},
			"k8sCollector": map[string]any{"logsPath": "/var/log/containers"}},
	} {
		if err := vmApply(t, h, "vl-agent", props, forbid); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// TestVLAgent_ClusterRBAC: the operator creates a ClusterRole and a
// ClusterRoleBinding for a collecting VLAgent whose service account it owns
// (VLAgentSpec.CreatesClusterRBAC).
func TestVLAgent_ClusterRBAC(t *testing.T) {
	h := &VLAgentHandler{}
	namespaced := &vlHostPolicy{vmTestPolicy: vmTestPolicy{noCluster: true}, hostPaths: true}
	owned := vlCollector(nil, map[string]any{})
	delete(owned, "serviceAccountName")
	if err := vmApply(t, h, "vl-agent", owned, namespaced); err == nil || !strings.Contains(err.Error(), "ClusterRole") {
		t.Errorf("a collector with no service account: err = %v, want a refusal naming the ClusterRole", err)
	}
	if err := vmApply(t, h, "vl-agent", owned, &vlHostPolicy{hostPaths: true}); err != nil {
		t.Errorf("cluster-scoped objects allowed: %v", err)
	}
	for name, props := range map[string]map[string]any{
		"a named service account": vlCollector(nil, map[string]any{}),
		"no collector":            {"remoteWrite": []any{map[string]any{"url": "http://vl.example:9428/insert"}}},
	} {
		if err := vmApply(t, h, "vl-agent", props, namespaced); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// TestVMV1Kinds_NoExplicitSecrets: the walk reads the types of operator/v1, so a
// credential written below one of their own structs is refused.
func TestVMV1Kinds_NoExplicitSecrets(t *testing.T) {
	forbid := &vmTestPolicy{forbidSecrets: true}
	const credential = "https://user:hunter2@vl.example"
	for typ, h := range map[string]oam.ComponentHandler{"vl-agent": &VLAgentHandler{}, "vt-agent": &VTAgentHandler{}} {
		for name, write := range map[string]map[string]any{
			"url":             {"url": credential},
			"proxyURL":        {"url": "http://vl.example", "proxyURL": credential},
			"oauth2.tokenURL": {"url": "http://vl.example", "oauth2": map[string]any{"tokenURL": credential, "clientIDFile": "/id"}},
			"headers":         {"url": "http://vl.example", "headers": []any{"Authorization: Bearer hunter2"}},
		} {
			err := vmApply(t, h, typ, map[string]any{"remoteWrite": []any{write}}, forbid)
			if err == nil || !strings.Contains(err.Error(), "explicit secrets") || strings.Contains(err.Error(), "hunter2") {
				t.Errorf("%s remoteWrite[].%s: err = %v, want an explicit-secret refusal that does not quote it", typ, name, err)
			}
		}
	}
}

// TestVMV1Clusters_ImageTags: a section's image with no tag takes the section's
// componentVersion, else clusterVersion; the load balancer only its own
// (operator v0.76.0 build/defaults.go addVLClusterDefaults,
// addVTClusterDefaults).
func TestVMV1Clusters_ImageTags(t *testing.T) {
	image := map[string]any{"image": map[string]any{"repository": "reg.example/app"}}
	pinned := with(maps.Clone(image), map[string]any{"componentVersion": "v2.0.0"})
	for typ, tc := range map[string]struct {
		h             oam.ComponentHandler
		first, second string
	}{
		"vl-cluster": {&VLClusterHandler{}, "vlinsert", "vlstorage"},
		"vt-cluster": {&VTClusterHandler{}, "insert", "storage"},
	} {
		cfg, err := tc.h.ToApplicationConfig(&oam.Component{Name: "web", Type: typ, Properties: map[string]any{
			"clusterVersion":       "v1.0.0",
			tc.first:               maps.Clone(image),
			tc.second:              maps.Clone(pinned),
			"requestsLoadBalancer": map[string]any{"enabled": true, "spec": map[string]any{"image": map[string]any{"repository": "reg.example/lb", "tag": "v3.0.0"}}},
		}}, "default")
		if err != nil {
			t.Fatalf("%s: %v", typ, err)
		}
		var got []string
		for _, ref := range cfg.(oam.ImageReferenced).ImageReferences() {
			got = append(got, ref.Field+"="+ref.Reference)
		}
		slices.Sort(got)
		want := []string{
			"requestsLoadBalancer.spec.image=reg.example/lb:v3.0.0",
			tc.first + ".image=reg.example/app:v1.0.0",
			tc.second + ".image=reg.example/app:v2.0.0",
		}
		slices.Sort(want)
		if !slices.Equal(got, want) {
			t.Errorf("%s images = %v, want %v", typ, got, want)
		}
	}
}

// TestVMV1Kinds_WalkPlaces pins every place the walk of each kind reaches, so a
// field a version bump adds that the walk would reach fails here.
func TestVMV1Kinds_WalkPlaces(t *testing.T) {
	for typ, tc := range map[string]struct {
		spec reflect.Type
		want []string
	}{
		"VLAgent": {reflect.TypeFor[vmv1.VLAgentSpec](), []string{
			"claimTemplates[].spec: storage-maximum",
			"containers[]: container-capability,explicit-secret,privileged,registry",
			"containers[].resources: resource-maximum",
			"extraEnvs[]: explicit-secret",
			"initContainers[]: container-capability,explicit-secret,privileged,registry",
			"initContainers[].resources: resource-maximum",
			"license: explicit-secret",
			"livenessProbe: explicit-secret",
			"readinessProbe: explicit-secret",
			"remoteWrite[].headers: explicit-secret",
			"remoteWrite[].oauth2.tokenURL: explicit-secret",
			"remoteWrite[].proxyURL: explicit-secret",
			"remoteWrite[].url: explicit-secret",
			"resources: resource-maximum",
			"securityContext: container-capability,privileged",
			"serviceScrapeSpec.endpoints[].oauth2.proxy_url: explicit-secret",
			"serviceScrapeSpec.endpoints[].oauth2.token_url: explicit-secret",
			"serviceScrapeSpec.endpoints[].proxyURL: explicit-secret",
			"serviceScrapeSpec.endpoints[].vm_scrape_params.headers: explicit-secret",
			"serviceScrapeSpec.endpoints[].vm_scrape_params.proxy_client_config.oauth2.proxy_url: explicit-secret",
			"serviceScrapeSpec.endpoints[].vm_scrape_params.proxy_client_config.oauth2.token_url: explicit-secret",
			"startupProbe: explicit-secret",
			"storage.volumeClaimTemplate.spec: storage-maximum",
			"volumes[]: host-path,registry,storage-maximum",
		}},
		"VLCluster": {reflect.TypeFor[vmv1.VLClusterSpec](), []string{
			"license: explicit-secret",
			"requestsLoadBalancer.spec.containers[]: container-capability,explicit-secret,privileged,registry",
			"requestsLoadBalancer.spec.containers[].resources: resource-maximum",
			"requestsLoadBalancer.spec.extraEnvs[]: explicit-secret",
			"requestsLoadBalancer.spec.initContainers[]: container-capability,explicit-secret,privileged,registry",
			"requestsLoadBalancer.spec.initContainers[].resources: resource-maximum",
			"requestsLoadBalancer.spec.license: explicit-secret",
			"requestsLoadBalancer.spec.livenessProbe: explicit-secret",
			"requestsLoadBalancer.spec.readinessProbe: explicit-secret",
			"requestsLoadBalancer.spec.resources: resource-maximum",
			"requestsLoadBalancer.spec.securityContext: container-capability,privileged",
			"requestsLoadBalancer.spec.serviceScrapeSpec.endpoints[].oauth2.proxy_url: explicit-secret",
			"requestsLoadBalancer.spec.serviceScrapeSpec.endpoints[].oauth2.token_url: explicit-secret",
			"requestsLoadBalancer.spec.serviceScrapeSpec.endpoints[].proxyURL: explicit-secret",
			"requestsLoadBalancer.spec.serviceScrapeSpec.endpoints[].vm_scrape_params.headers: explicit-secret",
			"requestsLoadBalancer.spec.serviceScrapeSpec.endpoints[].vm_scrape_params.proxy_client_config.oauth2.proxy_url: explicit-secret",
			"requestsLoadBalancer.spec.serviceScrapeSpec.endpoints[].vm_scrape_params.proxy_client_config.oauth2.token_url: explicit-secret",
			"requestsLoadBalancer.spec.startupProbe: explicit-secret",
			"requestsLoadBalancer.spec.volumes[]: host-path,registry,storage-maximum",
			"vlinsert.containers[]: container-capability,explicit-secret,privileged,registry",
			"vlinsert.containers[].resources: resource-maximum",
			"vlinsert.extraEnvs[]: explicit-secret",
			"vlinsert.initContainers[]: container-capability,explicit-secret,privileged,registry",
			"vlinsert.initContainers[].resources: resource-maximum",
			"vlinsert.livenessProbe: explicit-secret",
			"vlinsert.readinessProbe: explicit-secret",
			"vlinsert.resources: resource-maximum",
			"vlinsert.securityContext: container-capability,privileged",
			"vlinsert.serviceScrapeSpec.endpoints[].oauth2.proxy_url: explicit-secret",
			"vlinsert.serviceScrapeSpec.endpoints[].oauth2.token_url: explicit-secret",
			"vlinsert.serviceScrapeSpec.endpoints[].proxyURL: explicit-secret",
			"vlinsert.serviceScrapeSpec.endpoints[].vm_scrape_params.headers: explicit-secret",
			"vlinsert.serviceScrapeSpec.endpoints[].vm_scrape_params.proxy_client_config.oauth2.proxy_url: explicit-secret",
			"vlinsert.serviceScrapeSpec.endpoints[].vm_scrape_params.proxy_client_config.oauth2.token_url: explicit-secret",
			"vlinsert.startupProbe: explicit-secret",
			"vlinsert.volumes[]: host-path,registry,storage-maximum",
			"vlselect.containers[]: container-capability,explicit-secret,privileged,registry",
			"vlselect.containers[].resources: resource-maximum",
			"vlselect.extraEnvs[]: explicit-secret",
			"vlselect.initContainers[]: container-capability,explicit-secret,privileged,registry",
			"vlselect.initContainers[].resources: resource-maximum",
			"vlselect.livenessProbe: explicit-secret",
			"vlselect.readinessProbe: explicit-secret",
			"vlselect.resources: resource-maximum",
			"vlselect.securityContext: container-capability,privileged",
			"vlselect.serviceScrapeSpec.endpoints[].oauth2.proxy_url: explicit-secret",
			"vlselect.serviceScrapeSpec.endpoints[].oauth2.token_url: explicit-secret",
			"vlselect.serviceScrapeSpec.endpoints[].proxyURL: explicit-secret",
			"vlselect.serviceScrapeSpec.endpoints[].vm_scrape_params.headers: explicit-secret",
			"vlselect.serviceScrapeSpec.endpoints[].vm_scrape_params.proxy_client_config.oauth2.proxy_url: explicit-secret",
			"vlselect.serviceScrapeSpec.endpoints[].vm_scrape_params.proxy_client_config.oauth2.token_url: explicit-secret",
			"vlselect.startupProbe: explicit-secret",
			"vlselect.volumes[]: host-path,registry,storage-maximum",
			"vlstorage.claimTemplates[].spec: storage-maximum",
			"vlstorage.containers[]: container-capability,explicit-secret,privileged,registry",
			"vlstorage.containers[].resources: resource-maximum",
			"vlstorage.extraEnvs[]: explicit-secret",
			"vlstorage.initContainers[]: container-capability,explicit-secret,privileged,registry",
			"vlstorage.initContainers[].resources: resource-maximum",
			"vlstorage.livenessProbe: explicit-secret",
			"vlstorage.readinessProbe: explicit-secret",
			"vlstorage.resources: resource-maximum",
			"vlstorage.securityContext: container-capability,privileged",
			"vlstorage.serviceScrapeSpec.endpoints[].oauth2.proxy_url: explicit-secret",
			"vlstorage.serviceScrapeSpec.endpoints[].oauth2.token_url: explicit-secret",
			"vlstorage.serviceScrapeSpec.endpoints[].proxyURL: explicit-secret",
			"vlstorage.serviceScrapeSpec.endpoints[].vm_scrape_params.headers: explicit-secret",
			"vlstorage.serviceScrapeSpec.endpoints[].vm_scrape_params.proxy_client_config.oauth2.proxy_url: explicit-secret",
			"vlstorage.serviceScrapeSpec.endpoints[].vm_scrape_params.proxy_client_config.oauth2.token_url: explicit-secret",
			"vlstorage.startupProbe: explicit-secret",
			"vlstorage.storage.volumeClaimTemplate.spec: storage-maximum",
			"vlstorage.volumes[]: host-path,registry,storage-maximum",
		}},
		"VTCluster": {reflect.TypeFor[vmv1.VTClusterSpec](), []string{
			"insert.containers[]: container-capability,explicit-secret,privileged,registry",
			"insert.containers[].resources: resource-maximum",
			"insert.extraEnvs[]: explicit-secret",
			"insert.initContainers[]: container-capability,explicit-secret,privileged,registry",
			"insert.initContainers[].resources: resource-maximum",
			"insert.livenessProbe: explicit-secret",
			"insert.readinessProbe: explicit-secret",
			"insert.resources: resource-maximum",
			"insert.securityContext: container-capability,privileged",
			"insert.serviceScrapeSpec.endpoints[].oauth2.proxy_url: explicit-secret",
			"insert.serviceScrapeSpec.endpoints[].oauth2.token_url: explicit-secret",
			"insert.serviceScrapeSpec.endpoints[].proxyURL: explicit-secret",
			"insert.serviceScrapeSpec.endpoints[].vm_scrape_params.headers: explicit-secret",
			"insert.serviceScrapeSpec.endpoints[].vm_scrape_params.proxy_client_config.oauth2.proxy_url: explicit-secret",
			"insert.serviceScrapeSpec.endpoints[].vm_scrape_params.proxy_client_config.oauth2.token_url: explicit-secret",
			"insert.startupProbe: explicit-secret",
			"insert.volumes[]: host-path,registry,storage-maximum",
			"requestsLoadBalancer.spec.containers[]: container-capability,explicit-secret,privileged,registry",
			"requestsLoadBalancer.spec.containers[].resources: resource-maximum",
			"requestsLoadBalancer.spec.extraEnvs[]: explicit-secret",
			"requestsLoadBalancer.spec.initContainers[]: container-capability,explicit-secret,privileged,registry",
			"requestsLoadBalancer.spec.initContainers[].resources: resource-maximum",
			"requestsLoadBalancer.spec.license: explicit-secret",
			"requestsLoadBalancer.spec.livenessProbe: explicit-secret",
			"requestsLoadBalancer.spec.readinessProbe: explicit-secret",
			"requestsLoadBalancer.spec.resources: resource-maximum",
			"requestsLoadBalancer.spec.securityContext: container-capability,privileged",
			"requestsLoadBalancer.spec.serviceScrapeSpec.endpoints[].oauth2.proxy_url: explicit-secret",
			"requestsLoadBalancer.spec.serviceScrapeSpec.endpoints[].oauth2.token_url: explicit-secret",
			"requestsLoadBalancer.spec.serviceScrapeSpec.endpoints[].proxyURL: explicit-secret",
			"requestsLoadBalancer.spec.serviceScrapeSpec.endpoints[].vm_scrape_params.headers: explicit-secret",
			"requestsLoadBalancer.spec.serviceScrapeSpec.endpoints[].vm_scrape_params.proxy_client_config.oauth2.proxy_url: explicit-secret",
			"requestsLoadBalancer.spec.serviceScrapeSpec.endpoints[].vm_scrape_params.proxy_client_config.oauth2.token_url: explicit-secret",
			"requestsLoadBalancer.spec.startupProbe: explicit-secret",
			"requestsLoadBalancer.spec.volumes[]: host-path,registry,storage-maximum",
			"select.containers[]: container-capability,explicit-secret,privileged,registry",
			"select.containers[].resources: resource-maximum",
			"select.extraEnvs[]: explicit-secret",
			"select.initContainers[]: container-capability,explicit-secret,privileged,registry",
			"select.initContainers[].resources: resource-maximum",
			"select.livenessProbe: explicit-secret",
			"select.readinessProbe: explicit-secret",
			"select.resources: resource-maximum",
			"select.securityContext: container-capability,privileged",
			"select.serviceScrapeSpec.endpoints[].oauth2.proxy_url: explicit-secret",
			"select.serviceScrapeSpec.endpoints[].oauth2.token_url: explicit-secret",
			"select.serviceScrapeSpec.endpoints[].proxyURL: explicit-secret",
			"select.serviceScrapeSpec.endpoints[].vm_scrape_params.headers: explicit-secret",
			"select.serviceScrapeSpec.endpoints[].vm_scrape_params.proxy_client_config.oauth2.proxy_url: explicit-secret",
			"select.serviceScrapeSpec.endpoints[].vm_scrape_params.proxy_client_config.oauth2.token_url: explicit-secret",
			"select.startupProbe: explicit-secret",
			"select.volumes[]: host-path,registry,storage-maximum",
			"storage.claimTemplates[].spec: storage-maximum",
			"storage.containers[]: container-capability,explicit-secret,privileged,registry",
			"storage.containers[].resources: resource-maximum",
			"storage.extraEnvs[]: explicit-secret",
			"storage.initContainers[]: container-capability,explicit-secret,privileged,registry",
			"storage.initContainers[].resources: resource-maximum",
			"storage.livenessProbe: explicit-secret",
			"storage.readinessProbe: explicit-secret",
			"storage.resources: resource-maximum",
			"storage.securityContext: container-capability,privileged",
			"storage.serviceScrapeSpec.endpoints[].oauth2.proxy_url: explicit-secret",
			"storage.serviceScrapeSpec.endpoints[].oauth2.token_url: explicit-secret",
			"storage.serviceScrapeSpec.endpoints[].proxyURL: explicit-secret",
			"storage.serviceScrapeSpec.endpoints[].vm_scrape_params.headers: explicit-secret",
			"storage.serviceScrapeSpec.endpoints[].vm_scrape_params.proxy_client_config.oauth2.proxy_url: explicit-secret",
			"storage.serviceScrapeSpec.endpoints[].vm_scrape_params.proxy_client_config.oauth2.token_url: explicit-secret",
			"storage.startupProbe: explicit-secret",
			"storage.storage.volumeClaimTemplate.spec: storage-maximum",
			"storage.volumes[]: host-path,registry,storage-maximum",
		}},
		"VLSingle": {reflect.TypeFor[vmv1.VLSingleSpec](), []string{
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
			"serviceScrapeSpec.endpoints[].oauth2.proxy_url: explicit-secret",
			"serviceScrapeSpec.endpoints[].oauth2.token_url: explicit-secret",
			"serviceScrapeSpec.endpoints[].proxyURL: explicit-secret",
			"serviceScrapeSpec.endpoints[].vm_scrape_params.headers: explicit-secret",
			"serviceScrapeSpec.endpoints[].vm_scrape_params.proxy_client_config.oauth2.proxy_url: explicit-secret",
			"serviceScrapeSpec.endpoints[].vm_scrape_params.proxy_client_config.oauth2.token_url: explicit-secret",
			"startupProbe: explicit-secret",
			"storage: storage-maximum",
			"volumes[]: host-path,registry,storage-maximum",
		}},
		"VTAgent": {reflect.TypeFor[vmv1.VTAgentSpec](), []string{
			"claimTemplates[].spec: storage-maximum",
			"containers[]: container-capability,explicit-secret,privileged,registry",
			"containers[].resources: resource-maximum",
			"extraEnvs[]: explicit-secret",
			"initContainers[]: container-capability,explicit-secret,privileged,registry",
			"initContainers[].resources: resource-maximum",
			"livenessProbe: explicit-secret",
			"readinessProbe: explicit-secret",
			"remoteWrite[].headers: explicit-secret",
			"remoteWrite[].oauth2.tokenURL: explicit-secret",
			"remoteWrite[].proxyURL: explicit-secret",
			"remoteWrite[].url: explicit-secret",
			"resources: resource-maximum",
			"securityContext: container-capability,privileged",
			"serviceScrapeSpec.endpoints[].oauth2.proxy_url: explicit-secret",
			"serviceScrapeSpec.endpoints[].oauth2.token_url: explicit-secret",
			"serviceScrapeSpec.endpoints[].proxyURL: explicit-secret",
			"serviceScrapeSpec.endpoints[].vm_scrape_params.headers: explicit-secret",
			"serviceScrapeSpec.endpoints[].vm_scrape_params.proxy_client_config.oauth2.proxy_url: explicit-secret",
			"serviceScrapeSpec.endpoints[].vm_scrape_params.proxy_client_config.oauth2.token_url: explicit-secret",
			"startupProbe: explicit-secret",
			"storage.volumeClaimTemplate.spec: storage-maximum",
			"volumes[]: host-path,registry,storage-maximum",
		}},
		"VTSingle": {reflect.TypeFor[vmv1.VTSingleSpec](), []string{
			"containers[]: container-capability,explicit-secret,privileged,registry",
			"containers[].resources: resource-maximum",
			"extraEnvs[]: explicit-secret",
			"initContainers[]: container-capability,explicit-secret,privileged,registry",
			"initContainers[].resources: resource-maximum",
			"livenessProbe: explicit-secret",
			"readinessProbe: explicit-secret",
			"resources: resource-maximum",
			"securityContext: container-capability,privileged",
			"serviceScrapeSpec.endpoints[].oauth2.proxy_url: explicit-secret",
			"serviceScrapeSpec.endpoints[].oauth2.token_url: explicit-secret",
			"serviceScrapeSpec.endpoints[].proxyURL: explicit-secret",
			"serviceScrapeSpec.endpoints[].vm_scrape_params.headers: explicit-secret",
			"serviceScrapeSpec.endpoints[].vm_scrape_params.proxy_client_config.oauth2.proxy_url: explicit-secret",
			"serviceScrapeSpec.endpoints[].vm_scrape_params.proxy_client_config.oauth2.token_url: explicit-secret",
			"startupProbe: explicit-secret",
			"storage: storage-maximum",
			"volumes[]: host-path,registry,storage-maximum",
		}},
	} {
		if got := vmWalkPlaces(tc.spec); !slices.Equal(got, tc.want) {
			t.Errorf("%s walk places:\n%s", typ, strings.Join(got, "\n"))
		}
	}
}
