package traits

import (
	"fmt"
	"maps"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"k8s.io/apimachinery/pkg/util/validation"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/internal/hostname"
	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/internal/ingressnginx"
)

// The class types an exposure goes through, and the one that signs for it.
const (
	gatewayClassType = "gateway.networking.k8s.io/v1/Gateway"
	ingressClassType = "networking.k8s.io/v1/IngressClass"
	issuerClassType  = "cert-manager.io/v1/ClusterIssuer"
)

// ExposeRule lowers an "expose" trait into an "ingress" trait, where its class is
// an IngressClass, or an "httproute" trait, where it is a Gateway. The class of
// the Cluster Profile says where the route attaches, which sign-in it offers,
// which host names it accepts and where its traffic comes from; the ClusterIssuer
// classes say who signs the certificate of an Ingress.
type ExposeRule struct{}

// TraitType claims the "expose" trait type at the trait lowering position
// (oam.TraitLoweringRule, lowering.go). It is absent from the dispatchable
// trait-handler map (registry.TraitHandlers) and registered via
// RegisterBuiltinTraitLowering, so "expose" is reachable only here.
func (ExposeRule) TraitType() string { return "expose" }

// exposeRemoved are the properties `expose` no longer has, each with where its
// value is stated now.
var exposeRemoved = map[string]string{
	"controllerType":           exposeClassHint,
	"ingressClassName":         exposeClassHint,
	"gatewayName":              exposeClassHint,
	"gatewayNamespace":         exposeClassHint,
	"certManagerClusterIssuer": "state the cluster's ClusterIssuers under spec.classes of the Cluster Profile",
	"allowedHostnameWildcard":  "state `hostnames` on the class and `zones` on the ClusterIssuer under spec.classes of the Cluster Profile",
	"authURL":                  exposeAuthHint,
	"authSigninURL":            exposeAuthHint,
	"authResponseHeaders":      exposeAuthHint,
	"sslRedirect":              exposeRedirectHint,
	"forceSslRedirect":         exposeRedirectHint,
	"scope":                    "write `name` to expose one component twice",
	"networkPolicy":            "state `trafficFrom` on the class under spec.classes of the Cluster Profile",
}

const (
	exposeClassHint    = "write `class` (public or internal); the Cluster Profile's classes say which IngressClass or Gateway serves it"
	exposeAuthHint     = "state `auth` on the IngressClass under spec.classes of the Cluster Profile, and write allowedGroups to use it"
	exposeRedirectHint = "write `httpsRedirect`"
)

// exposeClassTypes are the values of `classType`, each with the class type it
// picks.
var exposeClassTypes = map[string]string{"ingress": ingressClassType, "gateway": gatewayClassType}

// ClassTypes implements oam.ClassTypeNarrower: a written `classType` limits
// `class` to that type, so that where an IngressClass and a Gateway both serve
// an alias this application takes it whatever the default route class is.
func (ExposeRule) ClassTypes(property string, properties map[string]any) ([]string, string, error) {
	written := properties["classType"]
	if property != "class" || oam.IsNullValue(written) {
		return nil, "", nil
	}
	value, _ := written.(string)
	kind, ok := exposeClassTypes[value]
	if !ok {
		return nil, "", &errors.ValidationError{Field: "classType", Message: `classType must be "ingress" or "gateway"`}
	}
	return []string{kind}, "classType", nil
}

// classTypeNote says, where `classType` took a class of the type that the alias
// alone does not come to, that `platform.domain` answers for the other one, or
// does not answer where there is no default route class.
func classTypeNote(written any, class oam.ClusterClass, lctx oam.LoweringContext) string {
	alias := lctx.TraitAlias("class")
	// Without an alias the class is the default, which is what the domain of no
	// alias is.
	if oam.IsNullValue(written) || alias == "" {
		return ""
	}
	other, found, err := lctx.ResolveClass("class", oam.RouteClassTypes(), alias)
	switch {
	case err != nil:
		return fmt.Sprintf("; `classType: %v` chose the class, and `platform.domain('%s')` does not answer where there is no default route class", written, alias)
	case found && other.Type != class.Type:
		return fmt.Sprintf("; `classType: %v` chose this class, and `platform.domain('%s')` answers for the %s",
			written, alias, other.Type[strings.LastIndex(other.Type, "/")+1:])
	}
	return ""
}

// UnsupportedFieldHint points a written property `expose` no longer has at
// where its value is stated now.
func (ExposeRule) UnsupportedFieldHint(key string) string { return exposeRemoved[key] }

// exposeDerivedNames and exposeDerivedValues are the derived marks of the trait's properties.
var exposeDerivedNames = map[string]string{ //nolint:gosec // G101: sentences about object names, no credential
	"secretName": "<component>-tls, or <component>-<name>-tls with `name`, where a ClusterIssuer signs for the route. Shortened past 253 characters.",
}

var exposeDerivedValues = map[string]string{
	"serviceName": "The name of the component's Service, else the component name. An authored one needs servicePort beside it, so it is refused wherever servicePort is.",
	"servicePort": "The first port of the component's Service. None is derived without a Service, from an ExternalName one, even with ports, or from a headless one with no port. An authored one is refused where the component exposes a port, or its Service is an ExternalName one or headless with no port.",
	"rules":       "From hostnames: one rule per host on an ingress, one match-all rule on a gateway. With `path`, each takes that path prefix only.",
}

