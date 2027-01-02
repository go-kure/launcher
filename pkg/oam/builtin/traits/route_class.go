package traits

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/internal/hostname"
	"github.com/go-kure/launcher/pkg/oam"
)

// What the `ingress` and `httproute` traits share about their class
// (go-kure/launcher#2076). An authored trait writes an alias in `class`, or
// nothing, and the engine resolves it from the Cluster Profile. A lowering rule
// that already chose the class (`expose`) writes it as platformClass, so the
// engine resolves nothing for the trait it emits, and the rule's own checks and
// report lines are the only ones.

// platformClassProperty is the class a lowering rule chose: `name`, and
// `namespace` for a Gateway. It is platform-reserved, so an author cannot write
// it.
const platformClassProperty = "platformClass"

// The properties the routing traits no longer have, each with where its value is
// stated now. The handler refuses each, so that a caller who applies the trait
// without the document check is told too.
var (
	ingressRemoved = map[string]string{
		"ingressClassName":        exposeClassHint,
		"allowedHostnameWildcard": "state `hostnames` on the class under spec.classes of the Cluster Profile",
		"scope":                   routeScopeHint,
	}
	httpRouteRemoved = map[string]string{
		"gatewayName":      exposeClassHint,
		"gatewayNamespace": exposeClassHint,
		"scope":            routeScopeHint,
	}
)

const routeScopeHint = "write `name` to tell two traits of one component apart"

// refuseRemoved refuses a property of removed, the first in key order.
func refuseRemoved(props map[string]any, removed map[string]string, traitType string) error {
	for _, key := range slices.Sorted(maps.Keys(removed)) {
		if _, written := props[key]; written {
			return errors.Errorf("%s is not a property of the %s trait: %s", key, traitType, removed[key])
		}
	}
	return nil
}

// platformClassOf reads platformClass. Where it is written, `class` beside it is
// refused: one of the two would be dropped.
func platformClassOf(props map[string]any) (oam.ClusterClass, bool, error) {
	raw := props[platformClassProperty]
	if oam.IsNullValue(raw) {
		return oam.ClusterClass{}, false, nil
	}
	object, ok := raw.(map[string]any)
	if !ok {
		return oam.ClusterClass{}, false, errors.Errorf("%s: expected object, got %T", platformClassProperty, raw)
	}
	name, _ := object["name"].(string)
	if name == "" {
		return oam.ClusterClass{}, false, errors.Errorf("%s: required field 'name' missing or not a string", platformClassProperty)
	}
	if !oam.IsNullValue(props["class"]) {
		return oam.ClusterClass{}, false, errors.Errorf("`class` may not be written beside %s", platformClassProperty)
	}
	namespace, _ := object["namespace"].(string)
	return oam.ClusterClass{Name: name, Namespace: namespace}, true, nil
}

// withRouteClass returns the trait's properties with the class the engine
// resolved written as platformClass, and its trafficFrom as the network policy
// sources where no rule wrote any. It returns the properties as they are, and
// false, for a trait the engine resolved no class for.
func withRouteClass(trait *oam.Trait) (map[string]any, oam.ClusterClass, bool) {
	class, ok := trait.Class("class")
	if !ok {
		return trait.Properties, oam.ClusterClass{}, false
	}
	props := maps.Clone(trait.Properties)
	delete(props, "class")
	chosen := map[string]any{"name": class.Name}
	if class.Namespace != "" {
		chosen["namespace"] = class.Namespace
	}
	props[platformClassProperty] = chosen
	if oam.IsNullValue(props["networkPolicy"]) && len(class.TrafficFrom) > 0 {
		props["networkPolicy"] = map[string]any{"trafficSources": trafficSources(class.TrafficFrom)}
	}
	return props, class, true
}

// checkRouteClass holds the hosts of a route to the class it was given, and
// reports what the class leaves unchecked. props are the ones withRouteClass
// returned.
func checkRouteClass(trait *oam.Trait, props map[string]any, class oam.ClusterClass, hosts []string, component string) error {
	if err := checkClassHosts(class, oam.ClusterClass{}, hosts, component); err != nil {
		return err
	}
	if len(hosts) > 0 && len(class.Hostnames) == 0 {
		trait.Warnf("the class %q states no hostnames, so host names are not checked", class.Name)
	}
	reportNoHostName(class, hosts, trait.Warnf)
	if oam.IsNullValue(props["networkPolicy"]) {
		trait.Warnf("the class %q states no trafficFrom, so the trait adds no NetworkPolicy rule for its traffic", class.Name)
	}
	return nil
}

// acceptsEveryHost says whether the class restricts no host name: it states no
// hostnames, or "*". AcceptsHost("") does not answer this, as an empty entry
// matches "".
func acceptsEveryHost(class oam.ClusterClass) bool {
	return len(class.Hostnames) == 0 || slices.Contains(class.Hostnames, "*")
}

// reportNoHostName reports a Gateway route that names no host name on a class
// that restricts them: nothing holds it to them (go-kure/launcher#2131).
func reportNoHostName(class oam.ClusterClass, hosts []string, warnf func(string, ...any)) {
	if class.Type == gatewayClassType && len(hosts) == 0 && !acceptsEveryHost(class) {
		warnf("the class %q states hostnames (%s) and the route names none, so its host names are not limited to them",
			class.Name, strings.Join(class.Hostnames, ", "))
	}
}

