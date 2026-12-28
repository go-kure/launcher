package components_test

import (
	"encoding/json"
	"maps"
	"slices"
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
					// The build takes it: only the API server refused it.
					if objects, err := pvTransform(kind, h, props, nil); err != nil || len(objects) != 1 {
						t.Errorf("without the schema check: %d objects, %v", len(objects), err)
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
	for kind := range policyKinds {
		for name, props := range map[string]map[string]any{
			"spec":  {"spec": rule},
			"specs": {"specs": []any{rule}},
		} {
			t.Run(kind+" "+name, func(t *testing.T) {
				objects, checkErr, buildErr := buildObjects(kind, props)
				if checkErr != nil || buildErr != nil || len(objects) != 1 {
					t.Fatalf("check %v, build %v, %d objects", checkErr, buildErr, len(objects))
				}
				data, err := json.Marshal(*objects[0])
				if err != nil {
					t.Fatal(err)
				}
				// The populated entry of the selector survives the null one.
				if want := `io.kubernetes.pod.namespace":"shop"`; !strings.Contains(string(data), want) {
					t.Errorf("the built object lacks %s: %s", want, data)
				}
			})
		}
	}
}

// A published set of a rule takes "", as the strict decode does, where the
// object leaves it out. Where the object would carry it to the CRD's set, which
// lacks it, the schema check refuses it. Each row's listed value builds first,
// so a refusal of "" is of "".
func TestCiliumPolicySchemas_EmptyString(t *testing.T) {
	for name, tc := range map[string]struct {
		rule    func(value string) map[string]any
		listed  string
		refused bool
	}{
		"a selector operator": {
			func(v string) map[string]any {
				return ruleWith(map[string]any{"endpointSelector": selectorWith(v)})
			},
			"Exists", true,
		},
		"an authentication mode": {
			func(v string) map[string]any {
				return ingressOf(map[string]any{"authentication": map[string]any{"mode": v}})
			},
			"required", true,
		},
		"an ICMP family": {
			func(v string) map[string]any {
				return ingressOf(map[string]any{"icmps": []any{map[string]any{"fields": []any{map[string]any{"family": v, "type": 8}}}}})
			},
			"IPv4", false,
		},
		"an entity": {
			func(v string) map[string]any { return ingressOf(map[string]any{"fromEntities": []any{v}}) },
			"world", true,
		},
		"a protocol": {
			func(v string) map[string]any {
				return portsOf(map[string]any{"ports": []any{map[string]any{"port": "80", "protocol": v}}})
			},
			"TCP", false,
		},
		"an Envoy configuration kind": {
			func(v string) map[string]any {
				return portsOf(map[string]any{"listener": map[string]any{"name": "l", "envoyConfig": map[string]any{"kind": v, "name": "c"}}})
			},
			"CiliumEnvoyConfig", true,
		},
		"a header mismatch": {
			func(v string) map[string]any {
				return portsOf(map[string]any{"rules": map[string]any{"http": []any{map[string]any{
					"headerMatches": []any{map[string]any{"name": "x-a", "mismatch": v}},
				}}}})
			},
			"LOG", false,
		},
	} {
		for kind, h := range policyKinds {
			t.Run(kind+" "+name, func(t *testing.T) {
				if err := certBuild(kind, h, map[string]any{"spec": tc.rule(tc.listed)}); err != nil {
					t.Fatalf("%q: %v", tc.listed, err)
				}
				props := map[string]any{"spec": tc.rule("")}
				err := certBuild(kind, h, props)
				if !tc.refused {
					if err != nil {
						t.Errorf(`"": %v`, err)
					}
					return
				}
				if err == nil || !strings.Contains(err.Error(), "not in allowed set") {
					t.Errorf(`"": got %v, want it refused by the schema check`, err)
				}
				if _, err := h.ToApplicationConfig(&oam.Component{Name: "web", Type: kind, Properties: props}, "data"); err != nil {
					t.Errorf(`"": the handler alone refuses it: %v`, err)
				}
			})
		}
	}
}

// The namespaced kind refuses a rule without an endpointSelector, so the schema
// publishes it required; the cluster-wide kind takes either selector. Under
// both, the selector's matchLabels is a map of strings.
func TestCiliumPolicySchemas_EndpointSelector(t *testing.T) {
	for kind, h := range policyKinds {
		want := kind == "cilium-networkpolicy"
		for _, name := range []string{"spec", "specs"} {
			node := h.PropertySchema()[name]
			if node.Items != nil {
				node = *node.Items
			}
			selector, ok := node.Properties["endpointSelector"]
			if !ok {
				t.Errorf("%s %s publishes no endpointSelector", kind, name)
				continue
			}
			if selector.Required != want {
				t.Errorf("%s %s.endpointSelector: required %v, want %v", kind, name, selector.Required, want)
			}
			labels := selector.Properties["matchLabels"]
			if value := labels.AdditionalPropertiesSchema; labels.Type != oam.PropertyTypeObject || value == nil || value.Type != oam.PropertyTypeString {
				t.Errorf("%s %s.endpointSelector.matchLabels is not published as a map of strings: %+v", kind, name, labels)
			}
		}
	}
}

// Every published set of a rule takes "" under spec and specs, but a match
// expression's operator, in every selector, and the three the object would carry
// it from to a CRD set without it: an authentication mode, an entity and an
// Envoy configuration's kind.
func TestCiliumPolicySchemas_SetsAndTheEmptyString(t *testing.T) {
	for kind, h := range policyKinds {
		var fields []enumField
		collectEnumFields(nil, h.PropertySchema(), &fields)
		seen := map[string]bool{}
		for _, f := range fields {
			path := strings.Join(f.path, ".")
			seen[path] = true
			leaf := f.path[len(f.path)-1]
			refused := leaf == "operator" || leaf == "fromEntities" || leaf == "toEntities" ||
				strings.HasSuffix(path, "authentication.mode") || strings.HasSuffix(path, "envoyConfig.kind")
			if takes := slices.Contains(f.enum, any("")); takes == refused {
				t.Errorf(`%s %s: the set %q takes "": %v`, kind, path, f.enum, takes)
			}
		}
		for _, want := range []string{
			"spec.endpointSelector.matchExpressions[].operator",
			"specs[].ingress[].fromEndpoints[].matchExpressions[].operator",
			"specs[].egressDeny[].toEndpoints[].matchExpressions[].operator",
			"spec.ingress[].authentication.mode",
		} {
			if !seen[want] {
				t.Errorf("%s: no set at %s", kind, want)
			}
		}
	}
}

// Cilium's own decoding refuses a rule label without a key, an empty one too.
func TestCiliumPolicySchemas_RefuseAnEmptyLabelKey(t *testing.T) {
	for kind, h := range policyKinds {
		for name, label := range map[string]any{"an object": map[string]any{"key": ""}, "a string": ""} {
			t.Run(kind+" "+name, func(t *testing.T) {
				err := certBuild(kind, h, map[string]any{"spec": ruleWith(map[string]any{"labels": []any{label}})})
				if err == nil || !strings.Contains(err.Error(), "invalid Label") {
					t.Errorf("got %v, want the label refused", err)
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
		if _, ok := node.Properties["endpointSelector"]; !ok {
			t.Errorf("%s does not publish the fields of a rule", name)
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
