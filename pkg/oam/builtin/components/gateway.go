package components

import (
	"github.com/go-kure/kure/pkg/kubernetes"
	"github.com/go-kure/kure/pkg/stack"
	"sigs.k8s.io/controller-runtime/pkg/client"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"

	"github.com/go-kure/launcher/pkg/oam"
)

// GatewayHandler handles OAM gateway components: the kind-named projection of
// a gateway.networking.k8s.io/v1 Gateway (go-kure/launcher#790).
//
// Its properties are exactly the top-level fields of gatewayv1.GatewaySpec,
// under their json names, decoded strictly (decodeKindSpec). It emits the
// Gateway, named after the component unless `objectName` names it, in the
// build namespace, and nothing else: no GatewayClass, no Secret a listener
// names and none of what the Gateway's controller creates for it.
// TestCoreKindSchemas_CoverSpec keeps the published key set equal to the
// upstream json tags.
//
// It is the authored object. The Gateway an `httproute` trait takes its
// parent from, where it authors none, is the one a capability names
// (`gatewayName`, `gatewayNamespace`), which this kind neither reads nor
// provides.
type GatewayHandler struct{}

// CanHandle returns true for the gateway component type.
func (h *GatewayHandler) CanHandle(componentType string) bool {
	return componentType == "gateway"
}

// PropertySchema declares every top-level gatewayv1.GatewaySpec field by its
// json name. Below each property are the fields of its type (withAPIDepth);
// the objects stay open, and an unknown key is left to the strict decode.
func (h *GatewayHandler) PropertySchema() map[string]oam.PropertySchema {
	return derivedSchema("gateway", h.schema)
}

// schema derives what PropertySchema publishes.
func (h *GatewayHandler) schema() map[string]oam.PropertySchema {
	return withoutRefusedEmpty(withAPIDepth("gateway", publishNestedRequired("gateway", h.declaredSchema())), gatewayKind.defaultedZeros)
}

// declaredSchema is PropertySchema before publishNestedRequired.
func (h *GatewayHandler) declaredSchema() map[string]oam.PropertySchema {
	const spec = "Gateway spec."
	return map[string]oam.PropertySchema{
		"gatewayClassName": {
			Type: oam.PropertyTypeString, Required: true,
			Description: "Required. " + spec + "gatewayClassName: the name of the GatewayClass whose controller implements the Gateway. It is the author's: launcher points it at no component.",
		},
		"listeners": {
			Type: oam.PropertyTypeArray, Required: true,
			Description: "Required. " + spec + "listeners: the logical endpoints bound on the Gateway's addresses, at least one and at most 64, each of a unique name and a unique combination of port, protocol and hostname.",
			Items:       gatewayListenerItems(),
		},
		"addresses": {
			Type:        oam.PropertyTypeArray,
			Description: spec + "addresses: the addresses requested for the Gateway, at most 16. Unset, the controller assigns one.",
			Items: &oam.PropertySchema{
				Type: oam.PropertyTypeObject, AdditionalProperties: true,
				Description: "One address. Its `type` is IPAddress (the API's default), Hostname, NamedAddress or a domain-prefixed one; `routability` is an experimental-channel field.",
			},
		},
		"infrastructure": {
			Type: oam.PropertyTypeObject, AdditionalProperties: true,
			Description: spec + "infrastructure: what the controller applies to the resources it creates for the Gateway. Its labels and annotations are not the Gateway's own; `parametersRef` names an object of the Gateway's namespace.",
		},
		"allowedListeners": {
			Type: oam.PropertyTypeObject, AdditionalProperties: true,
			Description: spec + "allowedListeners: the namespaces whose ListenerSets may attach to the Gateway. Unset, none may.",
		},
		"tls": {
			Type: oam.PropertyTypeObject, AdditionalProperties: true,
			Description: spec + "tls: the Gateway-wide TLS configuration, toward the backends and for client certificates.",
		},
		"defaultScope": withEnum(oam.PropertySchema{
			Type:        oam.PropertyTypeString,
			Description: spec + "defaultScope: whether the Gateway is a default one, to which a route that asks for default Gateways attaches (All, None). An experimental-channel field: a cluster whose Gateway CRD is the standard channel's does not hold it.",
		}, orEmpty(gatewayDefaultScopes)...),
	}
}

