package traits

import (
	"strconv"
	"strings"
	"unicode"

	"github.com/go-kure/kure/pkg/stack"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/apimachinery/pkg/util/validation"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam"
)

// The VictoriaMetrics operator's API group and version, and the three kinds the
// monitoring trait writes (operator release v0.76.0). The objects are written
// unstructured: the operator's typed API module pulls the whole VictoriaMetrics
// tree into launcher's go.mod, and monitoring_crd_test.go holds every field the
// trait writes to the release's CRD instead (go-kure/launcher#1736).
const (
	vmAPIGroup   = "operator.victoriametrics.com"
	vmAPIVersion = "v1beta1"
)

var (
	vmServiceScrapeKind = schema.GroupKind{Group: vmAPIGroup, Kind: "VMServiceScrape"}
	vmPodScrapeKind     = schema.GroupKind{Group: vmAPIGroup, Kind: "VMPodScrape"}
	vmRuleKind          = schema.GroupKind{Group: vmAPIGroup, Kind: "VMRule"}
)

// MonitoringHandler handles OAM monitoring traits: the VictoriaMetrics scrape
// of a workload and, when rule groups are given, its VMRule
// (go-kure/launcher#1736). A component with a Service gets a VMServiceScrape
// that selects the Service by the component's selector labels; one without, a
// VMPodScrape that selects its pods by the same labels. VictoriaMetrics kinds
// only: launcher supports no native Prometheus backend.
//
// The trait raises no refusal of a policy class (it writes no image, resource,
// storage, capability, host namespace or secret), so its schema declares no
// boundedBy. The object kind policy still holds its objects. The scope of these
// kinds is the one the CRDs of launcher's shipped definitions pin (namespaced),
// so where those are loaded (shipped.Load) they pass a policy that does not allow
// cluster-scoped objects; with none loaded they are of unknown scope and are
// refused (go-kure/launcher#1744).
type MonitoringHandler struct{}

// CanHandle returns true for the monitoring trait type.
func (h *MonitoringHandler) CanHandle(traitType string) bool {
	return traitType == "monitoring"
}

// monitoringDerivedNames and monitoringDerivedValues are the derived marks of the trait's properties.
var monitoringDerivedNames = map[string]string{
	"scrapeName": "The component name. Shortened past 253 characters.",
	"ruleName":   "<component>-rules, only when rules lists a group. Shortened past 253 characters.",
}

var monitoringDerivedValues = map[string]string{
	"port": "On a component with a Service: the name of its first port, else, for a TCP port, the pod port behind it (a number or a container port name), else the Service's port number; an authored name must be that Service port's name. A Service with no port, or an ExternalName one even with ports, needs an authored number. Without a Service it is required: a number or a container port name.",
}

