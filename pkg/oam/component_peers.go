package oam

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"

	helmv2 "github.com/fluxcd/helm-controller/api/v2"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"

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
//
// For a trait a model wrote (InModel) name is the id of an entry of that model
// instead, and the selectors are of that part's pods alone. An entry that gave
// no component is ErrPeerSwitchedOff.
func (t Trait) ComponentPeers(name string) ([]*metav1.LabelSelector, error) {
	if t.peers.transformer == nil {
		return nil, errors.New("a peer by component needs the trait to be applied by a transform")
	}
	if t.model != nil {
		return t.peers.partSelectors(*t.model, t.selectors.component, name)
	}
	return t.peers.selectors(name)
}

// ErrPeerSwitchedOff is Trait.ComponentPeers for an entry of a model that gave
// no component: the peer selects nothing, so whoever asked leaves it out, and a
// rule it leaves with no peer goes too.
var ErrPeerSwitchedOff = errors.New("the entry is switched off")

// ModelScope is what a trait that a model wrote on one of its spec.components
// entries knows of that model (go-kure/launcher#2209).
type ModelScope struct {
	// Model is the model's registry key, Entry the id of the entry the trait is
	// written on, and Component the name that entry's component took.
	Model, Entry, Component string
	// Entries holds, under the id of every entry of spec.components, the names
	// of the components it gave: none for one that is switched off.
	Entries map[string][]string
}

// InModel returns the trait as one the model of scope wrote. The model's rule
// calls it, and the scope travels with the trait wherever the trait goes.
func (t Trait) InModel(scope ModelScope) Trait {
	t.model = &scope
	return t
}

// ModelPartSelectorLabels returns the labels of the pods a networkpolicy trait
// that a model wrote selects: those of its own part, found as a budget finds
// them (PartSelectorLabels). For any other trait it returns nil: that policy
// selects the whole component. A part launcher cannot select exactly is refused,
// never widened to the component.
func (t Trait) ModelPartSelectorLabels() (map[string]string, error) {
	if t.model == nil {
		return nil, nil
	}
	scope, authored := *t.model, t.selectors.component
	refuse := func(why string) (map[string]string, error) {
		return nil, errors.Errorf("part %q of model %q: %s", scope.Entry, scope.Model, why)
	}
	switch {
	case t.peers.transformer == nil:
		return refuse("its pods are known to a trait applied by a transform only")
	case t.selectors.partErr != nil:
		return nil, t.selectors.partErr
	}
	below, err := t.peers.below(authored, scope.Component)
	if err != nil {
		return nil, errors.Wrapf(err, "the pods of part %q", scope.Entry)
	}
	switch {
	case len(below) > 1:
		return refuse("more than one part of it runs pods, which one selector cannot say: write the trait in that model")
	case t.selectors.part == "":
		return refuse("launcher cannot tell which pods are its own, or it runs none")
	}
	pods, _, err := t.peers.partPods(authored, t.selectors.part)
	if err != nil {
		return nil, errors.Wrapf(err, "the pods of part %q", scope.Entry)
	}
	switch {
	case pods.labelled:
		return selectorScope{domain: t.peers.domain, application: t.peers.application}.partLabels(authored, t.selectors.part), nil
	case len(pods.declared) > 0:
		return refuse("its pods carry no label launcher writes, so a networkpolicy trait on it would select nothing: " +
			"write a component of kind networkpolicy with the operator's labels, and let the operator in too")
	}
	return refuse("launcher cannot tell which labels its pods carry")
}

// below returns the names of the components with pods that the component named
// name was lowered into: the parts of a part that is itself a model. One whose
// objects make no pod is none of them.
func (s peerSource) below(authored, name string) ([]string, error) {
	var names []string
	for _, e := range s.entries {
		c := e.component
		if authoredComponent(c) != authored || c.tree != s.tree || !slices.Contains(c.lineage, name) {
			continue
		}
		var got peerPods
		if err := s.add(&got, e, c.Name); err != nil {
			return nil, err
		}
		if (got.labelled || got.unknown || len(got.declared) > 0) && !slices.Contains(names, c.Name) {
			names = append(names, c.Name)
		}
	}
	return names, nil
}

