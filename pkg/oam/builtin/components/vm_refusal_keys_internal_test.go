package components

import (
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
)

// nameProbe is text the rows below write into a map key beside spaces
// (go-kure/launcher#1878, go-kure/launcher#1982). A key that holds it is not
// Readable, so no refusal may write that key, and so none may hold the probe.
const nameProbe = "name-probe-1982"

// vmKeyCase is one place of a VictoriaMetrics kind that writes an authored key
// or name into a refusal, with the text the refusal must hold. Both the typed
// component and the raw route (TestRawObjects_VMRefusalsWriteNoUnreadableKey) read
// the same rows.
type vmKeyCase struct {
	name    string
	handler oam.ComponentHandler
	typ     string
	// kind is the kind of the raw object the component projects, in
	// operator.victoriametrics.com/v1beta1.
	kind string
	// props is the component's properties, which is the spec of the raw object.
	props map[string]any
	// want is the path the refusal names. absent is text it must not hold.
	want   string
	absent []string
}

// vmKeyCases are the writers of vm_common.go that print a map key or a header
// name: a Jira custom field, an HTTP client header, a tracing header, and the key
// of a map of strings (a node selector). A key that is not Readable is written
// as the placeholder, a Readable key that holds a dot as a path writes it.
func vmKeyCases() []vmKeyCase {
	const unread = "[a key that could not be read]"
	credURL := "http://user:" + vmSecretProbe + "@vm.example:8428"
	config, alertmanager, single := &VMAlertmanagerConfigHandler{}, &VMAlertmanagerHandler{}, &VMSingleHandler{}
	jira := func(fields map[string]any) map[string]any {
		return map[string]any{
			"route": map[string]any{"receiver": "team"},
			"receivers": []any{map[string]any{"name": "team", "jira_configs": []any{map[string]any{
				"project": "OPS", "issue_type": "Bug", "custom_fields": fields}}}},
		}
	}
	webhook := func(headers map[string]any) map[string]any {
		return map[string]any{
			"route": map[string]any{"receiver": "team"},
			"receivers": []any{map[string]any{"name": "team", "webhook_configs": []any{map[string]any{
				"url": "http://hooks.example", "http_config": map[string]any{"http_headers": headers}}}}},
		}
	}
	tracing := func(headers map[string]any) map[string]any {
		return map[string]any{"tracingConfig": map[string]any{"endpoint": "otel:4317", "headers": headers}}
	}
	return []vmKeyCase{
		{"a Jira custom field name that is not Readable", config, "vm-alertmanager-config", "VMAlertmanagerConfig",
			jira(map[string]any{"field one " + nameProbe: map[string]any{"href": credURL}}),
			"custom_fields." + unread, []string{nameProbe, vmSecretProbe}},
		{"a Jira custom field name that holds a dot", config, "vm-alertmanager-config", "VMAlertmanagerConfig",
			jira(map[string]any{"a.b": map[string]any{"href": credURL}}),
			`custom_fields["a.b"]`, []string{vmSecretProbe}},
		{"a Jira custom field name that is plain", config, "vm-alertmanager-config", "VMAlertmanagerConfig",
			jira(map[string]any{"link": map[string]any{"href": credURL}}),
			"custom_fields.link", []string{vmSecretProbe}},
		// A credential header is told by its name trimmed, so its key can hold
		// nothing but white space beside the name. The path still names the key as it
		// was written, which is not Readable.
		{"an HTTP header with spaces round a credential name", config, "vm-alertmanager-config", "VMAlertmanagerConfig",
			webhook(map[string]any{" Authorization ": map[string]any{"values": []any{"Bearer " + vmSecretProbe}}}),
			"http_headers." + unread + ".values", []string{"http_headers.Authorization", vmSecretProbe}},
		{"an HTTP header with a credential name in lower case", config, "vm-alertmanager-config", "VMAlertmanagerConfig",
			webhook(map[string]any{"authorization": map[string]any{"values": []any{"Bearer " + vmSecretProbe}}}),
			"http_headers.authorization.values", []string{vmSecretProbe}},
		{"a tracing header with spaces round a credential name", alertmanager, "vm-alertmanager", "VMAlertmanager",
			tracing(map[string]any{" authorization ": vmSecretProbe}),
			"headers: " + unread, []string{"headers: authorization", vmSecretProbe}},
		{"a tracing header with a credential name in lower case", alertmanager, "vm-alertmanager", "VMAlertmanager",
			tracing(map[string]any{"authorization": vmSecretProbe}),
			"headers: authorization", []string{vmSecretProbe}},
		// A header an extra rule names is a JSON value, not a key, and it is told by
		// its name trimmed, so what the refusal writes is one of the two credential
		// header names: a control, which no change here moves.
		{"an extra rule header with spaces round a credential name", &VMAuthHandler{}, "vm-auth", "VMAuth",
			map[string]any{"httpRoute": map[string]any{"extraRules": []any{map[string]any{"filters": []any{map[string]any{
				"type": "RequestHeaderModifier", "requestHeaderModifier": map[string]any{
					"set": []any{map[string]any{"name": " Authorization ", "value": "Bearer " + vmSecretProbe}}}}}}}}},
			"header Authorization:", []string{vmSecretProbe}},
		{"a node selector key that is not Readable", single, "vm-single", "VMSingle",
			map[string]any{"nodeSelector": map[string]any{"node one " + nameProbe: credURL}},
			"nodeSelector" + unread, []string{nameProbe, vmSecretProbe}},
		{"a node selector key that holds a dot", single, "vm-single", "VMSingle",
			map[string]any{"nodeSelector": map[string]any{"a.b": credURL}},
			"nodeSelector[a.b]", []string{vmSecretProbe}},
		{"a node selector key that is plain", single, "vm-single", "VMSingle",
			map[string]any{"nodeSelector": map[string]any{"disk": credURL}},
			"nodeSelector[disk]", []string{vmSecretProbe}},
	}
}

// TestVMRefusals_WriteNoUnreadableKey: where a refusal names a map key or a header
// name the author wrote, it never writes one that is not Readable, and writes a
// Readable one in the form of its label: dot-form with a quoted key that holds a
// dot (custom_fields, http_headers), or in brackets (a map of strings)
// (go-kure/launcher#1878, go-kure/launcher#1982).
func TestVMRefusals_WriteNoUnreadableKey(t *testing.T) {
	for _, tc := range vmKeyCases() {
		t.Run(tc.name, func(t *testing.T) {
			err := vmApply(t, tc.handler, tc.typ, tc.props, &vmTestPolicy{forbidSecrets: true})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want a refusal naming %q", err, tc.want)
			}
			for _, absent := range tc.absent {
				if strings.Contains(err.Error(), absent) {
					t.Errorf("the refusal holds %q: %v", absent, err)
				}
			}
		})
	}
}
