package traits

import (
	"cmp"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"

	"github.com/go-kure/kure/pkg/kubernetes"
	"github.com/go-kure/kure/pkg/stack"
	networkingv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/apimachinery/pkg/util/validation"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/internal/hostname"
	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin"
	"github.com/go-kure/launcher/pkg/oam/internal/ingressnginx"
	"github.com/go-kure/launcher/pkg/oam/internal/routeclaim"
	"github.com/go-kure/launcher/pkg/oam/netpol"
)

// servicePortProvider is implemented by component configs that expose a service port.
// Trait handlers use it to resolve the default backend port from the component's service.
type servicePortProvider interface {
	ServicePort() int32
}

// serviceBackendNamer is implemented by component configs that name their Kubernetes
// Service explicitly (e.g. a port-less headless ServiceConfig).
type serviceBackendNamer interface {
	BackendServiceName() string
}

// servicePortNamer is implemented by component configs that know their Service's port names:
// every kind that generates a Service (go-kure/launcher#411, go-kure/launcher#545). ServicePortName
// returns the name of the port ServicePort returns ("" when that port is unnamed) and true;
// decorators (decoratorBase) always implement it and return false for an inner config that does not.
type servicePortNamer interface {
	ServicePortName() (string, bool)
}

// resolveDefaultPort returns the component's service port, or 0 if the component
// does not expose a service port.
func resolveDefaultPort(app *stack.Application) int32 {
	if pp, ok := app.Config.(servicePortProvider); ok && pp.ServicePort() > 0 {
		return pp.ServicePort()
	}
	return 0
}

// resolveServiceName returns the name of the Kubernetes Service the component exposes.
// Falls back to app.Name when the config does not implement serviceBackendNamer OR
// returns an empty name — decorators (decoratorBase) always implement the interface
// and return "" for an inner config that does not override the Service name, so the
// presence check alone is not sufficient.
func resolveServiceName(app *stack.Application) string {
	if sn, ok := app.Config.(serviceBackendNamer); ok && sn.BackendServiceName() != "" {
		return sn.BackendServiceName()
	}
	return app.Name
}

// checkImplicitBackend validates that the component can serve as an implicit backend
// (the trait path/backendRef does not name an explicit target service).
func checkImplicitBackend(app *stack.Application, location string) error {
	pp, ok := app.Config.(servicePortProvider)
	if !ok || pp.ServicePort() == 0 {
		return errors.Errorf(
			"%s: component %q has no service port; configure a service port or specify an explicit backend name"+
				" (for chart-based components such as helm, helmrelease or helmtemplate, set servicePort and optionally serviceName on the trait)",
			location, app.Name)
	}
	return nil
}

// checkTraitServicePort refuses a trait-level servicePort on a component that owns a Service and
// knows it has no port: a port-less headless service (go-kure/launcher#690). servicePort would
// route to a port that Service lacks. A component with a service port is refused separately, with
// its own message; one that does not know its ports (helmrelease, or a kind with no Service such
// as daemonset) is not refused.
func checkTraitServicePort(app *stack.Application) error {
	pn, ok := app.Config.(servicePortNamer)
	if !ok {
		return nil
	}
	if _, known := pn.ServicePortName(); known {
		return errors.Errorf(
			"servicePort may not be set on component %q: its Service has no ports to route to; "+
				"route from another component and name a Service that has the port",
			app.Name)
	}
	return nil
}

// checkImplicitPortName refuses an implicit backend addressed by a port name other than
// the name of the component's own service port, when the component knows its port names
// (servicePortNamer). This holds a named port to the same one port a numbered one is held
// to; a component that does not know its port names keeps the name unchecked.
func checkImplicitPortName(app *stack.Application, portName string, servicePort int32, location string) error {
	pn, ok := app.Config.(servicePortNamer)
	if !ok {
		return nil
	}
	name, known := pn.ServicePortName()
	if !known || portName == name {
		return nil
	}
	return errors.Errorf(
		"%s: cannot route implicit backend to port %q — component service exposes port %d (name %q); specify an explicit backend name or match the component port",
		location, portName, servicePort, name)
}

// validPathTypes is the set of path types accepted by the Kubernetes Ingress API.
var validPathTypes = map[string]bool{
	string(networkingv1.PathTypePrefix):                 true,
	string(networkingv1.PathTypeExact):                  true,
	string(networkingv1.PathTypeImplementationSpecific): true,
}

// IngressHandler handles OAM ingress traits.
type IngressHandler struct{}

// CanHandle returns true for ingress trait type.
func (h *IngressHandler) CanHandle(traitType string) bool {
	return traitType == "ingress"
}

// platformAnnotationsProperty is the ingress trait's property for the
// annotations the platform sets on the Ingress: the ones the expose rule
// derives from its class and typed properties. It is platform-reserved, so an author
// cannot write it, and that is what lets the check of the consumer's reserved
// metadata keys tell these annotations from authored ones
// (IngressConfig.PlatformAnnotations, go-kure/launcher#790).
const platformAnnotationsProperty = "platformAnnotations"

// managedTLSProperty is the ingress trait's property for the TLS entry the
// platform manages: the hosts, and the Secret name the expose trait's author
// wrote, if any. The expose rule writes it; it is platform-reserved, so an author cannot write it.
// Apply resolves the Secret's name (NameRoleTLSSecret) and adds the entry after
// the authored tls entries, which are used as written.
const managedTLSProperty = "managedTLS"

// ingressDerivedNames and ingressDerivedValues are the derived marks of the trait's properties.
var ingressDerivedNames = map[string]string{
	"name": "<component>-ingress. Shortened past 253 characters.",
}