// PropertySchema declares the expose trait's user-facing properties.
func (ExposeRule) PropertySchema() map[string]oam.PropertySchema {
	return oam.DeclareDerived(map[string]oam.PropertySchema{
		"class":             {Type: oam.PropertyTypeClass, Of: []string{gatewayClassType, ingressClassType}, Description: "Where the route attaches. Unwritten takes the Cluster Profile's default Gateway or IngressClass class; with no default the build fails. Where a Gateway and an IngressClass both serve the alias, the default route class's type decides, unless `classType` names one."},
		"classType":         {Type: oam.PropertyTypeString, Enum: []any{"ingress", "gateway"}, Description: "Takes `class` among the IngressClasses or the Gateways alone, so that where both serve an alias this exposure takes that type, whatever the default route class is. It names a type, never a class."},
		"httpsRedirect":     {Type: oam.PropertyTypeBoolean, Default: true, Description: "Whether an Ingress with TLS sends plain HTTP to HTTPS. Written as annotations on the Ingress where its class has `controller: ingress-nginx`; under another IngressClass launcher writes none and the controller decides. On a Gateway the listener decides."},
		"secretName":        {Type: oam.PropertyTypeString, Description: "Overrides the default name of the Secret of an Ingress that a ClusterIssuer signs for."},
		"certificateSecret": {Type: oam.PropertyTypeString, Description: "Names a TLS Secret you made yourself, used for every host of an Ingress: no ClusterIssuer is asked, and launcher does not create the Secret. Not written beside `secretName`, nor on a Gateway."},
		"annotations":       {Type: oam.PropertyTypeObject, AdditionalProperties: true, Description: "Additional annotations to set on the generated resource."},
		"rules":             {Type: oam.PropertyTypeArray, Description: "Routing rules, in the form of the class's type: an `ingress` rule (`host`, `paths`) on an IngressClass, an `httproute` rule (`name`, `matches`, `backendRefs`, `filters`, `timeouts`, `retry`) on a Gateway. A key of the other form is refused; `hostnames` alone builds on both.", Items: &oam.PropertySchema{Type: oam.PropertyTypeObject, AdditionalProperties: true, Description: "A single rule of the form the class's type calls for."}},
		"hostnames":         {Type: oam.PropertyTypeArray, Description: "Hostnames: gateway routes, or an ingress shorthand that expands to one rule per host when rules is absent.", Items: &oam.PropertySchema{Type: oam.PropertyTypeString, Description: "A hostname to route."}},
		"path":              {Type: oam.PropertyTypeString, Description: "A path prefix: the route takes the requests under it alone, on each of `hostnames`, which it needs. It starts with \"/\" and holds letters, digits, \".\", \"_\", \"-\" and \"/\"; \"/\" is the same as none. Not written beside `rules`."},
		"redirectTo":        {Type: oam.PropertyTypeString, Description: "Sends visitors on: a path (starts with \"/\", needs `path`) or a full host name, which keeps the request's path. Nothing reaches the component. An IngressClass needs `controller: ingress-nginx`; there a host name takes no `path` and answers 302, not 301, and a path takes one host name. Needs `hostnames`; not written beside `rules`, `allowedGroups`, `servicePort` or `serviceName`."},
		"stripPath":         {Type: oam.PropertyTypeBoolean, Description: "Set to true, it cuts `path` off before a request reaches the component (/api/users arrives as /users); it then needs `path`, and no `redirectTo` or `rules`. It builds on a Gateway class and on an IngressClass with `controller: ingress-nginx`, where every path of the hostname is then a pattern, without regard to case, in other applications' routes too."},
		"allowedGroups":     {Type: oam.PropertyTypeArray, Description: "Groups allowed to sign in; turns on the sign-in of the class (an IngressClass with `auth`, which needs `controller: ingress-nginx`). Order is preserved.", Items: &oam.PropertySchema{Type: oam.PropertyTypeString, Description: "An allowed group."}},
		"servicePort":       {Type: oam.PropertyTypeInteger, Description: "Service port to route to when the component does not expose one."},
		"serviceName":       {Type: oam.PropertyTypeString, Description: "Service name to route to; requires servicePort to also be set."},
		"name":              {Type: oam.PropertyTypeString, Description: "Tells apart several expose traits of one component: the Ingress or HTTPRoute is <component>-<name>."},
	}, exposeDerivedNames, exposeDerivedValues)
}

