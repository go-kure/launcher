package components

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"

	vmv1 "github.com/go-kure/kure/pkg/kubernetes/victoriametrics/api/v1"
	vmv1beta1 "github.com/go-kure/kure/pkg/kubernetes/victoriametrics/api/v1beta1"
	"github.com/go-kure/kure/pkg/stack"

	"github.com/go-kure/launcher/pkg/oam"
)

// Tests of the vm-agent and vm-alert kinds (go-kure/launcher#1820) that are not
// rows of a shared list.

// vmAgentOpenNodes and vmAlertOpenNodes are the nodes of each kind's CRD the
// type goes below (kind_api_sets_internal_test.go, apiSetKind.open).
var vmAgentOpenNodes = vmOpen(
	"affinity", "claimTemplates[].metadata", "containers[]", "dnsConfig", "extraEnvs[]", "initContainers[]",
	"livenessProbe", "readinessProbe", "remoteWrite[].oauth2.tls_config", "scrapeClasses[].oauth2.tls_config",
	"securityContext", "serviceScrapeSpec", "serviceSpec.spec", "startupProbe", "topologySpreadConstraints[]", "volumes[]",
)

var vmAlertOpenNodes = vmOpen(
	"affinity", "containers[]", "datasource.oauth2", "datasource.tlsConfig", "dnsConfig", "extraEnvs[]",
	"initContainers[]", "livenessProbe", "notifier.oauth2", "notifier.tlsConfig", "notifiers[].oauth2",
	"notifiers[].tlsConfig", "readinessProbe", "remoteRead.oauth2", "remoteRead.tlsConfig", "remoteWrite.oauth2",
	"remoteWrite.tlsConfig", "securityContext", "serviceScrapeSpec", "serviceSpec.spec", "startupProbe",
	"topologySpreadConstraints[]", "volumes[]",
)

func vmOpen(paths ...string) map[string]string {
	out := make(map[string]string, len(paths))
	for _, p := range paths {
		out[p] = vmOpenReason
	}
	return out
}

// vmAgentMinimal and vmAlertMinimal are the smallest specs the CRDs accept: a
// remote write, a datasource.
func vmAgentMinimal() map[string]any {
	return map[string]any{"remoteWrite": []any{map[string]any{"url": "http://vm.example:8428/api/v1/write"}}}
}

func vmAlertMinimal() map[string]any {
	return map[string]any{"datasource": map[string]any{"url": "http://vm.example:8428"}}
}

// with returns base with the keys of extra set.
func with(base, extra map[string]any) map[string]any {
	for k, v := range extra {
		base[k] = v
	}
	return base
}

// vmLimitsPolicy adds a replica and a storage maximum to vmTestPolicy.
type vmLimitsPolicy struct {
	vmTestPolicy
	maxReplicas *int32
	maxStorage  string
}

func (p *vmLimitsPolicy) MaxReplicas() *int32    { return p.maxReplicas }
func (p *vmLimitsPolicy) MaxStorageSize() string { return p.maxStorage }