var ingressDerivedValues = map[string]string{
	"serviceName":             "The name of the component's Service, else the component name. An authored one needs servicePort beside it, so it is refused wherever servicePort is.",
	"servicePort":             "The first port of the component's Service. None is derived without a Service, from an ExternalName one, even with ports, or from a headless one with no port. An authored one is refused where the component exposes a port, or its Service is an ExternalName one or headless with no port.",
	"rules[].paths[].backend": "The trait's serviceName, else the name of the component's Service, else the component name.",
	"rules[].paths[].port":    "The trait's servicePort, else the first port of the component's Service, where the path uses the trait's default backend (the trait's serviceName, else the component's Service, else the component name); an authored port there must be that same port. Another backend takes its own port or portName. None beside a non-empty portName.",
}

// PropertySchema declares the ingress trait's user-facing properties.
// `platformAnnotations`, `managedTLS`, `platformClass` and `networkPolicy` are
// platform-reserved keys, written by the expose rule that emits the trait.
func (h *IngressHandler) PropertySchema() map[string]oam.PropertySchema {
	return oam.DeclareDerived(map[string]oam.PropertySchema{
		"rules": {
			Type:        oam.PropertyTypeArray,
			Required:    true,
			Description: "Host-based routing rules for the Ingress.",
			Items: &oam.PropertySchema{
				Type:        oam.PropertyTypeObject,
				Description: "A single host rule with its paths.",
				Properties: map[string]oam.PropertySchema{
					"host": {Type: oam.PropertyTypeString, Required: true, Description: "Hostname this rule matches."},
					"paths": {
						Type:        oam.PropertyTypeArray,
						Required:    true,
						Description: "Paths under the host and the service backend each routes to.",
						Items: &oam.PropertySchema{
							Type:        oam.PropertyTypeObject,
							Description: "A single path mapping to a service backend.",
							Properties: map[string]oam.PropertySchema{
								"path":            {Type: oam.PropertyTypeString, Default: "/", Description: "URL path to match."},
								"pathType":        {Type: oam.PropertyTypeString, Default: "Prefix", Enum: []any{"Prefix", "Exact", "ImplementationSpecific"}, Description: "How the path is matched (Prefix, Exact, or ImplementationSpecific)."},
								"backend":         {Type: oam.PropertyTypeString, Description: "Service name to route to (defaults to the trait's serviceName, else the component's Service, else the component name)."},
								"port":            {Type: oam.PropertyTypeInteger, Description: "Service port number to route to."},
								"portName":        {Type: oam.PropertyTypeString, Description: "Named service port to route to (alternative to port)."},
								"backendSelector": {Type: oam.PropertyTypeObject, AdditionalProperties: true, Description: "Explicit pod selector (matchLabels only) for an external backend Service; enables ingress NetworkPolicy synthesis onto the backend's pods."},
							},
						},
					},
				},
			},
		},
		"tls": {
			Type:        oam.PropertyTypeArray,
			Description: "TLS configuration for the Ingress hosts.",
			Items: &oam.PropertySchema{
				Type:        oam.PropertyTypeObject,
				Description: "A single TLS entry pairing hosts with a secret.",
				Properties: map[string]oam.PropertySchema{
					"hosts":      {Type: oam.PropertyTypeArray, Description: "Hostnames covered by this TLS certificate.", Items: &oam.PropertySchema{Type: oam.PropertyTypeString, Description: "A hostname covered by the certificate."}},
					"secretName": {Type: oam.PropertyTypeString, Description: "Name of the Secret holding the TLS certificate."},
				},
			},
		},
		"annotations": {Type: oam.PropertyTypeObject, AdditionalProperties: true, Description: "Additional annotations to set on the Ingress resource."},
		platformAnnotationsProperty: {
			Type: oam.PropertyTypeObject, AdditionalProperties: true, PlatformReserved: true,
			Description: "Platform-reserved annotations the platform sets on the Ingress resource (annotation key to string value). An authored annotation of the same key must hold the same value.",
		},
		managedTLSProperty: {
			Type: oam.PropertyTypeObject, PlatformReserved: true,
			Description: "Platform-reserved TLS entry the platform manages, added after the tls entries; its Secret's name is resolved under the Naming hook role tls-secret.",
			Properties: map[string]oam.PropertySchema{
				"hosts":      {Type: oam.PropertyTypeArray, Required: true, Description: "Hostnames covered by the managed certificate.", Items: &oam.PropertySchema{Type: oam.PropertyTypeString, Description: "A hostname covered by the certificate."}},
				"secretName": {Type: oam.PropertyTypeString, Description: "Name of the managed Secret, in place of <component>-tls (from an expose trait with a name, <component>-<name>-tls); used as written, never shortened."},
			},
		},
		"class": {Type: oam.PropertyTypeClass, Of: []string{ingressClassType}, Description: "Which IngressClass serves the Ingress. Unwritten takes the Cluster Profile's default IngressClass class; with none the build fails."},
		platformClassProperty: {
			Type: oam.PropertyTypeObject, PlatformReserved: true,
			Description: "Platform-reserved IngressClass a lowering rule already chose (expose); no class is resolved beside it.",
			Properties: map[string]oam.PropertySchema{
				"name": {Type: oam.PropertyTypeString, Required: true, Description: "Name of the IngressClass."},
			},
		},
		platformRedirectProperty: {
			Type: oam.PropertyTypeString, PlatformReserved: true,
			Description: "Platform-reserved: where an Ingress that only redirects sends requests (expose redirectTo).",
		},
		platformStripPathProperty: {
			Type: oam.PropertyTypeBoolean, PlatformReserved: true,
			Description: "Platform-reserved: the Ingress cuts the path of its rules off before a request reaches the component (expose stripPath).",
		},
		"servicePort":   {Type: oam.PropertyTypeInteger, Description: "Service port to route to when the component does not expose one (e.g. a Helm chart)."},
		"serviceName":   {Type: oam.PropertyTypeString, Description: "Service name to route to; requires servicePort to also be set."},
		"name":          {Type: oam.PropertyTypeString, Description: "Overrides the sub-application name, allowing multiple ingress traits per component."},
		"networkPolicy": schemaNetworkPolicy(true),
	}, ingressDerivedNames, ingressDerivedValues)
}

