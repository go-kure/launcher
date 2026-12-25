package oam

import (
	"encoding/json"
	"maps"
	"slices"
	"strconv"

	"github.com/go-kure/kure/pkg/stack"
	networkingv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam/netpol"
)

// metricsPolicySuffix names the policy that lets the metrics collector in.
const metricsPolicySuffix = "-allow-metrics"

// metricsScraper is implemented by the config of a trait that has the cluster's
// metrics collector connect to a component's pods (`monitoring`). podLabels
// select the scraped pods, and are nil for a scrape of the component's Service.
// port is the pod port.
type metricsScraper interface {
	MetricsScrape() (component string, podLabels map[string]string, port intstr.IntOrString)
}

// networkPolicyWriter is implemented by the config of a NetworkPolicy, or a
// Cilium one, that an author wrote through a typed trait or component kind. A
// non-empty NetworkPolicyTarget names the one component whose pods the policy
// is read against.
type networkPolicyWriter interface {
	NetworkPolicyTarget() string
}

// metricsScrapes is what is scraped of one component.
type metricsScrapes struct {
	namespace string
	bundle    *stack.Bundle
	podLabels map[string]string
	ports     []intstr.IntOrString
}

// isolatingPolicy is one policy of the build that isolates pods for ingress.
type isolatingPolicy struct {
	name string
	// namespace is where it applies, "" for a cluster-wide one.
	namespace string
	// selector is nil where launcher does not judge which pods it selects (a
	// Cilium policy).
	selector *metav1.LabelSelector
	// target is networkPolicyWriter's, and synthesizedFor the component a
	// synthesized policy is for.
	target         string
	synthesized    bool
	synthesizedFor string
	sensitive      bool
}

type podSelection int

const (
	selectsNot podSelection = iota
	selectsSurely
	selectsUnknown
)

// selectsPods says whether selector selects pods known to carry labels: a label
// it asks for with another value rules them out, and one launcher does not know
// of them, or an expression, leaves it open.
func selectsPods(selector *metav1.LabelSelector, labels map[string]string) podSelection {
	if selector == nil {
		return selectsUnknown
	}
	result := selectsSurely
	for key, want := range selector.MatchLabels {
		got, known := labels[key]
		switch {
		case !known:
			result = selectsUnknown
		case got != want:
			return selectsNot
		}
	}
	if len(selector.MatchExpressions) > 0 {
		return selectsUnknown
	}
	return result
}