// gatewayRequired is the required list of the gateway kind: the fields the
// Gateway CRD requires that the Go types write whether or not they were
// authored, generated (kind_required.go) from the CRD the linked module ships.
var gatewayRequired = generatedKindRequired("gateway")

// gatewayRequiredText is what the generated required paths of the gateway kind
// say of themselves (requiredText): the sentences of the list the kind kept by
// hand before its list was generated, byte for byte.
var gatewayRequiredText = func() map[string]string {
	const (
		frontend   = "tls.frontend."
		validation = ".validation.caCertificateRefs"
		caRefs     = "the objects that hold the CA certificates a client certificate is validated against"
		caRef      = "the object that holds the CA certificates"
	)
	return requiredFields(
		map[string]string{
			"gatewayClassName":     "the name of the GatewayClass whose controller implements the Gateway",
			"listeners":            "the listeners of the Gateway, at least one",
			"listeners[].name":     "the name of the listener, unique in the Gateway",
			"listeners[].port":     "the network port the listener is bound on",
			"listeners[].protocol": "the protocol the listener expects, such as HTTP or HTTPS",

			"tls.backend.clientCertificateRef.name": "the name of the Secret that holds the client certificate",

			frontend + "default":                    "the TLS configuration of every HTTPS listener no perPort entry covers; {} validates no client certificate",
			frontend + "default" + validation:       caRefs,
			frontend + "perPort[].port":             "the port the configuration applies to",
			frontend + "perPort[].tls":              "the TLS configuration of the HTTPS listeners on the port",
			frontend + "perPort[].tls" + validation: caRefs,
		},
		gatewayListenerRequired("listeners[]"),
		gatewayNamespacesRequired("allowedListeners.namespaces"),
		gatewayReferenceRequired("the object that holds the Gateway's parameters", "infrastructure.parametersRef"),
		gatewayReferenceRequired(caRef, frontend+"default"+validation+"[]", frontend+"perPort[].tls"+validation+"[]"),
	)
}()

// gatewayKind is the gateway kind: see policyFreeKind. The API requires
// `gatewayClassName` and `listeners`, of a listener its name, port and
// protocol, and of what is authored below them the fields gatewayRequired
// lists; the type would write each one empty. The API's value rules, those it
// writes as expressions included (a listener's tls against its protocol, the
// uniqueness of a listener), are left to the API server. An authored "" on a
// frontend TLS validation's mode, which the type omits and the CRD defaults to
// AllowValidOnly, is refused (refuseUncarriedSpecValues). The protocol of a
// listener request filter's external authorization is required too, and the
// type omits it when it is not authored: validate refuses that, naming the
// listener and the filter by their index.
var gatewayKind = &policyFreeKind[gatewayv1.GatewaySpec]{
	upstream: "gateway.networking.k8s.io/v1 GatewaySpec",
	required: gatewayRequired,
	validate: func(spec *gatewayv1.GatewaySpec) error {
		for i, listener := range spec.Listeners {
			if err := refuseOmittedListenerFilterFields(i, listener.Filters); err != nil {
				return err
			}
		}
		return nil
	},
	defaultedZeros: defaultedZeroFields{api: "Gateway", defaulter: "API server", fields: map[string]string{
		"tls.frontend.default.validation.mode":       `"AllowValidOnly"`,
		"tls.frontend.perPort[].tls.validation.mode": `"AllowValidOnly"`,
	}},
	build: func(name, namespace string, spec *gatewayv1.GatewaySpec) client.Object {
		gateway := kubernetes.CreateGateway(name, namespace)
		spec.DeepCopyInto(&gateway.Spec)
		return gateway
	},
}

// ToApplicationConfig decodes an OAM gateway component into its config. The
// object takes the namespace of the application it is generated in.
func (h *GatewayHandler) ToApplicationConfig(component *oam.Component, _ string) (stack.ApplicationConfig, error) {
	return gatewayKind.config(component)
}
