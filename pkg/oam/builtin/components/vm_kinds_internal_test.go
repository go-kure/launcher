package components

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"

	vmv1beta1 "github.com/go-kure/kure/pkg/kubernetes/victoriametrics/api/v1beta1"
	"github.com/go-kure/kure/pkg/stack"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/go-kure/launcher/pkg/oam"
)

// Tests of the kinds of the VictoriaMetrics operator (go-kure/launcher#1820)
// that are not rows of a shared list.

// vmOpenReason is why a kind types a node its CRD leaves open.
const vmOpenReason = "the CRD preserves unknown fields there and lists none below, and the operator decodes the node into the Kubernetes type launcher uses"

// vmOpenNodes are the nodes of a VMSingle's CRD the type goes below
// (kind_api_sets_internal_test.go, apiSetKind.open).
var vmOpenNodes = map[string]string{
	"affinity":                          vmOpenReason,
	"containers[]":                      vmOpenReason,
	"dnsConfig":                         vmOpenReason,
	"extraEnvs[]":                       vmOpenReason,
	"initContainers[]":                  vmOpenReason,
	"livenessProbe":                     vmOpenReason,
	"readinessProbe":                    vmOpenReason,
	"scrapeClasses[].oauth2.tls_config": vmOpenReason,
	"securityContext":                   vmOpenReason,
	"serviceScrapeSpec":                 vmOpenReason,
	"serviceSpec.spec":                  vmOpenReason,
	"startupProbe":                      vmOpenReason,
	"topologySpreadConstraints[]":       vmOpenReason,
	"volumes[]":                         vmOpenReason,
}

// vmTestPolicy is the no-op policy with a registry allowlist, a cpu maximum,
// and the explicit-secret and cluster-scope switches.
type vmTestPolicy struct {
	oam.NoopPolicy
	allowed       []string
	maxCPU        string
	forbidSecrets bool
	noCluster     bool
}

func (p *vmTestPolicy) AllowedRegistries() []string { return p.allowed }
func (p *vmTestPolicy) MaxCPU() string              { return p.maxCPU }

// AllowExplicitSecrets implements oam.ExplicitSecretPolicy.
func (p *vmTestPolicy) AllowExplicitSecrets() bool { return !p.forbidSecrets }

// The object kind rules (oam.ObjectKindPolicy): every kind, and cluster-scoped
// objects unless noCluster.
func (p *vmTestPolicy) AllowedObjectKinds() []schema.GroupKind   { return nil }
func (p *vmTestPolicy) ForbiddenObjectKinds() []schema.GroupKind { return nil }
func (p *vmTestPolicy) AllowClusterScopedObjects() bool          { return !p.noCluster }

// vmApply builds a component of the handler and holds it to p.
func vmApply(t *testing.T, h oam.ComponentHandler, typ string, props map[string]any, p oam.EnvironmentPolicy) error {
	t.Helper()
	cfg, err := h.ToApplicationConfig(&oam.Component{Name: "web", Type: typ, Properties: props}, "default")
	if err != nil {
		t.Fatalf("build %s: %v", typ, err)
	}
	return cfg.(interface {
		ApplyPolicy(oam.EnvironmentPolicy) error
	}).ApplyPolicy(p)
}