// routingObjectName is the default name of the object a routing trait generates
// for a component, which is also its sub-application's default name:
// <component>-<kind>. A name over 253 characters is shortened by the one rule,
// the suffix kept whole.
func routingObjectName(component, kind string) string {
	return oam.ShortenNameWithSuffix(component, "-"+kind, oam.ShortenLimitSubdomain)
}

// routingObjectNameOr is the name of a routing trait's object at Generate: the
// one Apply stored, or the application's on a config built directly. The
// object is not named after the sub-application it ends up in, and the two are
// resolved apart: the naming hook may rename either one alone
// (go-kure/launcher#787).
func routingObjectNameOr(objectName string, app *stack.Application) string {
	if objectName != "" {
		return objectName
	}
	return app.Name
}

// Apply creates an Ingress resource for the component's service.
// If the optional 'name' property is set, that value is used as the sub-application
// name, enabling multiple ingress traits on the same component without collision.
func (h *IngressHandler) Apply(trait *oam.Trait, app *stack.Application, bundle *stack.Bundle) error {
	props, class, taken := withRouteClass(trait)
	config, err := h.parseProperties(props, app)
	if err != nil {
		return err
	}
	if taken {
		hosts := make([]string, 0, len(config.Rules))
		for _, r := range config.Rules {
			hosts = append(hosts, r.Host)
		}
		for _, entry := range config.TLS {
			hosts = append(hosts, entry.Hosts...)
		}
		if err := checkRouteClass(trait, props, class, hosts, app.Name); err != nil {
			return err
		}
		if err := checkServerAliases(class, config.Annotations[serverAliasAnnotation], app.Name); err != nil {
			return err
		}
	}
	config.selectorLabels = trait.SelectorLabels(app.Name)
	config.component = app

	def := config.Name
	if def == "" {
		def = routingObjectName(app.Name, "ingress")
	}
	// A lowering rule that set the whole name (`expose`) decides the default of
	// the Ingress and of its managed Secret; `name` then names the
	// sub-application alone.
	objectDef, authored, secretDef := def, config.Name, managedTLSSecretName(app.Name)
	whole, err := loweredObjectName(trait)
	if err != nil {
		return err
	}
	if whole != "" {
		objectDef, authored, secretDef = whole, "", managedTLSSecretName(whole)
	}
	var defaulted bool
	if config.objectName, defaulted, err = resolveObjectName(trait, oam.NameRoleIngress, ingressKind, app.Namespace, "name", authored, objectDef); err != nil {
		return err
	}
	if defaulted && config.Name == "" {
		reportFill(&config.BuiltinDefaultLog, "ingress", "name")
	}
	if m := config.managedTLS; m != nil {
		name, defaulted, err := resolveObjectName(trait, oam.NameRoleTLSSecret, secretKind, app.Namespace,
			"secretName", m.secretName, secretDef)
		if err != nil {
			return err
		}
		if defaulted {
			reportFill(&config.BuiltinDefaultLog, "ingress", managedTLSProperty+".secretName")
		}
		config.TLS = append(config.TLS, IngressTLS{Hosts: m.hosts, SecretName: name})
		config.managedSecret = name
	}
	// The hook's answer names the Ingress alone: the sub-application keeps the
	// authored name, else launcher's default (go-kure/launcher#787).
	subAppName, err := resolveSubApplicationName(trait, def)
	if err != nil {
		return err
	}
	ingressApp := stack.NewApplication(subAppName, app.Namespace, config)
	bundle.Applications = append(bundle.Applications, ingressApp)
	return nil
}

// platformAnnotationsOf reads the platformAnnotations property. A lowering rule
// hands over its own Go value, which reaches the handler as it was
// written, so the object may be any string-keyed map (a map[string]string as
// well as the map[string]any a decoder gives) and a value any string type. The
// first key in sorted order whose value is no string is the one refused.
func platformAnnotationsOf(raw any) (map[string]string, error) {
	values, err := stringKeyedObject(platformAnnotationsProperty, raw)
	if err != nil {
		return nil, err
	}
	annotations := make(map[string]string, len(values))
	for _, k := range slices.Sorted(maps.Keys(values)) {
		value := reflect.ValueOf(values[k])
		if value.Kind() != reflect.String {
			return nil, errors.Errorf("%s.%s: expected a string, got %T", platformAnnotationsProperty, k, values[k])
		}
		annotations[k] = value.String()
	}
	return annotations, nil
}

// stringKeyedObject reads the object value of a platform-reserved property:
// any string-keyed map, since a lowering rule's Go value reaches the handler as
// it was written.
func stringKeyedObject(property string, raw any) (map[string]any, error) {
	object := reflect.ValueOf(raw)
	if object.Kind() != reflect.Map || object.Type().Key().Kind() != reflect.String {
		return nil, errors.Errorf("%s: expected object, got %T", property, raw)
	}
	values := make(map[string]any, object.Len())
	for entries := object.MapRange(); entries.Next(); {
		values[entries.Key().String()] = entries.Value().Interface()
	}
	return values, nil
}

// managedTLS is the managed TLS entry of an ingress trait (managedTLSProperty).
type managedTLS struct {
	hosts []string
	// secretName is the Secret name the platform wrote for the entry, "" for
	// the default (managedTLSSecretName).
	secretName string
}

// managedTLSValue is the shape of the managedTLS property, for the strict
// decode.
type managedTLSValue struct {
	Hosts      []string `yaml:"hosts"`
	SecretName *string  `yaml:"secretName"`
}

