package traits

import (
	"fmt"
	"maps"
	"math"
	"time"

	"github.com/go-kure/kure/pkg/kubernetes"
	"github.com/go-kure/kure/pkg/stack"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/internal/hostname"
	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/internal/routeclaim"
	"github.com/go-kure/launcher/pkg/oam/netpol"
)

// HTTPRouteHandler handles OAM httproute traits.
type HTTPRouteHandler struct{}

// CanHandle returns true for httproute trait type.
func (h *HTTPRouteHandler) CanHandle(traitType string) bool {
	return traitType == "httproute"
}

// Apply creates an HTTPRoute resource for the component's service.
// If the optional 'name' property is set, that value is used as the sub-application
// name, enabling multiple httproute traits on the same component without collision.
func (h *HTTPRouteHandler) Apply(trait *oam.Trait, app *stack.Application, bundle *stack.Bundle) error {
	props, class, taken := withRouteClass(trait)
	config, err := h.parseProperties(props, app)
	if err != nil {
		return err
	}
	if taken {
		if err := checkRouteClass(trait, props, class, config.Hostnames, app.Name); err != nil {
			return err
		}
	} else if oam.IsNullValue(props[platformClassProperty]) {
		// The author named the Gateway: no class says which hosts it accepts
		// or where its traffic comes from.
		if len(config.Hostnames) > 0 {
			trait.Warnf("parentRefs names the Gateway, so host names are not checked")
		}
		if oam.IsNullValue(props["networkPolicy"]) {
			trait.Warnf("parentRefs names the Gateway, so the trait adds no NetworkPolicy rule for its traffic")
		}
	}
	config.selectorLabels = trait.SelectorLabels(app.Name)
	config.component = app

	def := config.Name
	if def == "" {
		def = routingObjectName(app.Name, "httproute")
	}
	// A lowering rule that set the whole name (`expose`) decides the default of
	// the HTTPRoute; `name` then names the sub-application alone.
	objectDef, authored := def, config.Name
	whole, err := loweredObjectName(trait)
	if err != nil {
		return err
	}
	if whole != "" {
		objectDef, authored = whole, ""
	}
	var defaulted bool
	if config.objectName, defaulted, err = resolveObjectName(trait, oam.NameRoleHTTPRoute, httpRouteKind, app.Namespace, "name", authored, objectDef); err != nil {
		return err
	}
	if defaulted && config.Name == "" {
		reportFill(&config.BuiltinDefaultLog, "httproute", "name")
	}
	// The hook's answer names the HTTPRoute alone: the sub-application keeps the
	// authored name, else launcher's default (go-kure/launcher#787).
	subAppName, err := resolveSubApplicationName(trait, def)
	if err != nil {
		return err
	}
	routeApp := stack.NewApplication(
		subAppName,
		app.Namespace,
		config,
	)
	bundle.Applications = append(bundle.Applications, routeApp)
	return nil
}

// synthesizeParentRef builds a Gateway API parentRef map from a gateway name and
// (optional) namespace, applying the "gateway-system" default. Shared by the
// httproute trait's class synthesis and the expose trait's gateway path.
func synthesizeParentRef(name, namespace string) map[string]any {
	if namespace == "" {
		namespace = "gateway-system"
	}
	return map[string]any{"name": name, "namespace": namespace}
}

// httpRouteDerivedNames and httpRouteDerivedValues are the derived marks of the trait's properties.
var httpRouteDerivedNames = map[string]string{
	"name": "<component>-httproute. Shortened past 253 characters.",
}

var httpRouteDerivedValues = map[string]string{
	"serviceName":         "The name of the component's Service, else the component name. An authored one needs servicePort beside it, so it is refused wherever servicePort is.",
	"servicePort":         "The first port of the component's Service. None is derived without a Service, from an ExternalName one, even with ports, or from a headless one with no port. An authored one is refused where the component exposes a port, or its Service is an ExternalName one or headless with no port.",
	"parentRefs":          "One reference to the Gateway of the trait's class, where parentRefs is not written.",
	"rules[].backendRefs": "One reference: the name from the trait's serviceName, else the component's Service name, else the component name; the port from the trait's servicePort, else the Service's first port.",
}

// PropertySchema declares the httproute trait's user-facing properties. The Gateway
// API rule tree (matches/filters/backendRefs/timeouts) is deep, so rule items are
// kept open beyond the enumerated backendRefs/matches/filters keys.
// `platformClass` and `networkPolicy` are platform-reserved keys, written by the
// expose rule that emits the trait.
func (h *HTTPRouteHandler) PropertySchema() map[string]oam.PropertySchema {
	// openArray builds an array of opaque objects; matches/backendRefs/filters share
	// the shape but have different meanings, so an accurate description is passed in.
	openArray := func(arrayDesc, itemDesc string) oam.PropertySchema {
		return oam.PropertySchema{
			Type:        oam.PropertyTypeArray,
			Description: arrayDesc,
			Items:       &oam.PropertySchema{Type: oam.PropertyTypeObject, AdditionalProperties: true, Description: itemDesc},
		}
	}
	return oam.DeclareDerived(map[string]oam.PropertySchema{
		"parentRefs": {
			Type:        oam.PropertyTypeArray,
			Description: "Gateway parent references this route attaches to.",
			Items: &oam.PropertySchema{
				Type:        oam.PropertyTypeObject,
				Description: "A single Gateway parent reference.",
				Properties: map[string]oam.PropertySchema{
					"name":      {Type: oam.PropertyTypeString, Required: true, Description: "Name of the parent Gateway."},
					"namespace": {Type: oam.PropertyTypeString, Description: "Namespace of the parent Gateway (defaults to gateway-system)."},
				},
			},
		},
		"hostnames": {Type: oam.PropertyTypeArray, Description: "Hostnames this route matches.", Items: &oam.PropertySchema{Type: oam.PropertyTypeString, Description: "A hostname the route matches."}},
		"rules": {
			Type:        oam.PropertyTypeArray,
			Required:    true,
			Description: "Routing rules for the HTTPRoute.",
			Items: &oam.PropertySchema{
				Type:                 oam.PropertyTypeObject,
				AdditionalProperties: true,
				Description:          "A single routing rule (name, matches, backends, filters, timeouts, retry).",
				Properties: map[string]oam.PropertySchema{
					"name":        {Type: oam.PropertyTypeString, Description: "Name of the rule."},
					"retry":       {Type: oam.PropertyTypeObject, AdditionalProperties: true, Description: "Per-rule retry: codes, attempts and backoff."},
					"matches":     openArray("Gateway API match conditions selecting requests for this rule.", "A single Gateway API match condition."),
					"backendRefs": openArray("Backend services requests matching this rule are forwarded to.", "A single backend reference (name/port)."),
					"filters":     openArray("Gateway API filters applied to matching requests.", "A single Gateway API filter (e.g. RequestRedirect, URLRewrite)."),
					"timeouts":    {Type: oam.PropertyTypeObject, AdditionalProperties: true, Description: "Per-rule request and backendRequest timeouts."},
				},
			},
		},
		"annotations": {Type: oam.PropertyTypeObject, AdditionalProperties: true, Description: "Additional annotations to set on the generated HTTPRoute resource."},
		"class":       {Type: oam.PropertyTypeClass, Of: []string{gatewayClassType}, Description: "Which Gateway the route attaches to. Unwritten takes the Cluster Profile's default Gateway class; with none the build fails. Not written beside parentRefs."},
		platformClassProperty: {
			Type: oam.PropertyTypeObject, PlatformReserved: true,
			Description: "Platform-reserved Gateway a lowering rule already chose (expose); no class is resolved beside it.",
			Properties: map[string]oam.PropertySchema{
				"name":      {Type: oam.PropertyTypeString, Required: true, Description: "Name of the Gateway."},
				"namespace": {Type: oam.PropertyTypeString, Description: "Namespace of the Gateway (defaults to gateway-system)."},
			},
		},
		platformRedirectProperty: {
			Type: oam.PropertyTypeString, PlatformReserved: true,
			Description: "Platform-reserved: where a route that only redirects sends requests (expose redirectTo).",
		},
		"servicePort":   {Type: oam.PropertyTypeInteger, Description: "Service port to route to when the component does not expose one."},
		"serviceName":   {Type: oam.PropertyTypeString, Description: "Service name to route to; requires servicePort to also be set."},
		"name":          {Type: oam.PropertyTypeString, Description: "Overrides the sub-application name, allowing multiple httproute traits per component."},
		"networkPolicy": schemaNetworkPolicy(true),
	}, httpRouteDerivedNames, httpRouteDerivedValues)
}