// TestVMSingle_ClusterRBAC: the operator creates a ClusterRole and a
// ClusterRoleBinding for a VMSingle that scrapes (ingestOnlyMode false) with the
// service account it owns (serviceAccountName unset), so a policy that allows no
// cluster-scoped object refuses it; a named service account or the default
// ingest-only mode passes, and so does every form where cluster-scoped objects
// are allowed.
func TestVMSingle_ClusterRBAC(t *testing.T) {
	h := &VMSingleHandler{}
	namespaced := &vmTestPolicy{noCluster: true}
	scraping := map[string]any{"ingestOnlyMode": false}
	if err := vmApply(t, h, "vm-single", scraping, namespaced); err == nil || !strings.Contains(err.Error(), "ClusterRole") {
		t.Errorf("a scraping VMSingle with its own service account: err = %v, want a refusal naming the ClusterRole", err)
	}
	if err := vmApply(t, h, "vm-single", scraping, &vmTestPolicy{}); err != nil {
		t.Errorf("cluster-scoped objects allowed: %v", err)
	}
	for name, props := range map[string]map[string]any{
		"the default (ingest only)": {},
		"ingestOnlyMode true":       {"ingestOnlyMode": true},
		"a named service account":   {"ingestOnlyMode": false, "serviceAccountName": "vm"},
	} {
		if err := vmApply(t, h, "vm-single", props, namespaced); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// TestVMSingle_CredentialHeadersAndURLs: under a policy that forbids explicit
// secrets, a credential header (Authorization, Proxy-Authorization, in any case
// and inside an element the operator joins with "^^") and a URL with a password
// in its user info are refused, without the value; other headers and a URL with
// a user and no password pass.
func TestVMSingle_CredentialHeadersAndURLs(t *testing.T) {
	const secret = "s3cr3t-token-value"
	h := &VMSingleHandler{}
	endpoint := func(params map[string]any) map[string]any {
		return map[string]any{"serviceScrapeSpec": map[string]any{"endpoints": []any{map[string]any{"port": "http", "vm_scrape_params": params}}}}
	}
	proxy := func(u string) map[string]any {
		return map[string]any{"serviceScrapeSpec": map[string]any{"endpoints": []any{map[string]any{"port": "http", "proxyURL": u}}}}
	}
	forbidden := &vmTestPolicy{forbidSecrets: true}
	for name, tc := range map[string]struct {
		props map[string]any
		want  string
	}{
		"an Authorization header":     {endpoint(map[string]any{"headers": []any{"Authorization: Bearer " + secret}}), "vm_scrape_params.headers: [0]"},
		"a lower-case header":         {endpoint(map[string]any{"headers": []any{"X-Tenant: 1", "proxy-authorization:Basic " + secret}}), "vm_scrape_params.headers: [1]"},
		"a header joined in one":      {endpoint(map[string]any{"headers": []any{"X-Tenant: 1^^Authorization: Bearer " + secret}}), "vm_scrape_params.headers: [0]"},
		"a password in the user info": {proxy("http://user:" + secret + "@proxy.example:3128"), "proxyURL: password in the user info"},
		"a password in the API server host": {map[string]any{"apiServerConfig": map[string]any{"host": "https://user:" + secret + "@kube.example"}},
			"apiServerConfig.host: password in the user info"},
		"a password in the backup's S3 endpoint": {map[string]any{"vmBackup": map[string]any{"customS3Endpoint": "https://key:" + secret + "@s3.example"}},
			"vmBackup.customS3Endpoint: password in the user info"},
		// Values url.Parse rejects: a / in the password, a bad escape.
		"a password with a slash": {map[string]any{"apiServerConfig": map[string]any{"host": "https://u:" + secret + "/x@kube.example"}},
			"apiServerConfig.host: a URL that does not parse and has user info that may hold a password"},
		"a password with a bad escape": {map[string]any{"apiServerConfig": map[string]any{"host": "https://u:" + secret + "%zz@kube.example"}},
			"apiServerConfig.host: a URL that does not parse and has user info that may hold a password"},
	} {
		err := vmApply(t, h, "vm-single", tc.props, forbidden)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err = %v, want a refusal naming %q", name, err, tc.want)
		} else if strings.Contains(err.Error(), secret) {
			t.Errorf("%s: the refusal quotes the credential: %v", name, err)
		}
		if err := vmApply(t, h, "vm-single", tc.props, &vmTestPolicy{}); err != nil {
			t.Errorf("%s under a policy that allows explicit secrets: %v", name, err)
		}
	}
	for name, props := range map[string]map[string]any{
		"a tenant header":        endpoint(map[string]any{"headers": []any{"X-Scope-OrgID: team"}}),
		"a user and no password": proxy("http://user@proxy.example:3128"),
		"no user info":           proxy("http://proxy.example:3128"),
		"a plain host name":      {"apiServerConfig": map[string]any{"host": "kube.example:6443"}},
		"a host URL with a user": {"apiServerConfig": map[string]any{"host": "https://user@kube.example"}},
		"an @ in the path":       {"apiServerConfig": map[string]any{"host": "https://kube.example:6443/users/@me"}},
		"a :// with no @":        {"apiServerConfig": map[string]any{"host": "http://[not a url"}},
		"a relabel rule with @ and :": {"inlineRelabelConfig": []any{map[string]any{
			"sourceLabels": []any{"__address__"}, "regex": `(.+)@(.+):(\d+)`, "targetLabel": "instance", "replacement": "$1:$2@$3"}}},
	} {
		if err := vmApply(t, h, "vm-single", props, forbidden); err != nil {
			t.Errorf("%s names no credential in the clear: %v", name, err)
		}
	}
}

// vmSingleConfig builds a vm-single component of the properties.
func vmSingleConfig(t *testing.T, props map[string]any) (stack.ApplicationConfig, error) {
	t.Helper()
	return (&VMSingleHandler{}).ToApplicationConfig(&oam.Component{Name: "web", Type: "vm-single", Properties: props}, "default")
}

// vmSingleSpec returns the spec of the object the kind emits for props, as the
// JSON it is written as.
func vmSingleSpec(t *testing.T, props map[string]any) map[string]any {
	t.Helper()
	cfg, err := vmSingleConfig(t, props)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	objs, err := cfg.Generate(stack.NewApplication("web", "default", cfg))
	if err != nil || len(objs) != 1 {
		t.Fatalf("generate: %d objects, err %v", len(objs), err)
	}
	raw, err := json.Marshal(*objs[0])
	if err != nil {
		t.Fatal(err)
	}
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil {
		t.Fatal(err)
	}
	if obj["kind"] != "VMSingle" || obj["apiVersion"] != "operator.victoriametrics.com/v1beta1" {
		t.Fatalf("identity %v %v", obj["apiVersion"], obj["kind"])
	}
	spec, _ := obj["spec"].(map[string]any)
	return spec
}

// TestVMSingle_AuthoredZerosAreCarried: every scalar the operator fills when it
// is absent is a pointer in the operator's type, and so in the copy, so an
// authored 0 or false reaches the object as written and the operator's default
// does not replace it. The fields are those of the operator's defaulting code
// that the sweep of the PR reads: build/defaults.go addVMSingleDefaults,
// addDefaultsToCommonParams, addDefaultsToConfigReloader and
// addDefaultsToVMBackup (v0.76.0), and the replica default of the workload
// defaulters. A string the operator defaults when it is "" is unset to the
// operator too, so an authored "" loses nothing.
func TestVMSingle_AuthoredZerosAreCarried(t *testing.T) {
	zeros := map[string]any{
		"replicaCount":                  0,
		"terminationGracePeriodSeconds": 0,
		"preStopSleepSeconds":           0,
		"useStrictSecurity":             false,
		"useDefaultResources":           false,
		"disableSelfServiceScrape":      false,
		"enableServiceLinks":            false,
		"ingestOnlyMode":                false,
		"revisionHistoryLimitCount":     0,
		"useVMConfigReloader":           false,
	}
	spec := vmSingleSpec(t, zeros)
	for key, want := range zeros {
		got, ok := spec[key]
		if !ok {
			t.Errorf("%s: authored %v, absent from the object, so the operator's default would apply", key, want)
			continue
		}
		if !reflect.DeepEqual(got, want) && !(want == 0 && got == float64(0)) {
			t.Errorf("%s: authored %v, written %v", key, want, got)
		}
	}
	// A field left out stays out: nothing is filled for the operator.
	for key := range vmSingleSpec(t, map[string]any{}) {
		switch key {
		case "image", "resources", "storageMetadata", "configReloaderResources", "arbitraryFSAccessThroughSMs":
			// The type writes these empty objects whether or not they were
			// authored (no omitempty effect on a struct): the operator reads
			// an empty one as absent.
		default:
			t.Errorf("%s is in the object of a component that authors nothing: launcher fills no default", key)
		}
	}
}

// TestVMSingle_ImagePolicy: under a registry allowlist an image the document
// leaves to the operator is refused where the document has a field to name
// it, and with no allowlist it stays unset.
func TestVMSingle_ImagePolicy(t *testing.T) {
	named := map[string]any{
		"image":               map[string]any{"repository": "registry.example/team/app", "tag": "1.2.3"},
		"configReloaderImage": "registry.example/team/reloader:1.2.3",
	}
	apply := func(props map[string]any, p oam.EnvironmentPolicy) error {
		cfg, err := vmSingleConfig(t, props)
		if err != nil {
			t.Fatalf("build: %v", err)
		}
		return cfg.(interface {
			ApplyPolicy(oam.EnvironmentPolicy) error
		}).ApplyPolicy(p)
	}
	listed := &vmTestPolicy{allowed: []string{"registry.example"}}
	if err := apply(named, listed); err != nil {
		t.Fatalf("every image named from an allowed registry: %v", err)
	}
	for name, tc := range map[string]struct {
		props map[string]any
		want  string
	}{
		"no image":              {map[string]any{"configReloaderImage": named["configReloaderImage"]}, "image.repository: unset"},
		"no config reloader":    {map[string]any{"image": named["image"], "ingestOnlyMode": false}, "configReloaderImage: unset"},
		"a foreign image":       {map[string]any{"image": map[string]any{"repository": "elsewhere.example/app", "tag": "1"}, "configReloaderImage": named["configReloaderImage"]}, "elsewhere.example"},
		"a foreign reloader":    {map[string]any{"image": named["image"], "configReloaderImage": "elsewhere.example/r:1"}, "configReloaderImage"},
		"a reloader by the tag": {map[string]any{"image": named["image"], "configReloaderImageTag": "elsewhere.example/r:1"}, "configReloaderImageTag"},
		"no backup image":       {map[string]any{"image": named["image"], "configReloaderImage": named["configReloaderImage"], "vmBackup": map[string]any{}}, "vmBackup.image.repository: unset"},
	} {
		err := apply(tc.props, listed)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err = %v, want one naming %q", name, err, tc.want)
		}
	}
	if err := apply(map[string]any{}, &vmTestPolicy{}); err != nil {
		t.Errorf("with no allowlist an image left to the operator stays unset: %v", err)
	}
}

