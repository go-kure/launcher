package traits

import (
	"fmt"
	"maps"
	"reflect"
	"slices"
	"sync/atomic"

	"github.com/go-kure/kure/pkg/stack"
	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/labels"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin/components"
	"github.com/go-kure/launcher/pkg/oam/internal/ingressnginx"
	"github.com/go-kure/launcher/pkg/oam/internal/routeclaim"
)

// MetadataHandler handles OAM metadata traits (go-kure/launcher#1912): it stamps
// the labels and annotations an author chose on what the component generates.
//
// Three properties, each the one a kind component already has, with the same
// rules (the trait reads them through the kinds' own readers, so a kind and the
// trait refuse the same input):
//
//   - `labels` and `annotations` go on the metadata of every object the
//     component's own application generates, typed or unstructured. They are the
//     `labels` and `annotations` of a kind component (oam.ParseObjectMetadata).
//   - `podMetadata` (`labels` and `annotations`) goes on the pod template of the
//     typed workload `workload` names, or of the only one the component generates,
//     and on nothing else (components.ParsePodMetadata). A component with no such
//     workload refuses it, and so does one with several and no `workload`.
//
// Not stamped: the objects another trait of the component generates (its own
// application), a pod template of an object passed through as raw, unstructured
// output, and what a chart or an operator renders.
//
// The trait never writes a selector. After it stamps a pod template, a workload
// whose own selector no longer matches that template is refused, so a stamped
// label cannot take pods out of the workload that owns them. A key the component
// already set to another value is refused, never replaced. The keys a consumer
// reserves (TransformContext.ReservedMetadataKeys) and a foreign value of the
// application or the component label are refused by the ownership wrapper that
// checks every object after the traits have run: the handler cannot see that
// list.
type MetadataHandler struct{}

// CanHandle returns true for the "metadata" trait type.
func (h *MetadataHandler) CanHandle(traitType string) bool {
	return traitType == "metadata"
}

const (
	metadataPodProperty = "podMetadata"
	// metadataWorkloadProperty names the workload podMetadata goes on (targetProperties).
	metadataWorkloadProperty = "workload"
)

// PropertySchema declares the metadata trait's properties.
func (h *MetadataHandler) PropertySchema() map[string]oam.PropertySchema {
	stringMap := oam.PropertySchema{Type: oam.PropertyTypeObject, AdditionalProperties: true}
	labels := stringMap
	labels.Description = "Labels for every object the component generates, as a map of strings. A null entry reads as left out."
	annotations := stringMap
	annotations.Description = "Annotations for every object the component generates, as a map of strings. A null entry reads as left out."
	podLabels := stringMap
	podLabels.Description = "Labels for the pod template, as a map of strings."
	podAnnotations := stringMap
	podAnnotations.Description = "Annotations for the pod template, as a map of strings."
	schema := targetPropertiesFor(false, "The workload whose pod template podMetadata goes on, as <Kind>/<name> (for example Deployment/web), or a list of them. It applies to podMetadata only: labels and annotations still go on every object. May be left out when the component builds exactly one workload.")
	maps.Copy(schema, map[string]oam.PropertySchema{
		oam.ObjectLabelsProperty:      labels,
		oam.ObjectAnnotationsProperty: annotations,
		metadataPodProperty: {
			Type:        oam.PropertyTypeObject,
			Description: "Labels and annotations of the pod template of the named workloads (workload). Pod template only, never a selector. The controller's update strategy decides whether a change reaches existing pods. Refused: a component with no such workload, a Pod (it has no template), and a workload whose selector would no longer match its pod template.",
			Properties: map[string]oam.PropertySchema{
				"labels":      podLabels,
				"annotations": podAnnotations,
			},
		},
	})
	return schema
}