// TestVMAgent_ClusterRBAC: the operator creates a ClusterRole and a
// ClusterRoleBinding for a VMAgent whose service account it owns, unless it runs
// ingest-only with no remote-write Secret (VMAgent controller and rbac.go,
// v0.76.0), so a default VMAgent is refused where no cluster-scoped object is
// allowed.
func TestVMAgent_ClusterRBAC(t *testing.T) {
	h := &VMAgentHandler{}
	namespaced := &vmTestPolicy{noCluster: true}
	secretRW := []any{map[string]any{"url": "http://vm.example:8428/api/v1/write",
		"bearerTokenSecret": map[string]any{"name": "rw", "key": "token"}}}
	for name, props := range map[string]map[string]any{
		"the default (scraping)":                 vmAgentMinimal(),
		"ingest only with a remote-write Secret": {"ingestOnlyMode": true, "remoteWrite": secretRW},
	} {
		if err := vmApply(t, h, "vm-agent", props, namespaced); err == nil || !strings.Contains(err.Error(), "ClusterRole") {
			t.Errorf("%s: err = %v, want a refusal naming the ClusterRole", name, err)
		}
		if err := vmApply(t, h, "vm-agent", props, &vmTestPolicy{}); err != nil {
			t.Errorf("%s, cluster-scoped objects allowed: %v", name, err)
		}
	}
	for name, props := range map[string]map[string]any{
		"ingest only":             with(vmAgentMinimal(), map[string]any{"ingestOnlyMode": true}),
		"a named service account": with(vmAgentMinimal(), map[string]any{"serviceAccountName": "agent"}),
	} {
		if err := vmApply(t, h, "vm-agent", props, namespaced); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// TestVMAlert_NoClusterRBAC: the operator creates no Role or ClusterRole for a
// VMAlert, so a default one passes where no cluster-scoped object is allowed.
func TestVMAlert_NoClusterRBAC(t *testing.T) {
	if err := vmApply(t, &VMAlertHandler{}, "vm-alert", vmAlertMinimal(), &vmTestPolicy{noCluster: true}); err != nil {
		t.Errorf("a default VMAlert: %v", err)
	}
}

// TestVMAgent_ClaimTemplatesStorage: a claim template is the Kubernetes
// PersistentVolumeClaim, and the walk holds its storage request to the maximum,
// as it holds the stateful storage's claim.
func TestVMAgent_ClaimTemplatesStorage(t *testing.T) {
	claim := func(size string) map[string]any {
		return map[string]any{"resources": map[string]any{"requests": map[string]any{"storage": size}}}
	}
	p := &vmLimitsPolicy{vmTestPolicy: vmTestPolicy{}, maxStorage: "10Gi"}
	for name, tc := range map[string]struct {
		props map[string]any
		want  string
	}{
		"a claim template": {with(vmAgentMinimal(), map[string]any{"claimTemplates": []any{
			map[string]any{"metadata": map[string]any{"name": "data"}, "spec": claim("50Gi")}}}), "claimTemplates[0].spec"},
		"the stateful storage": {with(vmAgentMinimal(), map[string]any{"statefulStorage": map[string]any{
			"volumeClaimTemplate": map[string]any{"spec": claim("50Gi")}}}), "statefulStorage.volumeClaimTemplate.spec"},
	} {
		if err := vmApply(t, &VMAgentHandler{}, "vm-agent", tc.props, p); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s over the maximum: err = %v, want a refusal naming %s", name, err, tc.want)
		}
	}
	under := with(vmAgentMinimal(), map[string]any{"claimTemplates": []any{map[string]any{"spec": claim("5Gi")}}})
	if err := vmApply(t, &VMAgentHandler{}, "vm-agent", under, p); err != nil {
		t.Errorf("a claim template under the maximum: %v", err)
	}
}

// TestVMAgent_HPA: the operator's HorizontalPodAutoscaler scales the pods after
// admission between its bounds, so both are held to the replica maximum.
func TestVMAgent_HPA(t *testing.T) {
	limit := int32(3)
	p := &vmLimitsPolicy{maxReplicas: &limit}
	for name, tc := range map[string]struct {
		hpa  map[string]any
		want string
	}{
		"maxReplicas over": {map[string]any{"maxReplicas": 5}, "hpa.maxReplicas"},
		"minReplicas over": {map[string]any{"minReplicas": 4, "maxReplicas": 3}, "hpa.minReplicas"},
	} {
		err := vmApply(t, &VMAgentHandler{}, "vm-agent", with(vmAgentMinimal(), map[string]any{"hpa": tc.hpa}), p)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err = %v, want a refusal naming %s", name, err, tc.want)
		}
	}
	within := with(vmAgentMinimal(), map[string]any{"hpa": map[string]any{"minReplicas": 1, "maxReplicas": 3}})
	if err := vmApply(t, &VMAgentHandler{}, "vm-agent", within, p); err != nil {
		t.Errorf("an hpa within the maximum: %v", err)
	}
	if err := vmApply(t, &VMAgentHandler{}, "vm-agent", with(vmAgentMinimal(), map[string]any{"hpa": map[string]any{"maxReplicas": 50}}), &vmLimitsPolicy{}); err != nil {
		t.Errorf("no replica maximum: %v", err)
	}
}