// PropertySchema declares the monitoring trait's user-facing properties, each
// named after the VictoriaMetrics field it fills. The selector is not a
// property: it is the component's selector labels.
func (h *MonitoringHandler) PropertySchema() map[string]oam.PropertySchema {
	stringMap := &oam.PropertySchema{Type: oam.PropertyTypeString, Description: "One value."}
	return oam.DeclareDerived(map[string]oam.PropertySchema{
		"port": {
			Types:       []oam.PropertyType{oam.PropertyTypeInteger, oam.PropertyTypeString},
			Description: "The port to scrape. A name is the Service's first port name on a component with a Service, else a container port's name; a number from 1 to 65535 is the pod's port. Default with a Service: its first port, by name, else the pod port behind it (UDP or SCTP: the Service port's number). Required without a Service; a Service with no port, or an ExternalName one, needs a number.",
		},
		"path": {
			Type:        oam.PropertyTypeString,
			Description: "VictoriaMetrics endpoint path (path): where the metrics are served, starting with a slash. Left out, nothing is written and VictoriaMetrics reads /metrics.",
		},
		"interval": {
			Type:        oam.PropertyTypeString,
			Description: "VictoriaMetrics endpoint interval (interval): how often the endpoint is scraped, a duration such as 30s or 1m. Left out, nothing is written.",
		},
		"rules": {
			Type:        oam.PropertyTypeArray,
			Description: "VMRule spec.groups: the rule groups to write. None, or an empty list, writes no VMRule.",
			Items: &oam.PropertySchema{
				Type:        oam.PropertyTypeObject,
				Description: "One rule group (VMRule group).",
				Properties: map[string]oam.PropertySchema{
					"name":     {Type: oam.PropertyTypeString, Required: true, Description: "Group name (name), unique among the groups."},
					"interval": {Type: oam.PropertyTypeString, Description: "How often the group is evaluated (interval), a duration such as 30s."},
					"rules": {
						Type: oam.PropertyTypeArray, Required: true,
						Description: "The group's rules (rules), at least one.",
						Items: &oam.PropertySchema{
							Type:        oam.PropertyTypeObject,
							Description: "One rule: an alert or a recording rule.",
							Exclusive:   []oam.ExclusiveGroup{{Keys: []string{"alert", "record"}, Required: true}},
							Properties: map[string]oam.PropertySchema{
								"alert":       {Type: oam.PropertyTypeString, Description: "Alert name (alert). Exactly one of alert and record."},
								"record":      {Type: oam.PropertyTypeString, Description: "Recorded series name (record). Exactly one of alert and record."},
								"expr":        {Type: oam.PropertyTypeString, Required: true, Description: "The MetricsQL expression (expr). Not parsed here: the operator refuses an invalid one."},
								"for":         {Type: oam.PropertyTypeString, Description: "How long the expression holds before the alert fires (for), a duration such as 5m."},
								"labels":      {Type: oam.PropertyTypeObject, AdditionalPropertiesSchema: stringMap, Description: "Labels added to the alert or the recorded series (labels)."},
								"annotations": {Type: oam.PropertyTypeObject, AdditionalPropertiesSchema: stringMap, Description: "Annotations of the alert (annotations)."},
							},
						},
					},
				},
			},
		},
		"scrapeName": {
			Type:        oam.PropertyTypeString,
			Description: "Name of the VMServiceScrape or VMPodScrape, used as written or refused; defaults to <component>.",
		},
		"ruleName": {
			Type:        oam.PropertyTypeString,
			Description: "Name of the VMRule, used as written or refused; defaults to <component>-rules. Refused when rules lists no group, since no VMRule is then written.",
		},
	}, monitoringDerivedNames, monitoringDerivedValues)
}

// Apply adds the sub-application that writes the scrape, and the VMRule when
// rule groups are given, to the bundle. An unknown property is refused by name;
// the engine-owned keys are not the trait's and pass.
func (h *MonitoringHandler) Apply(trait *oam.Trait, app *stack.Application, bundle *stack.Bundle) error {
	config, err := h.parseProperties(trait.Properties, app)
	if err != nil {
		return err
	}
	config.selectorLabels = trait.SelectorLabels(app.Name)
	if err := config.readService(app); err != nil {
		return err
	}
	// A scrape of the Service selects the Service objects of the component the
	// trait is on; a scrape of pods selects the pods of the part it means.
	config.match = trait.EntrySelectorLabels(app.Name)
	pods, err := trait.PartSelectorLabels(app.Name)
	switch {
	case !config.hasService:
		if err != nil {
			return err
		}
		config.match = pods
	case err != nil:
		// Where launcher cannot say which part a Service fronts, the
		// metrics allowance selects the component's pods.
		pods = config.selectorLabels
	}
	config.pods = pods

	def := oam.ShortenName(app.Name, oam.ShortenLimitSubdomain)
	if config.scrapeName, config.scrapeNameFilled, err = resolveObjectName(trait, oam.NameRoleMonitoringScrape, config.scrapeKind(),
		app.Namespace, "scrapeName", config.authoredScrapeName, def); err != nil {
		return err
	}
	if len(config.groups) > 0 {
		def := oam.ShortenNameWithSuffix(app.Name, "-rules", oam.ShortenLimitSubdomain)
		if config.ruleName, config.ruleNameFilled, err = resolveObjectName(trait, oam.NameRoleMonitoringRule, vmRuleKind,
			app.Namespace, "ruleName", config.authoredRuleName, def); err != nil {
			return err
		}
	}
	subAppName, err := resolveSubApplicationName(trait, oam.ShortenNameWithSuffix(app.Name, "-monitoring", oam.ShortenLimitSubdomain))
	if err != nil {
		return err
	}
	bundle.Applications = append(bundle.Applications, stack.NewApplication(subAppName, app.Namespace, config))
	return nil
}