// partPods is what the part named name runs: the emitted component of that name,
// and every one lowered from it, in the tree of the trait that asks (s.tree).
// labelled are the names of those whose pods launcher labels.
func (s peerSource) partPods(authored, name string) (got peerPods, labelled []string, err error) {
	for _, e := range s.entries {
		c := e.component
		if authoredComponent(c) != authored || c.tree != s.tree || c.Name != name && !slices.Contains(c.lineage, name) {
			continue
		}
		var one peerPods
		if err := s.add(&one, e, c.Name); err != nil {
			return peerPods{}, nil, err
		}
		got.labelled, got.unknown = got.labelled || one.labelled, got.unknown || one.unknown
		got.declared = append(got.declared, one.declared...)
		if one.labelled && !slices.Contains(labelled, c.Name) {
			labelled = append(labelled, c.Name)
		}
	}
	return got, labelled, nil
}

// partSelectors is Trait.ComponentPeers for a trait a model wrote.
func (s peerSource) partSelectors(model ModelScope, authored, id string) ([]*metav1.LabelSelector, error) {
	names, ok := model.Entries[id]
	switch {
	case !ok:
		// The id is not quoted: it can come from an input.
		return nil, errors.Errorf("component: not an id of spec.components of model %q, whose entry %q carries the trait; "+
			"it names an entry of the model: a component of the application is let in with a rule on the model's component "+
			"from outside, or with a podSelector", model.Model, model.Entry)
	case len(names) == 0:
		return nil, ErrPeerSwitchedOff
	}
	scope := selectorScope{domain: s.domain, application: s.application}
	var out, declared []*metav1.LabelSelector
	unknown := false
	for _, name := range names {
		got, labelled, err := s.partPods(authored, name)
		if err != nil {
			return nil, err
		}
		unknown = unknown || got.unknown
		declared = append(declared, got.declared...)
		for _, part := range labelled {
			out = append(out, &metav1.LabelSelector{MatchLabels: scope.partLabels(authored, part)})
		}
	}
	out = appendDeclared(out, declared)
	switch {
	case len(out) > 0:
		return out, nil
	case unknown:
		return nil, errors.Errorf("launcher cannot tell which labels the pods of part %q carry; write a podSelector", id)
	}
	return nil, errors.Errorf("part %q runs no pods, so a peer that names it selects nothing", id)
}

// appendDeclared adds each declared selector to out, once.
func appendDeclared(out, declared []*metav1.LabelSelector) []*metav1.LabelSelector {
	for _, sel := range declared {
		if !slices.ContainsFunc(out, func(have *metav1.LabelSelector) bool { return maps.Equal(have.MatchLabels, sel.MatchLabels) }) {
			out = append(out, sel.DeepCopy())
		}
	}
	return out
}

// stampedPodKinds are the kinds whose pods carry the labels launcher puts on a
// component's objects: a Pod itself, and what has a pod template it labels.
var stampedPodKinds = []schema.GroupKind{
	{Kind: "Pod"}, {Kind: "ReplicationController"},
	{Group: "apps", Kind: "DaemonSet"}, {Group: "apps", Kind: "Deployment"},
	{Group: "apps", Kind: "ReplicaSet"}, {Group: "apps", Kind: "StatefulSet"},
	{Group: "batch", Kind: "CronJob"}, {Group: "batch", Kind: "Job"},
}