// managedTLSOf reads the managedTLS property: an object with at least one host,
// and a secretName, when present, that can name the Secret (as written, never
// shortened). Like platformAnnotations it may be any string-keyed map.
func managedTLSOf(raw any) (*managedTLS, error) {
	object, err := stringKeyedObject(managedTLSProperty, raw)
	if err != nil {
		return nil, err
	}
	value, err := builtin.DecodeStrict[managedTLSValue](object)
	if err != nil {
		return nil, errors.Wrapf(err, "%s", managedTLSProperty)
	}
	if len(value.Hosts) == 0 {
		return nil, errors.Errorf("%s.hosts: at least one host is required", managedTLSProperty)
	}
	for i, host := range value.Hosts {
		if err := hostname.Check(host, true, true); err != nil {
			return nil, errors.Errorf("%s.hosts[%d]: %w", managedTLSProperty, i, err)
		}
	}
	managed := &managedTLS{hosts: value.Hosts}
	if value.SecretName != nil {
		if err := checkAuthoredObjectName(managedTLSProperty+".secretName", "the managed TLS Secret", *value.SecretName); err != nil {
			return nil, err
		}
		managed.secretName = *value.SecretName
	}
	return managed, nil
}

// managedTLSSecretName is the default name of the managed TLS Secret: base,
// the component name or the whole name a lowering rule set for the Ingress, then
// "-tls", shortened by the one rule when it is over 253 characters.
func managedTLSSecretName(base string) string {
	return oam.ShortenNameWithSuffix(base, "-tls", oam.ShortenLimitSubdomain)
}