// TestVMKinds_EmbeddedHPADefaultedZeros: wherever a spec of one of the
// kinds below embeds an autoscaler, its kind refuses an authored [] for every list the
// API server defaults in the HorizontalPodAutoscaler the operator creates
// (hpaDefaultedZeros): the type drops an empty list, so the default would take
// its place.
func TestVMKinds_EmbeddedHPADefaultedZeros(t *testing.T) {
	hpaType := reflect.TypeFor[vmv1beta1.EmbeddedHPA]()
	var hpaPaths func(typ reflect.Type, path string) []string
	hpaPaths = func(typ reflect.Type, path string) []string {
		for typ.Kind() == reflect.Pointer || typ.Kind() == reflect.Slice {
			typ = typ.Elem()
		}
		if typ == hpaType {
			return []string{path}
		}
		if typ.Kind() != reflect.Struct || (typ.PkgPath() != vmPkg && typ.PkgPath() != vmPkgV1) {
			return nil
		}
		var out []string
		_ = vmFields(typ, reflect.Value{}, func(name string, f reflect.StructField, _ reflect.Value) error {
			out = append(out, hpaPaths(f.Type, vmJoin(path, name))...)
			return nil
		})
		return out
	}
	// The HorizontalPodAutoscalerSpec path of each defaulted list, by the name
	// the embedded type gives it (`behaviour`, the operator's spelling).
	lists := map[string]string{
		"metrics":                      "metrics",
		"behaviour.scaleUp.policies":   "behavior.scaleUp.policies",
		"behaviour.scaleDown.policies": "behavior.scaleDown.policies",
	}
	if len(lists) != len(hpaDefaultedZeros.fields) {
		t.Fatalf("hpaDefaultedZeros lists %d fields, this test %d", len(hpaDefaultedZeros.fields), len(lists))
	}
	found := 0
	for name, kind := range map[string]struct {
		spec  reflect.Type
		zeros defaultedZeroFields
	}{
		"vm-agent":  {reflect.TypeFor[vmv1beta1.VMAgentSpec](), vmAgentKindValue.defaultedZeros},
		"vm-alert":  {reflect.TypeFor[vmv1beta1.VMAlertSpec](), vmAlertKindValue.defaultedZeros},
		"vm-single": {reflect.TypeFor[vmv1beta1.VMSingleSpec](), vmSingleKindValue.defaultedZeros},
		// The cluster kinds of operator/v1 embed one in each section.
		"vl-cluster": {reflect.TypeFor[vmv1.VLClusterSpec](), vlClusterKindValue.defaultedZeros},
		"vt-cluster": {reflect.TypeFor[vmv1.VTClusterSpec](), vtClusterKindValue.defaultedZeros},
		// A VMEstimator's select section embeds one; its storage section none.
		"vm-estimator": {reflect.TypeFor[vmv1.VMEstimatorSpec](), vmEstimatorKindValue.defaultedZeros},
	} {
		paths := hpaPaths(kind.spec, "")
		if name == "vm-estimator" && len(paths) != 1 {
			t.Errorf("%s: the walk finds %d autoscalers, want one, in select", name, len(paths))
		}
		if strings.HasSuffix(name, "-cluster") && len(paths) != 4 {
			t.Errorf("%s: the walk finds %d autoscalers, want one in each of the 4 pod sections", name, len(paths))
		}
		for _, path := range paths {
			found++
			for embedded, upstream := range lists {
				field := path + "." + embedded
				if got, want := kind.zeros.fields[field], hpaDefaultedZeros.fields[upstream]; got != want {
					t.Errorf("%s %s: defaulted zero %q, want %q", name, field, got, want)
				}
			}
		}
	}
	if found == 0 {
		t.Fatal("no spec embeds an autoscaler: the walk reads nothing")
	}

	props := with(vmAgentMinimal(), map[string]any{"hpa": map[string]any{"maxReplicas": 3, "metrics": []any{}}})
	_, err := (&VMAgentHandler{}).ToApplicationConfig(&oam.Component{Name: "web", Type: "vm-agent", Properties: props}, "default")
	if err == nil || !strings.Contains(err.Error(), "hpa.metrics") {
		t.Errorf("an authored empty hpa.metrics: err = %v, want a refusal naming hpa.metrics", err)
	}
}

