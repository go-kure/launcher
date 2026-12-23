package components

import (
	"github.com/go-kure/kure/pkg/kubernetes"
	"github.com/go-kure/kure/pkg/stack"
	"sigs.k8s.io/controller-runtime/pkg/client"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam"
)

// TLSRouteHandler handles OAM tlsroute components: the kind-named projection
// of a gateway.networking.k8s.io/v1 TLSRoute (go-kure/launcher#790).
//
// Its properties are exactly the top-level fields of gatewayv1.TLSRouteSpec,
// those of its inlined CommonRouteSpec included, under their json names,
// decoded strictly (decodeKindSpec). It emits the TLSRoute, named after the
// component unless `objectName` names it, in the build namespace, and nothing
// else: no Gateway it attaches to, no Service it sends connections to and no
// certificate.
// TestCoreKindSchemas_CoverSpec keeps the published key set equal to the
// upstream json tags.
type TLSRouteHandler struct{}

// CanHandle returns true for the tlsroute component type.
func (h *TLSRouteHandler) CanHandle(componentType string) bool {
	return componentType == "tlsroute"
}

// PropertySchema declares every top-level gatewayv1.TLSRouteSpec field by its
// json name. Below each property are the fields of its type (withAPIDepth);
// the objects stay open, and an unknown key is left to the strict decode.
func (h *TLSRouteHandler) PropertySchema() map[string]oam.PropertySchema {
	return derivedSchema("tlsroute", h.schema)
}

// schema derives what PropertySchema publishes.
func (h *TLSRouteHandler) schema() map[string]oam.PropertySchema {
	return withAPIDepth("tlsroute", publishNestedRequired("tlsroute", h.declaredSchema()))
}

// declaredSchema is PropertySchema before publishNestedRequired.
func (h *TLSRouteHandler) declaredSchema() map[string]oam.PropertySchema {
	const spec = "TLSRoute spec."
	return map[string]oam.PropertySchema{
		"parentRefs":         gatewayRouteParentRefs(spec),
		"useDefaultGateways": withEnum(gatewayRouteUseDefaultGateways(spec, "TLSRoute"), orEmpty(gatewayDefaultScopes)...),
		"hostnames": {
			Type: oam.PropertyTypeArray, Required: true,
			Description: "Required. " + spec + "hostnames: the server names (SNI) of the TLS handshakes the route takes, at least one and at most 1024. A name may start with the wildcard label `*.`; an IP address is not a name.",
			Items:       &oam.PropertySchema{Type: oam.PropertyTypeString, Description: "One server name, such as `db.example.com` or `*.example.com`."},
		},
		"rules": {
			Type: oam.PropertyTypeArray, Required: true,
			Description: "Required. " + spec + "rules: the rule of the route; the API accepts exactly one.",
			Items: &oam.PropertySchema{
				Type: oam.PropertyTypeObject, AdditionalProperties: true,
				Description: "One rule: its `backendRefs`, at least one and at most 16, each with `name` and, for a Service, `port`; and an optional `name`.",
			},
		},
	}
}

// tlsRouteKind is the tlsroute kind: see policyFreeKind and
// gateway_route_common.go. The API requires `hostnames` and `rules`, and of a
// rule its `backendRefs`, which the type omits when empty: validate refuses
// the three, and a Service backend without its port, as the API server refuses
// a TLSRoute without them. Of a parent and of a backend that are authored it
// requires the name, which the list holds. The API's other value rules, the
// form of a host name and the single rule a TLSRoute may hold among them, are
// left to the API server.
// The list is generated (kind_required.go) from the CRD the linked module
// ships.
var tlsRouteKind = &policyFreeKind[gatewayv1.TLSRouteSpec]{
	upstream: "gateway.networking.k8s.io/v1 TLSRouteSpec",
	required: generatedKindRequired("tlsroute"),
	validate: func(spec *gatewayv1.TLSRouteSpec) error {
		if len(spec.Hostnames) == 0 {
			return errors.New("hostnames: required (at least one server name (SNI) of the TLS handshakes the route takes)")
		}
		if len(spec.Rules) == 0 {
			return errors.New("rules: required (the rule of the route, which names the backends connections are sent to)")
		}
		for i, rule := range spec.Rules {
			if err := gatewayRouteBackendRefs(i, rule.BackendRefs); err != nil {
				return err
			}
		}
		return nil
	},
	build: func(name, namespace string, spec *gatewayv1.TLSRouteSpec) client.Object {
		route := kubernetes.CreateTLSRoute(name, namespace)
		spec.DeepCopyInto(&route.Spec)
		return route
	},
}

// ToApplicationConfig decodes an OAM tlsroute component into its config. The
// object takes the namespace of the application it is generated in.
func (h *TLSRouteHandler) ToApplicationConfig(component *oam.Component, _ string) (stack.ApplicationConfig, error) {
	return tlsRouteKind.config(component)
}