// Apply reads and checks the three properties and wraps app.Config with a
// metadataConfig decorator. A key that is no property is refused by name.
func (h *MetadataHandler) Apply(trait *oam.Trait, app *stack.Application, _ *stack.Bundle) error {
	var props map[string]any
	if trait != nil {
		props = trait.Properties
	}
	for _, key := range slices.Sorted(maps.Keys(props)) {
		switch key {
		case oam.ObjectLabelsProperty, oam.ObjectAnnotationsProperty, metadataPodProperty, metadataWorkloadProperty:
		default:
			return errors.Errorf("metadata: unknown property %q; the trait takes labels, annotations, podMetadata and workload", key)
		}
	}
	target, err := parseTargets("metadata", props, false)
	if err != nil {
		return err
	}
	object, err := oam.ParseObjectMetadata(props[oam.ObjectLabelsProperty], props[oam.ObjectAnnotationsProperty])
	if err != nil {
		return errors.Wrap(err, "metadata")
	}
	pod, err := components.ParsePodMetadata(props)
	if err != nil {
		return errors.Wrap(err, "metadata")
	}
	cfg := &metadataConfig{decoratorBase: decoratorBase{Inner: app.Config}, object: object, pod: pod, target: target}
	if trait != nil {
		if origin, ok := trait.Origin(); ok && origin.Position == oam.PositionTrait && origin.TraitType != "metadata" {
			cfg.writtenBy = origin.TraitType
		}
	}
	if !cfg.hasPod() {
		if err := refuseIdleTarget("metadata", target, metadataPodProperty); err != nil {
			return err
		}
	}
	app.Config = wrapIfAugmenter(cfg, app.Config)
	return nil
}

// metadataConfig wraps an ApplicationConfig and stamps the authored labels and
// annotations onto what its Generate returns.
type metadataConfig struct {
	decoratorBase
	object oam.ObjectMetadata
	pod    components.PodMetadata
	// target names the workloads whose pod template podMetadata goes on. It reaches
	// podMetadata only: labels and annotations go on every object.
	target targetSpec
	// writtenBy is the type of the trait whose rule wrote this one, "" for a
	// `metadata` trait no trait rule wrote.
	writtenBy string
}

// ruleMetadataTraits names this config's writtenBy after those of the decorators
// inside it, so a refusal names the trait whose rule wrote the value that is
// already there, too.
func (c *metadataConfig) ruleMetadataTraits() []string {
	traits := c.decoratorBase.ruleMetadataTraits()
	if name := fmt.Sprintf("trait %q", c.writtenBy); c.writtenBy != "" && !slices.Contains(traits, name) {
		traits = append(traits, name)
	}
	return traits
}

// hasPod reports whether the trait carries pod template metadata.
func (c *metadataConfig) hasPod() bool {
	return len(c.pod.Labels) > 0 || len(c.pod.Annotations) > 0
}

// Generate delegates to the inner config, then stamps every object it returns.
// Each object gets maps of its own (ObjectMetadata.ApplyTo and
// PodMetadata.ApplyTo copy), so no two objects share one and a later Generate is
// not touched by an edit of this one's result.
func (c *metadataConfig) Generate(app *stack.Application) ([]*client.Object, error) {
	objects, err := c.Inner.Generate(app)
	if err != nil {
		return nil, err
	}
	// The pod template part is the only one the target reaches. Every template is worked
	// out on a copy and checked before anything is written, so a refused target (an unknown
	// workload, a Pod, a selector the labels would break) leaves every object as it was.
	type stamped struct{ tmpl, copy *corev1.PodTemplateSpec }
	var pods []stamped
	if c.hasPod() {
		ctx := targetContext{trait: "metadata", component: decoratedComponent(c.decoratorBase, app), what: []string{metadataPodProperty}}
		targets, err := c.target.resolve(ctx, objects)
		if err != nil {
			return nil, err
		}
		for _, t := range targets {
			obj := t.workload.object
			tmpl := workloadPodTemplate(obj)
			if tmpl == nil {
				return nil, errors.Errorf("metadata: %s %q has no pod template, so %s applies to nothing there; a Pod's own metadata is its object metadata, which labels and annotations set", t.workload.kind, t.workload.name, metadataPodProperty)
			}
			cp := tmpl.DeepCopy()
			if err := c.pod.ApplyTo(obj, cp); err != nil {
				return nil, errors.Wrapf(err, "metadata: %s", describeObject(obj))
			}
			if err := checkSelectorMatchesTemplate(obj, cp); err != nil {
				return nil, err
			}
			pods = append(pods, stamped{tmpl, cp})
		}
	}
	for _, objPtr := range objects {
		if objPtr == nil || isNilObject(*objPtr) {
			continue
		}
		// An unstructured list envelope stands for its members when Flux applies it,
		// so each member is stamped beside the envelope (the ownership wrapper labels
		// them the same way).
		for _, applied := range oam.AppliedSelfAndMembers(*objPtr) {
			if err := c.object.ApplyTo(applied); err != nil {
				where := describeObject(applied)
				if traits := c.ruleMetadataTraits(); len(traits) > 0 {
					where = fmt.Sprintf("component %q: %s, which takes metadata from %s", decoratedComponent(c.decoratorBase, app), where, wordList(traits))
				}
				return nil, errors.Wrapf(err, "metadata: %s", where)
			}
		}
	}
	for _, p := range pods {
		p.tmpl.ObjectMeta = p.copy.ObjectMeta
	}
	return objects, nil
}

