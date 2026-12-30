package traits

import (
	"fmt"
	"maps"
	"math"
	"net/netip"
	"reflect"
	"slices"
	"strings"

	"github.com/go-kure/kure/pkg/kubernetes"
	"github.com/go-kure/kure/pkg/stack"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/apimachinery/pkg/util/validation/field"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam"
)

// NetworkPolicyHandler handles OAM networkpolicy traits.
type NetworkPolicyHandler struct{}

// CanHandle returns true for networkpolicy trait type.
func (h *NetworkPolicyHandler) CanHandle(traitType string) bool {
	return traitType == "networkpolicy"
}

// networkPolicyDerivedNames holds the derived marks of the trait's properties.
var networkPolicyDerivedNames = map[string]string{
	"name": "<component>-allow. Shortened past 253 characters.",
}

// PropertySchema declares the networkpolicy trait's user-facing properties.
func (h *NetworkPolicyHandler) PropertySchema() map[string]oam.PropertySchema {
	labelSelector := oam.PropertySchema{
		Type:        oam.PropertyTypeObject,
		Description: "Label selector matching the pods or namespaces this peer applies to.",
		Properties: map[string]oam.PropertySchema{
			"matchLabels": {Type: oam.PropertyTypeObject, AdditionalProperties: true, Description: "Label key/value pairs a pod or namespace must carry to match."},
		},
	}
	peer := oam.PropertySchema{
		Type:        oam.PropertyTypeObject,
		Description: "A network peer selected by pod/namespace label selectors, an IP block or a component of the application.",
		Properties: map[string]oam.PropertySchema{
			"component":         {Type: oam.PropertyTypeString, ComponentRef: true, Description: "A component of the application, by name (in a package, by its id in spec.components); in a model, an id of the model's spec.components, meaning that part alone. launcher writes the selectors of its pods. It stands alone in a peer."},
			"podSelector":       labelSelector,
			"namespaceSelector": labelSelector,
			"ipBlock": {
				Type:        oam.PropertyTypeObject,
				Description: "An IP block (CIDR with optional exceptions) this rule applies to.",
				Properties: map[string]oam.PropertySchema{
					"cidr":   {Type: oam.PropertyTypeString, Required: true, Description: "CIDR range the rule applies to."},
					"except": {Type: oam.PropertyTypeArray, Description: "CIDR ranges to exclude from the block.", Items: &oam.PropertySchema{Type: oam.PropertyTypeString, Description: "A CIDR range excluded from the block."}},
				},
			},
		},
	}
	// port is an integer/string union: it accepts a port number or a named-port
	// string (intstr.IntOrString), published as Types (go-kure/launcher#383) like
	// the rolling-update knobs in builtin/components. npPortNumber takes any
	// numeric kind but refuses a fractional one, so integer (which admits an
	// integral float) is the numeric member that narrows nothing it accepts.
	// Declaring `port` explicitly here
	// (rather than relying on AdditionalProperties, as before go-kure/launcher#440
	// round 3, the port-schema-closure fix) lets AdditionalProperties default to
	// false, so the schema layer
	// itself now rejects a stray key like `protcol` instead of silently admitting
	// it only for parser-layer validNPPortKeys (below) to catch -- closing the
	// same kind of gap go-kure/launcher#408 closed for authored properties
	// generally, under the "one-off exception" design-gvk.md:264-271 already
	// applies to this trait's other closed key sets.
	port := oam.PropertySchema{
		Type:        oam.PropertyTypeObject,
		Description: "A port (number or named port) with its protocol.",
		Properties: map[string]oam.PropertySchema{
			"port":     {Types: []oam.PropertyType{oam.PropertyTypeInteger, oam.PropertyTypeString}, Description: "A port number (1-65535) or a named port string."},
			"protocol": {Type: oam.PropertyTypeString, Default: "TCP", Enum: []any{"TCP", "UDP", "SCTP"}, Description: "IP protocol for the port (TCP, UDP, or SCTP)."},
		},
	}
	// peerList is a helper: the direction key and the surrounding descriptions differ
	// between ingress and egress, so each accurate description is passed in.
	peerList := func(dir, listDesc, ruleDesc, peersDesc, portsDesc string) oam.PropertySchema {
		return oam.PropertySchema{
			Type:        oam.PropertyTypeArray,
			Description: listDesc,
			Items: &oam.PropertySchema{
				Type:        oam.PropertyTypeObject,
				Description: ruleDesc,
				Properties: map[string]oam.PropertySchema{
					dir:     {Type: oam.PropertyTypeArray, Description: peersDesc, Items: &peer},
					"ports": {Type: oam.PropertyTypeArray, Description: portsDesc, Items: &port},
				},
			},
		}
	}
	return oam.DeclareDerived(map[string]oam.PropertySchema{
		"ingress": peerList("from",
			"Ingress rules allowing inbound traffic to the workload.",
			"A single ingress rule pairing allowed peers with ports.",
			"Peers allowed to connect to the workload.",
			"Ports on the workload the peers may connect to."),
		"egress": peerList("to",
			"Egress rules allowing outbound traffic from the workload.",
			"A single egress rule pairing allowed peers with ports.",
			"Peers the workload is allowed to connect to.",
			"Destination ports the workload may connect to."),
		"name": {Type: oam.PropertyTypeString, Description: "Name of the NetworkPolicy, used as written or refused; defaults to <component>-allow."},
	}, networkPolicyDerivedNames, nil)
}

