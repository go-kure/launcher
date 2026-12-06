package components

import (
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	vmv1beta1 "github.com/go-kure/kure/pkg/kubernetes/victoriametrics/api/v1beta1"

	"github.com/go-kure/launcher/pkg/oam"
)

// TestVMAuth_ExplicitSecrets: each credential written into a VMAuth is refused
// under a policy that forbids explicit secrets, without quoting it, and passes
// where the policy allows them. url_prefix is a backend URL, and extraRules of
// the HTTPRoute is free JSON.
func TestVMAuth_ExplicitSecrets(t *testing.T) {
	h := &VMAuthHandler{}
	credentialURL := "http://user:" + vmSecretProbe + "@vm.example:8428"
	paths := []any{"/select/.*"}
	for _, tc := range []struct {
		name  string
		props map[string]any
		want  string
	}{
		{"a url_prefix of an unauthorized rule",
			map[string]any{"unauthorizedAccessConfig": []any{map[string]any{"src_paths": paths, "url_prefix": credentialURL}}}, "url_prefix"},
		{"a url_prefix list of the unauthorized user",
			map[string]any{"unauthorizedUserAccessSpec": map[string]any{"url_prefix": []any{"http://vm.example", credentialURL}}}, "url_prefix"},
		{"a url_prefix of a url_map entry",
			map[string]any{"unauthorizedUserAccessSpec": map[string]any{"url_map": []any{map[string]any{"src_paths": paths, "url_prefix": credentialURL}}}}, "url_prefix"},
		{"an HTTPRoute extra rule",
			map[string]any{"httpRoute": map[string]any{"extraRules": []any{map[string]any{"backendRefs": []any{map[string]any{"name": credentialURL}}}}}}, "extraRules[0]"},
		{"a default URL", map[string]any{"default_url": []any{credentialURL}}, "default_url"},
		{"a static target", map[string]any{"defaultTargetRefs": []any{map[string]any{"static": map[string]any{"url": credentialURL}, "paths": paths}}}, "static.url"},
		{"a request header", map[string]any{"headers": []any{"Authorization: Bearer " + vmSecretProbe}}, "headers"},
		// vmauth takes all that follows the first colon as the value, "^^" and
		// all, so this is no removal.
		{"a header value that starts with the list separator", map[string]any{"headers": []any{"Authorization: ^^" + vmSecretProbe}}, "headers"},
		{"a response header", map[string]any{"response_headers": []any{"Authorization: Bearer " + vmSecretProbe}}, "response_headers"},
		{"a source header match",
			map[string]any{"unauthorizedAccessConfig": []any{map[string]any{"src_paths": paths, "url_prefix": "http://vm.example",
				"src_headers": []any{"Authorization: Bearer " + vmSecretProbe}}}}, "src_headers"},
		{"a header modifier of an extra rule",
			map[string]any{"httpRoute": map[string]any{"extraRules": []any{map[string]any{"filters": []any{map[string]any{
				"type": "RequestHeaderModifier", "requestHeaderModifier": map[string]any{
					"set": []any{map[string]any{"name": "Authorization", "value": "Bearer " + vmSecretProbe}}}}}}}}}, "extraRules[0]"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := vmApply(t, h, "vm-auth", tc.props, &vmTestPolicy{forbidSecrets: true})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want a refusal naming %q", err, tc.want)
			}
			if strings.Contains(err.Error(), vmSecretProbe) {
				t.Errorf("the refusal quotes the credential: %v", err)
			}
			if err := vmApply(t, h, "vm-auth", tc.props, &vmTestPolicy{}); err != nil {
				t.Errorf("where explicit secrets are allowed: %v", err)
			}
		})
	}
}

// TestVMAuth_AccessLogHeaderNames: access_log.headers names the request headers
// to log and holds no value, so a credential header named there passes.
func TestVMAuth_AccessLogHeaderNames(t *testing.T) {
	props := map[string]any{"access_log": map[string]any{"headers": []any{"Authorization"}}}
	if err := vmApply(t, &VMAuthHandler{}, "vm-auth", props, &vmTestPolicy{forbidSecrets: true}); err != nil {
		t.Errorf("a header name to log: %v", err)
	}
}

