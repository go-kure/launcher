package components

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"

	vmv1beta1 "github.com/go-kure/kure/pkg/kubernetes/victoriametrics/api/v1beta1"

	"github.com/go-kure/launcher/pkg/oam"
)

// vmSecretProbe is a value no refusal may quote.
const vmSecretProbe = "s3cr3t-probe"

// TestVMAlertmanager_ExplicitSecrets: each credential written into a
// VMAlertmanager or a VMAlertmanagerConfig is refused under a policy that forbids
// explicit secrets, without quoting it, and passes where the policy allows them.
func TestVMAlertmanager_ExplicitSecrets(t *testing.T) {
	alertmanager, config := &VMAlertmanagerHandler{}, &VMAlertmanagerConfigHandler{}
	credentialURL := "http://user:" + vmSecretProbe + "@vm.example:8428"
	headers := map[string]any{"http_headers": map[string]any{"Authorization": map[string]any{"values": []any{"Bearer " + vmSecretProbe}}}}
	receiver := func(kind string, entry map[string]any) map[string]any {
		return map[string]any{
			"route":     map[string]any{"receiver": "team"},
			"receivers": []any{map[string]any{"name": "team", kind: []any{entry}}},
		}
	}
	webhook := map[string]any{"webhook_url": "https://hooks.example/" + vmSecretProbe}
	for _, tc := range []struct {
		name    string
		handler oam.ComponentHandler
		typ     string
		props   map[string]any
		want    string
	}{
		{"a raw configuration", alertmanager, "vm-alertmanager",
			map[string]any{"configRawYaml": "global:\n  smtp_auth_password: " + vmSecretProbe}, "configRawYaml"},
		{"web basic auth users", alertmanager, "vm-alertmanager",
			map[string]any{"webConfig": map[string]any{"basic_auth_users": map[string]any{"admin": vmSecretProbe}}}, "webConfig: basic_auth_users"},
		{"a tracing header", alertmanager, "vm-alertmanager",
			map[string]any{"tracingConfig": map[string]any{"endpoint": "otel:4317", "headers": map[string]any{"authorization": vmSecretProbe}}}, "tracingConfig: headers: authorization"},
		{"an HTTP client header", alertmanager, "vm-alertmanager",
			map[string]any{"eventRecorder": map[string]any{"webhookOutputs": []any{map[string]any{"url": "http://events.example", "httpConfig": headers}}}},
			"http_headers.Authorization.values"},
		{"a receiver's header", config, "vm-alertmanager-config",
			receiver("webhook_configs", map[string]any{"url": "http://hooks.example", "http_config": headers}), "http_headers.Authorization.values"},
		{"a header value that is a URL with a password", config, "vm-alertmanager-config",
			receiver("webhook_configs", map[string]any{"url": "http://hooks.example", "http_config": map[string]any{
				"http_headers": map[string]any{"X-Forward": map[string]any{"values": []any{credentialURL}}}}}), "http_headers.X-Forward.values[0]"},
		{"a Discord webhook", config, "vm-alertmanager-config", receiver("discord_configs", webhook), "webhook_url"},
		{"a Teams webhook", config, "vm-alertmanager-config", receiver("msteams_configs", webhook), "webhook_url"},
		{"a Teams v2 webhook", config, "vm-alertmanager-config", receiver("msteamsv2_configs", webhook), "webhook_url"},
		{"a Jira custom field", config, "vm-alertmanager-config",
			receiver("jira_configs", map[string]any{"project": "OPS", "issue_type": "Bug",
				"custom_fields": map[string]any{"link": map[string]any{"href": credentialURL}}}), "custom_fields.link"},
		{"a child route", config, "vm-alertmanager-config",
			map[string]any{"route": map[string]any{"receiver": "team", "routes": []any{map[string]any{"routes": []any{map[string]any{"receiver": credentialURL}}}}}}, "routes[0]"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := vmApply(t, tc.handler, tc.typ, tc.props, &vmTestPolicy{forbidSecrets: true})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want a refusal naming %q", err, tc.want)
			}
			if strings.Contains(err.Error(), vmSecretProbe) {
				t.Errorf("the refusal quotes the credential: %v", err)
			}
			if err := vmApply(t, tc.handler, tc.typ, tc.props, &vmTestPolicy{}); err != nil {
				t.Errorf("where explicit secrets are allowed: %v", err)
			}
		})
	}
}