// TestVMKinds_CredentialHeadersAndURLsReachEveryBlock: the header and URL checks
// are read by field, so they reach a VMAgent's remote write and each HTTP block
// of a VMAlert, whose HTTPAuth is inline.
func TestVMKinds_CredentialHeadersAndURLsReachEveryBlock(t *testing.T) {
	const secret = "s3cr3t-token-value"
	forbidden := &vmTestPolicy{forbidSecrets: true}
	auth := []any{"Authorization: Bearer " + secret}
	for name, tc := range map[string]struct {
		h     oam.ComponentHandler
		typ   string
		props map[string]any
		want  string
	}{
		"a remote write header": {&VMAgentHandler{}, "vm-agent", map[string]any{"remoteWrite": []any{
			map[string]any{"url": "http://vm.example:8428/api/v1/write", "headers": auth}}}, "remoteWrite[0].headers: [0]"},
		"a remote write URL": {&VMAgentHandler{}, "vm-agent", map[string]any{"remoteWrite": []any{
			map[string]any{"url": "http://u:" + secret + "@vm.example:8428/api/v1/write"}}}, "remoteWrite[0].url"},
		"an AWS STS endpoint": {&VMAgentHandler{}, "vm-agent", map[string]any{"remoteWrite": []any{
			map[string]any{"url": "http://vm.example:8428/api/v1/write", "aws": map[string]any{"stsEndpoint": "https://u:" + secret + "@sts.example"}}}},
			"remoteWrite[0].aws.stsEndpoint"},
		"an AWS EC2 endpoint": {&VMAgentHandler{}, "vm-agent", map[string]any{"remoteWrite": []any{
			map[string]any{"url": "http://vm.example:8428/api/v1/write", "aws": map[string]any{"ec2Endpoint": "https://u:" + secret + "@ec2.example"}}}},
			"remoteWrite[0].aws.ec2Endpoint"},
		"a bearer token file read over HTTP": {&VMAlertHandler{}, "vm-alert", map[string]any{"datasource": map[string]any{
			"url": "http://vm.example:8428", "bearerTokenFile": "https://reader:" + secret + "@creds.example/token"}}, "datasource.bearerTokenFile"},
		"a basic auth password file read over HTTP": {&VMAlertHandler{}, "vm-alert", map[string]any{"datasource": map[string]any{
			"url": "http://vm.example:8428", "basicAuth": map[string]any{"password_file": "https://reader:" + secret + "@creds.example/p"}}},
			"datasource.basicAuth.password_file"},
		"an OAuth2 client secret file read over HTTP": {&VMAgentHandler{}, "vm-agent", map[string]any{"remoteWrite": []any{map[string]any{
			"url": "http://vm.example:8428/api/v1/write", "oauth2": map[string]any{"client_id": map[string]any{"secret": map[string]any{"name": "o", "key": "id"}},
				"token_url": "https://idp.example/token", "client_secret_file": "https://reader:" + secret + "@creds.example/s"}}}},
			"remoteWrite[0].oauth2.client_secret_file"},
		"a rule path read over HTTP": {&VMAlertHandler{}, "vm-alert", with(vmAlertMinimal(), map[string]any{
			"rulePath": []any{"/etc/rules/a.yaml", "https://reader:" + secret + "@rules.example/alerts.yaml"}}), "rulePath[1]"},
		"a flag in extraArgs": {&VMAgentHandler{}, "vm-agent", with(vmAgentMinimal(), map[string]any{
			"extraArgs": map[string]any{"loggerFormat": "json", "remoteWrite.url": "https://u:" + secret + "@vm.example/api/v1/write"}}),
			"extraArgs[remoteWrite.url]"},
		"an OAuth2 endpoint parameter": {&VMAlertHandler{}, "vm-alert", map[string]any{"datasource": map[string]any{
			"url": "http://vm.example:8428", "oauth2": map[string]any{"client_id": map[string]any{"secret": map[string]any{"name": "o", "key": "id"}},
				"token_url": "https://idp.example/token", "endpoint_params": map[string]any{"resource": "https://u:" + secret + "@api.example"}}}},
			"datasource.oauth2.endpoint_params[resource]"},
		"a pointer to a string list": {&VMAgentHandler{}, "vm-agent", with(vmAgentMinimal(), map[string]any{
			"streamAggrConfig": map[string]any{"rules": []any{map[string]any{"interval": "1m", "outputs": []any{"total"},
				"drop_input_labels": []any{"https://u:" + secret + "@example.com"}}}}}),
			"streamAggrConfig.rules[0].drop_input_labels[0]"},
		"a URL as a header": {&VMAlertHandler{}, "vm-alert", map[string]any{"datasource": map[string]any{
			"url": "http://vm.example:8428", "headers": []any{"https://u:" + secret + "@example.com"}}}, "datasource.headers: [0]: password in the user info"},
		"a credential URL as a map key": {&VMAlertHandler{}, "vm-alert", map[string]any{"datasource": map[string]any{
			"url": "http://vm.example:8428", "oauth2": map[string]any{"client_id": map[string]any{"secret": map[string]any{"name": "o", "key": "id"}},
				"token_url": "https://idp.example/token", "endpoint_params": map[string]any{"https://u:" + secret + "@example.com": "x"}}}},
			"datasource.oauth2.endpoint_params[a key with a password]"},
		"a datasource header": {&VMAlertHandler{}, "vm-alert", map[string]any{"datasource": map[string]any{
			"url": "http://vm.example:8428", "headers": auth}}, "datasource.headers: [0]"},
		"a notifier URL": {&VMAlertHandler{}, "vm-alert", with(vmAlertMinimal(), map[string]any{"notifiers": []any{
			map[string]any{"url": "http://u:" + secret + "@am.example:9093"}}}), "notifiers[0].url"},
		"a remote read header": {&VMAlertHandler{}, "vm-alert", with(vmAlertMinimal(), map[string]any{"remoteRead": map[string]any{
			"url": "http://vm.example:8428", "headers": auth}}), "remoteRead.headers: [0]"},
	} {
		err := vmApply(t, tc.h, tc.typ, tc.props, forbidden)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err = %v, want a refusal naming %q", name, err, tc.want)
		} else if strings.Contains(err.Error(), secret) {
			t.Errorf("%s: the refusal quotes the credential: %v", name, err)
		}
	}
	// A file field that names a path holds no user info, and passes.
	path := map[string]any{"datasource": map[string]any{"url": "http://vm.example:8428", "bearerTokenFile": "/var/run/secrets/token"}}
	if err := vmApply(t, &VMAlertHandler{}, "vm-alert", path, forbidden); err != nil {
		t.Errorf("a bearer token file path: %v", err)
	}
	// Map values and list elements that are paths, numbers, plain flags or
	// URLs with no password pass.
	plain := with(vmAgentMinimal(), map[string]any{
		"extraArgs":      map[string]any{"tmpDataPath": "/data", "remoteWrite.queues": "16", "loggerFormat": "json", "remoteWrite.url": "https://vm.example/api/v1/write"},
		"externalLabels": map[string]any{"cluster": "prod-1"},
	})
	if err := vmApply(t, &VMAgentHandler{}, "vm-agent", plain, forbidden); err != nil {
		t.Errorf("plain map values: %v", err)
	}
	rules := with(vmAlertMinimal(), map[string]any{"rulePath": []any{"/etc/rules/*.yaml", "https://rules.example/alerts.yaml"}})
	if err := vmApply(t, &VMAlertHandler{}, "vm-alert", rules, forbidden); err != nil {
		t.Errorf("rule paths with no password: %v", err)
	}
}