// TestVMAuth_HeaderRemovalPasses: a header written with no value removes it
// from what vmauth forwards, and holds no credential.
func TestVMAuth_HeaderRemovalPasses(t *testing.T) {
	for _, props := range []map[string]any{
		{"headers": []any{"Authorization:"}},
		{"response_headers": []any{"Proxy-Authorization:"}},
		{"unauthorizedUserAccessSpec": map[string]any{"url_prefix": "http://vm.example", "headers": []any{"Authorization: "}}},
	} {
		if err := vmApply(t, &VMAuthHandler{}, "vm-auth", props, &vmTestPolicy{forbidSecrets: true}); err != nil {
			t.Errorf("%v: %v", props, err)
		}
	}
}

// vmRouteRules is the props of a VMAuth whose HTTPRoute has one extra rule.
func vmRouteRules(rule map[string]any) map[string]any {
	return map[string]any{"httpRoute": map[string]any{"extraRules": []any{rule}}}
}

// vmMatch is an extra rule with one match, which holds the given list of
// entries (headers or queryParams).
func vmMatch(list string, entry map[string]any) map[string]any {
	return map[string]any{"matches": []any{map[string]any{list: []any{entry}}}}
}

// TestVMAuth_AuthorizationMatchesHoldNoCredential (go-kure/launcher#1881): in an
// extra rule of the HTTPRoute, a header or query match of type RegularExpression
// whose value is a pattern with an open-ended part holds no credential, so it
// passes. A match that names the value itself does hold one, and stays refused:
// an Exact match, one with no type (Exact is the default), one of an unknown
// type, and a pattern that matches a few written texts (a literal, anchored or
// not, escaped or not; an alternation; an optional part; a bounded repeat). The
// same match anywhere but at rules[].matches[] is read as before.
func TestVMAuth_AuthorizationMatchesHoldNoCredential(t *testing.T) {
	probe := "Bearer " + vmSecretProbe
	named := func(name, typ, value string) map[string]any {
		entry := map[string]any{"name": name, "value": value}
		if typ != "" {
			entry["type"] = typ
		}
		return entry
	}
	for _, tc := range []struct {
		name    string
		rule    map[string]any
		refused bool
	}{
		{"a regex header match", vmMatch("headers", named("Authorization", "RegularExpression", "^Bearer .+")), false},
		{"a regex header match of Proxy-Authorization", vmMatch("headers", named("proxy-authorization", "RegularExpression", "Basic [A-Za-z0-9+/=]+")), false},
		// A class under (?i) holds both case forms of its letters (the README says so).
		{"a case-insensitive regex header match with a class", vmMatch("headers", named("Authorization", "RegularExpression", "(?i)^Bearer s3cr3t[a-p]{2}$")), false},
		{"a regex header match with an open-ended part next to a literal", vmMatch("headers", named("Authorization", "RegularExpression", "^Bearer abc.*")), false},
		// A pattern that matches a finite set of written texts holds them.
		{"a regex header match of two texts", vmMatch("headers", named("Authorization", "RegularExpression", "^"+probe+"(a|b)$")), true},
		{"a regex header match of two written alternatives", vmMatch("headers", named("Authorization", "RegularExpression", "^Bearer (abc|abd)$")), true},
		{"a regex header match with an optional part", vmMatch("headers", named("Authorization", "RegularExpression", "^"+probe+"x?$")), true},
		{"a regex header match with a bounded repeat of a literal", vmMatch("headers", named("Authorization", "RegularExpression", "^Bearer (abc){2}$")), true},
		{"a regex query match", vmMatch("queryParams", named("Authorization", "RegularExpression", "^[a-z]{8}$")), false},
		{"an Exact header match", vmMatch("headers", named("Authorization", "Exact", probe)), true},
		{"a header match with no type", vmMatch("headers", named("Authorization", "", probe)), true},
		{"a header match of an unknown type", vmMatch("headers", named("Authorization", "exact", probe)), true},
		// An Exact value is the text itself, whatever characters it holds.
		{"an Exact header match whose value looks like a pattern", vmMatch("headers", named("Authorization", "Exact", "Bearer "+vmSecretProbe+".+")), true},
		{"a header match with no type whose value looks like a pattern", vmMatch("headers", named("Authorization", "", "^Bearer .+")), true},
		{"a header match of an unknown type whose value looks like a pattern", vmMatch("headers", named("Authorization", "exact", "^Bearer .+")), true},
		{"an Exact query match whose value looks like a pattern", vmMatch("queryParams", named("Authorization", "Exact", "[a-z]+"+vmSecretProbe)), true},
		{"an Exact query match", vmMatch("queryParams", named("Authorization", "Exact", probe)), true},
		{"a query match with no type", vmMatch("queryParams", named("Authorization", "", probe)), true},
		{"a regex header match that is a plain literal", vmMatch("headers", named("Authorization", "RegularExpression", probe)), true},
		{"a regex header match that is an anchored literal", vmMatch("headers", named("Authorization", "RegularExpression", "^"+probe+"$")), true},
		{"a regex header match that is an escaped literal", vmMatch("headers", named("Authorization", "RegularExpression", `^s3cr3t\.probe\+$`)), true},
		{"a regex header match that is a case-insensitive literal", vmMatch("headers", named("Authorization", "RegularExpression", "(?i)^"+probe+"$")), true},
		{"a regex query match that is a literal", vmMatch("queryParams", named("Authorization", "RegularExpression", "^"+probe+"$")), true},
		// The choices of a repeated optional part are not distinct texts: these
		// match ten texts and one text.
		{"a regex header match of repeated optional parts", vmMatch("headers", named("Authorization", "RegularExpression", "^Bearer "+vmSecretProbe+"(a?){9}$")), true},
		{"a regex header match of repeated empty optional parts", vmMatch("headers", named("Authorization", "RegularExpression", "^Bearer "+vmSecretProbe+"(()?){9}$")), true},
		// A pattern the Go parser cannot read may be one text on another dialect.
		{"a regex header match with an atomic group", vmMatch("headers", named("Authorization", "RegularExpression", "^(?>"+probe+")$")), true},
		{"a regex header match with a lookahead and an open part", vmMatch("headers", named("Authorization", "RegularExpression", "^Bearer (?=a).+")), true},
		{"a regex header match that is not a regex", vmMatch("headers", named("Authorization", "RegularExpression", probe+"(")), true},
		// Only the match's own value is exempt: what its entry holds below stays read.
		// The operator may decode extraRules with encoding/json, which matches the keys
		// of an entry in any case: a key that differs in case only is read as the same.
		{"a value written under another case beside a deleted value", vmMatch("headers", map[string]any{"type": "RegularExpression", "name": "Authorization", "value": ".*", "Value": probe}), true},
		{"a name and a value written in upper case", map[string]any{"filters": []any{map[string]any{"type": "RequestHeaderModifier",
			"requestHeaderModifier": map[string]any{"set": []any{map[string]any{"NAME": "Authorization", "VALUE": probe}}}}}}, true},
		{"a name written under another case and a value", vmMatch("headers", map[string]any{"type": "Exact", "Name": "Authorization", "value": probe}), true},
		{"a credential nested in a regex match", vmMatch("headers", map[string]any{"type": "RegularExpression", "name": "X-Id", "value": ".*",
			"extra": named("Authorization", "", probe)}), true},
		{"a header modifier that sets it", map[string]any{"filters": []any{map[string]any{"type": "RequestHeaderModifier",
			"requestHeaderModifier": map[string]any{"set": []any{named("Authorization", "", probe)}}}}}, true},
		{"a header modifier that adds it", map[string]any{"filters": []any{map[string]any{"type": "RequestHeaderModifier",
			"requestHeaderModifier": map[string]any{"add": []any{named("authorization", "", probe)}}}}}, true},
		{"a response header modifier", map[string]any{"filters": []any{map[string]any{"type": "ResponseHeaderModifier",
			"responseHeaderModifier": map[string]any{"set": []any{named("Proxy-Authorization", "", probe)}}}}}, true},
		{"a header modifier of a backend reference", map[string]any{"backendRefs": []any{map[string]any{"name": "svc", "filters": []any{map[string]any{
			"type": "RequestHeaderModifier", "requestHeaderModifier": map[string]any{"set": []any{named("Authorization", "", probe)}}}}}}}, true},
		{"an entry under a key the check does not know", map[string]any{"futureFilter": map[string]any{"set": []any{named("Authorization", "", probe)}}}, true},
		{"a regex query match under a filter", map[string]any{"filters": []any{map[string]any{"queryParams": []any{named("Authorization", "RegularExpression", "^[a-z]+$")}}}}, true},
		{"a regex header match under a backend reference", map[string]any{"backendRefs": []any{map[string]any{"name": "svc", "headers": []any{named("Authorization", "RegularExpression", "^[a-z]+$")}}}}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := vmApply(t, &VMAuthHandler{}, "vm-auth", vmRouteRules(tc.rule), &vmTestPolicy{forbidSecrets: true})
			if !tc.refused {
				if err != nil {
					t.Fatalf("err = %v, want the rule to pass", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), "extraRules[0]") {
				t.Fatalf("err = %v, want a refusal naming extraRules[0]", err)
			}
			if strings.Contains(err.Error(), vmSecretProbe) {
				t.Errorf("the refusal quotes the credential: %v", err)
			}
			if err := vmApply(t, &VMAuthHandler{}, "vm-auth", vmRouteRules(tc.rule), &vmTestPolicy{}); err != nil {
				t.Errorf("where explicit secrets are allowed: %v", err)
			}
		})
	}
}

