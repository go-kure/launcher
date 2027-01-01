package oam

// Every selector launcher writes picks pods by "<domain>/application" and
// "<domain>/component" (go-kure/launcher#2075). A component name is unique
// only within its application, so the component label alone would pick out the
// pods of an equally named component of another application in the same
// namespace. A selector that means one part's pods matches "<domain>/part" too,
// the name of the component launcher emitted: the parts of one component share
// the other two. The ownership wrapper puts the same labels on what it
// generates (component_ownership.go).

// selectorScope is what those labels are made of, as far as whoever carries it
// knows: the transform's domain, the application's name, the authored component
// and, on a trait, the parts (resolvePartSelectors).
type selectorScope struct {
	domain, application, component string
	// entry is the emitted component a trait is on, and part the one whose pods
	// its selectors mean: "" for the whole component. partErr says why there is
	// no one such part.
	entry, part string
	partErr     error
}

// labels returns the two labels of the component named component, or of
// s.component where s names one. Without an application name there is no
// application label.
func (s selectorScope) labels(component string) map[string]string {
	if s.component != "" {
		component = s.component
	}
	labels := map[string]string{ComponentLabelKeyForDomain(s.domain): ComponentLabelValue(component)}
	if s.application != "" {
		labels[ApplicationLabelKeyForDomain(s.domain)] = ComponentLabelValue(s.application)
	}
	return labels
}

// partLabels is labels with the part label of part. It is labels where part is
// "", and outside a transform (no application name), where the component label
// is the emitted component's own name already.
func (s selectorScope) partLabels(component, part string) map[string]string {
	labels := s.labels(component)
	if part != "" && s.application != "" {
		labels[PartLabelKeyForDomain(s.domain)] = ComponentLabelValue(part)
	}
	return labels
}

// WithDomain returns the component with the domain its SelectorLabels and its
// endpoint selectors are made under: a consumer that sets
// TransformContext.Domain sets the same one here before it asks
// ComponentEndpointsNamed, so that the selectors it gets match the pods the
// transform labels.
func (c Component) WithDomain(domain string) Component {
	c.selectors.domain = domain
	return c
}

// WithNamespace returns the component with the namespace a query about it
// answers for (go-kure/launcher#2336): ComponentOutputs, ComponentEndpoints and
// their Named forms hand it on as LoweringContext.Namespace, which is the
// build's inside a transform. Without one such a query has none, and an
// expression of a model it renders whose result depends on self.namespace
// fails. A transform reads nothing of it:
// a component that carries one builds into the build's namespace. The *Within
// forms keep the namespace of the context they are given.
func (c Component) WithNamespace(namespace string) Component {
	c.namespace = namespace
	return c
}

// SelectorLabels returns the labels that pick every pod of this component, in a
// map of the caller's own: "<domain>/application" and "<domain>/component". It
// is what a NetworkPolicy or an endpoint selects by. A handler that builds a
// workload uses PartSelectorLabels instead, a budget trait
// Trait.PartSelectorLabels, and a config that fronts another part's pods, such
// as a Service, implements DefaultSelectorSetter: a selector on these two alone
// also picks the pods of the component's other parts.
//
// The component is the authored one (Origin.Component), so every object the
// lowering of one component emits shares these labels. On a component the
// Transformer did not hand out, the domain is DefaultDomain and there is no
// application label.
func (c *Component) SelectorLabels() map[string]string {
	return c.selectors.labels(authoredComponent(*c))
}

// PartSelectorLabels is SelectorLabels with "<domain>/part", the value of this
// component's own name: it picks the pods of this component as launcher emitted
// it and no other part's. A handler builds its pod template and its selectors
// from it. On a component the Transformer did not hand out it is
// SelectorLabels.
func (c *Component) PartSelectorLabels() map[string]string {
	return c.selectors.partLabels(authoredComponent(*c), c.Name)
}

// SelectorLabels is Component.SelectorLabels for a trait's handler, which
// passes the name of the application it was given. The Transformer hands a
// trait the owning component, which wins over that name. These are also the
// labels a trait writes on its own objects: the transform adds the part label.
func (t *Trait) SelectorLabels(component string) map[string]string {
	return t.selectors.labels(component)
}

// PartSelectorLabels returns the labels of a trait's selector that means one
// part's pods, such as a budget's: the part the trait is on, or, where that runs
// no pods, the one it fronts. Where launcher cannot say which, it returns the
// component's two labels; where more than one part could be meant, an error.
func (t *Trait) PartSelectorLabels(component string) (map[string]string, error) {
	if t.selectors.partErr != nil {
		return nil, t.selectors.partErr
	}
	return t.selectors.partLabels(component, t.selectors.part), nil
}

// EntrySelectorLabels returns the labels of the objects of the component the
// trait is on, as launcher emitted it: what a selector over those objects
// matches, such as a scrape of the component's Service.
func (t *Trait) EntrySelectorLabels(component string) map[string]string {
	return t.selectors.partLabels(component, t.selectors.entry)
}