// TestVMSingle_ReloaderImageOnlyWhenStarted: under an allowlist an unset
// configReloaderImage is refused only where the operator starts a config reloader
// (HasConfigReloader, api v0.76.0: ingestOnlyMode false, or any relabel rule or
// stream-aggregation rule). A default VMSingle starts none and needs no reloader
// image.
func TestVMSingle_ReloaderImageOnlyWhenStarted(t *testing.T) {
	image := map[string]any{"repository": "registry.example/team/app", "tag": "1.2.3"}
	listed := &vmTestPolicy{allowed: []string{"registry.example"}}
	apply := func(extra map[string]any) error {
		props := map[string]any{"image": image}
		for k, v := range extra {
			props[k] = v
		}
		cfg, err := vmSingleConfig(t, props)
		if err != nil {
			t.Fatalf("build: %v", err)
		}
		return cfg.(interface {
			ApplyPolicy(oam.EnvironmentPolicy) error
		}).ApplyPolicy(listed)
	}
	for name, extra := range map[string]map[string]any{
		"the default":         {},
		"ingestOnlyMode true": {"ingestOnlyMode": true},
		"a stream-aggregation config with no rule": {"streamAggrConfig": map[string]any{}},
	} {
		if err := apply(extra); err != nil {
			t.Errorf("%s starts no reloader: %v", name, err)
		}
	}
	for name, extra := range map[string]map[string]any{
		"ingestOnlyMode false":   {"ingestOnlyMode": false},
		"an inline relabel rule": {"inlineRelabelConfig": []any{map[string]any{"targetLabel": "env", "replacement": "prod"}}},
		"a relabel config map":   {"relabelConfig": map[string]any{"name": "relabel", "key": "relabel.yml"}},
		"a stream-aggregation rule": {"streamAggrConfig": map[string]any{"rules": []any{
			map[string]any{"interval": "1m", "outputs": []any{"total"}}}}},
		"a stream-aggregation config map": {"streamAggrConfig": map[string]any{"configmap": map[string]any{"name": "rules", "key": "rules.yml"}}},
	} {
		err := apply(extra)
		if err == nil || !strings.Contains(err.Error(), "configReloaderImage: unset") {
			t.Errorf("%s starts a reloader: err = %v, want one naming configReloaderImage", name, err)
		}
	}
	// A named reloader image is held to the allowlist whether or not it starts.
	if err := apply(map[string]any{"configReloaderImage": "elsewhere.example/r:1"}); err == nil {
		t.Error("a foreign reloader image passes")
	}
}