// TestVMRegexOpenEnded_IsBounded (go-kure/launcher#1881): a short pattern can
// stand for very long texts (a repeat of 1000), and 256 of them are rebuilt at
// each step of a concatenation. The enumeration gives up past a byte budget and
// the pattern is not read as open-ended, so it is refused, in bounded time. A
// pattern that is open-ended by its first part passes without being enumerated.
func TestVMRegexOpenEnded_IsBounded(t *testing.T) {
	long := `[\x00-\xff]` + strings.Repeat("(?:aaaaaaaaaa){1000}", 3)
	for _, tc := range []struct {
		name, pattern string
		want          bool
	}{
		{"a class of 256 texts and long repeats", long, false},
		{"a longest header value of such repeats", `[\x00-\xff]` + strings.Repeat("(?:aaaaaaaaaa){1000}", 200), false},
		// One text of 600 KB: it parses (a repeat of a repeat does not) and reaches the byte budget.
		{"a long single text", "(?:" + strings.Repeat("a", 600) + "){1000}", false},
		// A part that costs a lot to enumerate and ends with a class that matches nothing,
		// under ? and a repeat: each copy is enumerated again, so the work is bounded for
		// the whole call, not for a step.
		{"a costly part repeated under an optional group", "(?:(?:[\\x00-\\x7f]" + strings.Repeat("a", 500) + strings.Repeat("^", 2800) + `[^\x00-\x{10FFFF}])?){800}`, false},
		{"an open part first", ".*" + strings.Repeat("(?:aaaaaaaaaa){1000}", 3), true},
		// The README names it: a long part before an open part is refused.
		{"an open part after a long part", `[\x00-\xff](?:aaaaaaaaaa){1000}.*`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			start := time.Now()
			if got := vmRegexOpenEnded(tc.pattern); got != tc.want {
				t.Errorf("vmRegexOpenEnded = %v, want %v", got, tc.want)
			}
			if took := time.Since(start); took > 2*time.Second {
				t.Errorf("took %v, want a bounded time", took)
			}
		})
	}
}

