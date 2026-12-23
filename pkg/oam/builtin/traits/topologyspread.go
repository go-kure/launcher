package traits

import (
	"maps"
	"slices"

	"github.com/go-kure/kure/pkg/stack"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin"
	"github.com/go-kure/launcher/pkg/oam/builtin/components"
)

// TopologySpreadHandler handles OAM topology-spread traits.
//
// The trait applies launcher's default topology-spread opinion — the one the
// webservice and worker kinds apply from their `topologySpread` property,
// components.BuildTopologySpreadConstraints — to the typed Deployment its
// `workload` property names, or to the only workload the component generates
// (built by a launcher kind, decoded from a manifests source or rendered from a
// helmtemplate chart; a Deployment passed through as raw, unstructured output is
// not inspected). A component that builds several workloads needs `workload`,
// and one that names a workload that is not a Deployment is refused. It makes
// that opinion available on a kind that carries none of its own (`deployment`),
// so a document or a lowering rule can ask for it explicitly. `workload` is the
// trait's only property; the engine-owned ones every trait accepts (`scope`) are
// let through.
//
// Without a matching scaler, the replica count is read from the generated
// Deployment's spec.replicas, so it is the count after the environment policy
// ran: the transformer applies the policy to the component config before any
// trait (pkg/oam transform.go, createApplications then applyTraits), and the
// decorator only sees the object at Generate time. That is the same count the
// role kinds evaluate their own opinion against.
//
// Under a scaler the HorizontalPodAutoscaler owns the count and a
// launcher-built Deployment has no spec.replicas (go-kure/launcher#1179); an
// adopted one keeps its own, which is then ignored. The count is then the
// scaler's effective minReplicas, final after its policy ran: the pods that
// always exist. The trait finds the scaler at Generate, among the
// applications of the bundle it was applied to, so the order of the traits
// does not matter. The scaler's config sits under the ownership wrapper by
// then, so it is read through oam.UnwrapConfig (replicaScaler).
type TopologySpreadHandler struct{}

// CanHandle returns true for the "topology-spread" trait type.
func (h *TopologySpreadHandler) CanHandle(traitType string) bool {
	return traitType == "topology-spread"
}

// PropertySchema declares the topology-spread trait's properties: only the
// workload it writes (the constraints themselves are launcher's own opinion).
func (h *TopologySpreadHandler) PropertySchema() map[string]oam.PropertySchema {
	return targetPropertiesFor(false, "The Deployment to spread, as Deployment/<name>, or a list of them. May be left out when the component builds exactly one workload. The trait writes Deployments only: naming another kind is refused.")
}

// ValidateAndApplyDefaults rejects any key in a ClusterProfile capability
// rendering for this no-rendering trait, at profile evaluation. It is the only
// place a rendered engine-owned key (`scope`) can be told apart from an
// authored one: the rendering is merged into the trait's properties before
// Apply, after the engine already chose the "<type>.<scope>" binding, so a
// rendered `scope` selects nothing and would otherwise build silently.
func (h *TopologySpreadHandler) ValidateAndApplyDefaults(rendering map[string]any) (map[string]any, error) {
	if _, err := builtin.DecodeStrict[builtin.TopologySpreadRendering](rendering); err != nil {
		return nil, errors.Wrap(err, "topology-spread rendering")
	}
	return rendering, nil
}

// Apply wraps app.Config with a topologySpreadConfig decorator. A property is
// refused by name: the schema is empty, and a key that silently did nothing
// would read as a knob the trait does not have. That covers a key merged in
// from a ClusterProfile capability rendering as well as an authored one.
//
// The engine-owned keys (oam.IsEngineTraitProperty — today `scope`, which
// selects the "<type>.<scope>" capability binding) are not the trait's: they
// are legal on every authored trait and the engine has already consumed them
// by the time Apply runs, so they are let through. Apply cannot tell an
// authored `scope` from one merged in from a rendering; a rendered one is
// refused earlier, by ValidateAndApplyDefaults at profile evaluation.
func (h *TopologySpreadHandler) Apply(trait *oam.Trait, app *stack.Application, bundle *stack.Bundle) error {
	var props map[string]any
	if trait != nil {
		props = trait.Properties
		// Sorted, so a trait with several keys always names the same one.
		for _, key := range slices.Sorted(maps.Keys(props)) {
			if key != "workload" && !oam.IsEngineTraitProperty(key) {
				return errors.Errorf("topology-spread: unknown property %q; the trait takes workload only", key)
			}
		}
	}
	target, err := parseTargets("topology-spread", props, false)
	if err != nil {
		return err
	}
	config := &topologySpreadConfig{decoratorBase: decoratorBase{Inner: app.Config}, bundle: bundle, app: app, target: target}
	if trait != nil {
		selector, err := trait.PartSelectorLabels(app.Name)
		if err != nil {
			return err
		}
		config.selectorLabels = selector
	}
	app.Config = wrapIfAugmenter(config, app.Config)
	return nil
}