func (h *HTTPRouteHandler) parseProperties(props map[string]any, app *stack.Application) (*HTTPRouteConfig, error) {
	if err := refuseRemoved(props, httpRouteRemoved, "httproute"); err != nil {
		return nil, err
	}
	defaultPort := resolveDefaultPort(app)
	config := &HTTPRouteConfig{
		componentName: app.Name,
	}
	config.redirectTo, _ = props[platformRedirectProperty].(string)

	// Trait-level explicit backend — same semantics as ingress: servicePort first,
	// then serviceName; both guarded against components with a known service port.
	traitPortProvided := false
	defaultServiceName := resolveServiceName(app)
	if _, hasServicePort := props["servicePort"]; hasServicePort {
		sp, ok := toIngressPort(props["servicePort"])
		if !ok {
			return nil, errors.Errorf("servicePort must be a valid port number (1–65535)")
		}
		if existingPort := resolveDefaultPort(app); existingPort > 0 {
			return nil, errors.Errorf(
				"servicePort may not be set on a component that already exposes service port %d; "+
					"use backendRef-level 'port' or an explicit 'name' instead",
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
		defaultServiceName = sn
	}

	// Optional: name (for multiple httproute traits on the same component)
	// An authored name is used as written or refused, the empty string too: it
	// is not a way to ask for the default (go-kure/launcher#787).
	if name, ok := props["name"].(string); ok {
		if err := checkAuthoredObjectName("name", "the HTTPRoute", name); err != nil {
			return nil, err
		}
		config.Name = name
	}

	// Optional: additional annotations on the generated HTTPRoute. Mirrors
	// IngressHandler.parseProperties's identical block (ingress.go) — annotations
	// are a generic Kubernetes concept, not nginx-ingress-specific, so both
	// routes support them the same way. A null value is absent there as here.
	if rawAnnotations, ok := props["annotations"].(map[string]any); ok && rawAnnotations != nil {
		config.Annotations = make(map[string]string, len(rawAnnotations))
		for k, v := range rawAnnotations {
			if oam.IsNullValue(v) {
				continue
			}
			config.Annotations[k] = fmt.Sprintf("%v", v)
		}
	}

	// The Gateway is named by parentRefs, else by the class: one reference is
	// built from it.
	class, chosen, err := platformClassOf(props)
	if err != nil {
		return nil, err
	}
	rawParentRefs, err := authoredList(props, "parentRefs")
	if err != nil {
		return nil, err
	}
	switch {
	case len(rawParentRefs) > 0:
		if chosen || !oam.IsNullValue(props["class"]) {
			return nil, errors.New("`class` may not be written beside parentRefs, which names the Gateway itself: write one of the two")
		}
	case chosen:
		rawParentRefs = []any{synthesizeParentRef(class.Name, class.Namespace)}
	default:
		return nil, errors.New("required property 'parentRefs' missing or empty (and no Gateway class to build it from)")
	}
	for i, rawRef := range rawParentRefs {
		refMap, ok := rawRef.(map[string]any)
		if !ok || refMap == nil {
			return nil, errors.Errorf("parentRefs[%d]: expected object", i)
		}
		name, ok := refMap["name"].(string)
		if !ok || name == "" {
			return nil, errors.Errorf("parentRefs[%d]: required field 'name' missing or not a string", i)
		}
		ref := ParentRef{Name: name}
		if ns, ok := refMap["namespace"].(string); ok {
			ref.Namespace = ns
		}
		if _, err := checkAuthored[parentRefFields](refMap, fmt.Sprintf("parentRefs[%d]", i)); err != nil {
			return nil, err
		}
		config.ParentRefs = append(config.ParentRefs, ref)
	}

	// Optional: hostnames. A value that is not a list would leave the route on every
	// host, so it is refused.
	rawHostnames, err := authoredList(props, "hostnames")
	if err != nil {
		return nil, err
	}
	for i, rawHost := range rawHostnames {
		s, ok := rawHost.(string)
		if !ok {
			return nil, errors.Errorf("hostnames[%d]: hostnames entries must be strings", i)
		}
		if err := hostname.Check(s, true, false); err != nil {
			return nil, errors.Errorf("hostnames[%d]: %w", i, err)
		}
		config.Hostnames = append(config.Hostnames, s)
	}

	// Required: rules
	decoded, err := authoredRules(props["rules"])
	if err != nil {
		return nil, err
	}
	rawRules, ok := decoded.([]any)
	if !ok || len(rawRules) == 0 {
		return nil, errors.New("required property 'rules' missing or empty")
	}
	// Every `m == nil` / `l == nil` beside a comma-ok assertion in this parser is the
	// typed-nil guard: map[string]any(nil) and []any(nil) assert with ok=true, and
	// without it a null element became a catch-all rule, match or self backend, and
	// a null optional block was emitted as an empty one. Each takes the answer an
	// untyped null takes (go-kure/launcher#465).
	for i, rawRule := range rawRules {
		ruleMap, ok := rawRule.(map[string]any)
		if !ok || ruleMap == nil {
			return nil, errors.Errorf("rules[%d]: expected object", i)
		}

		path := fmt.Sprintf("rules[%d]", i)
		if err := checkKeys[gatewayv1.HTTPRouteRule](withoutSelectors(ruleMap), path); err != nil {
			return nil, err
		}

		rule := HTTPRouteRule{}

		// Optional: matches
		if rawMatches, ok := ruleMap["matches"].([]any); ok {
			for j, rawMatch := range rawMatches {
				matchMap, ok := rawMatch.(map[string]any)
				if !ok || matchMap == nil {
					return nil, errors.Errorf("rules[%d].matches[%d]: expected object", i, j)
				}

				match := HTTPRouteMatch{}

				// Optional: path
				if rawPath, ok := matchMap["path"].(map[string]any); ok && rawPath != nil {
					pm := &PathMatch{
						Type:  "PathPrefix",
						Value: "/",
					}
					// A type is one of the Gateway API words or is left out: a word
					// the generator does not know, and a value that is not a
					// string, are refused, never read as the default
					// (go-kure/launcher#1592, go-kure/launcher#1598).
					if t, present, refused := authoredWord(rawPath, "type", validPathMatchTypes); present {
						if refused != "" {
							return nil, errors.Errorf("rules[%d].matches[%d].path: type must be 'PathPrefix', 'Exact', or 'RegularExpression', got %s", i, j, refused)
						}
						pm.Type = t
					} else {
						reportFill(&config.BuiltinDefaultLog, "httproute", fmt.Sprintf("rules[%d].matches[%d].path.type", i, j))
					}
					if v, ok := rawPath["value"].(string); ok {
						pm.Value = v
					} else {
						reportFill(&config.BuiltinDefaultLog, "httproute", fmt.Sprintf("rules[%d].matches[%d].path.value", i, j))
					}
					match.Path = pm
				}

				// Optional: headers
				if rawHeaders, ok := matchMap["headers"].([]any); ok {
					for k, rawHeader := range rawHeaders {
						headerMap, ok := rawHeader.(map[string]any)
						if !ok || headerMap == nil {
							return nil, errors.Errorf("rules[%d].matches[%d].headers[%d]: expected object", i, j, k)
						}
						hm := HeaderMatch{
							Type: "Exact",
						}
						// As for a path's type: a known word, or left out.
						if t, present, refused := authoredWord(headerMap, "type", validHeaderMatchTypes); present {
							if refused != "" {
								return nil, errors.Errorf("rules[%d].matches[%d].headers[%d]: type must be 'Exact' or 'RegularExpression', got %s", i, j, k, refused)
							}
							hm.Type = t
						} else {
							reportFill(&config.BuiltinDefaultLog, "httproute", fmt.Sprintf("rules[%d].matches[%d].headers[%d].type", i, j, k))
						}
						name, ok := headerMap["name"].(string)
						if !ok || name == "" {
							return nil, errors.Errorf("rules[%d].matches[%d].headers[%d]: required field 'name' missing", i, j, k)
						}
						hm.Name = name
						value, ok := headerMap["value"].(string)
						if !ok {
							return nil, errors.Errorf("rules[%d].matches[%d].headers[%d]: required field 'value' missing", i, j, k)
						}
						hm.Value = value
						match.Headers = append(match.Headers, hm)
					}
				}

				rule.Matches = append(rule.Matches, match)
			}
		}

		// Optional: backendRefs
		if rawBackends, ok := ruleMap["backendRefs"].([]any); ok && rawBackends != nil {
			for j, rawBackend := range rawBackends {
				backendMap, ok := rawBackend.(map[string]any)
				if !ok || backendMap == nil {
					return nil, errors.Errorf("rules[%d].backendRefs[%d]: expected object", i, j)
				}
				// nameExplicit is true only when the backendRef names a DIFFERENT service
				// than the component's own. A self-reference is treated as implicit so
				// the same port-mismatch guard applies.
				selfServiceName := defaultServiceName
				nameExplicit := false
				br := BackendRef{
					Name: selfServiceName,
					Port: defaultPort,
				}
				nameFilled := true
				if name, ok := backendMap["name"].(string); ok {
					br.Name = name
					nameFilled = false
					if name != selfServiceName {
						nameExplicit = true
					}
				}
				portExplicit := false
				if rawPort, ok := backendMap["port"]; ok && !oam.IsNullValue(rawPort) {
					port, ok := toIngressPort(rawPort)
					if !ok {
						return nil, errors.Errorf("rules[%d].backendRefs[%d].port must be a valid port number (1–65535), got %T", i, j, rawPort)
					}
					br.Port = port
					portExplicit = true
				}
				if nameExplicit && !portExplicit {
					br.Port = 0
				}

				// backendSelector is honored only for an explicit external backend (see ingress).
				if rawSel, ok := backendMap["backendSelector"]; ok {
					if oam.IsNullValue(rawSel) {
						rawSel = nil // a typed nil is refused exactly as an untyped one
					}
					selMap, ok := rawSel.(map[string]any)
					if !ok {
						return nil, errors.Errorf("rules[%d].backendRefs[%d].backendSelector: expected object, got %T", i, j, rawSel)
					}
					if !nameExplicit {
						return nil, errors.Errorf("rules[%d].backendRefs[%d]: backendSelector is only valid with an explicit external backend 'name'", i, j)
					}
					sel, err := parseMatchLabelsSelector(selMap, fmt.Sprintf("rules[%d].backendRefs[%d].backendSelector", i, j))
					if err != nil {
						return nil, err
					}
					if len(sel.MatchLabels) == 0 {
						return nil, errors.Errorf("rules[%d].backendRefs[%d].backendSelector.matchLabels: must be non-empty", i, j)
					}
					br.BackendSelector = sel
				}
				if !nameExplicit {
					if !traitPortProvided {
						if err := checkImplicitBackend(app, fmt.Sprintf("rules[%d].backendRefs[%d]", i, j)); err != nil {
							return nil, err
						}
					}
					if portExplicit && br.Port != defaultPort {
						return nil, errors.Errorf(
							"rules[%d].backendRefs[%d]: cannot route implicit backend to port %d — component service exposes port %d; specify an explicit backend name or match the component port",
							i, j, br.Port, defaultPort)
					}
				}
				if br.Port == 0 {
					return nil, errors.Errorf(
						"rules[%d].backendRefs[%d]: cannot determine backend port — specify 'port' in the backendRef",
						i, j)
				}
				// The component's own service and its port, where the ref names none.
				if nameFilled {
					reportFill(&config.BuiltinDefaultLog, "httproute", fmt.Sprintf("rules[%d].backendRefs[%d].name", i, j))
				}
				if !portExplicit {
					reportFill(&config.BuiltinDefaultLog, "httproute", fmt.Sprintf("rules[%d].backendRefs[%d].port", i, j))
				}
				rule.BackendRefs = append(rule.BackendRefs, br)
			}
		} else {
			// Default: single backend pointing to the component's service
			if !traitPortProvided {
				if err := checkImplicitBackend(app, fmt.Sprintf("rules[%d]", i)); err != nil {
					return nil, err
				}
			}
			if defaultPort == 0 {
				return nil, errors.Errorf(
					"rules[%d]: cannot determine backend port for component %q — configure the component port or specify backendRefs[].port",
					i, app.Name)
			}
			rule.BackendRefs = []BackendRef{{Name: defaultServiceName, Port: defaultPort}}
			reportFill(&config.BuiltinDefaultLog, "httproute", fmt.Sprintf("rules[%d].backendRefs", i))
		}

		// Optional: filters
		filters, err := parseRuleFilters(ruleMap, i)
		if err != nil {
			return nil, err
		}
		rule.Filters = filters

		// Optional: timeouts
		timeouts, err := parseRuleTimeouts(ruleMap, i)
		if err != nil {
			return nil, err
		}
		rule.Timeouts = timeouts

		// The parser above reads what it knows; the whole rule is checked after it, so
		// its own messages stay.
		authored, err := checkRouteRule(ruleMap, path)
		if err != nil {
			return nil, err
		}
		// After the check, so a wrong type is named first.
		if t := rule.Timeouts; t != nil && t.Request == 0 && t.BackendRequest == 0 && !t.ZeroRequest && !t.ZeroBackendRequest {
			return nil, errors.Errorf("%s.timeouts: at least one of request or backendRequest must be set", path)
		}
		if err := carryRouteFields(&rule, authored, app.Namespace, path); err != nil {
			return nil, err
		}

		config.Rules = append(config.Rules, rule)
	}

	// Platform-reserved auto-NetworkPolicy inputs (taken from the class).
	sources, err := parseTrafficSources(props, app.Name, "httproute")
	if err != nil {
		return nil, err
	}
	config.sources = sources
	// Self is the component's own Service, not defaultServiceName: a trait-level serviceName may
	// name a Service the component does not own, and that backend is external (go-kure/launcher#399).
	selfServiceName := resolveServiceName(app)
	config.ownServiceName = selfServiceName
	config.ports = collectHTTPRoutePorts(config, selfServiceName)
	backendTargets, err := collectHTTPRouteBackendTargets(config, selfServiceName)
	if err != nil {
		return nil, err
	}
	config.backendTargets = backendTargets

	return config, nil
}

// parseRuleFilters parses `rules[i].filters[]`, returning nil when the
// key is absent. Each filter is a discriminated union on `type`; the
// matching nested object must be present and non-empty. ExtensionRef
// is not implemented and returns a structured error.
func parseRuleFilters(ruleMap map[string]any, ruleIdx int) ([]HTTPRouteFilter, error) {
	raw, ok := ruleMap["filters"].([]any)
	if !ok {
		return nil, nil
	}
	var out []HTTPRouteFilter
	for j, rawFilter := range raw {
		filterMap, ok := rawFilter.(map[string]any)
		if !ok || filterMap == nil {
			return nil, errors.Errorf("rules[%d].filters[%d]: expected object", ruleIdx, j)
		}
		filterType, _ := filterMap["type"].(string)
		if filterType == "" {
			return nil, errors.Errorf("rules[%d].filters[%d]: type is required", ruleIdx, j)
		}
		filter := HTTPRouteFilter{Type: filterType}
		scope := errors.Errorf("rules[%d].filters[%d] %q", ruleIdx, j, filterType).Error()
		switch filterType {
		case "RequestRedirect":
			cfg, err := parseRequestRedirect(filterMap, scope)
			if err != nil {
				return nil, err
			}
			filter.RequestRedirect = cfg
		case "RequestHeaderModifier":
			cfg, err := parseHeaderModifier(filterMap, "requestHeaderModifier", scope)
			if err != nil {
				return nil, err
			}
			filter.RequestHeaderModifier = cfg
		case "ResponseHeaderModifier":
			cfg, err := parseHeaderModifier(filterMap, "responseHeaderModifier", scope)
			if err != nil {
				return nil, err
			}
			filter.ResponseHeaderModifier = cfg
		case "URLRewrite":
			cfg, err := parseURLRewrite(filterMap, scope)
			if err != nil {
				return nil, err
			}
			filter.URLRewrite = cfg
		case "RequestMirror":
			cfg, err := parseRequestMirror(filterMap, scope)
			if err != nil {
				return nil, err
			}
			filter.RequestMirror = cfg
		case "CORS":
			cfg, err := parseCORS(filterMap, scope)
			if err != nil {
				return nil, err
			}
			filter.CORS = cfg
		case "ExternalAuth":
			cfg, err := parseExternalAuth(filterMap, scope)
			if err != nil {
				return nil, err
			}
			filter.ExternalAuth = cfg
		case "ExtensionRef":
			return nil, errors.Errorf("%s: filter type %q is not implemented", scope, filterType)
		default:
			return nil, errors.Errorf("%s: unknown filter type %q", scope, filterType)
		}
		out = append(out, filter)
	}
	return out, nil
}

// parseRequestRedirect parses the `requestRedirect` nested object.
// Gateway API marks all fields optional, but a filter with zero
// populated fields is a no-op — we reject it.
func parseRequestRedirect(filterMap map[string]any, scope string) (*HTTPRequestRedirect, error) {
	raw, ok := filterMap["requestRedirect"].(map[string]any)
	if !ok || raw == nil {
		return nil, errors.Errorf("%s: requestRedirect block is required", scope)
	}
	rr := &HTTPRequestRedirect{}
	if scheme, ok := raw["scheme"].(string); ok && scheme != "" {
		if scheme != "http" && scheme != "https" {
			return nil, errors.Errorf("%s: scheme %q must be \"http\" or \"https\"", scope, scheme)
		}
		rr.Scheme = scheme
	}
	// "" is unwritten: the filter then names no host.
	if host, ok := raw["hostname"].(string); ok && host != "" {
		if err := hostname.Check(host, false, false); err != nil {
			return nil, errors.Errorf("%s.requestRedirect.hostname: %w", scope, err)
		}
		rr.Hostname = host
	}
	if rawPort, ok := raw["port"]; ok {
		port, err := coerceInt32(rawPort)
		if err != nil {
			return nil, errors.Errorf("%s: port: %w", scope, err)
		}
		if port < 1 || port > 65535 {
			return nil, errors.Errorf("%s: port %d out of range [1,65535]", scope, port)
		}
		rr.Port = &port
	}
	if rawCode, ok := raw["statusCode"]; ok {
		code, err := coerceInt(rawCode)
		if err != nil {
			return nil, errors.Errorf("%s: statusCode: %w", scope, err)
		}
		if !isAllowedRedirectStatus(code) {
			return nil, errors.Errorf("%s: statusCode %d must be one of [301,302,303,307,308]", scope, code)
		}
		rr.StatusCode = &code
	}
	if rawPath, ok := raw["path"].(map[string]any); ok && rawPath != nil {
		pm, err := parsePathModifier(rawPath, scope)
		if err != nil {
			return nil, err
		}
		rr.Path = pm
	}
	if rr.Scheme == "" && rr.Hostname == "" && rr.Port == nil && rr.StatusCode == nil && rr.Path == nil {
		return nil, errors.Errorf("%s: at least one of scheme/hostname/port/statusCode/path must be set", scope)
	}
	return rr, nil
}

// parseURLRewrite parses the `urlRewrite` nested object. At least one
// of hostname or path must be set.
func parseURLRewrite(filterMap map[string]any, scope string) (*HTTPURLRewrite, error) {
	raw, ok := filterMap["urlRewrite"].(map[string]any)
	if !ok || raw == nil {
		return nil, errors.Errorf("%s: urlRewrite block is required", scope)
	}
	rw := &HTTPURLRewrite{}
	if host, ok := raw["hostname"].(string); ok && host != "" {
		if err := hostname.Check(host, false, false); err != nil {
			return nil, errors.Errorf("%s.urlRewrite.hostname: %w", scope, err)
		}
		rw.Hostname = host
	}
	if rawPath, ok := raw["path"].(map[string]any); ok && rawPath != nil {
		pm, err := parsePathModifier(rawPath, scope)
		if err != nil {
			return nil, err
		}
		rw.Path = pm
	}
	if rw.Hostname == "" && rw.Path == nil {
		return nil, errors.Errorf("%s: at least one of hostname or path must be set", scope)
	}
	return rw, nil
}

// parseRequestMirror parses the `requestMirror` nested object.
// backendRef.name and backendRef.port are required. Only one of
// percent or fraction may be set.
func parseRequestMirror(filterMap map[string]any, scope string) (*HTTPRequestMirror, error) {
	raw, ok := filterMap["requestMirror"].(map[string]any)
	if !ok || raw == nil {
		return nil, errors.Errorf("%s: requestMirror block is required", scope)
	}
	rawBR, ok := raw["backendRef"].(map[string]any)
	if !ok || rawBR == nil {
		return nil, errors.Errorf("%s: requestMirror.backendRef is required", scope)
	}
	name, _ := rawBR["name"].(string)
	if name == "" {
		return nil, errors.Errorf("%s: requestMirror.backendRef.name is required", scope)
	}
	portRaw, ok := rawBR["port"]
	if !ok {
		return nil, errors.Errorf("%s: requestMirror.backendRef.port is required", scope)
	}
	port, err := coerceInt32(portRaw)
	if err != nil {
		return nil, errors.Errorf("%s: requestMirror.backendRef.port: %w", scope, err)
	}
	if port < 1 || port > 65535 {
		return nil, errors.Errorf("%s: requestMirror.backendRef.port %d out of range [1,65535]", scope, port)
	}
	m := &HTTPRequestMirror{BackendRef: MirrorBackendRef{Name: name, Port: port}}

	hasPercent := false
	hasFraction := false
	if rawPct, ok := raw["percent"]; ok {
		hasPercent = true
		pct, err := coerceInt32(rawPct)
		if err != nil {
			return nil, errors.Errorf("%s: requestMirror.percent: %w", scope, err)
		}
		if pct < 0 || pct > 100 {
			return nil, errors.Errorf("%s: requestMirror.percent %d must be in [0,100]", scope, pct)
		}
		m.Percent = &pct
	}
	if rawFrac, ok := raw["fraction"].(map[string]any); ok && rawFrac != nil {
		hasFraction = true
		rawNum, ok := rawFrac["numerator"]
		if !ok {
			return nil, errors.Errorf("%s: requestMirror.fraction.numerator is required", scope)
		}
		num, err := coerceInt32(rawNum)
		if err != nil {
			return nil, errors.Errorf("%s: requestMirror.fraction.numerator: %w", scope, err)
		}
		if num < 0 {
			return nil, errors.Errorf("%s: requestMirror.fraction.numerator must be >= 0", scope)
		}
		frac := &HTTPFraction{Numerator: num}
		if rawDen, ok := rawFrac["denominator"]; ok {
			den, err := coerceInt32(rawDen)
			if err != nil {
				return nil, errors.Errorf("%s: requestMirror.fraction.denominator: %w", scope, err)
			}
			if den < 1 {
				return nil, errors.Errorf("%s: requestMirror.fraction.denominator must be >= 1", scope)
			}
			frac.Denominator = &den
		}
		m.Fraction = frac
	}
	if hasPercent && hasFraction {
		return nil, errors.Errorf("%s: only one of percent or fraction may be specified", scope)
	}
	return m, nil
}

// parseCORS parses the `cors` nested object. All fields are optional per
// Gateway API, but an empty cors block is rejected as a no-op.
func parseCORS(filterMap map[string]any, scope string) (*HTTPCORS, error) {
	raw, ok := filterMap["cors"].(map[string]any)
	if !ok || raw == nil {
		return nil, errors.Errorf("%s: cors block is required", scope)
	}
	c := &HTTPCORS{}
	if rawOrigins, ok := raw["allowOrigins"].([]any); ok {
		for i, v := range rawOrigins {
			s, ok := v.(string)
			if !ok || s == "" {
				return nil, errors.Errorf("%s: cors.allowOrigins[%d]: expected non-empty string", scope, i)
			}
			c.AllowOrigins = append(c.AllowOrigins, s)
		}
	}
	if rawCred, ok := raw["allowCredentials"].(bool); ok {
		c.AllowCredentials = &rawCred
	}
	if rawMethods, ok := raw["allowMethods"].([]any); ok {
		for i, v := range rawMethods {
			s, ok := v.(string)
			if !ok || s == "" {
				return nil, errors.Errorf("%s: cors.allowMethods[%d]: expected non-empty string", scope, i)
			}
			c.AllowMethods = append(c.AllowMethods, s)
		}
	}
	if rawHeaders, ok := raw["allowHeaders"].([]any); ok {
		for i, v := range rawHeaders {
			s, ok := v.(string)
			if !ok || s == "" {
				return nil, errors.Errorf("%s: cors.allowHeaders[%d]: expected non-empty string", scope, i)
			}
			c.AllowHeaders = append(c.AllowHeaders, s)
		}
	}
	if rawExpose, ok := raw["exposeHeaders"].([]any); ok {
		for i, v := range rawExpose {
			s, ok := v.(string)
			if !ok || s == "" {
				return nil, errors.Errorf("%s: cors.exposeHeaders[%d]: expected non-empty string", scope, i)
			}
			c.ExposeHeaders = append(c.ExposeHeaders, s)
		}
	}
	if rawAge, ok := raw["maxAge"]; ok {
		age, err := coerceInt32(rawAge)
		if err != nil {
			return nil, errors.Errorf("%s: cors.maxAge: %w", scope, err)
		}
		if age < 1 {
			return nil, errors.Errorf("%s: cors.maxAge must be >= 1", scope)
		}
		c.MaxAge = &age
	}
	if len(c.AllowOrigins) == 0 && c.AllowCredentials == nil && len(c.AllowMethods) == 0 &&
		len(c.AllowHeaders) == 0 && len(c.ExposeHeaders) == 0 && c.MaxAge == nil {
		return nil, errors.Errorf("%s: cors block must set at least one field", scope)
	}
	return c, nil
}

// parseExternalAuth parses the `externalAuth` nested object.
// protocol ("HTTP" or "GRPC") and backendRef are required.
func parseExternalAuth(filterMap map[string]any, scope string) (*HTTPExternalAuth, error) {
	raw, ok := filterMap["externalAuth"].(map[string]any)
	if !ok || raw == nil {
		return nil, errors.Errorf("%s: externalAuth block is required", scope)
	}
	protocol, _ := raw["protocol"].(string)
	if protocol != "HTTP" && protocol != "GRPC" {
		return nil, errors.Errorf("%s: externalAuth.protocol must be \"HTTP\" or \"GRPC\", got %q", scope, protocol)
	}
	rawBR, ok := raw["backendRef"].(map[string]any)
	if !ok || rawBR == nil {
		return nil, errors.Errorf("%s: externalAuth.backendRef is required", scope)
	}
	name, _ := rawBR["name"].(string)
	if name == "" {
		return nil, errors.Errorf("%s: externalAuth.backendRef.name is required", scope)
	}
	portRaw, ok := rawBR["port"]
	if !ok {
		return nil, errors.Errorf("%s: externalAuth.backendRef.port is required", scope)
	}
	port, err := coerceInt32(portRaw)
	if err != nil {
		return nil, errors.Errorf("%s: externalAuth.backendRef.port: %w", scope, err)
	}
	if port < 1 || port > 65535 {
		return nil, errors.Errorf("%s: externalAuth.backendRef.port %d out of range [1,65535]", scope, port)
	}
	ea := &HTTPExternalAuth{
		Protocol:   protocol,
		BackendRef: MirrorBackendRef{Name: name, Port: port},
	}
	// The `!= nil` guards: a typed-nil block is absent, as an untyped null is,
	// rather than emitted as `{}` (go-kure/launcher#465).
	if rawGRPC, ok := raw["grpc"].(map[string]any); ok && rawGRPC != nil {
		g := &HTTPGRPCAuth{}
		if rawHdrs, ok := rawGRPC["allowedHeaders"].([]any); ok {
			for i, v := range rawHdrs {
				s, ok := v.(string)
				if !ok || s == "" {
					return nil, errors.Errorf("%s: externalAuth.grpc.allowedHeaders[%d]: expected non-empty string", scope, i)
				}
				g.AllowedHeaders = append(g.AllowedHeaders, s)
			}
		}
		ea.GRPC = g
	}
	if rawHTTP, ok := raw["http"].(map[string]any); ok && rawHTTP != nil {
		h := &HTTPHTTPAuth{}
		if path, ok := rawHTTP["path"].(string); ok {
			h.Path = path
		}
		if rawHdrs, ok := rawHTTP["allowedHeaders"].([]any); ok {
			for i, v := range rawHdrs {
				s, ok := v.(string)
				if !ok || s == "" {
					return nil, errors.Errorf("%s: externalAuth.http.allowedHeaders[%d]: expected non-empty string", scope, i)
				}
				h.AllowedHeaders = append(h.AllowedHeaders, s)
			}
		}
		if rawResp, ok := rawHTTP["allowedResponseHeaders"].([]any); ok {
			for i, v := range rawResp {
				s, ok := v.(string)
				if !ok || s == "" {
					return nil, errors.Errorf("%s: externalAuth.http.allowedResponseHeaders[%d]: expected non-empty string", scope, i)
				}
				h.AllowedResponseHeaders = append(h.AllowedResponseHeaders, s)
			}
		}
		ea.HTTP = h
	}
	if rawFwd, ok := raw["forwardBody"].(map[string]any); ok && rawFwd != nil {
		fb := &HTTPForwardBody{}
		if rawSize, ok := rawFwd["maxSize"]; ok {
			size, err := oam.IntegerInRange(rawSize, 0, math.MaxInt32)
			if err != nil {
				return nil, errors.Errorf("%s: externalAuth.forwardBody.maxSize: %w", scope, err)
			}
			fb.MaxSize = int32(size) //nolint:gosec // bounded to 0..MaxInt32 above
		}
		ea.ForwardBody = fb
	}
	return ea, nil
}

// parsePathModifier parses the shared path-rewrite shape used by
// RequestRedirect.path and URLRewrite.path.
func parsePathModifier(raw map[string]any, scope string) (*HTTPPathModifier, error) {
	typ, _ := raw["type"].(string)
	if typ == "" {
		return nil, errors.Errorf("%s: path.type is required", scope)
	}
	pm := &HTTPPathModifier{Type: typ}
	switch typ {
	case "ReplaceFullPath":
		v, ok := raw["replaceFullPath"].(string)
		if !ok || v == "" {
			return nil, errors.Errorf("%s: path.replaceFullPath is required when type=ReplaceFullPath", scope)
		}
		pm.ReplaceFullPath = v
	case "ReplacePrefixMatch":
		v, ok := raw["replacePrefixMatch"].(string)
		if !ok || v == "" {
			return nil, errors.Errorf("%s: path.replacePrefixMatch is required when type=ReplacePrefixMatch", scope)
		}
		pm.ReplacePrefixMatch = v
	default:
		return nil, errors.Errorf("%s: path.type %q must be one of [ReplaceFullPath,ReplacePrefixMatch]", scope, typ)
	}
	return pm, nil
}

// parseHeaderModifier parses the shared shape used by both
// RequestHeaderModifier and ResponseHeaderModifier filters.
func parseHeaderModifier(filterMap map[string]any, key, scope string) (*HTTPHeaderModifier, error) {
	raw, ok := filterMap[key].(map[string]any)
	if !ok || raw == nil {
		return nil, errors.Errorf("%s: %s block is required", scope, key)
	}
	hm := &HTTPHeaderModifier{}
	if rawSet, ok := raw["set"].([]any); ok {
		kvs, err := parseHeaderKVList(rawSet, scope+".set")
		if err != nil {
			return nil, err
		}
		hm.Set = kvs
	}
	if rawAdd, ok := raw["add"].([]any); ok {
		kvs, err := parseHeaderKVList(rawAdd, scope+".add")
		if err != nil {
			return nil, err
		}
		hm.Add = kvs
	}
	if rawRemove, ok := raw["remove"].([]any); ok {
		for i, r := range rawRemove {
			s, ok := r.(string)
			if !ok {
				return nil, errors.Errorf("%s.remove[%d]: expected string", scope, i)
			}
			if s == "" {
				return nil, errors.Errorf("%s.remove[%d]: empty header name", scope, i)
			}
			hm.Remove = append(hm.Remove, s)
		}
	}
	if len(hm.Set) == 0 && len(hm.Add) == 0 && len(hm.Remove) == 0 {
		return nil, errors.Errorf("%s: at least one of set/add/remove must be populated", scope)
	}
	return hm, nil
}

// parseHeaderKVList parses a set[]/add[] list of {name, value} maps.
func parseHeaderKVList(raw []any, scope string) ([]HTTPHeaderKV, error) {
	var out []HTTPHeaderKV
	for i, entry := range raw {
		m, ok := entry.(map[string]any)
		if !ok || m == nil {
			return nil, errors.Errorf("%s[%d]: expected object", scope, i)
		}
		name, _ := m["name"].(string)
		if name == "" {
			return nil, errors.Errorf("%s[%d]: name is required", scope, i)
		}
		value, _ := m["value"].(string)
		out = append(out, HTTPHeaderKV{Name: name, Value: value})
	}
	return out, nil
}

// parseRuleTimeouts parses `rules[i].timeouts`, returning nil when the
// block is absent.
func parseRuleTimeouts(ruleMap map[string]any, ruleIdx int) (*HTTPRouteTimeouts, error) {
	raw, ok := ruleMap["timeouts"].(map[string]any)
	if !ok || raw == nil {
		return nil, nil
	}
	t := &HTTPRouteTimeouts{}
	if rawReq, ok := raw["request"].(string); ok && rawReq != "" {
		dur, err := time.ParseDuration(rawReq)
		if err != nil {
			return nil, errors.Errorf("rules[%d].timeouts.request: invalid duration %q: %w", ruleIdx, rawReq, err)
		}
		if dur < 0 {
			return nil, errors.Errorf("rules[%d].timeouts.request: duration %q must be non-negative", ruleIdx, rawReq)
		}
		t.Request = dur
		t.ZeroRequest = dur == 0
	}
	if rawBR, ok := raw["backendRequest"].(string); ok && rawBR != "" {
		dur, err := time.ParseDuration(rawBR)
		if err != nil {
			return nil, errors.Errorf("rules[%d].timeouts.backendRequest: invalid duration %q: %w", ruleIdx, rawBR, err)
		}
		if dur < 0 {
			return nil, errors.Errorf("rules[%d].timeouts.backendRequest: duration %q must be non-negative", ruleIdx, rawBR)
		}
		t.BackendRequest = dur
		t.ZeroBackendRequest = dur == 0
	}
	if t.Request > 0 && t.BackendRequest > 0 && t.BackendRequest > t.Request {
		return nil, errors.Errorf("rules[%d].timeouts: backendRequest (%s) must be <= request (%s)", ruleIdx, t.BackendRequest, t.Request)
	}
	return t, nil
}

// coerceInt32 reads a whole number of any Go integer kind, or an integral float,
// that fits int32. A fraction or an out-of-range value is an error: converting it
// would truncate 8080.5 to 8080 and wrap 2^32+80 to 80, both of which the callers'
// own range checks would then accept (go-kure/launcher#525).
func coerceInt32(v any) (int32, error) {
	n, err := oam.IntegerInRange(v, math.MinInt32, math.MaxInt32)
	return int32(n), err //nolint:gosec // bounded to int32 by IntegerInRange
}

// coerceInt is the untyped counterpart of coerceInt32.
func coerceInt(v any) (int, error) {
	n, err := oam.IntegerInRange(v, math.MinInt, math.MaxInt)
	return int(n), err
}

// isAllowedRedirectStatus matches the Gateway API enum for
// HTTPRequestRedirectFilter.statusCode.
func isAllowedRedirectStatus(code int) bool {
	switch code {
	case 301, 302, 303, 307, 308:
		return true
	}
	return false
}

// HTTPRouteConfig implements stack.ApplicationConfig for httproute traits.
type HTTPRouteConfig struct {
	// selectorLabels is oam.Trait.SelectorLabels, read at Apply.
	selectorLabels map[string]string
	Name           string // optional, overrides sub-app name for multi-httproute components
	// objectName is the HTTPRoute's name as Apply resolved it: Name, else the
	// naming hook's, else the default. "" on a config built directly
	// (routingObjectNameOr).
	objectName    string
	componentName string
	// component is the application the trait is on, whose rendered Services the
	// backends must reach; nil on a config built directly.
	component   *stack.Application
	ParentRefs  []ParentRef
	Hostnames   []string
	Rules       []HTTPRouteRule
	Annotations map[string]string

	// redirectTo is where a route that only redirects sends requests, as an
	// expose rule writes it; "" on every other route.
	redirectTo string

	// sources/ports are populated in parseProperties from the platform-reserved
	// networkPolicy.trafficSources rendering; they drive auto-NetworkPolicy synthesis.
	sources []netpol.TrafficSource
	ports   []intstr.IntOrString
	// backendTargets are external backendRef targets (refs naming a separate Service); they
	// drive ingress-synthesis retargeting onto the backend's pods (go-kure/launcher#227).
	backendTargets []netpol.BackendTarget
	// ownServiceName is the Service of the application the trait ran on, the one ports belongs to
	// (go-kure/launcher#1157).
	ownServiceName string

	// BuiltinDefaultLog holds the values parseProperties filled
	// (oam.BuiltinDefaultReporter).
	oam.BuiltinDefaultLog
}

// backendNames are the Service names the route sends to: every backendRef, and
// the backend of every RequestMirror and ExternalAuth filter.
func (c *HTTPRouteConfig) backendNames() []string {
	var names []string
	for _, rule := range c.Rules {
		for _, ref := range rule.BackendRefs {
			names = append(names, ref.Name)
		}
		for _, f := range rule.Filters {
			if f.RequestMirror != nil {
				names = append(names, f.RequestMirror.BackendRef.Name)
			}
			if f.ExternalAuth != nil {
				names = append(names, f.ExternalAuth.BackendRef.Name)
			}
		}
	}
	return names
}

// TrafficSources implements the cluster-level trafficSourceCollector contract.
func (c *HTTPRouteConfig) TrafficSources() []netpol.TrafficSource { return c.sources }

// BackendTargets implements the cluster-level backendRefTargetCollector contract: external
// backendRef targets whose ingress allow should land on the backend's pods, not this component's.
func (c *HTTPRouteConfig) BackendTargets() []netpol.BackendTarget { return c.backendTargets }

// ComponentName returns the OAM component this sub-app belongs to — always the OAM
// component name, not the K8s Service name — for resource provenance attribution.
func (c *HTTPRouteConfig) ComponentName() string { return c.componentName }

// TargetComponentName returns the OAM component label (not the K8s Service name), so the
// synthesized NetworkPolicy selects the component's pods via the configured component
// label key (default {<domain>/component: <name>}, domain from TransformContext.Domain).
func (c *HTTPRouteConfig) TargetComponentName() string { return c.ComponentName() }

// BackendPorts implements the cluster-level trafficSourceCollector contract.
func (c *HTTPRouteConfig) BackendPorts() []intstr.IntOrString { return c.ports }

// OwnServiceName implements the cluster-level ownServiceReporter contract: the Service BackendPorts
// addresses, which the synthesis attributes to that Service's owner.
func (c *HTTPRouteConfig) OwnServiceName() string { return c.ownServiceName }

// ParentRef represents a gateway parent reference.
type ParentRef struct {
	Name      string
	Namespace string
}

// HTTPRouteRule represents a single routing rule.
type HTTPRouteRule struct {
	// Name and Retry are written on the rule as they are.
	Name        *gatewayv1.SectionName
	Retry       *gatewayv1.HTTPRouteRetry
	Matches     []HTTPRouteMatch
	BackendRefs []BackendRef
	// Filters preserves OAM declaration order; Gateway API output stays stable.
	Filters []HTTPRouteFilter
	// Timeouts is nil when the rule has no timeout block.
	Timeouts *HTTPRouteTimeouts
}

// HTTPRouteFilter is the parsed form of one entry in `rules[].filters[]`.
// It is a discriminated union on Type.
type HTTPRouteFilter struct {
	Type                   string
	RequestRedirect        *HTTPRequestRedirect
	RequestHeaderModifier  *HTTPHeaderModifier
	ResponseHeaderModifier *HTTPHeaderModifier
	URLRewrite             *HTTPURLRewrite
	RequestMirror          *HTTPRequestMirror
	CORS                   *HTTPCORS
	ExternalAuth           *HTTPExternalAuth
}

// HTTPRequestRedirect is the parsed form of the RequestRedirect filter type.
type HTTPRequestRedirect struct {
	Scheme     string
	Hostname   string
	Port       *int32
	StatusCode *int
	Path       *HTTPPathModifier
}

// HTTPURLRewrite is the parsed form of the URLRewrite filter type.
type HTTPURLRewrite struct {
	Hostname string
	Path     *HTTPPathModifier
}

// HTTPPathModifier is the shared shape used by RequestRedirect and URLRewrite.
type HTTPPathModifier struct {
	Type               string // "ReplaceFullPath" or "ReplacePrefixMatch"
	ReplaceFullPath    string
	ReplacePrefixMatch string
}

// HTTPHeaderModifier is the parsed form of RequestHeaderModifier/ResponseHeaderModifier.
type HTTPHeaderModifier struct {
	Set    []HTTPHeaderKV
	Add    []HTTPHeaderKV
	Remove []string
}

// HTTPHeaderKV is a single {name, value} entry in a header-modifier list.
type HTTPHeaderKV struct {
	Name  string
	Value string
}

// HTTPRequestMirror is the parsed form of the RequestMirror filter type.
type HTTPRequestMirror struct {
	BackendRef MirrorBackendRef
	Percent    *int32
	Fraction   *HTTPFraction
}

// MirrorBackendRef is the backend reference for RequestMirror and ExternalAuth.
type MirrorBackendRef struct {
	Name string
	Port int32
}

// HTTPFraction is the fractional mirror weight.
type HTTPFraction struct {
	Numerator   int32
	Denominator *int32
}

// HTTPCORS is the parsed form of the CORS filter type.
type HTTPCORS struct {
	AllowOrigins     []string
	AllowCredentials *bool
	AllowMethods     []string
	AllowHeaders     []string
	ExposeHeaders    []string
	MaxAge           *int32
}

// HTTPExternalAuth is the parsed form of the ExternalAuth filter type.
type HTTPExternalAuth struct {
	Protocol    string // "HTTP" or "GRPC"
	BackendRef  MirrorBackendRef
	GRPC        *HTTPGRPCAuth
	HTTP        *HTTPHTTPAuth
	ForwardBody *HTTPForwardBody
}

// HTTPGRPCAuth is the optional grpc sub-object for ExternalAuth.
type HTTPGRPCAuth struct {
	AllowedHeaders []string
}

// HTTPHTTPAuth is the optional http sub-object for ExternalAuth.
type HTTPHTTPAuth struct {
	Path                   string
	AllowedHeaders         []string
	AllowedResponseHeaders []string
}

// HTTPForwardBody is the optional forwardBody sub-object for ExternalAuth.
type HTTPForwardBody struct {
	MaxSize int32
}

// HTTPRouteTimeouts is the parsed form of `rules[].timeouts`.
type HTTPRouteTimeouts struct {
	Request        time.Duration
	BackendRequest time.Duration
	// ZeroRequest and ZeroBackendRequest write a zero duration, which disables the
	// timeout; a zero duration without them writes none.
	ZeroRequest        bool
	ZeroBackendRequest bool
}

// HTTPRouteMatch represents match conditions for a rule.
type HTTPRouteMatch struct {
	Path        *PathMatch
	Headers     []HeaderMatch
	QueryParams []gatewayv1.HTTPQueryParamMatch
	Method      *gatewayv1.HTTPMethod
}

// PathMatch represents a path-based match condition.
type PathMatch struct {
	Type  string
	Value string
}

// HeaderMatch represents a header-based match condition.
type HeaderMatch struct {
	Type  string
	Name  string
	Value string
}

// BackendRef represents a backend service reference.
type BackendRef struct {
	Name string
	Port int32
	// BackendSelector is the authored pod selector (matchLabels only) for an external backend
	// Service — only valid when Name references a service other than the component's own. It drives
	// ingress-synthesis onto the backend's pods when the Service has no owning component.
	BackendSelector *metav1.LabelSelector
	// Weight is the backend's share of the rule's requests; nil leaves it to the API.
	Weight *int32
}

// gateway is the parent reference as the route writes it.
func (r ParentRef) gateway() gatewayv1.ParentReference {
	pr := gatewayv1.ParentReference{Name: gatewayv1.ObjectName(r.Name)}
	if r.Namespace != "" {
		ns := gatewayv1.Namespace(r.Namespace)
		pr.Namespace = &ns
	}
	return pr
}

// gateway is the match as the route writes it. The caller owns the result, so
// what the config holds by pointer is copied.
func (m HTTPRouteMatch) gateway() gatewayv1.HTTPRouteMatch {
	out := gatewayv1.HTTPRouteMatch{}
	if m.Path != nil {
		pathType := toGatewayPathType(m.Path.Type)
		value := m.Path.Value
		out.Path = &gatewayv1.HTTPPathMatch{Type: &pathType, Value: &value}
	}
	for _, header := range m.Headers {
		headerType := toGatewayHeaderType(header.Type)
		out.Headers = append(out.Headers, gatewayv1.HTTPHeaderMatch{
			Type:  &headerType,
			Name:  gatewayv1.HTTPHeaderName(header.Name),
			Value: header.Value,
		})
	}
	carried := (&gatewayv1.HTTPRouteMatch{QueryParams: m.QueryParams, Method: m.Method}).DeepCopy()
	out.QueryParams, out.Method = carried.QueryParams, carried.Method
	return out
}

// RouteClaims implements oam.RouteClaimer: the addresses the HTTPRoute takes.
func (c *HTTPRouteConfig) RouteClaims() []oam.RouteClaim {
	spec := gatewayv1.HTTPRouteSpec{}
	for _, ref := range c.ParentRefs {
		spec.ParentRefs = append(spec.ParentRefs, ref.gateway())
	}
	for _, h := range c.Hostnames {
		spec.Hostnames = append(spec.Hostnames, gatewayv1.Hostname(h))
	}
	for _, rule := range c.Rules {
		var out gatewayv1.HTTPRouteRule
		for _, match := range rule.Matches {
			out.Matches = append(out.Matches, match.gateway())
		}
		spec.Rules = append(spec.Rules, out)
	}
	namespace := ""
	if c.component != nil {
		namespace = c.component.Namespace
	}
	claims := routeclaim.HTTPRoute(c.componentName, namespace, spec)
	for i := range claims {
		claims[i].RedirectTo = c.redirectTo
	}
	return claims
}

// Generate creates a Gateway API HTTPRoute resource.
func (c *HTTPRouteConfig) Generate(app *stack.Application) ([]*client.Object, error) {
	check := reachCheck{trait: "httproute", object: "HTTPRoute", component: c.componentName, namespace: app.Namespace}
	if err := check.checkServiceReach(c.component, c.backendNames(),
		"the HTTPRoute names a backend with no namespace, so a Service of its own; move the Service to that namespace, or name another backend"); err != nil {
		return nil, err
	}
	route := kubernetes.CreateHTTPRoute(routingObjectNameOr(c.objectName, app), app.Namespace)
	route.Labels = componentLabels(c.selectorLabels, c.componentName)
	// A map per result: the config keeps c.Annotations, and the caller owns the route.
	route.Annotations = maps.Clone(c.Annotations)

	for _, ref := range c.ParentRefs {
		kubernetes.AddHTTPRouteParentRef(route, ref.gateway())
	}

	for _, h := range c.Hostnames {
		kubernetes.AddHTTPRouteHostname(route, gatewayv1.Hostname(h))
	}

	for _, rule := range c.Rules {
		// The caller owns the route, so what the config holds by pointer is copied.
		copied := (&gatewayv1.HTTPRouteRule{Name: rule.Name, Retry: rule.Retry}).DeepCopy()
		httpRule := gatewayv1.HTTPRouteRule{Name: copied.Name, Retry: copied.Retry}

		for _, match := range rule.Matches {
			kubernetes.AddHTTPRouteRuleMatch(&httpRule, match.gateway())
		}

		for _, br := range rule.BackendRefs {
			port := br.Port
			var weight *int32
			if br.Weight != nil {
				w := *br.Weight
				weight = &w
			}
			kubernetes.AddHTTPRouteRuleBackendRef(&httpRule, gatewayv1.HTTPBackendRef{
				BackendRef: gatewayv1.BackendRef{
					Weight: weight,
					BackendObjectReference: gatewayv1.BackendObjectReference{
						Name: gatewayv1.ObjectName(br.Name),
						Port: &port,
					},
				},
			})
		}

		for _, f := range rule.Filters {
			gwFilter := buildGatewayFilter(f)
			kubernetes.AddHTTPRouteRuleFilter(&httpRule, gwFilter)
		}
		if rule.Timeouts != nil {
			httpRule.Timeouts = buildGatewayTimeouts(rule.Timeouts)
		}

		kubernetes.AddHTTPRouteRule(route, httpRule)
	}

	obj := client.Object(route)
	return []*client.Object{&obj}, nil
}

func buildGatewayFilter(f HTTPRouteFilter) gatewayv1.HTTPRouteFilter {
	gwFilter := gatewayv1.HTTPRouteFilter{
		Type: toGatewayFilterType(f.Type),
	}
	switch f.Type {
	case "RequestRedirect":
		if f.RequestRedirect != nil {
			gwFilter.RequestRedirect = buildGatewayRequestRedirect(f.RequestRedirect)
		}
	case "RequestHeaderModifier":
		if f.RequestHeaderModifier != nil {
			gwFilter.RequestHeaderModifier = buildGatewayHeaderFilter(f.RequestHeaderModifier)
		}
	case "ResponseHeaderModifier":
		if f.ResponseHeaderModifier != nil {
			gwFilter.ResponseHeaderModifier = buildGatewayHeaderFilter(f.ResponseHeaderModifier)
		}
	case "URLRewrite":
		if f.URLRewrite != nil {
			gwFilter.URLRewrite = buildGatewayURLRewrite(f.URLRewrite)
		}
	case "RequestMirror":
		if f.RequestMirror != nil {
			gwFilter.RequestMirror = buildGatewayRequestMirror(f.RequestMirror)
		}
	case "CORS":
		if f.CORS != nil {
			gwFilter.CORS = buildGatewayCORS(f.CORS)
		}
	case "ExternalAuth":
		if f.ExternalAuth != nil {
			gwFilter.ExternalAuth = buildGatewayExternalAuth(f.ExternalAuth)
		}
	}
	return gwFilter
}

func toGatewayFilterType(s string) gatewayv1.HTTPRouteFilterType {
	switch s {
	case "RequestRedirect":
		return gatewayv1.HTTPRouteFilterRequestRedirect
	case "RequestHeaderModifier":
		return gatewayv1.HTTPRouteFilterRequestHeaderModifier
	case "ResponseHeaderModifier":
		return gatewayv1.HTTPRouteFilterResponseHeaderModifier
	case "URLRewrite":
		return gatewayv1.HTTPRouteFilterURLRewrite
	case "RequestMirror":
		return gatewayv1.HTTPRouteFilterRequestMirror
	case "CORS":
		return gatewayv1.HTTPRouteFilterCORS
	case "ExternalAuth":
		return gatewayv1.HTTPRouteFilterExternalAuth
	}
	return gatewayv1.HTTPRouteFilterType(s)
}

func buildGatewayRequestRedirect(rr *HTTPRequestRedirect) *gatewayv1.HTTPRequestRedirectFilter {
	gwRR := &gatewayv1.HTTPRequestRedirectFilter{}
	if rr.Scheme != "" {
		scheme := rr.Scheme
		gwRR.Scheme = &scheme
	}
	if rr.Hostname != "" {
		hostname := gatewayv1.PreciseHostname(rr.Hostname)
		gwRR.Hostname = &hostname
	}
	if rr.Port != nil {
		port := *rr.Port
		gwRR.Port = &port
	}
	if rr.StatusCode != nil {
		code := *rr.StatusCode
		gwRR.StatusCode = &code
	}
	if rr.Path != nil {
		gwRR.Path = buildGatewayPathModifier(rr.Path)
	}
	return gwRR
}

func buildGatewayURLRewrite(rw *HTTPURLRewrite) *gatewayv1.HTTPURLRewriteFilter {
	gwRW := &gatewayv1.HTTPURLRewriteFilter{}
	if rw.Hostname != "" {
		hostname := gatewayv1.PreciseHostname(rw.Hostname)
		gwRW.Hostname = &hostname
	}
	if rw.Path != nil {
		gwRW.Path = buildGatewayPathModifier(rw.Path)
	}
	return gwRW
}

func buildGatewayPathModifier(pm *HTTPPathModifier) *gatewayv1.HTTPPathModifier {
	gwPM := &gatewayv1.HTTPPathModifier{}
	switch pm.Type {
	case "ReplaceFullPath":
		gwPM.Type = gatewayv1.FullPathHTTPPathModifier
		v := pm.ReplaceFullPath
		gwPM.ReplaceFullPath = &v
	case "ReplacePrefixMatch":
		gwPM.Type = gatewayv1.PrefixMatchHTTPPathModifier
		v := pm.ReplacePrefixMatch
		gwPM.ReplacePrefixMatch = &v
	}
	return gwPM
}

func buildGatewayHeaderFilter(hm *HTTPHeaderModifier) *gatewayv1.HTTPHeaderFilter {
	gwHF := &gatewayv1.HTTPHeaderFilter{}
	for _, kv := range hm.Set {
		gwHF.Set = append(gwHF.Set, gatewayv1.HTTPHeader{
			Name:  gatewayv1.HTTPHeaderName(kv.Name),
			Value: kv.Value,
		})
	}
	for _, kv := range hm.Add {
		gwHF.Add = append(gwHF.Add, gatewayv1.HTTPHeader{
			Name:  gatewayv1.HTTPHeaderName(kv.Name),
			Value: kv.Value,
		})
	}
	if len(hm.Remove) > 0 {
		gwHF.Remove = append([]string(nil), hm.Remove...)
	}
	return gwHF
}

func buildGatewayTimeouts(t *HTTPRouteTimeouts) *gatewayv1.HTTPRouteTimeouts {
	gwT := &gatewayv1.HTTPRouteTimeouts{}
	if t.Request > 0 || t.ZeroRequest {
		gwDur := gatewayv1.Duration(t.Request.String())
		gwT.Request = &gwDur
	}
	if t.BackendRequest > 0 || t.ZeroBackendRequest {
		gwDur := gatewayv1.Duration(t.BackendRequest.String())
		gwT.BackendRequest = &gwDur
	}
	return gwT
}

func buildGatewayRequestMirror(m *HTTPRequestMirror) *gatewayv1.HTTPRequestMirrorFilter {
	port := m.BackendRef.Port
	gw := &gatewayv1.HTTPRequestMirrorFilter{
		BackendRef: gatewayv1.BackendObjectReference{
			Name: gatewayv1.ObjectName(m.BackendRef.Name),
			Port: &port,
		},
	}
	if m.Percent != nil {
		pct := *m.Percent
		gw.Percent = &pct
	}
	if m.Fraction != nil {
		f := &gatewayv1.Fraction{Numerator: m.Fraction.Numerator}
		if m.Fraction.Denominator != nil {
			den := *m.Fraction.Denominator
			f.Denominator = &den
		}
		gw.Fraction = f
	}
	return gw
}

func buildGatewayCORS(c *HTTPCORS) *gatewayv1.HTTPCORSFilter {
	gw := &gatewayv1.HTTPCORSFilter{}
	for _, o := range c.AllowOrigins {
		gw.AllowOrigins = append(gw.AllowOrigins, gatewayv1.CORSOrigin(o))
	}
	if c.AllowCredentials != nil {
		v := *c.AllowCredentials
		gw.AllowCredentials = &v
	}
	for _, m := range c.AllowMethods {
		gw.AllowMethods = append(gw.AllowMethods, gatewayv1.HTTPMethodWithWildcard(m))
	}
	for _, h := range c.AllowHeaders {
		gw.AllowHeaders = append(gw.AllowHeaders, gatewayv1.HTTPHeaderName(h))
	}
	for _, h := range c.ExposeHeaders {
		gw.ExposeHeaders = append(gw.ExposeHeaders, gatewayv1.HTTPHeaderName(h))
	}
	if c.MaxAge != nil {
		gw.MaxAge = *c.MaxAge
	}
	return gw
}

func buildGatewayExternalAuth(ea *HTTPExternalAuth) *gatewayv1.HTTPExternalAuthFilter {
	port := ea.BackendRef.Port
	gw := &gatewayv1.HTTPExternalAuthFilter{
		ExternalAuthProtocol: gatewayv1.HTTPRouteExternalAuthProtocol(ea.Protocol),
		BackendRef: gatewayv1.BackendObjectReference{
			Name: gatewayv1.ObjectName(ea.BackendRef.Name),
			Port: &port,
		},
	}
	if ea.GRPC != nil {
		gc := &gatewayv1.GRPCAuthConfig{}
		if len(ea.GRPC.AllowedHeaders) > 0 {
			gc.AllowedRequestHeaders = append([]string(nil), ea.GRPC.AllowedHeaders...)
		}
		gw.GRPCAuthConfig = gc
	}
	if ea.HTTP != nil {
		hc := &gatewayv1.HTTPAuthConfig{Path: ea.HTTP.Path}
		if len(ea.HTTP.AllowedHeaders) > 0 {
			hc.AllowedRequestHeaders = append([]string(nil), ea.HTTP.AllowedHeaders...)
		}
		if len(ea.HTTP.AllowedResponseHeaders) > 0 {
			hc.AllowedResponseHeaders = append([]string(nil), ea.HTTP.AllowedResponseHeaders...)
		}
		gw.HTTPAuthConfig = hc
	}
	if ea.ForwardBody != nil {
		gw.ForwardBody = &gatewayv1.ForwardBodyConfig{MaxSize: ea.ForwardBody.MaxSize}
	}
	return gw
}

// validPathMatchTypes and validHeaderMatchTypes are the match types the parser
// accepts: the words toGatewayPathType and toGatewayHeaderType know. Those two
// still read any other word as the default, for a config built directly; the
// parser refuses one before it gets there.
var (
	validPathMatchTypes   = map[string]bool{"PathPrefix": true, "Exact": true, "RegularExpression": true}
	validHeaderMatchTypes = map[string]bool{"Exact": true, "RegularExpression": true}
)

func toGatewayPathType(s string) gatewayv1.PathMatchType {
	switch s {
	case "Exact":
		return gatewayv1.PathMatchExact
	case "RegularExpression":
		return gatewayv1.PathMatchRegularExpression
	default:
		return gatewayv1.PathMatchPathPrefix
	}
}

func toGatewayHeaderType(s string) gatewayv1.HeaderMatchType {
	switch s {
	case "RegularExpression":
		return gatewayv1.HeaderMatchRegularExpression
	default:
		return gatewayv1.HeaderMatchExact
	}
}
