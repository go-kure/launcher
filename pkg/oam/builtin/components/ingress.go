package components

import (
	"github.com/go-kure/kure/pkg/kubernetes"
	"github.com/go-kure/kure/pkg/stack"
	networkingv1 "k8s.io/api/networking/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/internal/ingressnginx"
	"github.com/go-kure/launcher/pkg/oam/internal/routeclaim"
)

// IngressHandler handles OAM ingress components: the kind-named projection of
// a networking.k8s.io/v1 Ingress (go-kure/launcher#790).
//
// Its properties are exactly the top-level fields of networkingv1.IngressSpec,
// under their json names, decoded strictly (decodeKindSpec). It emits the
// Ingress, named after the component in the build namespace, and nothing else.
// TestCoreKindSchemas_CoverSpec keeps the published key set equal to the
// upstream json tags.
//
// It is an authored object, not the `ingress` trait: a backend is a Service
// reference as written, not a component, so the NetworkPolicy synthesis does
// not read it and allows no traffic for it, and the trait's platform inputs
// (traffic sources, the hostname constraint) do not reach it.
type IngressHandler struct{}

// CanHandle returns true for the ingress component type.
func (h *IngressHandler) CanHandle(componentType string) bool {
	return componentType == "ingress"
}

// PropertySchema declares every top-level networkingv1.IngressSpec field by
// its json name. Structured fields are open objects whose content is checked
// by the strict decode, not by this schema.
func (h *IngressHandler) PropertySchema() map[string]oam.PropertySchema {
	return derivedSchema("ingress", h.schema)
}

// schema derives what PropertySchema publishes.
func (h *IngressHandler) schema() map[string]oam.PropertySchema {
	return withAPIDepth("ingress", map[string]oam.PropertySchema{
		"ingressClassName": {
			Type:        oam.PropertyTypeString,
			Description: "Ingress spec.ingressClassName: the IngressClass whose controller serves this Ingress. Unset leaves the choice to the cluster's default class.",
		},
		"defaultBackend": {
			Type: oam.PropertyTypeObject, AdditionalProperties: true,
			Description: "Ingress spec.defaultBackend: the backend for a request no rule matches, a `service` (name and port) or a `resource` reference. Decoded strictly into the Kubernetes API type: see IngressBackend in the Kubernetes API reference.",
		},
		"tls": {
			Type:        oam.PropertyTypeArray,
			Description: "Ingress spec.tls: the TLS configuration, each entry the hosts a certificate covers and the Secret that holds it.",
			Items: &oam.PropertySchema{
				Type: oam.PropertyTypeObject, AdditionalProperties: true,
				Description: "One TLS entry: `hosts` and `secretName`. Decoded strictly into IngressTLS.",
			},
		},
		"rules": {
			Type:        oam.PropertyTypeArray,
			Description: "Ingress spec.rules: the host rules. A request that matches none goes to defaultBackend.",
			Items: &oam.PropertySchema{
				Type: oam.PropertyTypeObject, AdditionalProperties: true,
				Description: "One rule: an optional `host` and its `http.paths`, each with `path`, `pathType` and `backend`. Decoded strictly into IngressRule.",
			},
		},
	})
}

// ToApplicationConfig decodes an OAM ingress component into an IngressConfig,
// under the package's null contract and the strict decode every
// spec-projecting kind uses.
func (h *IngressHandler) ToApplicationConfig(component *oam.Component, namespace string) (stack.ApplicationConfig, error) {
	spec, props, err := decodeKindSpec[networkingv1.IngressSpec](component.Properties, "networking.k8s.io/v1 IngressSpec")
	if err != nil {
		return nil, err
	}
	if err := refuseUncarriedSpecValues(props, spec, defaultedZeroFields{}); err != nil {
		return nil, err
	}
	return &IngressConfig{Name: component.Name, ObjectName: componentObjectName(component), Metadata: component.ObjectMetadata(), Namespace: namespace, Spec: *spec}, nil
}