// TestVMAuth_HeaderElementIsReadOnceAtTheFirstColon (go-kure/launcher#1881):
// vmauth takes the name of a header up to the first colon and all that follows
// as its value, so "^^" in an element is part of the value, never a separator:
// an element that names another header after "^^" names one header only. The
// operator joins the header lists of its other kinds with "^^", so there it still
// separates two headers.
func TestVMAuth_HeaderElementIsReadOnceAtTheFirstColon(t *testing.T) {
	paths := []any{"/select/.*"}
	inEach := func(element string) []map[string]any {
		return []map[string]any{
			{"headers": []any{element}},
			{"response_headers": []any{element}},
			{"unauthorizedUserAccessSpec": map[string]any{"url_prefix": "http://vm.example", "headers": []any{element}}},
			{"unauthorizedUserAccessSpec": map[string]any{"url_map": []any{map[string]any{"src_paths": paths, "url_prefix": "http://vm.example", "response_headers": []any{element}}}}},
			{"unauthorizedAccessConfig": []any{map[string]any{"src_paths": paths, "url_prefix": "http://vm.example", "src_headers": []any{element}}}},
		}
	}
	for _, tc := range []struct {
		element string
		refused bool
	}{
		{"X-Note: ^^Authorization:", false},
		{"X-Note:^^Proxy-Authorization:", false},
		{"X-Note: a:Authorization: b", false},
		{"Authorization:", false},
		{"Authorization: Bearer " + vmSecretProbe, true},
		{"Authorization: ^^" + vmSecretProbe, true},
		{"Proxy-Authorization:^^", true},
		{"authorization: x^^X-Note: y", true},
	} {
		for _, props := range inEach(tc.element) {
			err := vmApply(t, &VMAuthHandler{}, "vm-auth", props, &vmTestPolicy{forbidSecrets: true})
			if tc.refused != (err != nil) {
				t.Errorf("%q in %v: err = %v, want refused = %v", tc.element, props, err, tc.refused)
			}
			if err != nil && strings.Contains(err.Error(), vmSecretProbe) {
				t.Errorf("%q: the refusal quotes the credential: %v", tc.element, err)
			}
		}
	}
	// The list of a kind that is not a VMAuth is joined with "^^" by the operator.
	agent := map[string]any{"remoteWrite": []any{map[string]any{"url": "http://vm.example:8428/api/v1/write", "headers": []any{"X-Note: ^^Authorization: Bearer " + vmSecretProbe}}}}
	err := vmApply(t, &VMAgentHandler{}, "vm-agent", agent, &vmTestPolicy{forbidSecrets: true})
	if err == nil || strings.Contains(err.Error(), vmSecretProbe) {
		t.Errorf("a second header after \"^^\" in a VMAgent list: err = %v, want a refusal that does not quote it", err)
	}
}