// Apply creates a NetworkPolicy resource appended to the bundle.
func (h *NetworkPolicyHandler) Apply(trait *oam.Trait, app *stack.Application, bundle *stack.Bundle) error {
	config, err := h.parseProperties(trait.Properties, app)
	if err != nil {
		return err
	}
	config.selectorLabels = trait.SelectorLabels(app.Name)
	// A trait a model wrote selects its own part, not the whole component.
	if config.partLabels, err = trait.ModelPartSelectorLabels(); err != nil {
		return err
	}
	// One that selects the whole component refuses a component it would select
	// no pod of (go-kure/launcher#2276).
	if config.partLabels == nil {
		if err := trait.CheckPolicyPods(); err != nil {
			return err
		}
	}
	config.component = app
	if err := config.resolveComponentPeers(trait); err != nil {
		return err
	}
	// The policy's name: the authored one parseProperties stored, else the
	// consumer hook's, else the default (go-kure/launcher#787).
	config.Name, config.nameFilled, err = resolveObjectName(trait, oam.NameRoleNetworkPolicy,
		schema.GroupKind{Group: networkingv1.GroupName, Kind: "NetworkPolicy"},
		app.Namespace, "name", config.Name, config.defaultName())
	if err != nil {
		return err
	}
	subAppName, err := resolveSubApplicationName(trait, app.Name+"-networkpolicy")
	if err != nil {
		return err
	}

	npApp := stack.NewApplication(
		subAppName,
		app.Namespace,
		config,
	)
	bundle.Applications = append(bundle.Applications, npApp)
	return nil
}

func (h *NetworkPolicyHandler) parseProperties(props map[string]any, app *stack.Application) (*NetworkPolicyConfig, error) {
	config := &NetworkPolicyConfig{
		componentName: app.Name,
	}

	// An authored name is used as written or refused (go-kure/launcher#787). A
	// present string is checked, the empty one included; left out or null, the
	// policy keeps its default name.
	if name, ok := props["name"].(string); ok {
		if err := checkAuthoredObjectName("name", "the NetworkPolicy", name); err != nil {
			return nil, err
		}
		config.Name = name
	}

	rawIngress, hasIngress := props["ingress"]
	rawEgress, hasEgress := props["egress"]

	// A null reads as absence before the guard below, not after it. Both keys are
	// optional individually and required jointly, so this is the one guard in the
	// file a null can satisfy while contributing nothing: a TYPED nil satisfies the
	// `.([]any)` assertion with ok=true and a nil slice, whose range body never
	// runs, so `ingress:` with no value used to produce an empty NetworkPolicy that
	// selects the component's pods and permits nothing -- a default-deny, silently,
	// from a document that asked for no such thing. An UNTYPED nil failed the same
	// assertion and reported "'ingress' must be an array", which is the wrong
	// diagnostic for a key that is absent rather than mistyped. Clearing the flags
	// makes both shapes absent, so the joint requirement is what actually reports
	// (go-kure/launcher#430, predicate in go-kure/launcher#465).
	if hasIngress && oam.IsNullValue(rawIngress) {
		hasIngress = false
	}
	if hasEgress && oam.IsNullValue(rawEgress) {
		hasEgress = false
	}

	if !hasIngress && !hasEgress {
		return nil, errors.New("at least one of 'ingress' or 'egress' must be specified")
	}

	// Presence, not rule count, decides policyTypes in Generate: an authored
	// `ingress: []` is "isolate ingress and permit nothing", and the only record
	// of it once the loop below runs zero times is this flag (go-kure/launcher#467).
	// A null was cleared to absence above, so it never sets one.
	config.ingressSet = hasIngress
	config.egressSet = hasEgress

	if hasIngress {
		ingressRules, ok := rawIngress.([]any)
		if !ok {
			return nil, errors.New("'ingress' must be an array")
		}
		for i, rawRule := range ingressRules {
			rule, err := parseNPIngressRule(rawRule, i)
			if err != nil {
				return nil, err
			}
			config.Ingress = append(config.Ingress, rule)
		}
	}

	if hasEgress {
		egressRules, ok := rawEgress.([]any)
		if !ok {
			return nil, errors.New("'egress' must be an array")
		}
		for i, rawRule := range egressRules {
			rule, err := parseNPEgressRule(rawRule, i)
			if err != nil {
				return nil, err
			}
			config.Egress = append(config.Egress, rule)
		}
	}

	return config, nil
}

// validNPIngressRuleKeys and validNPEgressRuleKeys are the two rule key sets
// PropertySchema declares. They are separate maps rather than one shared set
// because `from` and `to` are direction-specific: an ingress rule carrying `to` is
// a document that meant something else, and accepting it silently would leave the
// rule with no source constraint at all.
var validNPIngressRuleKeys = map[string]bool{
	"from":  true,
	"ports": true,
}

var validNPEgressRuleKeys = map[string]bool{
	"to":    true,
	"ports": true,
}

func parseNPIngressRule(raw any, index int) (npIngressRule, error) {
	// parseNPPeer's envelope guard, one level up and for a sharper reason. A TYPED
	// nil satisfies the assertion below with a nil map, which has no keys: the
	// `from` and `ports` reads both miss and the rule is accepted with neither —
	// and networking.k8s.io/v1 defines a rule with an empty `from` as matching ALL
	// sources and an empty `ports` as matching ALL ports (k8s.io/api
	// networking/v1/types.go:112-130), so a null element widened the policy to
	// allow-all. An UNTYPED nil failed the same assertion and was rejected, so the
	// two shapes disagreed here exactly as they did at the peer, but in the
	// fail-OPEN direction. A rule sits in a list, so absence has no meaning for it
	// and an authored `- {}` already expresses the empty rule
	// (go-kure/launcher#430).
	if oam.IsNullValue(raw) {
		return npIngressRule{}, errors.Errorf("ingress[%d]: expected object", index)
	}
	ruleMap, ok := raw.(map[string]any)
	if !ok {
		return npIngressRule{}, errors.Errorf("ingress[%d]: expected object", index)
	}

	var rule npIngressRule
	path := fmt.Sprintf("ingress[%d]", index)

	// The rule's own key set, closed for the same reason as the peer's and with a
	// sharper consequence: `from` is the rule's only source constraint, so a
	// misspelt one used to be dropped in silence and leave a rule that matches ALL
	// sources. Sorted for a deterministic diagnostic.
	for _, k := range slices.Sorted(maps.Keys(ruleMap)) {
		if !validNPIngressRuleKeys[k] {
			return npIngressRule{}, errors.Errorf("%s: unsupported key %q", path, k)
		}
	}

	rawFrom, _, err := nonNullArray(ruleMap, "from", path)
	if err != nil {
		return npIngressRule{}, err
	}
	for j, rawPeer := range rawFrom {
		peer, err := parseNPPeer(rawPeer, fmt.Sprintf("%s.from[%d]", path, j))
		if err != nil {
			return npIngressRule{}, err
		}
		rule.From = append(rule.From, peer)
	}

	rawPorts, _, err := nonNullArray(ruleMap, "ports", path)
	if err != nil {
		return npIngressRule{}, err
	}
	for j, rawPort := range rawPorts {
		port, err := parseNPPort(rawPort, fmt.Sprintf("%s.ports[%d]", path, j))
		if err != nil {
			return npIngressRule{}, err
		}
		rule.Ports = append(rule.Ports, port)
	}

	return rule, nil
}