// topologySpreadConfig wraps an ApplicationConfig and stamps the default
// topology spread constraints onto every Deployment its Generate returns.
type topologySpreadConfig struct {
	decoratorBase
	// bundle is the bundle the trait was applied to. Generate reads the
	// scaler among its applications; the pointer stays valid when the
	// transform reorders the applications.
	bundle *stack.Bundle
	// app is the application the trait decorates: BuiltinDefaults generates the
	// inner config's objects for it, as Generate does.
	app *stack.Application
	// target names the Deployments the trait writes.
	target targetSpec
	// selectorLabels are the part's (oam.Trait.PartSelectorLabels).
	selectorLabels map[string]string
}

// stampedLabels returns the selector labels a transform puts on every pod
// template it generates, nil outside one: a `manifests` Deployment generated
// without the transform has neither on its pods, and a spread selector naming
// them would count no pod. There is an application label only under a
// transform.
func (c *topologySpreadConfig) stampedLabels() map[string]string {
	if len(c.selectorLabels) < 2 {
		return nil
	}
	return c.selectorLabels
}

// deployments resolves the target among the generated objects and returns the Deployments it
// names. found is false when the component generates no workload at all, which Generate
// refuses with its own words. A named or only workload that is not a Deployment is refused: the
// trait reads a Deployment's replicas and scaler, and writes nothing else.
func (c *topologySpreadConfig) deployments(app *stack.Application, objects []*client.Object) (deps []*appsv1.Deployment, found bool, err error) {
	if len(workloadRefs(objects)) == 0 {
		return nil, false, nil
	}
	ctx := targetContext{trait: "topology-spread", component: decoratedComponent(c.decoratorBase, app), what: []string{"topology-spread"}}
	targets, err := c.target.resolve(ctx, objects)
	if err != nil {
		return nil, true, err
	}
	for _, t := range targets {
		dep, ok := t.workload.object.(*appsv1.Deployment)
		if !ok || dep == nil {
			return nil, true, errors.Errorf("topology-spread: %s/%s is not a Deployment; the trait writes Deployments only, so name a Deployment with workload",
				t.workload.kind, t.workload.name)
		}
		deps = append(deps, dep)
	}
	return deps, true, nil
}

// scaledMinReplicas returns the effective minReplicas of the scaler that
// scales dep, and whether there is one: an application of the bundle in the
// namespace of dep whose config reports dep's name as its target and a minimum
// above 0. The namespace of dep is its own when a manifests source or a chart
// render set one, and the namespace of app otherwise. The scaler's
// HorizontalPodAutoscaler lives in the namespace of the scaler's application
// and finds its target there. The first such application in bundle order wins.
// A scaler that scales another object does not count, and neither does one that
// scales another kind: a StatefulSet and a Deployment may share a name in one
// namespace (go-kure/launcher#1268), and the scaler of the first says nothing
// about the second.
func (c *topologySpreadConfig) scaledMinReplicas(app *stack.Application, dep *appsv1.Deployment) (int32, bool) {
	if c.bundle == nil {
		return 0, false
	}
	namespace := dep.Namespace
	if namespace == "" {
		namespace = app.Namespace
	}
	for _, a := range c.bundle.Applications {
		if a == nil || a.Namespace != namespace {
			continue
		}
		s, ok := oam.UnwrapConfig(a.Config).(replicaScaler)
		if !ok {
			continue
		}
		if k, ok := s.(scaleTargetKinder); ok && k.ScaleTargetKind() != "Deployment" {
			continue
		}
		if target, minReplicas := s.ScaledReplicas(); target == dep.Name && minReplicas > 0 {
			return minReplicas, true
		}
	}
	return 0, false
}

// Generate delegates to the inner config, then applies the constraints to the
// typed *appsv1.Deployment the target names — one a launcher kind builds, or one
// a manifests source or a helmtemplate chart render decodes. A Deployment emitted
// as unstructured output (passthrough) is not inspected, like every other
// Deployment-decorating trait. A component with no typed workload is an
// error: the trait would otherwise be accepted and do nothing.
func (c *topologySpreadConfig) Generate(app *stack.Application) ([]*client.Object, error) {
	objects, err := c.Inner.Generate(app)
	if err != nil {
		return nil, err
	}
	deps, found, err := c.deployments(app, objects)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, errors.Errorf("topology-spread: component %q generates no Deployment the trait can act on; it needs a Deployment built by a launcher kind, decoded from a manifests source or rendered from a helmtemplate chart, and a Deployment passed through as raw, unstructured output (passthrough) is not inspected", app.Name)
	}
	// Every constraint is worked out before any is written, so a refused Deployment
	// leaves no other one half changed.
	all := make([][]corev1.TopologySpreadConstraint, len(deps))
	for i, dep := range deps {
		scaled, underScaler := c.scaledMinReplicas(app, dep)
		if all[i], err = topologySpreadFor(dep, c.stampedLabels(), scaled, underScaler); err != nil {
			return nil, err
		}
	}
	for i, dep := range deps {
		dep.Spec.Template.Spec.TopologySpreadConstraints = all[i]
	}
	return objects, nil
}