// TestVMCluster_DisabledBalancer: a load balancer that is not enabled starts no
// pod, so no pod rule holds its spec; a credential written there is still one.
func TestVMCluster_DisabledBalancer(t *testing.T) {
	balancer := func(spec map[string]any) map[string]any {
		return map[string]any{"requestsLoadBalancer": map[string]any{"enabled": false, "spec": spec}}
	}
	over := balancer(map[string]any{
		"resources":       map[string]any{"limits": map[string]any{"cpu": "8"}},
		"securityContext": map[string]any{"privileged": true},
		"containers":      []any{map[string]any{"name": "c", "image": "other.example/c:v1"}},
		"volumes":         []any{map[string]any{"name": "h", "hostPath": map[string]any{"path": "/data"}}},
	})
	if err := vmApply(t, &VMClusterHandler{}, "vm-cluster", over, &vmTestPolicy{maxCPU: "1", allowed: []string{"registry.example"}}); err != nil {
		t.Errorf("a disabled load balancer: %v", err)
	}
	secret := balancer(map[string]any{"license": map[string]any{"key": vmSecretProbe}})
	err := vmApply(t, &VMClusterHandler{}, "vm-cluster", secret, &vmTestPolicy{forbidSecrets: true})
	if err == nil || strings.Contains(err.Error(), vmSecretProbe) {
		t.Errorf("a credential in a disabled load balancer: err = %v, want a refusal that does not quote it", err)
	}
}

// vmOneReplicaPolicy bounds the replicas.
type vmOneReplicaPolicy struct{ oam.NoopPolicy }

func (*vmOneReplicaPolicy) MaxReplicas() *int32    { n := int32(3); return &n }
func (*vmOneReplicaPolicy) MaxStorageSize() string { return "10Gi" }

// TestVMCluster_SectionBounds: each pod section is held on its own, and the load
// balancer only where it is enabled.
func TestVMCluster_SectionBounds(t *testing.T) {
	h := &VMClusterHandler{}
	allowlist := &vmTestPolicy{allowed: []string{"registry.example"}}
	image := map[string]any{"repository": "registry.example/vm", "tag": "v1"}
	for _, section := range []string{"vmstorage", "vmselect", "vminsert"} {
		for _, tc := range []struct {
			name   string
			body   map[string]any
			policy oam.Policy
			want   string
		}{
			{"replicas", map[string]any{"replicaCount": 5}, &vmOneReplicaPolicy{}, section + ".replicaCount"},
			{"hpa", map[string]any{"hpa": map[string]any{"maxReplicas": 9}}, &vmOneReplicaPolicy{}, "hpa.maxReplicas"},
			{"host network", map[string]any{"hostNetwork": true}, &vmOneReplicaPolicy{}, section},
			{"vpa", map[string]any{"vpa": map[string]any{}}, &vmTestPolicy{maxCPU: "1"}, "vpa"},
			{"the image left to the operator", map[string]any{}, allowlist, section + ".image.repository"},
		} {
			err := vmApply(t, h, "vm-cluster", map[string]any{section: tc.body}, tc.policy)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("%s %s: err = %v, want a refusal naming %q", section, tc.name, err, tc.want)
			}
		}
		if err := vmApply(t, h, "vm-cluster", map[string]any{section: map[string]any{"image": image}}, allowlist); err != nil {
			t.Errorf("%s with an allowed image: %v", section, err)
		}
	}
	balancer := func(enabled bool) map[string]any {
		return map[string]any{"requestsLoadBalancer": map[string]any{"enabled": enabled, "spec": map[string]any{"replicaCount": 5}}}
	}
	err := vmApply(t, h, "vm-cluster", balancer(true), &vmOneReplicaPolicy{})
	if err == nil || !strings.Contains(err.Error(), "requestsLoadBalancer.spec.replicaCount") {
		t.Errorf("an enabled load balancer: err = %v, want a replica refusal", err)
	}
	if err := vmApply(t, h, "vm-cluster", balancer(false), &vmOneReplicaPolicy{}); err != nil {
		t.Errorf("a load balancer that is not enabled: %v", err)
	}
}

