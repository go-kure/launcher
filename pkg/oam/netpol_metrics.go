package oam

import (
	"encoding/json"
	"maps"
	"slices"
	"strconv"
	"strings"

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
// metrics collector connect to a component's pods (`monitoring`). podLabels are
// those of the pods of the component the trait is on, and port is the pod port,
// 0 where launcher cannot tell it. throughService says the collector finds the
// pods through the component's Service.
type metricsScraper interface {
	MetricsScrape() (component string, podLabels map[string]string, port intstr.IntOrString, throughService bool)
}

// networkPolicyWriter is implemented by the config of a NetworkPolicy, or a
// Cilium one, that an author wrote through a typed trait or component kind. It
// is false on a wrapper whose wrapped config is none.
type networkPolicyWriter interface {
	WritesNetworkPolicy() bool
}

// metricsScrapes is what is scraped of one component.
type metricsScrapes struct {
	namespace      string
	bundle         *stack.Bundle
	podLabels      map[string]string
	throughService bool
	ports          []intstr.IntOrString
}

// isolatingPolicy is one policy of the build that isolates pods for ingress.
type isolatingPolicy struct {
	name string
	// namespace is where it applies, "" for a cluster-wide one.
	namespace string
	// selector is nil where launcher cannot read which pods it selects.
	selector *metav1.LabelSelector
	// cilium marks a Cilium rule: it can rule pods out, but launcher never
	// writes an allowance on its account.
	cilium bool
	// denies marks a Cilium rule with ingressDeny entries.
	denies    bool
	sensitive bool
	// generated is the synthesized policy behind the object, whose name is
	// final only after the names are resolved.
	generated synthesizedPolicy
}

// metricsOmission is an allowance left out: for reason, or because launcher
// cannot tell about policy. With denies it is no omission but a warning that
// policy may deny the scrape.
type metricsOmission struct {
	name, component string
	reason          string
	policy          *isolatingPolicy
	sourced         bool
	denies          bool
}

// reportMetricsOmissions records the allowances left out. It runs once the
// synthesized policies have their names, which the reasons quote.
func (t *Transformer) reportMetricsOmissions(omissions []metricsOmission, result *PolicyResult) {
	for _, o := range omissions {
		if o.denies {
			if t.warnHandler != nil {
				t.warnHandler("component " + strconv.Quote(o.component) + ": " + described(o.policy) +
					" has an ingressDeny rule and may select the scraped pods; if it denies the metrics collector, no allowance takes that back")
			}
			continue
		}
		reason := o.reason
		if o.policy != nil {
			reason = cannotTell(o.policy, o.sourced)
		}
		result.OmittedNetworkPolicies = append(result.OmittedNetworkPolicies, OmittedNetworkPolicy{Name: o.name, Component: o.component, Reason: reason})
		if t.warnHandler != nil {
			t.warnHandler(o.name + " omitted: " + reason)
		}
	}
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
// It returns the allowances it left out, for reportMetricsOmissions.
// (go-kure/launcher#2077)
func synthesizeMetricsNetworkPolicies(ctx TransformContext, cluster *stack.Cluster, componentMap map[string]componentEntry, scope selectorScope) ([]metricsOmission, error) {
	if cluster == nil {
		return nil, nil
	}
	var sources []netpol.TrafficSource
	if ctx.Metrics != nil {
		if err := validateTrafficSources("metrics.trafficFrom", ctx.Metrics.TrafficFrom, false); err != nil {
			return nil, err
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
	// Under "unenforced" the allowance is queued like any other synthesized
	// policy and omitUnenforcedPolicies drops and names it, sources or not.
	if len(sources) == 0 && !ctx.PackageBuild {
		return nil, nil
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
			component, podLabels, port, throughService := scraper.MetricsScrape()
			s := scrapes[component]
			if s == nil {
				s = &metricsScrapes{namespace: app.Namespace, bundle: bundle, podLabels: podLabels, throughService: throughService}
				scrapes[component] = s
			}
			// Port 0 is a pod port launcher cannot tell.
			if port != intstr.FromInt32(0) && !slices.Contains(s.ports, port) {
				s.ports = append(s.ports, port)
			}
		}
	})
	if len(scrapes) == 0 {
		return nil, nil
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

	componentKey := ComponentLabelKeyForDomain(scope.domain)
	written, err := writtenIsolatingPolicies(apps)
	if err != nil {
		return nil, err
	}
	// Read whatever the written ones say, since one the author brought can still
	// deny the scrape. Its error counts only where it is needed to tell whether
	// the pods are isolated; the warning alone refuses no build.
	rendered, renderErr := renderedIsolatingPolicies(apps)

	var omissions []metricsOmission
	for _, component := range slices.Sorted(maps.Keys(scrapes)) {
		s := scrapes[component]
		entry, ok := componentMap[component]
		if !ok {
			continue
		}
		owner := authoredComponent(entry.component)
		selector, labels := &metav1.LabelSelector{MatchLabels: maps.Clone(s.podLabels)}, s.podLabels
		if s.throughService {
			selector, labels = scrapedPods(entry, s.podLabels, componentKey)
		}
		if selector == nil {
			continue
		}
		// "unenforced" speaks of NetworkPolicy: only a Cilium one can then block.
		isolated, unknown := judgeIsolation(written, s.namespace, labels, unenforced)
		if !isolated || (unenforced && unknown == nil) {
			if renderErr != nil {
				return nil, renderErr
			}
			surely, other := judgeIsolation(rendered, s.namespace, labels, unenforced)
			isolated = isolated || surely
			if unknown == nil {
				unknown = other
			}
		}
		name := ShortenNameWithSuffix(component, metricsPolicySuffix, ShortenLimitSubdomain)
		omit := func(reason string, policy *isolatingPolicy) {
			omissions = append(omissions, metricsOmission{name: name, component: owner, reason: reason, policy: policy, sourced: len(sources) > 0})
		}
		switch {
		case isolated && len(sources) == 0 && !unenforced:
			return nil, errors.Errorf("component %s carries monitoring and its pods get a NetworkPolicy, but the profile has no metrics.trafficFrom: the policy would block scraping. Add metrics.trafficFrom to the profile.", owner)
		case unenforced && unknown != nil:
			// A Cilium policy: the allowance would be left out anyway, and
			// the line has to name what may still block the scrape.
			omit("", unknown)
		case isolated && len(s.ports) == 0:
			// Never an allowance without ports: it would open every one.
			if !unenforced {
				omit("launcher cannot tell the pod port the scrape targets; let the metrics collector in with a networkpolicy rule", nil)
			}
		case isolated:
			s.bundle.Applications = append(s.bundle.Applications, stack.NewApplication(name, s.namespace, &backendIngressAllowPolicyConfig{
				ComponentName: component,
				PolicyName:    name,
				PodSelector:   selector,
				Rules:         []trafficRule{{Sources: sources, Ports: s.ports}},
			}))
		case unknown != nil:
			omit("", unknown)
		}
		for _, deny := range mayDeny(slices.Concat(written, rendered), s.namespace, labels, unenforced) {
			omissions = append(omissions, metricsOmission{name: name, component: owner, policy: deny, denies: true})
		}
	}
	return omissions, nil
}

// mayDeny returns the policies with an ingressDeny rule that select the pods
// with labels, or may, one for each name. Under unenforced, launcher's own are
// dropped and deny nothing.
func mayDeny(policies []isolatingPolicy, namespace string, labels map[string]string, unenforced bool) []*isolatingPolicy {
	var out []*isolatingPolicy
	named := map[string]bool{}
	for i := range policies {
		p := &policies[i]
		if p.denies && (p.namespace == "" || p.namespace == namespace) &&
			!(unenforced && p.generated != nil) && selectsPods(p.selector, labels) != selectsNot &&
			!named[described(p)] {
			named[described(p)] = true
			out = append(out, p)
		}
	}
	return out
}

// described names policy in a line of a report.
func described(policy *isolatingPolicy) string {
	kind, name := "NetworkPolicy", policy.name
	if policy.cilium {
		kind = "Cilium policy"
	}
	if policy.generated != nil {
		name = policy.generated.policyName()
	}
	if policy.sensitive {
		return "a rendered " + kind
	}
	return kind + " " + strconv.Quote(name)
}

// cannotTell is the reason of an allowance left out because launcher cannot tell
// whether policy selects the scraped pods.
func cannotTell(policy *isolatingPolicy, sourced bool) string {
	remedy := "if it does, let the metrics collector in with a networkpolicy rule"
	switch {
	case policy.cilium:
		remedy = "if it does, let the metrics collector in with a rule of a Cilium policy"
	case !sourced:
		remedy = "the profile has no metrics.trafficFrom either; if it does, add one to the profile"
	}
	return "launcher cannot tell whether " + described(policy) + " selects these pods; " + remedy
}

// groupMembers returns app, or the members of the sibling group it is.
func groupMembers(app *stack.Application) []*stack.Application {
	if group, ok := app.Config.(*siblingGroupConfig); ok {
		return group.members
	}
	return []*stack.Application{app}
}

// scrapedPods returns, for a scrape through the component's Service, the
// selector of the scraped pods and the labels they are known to carry:
// podLabels, or the selector of the Service where that names other pods. Nil
// means the scrape reaches no pods launcher can select (a Service without a
// selector).
func scrapedPods(entry componentEntry, podLabels map[string]string, componentKey string) (*metav1.LabelSelector, map[string]string) {
	own := &metav1.LabelSelector{MatchLabels: maps.Clone(podLabels)}
	rt, ok := entry.app.Config.(serviceRoutingTargeter)
	if !ok {
		return own, podLabels
	}
	sel, _ := rt.ServiceRoutingTarget(nil)
	switch {
	case sel == nil:
		return own, podLabels
	case !matchLabelsSelectorValid(sel):
		return nil, nil
	}
	// A selector that names the component of those pods is the wider one: it
	// reaches the component's other parts too.
	if _, ofComponent := sel.MatchLabels[componentKey]; ofComponent && selectsPods(sel, podLabels) == selectsSurely {
		return own, podLabels
	}
	return sel.DeepCopy(), sel.MatchLabels
}

// judgeIsolation says whether one of policies surely isolates the pods with
// labels, and names one that may; with ciliumOnly, a Cilium one. Launcher's own
// Cilium policy counts as its NetworkPolicy does: it is the rule launcher wrote,
// and under "unenforced" it is dropped with the others, so it blocks nothing.
func judgeIsolation(policies []isolatingPolicy, namespace string, labels map[string]string, ciliumOnly bool) (bool, *isolatingPolicy) {
	var unknown *isolatingPolicy
	isolated := false
	for i := range policies {
		p := &policies[i]
		if p.namespace != "" && p.namespace != namespace {
			continue
		}
		selected := selectsPods(p.selector, labels)
		foreign := p.cilium && p.generated == nil
		if foreign && selected == selectsSurely {
			selected = selectsUnknown
		}
		switch selected {
		case selectsSurely:
			isolated = true
		case selectsUnknown:
			if unknown == nil && (foreign || !ciliumOnly) {
				unknown = p
			}
		case selectsNot:
		}
	}
	return isolated, unknown
}

// writtenIsolatingPolicies returns the policies launcher builds itself: the
// synthesized ones and those of typed traits and component kinds.
func writtenIsolatingPolicies(apps []*stack.Application) ([]isolatingPolicy, error) {
	var out []isolatingPolicy
	for _, app := range apps {
		base := isolatingPolicy{}
		switch config := app.Config.(type) {
		case synthesizedPolicy:
			base.generated = config
		case networkPolicyWriter:
			if !config.WritesNetworkPolicy() {
				continue
			}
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
// brought (`manifests`, `helmtemplate`). With an error it returns those of the
// other components, and the first error.
func renderedIsolatingPolicies(apps []*stack.Application) ([]isolatingPolicy, error) {
	var out []isolatingPolicy
	var first error
	for _, app := range apps {
		renderer, ok := app.Config.(ObjectRenderer)
		if !ok {
			continue
		}
		var policies []isolatingPolicy
		rendered, ok, err := renderer.RenderedObjects()
		switch {
		case err != nil:
			err = errors.Wrapf(err, "component %q: reading its objects for %s", app.Name, metricsPolicySuffix[1:])
		case ok:
			policies, err = isolatingObjects(rendered.Objects, app.Namespace, isolatingPolicy{sensitive: rendered.Sensitive})
		}
		if first == nil {
			first = err
		}
		out = append(out, policies...)
	}
	return out, first
}

// ciliumRule is what says whether a Cilium rule isolates for ingress, and which
// endpoints it names.
type ciliumRule struct {
	Ingress          []json.RawMessage `json:"ingress"`
	IngressDeny      []json.RawMessage `json:"ingressDeny"`
	EndpointSelector json.RawMessage   `json:"endpointSelector"`
	NodeSelector     json.RawMessage   `json:"nodeSelector"`
}

// selector returns the rule's endpointSelector in the pods' own label keys, nil
// where launcher cannot read it: a node selector, a label source other than
// "any" and "k8s", or one label asked for under both with two values.
func (r ciliumRule) selector() *metav1.LabelSelector {
	var written *metav1.LabelSelector
	if r.NodeSelector != nil || json.Unmarshal(r.EndpointSelector, &written) != nil || written == nil {
		return nil
	}
	out := &metav1.LabelSelector{MatchLabels: map[string]string{}, MatchExpressions: written.MatchExpressions}
	for key, value := range written.MatchLabels {
		if source, name, found := strings.Cut(key, ":"); found {
			if source != "any" && source != "k8s" {
				return nil
			}
			key = name
		}
		if other, twice := out.MatchLabels[key]; twice && other != value {
			return nil
		}
		out.MatchLabels[key] = value
	}
	return out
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
			out = append(out, policy)
		case gvk.Group == "cilium.io" && (gvk.Kind == "CiliumNetworkPolicy" || gvk.Kind == "CiliumClusterwideNetworkPolicy"):
			var cnp struct {
				Spec  ciliumRule   `json:"spec"`
				Specs []ciliumRule `json:"specs"`
			}
			if err := decodeObject(object, &cnp); err != nil {
				return nil, err
			}
			if gvk.Kind == "CiliumClusterwideNetworkPolicy" {
				policy.namespace = ""
			}
			policy.cilium = true
			// One entry per rule with ingress: one that may select is enough.
			for _, rule := range append(cnp.Specs, cnp.Spec) {
				if rule.Ingress == nil && rule.IngressDeny == nil {
					continue
				}
				// A rule of nodes denies nothing to pods.
				policy.selector, policy.denies = rule.selector(), len(rule.IngressDeny) > 0 && rule.NodeSelector == nil
				out = append(out, policy)
			}
		}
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