func (h *MonitoringHandler) parseProperties(props map[string]any, app *stack.Application) (*MonitoringConfig, error) {
	for key := range props {
		switch key {
		case "port", "path", "interval", "rules", "scrapeName", "ruleName":
		default:
			if !oam.IsEngineTraitProperty(key) {
				return nil, errors.Errorf("monitoring: unknown property %q; the trait takes port, path, interval, rules, scrapeName and ruleName", key)
			}
		}
	}
	config := &MonitoringConfig{componentName: app.Name}
	var err error

	if v, ok := props["port"]; ok && !oam.IsNullValue(v) {
		if config.portName, config.portNumber, err = parseMonitoringPort(v); err != nil {
			return nil, err
		}
	}
	if config.path, err = optionalString(props, "path"); err != nil {
		return nil, err
	}
	if config.path != "" && !strings.HasPrefix(config.path, "/") {
		return nil, errors.Errorf("monitoring: path %q must start with a slash, such as /metrics", config.path)
	}
	if config.interval, err = optionalDuration(props, "interval", "interval"); err != nil {
		return nil, err
	}
	if config.groups, err = parseMonitoringGroups(props["rules"]); err != nil {
		return nil, err
	}
	for _, name := range []struct {
		key    string
		object string
		into   *string
	}{
		{"scrapeName", "the scrape object", &config.authoredScrapeName},
		{"ruleName", "the VMRule", &config.authoredRuleName},
	} {
		v, ok := props[name.key]
		if !ok || oam.IsNullValue(v) {
			continue
		}
		s, isString := v.(string)
		if !isString {
			return nil, errors.Errorf("monitoring: %s must be a string, got %v", name.key, v)
		}
		if err := checkAuthoredObjectName(name.key, name.object, s); err != nil {
			return nil, err
		}
		*name.into = s
	}
	// A name for an object the trait does not write would be dropped silently.
	if config.authoredRuleName != "" && len(config.groups) == 0 {
		return nil, errors.Errorf("monitoring: ruleName %q is set but rules lists no group, so no VMRule is written; add a group or remove ruleName", config.authoredRuleName)
	}
	return config, nil
}

// parseMonitoringPort reads `port`: a port name, or a number from 1 to 65535.
func parseMonitoringPort(v any) (name string, number int64, err error) {
	if s, ok := v.(string); ok {
		if errs := validation.IsDNS1123Label(s); len(errs) > 0 {
			return "", 0, errors.Errorf("monitoring: port %q is neither a port name nor a number: %s", s, strings.Join(errs, "; "))
		}
		return s, 0, nil
	}
	n, err := oam.IntegerInRange(v, 1, 65535)
	if err != nil {
		return "", 0, errors.Errorf("monitoring: port: %w", err)
	}
	return "", n, nil
}

// optionalString reads a string property the trait takes; absent or null is "".
// An empty string is refused: it is not a way to ask for the default.
func optionalString(props map[string]any, key string) (string, error) {
	v, ok := props[key]
	if !ok || oam.IsNullValue(v) {
		return "", nil
	}
	s, isString := v.(string)
	if !isString || s == "" {
		return "", errors.Errorf("monitoring: %s must be a non-empty string, got %v", key, v)
	}
	return s, nil
}

// optionalDuration reads a duration property: a non-empty string without
// whitespace, such as 30s. Its value is the operator's to read.
func optionalDuration(m map[string]any, key, where string) (string, error) {
	s, err := optionalString(m, key)
	if err != nil {
		return "", errors.Errorf("%s: %w", where, err)
	}
	if strings.IndexFunc(s, unicode.IsSpace) >= 0 {
		return "", errors.Errorf("monitoring: %s %q must be a duration without spaces, such as 30s", where, s)
	}
	return s, nil
}

// monitoringRule is one rule of a group, as the VMRule writes it.
type monitoringRule struct {
	alert, record, expr, forDuration string
	labels, annotations              map[string]any
}

// monitoringGroup is one rule group, as the VMRule writes it.
type monitoringGroup struct {
	name, interval string
	rules          []monitoringRule
}