// TestVMCluster_ImageTags: an image that names no tag takes the section's
// componentVersion, else clusterVersion, and the load balancer only its own.
func TestVMCluster_ImageTags(t *testing.T) {
	image := vmv1beta1.CommonAppsParams{Image: vmv1beta1.Image{Repository: "registry.example/vm"}}
	spec := &vmv1beta1.VMClusterSpec{
		ClusterVersion: "v1",
		VMStorage:      &vmv1beta1.VMStorage{CommonAppsParams: image},
		VMSelect:       &vmv1beta1.VMSelect{CommonAppsParams: image, ComponentVersion: "v2"},
		RequestsLoadBalancer: vmv1beta1.VMAuthLoadBalancer{Enabled: true,
			Spec: vmv1beta1.VMAuthLoadBalancerSpec{CommonAppsParams: image}},
	}
	var got []string
	for _, im := range vmClusterImages(spec) {
		got = append(got, im.field+"="+im.ref)
	}
	want := []string{
		"vmstorage.image=registry.example/vm:v1",
		"vmselect.image=registry.example/vm:v2",
		"requestsLoadBalancer.spec.image=" + vmv1beta1.Image{Repository: "registry.example/vm"}.Reference(),
	}
	if !slices.Equal(got, want) {
		t.Errorf("images = %v, want %v", got, want)
	}
}

// TestVMCluster_SelectClaimTemplates: what the API server drops is refused.
func TestVMCluster_SelectClaimTemplates(t *testing.T) {
	props := map[string]any{"vmselect": map[string]any{"claimTemplates": []any{map[string]any{"metadata": map[string]any{"name": "c"}}}}}
	_, err := (&VMClusterHandler{}).ToApplicationConfig(&oam.Component{Name: "web", Type: "vm-cluster", Properties: props}, "default")
	if err == nil || !strings.Contains(err.Error(), "vmselect.claimTemplates") {
		t.Errorf("err = %v, want a refusal of vmselect.claimTemplates", err)
	}
}

func TestVMAuthCluster_WalkPlaces(t *testing.T) {
	got := vmWalkPlaces(reflect.TypeFor[vmv1beta1.VMAuthSpec]())
	if !slices.Equal(got, vmAuthPlaces) {
		t.Errorf("places of a VMAuth:\n%s", strings.Join(got, "\n"))
	}
	got = vmWalkPlaces(reflect.TypeFor[vmv1beta1.VMClusterSpec]())
	if !slices.Equal(got, vmClusterPlaces) {
		t.Errorf("places of a VMCluster:\n%s", strings.Join(got, "\n"))
	}
}

var vmAuthPlaces = []string{
	"configReloaderResources: resource-maximum",
	"containers[]: container-capability,explicit-secret,privileged,registry",
	"containers[].resources: resource-maximum",
	"defaultTargetRefs[].headers: explicit-secret",
	"defaultTargetRefs[].response_headers: explicit-secret",
	"defaultTargetRefs[].src_headers: explicit-secret",
	"defaultTargetRefs[].static.url: explicit-secret",
	"extraEnvs[]: explicit-secret",
	"headers: explicit-secret",
	"httpRoute: explicit-secret",
	"ingress.host: explicit-secret",
	"initContainers[]: container-capability,explicit-secret,privileged,registry",
	"initContainers[].resources: resource-maximum",
	"license: explicit-secret",
	"livenessProbe: explicit-secret",
	"readinessProbe: explicit-secret",
	"resources: resource-maximum",
	"response_headers: explicit-secret",
	"securityContext: container-capability,privileged",
	"serviceScrapeSpec.endpoints[].oauth2.proxy_url: explicit-secret",
	"serviceScrapeSpec.endpoints[].oauth2.token_url: explicit-secret",
	"serviceScrapeSpec.endpoints[].proxyURL: explicit-secret",
	"serviceScrapeSpec.endpoints[].vm_scrape_params.headers: explicit-secret",
	"serviceScrapeSpec.endpoints[].vm_scrape_params.proxy_client_config.oauth2.proxy_url: explicit-secret",
	"serviceScrapeSpec.endpoints[].vm_scrape_params.proxy_client_config.oauth2.token_url: explicit-secret",
	"startupProbe: explicit-secret",
	"unauthorizedAccessConfig[].headers: explicit-secret",
	"unauthorizedAccessConfig[].response_headers: explicit-secret",
	"unauthorizedAccessConfig[].src_headers: explicit-secret",
	"unauthorizedAccessConfig[].url_prefix: explicit-secret",
	"unauthorizedUserAccessSpec.headers: explicit-secret",
	"unauthorizedUserAccessSpec.response_headers: explicit-secret",
	"unauthorizedUserAccessSpec.targetRefs[].headers: explicit-secret",
	"unauthorizedUserAccessSpec.targetRefs[].response_headers: explicit-secret",
	"unauthorizedUserAccessSpec.targetRefs[].src_headers: explicit-secret",
	"unauthorizedUserAccessSpec.targetRefs[].static.url: explicit-secret",
	"unauthorizedUserAccessSpec.url_map[].headers: explicit-secret",
	"unauthorizedUserAccessSpec.url_map[].response_headers: explicit-secret",
	"unauthorizedUserAccessSpec.url_map[].src_headers: explicit-secret",
	"unauthorizedUserAccessSpec.url_map[].url_prefix: explicit-secret",
	"unauthorizedUserAccessSpec.url_prefix: explicit-secret",
	"volumes[]: host-path,registry,storage-maximum",
}