const (
	peerOutOfReach    = "a peer by component reaches only pods of the application's namespace; write namespaceSelector and podSelector"
	peerRemoteCluster = "a peer by component reaches only pods of this cluster; write ipBlock"
)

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
	// cancellation is TransformContext.Cancellation, for the endpoint query.
	cancellation context.Context
	// tree is that of the component carrying the trait that asks (Component.tree).
	tree *Origin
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
	out = appendDeclared(out, got.declared)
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
		// A release says where its pods run, which is read below.
		if _, release := e.config.(ChartReleaseConfig); !release {
			got.labelled = true
			return nil
		}
	case podsUnknown:
		// What the config says of them is read below.
	}
	known := false
	if release, ok := e.config.(ChartReleaseConfig); ok {
		target, remote := release.ReleasePlacement()
		switch {
		case remote:
			return errors.Errorf("component %q runs a workload on another cluster: %s", name, peerRemoteCluster)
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
			var held peerPods
			if err := addRenderedPods(&held, rendered, name, namespace); err != nil {
				return err
			}
			// Objects that make no pods: a declared endpoint does not make any.
			if !held.labelled && !held.unknown {
				return nil
			}
			got.labelled, got.unknown = got.labelled || held.labelled, got.unknown || held.unknown
		}
	}
	component := e.component
	// Nil, or an allocator that holds the caller's context and nothing else.
	var run *NameAllocator
	if s.cancellation != nil {
		run = NewNameAllocator()
		run.cancellation = s.cancellation
	}
	endpoints, err := s.transformer.componentEndpoints(&component, s.application, s.namespace, s.naming, run, true, s.sourceLevel, component.selectors)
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
			var ns string
			switch {
			case ok && slices.Contains(stampedPodKinds, gvk.GroupKind()):
				ns = obj.GetNamespace()
			case ok && gvk.Group == helmv2.GroupVersion.Group && gvk.Kind == helmv2.HelmReleaseKind:
				// Launcher labels the pods of a release written out here too
				// (stampComponentLabel), where they are.
				target, remote, err := releaseObjectPlacement(obj)
				if err != nil {
					return errors.Wrapf(err, "component %q", name)
				}
				if remote {
					return errors.Errorf("component %q runs a workload on another cluster: %s", name, peerRemoteCluster)
				}
				ns = cmp.Or(target, obj.GetNamespace())
			case !ok || !makesNoPods(gvk.GroupKind()) && gvk.GroupKind() != crdKind:
				got.unknown = true
				continue
			default:
				continue
			}
			if ns != "" && ns != namespace {
				if rendered.Sensitive {
					// The namespace can repeat a sensitive value.
					return errors.Errorf("component %q runs a workload in another namespace: %s", name, peerOutOfReach)
				}
				return errors.Errorf("component %q runs a workload in namespace %q: %s", name, ns, peerOutOfReach)
			}
			got.labelled = true
		}
	}
	return nil
}

// CheckPolicyPods refuses a NetworkPolicy that selects the pods of the trait's
// own component by launcher's labels where it would select none of them, and
// warns where it selects some and misses an operator's (go-kure/launcher#2276).
// Where no transform applies the trait it is nil.
func (t Trait) CheckPolicyPods() error {
	if t.peers.transformer == nil {
		return nil
	}
	missed, err := t.peers.checkPolicyPods(t.selectors.component)
	if missed {
		t.Warnf("the policy misses pods an operator makes, which lack launcher's labels")
	}
	return err
}

// writePolicy ends a refusal of CheckPolicyPods: the policy to write instead.
const writePolicy = `write a component of type "networkpolicy" whose podSelector `

// policyPods is what a policy by launcher's labels finds in the emitted
// components of one authored component.
type policyPods struct {
	selected, unknown, operator bool
	// fields are where the operator objects hand labels on to their pods, in the
	// objects' order.
	fields []policyField
}

// policyField is the field of one operator object, which a refusal names where
// the object's source is not sensitive.
type policyField struct {
	name      string
	sensitive func() bool
}