// synthesizeMetricsNetworkPolicies adds <component>-allow-metrics for each
// scraped component whose pods a NetworkPolicy of the build isolates for
// ingress: a policy of its own, from the profile's metrics.trafficFrom, on the
// scraped pod ports. It selects the scraped pods alone, so it isolates none that
// was not isolated. It is never written without a source, since an ingress rule
// with no peer admits everybody; a package build without one is refused.
// (go-kure/launcher#2077)
func (t *Transformer) synthesizeMetricsNetworkPolicies(ctx TransformContext, cluster *stack.Cluster, componentMap map[string]componentEntry, scope selectorScope, result *PolicyResult) error {
	if cluster == nil {
		return nil
	}
	var sources []netpol.TrafficSource
	if ctx.Metrics != nil {
		if err := validateTrafficSources("metrics.trafficFrom", ctx.Metrics.TrafficFrom); err != nil {
			return err
		}
		for _, s := range ctx.Metrics.TrafficFrom {
			source := netpol.TrafficSource{Namespace: s.Namespace}
			if s.PodSelector != nil {
				source.PodSelector = &metav1.LabelSelector{MatchLabels: maps.Clone(s.PodSelector.MatchLabels)}
			}
			sources = append(sources, source)
		}
	}
	unenforced := ctx.PackageBuild && ctx.NetworkPolicies == networkPoliciesUnenforced
	if len(sources) == 0 && (!ctx.PackageBuild || unenforced) {
		return nil
	}

	var apps []*stack.Application
	scrapes := map[string]*metricsScrapes{}
	walkBundles(cluster.Node, func(bundle *stack.Bundle) {
		for _, app := range bundle.Applications {
			apps = append(apps, groupMembers(app)...)
			scraper, ok := app.Config.(metricsScraper)
			if !ok {
				continue
			}
			component, podLabels, port := scraper.MetricsScrape()
			s := scrapes[component]
			if s == nil {
				s = &metricsScrapes{namespace: app.Namespace, bundle: bundle, podLabels: podLabels}
				scrapes[component] = s
			}
			// Port 0: a Service whose port launcher knows by name alone, which
			// only a caller's own component handler can build.
			if port != intstr.FromInt32(0) && !slices.Contains(s.ports, port) {
				s.ports = append(s.ports, port)
			}
		}
	})
	if len(scrapes) == 0 {
		return nil
	}
	walkLeafBundles(cluster.Node, func(bundle *stack.Bundle) {
		for _, app := range bundle.Applications {
			for component, s := range scrapes {
				if entry, ok := componentMap[component]; ok && entry.app == app {
					s.bundle = bundle
				}
			}
		}
	})

	written, err := writtenIsolatingPolicies(apps)
	if err != nil {
		return err
	}
	// Read only when no written policy settles a component: rendering can fetch.
	var rendered []isolatingPolicy
	renderedRead := false

	for _, component := range slices.Sorted(maps.Keys(scrapes)) {
		s := scrapes[component]
		entry, ok := componentMap[component]
		if !ok {
			continue
		}
		owner := authoredComponent(entry.component)
		selector, labels := scrapedPods(entry, owner, component, s.podLabels, scope)
		if selector == nil {
			continue
		}
		isolated, unknown := judgeIsolation(written, component, s.namespace, labels)
		if !isolated {
			if !renderedRead {
				if rendered, err = renderedIsolatingPolicies(apps); err != nil {
					return err
				}
				renderedRead = true
			}
			var other *isolatingPolicy
			isolated, other = judgeIsolation(rendered, component, s.namespace, labels)
			if unknown == nil {
				unknown = other
			}
		}
		name := ShortenNameWithSuffix(component, metricsPolicySuffix, ShortenLimitSubdomain)
		omit := func(reason string) {
			result.OmittedNetworkPolicies = append(result.OmittedNetworkPolicies, OmittedNetworkPolicy{Name: name, Component: owner, Reason: reason})
			if t.warnHandler != nil {
				t.warnHandler(name + " omitted: " + reason)
			}
		}
		switch {
		case isolated && len(sources) == 0:
			return errors.Errorf("component %s carries monitoring and its pods get a NetworkPolicy, but the profile has no metrics.trafficFrom: the policy would block scraping. Add metrics.trafficFrom to the profile.", owner)
		case isolated && len(s.ports) == 0:
			// Never an allowance without ports: it would open every one.
			if !unenforced {
				omit("launcher cannot tell the pod port the scrape targets; let the metrics collector in with a networkpolicy rule")
			}
		case isolated:
			s.bundle.Applications = append(s.bundle.Applications, stack.NewApplication(name, s.namespace, &backendIngressAllowPolicyConfig{
				ComponentName: component,
				PolicyName:    name,
				PodSelector:   selector,
				Rules:         []trafficRule{{Sources: sources, Ports: s.ports}},
			}))
		case unknown != nil && !unenforced:
			which := "a rendered NetworkPolicy"
			if !unknown.sensitive {
				which = "NetworkPolicy " + strconv.Quote(unknown.name)
			}
			remedy := "if it does, let the metrics collector in with a networkpolicy rule"
			if len(sources) == 0 {
				remedy = "the profile has no metrics.trafficFrom either; if it does, add one to the profile"
			}
			omit("launcher cannot tell whether " + which + " selects these pods; " + remedy)
		}
	}
	return nil
}

// groupMembers returns app, or the members of the sibling group it is.
func groupMembers(app *stack.Application) []*stack.Application {
	if group, ok := app.Config.(*siblingGroupConfig); ok {
		return group.members
	}
	return []*stack.Application{app}
}

// scrapedPods returns the selector of a component's scraped pods and the labels
// they are known to carry, nil when the scrape reaches no pods launcher can
// select (a Service without a selector).
func scrapedPods(entry componentEntry, owner, component string, podLabels map[string]string, scope selectorScope) (*metav1.LabelSelector, map[string]string) {
	own := componentPodSelector(scope, owner, component)
	if podLabels != nil {
		labels := maps.Clone(own.MatchLabels)
		maps.Copy(labels, podLabels)
		return &metav1.LabelSelector{MatchLabels: maps.Clone(podLabels)}, labels
	}
	if rt, ok := entry.app.Config.(serviceRoutingTargeter); ok {
		group, isGroup := rt.(*siblingGroupConfig)
		if sel, _ := rt.ServiceRoutingTarget(nil); sel != nil && !(isGroup && group.routesToOwnPods()) {
			if !matchLabelsSelectorValid(sel) {
				return nil, nil
			}
			return sel.DeepCopy(), sel.MatchLabels
		}
	}
	return &own, own.MatchLabels
}

