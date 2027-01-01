package traits

import (
	"slices"

	"github.com/go-kure/launcher/pkg/oam"
)

// exposeConsumedByRule are the properties the rule reads and takes off the trait
// it emits, on either type of class. "hostnames" is consumed on an ingress only,
// a route having the field.
var exposeConsumedByRule = []string{"class", "classType", "httpsRedirect", "allowedGroups", "secretName", "certificateSecret", "path", "redirectTo", "stripPath"}

// exposeBuiltPlaces are, per emitted trait, the paths the rule builds from a key
// itself. They are declared beside LowerTrait and held to what it emits by the
// key map tests of the registry package.
var exposeBuiltPlaces = map[string]map[string][]string{
	"ingress": {
		"class":      {platformClassProperty, platformAnnotationsProperty, managedTLSProperty, "networkPolicy.trafficSources"},
		"secretName": {managedTLSProperty + ".secretName"},
		// It takes the place of the managed entry and of the issuer annotation.
		"certificateSecret": {"tls", managedTLSProperty, platformAnnotationsProperty},
		// The first host brings TLS, and with it the redirect annotations.
		"hostnames":     {"rules", managedTLSProperty + ".hosts", "tls", platformAnnotationsProperty},
		"rules":         {managedTLSProperty + ".hosts", "tls", platformAnnotationsProperty},
		"path":          {"rules"},
		"httpsRedirect": {platformAnnotationsProperty},
		"allowedGroups": {platformAnnotationsProperty},
		"redirectTo":    {"rules", platformRedirectProperty, platformAnnotationsProperty, "networkPolicy.trafficSources"},
		"stripPath":     {platformStripPathProperty, platformAnnotationsProperty},
	},
	"httproute": {
		"class":      {platformClassProperty, "networkPolicy.trafficSources"},
		"hostnames":  {"rules"},
		"path":       {"rules"},
		"redirectTo": {"rules", platformRedirectProperty, "networkPolicy.trafficSources"},
		"stripPath":  {"rules"},
	},
}

// LoweringKeys implements oam.LoweringKeyDeclarer: where the value of each
// expose property lands, on the ingress or the httproute trait the rule emits.
// Which of the two it is follows the type of the class, so no place carries a
// condition. `classType` has no place: it chooses that type, and with it which
// of the two is emitted. A key is passed through where the emitted trait's
// handler declares it too and the rule does not consume it; the paths the rule
// builds are exposeBuiltPlaces.
func (r ExposeRule) LoweringKeys() map[string][]oam.LoweredKey {
	schema := r.PropertySchema()
	keys := make(map[string][]oam.LoweredKey, len(schema))
	routes := []struct {
		trait   string
		handler oam.PropertySchemaProvider
	}{
		{"ingress", &IngressHandler{}},
		{"httproute", &HTTPRouteHandler{}},
	}
	for key := range schema {
		keys[key] = nil
		for _, route := range routes {
			_, declared := route.handler.PropertySchema()[key]
			consumed := slices.Contains(exposeConsumedByRule, key) || (key == "hostnames" && route.trait == "ingress")
			if declared && !consumed {
				keys[key] = append(keys[key], oam.LoweredKey{Trait: route.trait, Path: key, Unchanged: true})
			}
			for _, path := range exposeBuiltPlaces[route.trait][key] {
				keys[key] = append(keys[key], oam.LoweredKey{Trait: route.trait, Path: path})
			}
		}
	}
	return keys
}