// TestVMAlertmanager_HeaderNameIsWrittenAsAPath: the refusal of a header value
// that is a URL with a password writes the header's name as every path does
// (go-kure/launcher#1878, go-kure/launcher#1974): a name that is not Readable is
// never written, a Readable name that holds a dot is quoted in brackets, and a
// plain name is written as it is.
func TestVMAlertmanager_HeaderNameIsWrittenAsAPath(t *testing.T) {
	credentialURL := "http://user:" + vmSecretProbe + "@vm.example:8428"
	for _, tc := range []struct {
		name, header, segment string
	}{
		{"a name that is not Readable", "X private", ".[a key that could not be read]"},
		{"a name that holds a dot", "X.Forward", `["X.Forward"]`},
		{"a plain name", "X-Forward", ".X-Forward"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			props := map[string]any{
				"route": map[string]any{"receiver": "team"},
				"receivers": []any{map[string]any{"name": "team", "webhook_configs": []any{map[string]any{
					"url": "http://hooks.example", "http_config": map[string]any{
						"http_headers": map[string]any{tc.header: map[string]any{"values": []any{credentialURL}}}}}}}},
			}
			err := vmApply(t, &VMAlertmanagerConfigHandler{}, "vm-alertmanager-config", props, &vmTestPolicy{forbidSecrets: true})
			want := "http_headers" + tc.segment + ".values[0]"
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Fatalf("err = %v, want a refusal naming %q", err, want)
			}
			if strings.Contains(err.Error(), vmSecretProbe) || strings.Contains(err.Error(), "X private") {
				t.Errorf("the refusal writes what it must not: %v", err)
			}
		})
	}
}

// TestVMAlertmanager_SecretReferencesPass: the forms that name a Secret pass
// under a policy that forbids explicit secrets.
func TestVMAlertmanager_SecretReferencesPass(t *testing.T) {
	ref := map[string]any{"name": "hooks", "key": "url"}
	props := map[string]any{
		"route": map[string]any{"receiver": "team", "routes": []any{map[string]any{"receiver": "team"}}},
		"receivers": []any{map[string]any{"name": "team",
			"discord_configs": []any{map[string]any{"webhook_url_secret": ref}},
			"webhook_configs": []any{map[string]any{"url": "http://hooks.example", "http_config": map[string]any{
				"http_headers": map[string]any{"Authorization": map[string]any{"secrets": []any{ref}}}}}},
		}},
	}
	if err := vmApply(t, &VMAlertmanagerConfigHandler{}, "vm-alertmanager-config", props, &vmTestPolicy{forbidSecrets: true}); err != nil {
		t.Errorf("a configuration that names Secrets: %v", err)
	}
}

// TestVMAlertmanagerConfig_JiraFieldNameNotQuoted: a Go caller can give a
// custom field a number no float64 holds. The field is still read, and a name
// that is a URL with a password is never written into the refusal.
func TestVMAlertmanagerConfig_JiraFieldNameNotQuoted(t *testing.T) {
	props := map[string]any{
		"route": map[string]any{"receiver": "team"},
		"receivers": []any{map[string]any{"name": "team", "jira_configs": []any{map[string]any{
			"project": "OPS", "issue_type": "Bug",
			"custom_fields": map[string]any{"http://user:" + vmSecretProbe + "@vm.example": json.Number("1e400")},
		}}}},
	}
	err := vmApply(t, &VMAlertmanagerConfigHandler{}, "vm-alertmanager-config", props, &vmTestPolicy{forbidSecrets: true})
	if err == nil || !strings.Contains(err.Error(), "[a key with a password]") || strings.Contains(err.Error(), vmSecretProbe) {
		t.Errorf("err = %v, want a refusal locating the key and not quoting it", err)
	}
}

// TestVM_MapKeyLabel:a map key that is itself a URL with user info is located
// by what the check saw in it, and never written into the refusal.
func TestVM_MapKeyLabel(t *testing.T) {
	for _, tc := range []struct{ key, want string }{
		{"http://user:" + vmSecretProbe + "@vm.example", "[a key with a password]"},
		{"http://user:" + vmSecretProbe + "/%zz@vm.example", "[a key with user info]"},
	} {
		props := map[string]any{"extraArgs": map[string]any{tc.key: "1"}}
		err := vmApply(t, &VMAlertmanagerHandler{}, "vm-alertmanager", props, &vmTestPolicy{forbidSecrets: true})
		if err == nil || !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), vmSecretProbe) {
			t.Errorf("err = %v, want a refusal locating %q and not quoting the key", err, tc.want)
		}
	}
}

