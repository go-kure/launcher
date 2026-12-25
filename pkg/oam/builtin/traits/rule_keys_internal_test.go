package traits

import (
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"

	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"

	"github.com/go-kure/launcher/pkg/oam"
)

// `expose` takes the rule keys the schema of its emitted trait lists, and the trait
// takes the keys of the type it checks a rule against. The two lists are one, or
// `expose` refuses a key the trait renders (go-kure/launcher#2146).
func TestRuleKeys_SchemaListsWhatTheTraitTakes(t *testing.T) {
	// The one key of the Gateway API type the trait does not render.
	const unrendered = "sessionPersistence"
	authored, err := checkRouteRule(map[string]any{unrendered: map[string]any{}}, "rules[0]")
	if err != nil {
		t.Fatalf("check: %v", err)
	}
	if err := carryRouteFields(&HTTPRouteRule{}, authored, "default", "rules[0]"); err == nil {
		t.Fatalf("httproute takes %q now: list it in the rule schema and drop it here", unrendered)
	}
	cases := []struct {
		trait   string
		handler oam.PropertySchemaProvider
		checked reflect.Type
		refused []string
	}{
		{"httproute", &HTTPRouteHandler{}, reflect.TypeFor[gatewayv1.HTTPRouteRule](), []string{unrendered}},
		{"ingress", &IngressHandler{}, reflect.TypeFor[ingressRuleFields](), nil},
	}
	for _, tc := range cases {
		t.Run(tc.trait, func(t *testing.T) {
			var taken []string
			for _, f := range reflect.VisibleFields(tc.checked) {
				key, _, _ := strings.Cut(f.Tag.Get("json"), ",")
				if !slices.Contains(tc.refused, key) {
					taken = append(taken, key)
				}
			}
			slices.Sort(taken)
			listed := slices.Sorted(maps.Keys(tc.handler.PropertySchema()["rules"].Items.Properties))
			if !slices.Equal(listed, taken) {
				t.Errorf("the rule schema lists %v, the trait takes %v", listed, taken)
			}
		})
	}
}