// TestVMSingle_DigestInTag: a digest is written in `tag`, and the string the
// image policy reads is the one the operator starts (Image.Reference).
func TestVMSingle_DigestInTag(t *testing.T) {
	digest := "sha256:" + strings.Repeat("ab", 32)
	for name, tc := range map[string]struct {
		image vmv1beta1.Image
		want  string
	}{
		"a tag":    {vmv1beta1.Image{Repository: "registry.example/app", Tag: "1.2.3"}, "registry.example/app:1.2.3"},
		"a digest": {vmv1beta1.Image{Repository: "registry.example/app", Tag: digest}, "registry.example/app@" + digest},
	} {
		if got := tc.image.Reference(); got != tc.want {
			t.Errorf("%s: Reference() = %q, want %q", name, got, tc.want)
		}
	}
	props := map[string]any{"image": map[string]any{"repository": "registry.example/app", "tag": digest}, "configReloaderImage": "registry.example/r@" + digest}
	atDigest := func(props map[string]any) *oam.Component {
		c := (&oam.Component{Name: "web", Type: "vm-single", Properties: props}).WithImageLevel(oam.ImageLevelDigest)
		return &c
	}
	cfg, err := (&VMSingleHandler{}).ToApplicationConfig(atDigest(props), "default")
	if err != nil {
		t.Fatalf("a digest image at the digest level: %v", err)
	}
	refs := cfg.(oam.ImageReferenced).ImageReferences()
	if len(refs) != 2 || refs[0].Reference != "registry.example/app@"+digest {
		t.Errorf("image references = %v", refs)
	}
	if _, err := (&VMSingleHandler{}).ToApplicationConfig(atDigest(map[string]any{"image": map[string]any{"repository": "registry.example/app", "tag": "1.2.3"}}), "default"); err == nil {
		t.Error("a tagged image at the digest level is built")
	}
}

// TestVMSingle_ComponentVersionIsTheTag: the operator uses `componentVersion` as
// the tag of `image` when `image.tag` is empty (build/defaults.go
// addDefaultsToCommonParams), so the reference the policy reads carries it, and
// the emitted spec is left as authored.
func TestVMSingle_ComponentVersionIsTheTag(t *testing.T) {
	props := map[string]any{
		"image":               map[string]any{"repository": "registry.example/vm"},
		"componentVersion":    "v1.2.3",
		"configReloaderImage": "registry.example/r:1",
	}
	cfg, err := vmSingleConfig(t, props)
	if err != nil {
		t.Fatalf("a repository with the component version as its tag: %v", err)
	}
	refs := cfg.(oam.ImageReferenced).ImageReferences()
	if len(refs) == 0 || refs[0].Reference != "registry.example/vm:v1.2.3" {
		t.Errorf("image references = %v, want the first to be registry.example/vm:v1.2.3", refs)
	}
	if image, _ := vmSingleSpec(t, props)["image"].(map[string]any); image["tag"] != nil {
		t.Errorf("the emitted image has a tag %v, authored none: launcher fills no default", image["tag"])
	}
	// With a licence the operator writes the enterprise tag it derives
	// (addEntSuffixToTag): the reference the policy reads is that one.
	for name, tc := range map[string]struct {
		version string
		license map[string]any
		want    string
	}{
		"acceptEULA":      {"v1.2.3", map[string]any{"acceptEULA": true}, "registry.example/vm:v1.2.3-enterprise"},
		"a key":           {"v1.2.3", map[string]any{"key": "k"}, "registry.example/vm:v1.2.3-enterprise"},
		"a cluster tag":   {"v1.2.3-cluster", map[string]any{"acceptEULA": true}, "registry.example/vm:v1.2.3-enterprise-cluster"},
		"an other suffix": {"v1.2.3-rc1", map[string]any{"acceptEULA": true}, "registry.example/vm:v1.2.3-rc1"},
		"no licence":      {"v1.2.3", nil, "registry.example/vm:v1.2.3"},
		"an explicit tag": {"", nil, "registry.example/vm:v9"},
	} {
		with := map[string]any{
			"image":               map[string]any{"repository": "registry.example/vm"},
			"componentVersion":    tc.version,
			"configReloaderImage": "registry.example/r:1",
		}
		if tc.license != nil {
			with["license"] = tc.license
		}
		if name == "an explicit tag" {
			with["image"] = map[string]any{"repository": "registry.example/vm", "tag": "v9"}
		}
		cfg, err := vmSingleConfig(t, with)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if refs := cfg.(oam.ImageReferenced).ImageReferences(); len(refs) == 0 || refs[0].Reference != tc.want {
			t.Errorf("%s: image references = %v, want the first to be %s", name, refs, tc.want)
		}
	}
	delete(props, "componentVersion")
	if _, err := vmSingleConfig(t, props); err == nil {
		t.Error("a repository with no tag and no component version is built, as an untagged image")
	}
}

// TestVMSingle_ImageVolumeAtTheImageLevel: an image volume is pulled as a
// container's image is, so its reference is held to the image level as well as
// to the registry allowlist.
func TestVMSingle_ImageVolumeAtTheImageLevel(t *testing.T) {
	digest := "sha256:" + strings.Repeat("ab", 32)
	build := func(reference string) error {
		c := (&oam.Component{Name: "web", Type: "vm-single", Properties: map[string]any{
			"image":               map[string]any{"repository": "registry.example/vm", "tag": digest},
			"configReloaderImage": "registry.example/r@" + digest,
			"volumes":             []any{map[string]any{"name": "data", "image": map[string]any{"reference": reference}}},
		}}).WithImageLevel(oam.ImageLevelDigest)
		_, err := (&VMSingleHandler{}).ToApplicationConfig(&c, "default")
		return err
	}
	if err := build("registry.example/data@" + digest); err != nil {
		t.Errorf("a digest volume image at the digest level: %v", err)
	}
	if err := build("registry.example/data:latest"); err == nil || !strings.Contains(err.Error(), "volumes[0].image.reference") {
		t.Errorf("a tagged volume image at the digest level: err = %v, want a refusal naming volumes[0].image.reference", err)
	}
}