// LowerTrait emits the "ingress" or "httproute" trait the class calls for. The
// hosts are held to the class's hostnames and, on an Ingress a ClusterIssuer
// signs for, to its zones; the class's trafficFrom reaches the emitted trait as
// its network policy sources.
func (ExposeRule) LowerTrait(trait *oam.Trait, lctx oam.LoweringContext) (oam.LoweringResult, error) {
	component := lctx.Component.Name

	// The annotations the rule writes itself reach the ingress trait apart from
	// the authored ones, as its platformAnnotations, the TLS entry it manages
	// as its managedTLS and the class it chose as platformClass: only what the
	// rule writes may arrive under those keys. "tls" and "parentRefs" are among
	// them: the rule manages the TLS entry of an Ingress and the parent of a
	// route, and one a caller writes would be lost.
	for _, reserved := range []string{platformAnnotationsProperty, managedTLSProperty, platformClassProperty, platformRedirectProperty, platformStripPathProperty, "tls", "parentRefs"} {
		if _, authored := trait.Properties[reserved]; authored {
			return refuseExpose(component, reserved, reserved+" is not a property of the expose trait: the trait writes it on the route itself")
		}
	}
	for _, key := range slices.Sorted(maps.Keys(exposeRemoved)) {
		if _, written := trait.Properties[key]; written {
			return refuseExpose(component, key, key+" is not a property of the expose trait: "+exposeRemoved[key])
		}
	}
	if err := checkExposeValues(trait.Properties, component); err != nil {
		return oam.LoweringResult{}, err
	}
	own, err := ownSecret(trait.Properties, component)
	if err != nil {
		return oam.LoweringResult{}, err
	}

	class, ok := lctx.TraitClass("class")
	if !ok {
		classType := trait.Properties["classType"]
		if !oam.IsNullValue(classType) && lctx.TraitAlias("class") == "" {
			kind := exposeClassTypes[fmt.Sprint(classType)]
			name := kind[strings.LastIndex(kind, "/")+1:]
			result, err := refuseExpose(component, "class", fmt.Sprintf(
				"`classType` asks for a %s, and there is no default %s class: write `class: public` or `internal`, or leave `classType` out", name, name))
			return result, oam.NewMissingClassError([]string{kind}, "", err)
		}
		why := "no IngressClass or Gateway class to expose on"
		if alias := lctx.TraitAlias("class"); alias != "" {
			why = fmt.Sprintf("no IngressClass or Gateway class serves %q and none is the default", alias)
		}
		repair := "give the Cluster Profile a default networking.k8s.io/v1/IngressClass or " +
			"gateway.networking.k8s.io/v1/Gateway class under spec.classes, or write a `class` (public or internal) that one of its classes serves"
		result, err := refuseExpose(component, "class", why+": "+repair)
		// The help goes around the class error, whose Err stays the refusal itself.
		return result, errors.WithHelp(oam.NewMissingClassError([]string{ingressClassType, gatewayClassType}, lctx.TraitAlias("class"), err),
			errors.Help{Inline: ": " + repair, Repair: repair + "."})
	}

	if err := checkRuleKeys(trait.Properties, class, component); err != nil {
		return oam.LoweringResult{}, err
	}

	var groups []string
	if raw, written := trait.Properties["allowedGroups"]; written {
		if groups = stringList(raw); len(groups) == 0 {
			return refuseExpose(component, "allowedGroups", "allowedGroups must not be empty (sign-in needs at least one group)")
		}
		// The groups reach the sign-in as one comma-separated list.
		if slices.ContainsFunc(groups, func(g string) bool { return strings.Contains(g, ",") }) {
			return refuseExpose(component, "allowedGroups", "allowedGroups: write one group in each entry, without a comma")
		}
		if class.Auth == nil {
			return refuseExpose(component, "allowedGroups", fmt.Sprintf(
				"allowedGroups: the class %q offers no sign-in; state `auth` on an IngressClass under spec.classes", class.Name))
		}
	}

	props := maps.Clone(trait.Properties)
	// A null is absent, so hostnames beside a null rules stands for the rules.
	if oam.IsNullValue(props["rules"]) {
		delete(props, "rules")
	}
	hosts := uniqueStrings(append(ruleHosts(props), hostnameList(props)...))
	// Said here, in the words the author writes: left to the emitted trait, the
	// refusal names only its own `rules`.
	if _, written := props["rules"]; !written && len(hosts) == 0 {
		return refuseExpose(component, "hostnames", `expose needs "hostnames" or "rules"`)
	}
	// The name is read before the class: a class can accept what is no name.
	// The entries are counted in the lists as written.
	writtenRules, _ := props["rules"].([]any)
	for i, raw := range writtenRules {
		rule, _ := raw.(map[string]any)
		if err := checkExposeHost(component, "rules", fmt.Sprintf("rules[%d].host", i), rule["host"]); err != nil {
			return oam.LoweringResult{}, err
		}
	}
	writtenNames, _ := props["hostnames"].([]any)
	for i, raw := range writtenNames {
		if err := checkExposeHost(component, "hostnames", fmt.Sprintf("hostnames[%d]", i), raw); err != nil {
			return oam.LoweringResult{}, err
		}
	}
	err = checkClassHosts(class, oam.ClusterClass{}, hosts, component)
	// The hosts offered are held to the zones of an Ingress's issuer too.
	if err != nil && own == "" && class.Type != gatewayClassType {
		issuer, found, lookupErr := lctx.ResolveClass("issuer", []string{issuerClassType}, issuerAlias(class, lctx))
		if lookupErr == nil && found {
			err = checkClassHosts(class, issuer, hosts, component)
		}
	}
	// On a Gateway the annotation is inert: no controller reads it there.
	if err == nil && class.Type != gatewayClassType {
		annotations, _ := props["annotations"].(map[string]any)
		if alias := annotations[serverAliasAnnotation]; !oam.IsNullValue(alias) {
			err = checkServerAliases(class, fmt.Sprintf("%v", alias), component)
		}
	}
	if err != nil {
		var refusal *errors.ValidationError
		if errors.As(err, &refusal) {
			refusal.Message += classTypeNote(trait.Properties["classType"], class, lctx)
		}
		return oam.LoweringResult{}, err
	}
	redirect, redirectWritten := boolProp(props, "httpsRedirect")
	if !redirectWritten {
		redirect = true
	}
	path := exposePath(props)
	target := redirectTarget(trait.Properties)
	if err := checkClassRedirect(class, target, path, hosts, component); err != nil {
		return oam.LoweringResult{}, err
	}
	strip := stripsPath(props)
	if err := checkClassStripPath(class, strip, component); err != nil {
		return oam.LoweringResult{}, err
	}
	for _, key := range exposeConsumedByRule {
		delete(props, key)
	}

	var emitted oam.Trait
	if class.Type == gatewayClassType {
		// An Ingress has the ClusterIssuer's zones beside it, so exposeIngress
		// reports for itself.
		if len(hosts) > 0 && len(class.Hostnames) == 0 {
			lctx.Warnf("the class %q states no hostnames, so host names are not checked", class.Name)
		}
		reportNoHostName(class, hosts, lctx.Warnf)
		// Beside certificateSecret only a null secretName is left (ownSecret), and
		// a null writes none.
		if _, written := trait.Properties["secretName"]; written && own == "" {
			return refuseExpose(component, "secretName", fmt.Sprintf(
				"secretName is not used on the Gateway %q: the Gateway holds its certificates", class.Name))
		}
		if own != "" {
			return refuseExpose(component, "certificateSecret", fmt.Sprintf(
				"certificateSecret is not used on the Gateway %q: the Gateway holds its certificates; leave it out", class.Name))
		}
		if redirectWritten {
			lctx.Warnf("the listener of the Gateway %q decides the redirect, so httpsRedirect says nothing", class.Name)
		}
		// hostnames shorthand: HTTPRouteHandler declares rules required, so one
		// rule stands for them, match-all where no path is written. hostnames is
		// kept, as a route matches its hostnames at the route level.
		if len(hostnameList(props)) > 0 {
			if _, hasRules := props["rules"]; !hasRules {
				rule := map[string]any{}
				if path != "" {
					rule["matches"] = []any{map[string]any{"path": map[string]any{"type": "PathPrefix", "value": path}}}
				}
				if strip {
					rule["filters"] = []any{stripFilter()}
				}
				if target != "" {
					rule["filters"] = []any{redirectFilter(target)}
					// Written empty, so that no Service is filled in.
					rule["backendRefs"] = []any{}
				}
				props["rules"] = []any{rule}
			}
		}
		emitted = oam.Trait{Type: "httproute", Properties: props}
		if err := emitted.RenderReserved(platformClassProperty, synthesizeParentRef(class.Name, class.Namespace)); err != nil {
			return oam.LoweringResult{}, errors.Wrap(err, "expose trait")
		}
		if target != "" {
			if err := emitted.RenderReserved(platformRedirectProperty, target); err != nil {
				return oam.LoweringResult{}, errors.Wrap(err, "expose trait")
			}
		}
	} else {
		built, err := exposeIngress(props, path, target, own, trait, class, hosts, groups, redirect, redirectWritten, component, lctx)
		if err != nil {
			return oam.LoweringResult{}, err
		}
		emitted = built
	}
	// The route is named after the component, with the trait's `name` after it.
	// A name no object can carry is left to the emitted trait's handler, which
	// refuses it.
	if name, named := trait.Properties["name"].(string); !named {
		emitted.SetObjectName(component)
	} else if whole, err := oam.GeneratedName(component, name); err == nil {
		emitted.SetObjectName(whole)
	}

	switch {
	case target != "":
		// Nothing reaches the component through a route that only redirects.
	case len(class.TrafficFrom) == 0:
		lctx.Warnf("the class %q states no trafficFrom, so the trait adds no NetworkPolicy rule for its traffic", class.Name)
	default:
		if err := emitted.RenderReserved("networkPolicy", map[string]any{"trafficSources": trafficSources(class.TrafficFrom)}); err != nil {
			return oam.LoweringResult{}, errors.Wrap(err, "expose trait")
		}
	}
	return oam.LoweringResult{Traits: []oam.Trait{emitted}}, nil
}