// TestVMAlertmanager_Bounds: the bounds of the kind itself, beside the walk's:
// replicas, host network, vpa, the images, and the claims.
func TestVMAlertmanager_Bounds(t *testing.T) {
	h := &VMAlertmanagerHandler{}
	claim := map[string]any{"spec": map[string]any{"resources": map[string]any{"requests": map[string]any{"storage": "100Gi"}}}}
	for _, tc := range []struct {
		name   string
		props  map[string]any
		policy oam.EnvironmentPolicy
		want   string
	}{
		{"replicas", map[string]any{"replicaCount": 5}, &vmBoundPolicy{}, "replicaCount"},
		{"host network", map[string]any{"hostNetwork": true}, &vmBoundPolicy{}, "hostNetwork"},
		{"vpa under a cpu maximum", map[string]any{"vpa": map[string]any{}}, &vmTestPolicy{maxCPU: "1"}, "vpa"},
		{"the image left to the operator", map[string]any{}, &vmTestPolicy{allowed: []string{"registry.example"}}, "image.repository"},
		{"the reloader image left to the operator",
			map[string]any{"image": map[string]any{"repository": "registry.example/am", "tag": "v1"}},
			&vmTestPolicy{allowed: []string{"registry.example"}}, "configReloaderImage"},
		{"the storage claim", map[string]any{"storage": map[string]any{"volumeClaimTemplate": claim}}, &vmBoundPolicy{}, "storage.volumeClaimTemplate.spec"},
		{"a claim template", map[string]any{"claimTemplates": []any{claim}}, &vmBoundPolicy{}, "claimTemplates[0].spec"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := vmApply(t, h, "vm-alertmanager", tc.props, tc.policy)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("err = %v, want a refusal naming %q", err, tc.want)
			}
		})
	}
}

// vmBoundPolicy bounds the replicas and the storage.
type vmBoundPolicy struct{ oam.NoopPolicy }

func (*vmBoundPolicy) MaxReplicas() *int32    { n := int32(3); return &n }
func (*vmBoundPolicy) MaxStorageSize() string { return "10Gi" }

func TestVMAlertmanager_WalkPlaces(t *testing.T) {
	got := vmWalkPlaces(reflect.TypeFor[vmv1beta1.VMAlertmanagerSpec]())
	if !slices.Equal(got, vmAlertmanagerPlaces) {
		t.Errorf("places of a VMAlertmanager:\n%s", strings.Join(got, "\n"))
	}
	got = vmWalkPlaces(reflect.TypeFor[vmv1beta1.VMAlertmanagerConfigSpec]())
	if !slices.Equal(got, vmAlertmanagerConfigPlaces) {
		t.Errorf("places of a VMAlertmanagerConfig:\n%s", strings.Join(got, "\n"))
	}
}

var vmAlertmanagerPlaces = []string{
	"claimTemplates[].spec: storage-maximum",
	"configReloaderResources: resource-maximum",
	"containers[]: container-capability,explicit-secret,privileged,registry",
	"containers[].resources: resource-maximum",
	"eventRecorder.webhookOutputs[].httpConfig: explicit-secret",
	"eventRecorder.webhookOutputs[].httpConfig.oauth2.proxy_url: explicit-secret",
	"eventRecorder.webhookOutputs[].httpConfig.oauth2.token_url: explicit-secret",
	"eventRecorder.webhookOutputs[].httpConfig.proxyURL: explicit-secret",
	"eventRecorder.webhookOutputs[].url: explicit-secret",
	"externalURL: explicit-secret",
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
	"storage.volumeClaimTemplate.spec: storage-maximum",
	"tracingConfig: explicit-secret",
	"tracingConfig.endpoint: explicit-secret",
	"volumes[]: host-path,registry,storage-maximum",
	"webConfig: explicit-secret",
}

