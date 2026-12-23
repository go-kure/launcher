package oam

import (
	"slices"
	"strconv"
	"strings"

	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/go-kure/launcher/pkg/errors"
)

// A selector that means one part's pods matches the part label beside the
// application and component labels (go-kure/launcher#2075). The part is the
// component launcher emitted: its name, on every object it owns. An entry that
// runs no pods of its own name, such as a Service beside a StatefulSet, takes
// the part of another, which is what this file resolves.

// DefaultSelectorSetter is a component config whose selector launcher derives
// when the author writes none, such as a Service's. The transform calls it
// before any trait, with the selector of the part the config means, or with the
// error that says why there is no one such part. A config whose selector was
// authored returns nil and keeps it.
type DefaultSelectorSetter interface {
	SetDefaultSelector(selector map[string]string, err error) error
}

// podState is what launcher knows of the pods an emitted component runs.
type podState uint8

const (
	// podsUnknown is a config that may run pods launcher cannot see: a chart, a
	// passthrough object, an operator's kind, a consumer's handler that does not
	// say.
	podsUnknown podState = iota
	podsNone
	podsRun
)

// podlessKinds are object kinds that make no pods, by API group: the kinds a
// package commonly writes beside a workload. A kind left out is read as one
// that may run pods, so the selector stays on the whole component.
var podlessKinds = map[string][]string{
	"": {
		"ConfigMap", "LimitRange", "Namespace", "PersistentVolume", "PersistentVolumeClaim",
		"PodTemplate", "ResourceQuota", "Secret", "Service", "ServiceAccount",
	},
	"autoscaling":                  {"HorizontalPodAutoscaler"},
	"policy":                       {"PodDisruptionBudget"},
	"rbac.authorization.k8s.io":    {"ClusterRole", "ClusterRoleBinding", "Role", "RoleBinding"},
	"networking.k8s.io":            {"Ingress", "NetworkPolicy"},
	"gateway.networking.k8s.io":    {"BackendTLSPolicy", "GRPCRoute", "HTTPRoute", "ReferenceGrant", "TCPRoute", "TLSRoute", "UDPRoute"},
	"cilium.io":                    {"CiliumClusterwideNetworkPolicy", "CiliumNetworkPolicy"},
	"cert-manager.io":              {"Certificate", "ClusterIssuer", "Issuer"},
	"external-secrets.io":          {"ClusterExternalSecret", "ClusterSecretStore", "ExternalSecret", "SecretStore"},
	"monitoring.coreos.com":        {"PodMonitor", "Probe", "PrometheusRule", "ServiceMonitor"},
	"operator.victoriametrics.com": {"VMPodScrape", "VMRule", "VMServiceScrape"},
}

// podStateOf reads what the config of handler's component runs. config is the
// handler's own, before any wrapper.
func podStateOf(handler ComponentHandler, config any) podState {
	if n, ok := config.(ServiceAccountNamer); ok {
		if _, runsPods := n.ServiceAccountName(); runsPods {
			return podsRun
		}
		return podsNone
	}
	if p, ok := handler.(ComponentObjectProvider); ok {
		if kind, _ := p.ComponentObject(); makesNoPods(kind) {
			return podsNone
		}
	}
	return podsUnknown
}

func makesNoPods(kind schema.GroupKind) bool {
	return slices.Contains(podlessKinds[kind.Group], kind.Kind)
}

// emittedPart is one emitted name of the application: a component, or the
// sibling group that shares the name.
type emittedPart struct {
	component string // the authored component
	emittedBy string
	emission  *Origin
	traitMade bool
	pods      podState
}

// resolvePartSelectors sets, on every entry's component, the part its selectors
// mean, and hands each defaulted selector its own. It runs once every component
// has its config and before any trait.
func resolvePartSelectors(entries []componentEntry) error {
	parts := make(map[string]*emittedPart, len(entries))
	var names []string
	// Two names with one label value are already refused, emitted ones included
	// (validateComponentLabelValues on the lowered document).
	for _, e := range entries {
		name := e.component.Name
		p, seen := parts[name]
		if !seen {
			c := &e.component
			p = &emittedPart{component: authoredComponent(*c), emittedBy: c.emittedBy, emission: c.emission, traitMade: c.traitMade, pods: podsNone}
			parts[name], names = p, append(names, name)
		}
		// Of a sibling group, one member that runs pods is enough.
		switch {
		case e.pods == podsRun:
			p.pods = podsRun
		case e.pods == podsUnknown && p.pods != podsRun:
			p.pods = podsUnknown
		}
	}
	slices.Sort(names)

	for i := range entries {
		c := &entries[i].component
		c.selectors.entry = c.Name
		c.selectors.part, c.selectors.partErr = podPart(c.Name, parts, names)
		setter, ok := entries[i].app.Config.(DefaultSelectorSetter)
		if !ok {
			continue
		}
		var selector map[string]string
		if c.selectors.partErr == nil {
			selector = c.selectors.partLabels(authoredComponent(*c), c.selectors.part)
		}
		if err := setter.SetDefaultSelector(selector, c.selectors.partErr); err != nil {
			return &TransformError{Message: "component " + strconv.Quote(c.Name), Cause: err}
		}
	}
	return nil
}

// podPart returns the part a selector carried by the emitted name means: name
// itself where pods of that name exist or may, else the one part with pods
// emitted beside it, else the one with pods of the whole component. "" means
// the whole component: nothing launcher knows to run pods, or something beside
// it that may run pods launcher cannot see. Two parts with pods are an error.
func podPart(name string, parts map[string]*emittedPart, names []string) (string, error) {
	self := parts[name]
	if self.pods != podsNone {
		return name, nil
	}
	// Beside: what the same rule invocation emitted, and the part that kept the
	// name of its input. What a trait made and what it did not are never beside
	// each other.
	beside := func(other string, p *emittedPart) bool {
		together := other == self.emittedBy || (self.emission != nil && p.emission == self.emission)
		return together && p.traitMade == self.traitMade
	}
	// A part a trait made is not what the component's own objects front.
	authored := func(_ string, p *emittedPart) bool { return !p.traitMade }
	for _, in := range []func(string, *emittedPart) bool{beside, authored} {
		var running []string
		for _, other := range names {
			p := parts[other]
			if other == name || p.component != self.component || !in(other, p) {
				continue
			}
			switch p.pods {
			case podsUnknown:
				return "", nil
			case podsRun:
				running = append(running, strconv.Quote(other))
			case podsNone:
			}
		}
		if len(running) == 1 {
			return strconv.Unquote(running[0])
		}
		if len(running) > 1 {
			return "", errors.Errorf("%q runs no pods, and more than one part of component %q does (%s): write the selector on what needs one, or move the trait to the part with the pods", name, self.component, strings.Join(running, ", "))
		}
	}
	return "", nil
}