// exposeIngress builds the ingress trait of an exposure on an IngressClass from
// props, the authored properties without those the rule consumes. path is the
// path prefix written, "" for none, target the redirectTo, "" for none, own the
// certificateSecret, "" for none, and hosts are all the host names written.
func exposeIngress(props map[string]any, path, target, own string, trait *oam.Trait, class oam.ClusterClass, hosts, groups []string,
	redirect, redirectWritten bool, component string, lctx oam.LoweringContext,
) (oam.Trait, error) {
	refuse := func(field, message string) (oam.Trait, error) {
		_, err := refuseExpose(component, field, message)
		return oam.Trait{}, err
	}
	// hostnames shorthand: one rule per host (path "/", where none is written,
	// and the component service port are defaulted by IngressHandler). hostnames
	// is no IngressHandler input.
	if shorthand := hostnameList(props); len(shorthand) > 0 {
		if _, hasRules := props["rules"]; !hasRules {
			pathType := "Prefix"
			if redirectsHost(target) {
				path, pathType = wholeHostPath, "ImplementationSpecific"
			}
			props["rules"] = expandHostnamesToIngressRules(shorthand, path, pathType)
		}
	}
	delete(props, "hostnames")
	authored, _ := props["annotations"].(map[string]any)
	// A certificate covers the hosts the Ingress routes: where both rules and
	// hostnames are written, the rules drive routing.
	routed := uniqueStrings(ruleHosts(props))
	// A Secret the author made needs no issuer, whatever the profile lists, and
	// no more do hosts whose certificate the class's controller holds. A server
	// alias is a host the Ingress answers for too.
	held := own == "" && certificateCovers(class.CertificateHostnames, routed) &&
		certificateCoversAliases(class.CertificateHostnames, authored[serverAliasAnnotation])
	// Present but wrong-typed or empty is an error, not a fallback to
	// <component>-tls, which would collide. Where the certificate is held,
	// secretName is refused whatever it says, below.
	var secretName string
	if raw, present := trait.Properties["secretName"]; present && own == "" && !held {
		s, ok := raw.(string)
		if !ok || s == "" {
			return refuse("secretName", "secretName must be a non-empty string")
		}
		if err := checkAuthoredObjectName("secretName", "the managed TLS Secret", s); err != nil {
			return refuse("secretName", err.Error())
		}
		secretName = s
	}
	platform := &exposeAnnotations{component: component, authored: authored}
	var issuer oam.ClusterClass
	var signed bool
	if own == "" && !held {
		var err error
		if issuer, signed, err = exposeIssuer(class, hosts, component, lctx); err != nil {
			return oam.Trait{}, err
		}
	}
	// The hosts are judged by the class's hostnames and by the issuer's zones;
	// issuer is the zero value where none signs.
	if len(routed) > 0 && len(class.Hostnames) == 0 && len(issuer.Zones) == 0 {
		why := " and no ClusterIssuer signs"
		switch {
		case own != "", held:
			why = ""
		case signed:
			why = fmt.Sprintf(" and the ClusterIssuer %q no zones", issuer.Name)
		}
		lctx.Warnf("the class %q states no hostnames%s, so host names are not checked", class.Name, why)
	}
	var managed map[string]any
	switch {
	case own != "":
		if len(routed) == 0 {
			// Without `rules` the hostnames are the routed hosts, and an expose
			// with neither is refused before this.
			return refuse("certificateSecret", "certificateSecret needs a host, and `rules` names none: name one in a rule's `host`, or leave `rules` out and use `hostnames`")
		}
		for _, k := range slices.Sorted(maps.Keys(authored)) {
			if isCertManagerAnnotation(k) && !oam.IsNullValue(authored[k]) {
				why := "no cert-manager annotation is taken beside a Secret of your own"
				if startsCertificate(k, authored[k]) {
					why = "cert-manager can write its certificate into your Secret"
				}
				return refuse("annotations."+k, fmt.Sprintf("annotation %s cannot stand beside certificateSecret: %s; remove %s", k, why, k))
			}
		}
		// The Secret exists already, so its name is used as written: an entry of
		// the ingress trait's own tls, never the managed one, which launcher
		// names and may share between Ingresses.
		props["tls"] = []any{ingressTLSEntry(routed, own)}
	case held:
		if _, written := trait.Properties["secretName"]; written {
			return refuse("secretName", fmt.Sprintf("secretName is not used here: the controller of the class %q holds the certificate "+
				"of these hosts, so there is no Secret to name; leave it out", class.Name))
		}
		for _, k := range slices.Sorted(maps.Keys(authored)) {
			if isCertManagerAnnotation(k) && !oam.IsNullValue(authored[k]) {
				return refuse("annotations."+k, fmt.Sprintf("annotation %s cannot stand where the controller of the class %q holds the certificate: "+
					"the TLS entry names no Secret, so cert-manager can write none; remove %s, or, for a certificate of your own, "+
					"write certificateSecret and remove it", k, class.Name, k))
			}
		}
		// An entry without a Secret, on which the controller serves its own
		// certificate: the ingress trait's tls, as above.
		props["tls"] = []any{ingressTLSEntry(routed, "")}
	case signed:
		if err := platform.set(clusterIssuerAnnotation, issuer.Name, "the ClusterIssuer class of the Cluster Profile"); err != nil {
			return oam.Trait{}, err
		}
		if len(routed) > 0 {
			managed = ingressTLSEntry(routed, secretName)
			// The entry lists the rule hosts, and an alias is a name beside them.
			// cert-manager adds the names of alt-names to the certificate, split
			// as it splits them.
			names := slices.Clone(routed)
			if altNames := authored["cert-manager.io/alt-names"]; !oam.IsNullValue(altNames) {
				for name := range strings.SplitSeq(fmt.Sprintf("%v", altNames), ",") {
					names = append(names, strings.TrimSpace(name))
				}
			}
			if !certificateCoversAliases(names, authored[serverAliasAnnotation]) {
				lctx.Warnf("a certificate for this route's host names does not cover a name of annotation %s: "+
					"write a host name the certificate must hold in `hostnames`, or, where `rules` is written, in a rule's `host`",
					serverAliasAnnotation)
			}
		}
	case secretName != "":
		emitted, err := refuse("secretName", "secretName requires platform-managed TLS: no ClusterIssuer class signs for this route; "+
			"for a Secret you made, write certificateSecret")
		return emitted, oam.NewMissingClassError([]string{issuerClassType}, issuerAlias(class, lctx), err)
	default:
		lctx.Warnf("no ClusterIssuer class signs for this route, so the Ingress serves plain HTTP")
	}
	hasTLS := managed != nil || own != "" || held
	switch {
	case !hasTLS:
		if redirectWritten {
			lctx.Warnf("the Ingress has no TLS, so httpsRedirect says nothing")
		}
	case class.Controller != oam.IngressControllerNginx:
		lctx.Warnf("the IngressClass %q names no controller, so %s; if the class runs %s, state controller: %s on it",
			class.Name, redirectNotWritten(redirect, redirectWritten), oam.IngressControllerNginx, oam.IngressControllerNginx)
	default:
		for _, key := range []string{sslRedirectAnnotation, forceSSLRedirectAnnotation} {
			if err := platform.set(key, strconv.FormatBool(redirect), "the httpsRedirect property"); err != nil {
				return oam.Trait{}, err
			}
		}
	}
	if len(groups) > 0 {
		if err := setAuthAnnotations(class.Auth, groups, platform); err != nil {
			return oam.Trait{}, err
		}
	}
	// A redirect has its hostnames, and no rules beside them (checkRedirectTo).
	if target != "" {
		if err := setRedirectAnnotation(platform, target, routed[0], hasTLS, redirect); err != nil {
			return oam.Trait{}, err
		}
	}
	// The path of the Ingress becomes a pattern that captures what follows it,
	// and the rewrite sends that alone (writePathPatterns).
	strip := stripsPath(trait.Properties)
	if strip {
		if err := platform.set(ingressnginx.RewriteTargetAnnotation, ingressnginx.StripRewriteTarget, "the stripPath property"); err != nil {
			return oam.Trait{}, err
		}
	}
	if redirectsHost(target) {
		for _, host := range routed {
			lctx.Warnf("the IngressClass %q redirects host name %q with a pattern, which makes ingress-nginx read every path "+
				"of that host name as a pattern, those of other applications too", class.Name, host)
		}
	}

	emitted := oam.Trait{Type: "ingress", Properties: props}
	if err := emitted.RenderReserved(platformClassProperty, map[string]any{"name": class.Name}); err != nil {
		return oam.Trait{}, errors.Wrap(err, "expose trait")
	}
	if target != "" {
		if err := emitted.RenderReserved(platformRedirectProperty, target); err != nil {
			return oam.Trait{}, errors.Wrap(err, "expose trait")
		}
	}
	if strip {
		if err := emitted.RenderReserved(platformStripPathProperty, true); err != nil {
			return oam.Trait{}, errors.Wrap(err, "expose trait")
		}
	}
	if len(platform.written) > 0 {
		// Recorded as rendered, so the ingress trait's D3 check accepts the
		// reserved key whether or not the engine marks this rule's output
		// synthesized.
		if err := emitted.RenderReserved(platformAnnotationsProperty, platform.written); err != nil {
			return oam.Trait{}, errors.Wrap(err, "expose trait")
		}
	}
	if managed != nil {
		// The managed TLS entry reaches the ingress trait on the same guarded
		// channel: its handler resolves the Secret's name (NameRoleTLSSecret).
		if err := emitted.RenderReserved(managedTLSProperty, managed); err != nil {
			return oam.Trait{}, errors.Wrap(err, "expose trait")
		}
	}
	return emitted, nil
}