func parseNPEgressRule(raw any, index int) (npEgressRule, error) {
	// The egress half of parseNPIngressRule's null guard; see the reasoning there.
	if oam.IsNullValue(raw) {
		return npEgressRule{}, errors.Errorf("egress[%d]: expected object", index)
	}
	ruleMap, ok := raw.(map[string]any)
	if !ok {
		return npEgressRule{}, errors.Errorf("egress[%d]: expected object", index)
	}

	var rule npEgressRule
	path := fmt.Sprintf("egress[%d]", index)

	// The egress half of the ingress rule's key set; see the reasoning there. `to`
	// is this rule's only destination constraint.
	for _, k := range slices.Sorted(maps.Keys(ruleMap)) {
		if !validNPEgressRuleKeys[k] {
			return npEgressRule{}, errors.Errorf("%s: unsupported key %q", path, k)
		}
	}

	rawTo, _, err := nonNullArray(ruleMap, "to", path)
	if err != nil {
		return npEgressRule{}, err
	}
	for j, rawPeer := range rawTo {
		peer, err := parseNPPeer(rawPeer, fmt.Sprintf("%s.to[%d]", path, j))
		if err != nil {
			return npEgressRule{}, err
		}
		rule.To = append(rule.To, peer)
	}

	rawPorts, _, err := nonNullArray(ruleMap, "ports", path)
	if err != nil {
		return npEgressRule{}, err
	}
	for j, rawPort := range rawPorts {
		port, err := parseNPPort(rawPort, fmt.Sprintf("%s.ports[%d]", path, j))
		if err != nil {
			return npEgressRule{}, err
		}
		rule.Ports = append(rule.Ports, port)
	}

	return rule, nil
}

var validNPPeerKeys = map[string]bool{
	"component":         true,
	"podSelector":       true,
	"namespaceSelector": true,
	"ipBlock":           true,
}

// validNPIPBlockKeys closes the ipBlock object over the two fields
// networking.k8s.io/v1 gives it (k8s.io/api networking/v1/types.go:182-194), for
// the same reason validNPPeerKeys closes the peer: `except` is an EXCLUSION, so a
// misspelt key dropped it and rendered a block WIDER than the document authored.
var validNPIPBlockKeys = map[string]bool{
	"cidr":   true,
	"except": true,
}

// nonNullObject reads an optional object-valued key, treating an explicit null —
// untyped (a YAML `key:` with no value) or typed (map[string]any(nil), what an
// uninitialized Go map in a lowering rule produces) — as an ABSENT key, per the
// null contract oam.IsNullValue carries.
//
// A bare `m[key].(map[string]any)` cannot do this: a typed nil satisfies the
// assertion with ok=true and a nil map, so the key reads as an authored empty
// object. For a peer selector that is not a cosmetic difference — an empty
// metav1.LabelSelector matches EVERY namespace in networking.k8s.io/v1, while a
// nil one applies no namespace constraint at all, which alongside a podSelector
// leaves the peer scoped to the policy's own namespace (k8s.io/api
// networking/v1/types.go:199-222). The other
// metav1.LabelSelector reader in this repo — parseLabelSelector
// (components/volumeclaim_spec.go), which takes its `selector` and `matchLabels`
// through parseObjectField — calls the same value absence, so the widest and the
// narrowest reading of one input differed by a Go type no document can express
// (go-kure/launcher#430).
//
// A wrong-typed value is an ERROR, not a third flavour of absence. Silently
// discarding it is what made `namespaceSelector: {matchLabels: "prod"}` produce a
// selector with no labels — an EMPTY selector, which matches every namespace, so a
// malformed constraint widened the peer to the maximum instead of failing. The
// peer envelope and the peer key set are both already rejected by name two callers
// up, and the auto-synthesis parser in this same package rejects both halves of
// the identical shape by name — a wrong-typed podSelector at
// networkpolicy_auto.go:82-86, a wrong-typed matchLabels at :110-113 — so silence
// here was the odd one out rather than a contract.
func nonNullObject(m map[string]any, key, path string) (map[string]any, bool, error) {
	value, present := m[key]
	if !present || oam.IsNullValue(value) {
		return nil, false, nil
	}
	obj, ok := value.(map[string]any)
	if !ok {
		return nil, false, errors.Errorf("%s.%s: expected object, got %T", path, key, value)
	}
	return obj, true, nil
}

// nonNullArray is nonNullObject for a list-valued key: null and absent are the same
// answer, and a wrong-typed value is an error rather than a third flavour of
// absence.
//
// The error half is the load-bearing one. Every list this parser reads is a
// CONSTRAINT, so discarding a mistyped one renders something WIDER than the
// document asked for: a rule whose `from` was dropped matches all sources and one
// whose `ports` was dropped matches all ports (k8s.io/api networking/v1/types.go
// :112-130), and an ipBlock whose `except` was dropped keeps the exclusions the
// author wrote out of the rendered block. A bare `m[key].([]any)` comma-ok gave
// exactly that: `from: "web"` parsed to a rule with no peers, silently, at render
// time (go-kure/launcher#430).
func nonNullArray(m map[string]any, key, path string) ([]any, bool, error) {
	value, present := m[key]
	if !present || oam.IsNullValue(value) {
		return nil, false, nil
	}
	arr, ok := value.([]any)
	if !ok {
		return nil, false, errors.Errorf("%s.%s: expected array, got %T", path, key, value)
	}
	return arr, true, nil
}