// TestVMAgent_BytesString: the copied BytesString reads a size as the operator's
// does, refuses one that is not a size, and reads a null as absent, where the
// operator's method writes "0".
func TestVMAgent_BytesString(t *testing.T) {
	rw := func(v any) map[string]any {
		return map[string]any{"remoteWrite": []any{map[string]any{"url": "http://vm.example:8428/api/v1/write", "maxDiskUsage": v}}}
	}
	for name, v := range map[string]any{"a size": "10GiB", "a number": 1024} {
		if _, err := (&VMAgentHandler{}).ToApplicationConfig(&oam.Component{Name: "web", Type: "vm-agent", Properties: rw(v)}, "default"); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := (&VMAgentHandler{}).ToApplicationConfig(&oam.Component{Name: "web", Type: "vm-agent", Properties: rw("ten gigs")}, "default"); err == nil {
		t.Error("a value that is not a size is built")
	}
	var bs vmv1beta1.BytesString
	if err := bs.UnmarshalJSON([]byte("null")); err != nil || bs != "" {
		t.Errorf("null: %q, %v; want it absent", bs, err)
	}
}

// TestVMKinds_ReloaderImageOnlyWhenStarted: under an allowlist an unset
// configReloaderImage is refused only where the operator starts a reloader: a
// default VMAgent does (ingestOnlyMode absent reads as false), a default VMAlert
// does not (it selects no rule).
func TestVMKinds_ReloaderImageOnlyWhenStarted(t *testing.T) {
	listed := &vmTestPolicy{allowed: []string{"registry.example"}}
	image := map[string]any{"repository": "registry.example/team/app", "tag": "1.2.3"}
	for name, tc := range map[string]struct {
		h      oam.ComponentHandler
		typ    string
		props  map[string]any
		starts bool
	}{
		"a default VMAgent":                    {&VMAgentHandler{}, "vm-agent", vmAgentMinimal(), true},
		"an ingest-only VMAgent":               {&VMAgentHandler{}, "vm-agent", with(vmAgentMinimal(), map[string]any{"ingestOnlyMode": true}), false},
		"an ingest-only VMAgent with a secret": {&VMAgentHandler{}, "vm-agent", map[string]any{"ingestOnlyMode": true, "remoteWrite": []any{map[string]any{"url": "http://vm.example", "basicAuth": map[string]any{"password": map[string]any{"name": "rw", "key": "p"}}}}}, true},
		"an ingest-only VMAgent with a URL relabel": {&VMAgentHandler{}, "vm-agent", map[string]any{"ingestOnlyMode": true, "remoteWrite": []any{map[string]any{"url": "http://vm.example",
			"inlineUrlRelabelConfig": []any{map[string]any{"targetLabel": "env", "replacement": "prod"}}}}}, true},
		"a default VMAlert":                {&VMAlertHandler{}, "vm-alert", vmAlertMinimal(), false},
		"a VMAlert selecting every rule":   {&VMAlertHandler{}, "vm-alert", with(vmAlertMinimal(), map[string]any{"selectAllByDefault": true}), true},
		"a VMAlert with a rule selector":   {&VMAlertHandler{}, "vm-alert", with(vmAlertMinimal(), map[string]any{"ruleSelector": map[string]any{"matchLabels": map[string]any{"a": "b"}}}), true},
		"a VMAlert with a namespace match": {&VMAlertHandler{}, "vm-alert", with(vmAlertMinimal(), map[string]any{"ruleNamespaceSelector": map[string]any{}}), true},
	} {
		tc.props["image"] = image
		err := vmApply(t, tc.h, tc.typ, tc.props, listed)
		switch {
		case tc.starts && (err == nil || !strings.Contains(err.Error(), "configReloaderImage: unset")):
			t.Errorf("%s starts a reloader: err = %v, want one naming configReloaderImage", name, err)
		case !tc.starts && err != nil:
			t.Errorf("%s starts no reloader: %v", name, err)
		}
	}
}

// TestVMKinds_AuthoredZerosAreCarried: the kind fields the operator fills when
// they are absent are pointers, so an authored 0 or false reaches the object
// (see TestVMSingle_AuthoredZerosAreCarried for the shared ones).
func TestVMKinds_AuthoredZerosAreCarried(t *testing.T) {
	zeros := map[string]any{"shardCount": float64(0), "ingestOnlyMode": false, "replicaCount": float64(0)}
	cfg, err := (&VMAgentHandler{}).ToApplicationConfig(&oam.Component{Name: "web", Type: "vm-agent", Properties: with(vmAgentMinimal(), zeros)}, "default")
	if err != nil {
		t.Fatal(err)
	}
	objs, err := cfg.Generate(stack.NewApplication("web", "default", cfg))
	if err != nil || len(objs) != 1 {
		t.Fatalf("generate: %d objects, err %v", len(objs), err)
	}
	raw, err := json.Marshal(*objs[0])
	if err != nil {
		t.Fatal(err)
	}
	var obj struct {
		Spec map[string]any `json:"spec"`
	}
	if err := json.Unmarshal(raw, &obj); err != nil {
		t.Fatal(err)
	}
	for key, want := range zeros {
		if got, ok := obj.Spec[key]; !ok || got != want {
			t.Errorf("%s: authored %v, written %v (present %v)", key, want, got, ok)
		}
	}
}

// TestVMAgent_WalkPlaces and TestVMAlert_WalkPlaces pin every place the walk of
// each kind reaches, so a field a version bump adds that the walk would reach
// fails here.
func TestVMAgent_WalkPlaces(t *testing.T) {
	want := []string{
		"apiServerConfig: explicit-secret",
		"apiServerConfig.host: explicit-secret",
		"claimTemplates[].spec: storage-maximum",
		"configReloaderResources: resource-maximum",
		"containers[]: container-capability,explicit-secret,privileged,registry",
		"containers[].resources: resource-maximum",
		"extraEnvs[]: explicit-secret",
		"initContainers[]: container-capability,explicit-secret,privileged,registry",
		"initContainers[].resources: resource-maximum",
		"license: explicit-secret",
		"livenessProbe: explicit-secret",
		"readinessProbe: explicit-secret",
		"remoteWrite[].aws.ec2Endpoint: explicit-secret",
		"remoteWrite[].aws.stsEndpoint: explicit-secret",
		"remoteWrite[].headers: explicit-secret",
		"remoteWrite[].oauth2.proxy_url: explicit-secret",
		"remoteWrite[].oauth2.token_url: explicit-secret",
		"remoteWrite[].proxyURL: explicit-secret",
		"remoteWrite[].url: explicit-secret",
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
		"statefulStorage.volumeClaimTemplate.spec: storage-maximum",
		"volumes[]: host-path,registry,storage-maximum",
	}
	if got := vmWalkPlaces(reflect.TypeFor[vmv1beta1.VMAgentSpec]()); !slices.Equal(got, want) {
		t.Errorf("places of a VMAgent:\n%s", strings.Join(got, "\n"))
	}
}

func TestVMAlert_WalkPlaces(t *testing.T) {
	want := []string{
		"configReloaderResources: resource-maximum",
		"containers[]: container-capability,explicit-secret,privileged,registry",
		"containers[].resources: resource-maximum",
		"datasource.headers: explicit-secret",
		"datasource.oauth2.proxy_url: explicit-secret",
		"datasource.oauth2.token_url: explicit-secret",
		"datasource.url: explicit-secret",
		"extraEnvs[]: explicit-secret",
		"initContainers[]: container-capability,explicit-secret,privileged,registry",
		"initContainers[].resources: resource-maximum",
		"license: explicit-secret",
		"livenessProbe: explicit-secret",
		"notifier.headers: explicit-secret",
		"notifier.oauth2.proxy_url: explicit-secret",
		"notifier.oauth2.token_url: explicit-secret",
		"notifier.url: explicit-secret",
		"notifiers[].headers: explicit-secret",
		"notifiers[].oauth2.proxy_url: explicit-secret",
		"notifiers[].oauth2.token_url: explicit-secret",
		"notifiers[].url: explicit-secret",
		"readinessProbe: explicit-secret",
		"remoteRead.headers: explicit-secret",
		"remoteRead.oauth2.proxy_url: explicit-secret",
		"remoteRead.oauth2.token_url: explicit-secret",
		"remoteRead.url: explicit-secret",
		"remoteWrite.headers: explicit-secret",
		"remoteWrite.oauth2.proxy_url: explicit-secret",
		"remoteWrite.oauth2.token_url: explicit-secret",
		"remoteWrite.url: explicit-secret",
		"resources: resource-maximum",
		"securityContext: container-capability,privileged",
		"serviceScrapeSpec.endpoints[].oauth2.proxy_url: explicit-secret",
		"serviceScrapeSpec.endpoints[].oauth2.token_url: explicit-secret",
		"serviceScrapeSpec.endpoints[].proxyURL: explicit-secret",
		"serviceScrapeSpec.endpoints[].vm_scrape_params.headers: explicit-secret",
		"serviceScrapeSpec.endpoints[].vm_scrape_params.proxy_client_config.oauth2.proxy_url: explicit-secret",
		"serviceScrapeSpec.endpoints[].vm_scrape_params.proxy_client_config.oauth2.token_url: explicit-secret",
		"startupProbe: explicit-secret",
		"volumes[]: host-path,registry,storage-maximum",
	}
	if got := vmWalkPlaces(reflect.TypeFor[vmv1beta1.VMAlertSpec]()); !slices.Equal(got, want) {
		t.Errorf("places of a VMAlert:\n%s", strings.Join(got, "\n"))
	}
}