// topologySpreadFor returns the pod-template topology spread constraints dep
// gets from its replica count and selector, nil at one replica or fewer. The
// count is its own spec.replicas, or scaledMin, the minReplicas of the scaler
// that scales it, when underScaler. Generate sets the result and BuiltinDefaults
// reads it, so the report and the object cannot disagree.
//
// Constraints already on the pod template are refused rather than merged: they
// come either from the component's raw `topologySpreadConstraints` or from a
// role kind's own `topologySpread` default, and two sources for one field
// would leave the result depending on which a reader assumed won.
//
// The spread selector is the Deployment's own spec.selector.matchLabels with
// own, the labels a transform stamps on the pods (stampedLabels), added: a
// selector a `deployment` author or a manifest wrote would else count other
// applications' pods (go-kure/launcher#2075). A selector that is missing, has no matchLabels, or also carries
// matchExpressions cannot be expressed through that helper without widening
// it, so it is refused rather than approximated. The selector is checked
// before the replica count is consulted: the count can come from the
// environment policy, or from the scaler's minReplicas when one matches, and a
// check that only ran once constraints were due would let one document build in
// one environment and fail in another.
func topologySpreadFor(dep *appsv1.Deployment, own map[string]string, scaledMin int32, underScaler bool) ([]corev1.TopologySpreadConstraint, error) {
	if n := len(dep.Spec.Template.Spec.TopologySpreadConstraints); n > 0 {
		return nil, errors.Errorf(
			"topology-spread: Deployment %q already carries %d topologySpreadConstraints (authored on the component, or from its own topologySpread default); remove them, or set topologySpread: false, or drop the trait",
			dep.Name, n)
	}
	sel := dep.Spec.Selector
	if sel == nil || len(sel.MatchLabels) == 0 || len(sel.MatchExpressions) > 0 {
		return nil, errors.Errorf(
			"topology-spread: Deployment %q needs a selector made of matchLabels only to derive the spread selector from",
			dep.Name)
	}
	replicas := int32(1) // the API default for an unset spec.replicas
	switch {
	case underScaler:
		// The HPA owns the count, so the Deployment's own is unset or unused:
		// the scaler's minimum is the number of pods that always exist.
		replicas = scaledMin
	case dep.Spec.Replicas != nil:
		replicas = *dep.Spec.Replicas
	}
	// The map is a new one, so the constraints never alias the Deployment's own
	// selector. BuildTopologySpreadConstraints returns nil at one replica or
	// fewer, which leaves the field unset.
	match := maps.Clone(sel.MatchLabels)
	maps.Copy(match, own)
	return components.BuildTopologySpreadConstraints(replicas, match), nil
}

// BuiltinDefaults implements oam.BuiltinDefaultReporter: the constraints the
// trait writes onto a Deployment, which are launcher's own opinion and have no
// property of the trait (it takes none). It generates the inner config's
// objects as Generate does and asks topologySpreadFor of each typed Deployment,
// so a Deployment at one replica, one that is refused, and a config that does
// not generate report nothing: Generate raises the last two itself. The runtime
// reads it once every trait has applied (go-kure/launcher#1580), so a scaler
// applied after this trait has decided the count by then.
func (c *topologySpreadConfig) BuiltinDefaults() []oam.BuiltinDefault {
	if c.app == nil {
		return nil
	}
	objects, err := c.Inner.Generate(c.app)
	if err != nil {
		return nil
	}
	deps, _, err := c.deployments(c.app, objects)
	if err != nil {
		// Generate raises the refusal itself.
		return nil
	}
	filled := false
	for _, dep := range deps {
		scaled, underScaler := c.scaledMinReplicas(c.app, dep)
		constraints, err := topologySpreadFor(dep, c.stampedLabels(), scaled, underScaler)
		if err != nil {
			// Generate stops at the first refused Deployment and the build fails.
			return nil
		}
		filled = filled || len(constraints) > 0
	}
	if !filled {
		return nil
	}
	return []oam.BuiltinDefault{{Path: "topologySpreadConstraints", Ref: "topology-spread.topologySpreadConstraints"}}
}
