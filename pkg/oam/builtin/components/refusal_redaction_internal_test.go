package components

import (
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
)

// refusalSentinel is a credential an author wrote that no refusal may quote
// (go-kure/launcher#1878).
const refusalSentinel = "s3cr3t-redaction-probe"

// refusalURL is a URL with a password, as an author can write it where the type
// expects a name or a pattern.
const refusalURL = "https://user:" + refusalSentinel + "@backend.example"

// build is the first refusal of a component the handler gives, before any
// environment policy runs.
func build(t *testing.T, h oam.ComponentHandler, typ string, props map[string]any) error {
	t.Helper()
	_, err := h.ToApplicationConfig(&oam.Component{Name: "web", Type: typ, Properties: props}, "default")
	return err
}

// TestRefusals_QuoteNoMapKeyAndNoDecodedValue: two refusals of a typed
// component's own properties run before the environment policy and used to
// print what the author wrote: the required-field check wrote each map key into
// the path it reports, and a decode error carried the whole value of a field
// whose type decodes itself. Each is still a refusal, and still names where.
func TestRefusals_QuoteNoMapKeyAndNoDecodedValue(t *testing.T) {
	webhook := func(headers map[string]any) map[string]any {
		return map[string]any{"eventRecorder": map[string]any{"webhookOutputs": []any{map[string]any{
			"url": "http://events.example", "httpConfig": map[string]any{"http_headers": headers}}}}}
	}
	for _, tc := range []struct {
		name    string
		handler oam.ComponentHandler
		typ     string
		props   map[string]any
		want    []string
	}{
		// The required-field check: a header name that is a URL with a password,
		// and a Secret reference with no key.
		{"a required field under a map key that is a URL with a password", &VMAlertmanagerHandler{}, "vm-alertmanager",
			webhook(map[string]any{refusalURL: map[string]any{"secrets": []any{map[string]any{"name": "n"}}}}),
			[]string{"http_headers[a key that could not be read]", "secrets[0].key: required"}},
		{"the same under a header name that can be written", &VMAlertmanagerHandler{}, "vm-alertmanager",
			webhook(map[string]any{"X-Scope-OrgID": map[string]any{"secrets": []any{map[string]any{"name": "n"}}}}),
			[]string{"http_headers[X-Scope-OrgID]", "secrets[0].key: required"}},
		// The decode error: a URL written as a map where the operator's
		// string-or-list type reads a string.
		{"a URL prefix written as a map", &VMAuthHandler{}, "vm-auth",
			map[string]any{"unauthorizedUserAccessSpec": map[string]any{"url_prefix": map[string]any{"url": refusalURL}}},
			[]string{"properties do not decode into a", "url_prefix"}},
		{"a relabel regex written as a map", &VMAgentHandler{}, "vm-agent",
			map[string]any{"inlineRelabelConfig": []any{map[string]any{"regex": map[string]any{"url": refusalURL}}}},
			[]string{"properties do not decode into a", "inlineRelabelConfig"}},
		{"an unknown key that is a URL with a password", &VMAgentHandler{}, "vm-agent",
			map[string]any{refusalURL: 1},
			[]string{"properties do not decode into a", "unknown field [a key that could not be read]"}},
		// A decoder that gives a plain text and no typed error: a duration read from
		// a URL. The field and the type are kept, the text is not.
		{"a duration written as a URL", &FluxcdProviderHandler{}, "fluxcd-provider",
			map[string]any{"type": "generic", "timeout": refusalURL},
			[]string{"properties do not decode into a", "ProviderSpec.timeout of type v1.Duration"}},
		{"a duration written as a URL, at a direct site", &FluxcdKustomizationHandler{}, "fluxcd-kustomization",
			map[string]any{"interval": refusalURL, "sourceRef": map[string]any{"kind": "GitRepository", "name": "r"}},
			[]string{"KustomizationSpec: json: cannot unmarshal value into Go struct field KustomizationSpec.interval of type v1.Duration"}},
		{"a quantity written as a URL", &VMSingleHandler{}, "vm-single",
			map[string]any{"resources": map[string]any{"requests": map[string]any{"cpu": refusalURL}}},
			[]string{"properties do not decode into a"}},
		// The controls: a plain wrong duration keeps the decoder's useful text,
		// though the document holds a URL with a password elsewhere.
		{"a plain wrong duration, at a direct site", &FluxcdKustomizationHandler{}, "fluxcd-kustomization",
			map[string]any{"interval": "1m", "sourceRef": map[string]any{"kind": "GitRepository", "name": "r"}, "targetNamespace": refusalURL, "timeout": "5x"},
			[]string{`time: unknown unit "x" in duration "5x"`}},
		// A direct site, which does not go through decodeKindSpec: a Cilium selector
		// key the strict decode does not reach, located by path.
		{"an unknown selector key that is a URL with a password", &CiliumNetworkPolicyHandler{}, "cilium-networkpolicy",
			map[string]any{"spec": map[string]any{"endpointSelector": map[string]any{refusalURL: "x"}}},
			[]string{"spec.endpointSelector.[a key that could not be read]: unknown field"}},
		{"an unknown selector key that can be written", &CiliumNetworkPolicyHandler{}, "cilium-networkpolicy",
			map[string]any{"spec": map[string]any{"endpointSelector": map[string]any{"matchLabelz": "x"}}},
			[]string{"spec.endpointSelector.matchLabelz: unknown field"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := build(t, tc.handler, tc.typ, tc.props)
			if err == nil {
				t.Fatal("the document was accepted")
			}
			if strings.Contains(err.Error(), refusalSentinel) {
				t.Errorf("the refusal quotes what the author wrote: %v", err)
			}
			for _, want := range tc.want {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("err = %q, want it to contain %q", err, want)
				}
			}
		})
	}
}
