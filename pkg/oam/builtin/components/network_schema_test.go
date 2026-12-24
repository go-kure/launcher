package components_test

import (
	"encoding/json"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin/components"
)

// The Cilium kinds other than the network policies, the MetalLB kinds and the
// Garage kinds publish the fields of their API types to the full depth
// (go-kure/launcher#2069). Their golden fixtures in pkg/kurel hold that a
// document builds to the bytes it built before.

var networkKinds = map[string]interface {
	oam.ComponentHandler
	oam.PropertySchemaProvider
}{
	"cilium-bgpadvertisement":    &components.CiliumBGPAdvertisementHandler{},
	"cilium-bgpclusterconfig":    &components.CiliumBGPClusterConfigHandler{},
	"cilium-bgppeerconfig":       &components.CiliumBGPPeerConfigHandler{},
	"cilium-egressgatewaypolicy": &components.CiliumEgressGatewayPolicyHandler{},
	"cilium-loadbalancerippool":  &components.CiliumLoadBalancerIPPoolHandler{},
	"cilium-localredirectpolicy": &components.CiliumLocalRedirectPolicyHandler{},
	"cilium-nodeconfig":          &components.CiliumNodeConfigHandler{},
	"garage-bucket":              &components.GarageBucketHandler{},
	"garage-key":                 &components.GarageKeyHandler{},
	"metallb-l2advertisement":    &components.MetalLBL2AdvertisementHandler{},
}

// selectorWith is a label selector of one match expression.
func selectorWith(operator string) map[string]any {
	return map[string]any{"matchExpressions": []any{map[string]any{"key": "tier", "operator": operator}}}
}

func advertisement(service map[string]any) map[string]any {
	return map[string]any{"advertisements": []any{map[string]any{
		"advertisementType": "Service", "service": service,
	}}}
}

func bgpCluster(peer map[string]any) map[string]any {
	return map[string]any{"bgpInstances": []any{map[string]any{"name": "main", "peers": []any{peer}}}}
}

func discovered(mode, family string) map[string]any {
	return bgpCluster(map[string]any{
		"name":          "gateway",
		"autoDiscovery": map[string]any{"mode": mode, "defaultGateway": map[string]any{"addressFamily": family}},
	})
}

func egressPolicy(operator string) map[string]any {
	return map[string]any{
		"selectors":        []any{map[string]any{"podSelector": selectorWith(operator)}},
		"destinationCIDRs": []any{"0.0.0.0/0"},
		"egressGateway":    map[string]any{"nodeSelector": map[string]any{}},
	}
}

func redirect(frontendProtocol string) map[string]any {
	return map[string]any{
		"redirectFrontend": map[string]any{"addressMatcher": map[string]any{
			"ip":      "169.254.169.254",
			"toPorts": []any{map[string]any{"port": "80", "protocol": frontendProtocol}},
		}},
		"redirectBackend": map[string]any{
			"localEndpointSelector": map[string]any{},
			"toPorts":               []any{map[string]any{"port": "80", "protocol": "TCP"}},
		},
	}
}

func bucketWithRule(status any) map[string]any {
	return map[string]any{
		"clusterRef": map[string]any{"name": "garage"},
		"lifecycle": map[string]any{"rules": []any{map[string]any{
			"id": "expire", "expirationDays": 7, "status": status,
		}}},
	}
}