var vmAlertmanagerConfigPlaces = []string{
	"receivers[].discord_configs[]: explicit-secret",
	"receivers[].discord_configs[].avatar_url: explicit-secret",
	"receivers[].discord_configs[].http_config: explicit-secret",
	"receivers[].discord_configs[].http_config.oauth2.proxy_url: explicit-secret",
	"receivers[].discord_configs[].http_config.oauth2.token_url: explicit-secret",
	"receivers[].discord_configs[].http_config.proxyURL: explicit-secret",
	"receivers[].discord_configs[].webhook_url: explicit-secret",
	"receivers[].email_configs[].smarthost: explicit-secret",
	"receivers[].incidentio_configs[].http_config: explicit-secret",
	"receivers[].incidentio_configs[].http_config.oauth2.proxy_url: explicit-secret",
	"receivers[].incidentio_configs[].http_config.oauth2.token_url: explicit-secret",
	"receivers[].incidentio_configs[].http_config.proxyURL: explicit-secret",
	"receivers[].incidentio_configs[].url: explicit-secret",
	"receivers[].jira_configs[]: explicit-secret",
	"receivers[].jira_configs[].api_url: explicit-secret",
	"receivers[].jira_configs[].http_config: explicit-secret",
	"receivers[].jira_configs[].http_config.oauth2.proxy_url: explicit-secret",
	"receivers[].jira_configs[].http_config.oauth2.token_url: explicit-secret",
	"receivers[].jira_configs[].http_config.proxyURL: explicit-secret",
	"receivers[].mattermost_configs[].attachments[].image_url: explicit-secret",
	"receivers[].mattermost_configs[].attachments[].thumb_url: explicit-secret",
	"receivers[].mattermost_configs[].http_config: explicit-secret",
	"receivers[].mattermost_configs[].http_config.oauth2.proxy_url: explicit-secret",
	"receivers[].mattermost_configs[].http_config.oauth2.token_url: explicit-secret",
	"receivers[].mattermost_configs[].http_config.proxyURL: explicit-secret",
	"receivers[].mattermost_configs[].icon_url: explicit-secret",
	"receivers[].mattermost_configs[].url: explicit-secret",
	"receivers[].msteams_configs[]: explicit-secret",
	"receivers[].msteams_configs[].http_config: explicit-secret",
	"receivers[].msteams_configs[].http_config.oauth2.proxy_url: explicit-secret",
	"receivers[].msteams_configs[].http_config.oauth2.token_url: explicit-secret",
	"receivers[].msteams_configs[].http_config.proxyURL: explicit-secret",
	"receivers[].msteams_configs[].webhook_url: explicit-secret",
	"receivers[].msteamsv2_configs[]: explicit-secret",
	"receivers[].msteamsv2_configs[].http_config: explicit-secret",
	"receivers[].msteamsv2_configs[].http_config.oauth2.proxy_url: explicit-secret",
	"receivers[].msteamsv2_configs[].http_config.oauth2.token_url: explicit-secret",
	"receivers[].msteamsv2_configs[].http_config.proxyURL: explicit-secret",
	"receivers[].msteamsv2_configs[].webhook_url: explicit-secret",
	"receivers[].opsgenie_configs[].apiURL: explicit-secret",
	"receivers[].opsgenie_configs[].http_config: explicit-secret",
	"receivers[].opsgenie_configs[].http_config.oauth2.proxy_url: explicit-secret",
	"receivers[].opsgenie_configs[].http_config.oauth2.token_url: explicit-secret",
	"receivers[].opsgenie_configs[].http_config.proxyURL: explicit-secret",
	"receivers[].pagerduty_configs[].client_url: explicit-secret",
	"receivers[].pagerduty_configs[].http_config: explicit-secret",
	"receivers[].pagerduty_configs[].http_config.oauth2.proxy_url: explicit-secret",
	"receivers[].pagerduty_configs[].http_config.oauth2.token_url: explicit-secret",
	"receivers[].pagerduty_configs[].http_config.proxyURL: explicit-secret",
	"receivers[].pagerduty_configs[].url: explicit-secret",
	"receivers[].pushover_configs[].http_config: explicit-secret",
	"receivers[].pushover_configs[].http_config.oauth2.proxy_url: explicit-secret",
	"receivers[].pushover_configs[].http_config.oauth2.token_url: explicit-secret",
	"receivers[].pushover_configs[].http_config.proxyURL: explicit-secret",
	"receivers[].pushover_configs[].url: explicit-secret",
	"receivers[].rocketchat_configs[].actions[].url: explicit-secret",
	"receivers[].rocketchat_configs[].api_url: explicit-secret",
	"receivers[].rocketchat_configs[].http_config: explicit-secret",
	"receivers[].rocketchat_configs[].http_config.oauth2.proxy_url: explicit-secret",
	"receivers[].rocketchat_configs[].http_config.oauth2.token_url: explicit-secret",
	"receivers[].rocketchat_configs[].http_config.proxyURL: explicit-secret",
	"receivers[].rocketchat_configs[].icon_url: explicit-secret",
	"receivers[].rocketchat_configs[].image_url: explicit-secret",
	"receivers[].rocketchat_configs[].thumb_url: explicit-secret",
	"receivers[].slack_configs[].actions[].url: explicit-secret",
	"receivers[].slack_configs[].http_config: explicit-secret",
	"receivers[].slack_configs[].http_config.oauth2.proxy_url: explicit-secret",
	"receivers[].slack_configs[].http_config.oauth2.token_url: explicit-secret",
	"receivers[].slack_configs[].http_config.proxyURL: explicit-secret",
	"receivers[].slack_configs[].icon_url: explicit-secret",
	"receivers[].slack_configs[].image_url: explicit-secret",
	"receivers[].slack_configs[].thumb_url: explicit-secret",
	"receivers[].sns_configs[].api_url: explicit-secret",
	"receivers[].sns_configs[].http_config: explicit-secret",
	"receivers[].sns_configs[].http_config.oauth2.proxy_url: explicit-secret",
	"receivers[].sns_configs[].http_config.oauth2.token_url: explicit-secret",
	"receivers[].sns_configs[].http_config.proxyURL: explicit-secret",
	"receivers[].telegram_configs[].api_url: explicit-secret",
	"receivers[].telegram_configs[].http_config: explicit-secret",
	"receivers[].telegram_configs[].http_config.oauth2.proxy_url: explicit-secret",
	"receivers[].telegram_configs[].http_config.oauth2.token_url: explicit-secret",
	"receivers[].telegram_configs[].http_config.proxyURL: explicit-secret",
	"receivers[].victorops_configs[].api_url: explicit-secret",
	"receivers[].victorops_configs[].http_config: explicit-secret",
	"receivers[].victorops_configs[].http_config.oauth2.proxy_url: explicit-secret",
	"receivers[].victorops_configs[].http_config.oauth2.token_url: explicit-secret",
	"receivers[].victorops_configs[].http_config.proxyURL: explicit-secret",
	"receivers[].webex_configs[].api_url: explicit-secret",
	"receivers[].webex_configs[].http_config: explicit-secret",
	"receivers[].webex_configs[].http_config.oauth2.proxy_url: explicit-secret",
	"receivers[].webex_configs[].http_config.oauth2.token_url: explicit-secret",
	"receivers[].webex_configs[].http_config.proxyURL: explicit-secret",
	"receivers[].webhook_configs[].http_config: explicit-secret",
	"receivers[].webhook_configs[].http_config.oauth2.proxy_url: explicit-secret",
	"receivers[].webhook_configs[].http_config.oauth2.token_url: explicit-secret",
	"receivers[].webhook_configs[].http_config.proxyURL: explicit-secret",
	"receivers[].webhook_configs[].url: explicit-secret",
	"receivers[].wechat_configs[].api_url: explicit-secret",
	"receivers[].wechat_configs[].http_config: explicit-secret",
	"receivers[].wechat_configs[].http_config.oauth2.proxy_url: explicit-secret",
	"receivers[].wechat_configs[].http_config.oauth2.token_url: explicit-secret",
	"receivers[].wechat_configs[].http_config.proxyURL: explicit-secret",
	"route: explicit-secret",
}