var vmClusterPlaces = []string{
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
	"vminsert.containers[]: container-capability,explicit-secret,privileged,registry",
	"vminsert.containers[].resources: resource-maximum",
	"vminsert.extraEnvs[]: explicit-secret",
	"vminsert.initContainers[]: container-capability,explicit-secret,privileged,registry",
	"vminsert.initContainers[].resources: resource-maximum",
	"vminsert.livenessProbe: explicit-secret",
	"vminsert.readinessProbe: explicit-secret",
	"vminsert.resources: resource-maximum",
	"vminsert.securityContext: container-capability,privileged",
	"vminsert.serviceScrapeSpec.endpoints[].oauth2.proxy_url: explicit-secret",
	"vminsert.serviceScrapeSpec.endpoints[].oauth2.token_url: explicit-secret",
	"vminsert.serviceScrapeSpec.endpoints[].proxyURL: explicit-secret",
	"vminsert.serviceScrapeSpec.endpoints[].vm_scrape_params.headers: explicit-secret",
	"vminsert.serviceScrapeSpec.endpoints[].vm_scrape_params.proxy_client_config.oauth2.proxy_url: explicit-secret",
	"vminsert.serviceScrapeSpec.endpoints[].vm_scrape_params.proxy_client_config.oauth2.token_url: explicit-secret",
	"vminsert.startupProbe: explicit-secret",
	"vminsert.volumes[]: host-path,registry,storage-maximum",
	"vmselect.claimTemplates[].spec: storage-maximum",
	"vmselect.containers[]: container-capability,explicit-secret,privileged,registry",
	"vmselect.containers[].resources: resource-maximum",
	"vmselect.extraEnvs[]: explicit-secret",
	"vmselect.initContainers[]: container-capability,explicit-secret,privileged,registry",
	"vmselect.initContainers[].resources: resource-maximum",
	"vmselect.livenessProbe: explicit-secret",
	"vmselect.readinessProbe: explicit-secret",
	"vmselect.resources: resource-maximum",
	"vmselect.securityContext: container-capability,privileged",
	"vmselect.serviceScrapeSpec.endpoints[].oauth2.proxy_url: explicit-secret",
	"vmselect.serviceScrapeSpec.endpoints[].oauth2.token_url: explicit-secret",
	"vmselect.serviceScrapeSpec.endpoints[].proxyURL: explicit-secret",
	"vmselect.serviceScrapeSpec.endpoints[].vm_scrape_params.headers: explicit-secret",
	"vmselect.serviceScrapeSpec.endpoints[].vm_scrape_params.proxy_client_config.oauth2.proxy_url: explicit-secret",
	"vmselect.serviceScrapeSpec.endpoints[].vm_scrape_params.proxy_client_config.oauth2.token_url: explicit-secret",
	"vmselect.startupProbe: explicit-secret",
	"vmselect.storage.volumeClaimTemplate.spec: storage-maximum",
	"vmselect.volumes[]: host-path,registry,storage-maximum",
	"vmstorage.claimTemplates[].spec: storage-maximum",
	"vmstorage.containers[]: container-capability,explicit-secret,privileged,registry",
	"vmstorage.containers[].resources: resource-maximum",
	"vmstorage.extraEnvs[]: explicit-secret",
	"vmstorage.initContainers[]: container-capability,explicit-secret,privileged,registry",
	"vmstorage.initContainers[].resources: resource-maximum",
	"vmstorage.livenessProbe: explicit-secret",
	"vmstorage.readinessProbe: explicit-secret",
	"vmstorage.resources: resource-maximum",
	"vmstorage.securityContext: container-capability,privileged",
	"vmstorage.serviceScrapeSpec.endpoints[].oauth2.proxy_url: explicit-secret",
	"vmstorage.serviceScrapeSpec.endpoints[].oauth2.token_url: explicit-secret",
	"vmstorage.serviceScrapeSpec.endpoints[].proxyURL: explicit-secret",
	"vmstorage.serviceScrapeSpec.endpoints[].vm_scrape_params.headers: explicit-secret",
	"vmstorage.serviceScrapeSpec.endpoints[].vm_scrape_params.proxy_client_config.oauth2.proxy_url: explicit-secret",
	"vmstorage.serviceScrapeSpec.endpoints[].vm_scrape_params.proxy_client_config.oauth2.token_url: explicit-secret",
	"vmstorage.startupProbe: explicit-secret",
	"vmstorage.storage.volumeClaimTemplate.spec: storage-maximum",
	"vmstorage.vmBackup.customS3Endpoint: explicit-secret",
	"vmstorage.vmBackup.extraEnvs[]: explicit-secret",
	"vmstorage.vmBackup.resources: resource-maximum",
	"vmstorage.vmBackup.snapshotCreateURL: explicit-secret",
	"vmstorage.vmBackup.snapshotDeleteURL: explicit-secret",
	"vmstorage.volumes[]: host-path,registry,storage-maximum",
}