func (h *IngressHandler) parseProperties(props map[string]any, app *stack.Application) (*IngressConfig, error) {
	if err := refuseRemoved(props, ingressRemoved, "ingress"); err != nil {
		return nil, err
	}
	defaultPort := resolveDefaultPort(app)
	config := &IngressConfig{
		componentName: app.Name,
		ServiceName:   resolveServiceName(app),
	}
	// Nothing reaches the backend of an Ingress that only redirects, so the
	// component need have no Service: the path still has to name one.
	config.redirectTo, _ = props[platformRedirectProperty].(string)
	config.stripPath, _ = props[platformStripPathProperty].(bool)
	if config.redirectTo != "" {
		if defaultPort <= 0 {
			defaultPort = redirectBackendPort
		}
		// A component name may start with a digit, or hold a "." where no pod
		// is named after it.
		if len(validation.IsDNS1035Label(config.ServiceName)) > 0 {
			config.ServiceName = redirectBackendName
		}
	}

	// Trait-level explicit backend — allows routing traits on component types that do not
	// implement servicePortProvider (e.g. helmrelease). servicePort is parsed first so that
	// an invalid value is rejected before serviceName can be honoured.
	traitPortProvided := false
	if _, hasServicePort := props["servicePort"]; hasServicePort {
		sp, ok := toIngressPort(props["servicePort"])
		if !ok {
			return nil, errors.Errorf("servicePort must be a valid port number (1–65535)")
		}
		if existingPort := resolveDefaultPort(app); existingPort > 0 {
			return nil, errors.Errorf(
				"servicePort may not be set on a component that already exposes service port %d; "+
					"use path-level 'port' or 'backend' overrides instead",
				existingPort)
		}
		if err := checkTraitServicePort(app); err != nil {
			return nil, err
		}
		defaultPort = sp
		traitPortProvided = true
	}
	if sn, ok := props["serviceName"].(string); ok && sn != "" {
		if !traitPortProvided {
			return nil, errors.Errorf("serviceName requires a valid servicePort to also be set on the trait")
		}
		config.ServiceName = sn
	}

	// An authored name is used as written or refused, the empty string too: it
	// is not a way to ask for the default (go-kure/launcher#787).
	if name, ok := props["name"].(string); ok {
		if err := checkAuthoredObjectName("name", "the Ingress", name); err != nil {
			return nil, err
		}
		config.Name = name
	}

	// An annotation authored with a null value is absent, per the package's
	// null contract: it is not written as the text "<nil>".
	if rawAnnotations, ok := props["annotations"].(map[string]any); ok && rawAnnotations != nil {
		config.Annotations = make(map[string]string, len(rawAnnotations))
		for k, v := range rawAnnotations {
			if oam.IsNullValue(v) {
				continue
			}
			config.Annotations[k] = fmt.Sprintf("%v", v)
		}
	}

	// The platform's annotations are kept apart from the authored ones up to
	// Generate. Its value is authoritative: an authored annotation of the same
	// key holding another value is refused, never overridden silently. The
	// expose rule refuses the same before it emits the trait, naming the
	// property it writes the value from; this covers another lowering rule that
	// emits the trait. An authored null states no value, as it does for the expose
	// rule: it is absent from the authored annotations above, and the
	// platform's is written.
	if raw, ok := props[platformAnnotationsProperty]; ok && !oam.IsNullValue(raw) {
		platform, err := platformAnnotationsOf(raw)
		if err != nil {
			return nil, err
		}
		config.platformAnnotations = make(map[string]string, len(platform))
		for _, k := range slices.Sorted(maps.Keys(platform)) {
			v := platform[k]
			if authored, ok := config.Annotations[k]; ok && authored != v {
				return nil, errors.Errorf("annotations.%s: %q is not the value the platform sets for this annotation (%q, %s) and cannot override it; remove the annotation",
					k, authored, v, platformAnnotationsProperty)
			}
			config.platformAnnotations[k] = v
		}
	}
	// cert-manager issues no certificate for an Ingress that has one of these
	// beside cluster-issuer (v1.22.0, pkg/controller/certificate-shim/sync.go).
	if config.platformAnnotations[clusterIssuerAnnotation] != "" {
		for _, k := range []string{"cert-manager.io/issuer", "cert-manager.io/issuer-kind", "cert-manager.io/issuer-group"} {
			if _, ok := config.Annotations[k]; ok {
				_, err := refuseExpose(app.Name, "annotations."+k, fmt.Sprintf(
					"annotation %s cannot stand beside %s, which the platform's ClusterIssuer writes: "+
						"cert-manager issues no certificate for an Ingress with both; remove %s", k, clusterIssuerAnnotation, k))
				return nil, err
			}
		}
	}

	// ingress-nginx takes the rewrite of a location from the Ingress a canary
	// shadows, never from the canary.
	if config.stripPath && routeclaim.IsCanary(config.annotations()) {
		_, err := refuseExpose(app.Name, "stripPath", "stripPath cannot be set on a canary: it is handed requests as the "+
			"route it shadows rewrites them; remove stripPath here and set it on that route")
		return nil, err
	}

	class, chosen, err := platformClassOf(props)
	if err != nil {
		return nil, err
	}
	if chosen {
		config.IngressClassName = class.Name
	}

	decoded, err := authoredRules(props["rules"])
	if err != nil {
		return nil, err
	}
	rawRules, ok := decoded.([]any)
	if !ok || len(rawRules) == 0 {
		return nil, errors.Errorf("required property 'rules' missing or empty")
	}
	for i, rawRule := range rawRules {
		ruleMap, ok := rawRule.(map[string]any)
		if !ok || ruleMap == nil {
			return nil, errors.Errorf("rules[%d]: expected object", i)
		}
		if err := checkKeys[ingressRuleFields](ruleMap, fmt.Sprintf("rules[%d]", i)); err != nil {
			return nil, err
		}

		host, ok := ruleMap["host"].(string)
		if !ok || host == "" {
			return nil, errors.Errorf("rules[%d]: required field 'host' missing or not a string", i)
		}
		if err := hostname.Check(host, true, false); err != nil {
			return nil, errors.Errorf("rules[%d].host: %w", i, err)
		}

		rawPaths, ok := ruleMap["paths"].([]any)
		if !ok || len(rawPaths) == 0 {
			return nil, errors.Errorf("rules[%d]: required field 'paths' missing or empty", i)
		}

		rule := IngressRule{Host: host}
		for j, rawPath := range rawPaths {
			// pathMap == nil: a typed-nil element asserts with ok=true and became a
			// `/` Prefix path to the self backend; it is refused like an untyped null
			// (go-kure/launcher#465). Same guard on tls[] below.
			pathMap, ok := rawPath.(map[string]any)
			if !ok || pathMap == nil {
				return nil, errors.Errorf("rules[%d].paths[%d]: expected object", i, j)
			}

			p := IngressPath{
				Path:     "/",
				PathType: "Prefix",
				Port:     defaultPort,
			}

			if path, ok := pathMap["path"].(string); ok {
				p.Path = path
			} else {
				reportFill(&config.BuiltinDefaultLog, "ingress", fmt.Sprintf("rules[%d].paths[%d].path", i, j))
			}

			if pathType, present, refused := authoredWord(pathMap, "pathType", validPathTypes); present {
				if refused != "" {
					return nil, errors.Errorf("rules[%d].paths[%d]: pathType must be 'Prefix', 'Exact', or 'ImplementationSpecific', got %s", i, j, refused)
				}
				p.PathType = pathType
			} else {
				reportFill(&config.BuiltinDefaultLog, "ingress", fmt.Sprintf("rules[%d].paths[%d].pathType", i, j))
			}

			// backendExplicit is true only when the backend names a DIFFERENT service than
			// the component's own. A self-reference (backend == component service name) is
			// treated as implicit so that the same port-mismatch guard applies.
			backendExplicit := false
			if backend, ok := pathMap["backend"].(string); ok && backend != "" {
				p.ServiceName = backend
				if backend != config.ServiceName {
					backendExplicit = true
				}
			}

			// backendSelector is honored only for an explicit external backend: a self/implicit
			// backend is retargeted onto the component's own pods, so a selector there can never
			// take effect — reject it loudly rather than silently ignore.
			if rawSel, ok := pathMap["backendSelector"]; ok {
				if oam.IsNullValue(rawSel) {
					rawSel = nil // a typed nil is refused exactly as an untyped one
				}
				selMap, ok := rawSel.(map[string]any)
				if !ok {
					return nil, errors.Errorf("rules[%d].paths[%d].backendSelector: expected object, got %T", i, j, rawSel)
				}
				if !backendExplicit {
					return nil, errors.Errorf("rules[%d].paths[%d]: backendSelector is only valid with an explicit external 'backend'", i, j)
				}
				sel, err := parseMatchLabelsSelector(selMap, fmt.Sprintf("rules[%d].paths[%d].backendSelector", i, j))
				if err != nil {
					return nil, err
				}
				if len(sel.MatchLabels) == 0 {
					return nil, errors.Errorf("rules[%d].paths[%d].backendSelector.matchLabels: must be non-empty", i, j)
				}
				p.BackendSelector = sel
			}

			portExplicit := false
			if rawPort, ok := pathMap["port"]; ok && !oam.IsNullValue(rawPort) {
				port, ok := toIngressPort(rawPort)
				if !ok {
					return nil, errors.Errorf("rules[%d].paths[%d].port must be a valid port number (1–65535), got %T", i, j, rawPort)
				}
				p.Port = port
				portExplicit = true
			}

			if portName, ok := pathMap["portName"].(string); ok && portName != "" {
				if _, hasPort := pathMap["port"]; !hasPort {
					p.Port = 0
					p.PortName = portName
					portExplicit = true
				}
			}

			// Zero the inherited port only for truly external explicit backends.
			if backendExplicit && !portExplicit {
				p.Port = 0
			}

			// Implicit backend: empty name OR explicit name that resolves to the component's
			// own service — both are subject to the same port constraints.
			if p.ServiceName == "" || p.ServiceName == config.ServiceName {
				if !traitPortProvided && config.redirectTo == "" {
					if err := checkImplicitBackend(app, fmt.Sprintf("rules[%d].paths[%d]", i, j)); err != nil {
						return nil, err
					}
					if p.PortName != "" {
						if err := checkImplicitPortName(app, p.PortName, defaultPort, fmt.Sprintf("rules[%d].paths[%d]", i, j)); err != nil {
							return nil, err
						}
					}
				}
				if portExplicit && p.Port > 0 && p.Port != defaultPort {
					return nil, errors.Errorf(
						"rules[%d].paths[%d]: cannot route implicit backend to port %d — component service exposes port %d; specify an explicit backend name or match the component port",
						i, j, p.Port, defaultPort)
				}
			}
			if p.Port == 0 && p.PortName == "" {
				return nil, errors.Errorf(
					"rules[%d].paths[%d]: cannot determine backend port — configure the component port or specify 'port'/'portName' in the path",
					i, j)
			}
			// The component's own service and its port, where the path names none.
			if p.ServiceName == "" {
				reportFill(&config.BuiltinDefaultLog, "ingress", fmt.Sprintf("rules[%d].paths[%d].backend", i, j))
			}
			if !portExplicit {
				reportFill(&config.BuiltinDefaultLog, "ingress", fmt.Sprintf("rules[%d].paths[%d].port", i, j))
			}

			rule.Paths = append(rule.Paths, p)
		}
		// As on httproute: after the parser, so its own messages stay.
		if _, err := checkAuthored[ingressRuleFields](ruleMap, fmt.Sprintf("rules[%d]", i)); err != nil {
			return nil, err
		}
		config.Rules = append(config.Rules, rule)
	}

	if rawTLS, ok := props["tls"].([]any); ok {
		for i, rawEntry := range rawTLS {
			entry, ok := rawEntry.(map[string]any)
			if !ok || entry == nil {
				return nil, errors.Errorf("tls[%d]: expected object", i)
			}
			tlsEntry := IngressTLS{}
			if rawHosts, ok := entry["hosts"].([]any); ok {
				for j, h := range rawHosts {
					s, ok := h.(string)
					if !ok {
						return nil, errors.Errorf("tls[%d].hosts entries must be strings", i)
					}
					if err := hostname.Check(s, true, true); err != nil {
						return nil, errors.Errorf("tls[%d].hosts[%d]: %w", i, j, err)
					}
					tlsEntry.Hosts = append(tlsEntry.Hosts, s)
				}
			}
			if secretName, ok := entry["secretName"].(string); ok {
				tlsEntry.SecretName = secretName
			}
			config.TLS = append(config.TLS, tlsEntry)
		}
	}
	if raw, ok := props[managedTLSProperty]; ok && !oam.IsNullValue(raw) {
		managed, err := managedTLSOf(raw)
		if err != nil {
			return nil, err
		}
		config.managedTLS = managed
	}

	// Platform-reserved auto-NetworkPolicy inputs (taken from the class).
	sources, err := parseTrafficSources(props, app.Name, "ingress")
	if err != nil {
		return nil, err
	}
	config.sources = sources
	// Self is the component's own Service, not config.ServiceName: a trait-level serviceName may
	// name a Service the component does not own, and that backend is external (go-kure/launcher#399).
	selfServiceName := resolveServiceName(app)
	config.ownServiceName = selfServiceName
	config.ports = collectIngressPorts(config, selfServiceName)
	backendTargets, err := collectIngressBackendTargets(config, selfServiceName)
	if err != nil {
		return nil, err
	}
	config.backendTargets = backendTargets

	return config, nil
}