// serverAliasAnnotation is the ingress-nginx annotation that adds host names to
// those an Ingress routes.
const serverAliasAnnotation = "nginx.ingress.kubernetes.io/server-alias"

// checkServerAliases holds each name of a server-alias value to the class's
// hostnames. The value is split as ingress-nginx v1.15.1 splits it
// (internal/ingress/annotations/alias): on commas, trimmed, empty names skipped.
// A pattern, a regular expression ("~…") or a trailing wildcard, is refused: it
// cannot be compared with hostnames, and a regular expression can end as one of
// them does. A class that accepts every host is not checked.
//
// A name of the value gets no check of its form, so a refusal prints it only
// where it has the form of a host name, a leading "." allowed, and else says
// which of the names it is.
func checkServerAliases(class oam.ClusterClass, value, component string) error {
	if acceptsEveryHost(class) {
		return nil
	}
	for i, name := range strings.Split(value, ",") {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		which := fmt.Sprintf("server name %d (counted from 1) of annotation %s", i+1, serverAliasAnnotation)
		if strings.HasPrefix(name, "~") || strings.HasSuffix(name, ".*") {
			_, err := refuseExpose(component, "annotations."+serverAliasAnnotation, fmt.Sprintf(
				"%s is a pattern, which cannot be compared with the host names of the class %q (hostnames: %s)",
				which, class.Name, strings.Join(class.Hostnames, ", ")))
			return err
		}
		hosts := []string{name}
		// nginx reads ".example.com" as example.com and *.example.com.
		if apex, dotted := strings.CutPrefix(name, "."); dotted {
			hosts = []string{apex, "*" + name}
		}
		if err := checkClassHosts(class, oam.ClusterClass{}, hosts, component); err != nil {
			var refusal *errors.ValidationError
			if errors.As(err, &refusal) {
				refusal.Field = "annotations." + serverAliasAnnotation
				if hostname.Check(strings.TrimPrefix(name, "."), true, false) != nil {
					refusal.Message = fmt.Sprintf("%s is not one the class %q accepts (hostnames: %s)",
						which, class.Name, strings.Join(class.Hostnames, ", "))
					// A value that is no host name cannot be added to the class.
					if _, help := errors.HelpOf(err); help != nil {
						help.Repair = "replace or remove that name in the annotation."
					}
					return err
				}
				refusal.Message += "; written in annotation " + serverAliasAnnotation
				if hosts[0] != name {
					refusal.Message += fmt.Sprintf(" as %q", name)
					// One entry stands for both names: where the class takes
					// neither, adding the refused one alone is no repair.
					apex, _ := class.AcceptsHost(hosts[0])
					wildcard, _ := class.AcceptsHost(hosts[1])
					if _, help := errors.HelpOf(err); help != nil {
						switch {
						case hostname.Check(hosts[1], true, false) != nil:
							// No class can list the wildcard of such a name.
							help.Repair = "replace or remove that name in the annotation."
						case !apex && !wildcard:
							help.Repair = fmt.Sprintf("use a host below, or add %q and %q to the hostnames of the %s %q in the cluster profile.",
								hosts[0], hosts[1], classKindName(class), class.Name)
						}
					}
				}
			}
			return err
		}
	}
	return nil
}

// UnsupportedFieldHint points a written property the ingress trait no longer
// has at where its value is stated now.
func (h *IngressHandler) UnsupportedFieldHint(key string) string { return ingressRemoved[key] }

// RequiredClass implements oam.TraitRequiredClass: an Ingress takes a class,
// unless a lowering rule chose it.
func (h *IngressHandler) RequiredClass(props map[string]any) string {
	if !oam.IsNullValue(props[platformClassProperty]) {
		return ""
	}
	return "class"
}

// UnsupportedFieldHint points a written property the httproute trait no longer
// has at where its value is stated now.
func (h *HTTPRouteHandler) UnsupportedFieldHint(key string) string { return httpRouteRemoved[key] }

// RequiredClass implements oam.TraitRequiredClass: an HTTPRoute takes a Gateway
// class, unless a lowering rule chose it or parentRefs names the Gateway. A
// parentRefs that is no list is left to Apply to refuse.
func (h *HTTPRouteHandler) RequiredClass(props map[string]any) string {
	if !oam.IsNullValue(props[platformClassProperty]) {
		return ""
	}
	if refs, err := authoredList(props, "parentRefs"); err != nil || len(refs) > 0 {
		return ""
	}
	return "class"
}

// RefusePackageBuild implements oam.PackageBuildRefuser: a package is built for
// no one cluster, so it takes no parentRefs, which name a Gateway of one.
func (h *HTTPRouteHandler) RefusePackageBuild(props map[string]any) error {
	refs, err := authoredList(props, "parentRefs")
	if err != nil || len(refs) == 0 {
		return err
	}
	return errors.New("parentRefs names a Gateway of one cluster: write `class`, or nothing for the Cluster Profile's default Gateway class")
}