// parseMonitoringGroups reads `rules`. None, null or an empty list is no group.
func parseMonitoringGroups(v any) ([]monitoringGroup, error) {
	if v == nil || oam.IsNullValue(v) {
		return nil, nil
	}
	list, ok := v.([]any)
	if !ok {
		return nil, errors.Errorf("monitoring: rules must be a list of rule groups, got %v", v)
	}
	var groups []monitoringGroup
	seen := map[string]bool{}
	for i, item := range list {
		where := "rules[" + strconv.Itoa(i) + "]"
		m, ok := item.(map[string]any)
		if !ok {
			return nil, errors.Errorf("monitoring: %s must be an object with name and rules, got %v", where, item)
		}
		if err := checkMonitoringKeys(where, m, "name", "interval", "rules"); err != nil {
			return nil, err
		}
		var g monitoringGroup
		var err error
		if g.name, err = optionalString(m, "name"); err != nil || g.name == "" {
			return nil, errors.Errorf("monitoring: %s.name is required and must be a non-empty string", where)
		}
		if seen[g.name] {
			return nil, errors.Errorf("monitoring: group name %q is used twice in rules; a VMRule's groups are named apart", g.name)
		}
		seen[g.name] = true
		if g.interval, err = optionalDuration(m, "interval", where+".interval"); err != nil {
			return nil, err
		}
		rules, ok := m["rules"].([]any)
		if !ok || len(rules) == 0 {
			return nil, errors.Errorf("monitoring: %s.rules is required and must list at least one rule", where)
		}
		for j, r := range rules {
			rule, err := parseMonitoringRule(where+".rules["+strconv.Itoa(j)+"]", r)
			if err != nil {
				return nil, err
			}
			g.rules = append(g.rules, rule)
		}
		groups = append(groups, g)
	}
	return groups, nil
}

func parseMonitoringRule(where string, v any) (monitoringRule, error) {
	var rule monitoringRule
	m, ok := v.(map[string]any)
	if !ok {
		return rule, errors.Errorf("monitoring: %s must be an object with alert or record, and expr, got %v", where, v)
	}
	if err := checkMonitoringKeys(where, m, "alert", "record", "expr", "for", "labels", "annotations"); err != nil {
		return rule, err
	}
	var err error
	if rule.alert, err = optionalString(m, "alert"); err != nil {
		return rule, err
	}
	if rule.record, err = optionalString(m, "record"); err != nil {
		return rule, err
	}
	if (rule.alert == "") == (rule.record == "") {
		return rule, errors.Errorf("monitoring: %s needs exactly one of alert or record", where)
	}
	if rule.expr, err = optionalString(m, "expr"); err != nil || rule.expr == "" {
		return rule, errors.Errorf("monitoring: %s.expr is required and must be a non-empty string", where)
	}
	if rule.forDuration, err = optionalDuration(m, "for", where+".for"); err != nil {
		return rule, err
	}
	if rule.labels, err = parseStringMap(where+".labels", m["labels"]); err != nil {
		return rule, err
	}
	if rule.annotations, err = parseStringMap(where+".annotations", m["annotations"]); err != nil {
		return rule, err
	}
	return rule, nil
}

// checkMonitoringKeys refuses a key of an object that is not one the trait
// takes there.
func checkMonitoringKeys(where string, m map[string]any, allowed ...string) error {
	for key := range m {
		known := false
		for _, a := range allowed {
			known = known || key == a
		}
		if !known {
			return errors.Errorf("monitoring: %s: unknown property %q; it takes %s", where, key, wordList(allowed))
		}
	}
	return nil
}

// parseStringMap reads a map of string values; absent or null is none.
func parseStringMap(where string, v any) (map[string]any, error) {
	if v == nil || oam.IsNullValue(v) {
		return nil, nil
	}
	m, ok := v.(map[string]any)
	if !ok {
		return nil, errors.Errorf("monitoring: %s must be a map of strings, got %v", where, v)
	}
	out := make(map[string]any, len(m))
	for k, val := range m {
		s, ok := val.(string)
		if !ok {
			return nil, errors.Errorf("monitoring: %s[%q] must be a string, got %v", where, k, val)
		}
		out[k] = s
	}
	return out, nil
}

// MonitoringConfig implements stack.ApplicationConfig for monitoring traits.
type MonitoringConfig struct {
	// selectorLabels is oam.Trait.SelectorLabels, read at Apply.
	selectorLabels map[string]string
	// match is what the scrape selects, Service objects or pods, and pods the
	// labels of the pods behind it, for the metrics allowance.
	match         map[string]string
	pods          map[string]string
	componentName string

	portName   string
	portNumber int64
	path       string
	interval   string
	groups     []monitoringGroup

	authoredScrapeName, authoredRuleName string
	scrapeName, ruleName                 string
	scrapeNameFilled, ruleNameFilled     bool

	// hasService says the component generates a Service (servicePortNamer knows
	// its port names), read from the component's config by readService; the
	// Service's port name and number are what `port` defaults to. For an
	// unnamed port the scrape names servicePodPort, the pod port behind it
	// (resolvePodPort).
	hasService       bool
	servicePortName  string
	servicePortValue int32
	servicePodPort   any
	// namedPodPort is the pod port behind servicePortName (resolveNamedPodPort),
	// which is what a scrape by that name reaches.
	namedPodPort any
}