// IngressConfig implements stack.ApplicationConfig for ingress traits.
type IngressConfig struct {
	// selectorLabels is oam.Trait.SelectorLabels, read at Apply.
	selectorLabels map[string]string
	Name           string
	// objectName is the Ingress's name as Apply resolved it: Name, else the
	// naming hook's, else the default. "" on a config built directly
	// (routingObjectNameOr).
	objectName    string
	componentName string
	// component is the application the trait is on, whose rendered Services the
	// backends must reach; nil on a config built directly.
	component   *stack.Application
	Annotations map[string]string
	// platformAnnotations are the annotations the platform set
	// (platformAnnotationsProperty), which Generate writes beside Annotations.
	platformAnnotations map[string]string
	IngressClassName    string
	Rules               []IngressRule
	TLS                 []IngressTLS
	ServiceName         string
	// managedTLS is the managed TLS entry as parsed (managedTLSProperty), nil
	// when there is none. Apply resolves its Secret's name and appends it to TLS.
	managedTLS *managedTLS
	// managedSecret is the Secret the managed entry of TLS names (managedEntry).
	managedSecret string
	// redirectTo is where an Ingress that only redirects sends requests, as an
	// expose rule wrote it (platformRedirectProperty); "" for every other.
	redirectTo string
	// stripPath says that an expose rule cuts the path of the rules off
	// (platformStripPathProperty).
	stripPath bool
	// patterns holds, for each host name read as patterns, how its paths are
	// written (RewritePaths).
	patterns map[string]oam.PathWriter

	// sources/ports are populated in parseProperties from the platform-reserved
	// networkPolicy.trafficSources rendering; they drive auto-NetworkPolicy synthesis.
	sources []netpol.TrafficSource
	ports   []intstr.IntOrString
	// backendTargets are external backendRef targets (paths naming a separate Service); they
	// drive ingress-synthesis retargeting onto the backend's pods (go-kure/launcher#227).
	backendTargets []netpol.BackendTarget
	// ownServiceName is the Service of the application the trait ran on, the one ports belongs to
	// (go-kure/launcher#1157).
	ownServiceName string

	// BuiltinDefaultLog holds the values parseProperties filled
	// (oam.BuiltinDefaultReporter).
	oam.BuiltinDefaultLog
}