// vmAlertmanagerOpenNodes and vmAlertmanagerConfigOpenNodes are the nodes of
// each kind's CRD the type goes below (kind_api_sets_internal_test.go,
// apiSetKind.open).
var vmAlertmanagerOpenNodes = vmOpen(
	"affinity", "containers[]", "dnsConfig", "eventRecorder.webhookOutputs[].httpConfig.oauth2.tls_config",
	"extraEnvs[]", "initContainers[]", "livenessProbe", "readinessProbe", "securityContext", "serviceScrapeSpec",
	"serviceSpec.spec", "startupProbe", "topologySpreadConstraints[]", "volumes[]",
)

var vmAlertmanagerConfigOpenNodes = vmOpen(
	"receivers[].discord_configs[].http_config.oauth2.tls_config",
	"receivers[].incidentio_configs[].http_config",
	"receivers[].jira_configs[].http_config",
	"receivers[].mattermost_configs[].http_config",
	"receivers[].msteams_configs[].http_config.oauth2.tls_config",
	"receivers[].msteamsv2_configs[].http_config",
	"receivers[].opsgenie_configs[].http_config",
	"receivers[].pagerduty_configs[].http_config",
	"receivers[].pushover_configs[].http_config",
	"receivers[].rocketchat_configs[].http_config",
	"receivers[].slack_configs[].http_config",
	"receivers[].sns_configs[].http_config.oauth2.tls_config",
	"receivers[].telegram_configs[].http_config",
	"receivers[].victorops_configs[].http_config.oauth2.tls_config",
	"receivers[].webex_configs[].http_config.oauth2.tls_config",
	"receivers[].webhook_configs[].http_config",
	"receivers[].wechat_configs[].http_config.oauth2.tls_config",
)