// TestVMSingle_RelabelRefusesUnknownKeys: encoding/json applies the strict
// decoder of the caller to no type that has its own UnmarshalJSON, so the copy of
// the relabel rule's method refuses a misspelt key itself.
func TestVMSingle_RelabelRefusesUnknownKeys(t *testing.T) {
	rule := func(key string) map[string]any {
		return map[string]any{"inlineRelabelConfig": []any{map[string]any{"targetLabel": "env", key: "production"}}}
	}
	if _, err := vmSingleConfig(t, rule("replacement")); err != nil {
		t.Errorf("a relabel rule with a declared key: %v", err)
	}
	if _, err := vmSingleConfig(t, rule("replacment")); err == nil || !strings.Contains(err.Error(), "replacment") {
		t.Errorf("a relabel rule with a misspelt key: err = %v, want a refusal naming replacment", err)
	}
}

// TestVMSingle_NullIsAbsentInStringOrArray: the package's null contract reads an
// authored null as absent at every depth. The operator's StringOrArray method
// inspects the kind of a nil value on a null and panics, so the copy returns
// before it: a null `regex` or `if` of a relabel rule and a null `match` of a
// stream-aggregation rule build, and the value is left empty.
func TestVMSingle_NullIsAbsentInStringOrArray(t *testing.T) {
	for name, props := range map[string]map[string]any{
		"regex": {"inlineRelabelConfig": []any{map[string]any{"targetLabel": "env", "regex": nil}}},
		"if":    {"inlineRelabelConfig": []any{map[string]any{"targetLabel": "env", "if": nil}}},
		"match": {"streamAggrConfig": map[string]any{"rules": []any{map[string]any{"match": nil, "interval": "1m", "outputs": []any{"total"}}}}},
	} {
		if _, err := vmSingleConfig(t, props); err != nil {
			t.Errorf("a null %s: %v", name, err)
		}
	}
	// An authored value of either shape still reads: a string, and a list.
	for name, value := range map[string]any{"a string": "a.*", "a list": []any{"a.*", "b.*"}} {
		props := map[string]any{"inlineRelabelConfig": []any{map[string]any{"targetLabel": "env", "regex": value}}}
		if _, err := vmSingleConfig(t, props); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// TestVMSingle_LiteralCredentials: a credential written in the clear
// (apiServerConfig.bearerToken, license.key) is refused where the environment
// policy forbids explicit secrets, without quoting its value; the forms that
// refer to a Secret, and a policy that allows the literal, pass.
func TestVMSingle_LiteralCredentials(t *testing.T) {
	const secret = "s3cr3t-token-value"
	apply := func(props map[string]any, p oam.EnvironmentPolicy) error {
		cfg, err := vmSingleConfig(t, props)
		if err != nil {
			t.Fatalf("build: %v", err)
		}
		return cfg.(interface {
			ApplyPolicy(oam.EnvironmentPolicy) error
		}).ApplyPolicy(p)
	}
	forbidden := &vmTestPolicy{forbidSecrets: true}
	for name, tc := range map[string]struct {
		props map[string]any
		path  string
	}{
		"a bearer token": {map[string]any{"apiServerConfig": map[string]any{"host": "https://kube.example", "bearerToken": secret}}, "apiServerConfig: bearerToken"},
		"a licence key":  {map[string]any{"license": map[string]any{"key": secret}}, "license: key"},
	} {
		err := apply(tc.props, forbidden)
		if err == nil || !strings.Contains(err.Error(), tc.path) {
			t.Errorf("%s: err = %v, want a refusal naming %s", name, err, tc.path)
		} else if strings.Contains(err.Error(), secret) {
			t.Errorf("%s: the refusal quotes the credential: %v", name, err)
		}
		if err := apply(tc.props, &vmTestPolicy{}); err != nil {
			t.Errorf("%s under a policy that allows explicit secrets: %v", name, err)
		}
	}
	for name, props := range map[string]map[string]any{
		"a bearer token file": {"apiServerConfig": map[string]any{"host": "https://kube.example", "bearerTokenFile": "/var/run/token"}},
		"a credentials ref": {"apiServerConfig": map[string]any{"host": "https://kube.example",
			"authorization": map[string]any{"credentials": map[string]any{"name": "token", "key": "t"}}}},
		"a licence key ref": {"license": map[string]any{"keyRef": map[string]any{"name": "licence", "key": "k"}}},
		"acceptEULA":        {"license": map[string]any{"acceptEULA": true}},
	} {
		if err := apply(props, forbidden); err != nil {
			t.Errorf("%s names no credential in the clear: %v", name, err)
		}
	}
}

// TestVMSingle_URLRefusalSaysWhatWasSeen: a parsed URL with a password is
// refused as one, while a URL that does not parse is refused as one whose user
// info may hold a password, since the check cannot tell.
func TestVMSingle_URLRefusalSaysWhatWasSeen(t *testing.T) {
	const policySentence = ": holds a credential in the object, and the environment policy forbids explicit secrets; name the key of a Secret created out of band instead (the Secret fields of the same block)"
	forbidden := &vmTestPolicy{forbidSecrets: true}
	for name, tc := range map[string]struct {
		host, want string
	}{
		"a parsed URL with a password": {"https://u:p@host", "apiServerConfig.host: password in the user info" + policySentence},
		"a URL that does not parse": {"https://kube.example:6443/users/@me%zz",
			"apiServerConfig.host: a URL that does not parse and has user info that may hold a password: the environment policy forbids explicit secrets; name the key of a Secret created out of band instead (the Secret fields of the same block)"},
	} {
		err := vmApply(t, &VMSingleHandler{}, "vm-single", map[string]any{"apiServerConfig": map[string]any{"host": tc.host}}, forbidden)
		if err == nil || err.Error() != tc.want {
			t.Errorf("%s: err = %v\nwant %s", name, err, tc.want)
		}
	}
}

// TestVMSingle_RequiredFieldsOfClosedNodes: a field the CRD requires in a node it
// describes, which the type writes whether or not it was authored (as null or as
// the empty value), is refused where its parent is authored and it is not, as the
// CRD would refuse the object at apply. The generated required list holds them
// (kind_required.go, TestKindComponents_GeneratedRequiredBothWays shows each).
func TestVMSingle_RequiredFieldsOfClosedNodes(t *testing.T) {
	for name, tc := range map[string]struct {
		props map[string]any
		want  string
	}{
		"downsampling periods":     {map[string]any{"downsampling": map[string]any{"rules": []any{map[string]any{}}}}, "downsampling.rules[0].periods: required"},
		"stream aggregation rules": {map[string]any{"streamAggrConfig": map[string]any{"rules": []any{map[string]any{"interval": "1m"}}}}, "streamAggrConfig.rules[0].outputs: required"},
		"the API server host":      {map[string]any{"apiServerConfig": map[string]any{"bearerTokenFile": "/t"}}, "apiServerConfig.host: required"},
		"a scrape class name":      {map[string]any{"scrapeClasses": []any{map[string]any{}}}, "scrapeClasses[0].name: required"},
	} {
		if _, err := vmSingleConfig(t, tc.props); err == nil || !strings.HasPrefix(err.Error(), tc.want) {
			t.Errorf("%s: err = %v, want one starting %q", name, err, tc.want)
		}
	}
}

// TestVMSingle_VPA: the vpa section is refused where the policy bounds cpu or
// memory, and passes as authored where it does not.
func TestVMSingle_VPA(t *testing.T) {
	props := map[string]any{"vpa": map[string]any{"updatePolicy": map[string]any{"updateMode": "Auto"}}}
	cfg, err := vmSingleConfig(t, props)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	apply := cfg.(interface {
		ApplyPolicy(oam.EnvironmentPolicy) error
	}).ApplyPolicy
	if err := apply(&vmTestPolicy{}); err != nil {
		t.Errorf("no cpu or memory bound: %v", err)
	}
	if err := apply(&vmTestPolicy{maxCPU: "2"}); err == nil || !strings.Contains(err.Error(), "vpa: ") {
		t.Errorf("a cpu bound: err = %v, want a refusal of vpa", err)
	}
	if got := vmSingleSpec(t, props)["vpa"]; !reflect.DeepEqual(got, props["vpa"]) {
		t.Errorf("vpa written %v, authored %v", got, props["vpa"])
	}
}

// TestVMSingle_WalkPlaces pins every place the walk of a VMSingle reaches, so a
// field a version bump adds that the walk would reach fails here.
func TestVMSingle_WalkPlaces(t *testing.T) {
	want := []string{
		"apiServerConfig: explicit-secret",
		"apiServerConfig.host: explicit-secret",
		"configReloaderResources: resource-maximum",
		"containers[]: container-capability,explicit-secret,privileged,registry",
		"containers[].resources: resource-maximum",
		"extraEnvs[]: explicit-secret",
		"initContainers[]: container-capability,explicit-secret,privileged,registry",
		"initContainers[].resources: resource-maximum",
		"license: explicit-secret",
		"livenessProbe: explicit-secret",
		"readinessProbe: explicit-secret",
		"resources: resource-maximum",
		"scrapeClasses[].oauth2.proxy_url: explicit-secret",
		"scrapeClasses[].oauth2.token_url: explicit-secret",
		"securityContext: container-capability,privileged",
		"serviceScrapeSpec.endpoints[].oauth2.proxy_url: explicit-secret",
		"serviceScrapeSpec.endpoints[].oauth2.token_url: explicit-secret",
		"serviceScrapeSpec.endpoints[].proxyURL: explicit-secret",
		"serviceScrapeSpec.endpoints[].vm_scrape_params.headers: explicit-secret",
		"serviceScrapeSpec.endpoints[].vm_scrape_params.proxy_client_config.oauth2.proxy_url: explicit-secret",
		"serviceScrapeSpec.endpoints[].vm_scrape_params.proxy_client_config.oauth2.token_url: explicit-secret",
		"startupProbe: explicit-secret",
		"storage: storage-maximum",
		"vmBackup.customS3Endpoint: explicit-secret",
		"vmBackup.extraEnvs[]: explicit-secret",
		"vmBackup.resources: resource-maximum",
		"vmBackup.snapshotCreateURL: explicit-secret",
		"vmBackup.snapshotDeleteURL: explicit-secret",
		"volumes[]: host-path,registry,storage-maximum",
	}
	got := vmWalkPlaces(reflect.TypeFor[vmv1beta1.VMSingleSpec]())
	if !slices.Equal(got, want) {
		t.Errorf("places of a VMSingle:\n%s", strings.Join(got, "\n"))
	}
}

// TestVMKinds_FreeTextCredentials (go-kure/launcher#1877): under a policy that
// forbids explicit secrets, a credential in a free-text channel is refused
// without quoting it or the query argument that holds it: a flag or an OAuth2
// parameter by its name (vmCredentialName), a vmauth query argument by its
// name, and a URL with a password in an environment value. Each passes where
// the policy allows explicit secrets.
func TestVMKinds_FreeTextCredentials(t *testing.T) {
	const proxy = "https://user:" + vmSecretProbe + "@proxy.example:3128"
	env := []any{map[string]any{"name": "GOMAXPROCS", "value": "4"}, map[string]any{"name": "HTTPS_PROXY", "value": proxy}}
	sidecar := []any{map[string]any{"name": "side", "image": "registry.example/side:v1", "env": env}}
	static := map[string]any{"url": "http://vm.example:8428"}
	paths := []any{"/select/.*"}
	for _, tc := range []struct {
		name  string
		h     oam.ComponentHandler
		typ   string
		props map[string]any
		want  string
	}{
		{"a password flag", &VMSingleHandler{}, "vm-single",
			map[string]any{"extraArgs": map[string]any{"loggerFormat": "json", "httpAuth.password": vmSecretProbe}}, "extraArgs[httpAuth.password]"},
		{"an auth key flag written with dashes", &VMSingleHandler{}, "vm-single",
			map[string]any{"extraArgs": map[string]any{"-metricsAuthKey": vmSecretProbe}}, "extraArgs[-metricsAuthKey]"},
		{"a reloader flag", &VMAgentHandler{}, "vm-agent",
			with(vmAgentMinimal(), map[string]any{"configReloaderExtraArgs": map[string]any{"reload-url-auth-key": vmSecretProbe}}),
			"configReloaderExtraArgs[reload-url-auth-key]"},
		{"an environment value", &VMSingleHandler{}, "vm-single", map[string]any{"extraEnvs": env}, "extraEnvs[1]: value"},
		{"a container's environment value", &VMSingleHandler{}, "vm-single", map[string]any{"containers": sidecar}, "containers[0]: env[1].value"},
		{"an init container's environment value", &VMSingleHandler{}, "vm-single", map[string]any{"initContainers": sidecar}, "initContainers[0]: env[1].value"},
		{"an OAuth2 parameter", &VMAlertHandler{}, "vm-alert", map[string]any{"datasource": map[string]any{
			"url": "http://vm.example:8428", "oauth2": map[string]any{"client_id": map[string]any{"secret": map[string]any{"name": "o", "key": "id"}},
				"token_url": "https://idp.example/token", "endpoint_params": map[string]any{"audience": "vm", "client_secret": vmSecretProbe}}}},
			"datasource.oauth2.endpoint_params[client_secret]"},
		{"an OAuth2 parameter of an operator/v1 agent", &VLAgentHandler{}, "vl-agent", map[string]any{"remoteWrite": []any{map[string]any{
			"url": "http://vl.example", "oauth2": map[string]any{"tokenURL": "https://idp.example/token", "clientIDFile": "/id",
				"endpointParams": map[string]any{"password": vmSecretProbe}}}}},
			"remoteWrite[0].oauth2.endpointParams[password]"},
		{"a source query argument", &VMAuthHandler{}, "vm-auth", map[string]any{"defaultTargetRefs": []any{map[string]any{
			"static": static, "paths": paths, "src_query_args": []any{"db=prod", "authKey=" + vmSecretProbe}}}},
			"defaultTargetRefs[0].src_query_args[1] (authKey)"},
		{"a query argument vmauth adds", &VMAuthHandler{}, "vm-auth", map[string]any{"defaultTargetRefs": []any{map[string]any{
			"static": static, "paths": paths, "query_args": []any{map[string]any{"name": "api_key", "values": []any{vmSecretProbe}}}}}},
			"defaultTargetRefs[0].query_args[0] (api_key)"},
		// A name that cannot be read (a character outside ASCII letters, digits,
		// ".", "-" and "_", as a percent-encoded one) is refused where it has a
		// value, naming neither the name nor the value.
		{"a flag whose name cannot be read", &VMSingleHandler{}, "vm-single",
			map[string]any{"extraArgs": map[string]any{"httpAuth.pass%77ord": vmSecretProbe}}, "extraArgs[a key that could not be read]"},
		{"an OAuth2 parameter whose name cannot be read", &VMAlertHandler{}, "vm-alert", map[string]any{"datasource": map[string]any{
			"url": "http://vm.example:8428", "oauth2": map[string]any{"client_id": map[string]any{"secret": map[string]any{"name": "o", "key": "id"}},
				"token_url": "https://idp.example/token", "endpoint_params": map[string]any{"client%5Fsecret": vmSecretProbe}}}},
			"datasource.oauth2.endpoint_params[a key that could not be read]"},
		{"a source query argument whose name cannot be read", &VMAuthHandler{}, "vm-auth", map[string]any{"defaultTargetRefs": []any{map[string]any{
			"static": static, "paths": paths, "src_query_args": []any{"api%5Fkey=" + vmSecretProbe}}}},
			"defaultTargetRefs[0].src_query_args[0] (a name that could not be read)"},
		{"a query argument vmauth adds whose name cannot be read", &VMAuthHandler{}, "vm-auth", map[string]any{"defaultTargetRefs": []any{map[string]any{
			"static": static, "paths": paths, "query_args": []any{map[string]any{"name": "%74oken", "values": []any{vmSecretProbe}}}}}},
			"defaultTargetRefs[0].query_args[0] (a name that could not be read)"},
		// A URL with a password after the name of a source query argument.
		{"a credential URL in a source query argument", &VMAuthHandler{}, "vm-auth", map[string]any{"defaultTargetRefs": []any{map[string]any{
			"static": static, "paths": paths, "src_query_args": []any{"db=prod", "db=" + proxy, "a%5Fb=" + proxy}}}},
			"defaultTargetRefs[0].src_query_args[1] (db): password in the user info"},
		{"a credential URL in a source query argument whose name cannot be read", &VMAuthHandler{}, "vm-auth", map[string]any{"defaultTargetRefs": []any{map[string]any{
			"static": static, "paths": paths, "src_query_args": []any{"a%5Fb=" + proxy}}}},
			"defaultTargetRefs[0].src_query_args[0] (a name that could not be read)"},
		// A URL with a password under a name that cannot be read is refused as a
		// URL, and the refusal does not write that name either.
		{"a URL flag whose name cannot be read", &VMSingleHandler{}, "vm-single",
			map[string]any{"extraArgs": map[string]any{"api%5Fkey": proxy}}, "extraArgs[a key that could not be read]: password in the user info"},
		{"a URL reloader flag whose name cannot be read", &VMAgentHandler{}, "vm-agent",
			with(vmAgentMinimal(), map[string]any{"configReloaderExtraArgs": map[string]any{"api%5Fkey": proxy}}),
			"configReloaderExtraArgs[a key that could not be read]: password in the user info"},
		{"a URL OAuth2 parameter whose name cannot be read", &VMAlertHandler{}, "vm-alert", map[string]any{"datasource": map[string]any{
			"url": "http://vm.example:8428", "oauth2": map[string]any{"client_id": map[string]any{"secret": map[string]any{"name": "o", "key": "id"}},
				"token_url": "https://idp.example/token", "endpoint_params": map[string]any{"api%5Fkey": proxy}}}},
			"datasource.oauth2.endpoint_params[a key that could not be read]: password in the user info"},
		{"a URL OAuth2 parameter of an operator/v1 agent whose name cannot be read", &VLAgentHandler{}, "vl-agent", map[string]any{"remoteWrite": []any{map[string]any{
			"url": "http://vl.example", "oauth2": map[string]any{"tokenURL": "https://idp.example/token", "clientIDFile": "/id",
				"endpointParams": map[string]any{"api%5Fkey": proxy}}}}},
			"remoteWrite[0].oauth2.endpointParams[a key that could not be read]: password in the user info"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := vmApply(t, tc.h, tc.typ, tc.props, &vmTestPolicy{forbidSecrets: true})
			if err == nil || !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), "explicit secrets") {
				t.Fatalf("err = %v, want an explicit-secret refusal naming %q", err, tc.want)
			}
			if strings.Contains(err.Error(), vmSecretProbe) || strings.Contains(err.Error(), "%") {
				t.Errorf("the refusal quotes the credential or a name that could not be read: %v", err)
			}
			if err := vmApply(t, tc.h, tc.typ, tc.props, &vmTestPolicy{}); err != nil {
				t.Errorf("where explicit secrets are allowed: %v", err)
			}
		})
	}
	// Ordinary flags, parameters, query arguments and environment values pass,
	// and so do the forms that name a file or a Secret, an empty value, and a
	// bare token in an environment value, which is read for a URL only.
	forbid := &vmTestPolicy{forbidSecrets: true}
	for name, tc := range map[string]struct {
		h     oam.ComponentHandler
		typ   string
		props map[string]any
	}{
		"flags": {&VMSingleHandler{}, "vm-single", map[string]any{"extraArgs": map[string]any{
			"loggerFormat": "json", "search.maxQueryDuration": "30s", "httpAuth.passwordFile": "/etc/vm/secrets/p/password",
			"httpAuth.username": "admin", "httpAuth.password": ""}}},
		"environment": {&VMSingleHandler{}, "vm-single", map[string]any{"extraEnvs": []any{
			map[string]any{"name": "HTTPS_PROXY", "value": "https://proxy.example:3128"},
			map[string]any{"name": "API_TOKEN", "value": "plain-text"},
			map[string]any{"name": "PASSWORD", "valueFrom": map[string]any{"secretKeyRef": map[string]any{"name": "s", "key": "p"}}}}}},
		"OAuth2 parameters": {&VMAlertHandler{}, "vm-alert", map[string]any{"datasource": map[string]any{
			"url": "http://vm.example:8428", "oauth2": map[string]any{"client_id": map[string]any{"secret": map[string]any{"name": "o", "key": "id"}},
				"token_url": "https://idp.example/token", "endpoint_params": map[string]any{"audience": "vm", "resource": "https://api.example", "scope": "read"}}}}},
		"query arguments": {&VMAuthHandler{}, "vm-auth", map[string]any{"defaultTargetRefs": []any{map[string]any{
			"static": static, "paths": paths, "src_query_args": []any{"db=prod", "authKey=", "api%5Fkey"},
			"query_args": []any{map[string]any{"name": "extra_label", "values": []any{"team=a"}}, map[string]any{"name": "%74oken", "values": []any{""}}}}}}},
		"names that cannot be read, with no value": {&VMSingleHandler{}, "vm-single", map[string]any{"extraArgs": map[string]any{"odd/name": ""}}},
		"reloader flags": {&VMAgentHandler{}, "vm-agent", with(vmAgentMinimal(), map[string]any{"configReloaderExtraArgs": map[string]any{
			"log.level": "info", "reload-url-auth-keyFile": "/etc/vm/secrets/r/key", "reload-url-auth-key": ""}})},
		"OAuth2 parameters of an operator/v1 agent": {&VLAgentHandler{}, "vl-agent", map[string]any{"remoteWrite": []any{map[string]any{
			"url": "http://vl.example", "oauth2": map[string]any{"tokenURL": "https://idp.example/token", "clientIDFile": "/id",
				"endpointParams": map[string]any{"audience": "vl", "password": ""}}}}}},
		"container environments": {&VMSingleHandler{}, "vm-single", map[string]any{
			"containers": []any{map[string]any{"name": "side", "image": "registry.example/side:v1", "env": []any{
				map[string]any{"name": "HTTPS_PROXY", "value": "https://proxy.example:3128"},
				map[string]any{"name": "TOKEN", "valueFrom": map[string]any{"secretKeyRef": map[string]any{"name": "s", "key": "t"}}}}}},
			"initContainers": []any{map[string]any{"name": "init", "image": "registry.example/init:v1", "env": []any{
				map[string]any{"name": "API_TOKEN", "value": "plain-text"}}}}}},
	} {
		if err := vmApply(t, tc.h, tc.typ, tc.props, forbid); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}