// validNPSelectorKeys is the key set of a peer selector. metav1.LabelSelector has
// exactly two fields, matchLabels and matchExpressions, and this parser implements
// the first; the second is listed nowhere, so it is rejected as unsupported rather
// than accepted and dropped.
//
// Rejecting by name is not a lint here, it is the same fail-open the rest of this
// file closes. An unrecognized key used to leave the selector ALLOCATED with no
// labels, and a non-nil empty metav1.LabelSelector matches EVERY namespace (or
// every pod) — so `namespaceSelector: {matchExpressions: [...]}`, a perfectly
// ordinary Kubernetes selector, widened the peer to the maximum instead of failing.
// A wrong-TYPED selector was already rejected for exactly that reason
// (nonNullObject above); an unrecognized KEY took the same silent path.
// PropertySchema declares this selector closed over matchLabels already, but
// NetworkPolicyHandler.Apply does not run the schema preflight, so the parser is
// the only guard on the authored path (go-kure/launcher#430).
var validNPSelectorKeys = map[string]bool{
	"matchLabels": true,
}

// npLabelValue renders one matchLabels value, and reports whether the value is
// something a label can hold at all.
//
// %v renders anything, which is the defect: a map value renders as "map[a:1]" and
// a slice as "[x y]" — strings no label value may contain, so the document renders
// and the API server rejects it one layer away from the cause. That is the reason
// the null guard beside this call already gives, and a null is not the only value
// it covers. Scalars are unaffected: a YAML/JSON decoder produces string, bool and
// one of the numeric kinds for an ordinary label value, and each keeps its existing
// %v rendering (go-kure/launcher#430).
//
// Classified by reflect.Kind, not by an exact type switch (go-kure/launcher#440
// round-2 finding F33, named-scalar label values): this map's values are not
// limited to what a YAML/JSON
// decoder produces. RegisterTraitLowering lets Go code assemble the same
// map[string]any programmatically, and a named type whose underlying kind is a
// scalar — `type Environment string; Environment("prod")` — has a different
// dynamic type than `string`, so `case string:` never matched it even though %v
// renders it identically. A composite value's Kind (Map, Slice, Struct, Ptr, ...)
// still falls through to false; only the scalar kinds render safely.
func npLabelValue(value any) (string, bool) {
	switch reflect.ValueOf(value).Kind() {
	case reflect.String, reflect.Bool,
		reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64,
		reflect.Float32, reflect.Float64:
		return fmt.Sprintf("%v", value), true
	default:
		return "", false
	}
}

// npValidateLabel checks one matchLabels entry's CONTENT, after npLabelValue has
// checked its type: the key must be a qualified name and the rendered value a
// valid label value, the two rules the API server applies to a peer selector
// (ValidateNetworkPolicyPeer -> metav1 validation.ValidateLabelSelector ->
// ValidateLabels). A well-typed scalar used to be accepted whatever it held, so
// `1000000.0` rendered "1e+06", `-1` rendered "-1" and a 64-character string
// rendered verbatim — each a manifest the API server refuses on apply, one layer
// away from the line that wrote it (go-kure/launcher#469).
//
// The rendered value is what is checked, because it is what reaches the cluster;
// the original's type is named when it was not a string, since "1e+06" is not
// what the author typed.
func npValidateLabel(key, value string, original any, path string) error {
	if errs := validation.IsQualifiedName(key); len(errs) > 0 {
		return errors.Errorf("%s: invalid label key %q: %s", path, key, strings.Join(errs, "; "))
	}
	if errs := validation.IsValidLabelValue(value); len(errs) > 0 {
		rendered := ""
		if reflect.ValueOf(original).Kind() != reflect.String {
			rendered = fmt.Sprintf(" (rendered from %T)", original)
		}
		return errors.Errorf("%s: %q has invalid label value %q%s: %s", path, key, value, rendered, strings.Join(errs, "; "))
	}
	return nil
}

// npValidateIPBlock checks an ipBlock's CONTENT, after the parser has checked its
// types: `cidr` and each `except` entry must be CIDRs the API server accepts, and
// each exception must be a strict subset of the block. This is upstream
// ValidateIPBlock (pkg/apis/networking/validation, release-1.37) rule for rule,
// so a block that renders here is one the cluster admits (go-kure/launcher#469).
//
// strictValidation is true because that is the pinned minor's default: the
// StrictIPCIDRValidation gate is beta and on by default from 1.36, and the
// k8s.io/api this module pins is later than that. Strict mode rejects a CIDR with bits set
// past the prefix (`10.0.0.1/8`), leading zeros and IPv4-mapped IPv6; the legacy
// half still admits non-canonical IPv6 text such as upper-case hex.
//
// Containment is compared with net/netip on the validated strings. Strict
// validation guarantees netip.ParsePrefix accepts them and that each is already
// masked, so Contains on the exception's address plus a longer prefix length is
// exactly upstream's net.IPNet test, and an exception in the other address family
// is outside the block, as it is upstream.
func npValidateIPBlock(ib *networkingv1.IPBlock, path string) error {
	if errs := validation.IsValidCIDRForLegacyField(nil, ib.CIDR, true, nil); len(errs) > 0 {
		return errors.Errorf("%s.cidr: invalid CIDR %q: %s", path, ib.CIDR, npFieldErrorDetails(errs))
	}
	block, err := netip.ParsePrefix(ib.CIDR)
	if err != nil {
		return errors.Errorf("%s.cidr: invalid CIDR %q: %v", path, ib.CIDR, err)
	}
	for i, e := range ib.Except {
		if errs := validation.IsValidCIDRForLegacyField(nil, e, true, nil); len(errs) > 0 {
			return errors.Errorf("%s.except[%d]: invalid CIDR %q: %s", path, i, e, npFieldErrorDetails(errs))
		}
		except, err := netip.ParsePrefix(e)
		if err != nil {
			return errors.Errorf("%s.except[%d]: invalid CIDR %q: %v", path, i, e, err)
		}
		if !block.Contains(except.Addr()) || block.Bits() >= except.Bits() {
			return errors.Errorf("%s.except[%d]: %q must be a strict subset of cidr %q", path, i, e, ib.CIDR)
		}
	}
	return nil
}

