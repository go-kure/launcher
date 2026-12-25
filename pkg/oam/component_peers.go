package oam

import (
	"maps"
	"slices"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/go-kure/launcher/pkg/errors"
)

// A NetworkPolicy peer may name a component of the application instead of
// labels (go-kure/launcher#2077). What launcher writes for it is read here off
// every component it emitted under that name: the component's selector labels
// where launcher labels its pods, and the selectors its endpoints declare where
// an operator or a chart makes them. It reads configs and adds no order between
// components.

// ChartReleaseConfig is an optional interface of a component config that
// installs a chart release, whose pods launcher labels (`helmrelease`).
type ChartReleaseConfig interface {
	// ReleasePlacement is where the release's pods run: the namespace it
	// names, "" for the application's, and whether it is on another cluster.
	ReleasePlacement() (namespace string, remote bool)
}

// ComponentPeers returns the pod selectors by which a NetworkPolicy peer of
// this trait's application names the pods of its component name, one peer each,
// never none without an error. A component that runs no pods, one whose pod
// labels launcher cannot tell and that declares no endpoint, and one with a
// workload outside the application's namespace are refused.
func (t Trait) ComponentPeers(name string) ([]*metav1.LabelSelector, error) {
	if t.peers.transformer == nil {
		return nil, errors.New("a peer by component needs the trait to be applied by a transform")
	}
	return t.peers.selectors(name)
}

// stampedPodKinds are the kinds whose pods carry the labels launcher puts on a
// component's objects: a Pod itself, and what has a pod template it labels.
var stampedPodKinds = []schema.GroupKind{
	{Kind: "Pod"}, {Kind: "ReplicationController"},
	{Group: "apps", Kind: "DaemonSet"}, {Group: "apps", Kind: "Deployment"},
	{Group: "apps", Kind: "ReplicaSet"}, {Group: "apps", Kind: "StatefulSet"},
	{Group: "batch", Kind: "CronJob"}, {Group: "batch", Kind: "Job"},
}

const peerOutOfReach = "a peer by component reaches only pods of the application's namespace; write namespaceSelector and podSelector"

// peerSource is what Trait.ComponentPeers reads: the application's components
// as emitted, before they are grouped or wrapped. It is a value, and nothing is
// read off it until a peer asks, so an application that names no component peer
// is neither held to any of this nor pays for it.
type peerSource struct {
	transformer            *Transformer
	entries                []componentEntry
	application, namespace string
	domain                 string
	naming                 func(NameRequest) (string, bool)
	sourceLevel            ImageReferenceLevel
}

// peerPods is what the emitted components of one authored component add up to.
type peerPods struct {
	labelled, unknown bool
	declared          []*metav1.LabelSelector
}

// selectors is Trait.ComponentPeers.
func (s peerSource) selectors(name string) ([]*metav1.LabelSelector, error) {
	var got peerPods
	found := false
	for _, e := range s.entries {
		if authoredComponent(e.component) != name {
			continue
		}
		found = true
		if err := s.add(&got, e, name); err != nil {
			return nil, err
		}
	}
	if !found {
		return nil, errors.Errorf("%q is no component of the application", name)
	}
	var out []*metav1.LabelSelector
	if got.labelled {
		scope := selectorScope{domain: s.domain, application: s.application}
		out = append(out, &metav1.LabelSelector{MatchLabels: scope.labels(name)})
	}
	for _, sel := range got.declared {
		if !slices.ContainsFunc(out, func(have *metav1.LabelSelector) bool { return maps.Equal(have.MatchLabels, sel.MatchLabels) }) {
			out = append(out, sel.DeepCopy())
		}
	}
	switch {
	case len(out) > 0:
		return out, nil
	case got.unknown:
		return nil, errors.Errorf("launcher cannot tell which labels the pods of component %q carry; write a podSelector", name)
	}
	return nil, errors.Errorf("component %q runs no pods, so a peer that names it selects nothing", name)
}

// add adds to got what the entry e of the component name runs.
func (s peerSource) add(got *peerPods, e componentEntry, name string) error {
	namespace := s.namespace
	switch e.pods {
	case podsNone:
		return nil
	case podsRun:
		got.labelled = true
		return nil
	case podsUnknown:
		// What the config says of them is read below.
	}
	known := false
	if release, ok := e.config.(ChartReleaseConfig); ok {
		target, remote := release.ReleasePlacement()
		switch {
		case remote:
			return errors.Errorf("component %q runs a workload on another cluster: %s", name, peerOutOfReach)
		case target != "" && target != namespace:
			return errors.Errorf("component %q runs a workload in namespace %q: %s", name, target, peerOutOfReach)
		}
		got.labelled, known = true, true
	}
	if renderer, ok := e.config.(ObjectRenderer); ok {
		rendered, ok, err := renderer.RenderedObjects()
		if err != nil {
			return errors.Wrapf(err, "component %q", name)
		}
		if ok {
			known = true
			if err := addRenderedPods(got, rendered, name, namespace); err != nil {
				return err
			}
		}
	}
	component := e.component
	endpoints, err := s.transformer.componentEndpoints(&component, s.application, s.naming, nil, true, s.sourceLevel, component.selectors)
	if err != nil {
		return errors.Wrapf(err, "component %q", name)
	}
	for _, endpoint := range endpoints {
		got.declared = append(got.declared, endpoint.PodSelector)
	}
	if !known && len(endpoints) == 0 {
		got.unknown = true
	}
	return nil
}

// addRenderedPods adds to got the pods of a component whose objects are the
// author's own or a chart's.
func addRenderedPods(got *peerPods, rendered RenderedObjects, name, namespace string) error {
	for _, object := range rendered.Objects {
		for _, obj := range entryObjects(object) {
			gvk, ok := objectGroupVersionKind(obj)
			switch {
			case ok && slices.Contains(stampedPodKinds, gvk.GroupKind()):
				if ns := obj.GetNamespace(); ns != "" && ns != namespace {
					if rendered.Sensitive {
						// The namespace can repeat a sensitive value.
						return errors.Errorf("component %q runs a workload in another namespace: %s", name, peerOutOfReach)
					}
					return errors.Errorf("component %q runs a workload in namespace %q: %s", name, ns, peerOutOfReach)
				}
				got.labelled = true
			case !ok || !makesNoPods(gvk.GroupKind()):
				got.unknown = true
			}
		}
	}
	return nil
}