// checkPolicyPods is Trait.CheckPolicyPods for the component name. One labelled
// part admits it, unless a release, or a workload launcher reads, runs
// elsewhere; missed says an operator's pods stand beside it.
func (s peerSource) checkPolicyPods(name string) (missed bool, err error) {
	var got policyPods
	for _, e := range s.entries {
		if authoredComponent(e.component) != name {
			continue
		}
		if err := s.addPolicyPods(&got, e, name); err != nil {
			return false, err
		}
	}
	switch {
	case got.selected:
		return got.operator, nil
	case got.operator:
		labels := selectorScope{domain: s.domain, application: s.application}.labels(name)
		var written []string
		for _, key := range slices.Sorted(maps.Keys(labels)) {
			written = append(written, fmt.Sprintf("%q", key+": "+labels[key]))
		}
		write := writePolicy + "holds the labels the operator writes"
		if i := slices.IndexFunc(got.fields, func(f policyField) bool { return !f.sensitive() }); i >= 0 {
			write = fmt.Sprintf("write the labels %s in %s, or %sholds the operator's labels",
				strings.Join(written, " and "), got.fields[i].name, writePolicy)
		}
		refused := fmt.Sprintf("the policy would select no pod of component %q: an operator makes them, without launcher's labels", name)
		// Beside a part launcher cannot tell, it may select some.
		if got.unknown {
			refused = fmt.Sprintf("the policy would miss pods an operator makes for component %q, which lack launcher's labels", name)
		}
		return false, errors.Errorf("%s; %s, and let the operator in", refused, write)
	case got.unknown:
		return false, errors.Errorf("launcher cannot tell which labels the pods of component %q carry, so the policy may select none; "+
			"%sholds their labels, and let an operator that manages them in", name, writePolicy)
	}
	return false, errors.Errorf("component %q runs no pods, so the policy would select none; remove the trait, or "+
		"%snames the pods you mean", name, writePolicy)
}

// addPolicyPods adds to got what the entry e of the component name runs, read
// off its objects where its config does not say.
func (s peerSource) addPolicyPods(got *policyPods, e componentEntry, name string) error {
	// Asked of the handler's own config, and only to word a refusal, since the
	// answer can cost a render: a refusal quotes nothing of a sensitive source.
	asked := sync.OnceValue(func() bool {
		if e.sensitive == nil {
			return false
		}
		_, sensitive := e.sensitive.RenderWithoutSensitiveValues()
		return sensitive
	})
	release, isRelease := e.config.(ChartReleaseConfig)
	switch {
	case e.pods == podsNone:
		return nil
	case isRelease:
		target, remote := release.ReleasePlacement()
		if err := s.releaseElsewhere(name, target, remote, asked); err != nil {
			return err
		}
		got.selected = true
		return nil
	case e.pods == podsRun:
		got.selected = true
		return nil
	}
	var rendered RenderedObjects
	isRendered := false
	if renderer, ok := e.config.(ObjectRenderer); ok {
		var err error
		if rendered, isRendered, err = renderer.RenderedObjects(); err != nil {
			return errors.Wrapf(err, "component %q", name)
		}
	}
	if !isRendered {
		objects, err := e.config.Generate(e.app)
		if err != nil {
			return errors.Wrapf(err, "component %q", name)
		}
		rendered.Objects = objects
	}
	var held policyPods
	sensitive := func() bool { return rendered.Sensitive || asked() }
	for _, object := range rendered.Objects {
		for _, obj := range entryObjects(object) {
			if err := s.addPolicyObject(&held, obj, name, sensitive); err != nil {
				return err
			}
		}
	}
	got.selected = got.selected || held.selected
	got.unknown = got.unknown || held.unknown
	got.operator = got.operator || held.operator
	got.fields = append(got.fields, held.fields...)
	return nil
}