// npFieldErrorDetails joins the Detail of each field error. The errors were built
// against a nil path, so their own Error() would lead with an empty field name;
// the caller supplies the path in this parser's own notation instead.
func npFieldErrorDetails(errs field.ErrorList) string {
	details := make([]string, 0, len(errs))
	for _, e := range errs {
		details = append(details, e.Detail)
	}
	return strings.Join(details, "; ")
}

// parseNPLabelSelector reads one optional selector-shaped key of a peer —
// podSelector or namespaceSelector — and returns nil when it is absent or null.
//
// The nil return is the whole point: a nil *metav1.LabelSelector does not constrain
// the peer on that axis, while a non-nil empty one matches EVERY namespace (or
// every pod), so "absent" must never be represented by an allocated selector
// (go-kure/launcher#430).
func parseNPLabelSelector(peerMap map[string]any, key, path string) (*metav1.LabelSelector, error) {
	raw, present, err := nonNullObject(peerMap, key, path)
	if err != nil || !present {
		return nil, err
	}
	// Sorted, so a selector carrying two unrecognized keys reports the same one
	// every run; map iteration order would make the diagnostic a coin flip.
	for _, k := range slices.Sorted(maps.Keys(raw)) {
		if !validNPSelectorKeys[k] {
			return nil, errors.Errorf("%s.%s: unsupported key %q", path, key, k)
		}
	}
	labels := make(map[string]string)
	ml, present, err := nonNullObject(raw, "matchLabels", path+"."+key)
	if err != nil {
		return nil, err
	}
	if present {
		for _, k := range slices.Sorted(maps.Keys(ml)) {
			// The last depth the contract reaches, and %v does not respect it: a
			// null label VALUE formatted as "<nil>" (or "map[]"/"[]" for a typed
			// nil map/slice) is not a label value at all, it is a string the API
			// server rejects — after the document has already rendered. Dropping
			// the entry instead would remove an authored constraint and WIDEN the
			// selector, so a null here is an error, like a null list element
			// (go-kure/launcher#430).
			if oam.IsNullValue(ml[k]) {
				return nil, errors.Errorf("%s.%s.matchLabels: %q has no value", path, key, k)
			}
			value, ok := npLabelValue(ml[k])
			if !ok {
				return nil, errors.Errorf("%s.%s.matchLabels: %q must be a string, number or boolean, got %T", path, key, k, ml[k])
			}
			if err := npValidateLabel(k, value, ml[k], path+"."+key+".matchLabels"); err != nil {
				return nil, err
			}
			labels[k] = value
		}
	}
	return &metav1.LabelSelector{MatchLabels: labels}, nil
}

func parseNPPeer(raw any, path string) (npPeer, error) {
	// The null check precedes the assertion because a TYPED nil satisfies it with
	// ok=true and a nil map, which then has no keys: the unknown-key loop finds
	// nothing to reject, all three selector reads miss, and the peer is accepted as
	// an empty one. An UNTYPED nil fails the same assertion and is rejected — so
	// without this, the two nil shapes disagree at the envelope while agreeing
	// inside it, which is the divergence the selectors below exist to remove. No
	// document can express the difference between them (go-kure/launcher#430).
	//
	// A null peer is an ERROR rather than an absent one: it sits in a list, and
	// dropping an element silently is the failure class this parser is being moved
	// away from. That matches what an untyped nil already did.
	if oam.IsNullValue(raw) {
		return npPeer{}, errors.Errorf("%s: expected object", path)
	}
	peerMap, ok := raw.(map[string]any)
	if !ok {
		return npPeer{}, errors.Errorf("%s: expected object", path)
	}

	// Sorted, so a peer carrying two unrecognized keys names the same one every
	// run; map iteration order would make the diagnostic a coin flip.
	for _, key := range slices.Sorted(maps.Keys(peerMap)) {
		if !validNPPeerKeys[key] {
			return npPeer{}, errors.Errorf("%s: unsupported key %q", path, key)
		}
	}

	// A peer by component is written out by resolveComponentPeers.
	if name, present := peerMap["component"]; present && !oam.IsNullValue(name) {
		for _, key := range slices.Sorted(maps.Keys(peerMap)) {
			if key != "component" && !oam.IsNullValue(peerMap[key]) {
				return npPeer{}, errors.Errorf("%s: component stands alone in a peer, found it beside %q", path, key)
			}
		}
		component, ok := name.(string)
		if !ok || component == "" {
			return npPeer{}, errors.Errorf("%s.component: must be the name of a component", path)
		}
		return npPeer{component: component}, nil
	}

	var peer npPeer

	podSelector, err := parseNPLabelSelector(peerMap, "podSelector", path)
	if err != nil {
		return npPeer{}, err
	}
	peer.PodSelector = podSelector

	namespaceSelector, err := parseNPLabelSelector(peerMap, "namespaceSelector", path)
	if err != nil {
		return npPeer{}, err
	}
	peer.NamespaceSelector = namespaceSelector

	rawIB, hasIB, err := nonNullObject(peerMap, "ipBlock", path)
	if err != nil {
		return npPeer{}, err
	}
	if hasIB {
		// Sorted, for the same reason as the peer key loop above.
		for _, key := range slices.Sorted(maps.Keys(rawIB)) {
			if !validNPIPBlockKeys[key] {
				return npPeer{}, errors.Errorf("%s.ipBlock: unsupported key %q", path, key)
			}
		}
		rawCIDR, hasCIDR := rawIB["cidr"]
		cidr, isString := rawCIDR.(string)
		switch {
		case !hasCIDR || oam.IsNullValue(rawCIDR) || (isString && cidr == ""):
			return npPeer{}, errors.Errorf("%s.ipBlock: 'cidr' is required", path)
		case !isString:
			// Was folded into the required-cidr message, which reads as "you
			// forgot it" for a key that is present and mistyped.
			return npPeer{}, errors.Errorf("%s.ipBlock.cidr: expected string, got %T", path, rawCIDR)
		}
		ipBlock := &networkingv1.IPBlock{CIDR: cidr}
		rawExcept, _, err := nonNullArray(rawIB, "except", path+".ipBlock")
		if err != nil {
			return npPeer{}, err
		}
		for _, e := range rawExcept {
			s, ok := e.(string)
			if !ok {
				return npPeer{}, errors.Errorf("%s.ipBlock.except: expected string values", path)
			}
			ipBlock.Except = append(ipBlock.Except, s)
		}
		if err := npValidateIPBlock(ipBlock, path+".ipBlock"); err != nil {
			return npPeer{}, err
		}
		peer.IPBlock = ipBlock
	}

	if err := npValidatePeerShape(peer, path); err != nil {
		return npPeer{}, err
	}
	return peer, nil
}