// IngressConfig implements stack.ApplicationConfig for ingress components.
// Spec is the decoded IngressSpec exactly as authored.
//
// It reports no traffic source and no backend target, so the NetworkPolicy
// synthesis allows nothing for it: those are the `ingress` trait's, which
// takes them from its class.
type IngressConfig struct {
	Name string
	// ObjectName names the Ingress (oam.Component.ObjectName); empty when it is
	// the component's name.
	ObjectName string
	// Metadata is the labels and annotations authored for the Ingress
	// (oam.Component.ObjectMetadata).
	Metadata  oam.ObjectMetadata
	Namespace string
	Spec      networkingv1.IngressSpec
	// patterns holds, for each host name read as patterns, how its paths are
	// written (RewritePaths). Spec stays as authored.
	patterns map[string]oam.PathWriter
}

// ApplyPolicy is a no-op: the environment policy holds no rule for an Ingress.
// Its capability lists gate trait types, so a policy that forbids the `ingress`
// trait does not refuse this component; a consumer that restricts routing
// restricts the component types it registers.
func (c *IngressConfig) ApplyPolicy(oam.EnvironmentPolicy) error {
	return nil
}

// RouteClaims implements oam.RouteClaimer: the addresses the Ingress takes.
func (c *IngressConfig) RouteClaims() []oam.RouteClaim {
	return routeclaim.Ingress(c.Name, c.Metadata.Annotations, c.Spec)
}

// StrippedHosts implements oam.PathPatternRoute: the component strips no path.
func (c *IngressConfig) StrippedHosts() (string, []string) { return "", nil }

// RewritePaths implements oam.PathPatternRoute.
func (c *IngressConfig) RewritePaths(class, host string, write oam.PathWriter) error {
	if c.Spec.IngressClassName == nil || *c.Spec.IngressClassName == "" {
		return c.checkClassless(host)
	}
	if *c.Spec.IngressClassName != class {
		return nil
	}
	found := false
	for _, rule := range c.Spec.Rules {
		if rule.Host != host || rule.HTTP == nil {
			continue
		}
		for _, p := range rule.HTTP.Paths {
			var pathType networkingv1.PathType
			if p.PathType != nil {
				pathType = *p.PathType
			}
			if _, _, err := write(p.Path, string(pathType)); err != nil {
				return err
			}
			found = true
		}
	}
	if !found {
		return nil
	}
	if err := ingressnginx.CheckAnnotations(c.Metadata.Annotations, nil); err != nil {
		return err
	}
	if c.patterns == nil {
		c.patterns = map[string]oam.PathWriter{}
	}
	c.patterns[host] = write
	return nil
}

// checkClassless holds the paths of host to ingressnginx.CheckClassless.
func (c *IngressConfig) checkClassless(host string) error {
	for _, rule := range c.Spec.Rules {
		if rule.Host != host || rule.HTTP == nil {
			continue
		}
		for _, p := range rule.HTTP.Paths {
			var pathType networkingv1.PathType
			if p.PathType != nil {
				pathType = *p.PathType
			}
			if err := ingressnginx.CheckClassless(p.Path, string(pathType)); err != nil {
				return err
			}
		}
	}
	return nil
}

// Generate emits the Ingress: kure's identity-only constructor plus a deep
// copy of the spec, the paths of a host name read as patterns written as such.
func (c *IngressConfig) Generate(app *stack.Application) ([]*client.Object, error) {
	ing := kubernetes.CreateIngress(kindObjectName(c.ObjectName, app.Name), app.Namespace)
	c.Spec.DeepCopyInto(&ing.Spec)
	for _, rule := range ing.Spec.Rules {
		write := c.patterns[rule.Host]
		if write == nil || rule.HTTP == nil {
			continue
		}
		for i := range rule.HTTP.Paths {
			p := &rule.HTTP.Paths[i]
			// A path with no type is left as written: the API takes none.
			if p.PathType == nil {
				continue
			}
			path, pathType, err := write(p.Path, string(*p.PathType))
			if err != nil {
				return nil, err
			}
			written := networkingv1.PathType(pathType)
			p.Path, p.PathType = path, &written
		}
	}
	return kindObject(ing, c.Metadata)
}