// vmClusterHPAMetricBases are vmAgentHPAMetricBases under each pod section of a
// VMCluster.
func vmClusterHPAMetricBases() map[string]map[string]any {
	return vmSectionHPAMetricBases(vmClusterPodSections)
}

// vmSectionHPAMetricBases are vmAgentHPAMetricBases under each section.
func vmSectionHPAMetricBases(sections []string) map[string]map[string]any {
	out := map[string]map[string]any{}
	for _, section := range sections {
		for path, base := range vmAgentHPAMetricBases {
			keys := strings.Split(section, ".")
			var nested any = base
			for i := len(keys) - 1; i >= 0; i-- {
				nested = map[string]any{keys[i]: nested}
			}
			out[section+"."+path] = nested.(map[string]any)
		}
	}
	return out
}

// vmAuthOpenNodes and vmClusterOpenNodes are the nodes of each kind's CRD the
// type goes below (kind_api_sets_internal_test.go, apiSetKind.open).
var vmAuthOpenNodes = vmOpen(
	"access_log", "affinity", "containers[]", "dnsConfig", "extraEnvs[]", "initContainers[]", "ip_filters",
	"livenessProbe", "readinessProbe", "securityContext", "serviceScrapeSpec", "serviceSpec.spec", "startupProbe",
	"tlsConfig", "topologySpreadConstraints[]", "unauthorizedAccessConfig[]", "volumes[]",
)

// vmAuthUnlistedFields are the top-level fields of the operator's VMAuthSpec its
// CRD does not list: the CRD leaves the whole spec open, so the API server keeps
// them as written.
var vmAuthUnlistedFields = []string{
	"access_log", "default_url", "discover_backend_ips", "drop_src_path_prefix_parts", "dump_request_on_errors",
	"headers", "ip_filters", "load_balancing_policy", "max_concurrent_requests", "response_headers",
	"retry_status_codes", "tlsConfig",
}

var vmClusterOpenNodes = vmOpen(append(
	vmClusterUnder([]string{"vminsert", "vmselect", "vmstorage"},
		"affinity", "containers[]", "dnsConfig", "extraEnvs[]", "initContainers[]", "livenessProbe", "readinessProbe",
		"securityContext", "serviceScrapeSpec", "serviceSpec.spec", "startupProbe", "topologySpreadConstraints[]",
		"volumes[]"),
	"requestsLoadBalancer.spec", "vminsert.hpa", "vmselect.claimTemplates[]", "vmselect.hpa",
	"vmstorage.claimTemplates[]", "vmstorage.storage.volumeClaimTemplate",
)...)