// npValidatePeerShape applies the two structural rules upstream
// ValidateNetworkPolicyPeer (pkg/apis/networking/validation) puts on a peer, in
// its own words: at least one of podSelector, namespaceSelector and ipBlock must
// be set ("must specify a peer"), and ipBlock excludes both selectors ("may not
// specify both ipBlock and another peer"). Every value in such a peer can be legal
// on its own, so no per-field check sees the combination; it used to render and
// fail on apply (go-kure/launcher#470).
//
// It runs on the PARSED peer, after null normalization, so a peer whose only keys
// are null names no peer and is rejected like `- {}`, and a null selector beside
// an ipBlock is absent rather than "another peer". A non-nil EMPTY selector
// counts as set — `podSelector: {}` is a real peer — which is also upstream's
// reading.
func npValidatePeerShape(peer npPeer, path string) error {
	switch {
	case peer.PodSelector == nil && peer.NamespaceSelector == nil && peer.IPBlock == nil:
		return errors.Errorf("%s: must specify a peer", path)
	case peer.IPBlock != nil && (peer.PodSelector != nil || peer.NamespaceSelector != nil):
		return errors.Errorf("%s: may not specify both ipBlock and another peer", path)
	}
	return nil
}

var validNPProtocols = map[string]corev1.Protocol{
	"TCP":  corev1.ProtocolTCP,
	"UDP":  corev1.ProtocolUDP,
	"SCTP": corev1.ProtocolSCTP,
}

// validNPPortKeys closes the port item over the two fields this parser
// implements. The schema now backs this up too (`port` is declared explicitly,
// AdditionalProperties defaults to false — go-kure/launcher#440 round 3, the
// port-schema-closure fix), so this is defense in depth rather than the sole
// gate: `protcol: UDP` is
// rejected at the schema layer before it ever reaches here. `endPort` is the
// other name worth rejecting explicitly: it is a real NetworkPolicyPort field
// (k8s.io/api networking/v1/types.go:171-176) that this parser does not
// implement, so accepting it silently would render a single port where the
// document asked for a range — the `matchExpressions` case one list down.
var validNPPortKeys = map[string]bool{
	"port":     true,
	"protocol": true,
}

// npPortNumber renders a numeric `port` as the int32 the wire type carries
// (intstr.FromInt32), reporting whether the value was numeric at all so a named
// port string can still take the other branch.
//
// The previous bare `int32(v)` lost two shapes silently, and a port is a
// constraint like every other value in this trait: one this parser cannot carry
// EXACTLY is an error, never a different port.
//
//   - a fractional float TRUNCATED — `port: 80.9` rendered port 80.
//   - a value outside int32 was implementation-defined (Go spec, Conversions:
//     "the behavior is implementation-dependent" when a float overflows the
//     target). Measured on this host: `port: 4294967376` rendered port 80.
//
// The 1-65535 bound is the API server's own (k8s.io/apimachinery
// pkg/util/validation IsValidPortNum), applied here so the document fails at the
// line that wrote it rather than at apply time. Classified by reflect.Kind, like
// npLabelValue (go-kure/launcher#440 round-2 finding F36, named-scalar port
// numbers, and the bot's matching thread): a named integer or float type
// from a Go lowering rule renders and converts identically to its builtin
// counterpart, so it is accepted here too rather than reported as "must be a
// number or named port string".
func npPortNumber(value any, path string) (int32, bool, error) {
	rv := reflect.ValueOf(value)
	var n int64
	switch rv.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		n = rv.Int()
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		u := rv.Uint()
		if u > math.MaxInt64 {
			return 0, true, errors.Errorf("%s: 'port' %v is out of range (1-65535)", path, value)
		}
		n = int64(u)
	case reflect.Float32, reflect.Float64:
		return npPortFromFloat(rv.Float(), value, path)
	default:
		return 0, false, nil
	}
	if n < 1 || n > 65535 {
		return 0, true, errors.Errorf("%s: 'port' %v is out of range (1-65535)", path, value)
	}
	return int32(n), true, nil
}

// npStringValue reads value as a string, accepting a named string type (e.g. a
// Go lowering rule assembling a corev1.Protocol, or a named port-name type) by
// reflect.Kind the same way npLabelValue and npPortNumber accept named scalar
// types (go-kure/launcher#440 round 3, a kure-bot finding on the named-port
// and protocol sites this parser reads with a bare `.(string)` assertion
// otherwise). An exact type assertion sees a different dynamic type and
// misses; a plain string still classifies as reflect.String.
func npStringValue(value any) (string, bool) {
	rv := reflect.ValueOf(value)
	if rv.Kind() != reflect.String {
		return "", false
	}
	return rv.String(), true
}