// issuerAlias is the alias the ClusterIssuer of an Ingress on class is asked
// for: the written one, else the one alias the class serves.
func issuerAlias(class oam.ClusterClass, lctx oam.LoweringContext) string {
	alias := lctx.TraitAlias("class")
	if alias == "" && len(class.Serves) == 1 {
		alias = class.Serves[0]
	}
	return alias
}

// checkExposeHost holds one written host to the form of a name. field is the
// property the refusal names and at the entry of it. A value that is no string,
// or "", is not judged here.
func checkExposeHost(component, field, at string, value any) error {
	host, ok := value.(string)
	if !ok || host == "" {
		return nil
	}
	if err := hostname.Check(host, true, false); err != nil {
		_, refusal := refuseExpose(component, field, at+": "+err.Error())
		return refusal
	}
	return nil
}

// ownSecret is the TLS Secret the author made, from certificateSecret, "" where
// none is written; a null writes none.
func ownSecret(props map[string]any, component string) (string, error) {
	raw := props["certificateSecret"]
	if oam.IsNullValue(raw) {
		return "", nil
	}
	refuse := func(message string) (string, error) {
		_, err := refuseExpose(component, "certificateSecret", message)
		return "", err
	}
	name, ok := raw.(string)
	if !ok || name == "" {
		return refuse("certificateSecret must be a non-empty string: name a TLS Secret, or leave it out")
	}
	if err := checkAuthoredObjectName("certificateSecret", "the TLS Secret", name); err != nil {
		return refuse(err.Error())
	}
	if !oam.IsNullValue(props["secretName"]) {
		return refuse("certificateSecret and secretName are not written together: leave one out (certificateSecret names a Secret you made)")
	}
	return name, nil
}

// exposeIssuer resolves the ClusterIssuer of an Ingress on class, under
// issuerAlias, and holds the written hosts to its zones. It is false where no
// class signs: the profile lists no ClusterIssuer, or has no default for an
// alias that may fall back.
func exposeIssuer(class oam.ClusterClass, hosts []string, component string, lctx oam.LoweringContext) (oam.ClusterClass, bool, error) {
	issuer, found, err := lctx.ResolveClass("issuer", []string{issuerClassType}, issuerAlias(class, lctx))
	if err != nil {
		// The help keeps "expose trait:" out of what a person is shown under
		// the name of the trait.
		return oam.ClusterClass{}, false, errors.Wrap(errors.WithHelp(err, errors.Help{}), "expose trait")
	}
	if !found {
		return oam.ClusterClass{}, false, nil
	}
	for _, host := range hosts {
		if accepted, _ := issuer.ProvesHost(host); !accepted {
			zones := " (zones: " + strings.Join(issuer.Zones, ", ") + ")"
			_, err := refuseExpose(component, "hostnames", fmt.Sprintf(
				"host %q is in no zone of the ClusterIssuer %q%s", host, issuer.Name, zones))
			repair := fmt.Sprintf("use a host below. Where the package makes the host with platform.domain, add hostnames to the %s %q in the cluster profile.",
				classKindName(class), class.Name)
			// Beside a wildcard of the class, platform.domain takes a new one
			// only where `preferred` names it.
			if slices.ContainsFunc(class.Hostnames, func(h string) bool { return strings.HasPrefix(h, "*.") }) {
				repair = strings.TrimSuffix(repair, ".") + ", and name the new wildcard in its `preferred`."
			}
			usable := usableHosts(class.Hostnames, issuer.Zones)
			if len(usable) == 0 {
				repair = noUsableHost(class, issuer)
			}
			return oam.ClusterClass{}, false, errors.WithHelp(err, errors.Help{
				Inline:    zones,
				Repair:    repair,
				ListLabel: "hosts you can use",
				Items:     usable,
			})
		}
	}
	return issuer, true, nil
}