// judgeIsolation says whether one of policies surely isolates the component's
// pods and, if none does, names one that may.
func judgeIsolation(policies []isolatingPolicy, component, namespace string, labels map[string]string) (bool, *isolatingPolicy) {
	var unknown *isolatingPolicy
	for i := range policies {
		p := &policies[i]
		if (p.namespace != "" && p.namespace != namespace) || (p.target != "" && p.target != component) {
			continue
		}
		switch selectsPods(p.selector, labels) {
		case selectsSurely:
			return true, nil
		case selectsUnknown:
			// A synthesized policy of another component selects that one's pods.
			if unknown == nil && (!p.synthesized || p.synthesizedFor == component) {
				unknown = p
			}
		case selectsNot:
		}
	}
	return false, unknown
}

// writtenIsolatingPolicies returns the policies launcher builds itself: the
// synthesized ones and those of typed traits and component kinds.
func writtenIsolatingPolicies(apps []*stack.Application) ([]isolatingPolicy, error) {
	var out []isolatingPolicy
	for _, app := range apps {
		base := isolatingPolicy{}
		switch config := app.Config.(type) {
		case synthesizedPolicy:
			base.synthesized, base.synthesizedFor = true, config.synthesizedFor()
		case networkPolicyWriter:
			base.target = config.NetworkPolicyTarget()
		default:
			continue
		}
		objects, err := app.Config.Generate(app)
		if err != nil {
			return nil, errors.Wrapf(err, "application %q", app.Name)
		}
		policies, err := isolatingObjects(objects, app.Namespace, base)
		if err != nil {
			return nil, err
		}
		out = append(out, policies...)
	}
	return out, nil
}

// renderedIsolatingPolicies returns the policies among the objects the author
// brought (`manifests`, `helmtemplate`).
func renderedIsolatingPolicies(apps []*stack.Application) ([]isolatingPolicy, error) {
	var out []isolatingPolicy
	for _, app := range apps {
		renderer, ok := app.Config.(ObjectRenderer)
		if !ok {
			continue
		}
		rendered, ok, err := renderer.RenderedObjects()
		if err != nil {
			return nil, errors.Wrapf(err, "component %q: reading its objects for %s", app.Name, metricsPolicySuffix[1:])
		}
		if !ok {
			continue
		}
		policies, err := isolatingObjects(rendered.Objects, app.Namespace, isolatingPolicy{sensitive: rendered.Sensitive})
		if err != nil {
			return nil, err
		}
		out = append(out, policies...)
	}
	return out, nil
}

// ciliumIngress is what says whether a Cilium rule isolates for ingress.
type ciliumIngress struct {
	Ingress     []json.RawMessage `json:"ingress"`
	IngressDeny []json.RawMessage `json:"ingressDeny"`
}

// isolatingObjects returns base for each object that isolates pods for ingress.
func isolatingObjects(objects []*client.Object, namespace string, base isolatingPolicy) ([]isolatingPolicy, error) {
	var out []isolatingPolicy
	for _, o := range objects {
		if o == nil || *o == nil {
			continue
		}
		object := *o
		gvk := object.GetObjectKind().GroupVersionKind()
		policy := base
		policy.name, policy.namespace = object.GetName(), object.GetNamespace()
		if policy.namespace == "" {
			policy.namespace = namespace
		}
		switch {
		case gvk.Group == networkingv1.GroupName && gvk.Kind == "NetworkPolicy":
			var np networkingv1.NetworkPolicy
			if err := decodeObject(object, &np); err != nil {
				return nil, err
			}
			if len(np.Spec.PolicyTypes) > 0 && !slices.Contains(np.Spec.PolicyTypes, networkingv1.PolicyTypeIngress) {
				continue
			}
			policy.selector = &np.Spec.PodSelector
		case gvk.Group == "cilium.io" && (gvk.Kind == "CiliumNetworkPolicy" || gvk.Kind == "CiliumClusterwideNetworkPolicy"):
			var cnp struct {
				Spec  ciliumIngress   `json:"spec"`
				Specs []ciliumIngress `json:"specs"`
			}
			if err := decodeObject(object, &cnp); err != nil {
				return nil, err
			}
			if !slices.ContainsFunc(append(cnp.Specs, cnp.Spec), func(r ciliumIngress) bool { return r.Ingress != nil || r.IngressDeny != nil }) {
				continue
			}
			if gvk.Kind == "CiliumClusterwideNetworkPolicy" {
				policy.namespace = ""
			}
		default:
			continue
		}
		out = append(out, policy)
	}
	return out, nil
}

// decodeObject reads a typed or unstructured object into out.
func decodeObject(object client.Object, out any) error {
	raw, err := json.Marshal(object)
	if err != nil {
		return errors.Wrapf(err, "reading %s", object.GetObjectKind().GroupVersionKind().Kind)
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return errors.Wrapf(err, "reading %s", object.GetObjectKind().GroupVersionKind().Kind)
	}
	return nil
}