func TestNetworkSchemas_RefuseAValueOutsideACRDSet(t *testing.T) {
	for name, tc := range map[string]struct {
		kind  string
		props map[string]any
		path  string
	}{
		"a well-known community": {"cilium-bgpadvertisement", map[string]any{"advertisements": []any{map[string]any{
			"advertisementType": "PodCIDR",
			"attributes":        map[string]any{"communities": map[string]any{"wellKnown": []any{"nobody"}}},
		}}}, "advertisements[0].attributes.communities.wellKnown[0]"},
		"a service address type": {
			"cilium-bgpadvertisement", advertisement(map[string]any{"addresses": []any{"NodeIP"}}),
			"advertisements[0].service.addresses[0]",
		},
		"a Go slice from a lowering rule": {
			"cilium-bgpadvertisement", advertisement(map[string]any{"addresses": []string{"NodeIP"}}),
			"advertisements[0].service.addresses[0]",
		},
		"a discovery mode": {
			"cilium-bgpclusterconfig", discovered("Multicast", "ipv4"),
			"bgpInstances[0].peers[0].autoDiscovery.mode",
		},
		"a discovery mode in another case": {"cilium-bgpclusterconfig", bgpCluster(map[string]any{
			"name": "gateway", "AutoDiscovery": map[string]any{"Mode": "Multicast"},
		}), "peers[0].AutoDiscovery.Mode"},
		// The set was published before, under afi only.
		"a family identifier in another case": {"cilium-bgppeerconfig", map[string]any{"families": []any{map[string]any{
			"AFI": "bogus", "safi": "unicast",
		}}}, "families[0].AFI"},
		"a gateway address family": {
			"cilium-bgpclusterconfig", discovered("DefaultGateway", "ipx"),
			"bgpInstances[0].peers[0].autoDiscovery.defaultGateway.addressFamily",
		},
		"a family's advertisement selector": {"cilium-bgppeerconfig", map[string]any{"families": []any{map[string]any{
			"afi": "ipv4", "safi": "unicast", "advertisements": selectorWith("Near"),
		}}}, "families[0].advertisements.matchExpressions[0].operator"},
		"an egress pod selector": {
			"cilium-egressgatewaypolicy", egressPolicy("Near"),
			"selectors[0].podSelector.matchExpressions[0].operator",
		},
		"a pool's service selector": {"cilium-loadbalancerippool", map[string]any{
			"serviceSelector": selectorWith("Near"),
		}, "serviceSelector.matchExpressions[0].operator"},
		// Cilium reads a protocol in any case; the CRD takes the upper case only.
		"a lower-case protocol": {
			"cilium-localredirectpolicy", redirect("tcp"),
			"redirectFrontend.addressMatcher.toPorts[0].protocol",
		},
		"a lifecycle status":        {"garage-bucket", bucketWithRule("Paused"), "lifecycle.rules[0].status"},
		"an empty lifecycle status": {"garage-bucket", bucketWithRule(""), "lifecycle.rules[0].status"},
		// Cilium's selector types take the Kubernetes set, which has no "".
		"an empty selector operator": {"cilium-loadbalancerippool", map[string]any{
			"serviceSelector": selectorWith(""),
		}, "serviceSelector.matchExpressions[0].operator"},
	} {
		t.Run(name, func(t *testing.T) {
			err := certBuild(tc.kind, networkKinds[tc.kind], tc.props)
			if err == nil || !strings.Contains(err.Error(), tc.path) || !strings.Contains(err.Error(), "not in allowed set") {
				t.Errorf("got %v, want the value at %s refused", err, tc.path)
			}
		})
	}
}

func TestNetworkSchemas_StillTake(t *testing.T) {
	for name, tc := range map[string]struct {
		kind  string
		props map[string]any
	}{
		"a service advertisement": {"cilium-bgpadvertisement", advertisement(map[string]any{"addresses": []any{"ClusterIP"}})},
		"a Go slice":              {"cilium-bgpadvertisement", advertisement(map[string]any{"addresses": []string{"ClusterIP"}})},
		"a discovered peer":       {"cilium-bgpclusterconfig", discovered("DefaultGateway", "ipv4")},
		"an egress policy":        {"cilium-egressgatewaypolicy", egressPolicy("Exists")},
		"a redirect policy":       {"cilium-localredirectpolicy", redirect("TCP")},
		"a null beside a value": {"cilium-bgpclusterconfig", bgpCluster(map[string]any{
			"name": "gateway", "peerAddress": "10.0.0.1", "PeerAddress": nil,
		})},
		"a lifecycle rule": {"garage-bucket", bucketWithRule("Enabled")},
		// Neither CRD puts a set on a selector's operator.
		"a MetalLB operator": {"metallb-l2advertisement", map[string]any{
			"nodeSelectors": []any{selectorWith("Near")},
		}},
		"a node configuration's operator": {"cilium-nodeconfig", map[string]any{
			"defaults": map[string]any{}, "nodeSelector": selectorWith("Near"),
		}},
	} {
		t.Run(name, func(t *testing.T) {
			if err := certBuild(tc.kind, networkKinds[tc.kind], tc.props); err != nil {
				t.Error(err)
			}
		})
	}
}

// tierEntries adds to found every key "tier" at or below v, by its path, with
// its value.
func tierEntries(path string, v any, found map[string]any) {
	switch v := v.(type) {
	case map[string]any:
		for key, value := range v {
			if key == "tier" {
				found[path+".tier"] = value
			}
			tierEntries(path+"."+key, value, found)
		}
	case []any:
		for i, value := range v {
			tierEntries(path+"["+strconv.Itoa(i)+"]", value, found)
		}
	}
}