// classKindName is the kind of class without its group and version.
func classKindName(class oam.ClusterClass) string {
	return class.Type[strings.LastIndex(class.Type, "/")+1:]
}

// usableHosts is what both the hostnames of a class and the zones of its issuer
// take, in words; a list that states nothing takes every name.
func usableHosts(hostnames, zones []string) []string {
	if len(hostnames) == 0 {
		hostnames = []string{"*"}
	}
	var usable []string
	add := func(text string) {
		if !slices.Contains(usable, text) {
			usable = append(usable, text)
		}
	}
	within := func(name, zone string) bool {
		name, zone = strings.ToLower(name), strings.ToLower(zone)
		return name == zone || strings.HasSuffix(name, "."+zone)
	}
	for _, name := range hostnames {
		suffix, wildcard := strings.CutPrefix(name, "*.")
		if len(zones) == 0 {
			switch {
			case name == "*":
				add("any name")
			case wildcard:
				add("any name under " + suffix)
			default:
				add(name)
			}
			continue
		}
		for _, zone := range zones {
			switch {
			case name == "*":
				add(zone + ", and any name under it")
			case wildcard && within(suffix, zone):
				add("any name under " + suffix)
			case wildcard && within(zone, suffix):
				add(zone + ", and any name under it")
			case !wildcard && within(name, zone):
				add(name)
			}
		}
	}
	return usable
}

// noUsableHost is the repair where no host passes both lists. Both state
// something then: a list that states nothing takes every name (usableHosts).
func noUsableHost(class, issuer oam.ClusterClass) string {
	return fmt.Sprintf("no host passes both the hostnames of the %s %q (%s) and the zones of the ClusterIssuer %q (%s): change one of them in the cluster profile.",
		classKindName(class), class.Name, strings.Join(class.Hostnames, ", "), issuer.Name, strings.Join(issuer.Zones, ", "))
}

// startsCertificate reports whether cert-manager, as it comes, asks for a
// certificate for an Ingress on this annotation: an issuer it names, or a true
// tls-acme. The value is read as the ingress trait renders it.
func startsCertificate(key string, value any) bool {
	text := fmt.Sprintf("%v", value)
	switch key {
	case "cert-manager.io/issuer", "cert-manager.io/cluster-issuer":
		return text != ""
	case "kubernetes.io/tls-acme":
		on, err := strconv.ParseBool(text)
		return err == nil && on
	}
	return false
}

// checkClassHosts holds hosts to the hostnames of class; a class that states
// none accepts every host. issuer, where one is given, narrows what a refusal
// offers to the hosts its zones hold.
func checkClassHosts(class, issuer oam.ClusterClass, hosts []string, component string) error {
	for _, host := range hosts {
		if accepted, _ := class.AcceptsHost(host); !accepted {
			hostnames := " (hostnames: " + strings.Join(class.Hostnames, ", ") + ")"
			_, err := refuseExpose(component, "hostnames", fmt.Sprintf(
				"host %q is not one the class %q accepts%s", host, class.Name, hostnames))
			also := fmt.Sprintf("add this one to the hostnames of the %s %q", classKindName(class), class.Name)
			// A host the issuer refuses is not repaired by the class alone. A
			// zone is written without the "*." of a wildcard.
			if proved, _ := issuer.ProvesHost(host); !proved {
				zone := "to"
				if parent, wildcard := strings.CutPrefix(host, "*."); wildcard {
					zone = strconv.Quote(parent) + " to"
				}
				also += fmt.Sprintf(" and %s the zones of the ClusterIssuer %q", zone, issuer.Name)
			}
			repair := "use a host below, or " + also + " in the cluster profile."
			usable := usableHosts(class.Hostnames, issuer.Zones)
			if len(usable) == 0 {
				repair = noUsableHost(class, issuer)
			}
			return errors.WithHelp(err, errors.Help{
				Inline:    hostnames,
				Repair:    repair,
				ListLabel: "hosts you can use",
				Items:     usable,
			})
		}
	}
	return nil
}

func refuseExpose(component, field, message string) (oam.LoweringResult, error) {
	return oam.LoweringResult{}, &errors.ValidationError{Field: field, Component: component, Message: message}
}

// trafficSources is a class's trafficFrom as the networkPolicy.trafficSources
// value of a routing trait.
func trafficSources(from []oam.ClusterTrafficSource) []any {
	sources := make([]any, len(from))
	for i, s := range from {
		if s.CiliumEntity != "" {
			sources[i] = map[string]any{"ciliumEntity": s.CiliumEntity}
			continue
		}
		source := map[string]any{"namespace": s.Namespace}
		if s.PodSelector != nil {
			labels := make(map[string]any, len(s.PodSelector.MatchLabels))
			for key, value := range s.PodSelector.MatchLabels {
				labels[key] = value
			}
			source["podSelector"] = map[string]any{"matchLabels": labels}
		}
		sources[i] = source
	}
	return sources
}