// npPortFromFloat is npPortNumber's float half: a port has to be a whole number,
// and the range check has to happen in float64 — converting first is the
// implementation-defined step this exists to avoid.
func npPortFromFloat(f float64, original any, path string) (int32, bool, error) {
	if math.IsNaN(f) || math.IsInf(f, 0) || f != math.Trunc(f) {
		return 0, true, errors.Errorf("%s: 'port' must be a whole number, got %v", path, original)
	}
	if f < 1 || f > 65535 {
		return 0, true, errors.Errorf("%s: 'port' %v is out of range (1-65535)", path, original)
	}
	return int32(f), true, nil
}

func parseNPPort(raw any, path string) (npPort, error) {
	// The third and last list element in this file, so the null guard is here too
	// and every element of every list the trait parses now reports the same thing
	// for a null. Both nil shapes were already REJECTED here — a typed nil reached
	// the `port` switch with a nil map and failed it — so this changes only the
	// diagnostic, from a missing-`port` complaint to the accurate "the element
	// itself is null" (go-kure/launcher#430).
	if oam.IsNullValue(raw) {
		return npPort{}, errors.Errorf("%s: expected object", path)
	}
	portMap, ok := raw.(map[string]any)
	if !ok {
		return npPort{}, errors.Errorf("%s: expected object", path)
	}

	var port npPort

	// The port item's key set; see validNPPortKeys. Sorted, like every other
	// unknown-key loop in this file, so a document with two bad keys reports the
	// same one on every run.
	for _, k := range slices.Sorted(maps.Keys(portMap)) {
		if !validNPPortKeys[k] {
			return npPort{}, errors.Errorf("%s: unsupported key %q", path, k)
		}
	}

	num, numeric, err := npPortNumber(portMap["port"], path)
	switch {
	case err != nil:
		return npPort{}, err
	case numeric:
		port.Port = intstr.FromInt32(num)
	default:
		// A null `port` lands here and reports the same thing an absent one
		// does. NetworkPolicyPort.Port is optional upstream (an absent port
		// matches all ports on the protocol), but this parser has always
		// required it, and widening that is a behaviour change this fix does
		// not make.
		name, ok := npStringValue(portMap["port"])
		if !ok || name == "" {
			return npPort{}, errors.Errorf("%s: 'port' must be a number or named port string", path)
		}
		port.Port = intstr.FromString(name)
	}

	// `protocol` was read through a bare comma-ok assertion, so a non-string —
	// `protocol: [UDP]`, or a lowering rule that assembled a corev1.Protocol
	// rather than a string — was DISCARDED and the port rendered TCP, which is
	// the fail-open shape this trait's whole null/type contract exists to
	// prevent: a policy that permits a protocol the document did not author and
	// denies the one it did. A null is absence, as everywhere else here, and
	// absence is the upstream default of TCP (k8s.io/api
	// networking/v1/types.go:159-162).
	port.Protocol = corev1.ProtocolTCP
	port.protocolFilled = true
	if rawProto, present := portMap["protocol"]; present && !oam.IsNullValue(rawProto) {
		port.protocolFilled = false
		proto, ok := npStringValue(rawProto)
		if !ok {
			return npPort{}, errors.Errorf("%s.protocol: expected string, got %T", path, rawProto)
		}
		p, valid := validNPProtocols[strings.ToUpper(proto)]
		if !valid {
			return npPort{}, errors.Errorf("%s: invalid protocol %q (must be TCP, UDP, or SCTP)", path, proto)
		}
		port.Protocol = p
	}

	return port, nil
}

// NetworkPolicyConfig implements stack.ApplicationConfig for networkpolicy traits.
type NetworkPolicyConfig struct {
	// selectorLabels is oam.Trait.SelectorLabels, read at Apply.
	selectorLabels map[string]string
	// partLabels is what the policy selects instead where a model wrote the trait
	// (oam.Trait.ModelPartSelectorLabels), else nil.
	partLabels    map[string]string
	componentName string
	// component is the application the trait is on, whose rendered workloads the
	// policy must reach; nil on a config built directly.
	component *stack.Application
	// Name is the policy's name (go-kure/launcher#787). Apply stores the resolved
	// one: the authored name, used as written, else the consumer hook's, else
	// the default. "" on a config built directly leaves the default,
	// <component>-allow, shortened to fit.
	Name string
	// nameFilled says that Name is launcher's default: neither the author nor
	// the Naming hook named the policy (BuiltinDefaults).
	nameFilled bool
	Ingress    []npIngressRule
	Egress     []npEgressRule

	// ingressSet and egressSet record that the authored document carried the key
	// with a non-null value, including an empty list. They, not len(Ingress) or
	// len(Egress), decide which policyTypes Generate lists: in networking.k8s.io/v1
	// a direction missing from a set policyTypes is not isolated at all, so an
	// empty list must still list its direction to deny everything for it.
	ingressSet bool
	egressSet  bool
}

// ComponentName returns the OAM component this sub-app belongs to, for resource
// provenance attribution.
func (c *NetworkPolicyConfig) ComponentName() string { return c.componentName }

// WritesNetworkPolicy says this is an authored NetworkPolicy the transform reads
// for <component>-allow-metrics.
func (c *NetworkPolicyConfig) WritesNetworkPolicy() bool { return true }

type npIngressRule struct {
	From  []npPeer
	Ports []npPort
}

type npEgressRule struct {
	To    []npPeer
	Ports []npPort
}

type npPeer struct {
	PodSelector       *metav1.LabelSelector
	NamespaceSelector *metav1.LabelSelector
	IPBlock           *networkingv1.IPBlock
	// component is a peer written as a component of the application, which
	// resolveComponentPeers replaces before the config is used.
	component string
}

