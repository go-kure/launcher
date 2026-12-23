package oam

// Every selector launcher writes picks pods by two labels, "<domain>/application"
// and "<domain>/component" (go-kure/launcher#2075). A component name is unique
// only within its application, so the component label alone would pick out the
// pods of an equally named component of another application in the same
// namespace. The ownership wrapper puts the same two labels on what it generates
// (component_ownership.go).

// selectorScope is what those two labels are made of, as far as whoever carries
// it knows: the transform's domain, the application's name, and the authored
// component.
type selectorScope struct {
	domain, application, component string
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

// WithDomain returns the component with the domain its SelectorLabels and its
// endpoint selectors are made under: a consumer that sets
// TransformContext.Domain sets the same one here before it asks
// ComponentEndpointsNamed, so that the selectors it gets match the pods the
// transform labels.
func (c Component) WithDomain(domain string) Component {
	c.selectors.domain = domain
	return c
}

// SelectorLabels returns the labels a selector for this component's pods
// matches on, in a map of the caller's own: "<domain>/application" and
// "<domain>/component". A handler builds its selectors from it.
//
// The component is the authored one (Origin.Component), so every object the
// lowering of one component emits selects the same pods. On a component the
// Transformer did not hand out, the domain is DefaultDomain and there is no
// application label.
func (c *Component) SelectorLabels() map[string]string {
	return c.selectors.labels(authoredComponent(*c))
}

// SelectorLabels is Component.SelectorLabels for a trait's handler, which
// passes the name of the application it was given. The Transformer hands a
// trait the owning component, which wins over that name.
func (t *Trait) SelectorLabels(component string) map[string]string {
	return t.selectors.labels(component)
}