// resolvePodPort returns the pod port the Service port servicePort forwards to,
// as a scrape's targetPort takes it: an int64 or a container port name. The
// config's routing target answers for TCP ports only; without one, or for a
// UDP or SCTP port, it is servicePort itself.
func resolvePodPort(app *stack.Application, servicePort int32) any {
	if rt, ok := app.Config.(serviceRoutingTargeter); ok {
		_, targets := rt.ServiceRoutingTarget([]intstr.IntOrString{intstr.FromInt32(servicePort)})
		if len(targets) == 1 {
			if targets[0].Type == intstr.String {
				return targets[0].StrVal
			}
			return int64(targets[0].IntVal)
		}
	}
	return int64(servicePort)
}

// resolveNamedPodPort returns the pod port behind the Service port called name,
// or nil where the routing target has no TCP port of that name. A config that is
// no routing target answers byNumber, the pod port behind the port's number.
func resolveNamedPodPort(app *stack.Application, name string, byNumber any) any {
	rt, ok := app.Config.(serviceRoutingTargeter)
	if !ok || name == "" {
		return byNumber
	}
	sel, targets := rt.ServiceRoutingTarget([]intstr.IntOrString{intstr.FromString(name)})
	switch {
	case sel == nil:
		return byNumber
	case len(targets) != 1:
		return nil
	case targets[0].Type == intstr.String:
		return targets[0].StrVal
	}
	return int64(targets[0].IntVal)
}

// readService reads from the component's config whether it has a Service and,
// if so, the port the Service exposes. A component with a Service that has no
// port is refused; one without a Service has `port` required.
func (c *MonitoringConfig) readService(app *stack.Application) error {
	if pn, ok := app.Config.(servicePortNamer); ok {
		if name, known := pn.ServicePortName(); known {
			c.hasService = true
			c.servicePortName = name
			c.servicePortValue = resolveDefaultPort(app)
			c.servicePodPort = resolvePodPort(app, c.servicePortValue)
			c.namedPodPort = resolveNamedPodPort(app, name, c.servicePodPort)
		}
	}
	switch {
	case c.hasService && c.portName != "" && c.portName != c.servicePortName:
		// The trait scrapes the Service's first port, as a routing trait's implicit
		// backend does (checkImplicitPortName): a name the Service does not give it
		// would match no port and scrape nothing.
		return errors.Errorf("monitoring: port %q is not the name of the Service port of component %q (%q); the trait scrapes the Service's first port, so write that name or leave port out", c.portName, c.componentName, c.servicePortName)
	case c.hasService && c.servicePortValue == 0 && c.portName == "" && c.portNumber == 0:
		return errors.Errorf("monitoring: component %q has a Service with no port, so there is no port to scrape; set port", c.componentName)
	case !c.hasService && c.portName == "" && c.portNumber == 0:
		return errors.Errorf("monitoring: component %q has no Service, so its pods are scraped and port is required: a worker declares no port of its own", c.componentName)
	}
	return nil
}

func (c *MonitoringConfig) scrapeKind() schema.GroupKind {
	if c.hasService {
		return vmServiceScrapeKind
	}
	return vmPodScrapeKind
}

// ComponentName returns the OAM component this sub-app belongs to, for resource
// provenance attribution.
func (c *MonitoringConfig) ComponentName() string { return c.componentName }

// MetricsScrape says what the scrape reaches, for the transform's
// <component>-allow-metrics policy: the component, the labels of the pods of the
// component the trait is on and the pod port, which is what a NetworkPolicy
// matches. The port is 0 where launcher cannot tell it. The last result says the
// scrape goes through the component's Service (a VMServiceScrape).
func (c *MonitoringConfig) MetricsScrape() (string, map[string]string, intstr.IntOrString, bool) {
	pods := componentLabels(c.pods, c.componentName)
	var port any
	switch {
	case c.hasService && c.portNumber != 0:
		port = c.portNumber
	case c.hasService && c.servicePortName != "":
		port = c.namedPodPort
	case c.hasService:
		port = c.servicePodPort
	case c.portName != "":
		port = c.portName
	default:
		port = c.portNumber
	}
	if name, ok := port.(string); ok {
		return c.componentName, pods, intstr.FromString(name), c.hasService
	}
	number, _ := port.(int64)
	return c.componentName, pods, intstr.FromInt32(int32(number)), c.hasService //nolint:gosec // a port: 0..65535
}