// RouteClaims forwards the inner route's addresses, read as the annotations the
// trait adds say.
func (c *metadataConfig) RouteClaims() []oam.RouteClaim {
	return routeclaim.Annotate(c.decoratorBase.RouteClaims(), c.object.Annotations)
}

// RewritePaths forwards to the inner route, and where that takes a path of host,
// holds the annotations the trait adds to what a pattern allows.
func (c *metadataConfig) RewritePaths(class, host string, write oam.PathWriter) error {
	// The inner route keeps the writer for Generate, which a caller may run at once.
	var takes atomic.Bool
	err := c.decoratorBase.RewritePaths(class, host, func(path, pathType string) (string, string, error) {
		takes.Store(true)
		return write(path, pathType)
	})
	if err != nil || !takes.Load() {
		return err
	}
	return ingressnginx.CheckAnnotations(c.object.Annotations, nil)
}

// PodTemplateLabels reports the labels the pod template carries once the trait
// has stamped it (podTemplateLabeler, which a sibling group reads to tell whether
// a service selects a member's pods). A config that runs no pods stays nil. The
// labels the inner config gave win, as ApplyTo refuses another value for them.
func (c *metadataConfig) PodTemplateLabels() map[string]string {
	inner := c.decoratorBase.PodTemplateLabels()
	if inner == nil {
		return nil
	}
	out := maps.Clone(c.pod.Labels)
	if out == nil {
		out = make(map[string]string, len(inner))
	}
	maps.Copy(out, inner)
	return out
}

// checkSelectorMatchesTemplate refuses a workload whose own selector does not
// select its pod template after the trait stamped it: the cluster refuses such a
// workload, and the pods would not be the workload's. A workload with no selector
// (a Job, whose selector the cluster generates) has nothing to hold.
func checkSelectorMatchesTemplate(obj client.Object, tmpl *corev1.PodTemplateSpec) error {
	var selector *metav1.LabelSelector
	switch o := obj.(type) {
	case *appsv1.Deployment:
		selector = o.Spec.Selector
	case *appsv1.StatefulSet:
		selector = o.Spec.Selector
	case *appsv1.DaemonSet:
		selector = o.Spec.Selector
	case *appsv1.ReplicaSet:
		selector = o.Spec.Selector
	case *batchv1.Job:
		// Nil unless the Job sets manualSelector: the cluster generates the selector
		// otherwise, and a generated one matches the template whatever it carries.
		selector = o.Spec.Selector
	case *corev1.ReplicationController:
		if len(o.Spec.Selector) > 0 {
			selector = &metav1.LabelSelector{MatchLabels: o.Spec.Selector}
		}
	default:
	}
	if selector == nil {
		return nil
	}
	sel, err := metav1.LabelSelectorAsSelector(selector)
	if err != nil {
		return errors.Wrapf(err, "metadata: %s: the selector cannot be read", describeObject(obj))
	}
	if !sel.Matches(labels.Set(tmpl.Labels)) {
		return errors.Errorf("metadata: %s: with %s the pod template labels %v no longer match the workload's own selector %q; the cluster refuses such a workload. Remove the label that breaks the selector", describeObject(obj), metadataPodProperty, tmpl.Labels, sel.String())
	}
	return nil
}

// describeObject names obj for a refusal: its kind (the Go type's for a typed
// object, whatever it states for an unstructured one) and its name.
func describeObject(obj client.Object) string {
	if u, ok := obj.(*unstructured.Unstructured); ok {
		return fmt.Sprintf("%s %q", u.GetKind(), u.GetName())
	}
	t := reflect.TypeOf(obj)
	if t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	return fmt.Sprintf("%s %q", t.Name(), obj.GetName())
}

// isNilObject reports a typed nil pointer wrapped in the interface.
func isNilObject(obj client.Object) bool {
	if obj == nil {
		return true
	}
	v := reflect.ValueOf(obj)
	return v.Kind() == reflect.Pointer && v.IsNil()
}
