package components_test

import (
	"maps"
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin/components"
)

// The two Cilium network policy kinds publish the fields of a rule to the full
// depth (go-kure/launcher#2069), its labels apart. Their golden fixtures in
// pkg/kurel hold that a document builds to the bytes it built before.

var policyKinds = map[string]interface {
	oam.ComponentHandler
	oam.PropertySchemaProvider
}{
	"cilium-networkpolicy":            &components.CiliumNetworkPolicyHandler{},
	"cilium-clusterwidenetworkpolicy": &components.CiliumClusterwideNetworkPolicyHandler{},
}

// ruleWith is a rule that selects every endpoint, with the fields of more.
func ruleWith(more map[string]any) map[string]any {
	rule := map[string]any{"endpointSelector": map[string]any{}, "ingress": []any{map[string]any{}}}
	maps.Copy(rule, more)
	return rule
}

func ingressOf(entry map[string]any) map[string]any {
	return ruleWith(map[string]any{"ingress": []any{entry}})
}

func portsOf(ports map[string]any) map[string]any {
	return ingressOf(map[string]any{"toPorts": []any{ports}})
}

func TestCiliumPolicySchemas_RefuseAValueOutsideACRDSet(t *testing.T) {
	for name, tc := range map[string]struct {
		rule map[string]any
		path string
	}{
		"a selector operator": {
			ruleWith(map[string]any{"endpointSelector": selectorWith("Near")}),
			"endpointSelector.matchExpressions[0].operator",
		},
		"an authentication mode": {
			ingressOf(map[string]any{"authentication": map[string]any{"mode": "sometimes"}}),
			"ingress[0].authentication.mode",
		},
		"an ICMP family": {
			ingressOf(map[string]any{"icmps": []any{map[string]any{"fields": []any{map[string]any{"family": "IPv5", "type": 8}}}}}),
			"ingress[0].icmps[0].fields[0].family",
		},
		"an entity": {
			ingressOf(map[string]any{"fromEntities": []any{"nobody"}}),
			"ingress[0].fromEntities[0]",
		},
		// Cilium reads a protocol in any case; the CRD takes the upper case only.
		"a lower-case protocol": {
			portsOf(map[string]any{"ports": []any{map[string]any{"port": "80", "protocol": "tcp"}}}),
			"ingress[0].toPorts[0].ports[0].protocol",
		},
		"an Envoy configuration kind": {
			portsOf(map[string]any{"listener": map[string]any{"name": "l", "envoyConfig": map[string]any{"kind": "Other", "name": "c"}}}),
			"ingress[0].toPorts[0].listener.envoyConfig.kind",
		},
		"a header mismatch": {
			portsOf(map[string]any{"rules": map[string]any{"http": []any{map[string]any{
				"headerMatches": []any{map[string]any{"name": "x-a", "mismatch": "DROP"}},
			}}}}),
			"ingress[0].toPorts[0].rules.http[0].headerMatches[0].mismatch",
		},
	} {
		for kind, h := range policyKinds {
			for under, props := range map[string]map[string]any{
				"spec.":     {"spec": tc.rule},
				"specs[0].": {"specs": []any{tc.rule}},
			} {
				t.Run(kind+" "+under+name, func(t *testing.T) {
					err := certBuild(kind, h, props)
					if err == nil || !strings.Contains(err.Error(), under+tc.path) || !strings.Contains(err.Error(), "not in allowed set") {
						t.Errorf("got %v, want the value at %s refused", err, under+tc.path)
					}
				})
			}
		}
	}
}

func TestCiliumPolicySchemas_StillTake(t *testing.T) {
	rule := map[string]any{
		"description":      "everything the schema declares a node for",
		"labels":           []any{"k8s:owner=platform", map[string]any{"key": "team", "value": "a", "source": "k8s"}},
		"endpointSelector": map[string]any{"matchLabels": map[string]any{"k8s:io.kubernetes.pod.namespace": "shop", "tier": nil}},
		"ingress": []any{map[string]any{
			"fromEntities": []any{"world"},
			"fromCIDRSet":  []any{map[string]any{"cidr": "10.0.0.0/8", "except": []any{"10.1.0.0/16"}}},
		}, map[string]any{
			"toPorts": []any{map[string]any{
				"ports": []any{map[string]any{"port": "80", "protocol": "TCP"}},
				"rules": map[string]any{"http": []any{map[string]any{"method": "GET", "path": "/"}}},
			}},
		}},
		"egress": []any{map[string]any{"toFQDNs": []any{map[string]any{"matchName": "example.com"}}}},
	}
	for kind, h := range policyKinds {
		for name, props := range map[string]map[string]any{
			"spec":  {"spec": rule},
			"specs": {"specs": []any{rule}},
		} {
			t.Run(kind+" "+name, func(t *testing.T) {
				if err := certBuild(kind, h, props); err != nil {
					t.Error(err)
				}
			})
		}
	}
}

// The namespaced kind publishes no nodeSelector. The rule object stays open,
// so an authored one passes the schema check and the build refuses it.
func TestCiliumNetworkPolicySchema_LeavesNodeSelectorToTheBuild(t *testing.T) {
	kind, h := "cilium-networkpolicy", &components.CiliumNetworkPolicyHandler{}
	rule := ingressOf(map[string]any{})
	rule["nodeSelector"] = map[string]any{}
	for path, props := range map[string]map[string]any{
		"spec":     {"spec": rule},
		"specs[0]": {"specs": []any{rule}},
	} {
		t.Run(path, func(t *testing.T) {
			err := certBuild(kind, h, props)
			want := path + ".nodeSelector: not allowed in a CiliumNetworkPolicy"
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("got %v, want %q", err, want)
			}
		})
	}
	for _, name := range []string{"spec", "specs"} {
		node := h.PropertySchema()[name]
		if node.Items != nil {
			node = *node.Items
		}
		if _, ok := node.Properties["nodeSelector"]; ok {
			t.Errorf("%s publishes nodeSelector", name)
		}
	}
}

// A field the API requires inside a rule is refused by the schema check, where
// only the build refused it.
func TestCiliumPolicySchemas_RefuseALeftOutRequiredField(t *testing.T) {
	for name, tc := range map[string]struct {
		rule    map[string]any
		parent  string
		missing string
	}{
		"an authentication without a mode": {
			ingressOf(map[string]any{"authentication": map[string]any{}}),
			"ingress[0].authentication", "mode",
		},
		"a listener without a name": {
			portsOf(map[string]any{"listener": map[string]any{"envoyConfig": map[string]any{"kind": "CiliumEnvoyConfig", "name": "c"}}}),
			"ingress[0].toPorts[0].listener", "name",
		},
		"an expression without a key": {
			ruleWith(map[string]any{"endpointSelector": map[string]any{"matchExpressions": []any{map[string]any{"operator": "Exists"}}}}),
			"endpointSelector.matchExpressions[0]", "key",
		},
	} {
		for kind, h := range policyKinds {
			t.Run(kind+" "+name, func(t *testing.T) {
				tr := oam.NewTransformer(map[string]oam.ComponentHandler{kind: h}, nil)
				_, err := tr.ValidateAuthoredProperties(mfApp(kind, map[string]any{"spec": tc.rule}))
				want := `"` + tc.missing + `" is required`
				if err == nil || !strings.Contains(err.Error(), "spec."+tc.parent) || !strings.Contains(err.Error(), want) {
					t.Errorf("got %v, want %s under spec.%s", err, want, tc.parent)
				}
			})
		}
	}
}