// The decode drops a null entry of a map at any depth, and the schema check
// holds only the other entries to the value type: a document with one builds the
// objects it builds without it, as it did where the object above the map was
// open. An entry written as "" is kept, which the last case of a kind holds.
func TestNetworkSchemas_StillTakeANullMapEntry(t *testing.T) {
	labels := func(entries map[string]any) map[string]any { return map[string]any{"matchLabels": entries} }
	// holders is the maps of the built objects that hold the entries.
	holders := map[string][]string{
		"cilium-egressgatewaypolicy": {
			"[0].spec.egressGateway.nodeSelector.matchLabels",
			"[0].spec.selectors[0].podSelector.matchLabels",
		},
		"cilium-nodeconfig":       {"[0].spec.defaults", "[0].spec.nodeSelector.matchLabels"},
		"metallb-l2advertisement": {"[0].spec.nodeSelectors[0].matchLabels"},
	}
	for kind, document := range map[string]func(map[string]any) map[string]any{
		"cilium-egressgatewaypolicy": func(entries map[string]any) map[string]any {
			return map[string]any{
				"selectors":        []any{map[string]any{"podSelector": labels(entries)}},
				"destinationCIDRs": []any{"0.0.0.0/0"},
				"egressGateway":    map[string]any{"nodeSelector": labels(entries)},
			}
		},
		"cilium-nodeconfig": func(entries map[string]any) map[string]any {
			return map[string]any{"defaults": entries, "nodeSelector": labels(entries)}
		},
		"metallb-l2advertisement": func(entries map[string]any) map[string]any {
			return map[string]any{"nodeSelectors": []any{labels(entries)}}
		},
	} {
		// build is the objects of a whole transform of the schema-checked
		// document.
		build := func(t *testing.T, entries map[string]any) []client.Object {
			t.Helper()
			tr := oam.NewTransformer(map[string]oam.ComponentHandler{kind: networkKinds[kind]}, nil)
			app, err := tr.ValidateAuthoredProperties(mfApp(kind, document(entries)))
			if err != nil {
				t.Fatalf("%v fails the schema check: %v", entries, err)
			}
			objects, err := pvTransform(kind, networkKinds[kind], app.Spec.Components[0].Properties, nil)
			if err != nil {
				t.Fatalf("%v does not build: %v", entries, err)
			}
			return objects
		}
		for name, tc := range map[string]struct{ entries, same map[string]any }{
			"a null entry":            {map[string]any{"tier": nil}, map[string]any{}},
			"one entry beside a null": {map[string]any{"tier": "web", "zone": nil}, map[string]any{"tier": "web"}},
		} {
			t.Run(kind+" "+name, func(t *testing.T) {
				if !reflect.DeepEqual(build(t, tc.entries), build(t, tc.same)) {
					t.Errorf("%v builds other objects than %v", tc.entries, tc.same)
				}
			})
		}
		t.Run(kind+" an empty string is an entry", func(t *testing.T) {
			held := func(entries map[string]any) map[string]any {
				built, err := json.Marshal(build(t, entries))
				if err != nil {
					t.Fatal(err)
				}
				var decoded any
				if err := json.Unmarshal(built, &decoded); err != nil {
					t.Fatal(err)
				}
				found := map[string]any{}
				tierEntries("", decoded, found)
				return found
			}
			want := map[string]any{}
			for _, path := range holders[kind] {
				want[path+".tier"] = ""
			}
			if got := held(map[string]any{"tier": ""}); !reflect.DeepEqual(got, want) {
				t.Errorf(`tier: "" builds the entries %v, want %v`, got, want)
			}
			if got := held(map[string]any{}); len(got) != 0 {
				t.Errorf("a document with no entry builds the entries %v", got)
			}
		})
	}
}

// A field the API requires under an optional parent is refused by the schema
// check, where only the build refused it.
func TestNetworkSchemas_RefuseALeftOutRequiredField(t *testing.T) {
	for name, tc := range map[string]struct {
		kind    string
		props   map[string]any
		parent  string
		missing string
	}{
		"a service without addresses": {
			"cilium-bgpadvertisement", advertisement(map[string]any{}),
			"advertisements[0].service", "addresses",
		},
		"a peer without a name": {
			"cilium-bgpclusterconfig", bgpCluster(map[string]any{"peerAddress": "10.0.0.1"}),
			"bgpInstances[0].peers[0]", "name",
		},
		"an address matcher without an ip": {"cilium-localredirectpolicy", map[string]any{
			"redirectFrontend": map[string]any{"addressMatcher": map[string]any{"toPorts": []any{}}},
			"redirectBackend":  map[string]any{"localEndpointSelector": map[string]any{}, "toPorts": []any{}},
		}, "redirectFrontend.addressMatcher", "ip"},
		// The operator refuses it, and its CRD does not require it.
		"an imported key's secret without a name": {"garage-key", map[string]any{
			"clusterRef": map[string]any{"name": "garage"},
			"importKey":  map[string]any{"secretRef": map[string]any{}},
		}, "importKey.secretRef", "name"},
	} {
		t.Run(name, func(t *testing.T) {
			tr := oam.NewTransformer(map[string]oam.ComponentHandler{tc.kind: networkKinds[tc.kind]}, nil)
			_, err := tr.ValidateAuthoredProperties(mfApp(tc.kind, tc.props))
			want := `"` + tc.missing + `" is required`
			if err == nil || !strings.Contains(err.Error(), tc.parent) || !strings.Contains(err.Error(), want) {
				t.Errorf("got %v, want %s under %s", err, want, tc.parent)
			}
		})
	}
}