// BuiltinDefaults implements oam.BuiltinDefaultReporter: each object name that
// is launcher's default.
func (c *MonitoringConfig) BuiltinDefaults() []oam.BuiltinDefault {
	out := filled(nil, c.scrapeNameFilled, "monitoring", "scrapeName")
	return filled(out, c.ruleNameFilled, "monitoring", "ruleName")
}

// Generate writes the scrape, and the VMRule when rule groups were given.
func (c *MonitoringConfig) Generate(app *stack.Application) ([]*client.Object, error) {
	objs := []*client.Object{c.scrape(app)}
	if len(c.groups) > 0 {
		objs = append(objs, c.vmRule(app))
	}
	return objs, nil
}

func (c *MonitoringConfig) newObject(app *stack.Application, kind schema.GroupKind, name string, spec map[string]any) *client.Object {
	u := &unstructured.Unstructured{Object: map[string]any{"spec": spec}}
	u.SetAPIVersion(vmAPIGroup + "/" + vmAPIVersion)
	u.SetKind(kind.Kind)
	u.SetName(name)
	u.SetNamespace(app.Namespace)
	u.SetLabels(componentLabels(c.selectorLabels, c.componentName))
	obj := client.Object(u)
	return &obj
}

// selector is what the scrape selects: the Service or the pods that carry the
// part's selector labels.
func (c *MonitoringConfig) selector() map[string]any {
	match := map[string]any{}
	for key, value := range componentLabels(c.match, c.componentName) {
		match[key] = value
	}
	return map[string]any{"matchLabels": match}
}

// endpoint is one endpoint of the scrape, with the fields of the properties
// the author wrote; a path and an interval left out are left out.
func (c *MonitoringConfig) endpoint() map[string]any {
	ep := map[string]any{}
	switch {
	case c.hasService && c.portName != "":
		ep["port"] = c.portName
	case c.hasService && c.portNumber != 0:
		ep["targetPort"] = c.portNumber
	case c.hasService && c.servicePortName != "":
		ep["port"] = c.servicePortName
	case c.hasService:
		ep["targetPort"] = c.servicePodPort
	case c.portName != "":
		ep["port"] = c.portName
	default:
		ep["portNumber"] = c.portNumber
	}
	if c.path != "" {
		ep["path"] = c.path
	}
	if c.interval != "" {
		ep["interval"] = c.interval
	}
	return ep
}

func (c *MonitoringConfig) scrape(app *stack.Application) *client.Object {
	if c.hasService {
		return c.newObject(app, vmServiceScrapeKind, c.scrapeName, map[string]any{
			"selector":  c.selector(),
			"endpoints": []any{c.endpoint()},
		})
	}
	return c.newObject(app, vmPodScrapeKind, c.scrapeName, map[string]any{
		"selector":            c.selector(),
		"podMetricsEndpoints": []any{c.endpoint()},
	})
}

func (c *MonitoringConfig) vmRule(app *stack.Application) *client.Object {
	groups := make([]any, 0, len(c.groups))
	for _, g := range c.groups {
		rules := make([]any, 0, len(g.rules))
		for _, r := range g.rules {
			rule := map[string]any{"expr": r.expr}
			setIf(rule, "alert", r.alert)
			setIf(rule, "record", r.record)
			setIf(rule, "for", r.forDuration)
			if len(r.labels) > 0 {
				rule["labels"] = r.labels
			}
			if len(r.annotations) > 0 {
				rule["annotations"] = r.annotations
			}
			rules = append(rules, rule)
		}
		group := map[string]any{"name": g.name, "rules": rules}
		setIf(group, "interval", g.interval)
		groups = append(groups, group)
	}
	return c.newObject(app, vmRuleKind, c.ruleName, map[string]any{"groups": groups})
}

// setIf sets key to value when value is not empty.
func setIf(m map[string]any, key, value string) {
	if value != "" {
		m[key] = value
	}
}