// TrafficSources implements the cluster-level trafficSourceCollector contract.
func (c *IngressConfig) TrafficSources() []netpol.TrafficSource { return c.sources }

// BackendTargets implements the cluster-level backendRefTargetCollector contract: external
// backendRef targets whose ingress allow should land on the backend's pods, not this component's.
func (c *IngressConfig) BackendTargets() []netpol.BackendTarget { return c.backendTargets }

// ComponentName returns the OAM component this sub-app belongs to — always the OAM
// component name, not the K8s Service name — for resource provenance attribution.
func (c *IngressConfig) ComponentName() string { return c.componentName }

// TargetComponentName returns the OAM component label (not the K8s Service name), so the
// synthesized NetworkPolicy selects the component's pods via the configured component
// label key (default {<domain>/component: <name>}, domain from TransformContext.Domain).
func (c *IngressConfig) TargetComponentName() string { return c.ComponentName() }

// BackendPorts implements the cluster-level trafficSourceCollector contract.
func (c *IngressConfig) BackendPorts() []intstr.IntOrString { return c.ports }

// OwnServiceName implements the cluster-level ownServiceReporter contract: the Service BackendPorts
// addresses, which the synthesis attributes to that Service's owner.
func (c *IngressConfig) OwnServiceName() string { return c.ownServiceName }

// RouteClaims implements oam.RouteClaimer: the addresses the Ingress takes.
func (c *IngressConfig) RouteClaims() []oam.RouteClaim {
	spec := networkingv1.IngressSpec{IngressClassName: &c.IngressClassName}
	for _, rule := range c.Rules {
		paths := make([]networkingv1.HTTPIngressPath, len(rule.Paths))
		for i, p := range rule.Paths {
			pathType := toPathType(p.PathType)
			paths[i] = networkingv1.HTTPIngressPath{Path: p.Path, PathType: &pathType}
		}
		spec.Rules = append(spec.Rules, networkingv1.IngressRule{
			Host:             rule.Host,
			IngressRuleValue: networkingv1.IngressRuleValue{HTTP: &networkingv1.HTTPIngressRuleValue{Paths: paths}},
		})
	}
	claims := routeclaim.Ingress(c.componentName, c.annotations(), spec)
	for i := range claims {
		claims[i].RedirectTo = c.redirectTo
		claims[i].TakesHost = redirectsHost(c.redirectTo)
	}
	return claims
}

// StrippedHosts implements oam.PathPatternRoute.
func (c *IngressConfig) StrippedHosts() (string, []string) {
	if !c.stripPath {
		return c.IngressClassName, nil
	}
	hosts := make([]string, len(c.Rules))
	for i, rule := range c.Rules {
		hosts[i] = rule.Host
	}
	return c.IngressClassName, hosts
}

// RewritePaths implements oam.PathPatternRoute.
func (c *IngressConfig) RewritePaths(class, host string, write oam.PathWriter) error {
	if c.IngressClassName != class && c.IngressClassName != "" {
		return nil
	}
	found := false
	for _, rule := range c.Rules {
		if rule.Host != host {
			continue
		}
		if c.IngressClassName == "" {
			for _, p := range rule.Paths {
				if err := ingressnginx.CheckClassless(p.Path, string(toPathType(p.PathType))); err != nil {
					return err
				}
			}
			continue
		}
		for _, p := range rule.Paths {
			if _, _, err := write(p.Path, string(toPathType(p.PathType))); err != nil {
				return err
			}
			found = true
		}
	}
	if !found {
		return nil
	}
	if err := ingressnginx.CheckAnnotations(c.Annotations, c.platformAnnotations); err != nil {
		return err
	}
	if c.patterns == nil {
		c.patterns = map[string]oam.PathWriter{}
	}
	c.patterns[host] = write
	return nil
}

// managedEntry is the index in TLS of the managed entry, or -1 where there is
// none. TLS is exported, so a caller can have changed it since Apply.
func (c *IngressConfig) managedEntry() int {
	if c.managedTLS == nil {
		return -1
	}
	return slices.IndexFunc(c.TLS, func(t IngressTLS) bool { return t.SecretName == c.managedSecret })
}

// ManagedCertificate implements oam.CertificateSharer: the managed TLS entry of
// an Ingress that asks the platform's ClusterIssuer.
func (c *IngressConfig) ManagedCertificate() (oam.IngressCertificate, bool) {
	issuer := c.platformAnnotations[clusterIssuerAnnotation]
	at := c.managedEntry()
	if at < 0 || issuer == "" {
		return oam.IngressCertificate{}, false
	}
	annotations := c.annotations()
	entry := c.TLS[at]
	cert := oam.IngressCertificate{
		Component:    c.componentName,
		Ingress:      c.objectName,
		Issuer:       issuer,
		SecretName:   entry.SecretName,
		Hosts:        slices.Clone(entry.Hosts),
		Written:      c.managedTLS.secretName != "",
		OtherEntries: len(c.TLS) > 1,
		Canary:       routeclaim.IsCanary(annotations),
		Root: slices.ContainsFunc(c.Rules, func(r IngressRule) bool {
			return slices.ContainsFunc(r.Paths, func(p IngressPath) bool {
				return cmp.Or(p.Path, "/") == "/" && toPathType(p.PathType) != networkingv1.PathTypeExact
			})
		}),
	}
	for key := range annotations {
		if key != clusterIssuerAnnotation && isCertManagerAnnotation(key) {
			cert.OwnAnnotations = true
		}
	}
	return cert, true
}