// resolveComponentPeers replaces each peer written by component with the pod
// selectors of that component, which are never none
// (oam.Trait.ComponentPeers): a rule with no peer would allow every source.
func (c *NetworkPolicyConfig) resolveComponentPeers(trait *oam.Trait) error {
	// keep is false for a rule that had peers and is left with none, which is
	// removed: with no peer it would allow every source.
	resolve := func(peers []npPeer, rule, dir string) (out []npPeer, keep bool, err error) {
		if !slices.ContainsFunc(peers, func(p npPeer) bool { return p.component != "" }) {
			return peers, true, nil
		}
		for i, p := range peers {
			if p.component == "" {
				out = append(out, p)
				continue
			}
			selectors, err := trait.ComponentPeers(p.component)
			if errors.Is(err, oam.ErrPeerSwitchedOff) {
				trait.Warnf("%s.%s[%d].component: component %q is switched off; the peer is left out", rule, dir, i, p.component)
				continue
			}
			if err != nil {
				return nil, false, errors.Wrapf(err, "%s.%s[%d]", rule, dir, i)
			}
			for _, s := range selectors {
				out = append(out, npPeer{PodSelector: s})
			}
		}
		if len(out) == 0 {
			trait.Warnf("%s: every peer is switched off; the rule is left out", rule)
			return nil, false, nil
		}
		return out, true, nil
	}
	var ingress []npIngressRule
	for i, r := range c.Ingress {
		from, keep, err := resolve(r.From, fmt.Sprintf("ingress[%d]", i), "from")
		if err != nil {
			return err
		}
		if keep {
			r.From = from
			ingress = append(ingress, r)
		}
	}
	var egress []npEgressRule
	for i, r := range c.Egress {
		to, keep, err := resolve(r.To, fmt.Sprintf("egress[%d]", i), "to")
		if err != nil {
			return err
		}
		if keep {
			r.To = to
			egress = append(egress, r)
		}
	}
	c.Ingress, c.Egress = ingress, egress
	return nil
}

// policyPeer builds a NetworkPolicyPeer that owns its selectors and IPBlock.
// The result leaves the package on an object a caller edits, so it must not
// share a pointer with the config.
func (p npPeer) policyPeer() networkingv1.NetworkPolicyPeer {
	return networkingv1.NetworkPolicyPeer{
		PodSelector:       p.PodSelector.DeepCopy(),
		NamespaceSelector: p.NamespaceSelector.DeepCopy(),
		IPBlock:           p.IPBlock.DeepCopy(),
	}
}

type npPort struct {
	Port     intstr.IntOrString
	Protocol corev1.Protocol
	// protocolFilled records that parseNPPort set Protocol because the port
	// names none (NetworkPolicyConfig.BuiltinDefaults).
	protocolFilled bool
}

func (c *NetworkPolicyConfig) defaultName() string {
	return oam.ShortenNameWithSuffix(c.componentName, "-allow", oam.ShortenLimitSubdomain)
}

// checkReach refuses a component that renders a workload outside namespace,
// whose pods the policy named name would not select.
func (c *NetworkPolicyConfig) checkReach(name, namespace string) error {
	rendered, ok, err := renderedObjects(c.component)
	if err != nil || !ok {
		return err
	}
	check := reachCheck{
		trait: "networkpolicy", object: fmt.Sprintf("NetworkPolicy %q", name),
		component: c.componentName, namespace: namespace, sensitive: rendered.Sensitive,
	}
	if rendered.Sensitive {
		check.object = "NetworkPolicy"
	}
	for _, w := range workloadRefs(rendered.Objects) {
		if err := check.refuse("workload", w.kind, w.name, w.namespace,
			"a NetworkPolicy selects pods of its own namespace only; move the workload to that namespace, or leave the trait out"); err != nil {
			return err
		}
	}
	return nil
}

// Generate creates a Kubernetes NetworkPolicy resource.
func (c *NetworkPolicyConfig) Generate(app *stack.Application) ([]*client.Object, error) {
	name := c.Name
	if name == "" {
		name = c.defaultName()
	}
	if err := c.checkReach(name, app.Namespace); err != nil {
		return nil, err
	}
	np := kubernetes.CreateNetworkPolicy(name, app.Namespace)
	np.Labels = componentLabels(c.selectorLabels, c.componentName)
	np.Annotations = nil
	selected := c.selectorLabels
	if c.partLabels != nil {
		selected = c.partLabels
	}
	np.Spec.PodSelector = metav1.LabelSelector{
		MatchLabels: componentLabels(selected, c.componentName),
	}

	// policyTypes follows key presence; the rule loops emit nothing for an empty
	// list, which is exactly "deny all" for a listed direction.
	if c.ingressSet {
		kubernetes.AddNetworkPolicyPolicyType(np, networkingv1.PolicyTypeIngress)
	}
	if c.egressSet {
		kubernetes.AddNetworkPolicyPolicyType(np, networkingv1.PolicyTypeEgress)
	}

	if len(c.Ingress) > 0 {
		for _, rule := range c.Ingress {
			ingressRule := networkingv1.NetworkPolicyIngressRule{}
			for _, peer := range rule.From {
				kubernetes.AddNetworkPolicyIngressPeer(&ingressRule, peer.policyPeer())
			}
			for _, port := range rule.Ports {
				proto := port.Protocol
				portVal := port.Port
				kubernetes.AddNetworkPolicyIngressPort(&ingressRule, networkingv1.NetworkPolicyPort{
					Protocol: &proto,
					Port:     &portVal,
				})
			}
			kubernetes.AddNetworkPolicyIngressRule(np, ingressRule)
		}
	}

	if len(c.Egress) > 0 {
		for _, rule := range c.Egress {
			egressRule := networkingv1.NetworkPolicyEgressRule{}
			for _, peer := range rule.To {
				kubernetes.AddNetworkPolicyEgressPeer(&egressRule, peer.policyPeer())
			}
			for _, port := range rule.Ports {
				proto := port.Protocol
				portVal := port.Port
				kubernetes.AddNetworkPolicyEgressPort(&egressRule, networkingv1.NetworkPolicyPort{
					Protocol: &proto,
					Port:     &portVal,
				})
			}
			kubernetes.AddNetworkPolicyEgressRule(np, egressRule)
		}
	}

	obj := client.Object(np)
	return []*client.Object{&obj}, nil
}
