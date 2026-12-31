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

// podlessKinds are object kinds that make no pods, by API group: every such
// kind a built-in kind component emits (TestPodlessKinds_CoverTheBuiltins). A
// kind left out is read as one that may run pods, so the selector stays on the
// whole component.
var podlessKinds = map[string][]string{
	"": {
		"ConfigMap", "LimitRange", "Namespace", "PersistentVolume", "PersistentVolumeClaim",
		"PodTemplate", "ResourceQuota", "Secret", "Service", "ServiceAccount",
	},
	"admissionregistration.k8s.io": {
		"MutatingAdmissionPolicy", "MutatingAdmissionPolicyBinding", "MutatingWebhookConfiguration",
		"ValidatingAdmissionPolicy", "ValidatingAdmissionPolicyBinding", "ValidatingWebhookConfiguration",
	},
	"apiregistration.k8s.io":    {"APIService"},
	"autoscaling":               {"HorizontalPodAutoscaler"},
	"discovery.k8s.io":          {"EndpointSlice"},
	"networking.k8s.io":         {"Ingress", "IngressClass", "NetworkPolicy", "ServiceCIDR"},
	"node.k8s.io":               {"RuntimeClass"},
	"policy":                    {"PodDisruptionBudget"},
	"rbac.authorization.k8s.io": {"ClusterRole", "ClusterRoleBinding", "Role", "RoleBinding"},
	"scheduling.k8s.io":         {"PriorityClass"},
	"storage.k8s.io":            {"CSIDriver", "StorageClass", "VolumeAttributesClass"},

	"barmancloud.cnpg.io": {"ObjectStore"},
	"cert-manager.io":     {"Certificate", "ClusterIssuer", "Issuer"},
	"cilium.io": {
		"CiliumBGPAdvertisement", "CiliumBGPClusterConfig", "CiliumBGPNodeConfigOverride", "CiliumBGPPeerConfig",
		"CiliumCIDRGroup", "CiliumClusterwideNetworkPolicy", "CiliumEgressGatewayPolicy",
		"CiliumLoadBalancerIPPool", "CiliumLocalRedirectPolicy", "CiliumNetworkPolicy", "CiliumNodeConfig",
	},
	"external-secrets.io":            {"ClusterExternalSecret", "ClusterSecretStore", "ExternalSecret", "SecretStore"},
	"fluxcd.controlplane.io":         {"ResourceSetInputProvider"},
	"garage.rajsingh.info":           {"GarageBucket", "GarageKey"},
	"gateway.networking.k8s.io":      {"BackendTLSPolicy", "GatewayClass", "GRPCRoute", "HTTPRoute", "ListenerSet", "ReferenceGrant", "TCPRoute", "TLSRoute", "UDPRoute"},
	"image.toolkit.fluxcd.io":        {"ImagePolicy", "ImageRepository", "ImageUpdateAutomation"},
	"metallb.io":                     {"BFDProfile", "BGPAdvertisement", "BGPPeer", "Community", "IPAddressPool", "L2Advertisement"},
	"monitoring.coreos.com":          {"PodMonitor", "Probe", "PrometheusRule", "ServiceMonitor"},
	"notification.toolkit.fluxcd.io": {"Alert", "Provider", "Receiver"},
	"operator.victoriametrics.com":   {"VMAlertmanagerConfig", "VMPodScrape", "VMRule", "VMServiceScrape"},
	"postgresql.cnpg.io":             {"Backup", "ClusterImageCatalog", "Database", "DatabaseRole", "ImageCatalog", "Publication", "ScheduledBackup", "Subscription"},
	"source.extensions.fluxcd.io":    {"ArtifactGenerator"},
	"source.toolkit.fluxcd.io":       {"Bucket", "GitRepository", "HelmChart", "HelmRepository", "OCIRepository"},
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

// emission marks one rule invocation a component came out of beside another.
type emission struct {
	from *Origin
	on   string // of a trait rule, the component its trait was on; else ""
}

// madeByTrait reports whether a trait rule's mark is among marks.
func madeByTrait(marks []emission) bool {
	return slices.ContainsFunc(marks, func(e emission) bool { return e.on != "" })
}

// emittedPart is one emitted name of the application: a component, or the
// sibling group that shares the name.
type emittedPart struct {
	component string // the authored component
	emissions []emission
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
			p = &emittedPart{component: authoredComponent(*c), emissions: c.emissions, pods: podsNone}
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
			return &TransformError{Message: "component " + strconv.Quote(c.Name), Cause: err, Component: c.Name}
		}
	}
	return nil
}

// podPart returns the part a selector carried by the emitted name means: name
// itself where pods of that name exist or may, else the one part with pods
// emitted beside it, else the one with pods of the whole component. An object a
// trait emits takes the pods that trait emitted, else those of the part the
// trait is on. "" means
// the whole component: nothing launcher knows to run pods, or something among
// the parts searched that may run pods launcher cannot see. Two parts with pods
// are an error.
func podPart(name string, parts map[string]*emittedPart, names []string) (string, error) {
	self := parts[name]
	if self.pods != podsNone {
		return name, nil
	}
	// Beside: at each split or trait rule name came out of, the innermost first,
	// what came out of it too with no further trait rule in between; then, of a
	// trait rule, what the traits it emitted made, and after that the part its
	// trait was on.
	var searches []func(string, *emittedPart) bool
	for i := len(self.emissions) - 1; i >= 0; i-- {
		mark := self.emissions[i]
		cameOut := func(p *emittedPart) bool { return len(p.emissions) > i && p.emissions[i] == mark }
		searches = append(searches, func(_ string, p *emittedPart) bool {
			return cameOut(p) && !madeByTrait(p.emissions[i+1:])
		})
		if mark.on != "" {
			// A trait the rule emitted sits on the same part as the rule's own;
			// a trait on a part the rule emitted does not.
			searches = append(searches, func(_ string, p *emittedPart) bool {
				return cameOut(p) && !slices.ContainsFunc(p.emissions[i+1:], func(e emission) bool {
					return e.on != "" && e.on != mark.on
				})
			}, func(other string, _ *emittedPart) bool {
				return other == mark.on
			})
		}
	}
	// A part a trait made is not what the component's own objects front.
	searches = append(searches, func(_ string, p *emittedPart) bool { return !madeByTrait(p.emissions) })
	for _, in := range searches {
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