// addPolicyObject adds to got the pods of one object of the component name.
// sensitive says whether a refusal may quote nothing of it.
func (s peerSource) addPolicyObject(got *policyPods, obj client.Object, name string, sensitive func() bool) error {
	gvk, ok := objectGroupVersionKind(obj)
	// A Go type that states a kind and no apiVersion is what its type says.
	if ok && gvk.Version == "" {
		if typed, known := registeredKind(obj); known {
			gvk = typed
		}
	}
	switch {
	case !ok:
		got.unknown = true
		return nil
	case gvk.Group == helmv2.GroupVersion.Group && gvk.Kind == helmv2.HelmReleaseKind:
		target, remote, err := releaseObjectPlacement(obj)
		if err != nil {
			return errors.Wrapf(err, "component %q", name)
		}
		if err := s.releaseElsewhere(name, cmp.Or(target, obj.GetNamespace()), remote, sensitive); err != nil {
			return err
		}
		got.selected = true
		return nil
	}
	labels := selectorScope{domain: s.domain, application: s.application}.labels(name)
	// on holds the labels written where they reach every pod of the object,
	// some those written anywhere that reaches a pod of it.
	on, some := map[string]bool{}, map[string]bool{}
	field := ""
	for _, k := range operatorMetadataKinds {
		if k.group != gvk.Group || k.kind != gvk.Kind || k.holder.noPods {
			continue
		}
		if k.holder.allPods {
			field = cmp.Or(field, strings.Join(k.holder.path, ".")+".labels of its "+gvk.Kind)
		}
		content, err := objectContent(obj)
		if err != nil {
			return errors.Wrapf(err, "component %q", name)
		}
		for _, path := range k.holder.noPodsWhere {
			set, err := objectSet(content, path)
			if err != nil {
				return errors.Wrapf(err, "component %q", name)
			}
			// The operator makes no pod for this object, so it adds nothing.
			if set {
				return nil
			}
		}
		all, err := k.holder.held(content)
		if err != nil {
			return errors.Wrapf(err, "component %q", name)
		}
		for _, held := range all {
			written, _, err := objectField(held.metadata, "labels")
			if err != nil {
				return errors.Wrapf(err, "component %q", name)
			}
			for key, value := range labels {
				some[key] = some[key] || written[key] == value
				on[key] = on[key] || k.holder.allPods && written[key] == value
			}
		}
	}
	stamped := slices.Contains(stampedPodKinds, gvk.GroupKind())
	if field == "" && !stamped {
		got.unknown = got.unknown || !makesNoPods(gvk.GroupKind()) && gvk.GroupKind() != crdKind
		return nil
	}
	if ns := obj.GetNamespace(); ns != "" && ns != s.namespace {
		const why = "so it would select no pod of it; move the workload to that namespace, or remove the trait"
		if sensitive() {
			// The workload's name and namespace can repeat a sensitive value.
			return errors.Errorf("component %q runs a workload outside namespace %q, the application's, and the policy is in it, %s",
				name, s.namespace, why)
		}
		return errors.Errorf("component %q: %s/%s is in namespace %q and the policy in namespace %q, %s",
			name, gvk.Kind, obj.GetName(), ns, s.namespace, why)
	}
	if stamped {
		got.selected = true
		return nil
	}
	lacks := func(held map[string]bool) bool {
		return slices.ContainsFunc(slices.Collect(maps.Keys(labels)), func(key string) bool { return !held[key] })
	}
	switch {
	case !lacks(on):
		got.selected = true
	// Some of its pods carry them, and launcher cannot tell which.
	case !lacks(some):
		got.unknown = true
	default:
		got.operator = true
		got.fields = append(got.fields, policyField{field, sensitive})
	}
	return nil
}

// releaseElsewhere refuses a release whose pods are not where the policy is.
func (s peerSource) releaseElsewhere(name, target string, remote bool, sensitive func() bool) error {
	switch {
	case remote:
		return errors.Errorf("component %q runs a release on another cluster, where this policy is not made, "+
			"so it would select no pod there; remove the trait", name)
	case target == "" || target == s.namespace:
		return nil
	case sensitive():
		// The namespace can repeat a sensitive value.
		return errors.Errorf("component %q runs a release in another namespace than the policy's, "+
			"so it would select no pod there; remove the trait", name)
	}
	return errors.Errorf("component %q runs a release in namespace %q, and this policy is made in the application's namespace, "+
		"so it would select no pod there; remove the trait", name, target)
}

// crdKind makes no pods. It is not among podlessKinds, which say what a
// selector of a part means.
var crdKind = schema.GroupKind{Group: "apiextensions.k8s.io", Kind: "CustomResourceDefinition"}

// releaseObjectPlacement is ChartReleaseConfig.ReleasePlacement read off a
// HelmRelease object, typed or unstructured.
func releaseObjectPlacement(obj client.Object) (namespace string, remote bool, err error) {
	// objectContent keeps the numbers of its values exact.
	content, err := objectContent(obj)
	if err != nil {
		return "", false, errors.Wrap(err, "read a HelmRelease")
	}
	spec, _ := content["spec"].(map[string]any)
	namespace, _ = spec["targetNamespace"].(string)
	return namespace, spec["kubeConfig"] != nil, nil
}