// checkExposeValues refuses, at any depth, a value of a Go type that a decoded
// document does not have: a library caller may write one, which the checks would
// pass over and the emitted trait's handler would still render. It also refuses
// a property the checks read in another kind, and a blank host or group name.
func checkExposeValues(props map[string]any, component string) error {
	refuse := func(field, message string) error {
		_, err := refuseExpose(component, field, message)
		return err
	}
	for _, key := range slices.Sorted(maps.Keys(props)) {
		// `rules` is read as the two routing traits read it, which names a
		// value by its path and stops one that contains itself.
		if key == "rules" {
			if _, err := authoredRules(props[key]); err != nil {
				return refuse(key, err.Error())
			}
			continue
		}
		if path, value, found := undecodedValue(key, props[key]); found {
			return refuse(key, fmt.Sprintf("%s holds a %T, which a decoded document does not have", path, value))
		}
	}
	named := func(entry any) bool {
		name, ok := entry.(string)
		return ok && strings.TrimSpace(name) != ""
	}
	for _, key := range []string{"rules", "hostnames"} {
		value := props[key]
		if oam.IsNullValue(value) {
			continue
		}
		list, ok := value.([]any)
		if !ok {
			return refuse(key, key+" must be a list")
		}
		for i, entry := range list {
			if key == "hostnames" {
				if !named(entry) {
					return refuse(key, fmt.Sprintf("hostnames[%d]: every entry must be a host name", i))
				}
				continue
			}
			rule, ok := entry.(map[string]any)
			if !ok {
				return refuse(key, "rules must be a list of objects")
			}
			if host, ok := rule["host"]; ok && !oam.IsNullValue(host) {
				if _, ok := host.(string); !ok {
					return refuse(key, "rules: a host must be a string")
				}
			}
		}
	}
	if value := props["path"]; !oam.IsNullValue(value) {
		path, ok := value.(string)
		if !ok {
			return refuse("path", "path must be a string")
		}
		if why := refusedPath("path", path); why != "" {
			return refuse("path", why)
		}
		if exposePath(props) != "" {
			if !oam.IsNullValue(props["rules"]) {
				return refuse("path", "path and rules are not written together: write the path in the rules, or leave `rules` out and name the hosts in `hostnames`")
			}
			if len(hostnameList(props)) == 0 {
				return refuse("path", "path needs hostnames: the route takes that path of each of them")
			}
		}
	}
	// A list that is null or empty is refused where the groups are read.
	if groups, ok := props["allowedGroups"].([]any); ok && slices.ContainsFunc(groups, func(g any) bool { return !named(g) }) {
		return refuse("allowedGroups", "allowedGroups: every entry must be a group name")
	}
	if value := props["annotations"]; !oam.IsNullValue(value) {
		if _, ok := value.(map[string]any); !ok {
			return refuse("annotations", "annotations must be an object")
		}
	}
	if value := props["httpsRedirect"]; !oam.IsNullValue(value) {
		if _, ok := value.(bool); !ok {
			return refuse("httpsRedirect", "httpsRedirect must be true or false")
		}
	}
	if err := checkStripPath(props, component); err != nil {
		return err
	}
	return checkRedirectTo(props, component)
}

// undecodedValue returns the first value at or under path, in sorted order, whose
// Go type no decoded document has, with its own path. A null is absent, and a
// number is one of any built-in number kind.
func undecodedValue(path string, value any) (string, any, bool) {
	if oam.IsNullValue(value) {
		return "", nil, false
	}
	switch v := value.(type) {
	case string, bool, float32, float64,
		int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64:
	case []any:
		for i, item := range v {
			if at, bad, found := undecodedValue(fmt.Sprintf("%s[%d]", path, i), item); found {
				return at, bad, true
			}
		}
	case map[string]any:
		for _, key := range slices.Sorted(maps.Keys(v)) {
			if at, bad, found := undecodedValue(path+"."+key, v[key]); found {
				return at, bad, true
			}
		}
	default:
		return path, value, true
	}
	return "", nil, false
}

// checkRuleKeys refuses a key of a rule that the trait the class calls for does
// not read, as that trait's schema of a rule lists them: a `host` or `paths`
// dropped on a Gateway would open more than the author wrote.
func checkRuleKeys(props map[string]any, class oam.ClusterClass, component string) error {
	var handler oam.PropertySchemaProvider = &IngressHandler{}
	kind := "IngressClass"
	if class.Type == gatewayClassType {
		handler, kind = &HTTPRouteHandler{}, "Gateway"
	}
	read := handler.PropertySchema()["rules"].Items.Properties
	rules, _ := props["rules"].([]any)
	for _, entry := range rules {
		rule, _ := entry.(map[string]any)
		for _, key := range slices.Sorted(maps.Keys(rule)) {
			if _, ok := read[key]; ok || oam.IsNullValue(rule[key]) {
				continue
			}
			_, err := refuseExpose(component, "rules", fmt.Sprintf(
				"rules: the class %q is a %s, whose rules take %s and not %q; `hostnames` is the form that builds on both kinds of class",
				class.Name, kind, strings.Join(slices.Sorted(maps.Keys(read)), ", "), key))
			return err
		}
	}
	return nil
}

// ruleHosts extracts the host of every entry in the ingress-style rules[] property.
func ruleHosts(props map[string]any) []string {
	var hosts []string
	if rawRules, ok := props["rules"].([]any); ok {
		for _, r := range rawRules {
			if rm, ok := r.(map[string]any); ok {
				if host, ok := rm["host"].(string); ok && host != "" {
					hosts = append(hosts, host)
				}
			}
		}
	}
	return hosts
}

// hostnameList extracts the gateway-style hostnames[] property.
func hostnameList(props map[string]any) []string {
	var hosts []string
	if raw, ok := props["hostnames"].([]any); ok {
		for _, h := range raw {
			if s, ok := h.(string); ok && s != "" {
				hosts = append(hosts, s)
			}
		}
	}
	return hosts
}

// exposeAnnotations collects the annotations the expose rule writes on the
// Ingress itself: the cert-manager cluster-issuer, the nginx ssl-redirect pair
// and the nginx external-auth three, each from the Cluster Profile's classes or
// from a typed property of the trait. They reach the emitted ingress trait as
// its platformAnnotations, apart from the authored annotations, so the check of
// the consumer's reserved metadata keys tells them from what an author wrote
// (go-kure/launcher#790).
type exposeAnnotations struct {
	component string
	// authored is the trait's own annotations property. It is read, never
	// written: the map is the authored trait's.
	authored map[string]any
	// written holds what the rule writes, nil while it has written nothing.
	written map[string]any
}

// set records key: value as an annotation the rule writes; source names what it
// writes it from. The rule's value is authoritative: an authored annotation of
// the same key holding another value is refused, naming both, and never
// overridden silently. One holding the same value says the same thing and
// stays.
func (a *exposeAnnotations) set(key, value, source string) error {
	if existing, ok := a.authored[key]; ok && !oam.IsNullValue(existing) {
		// Compared as the ingress trait reads an authored value.
		if got := fmt.Sprintf("%v", existing); got != value {
			return &errors.ValidationError{
				Field:     "annotations." + key,
				Value:     got,
				Component: a.component,
				Message: fmt.Sprintf("annotation %s is platform-managed by the expose trait and cannot be overridden: "+
					"the trait writes %q from %s; remove the annotation", key, value, source),
			}
		}
	}
	if a.written == nil {
		a.written = map[string]any{}
	}
	a.written[key] = value
	return nil
}

// expandHostnamesToIngressRules turns the hostnames shorthand into ingress rules,
// one host per rule with a single path object: path, compared as pathType, or an
// empty object for "". IngressHandler defaults the path to "/" and the backend
// port to the component service port.
func expandHostnamesToIngressRules(hostnames []string, path, pathType string) []any {
	rules := make([]any, len(hostnames))
	for i, h := range hostnames {
		entry := map[string]any{}
		if path != "" {
			entry["path"], entry["pathType"] = path, pathType
		}
		rules[i] = map[string]any{
			"host":  h,
			"paths": []any{entry},
		}
	}
	return rules
}