// isCertManagerAnnotation reports whether key is an annotation cert-manager
// reads on an Ingress.
func isCertManagerAnnotation(key string) bool {
	return strings.HasPrefix(key, "cert-manager.io/") ||
		strings.HasPrefix(key, "acme.cert-manager.io/") || key == "kubernetes.io/tls-acme"
}

// ShareCertificate implements oam.CertificateSharer: the managed entry names
// secretName, and the Ingress loses the issuer annotation, the author's copy of
// the platform's value too.
func (c *IngressConfig) ShareCertificate(secretName string) {
	delete(c.platformAnnotations, clusterIssuerAnnotation)
	delete(c.Annotations, clusterIssuerAnnotation)
	if at := c.managedEntry(); at >= 0 {
		c.TLS[at].SecretName, c.managedSecret = secretName, secretName
	}
}

// PlatformAnnotations returns the annotations the Ingress carries from the
// platform's input, not from the document: what the trait's platformAnnotations
// property held, in a map of its own, nil when it held none. The check of the
// consumer's reserved metadata keys (oam.TransformContext.ReservedMetadataKeys)
// reads it through an unexported contract of package oam, which a config of
// another package can only meet with an exported method, and passes each of
// these annotations with the value given here.
func (c *IngressConfig) PlatformAnnotations() map[string]string {
	return maps.Clone(c.platformAnnotations)
}

// annotations returns the Ingress's annotations: the authored ones, and the
// platform's over them in a map of its own. parseProperties has refused an
// authored value that differs from the platform's.
func (c *IngressConfig) annotations() map[string]string {
	if len(c.platformAnnotations) == 0 {
		return maps.Clone(c.Annotations)
	}
	merged := make(map[string]string, len(c.Annotations)+len(c.platformAnnotations))
	maps.Copy(merged, c.Annotations)
	maps.Copy(merged, c.platformAnnotations)
	return merged
}

// IngressRule represents a single host rule with its paths.
type IngressRule struct {
	Host  string
	Paths []IngressPath
}

// IngressPath represents a single path within a rule.
type IngressPath struct {
	Path        string
	PathType    string
	ServiceName string // empty means use IngressConfig.ServiceName (= component service)
	Port        int32
	PortName    string
	// BackendSelector is the authored pod selector (matchLabels only) for an external backend
	// Service — only valid when ServiceName names a service other than the component's own. It
	// drives ingress-synthesis onto the backend's pods when the Service has no owning component.
	BackendSelector *metav1.LabelSelector
}

// IngressTLS represents a TLS entry.
type IngressTLS struct {
	Hosts      []string
	SecretName string
}

// Generate creates a Kubernetes Ingress resource.
func (c *IngressConfig) Generate(app *stack.Application) ([]*client.Object, error) {
	// A redirect sends nothing to its backend, so no Service need be there.
	var backends []string
	if c.redirectTo == "" {
		for _, rule := range c.Rules {
			for _, p := range rule.Paths {
				backends = append(backends, cmp.Or(p.ServiceName, c.ServiceName))
			}
		}
	}
	check := reachCheck{trait: "ingress", object: "Ingress", component: c.componentName, namespace: app.Namespace}
	if err := check.checkServiceReach(c.component, backends,
		"an Ingress sends to a Service of its own namespace only; move the Service to that namespace, or name another backend"); err != nil {
		return nil, err
	}
	ingress := kubernetes.CreateIngress(routingObjectNameOr(c.objectName, app), app.Namespace)
	ingress.Labels = componentLabels(c.selectorLabels, c.componentName)
	ingress.Annotations = c.annotations()
	if c.IngressClassName != "" {
		kubernetes.SetIngressClassName(ingress, c.IngressClassName)
	}

	for _, rule := range c.Rules {
		ingressRule := &networkingv1.IngressRule{Host: rule.Host}
		for _, p := range rule.Paths {
			path, pathType := p.Path, toPathType(p.PathType)
			if write := c.patterns[rule.Host]; write != nil {
				written, writtenType, err := write(path, string(pathType))
				if err != nil {
					return nil, err
				}
				path, pathType = written, networkingv1.PathType(writtenType)
			}
			var servicePort networkingv1.ServiceBackendPort
			if p.Port > 0 {
				servicePort = networkingv1.ServiceBackendPort{Number: p.Port}
			} else {
				servicePort = networkingv1.ServiceBackendPort{Name: p.PortName}
			}
			serviceName := p.ServiceName
			if serviceName == "" {
				serviceName = c.ServiceName
			}
			kubernetes.AddIngressRulePath(ingressRule, networkingv1.HTTPIngressPath{
				Path:     path,
				PathType: &pathType,
				Backend: networkingv1.IngressBackend{
					Service: &networkingv1.IngressServiceBackend{
						Name: serviceName,
						Port: servicePort,
					},
				},
			})
		}
		kubernetes.AddIngressRule(ingress, ingressRule)
	}

	for _, tls := range c.TLS {
		kubernetes.AddIngressTLS(ingress, networkingv1.IngressTLS{
			Hosts:      slices.Clone(tls.Hosts),
			SecretName: tls.SecretName,
		})
	}

	obj := client.Object(ingress)
	return []*client.Object{&obj}, nil
}

// toIngressPort reads a service port: a whole number of any Go integer kind, or an
// integral float, in 1–65535. Anything else — a fraction, zero, a negative, a value
// that would only fit after wrapping — is refused, never converted
// (go-kure/launcher#525).
func toIngressPort(v any) (int32, bool) {
	n, ok := oam.IntegerValue(v)
	if !ok || n < 1 || n > 65535 {
		return 0, false
	}
	return int32(n), true
}

func toPathType(s string) networkingv1.PathType {
	switch s {
	case "Exact":
		return networkingv1.PathTypeExact
	case "ImplementationSpecific":
		return networkingv1.PathTypeImplementationSpecific
	default:
		return networkingv1.PathTypePrefix
	}
}