// exposePathForm is what a `path` may hold: what ingress-nginx takes of an
// Ingress path, all of which the Gateway API takes too.
var exposePathForm = regexp.MustCompile(`^/[A-Za-z0-9._/-]*$`)

// maxExposePath is the longest path the Gateway API takes.
const maxExposePath = 1024

// refusedPath returns why path, the value of property, is no path prefix, ""
// where it is one.
func refusedPath(property, path string) string {
	switch {
	case len(path) > maxExposePath:
		return fmt.Sprintf("%s is %d characters long, and at most %d are taken", property, len(path), maxExposePath)
	case !exposePathForm.MatchString(path):
		return fmt.Sprintf("%s %q: a path starts with \"/\" and holds letters, digits, \".\", \"_\", \"-\" and \"/\" only", property, path)
	case strings.Contains(path, "//") || slices.ContainsFunc(strings.Split(path, "/"), func(s string) bool { return s == "." || s == ".." }):
		return fmt.Sprintf("%s %q: a path holds no \"//\", \".\" or \"..\" segment", property, path)
	case path != "/" && strings.HasSuffix(path, "/"):
		return fmt.Sprintf("%s %q: a path prefix takes no \"/\" at its end; write %q", property, path, strings.TrimSuffix(path, "/"))
	}
	return ""
}

// exposePath returns the path prefix the trait is written with, "" for none:
// "/" takes every request, as no `path` does.
func exposePath(props map[string]any) string {
	if path, _ := props["path"].(string); path != "/" {
		return path
	}
	return ""
}

// boolProp reads a boolean property; ok is false when absent or not a bool.
func boolProp(props map[string]any, key string) (val, ok bool) {
	val, ok = props[key].(bool)
	return val, ok
}

// keptInQuery writes back the two characters of a group name that
// url.QueryEscape escapes and a query holds as written. A "%" of the name itself
// is "%25" by then, so it is not read as one of these.
var keptInQuery = strings.NewReplacer("%3A", ":", "%2F", "/")

// redirectNotWritten says what becomes of httpsRedirect on an Ingress with TLS
// under a class that names no controller.
func redirectNotWritten(redirect, written bool) string {
	switch {
	case !written:
		return "launcher writes no HTTPS redirect annotation and the controller decides"
	case redirect:
		return "httpsRedirect: true is not written and the controller decides"
	}
	return "httpsRedirect: false is not written and the controller may still send plain HTTP to HTTPS (ingress-nginx does by default)"
}

// setAuthAnnotations writes the nginx external-auth annotations of a route that
// allows groups, from the class's sign-in. The typed values are authoritative: a
// raw annotation of the same key with another value is refused
// (exposeAnnotations.set).
func setAuthAnnotations(auth *oam.ClusterAuth, groups []string, platform *exposeAnnotations) error {
	// Each name is escaped, so the sign-in reads it as written: "+" and "&"
	// would otherwise change it or the query. ":" and "/" change neither, and
	// ingress-nginx refuses a "%" while its annotation check is on, so they stay
	// as written.
	escaped := make([]string, len(groups))
	for i, g := range groups {
		escaped[i] = keptInQuery.Replace(url.QueryEscape(g))
	}
	if err := platform.set(authURLAnnotation, auth.URL+"?allowed_groups="+strings.Join(escaped, ","),
		"its allowedGroups property and the class's auth.url"); err != nil {
		return err
	}
	if auth.SigninURL != "" {
		if err := platform.set(authSigninAnnotation, auth.SigninURL, "the class's auth.signinURL"); err != nil {
			return err
		}
	}
	if len(auth.ResponseHeaders) > 0 {
		return platform.set(authResponseHeadersAnnotation, strings.Join(auth.ResponseHeaders, ","), "the class's auth.responseHeaders")
	}
	return nil
}

// stringList converts an OAM array value ([]any of strings) to []string, preserving
// order and dropping empty entries.
func stringList(v any) []string {
	raw, ok := v.([]any)
	if !ok {
		return nil
	}
	out := make([]string, 0, len(raw))
	for _, e := range raw {
		if s, ok := e.(string); ok && s != "" {
			out = append(out, s)
		}
	}
	return out
}

// certificateCovers says whether a certificate for names covers every host, and
// false where there is no host. A "*." wildcard covers one label, unlike a
// listener's (ClusterClass.AcceptsHost): "*.example.com" covers a.example.com,
// not a.b.example.com and not example.com. A wildcard host is covered by the same
// wildcard. Case does not count.
func certificateCovers(names, hosts []string) bool {
	covered := func(host string) bool {
		return slices.ContainsFunc(names, func(name string) bool {
			if strings.EqualFold(name, host) {
				return true
			}
			suffix, wildcard := strings.CutPrefix(strings.ToLower(name), "*")
			label, below := strings.CutSuffix(strings.ToLower(host), suffix)
			return wildcard && below && label != "" && !strings.Contains(label, ".")
		})
	}
	return len(hosts) > 0 && !slices.ContainsFunc(hosts, func(host string) bool { return !covered(host) })
}

// certificateCoversAliases says whether a certificate for names covers every
// name of a server-alias annotation, value nil where none is written. nginx
// matches a wildcard ("*.x", ".x", "x.*") at any depth and reads "~…" as a
// regular expression; launcher evaluates neither, so such a name counts as not
// covered. Nor is an IP address, in any spelling Kubernetes reads as one: a
// wildcard stands for a DNS label.
func certificateCoversAliases(names []string, value any) bool {
	if oam.IsNullValue(value) {
		return true
	}
	for name := range strings.SplitSeq(fmt.Sprintf("%v", value), ",") {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		if strings.ContainsAny(name, "*~") || strings.HasPrefix(name, ".") || len(validation.IsValidIPForLegacyField(nil, name, false, nil)) == 0 ||
			!certificateCovers(names, []string{name}) {
			return false
		}
	}
	return true
}

// ingressTLSEntry builds one TLS entry of an Ingress: hosts under the Secret
// secretName, which is left out where it is "". The entry is either the value of
// the ingress trait's managedTLS property, whose handler then resolves the name
// (managedTLSSecretName), or an entry of the trait's own tls.
func ingressTLSEntry(hosts []string, secretName string) map[string]any {
	anyHosts := make([]any, len(hosts))
	for i, h := range hosts {
		anyHosts[i] = h
	}
	managed := map[string]any{"hosts": anyHosts}
	if secretName != "" {
		managed["secretName"] = secretName
	}
	return managed
}
