package traits

import (
	"fmt"
	"strings"

	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam"
)

// The traits that write into one workload's pod (go-kure/launcher#102) name their target
// with two properties: `workload`, as <Kind>/<name>, and `container`, a container name.
// Each is one name or a list. This file reads both and finds the pods and containers they
// name; a trait calls parseTargets from Apply and resolve from the Generate of its
// decorator, after the inner config generated.

// roleWorkloadType is the component type a trait sees on a webservice or a worker: both
// lower to one member of this type. An author cannot write the type
// (oam.RegisterAuthoredComponent refuses a handler only a lowering rule's output may
// name), so it means exactly those two kinds. The main container of such a pod is named
// after the application (components.buildMainContainer), so `container` may be left out
// there and nowhere else.
const roleWorkloadType = "role-deployment"

// targetSpec is what a trait's properties name. An empty list means the property was left
// out.
type targetSpec struct {
	workloads, containers []string
	// takesContainer is whether the trait has a container property; sidecar and
	// initContainer add containers and take a workload only.
	takesContainer bool
}

// Target names where a decorator built outside a transform writes: the exported form of what
// parseTargets reads from a trait's properties. Workloads are <Kind>/<name>, Containers are container
// names; an empty list means the property was left out, as in a document. ComponentType is the settled
// component type (oam.Trait.ComponentType), which the omit rule reads: `container` may be left out only
// on a webservice or a worker.
type Target struct {
	Workloads, Containers []string
	ComponentType         string
}

// mergeTargets reads the optional trailing Target of a constructor: none is the zero Target, and
// several name the union of their workloads and containers, so none is silently dropped.
func mergeTargets(ts []Target) Target {
	var out Target
	for _, t := range ts {
		out.Workloads = append(out.Workloads, t.Workloads...)
		out.Containers = append(out.Containers, t.Containers...)
		if out.ComponentType == "" {
			out.ComponentType = t.ComponentType
		}
	}
	return out
}

// spec is the target as the trait reads it, held to the rules a document's properties meet: a
// name used twice, an empty name or a workload that is not <Kind>/<name> is refused.
func (t Target) spec(trait string, takesContainer bool) (targetSpec, error) {
	props := map[string]any{}
	if len(t.Workloads) > 0 {
		props["workload"] = t.Workloads
	}
	if len(t.Containers) > 0 {
		props["container"] = t.Containers
	}
	return parseTargets(trait, props, takesContainer)
}

// refuseIdleTarget refuses a target that names a workload or a container for a trait that has
// nothing to write there: what the author named would otherwise apply to nothing. writes names the
// properties that make the trait write into a pod.
func refuseIdleTarget(trait string, spec targetSpec, writes string) error {
	var named []string
	if len(spec.workloads) > 0 {
		named = append(named, "workload")
	}
	if len(spec.containers) > 0 {
		named = append(named, "container")
	}
	if len(named) == 0 {
		return nil
	}
	verb := "applies"
	if len(named) > 1 {
		verb = "apply"
	}
	return errors.Errorf("%s: %s %s to nothing without %s, which is what writes into a pod", trait, wordList(named), verb, writes)
}

// targetContext is what a refusal and the omit rule need to know about the component.
type targetContext struct {
	trait, component string
	// componentType is the settled type (oam.Trait.ComponentType); "" outside a
	// transform.
	componentType string
	// mainContainer is the name of a webservice's or worker's main container.
	mainContainer string
	// what names the trait's properties that have nowhere to go on a component with no
	// workload, for noWorkloadError.
	what []string
}

// resolvedTarget is one workload and the containers of it the trait writes to: none for a
// trait that takes no container. The pointers point into the pod spec, so a write through
// one is a write to the object.
type resolvedTarget struct {
	workload   workloadRef
	containers []*corev1.Container
}

// parseTargets reads workload, and container when takesContainer, from a trait's
// properties. A property holds one name or a list; a null is a property left out.
func parseTargets(trait string, props map[string]any, takesContainer bool) (targetSpec, error) {
	spec := targetSpec{takesContainer: takesContainer}
	var err error
	if spec.workloads, err = targetNames(trait, "workload", props["workload"], validWorkloadName); err != nil {
		return targetSpec{}, err
	}
	if takesContainer {
		if spec.containers, err = targetNames(trait, "container", props["container"], nil); err != nil {
			return targetSpec{}, err
		}
	}
	return spec, nil
}

// targetProperties is the schema of the properties parseTargets reads: workload, and
// container when takesContainer. Each is one name or a list of names, published as a union
// of string and array with string items (the union vocabulary of go-kure/launcher#102).
func targetProperties(takesContainer bool) map[string]oam.PropertySchema {
	names := []oam.PropertyType{oam.PropertyTypeString, oam.PropertyTypeArray}
	props := map[string]oam.PropertySchema{
		"workload": {
			Types:       names,
			Items:       &oam.PropertySchema{Type: oam.PropertyTypeString, Description: "One workload, as <Kind>/<name>."},
			Description: "The workload to write into, as <Kind>/<name> (for example Deployment/web), or a list of them. May be left out when the component builds exactly one workload.",
		},
	}
	if takesContainer {
		props["container"] = oam.PropertySchema{
			Types:       names,
			Items:       &oam.PropertySchema{Type: oam.PropertyTypeString, Description: "One container name."},
			Description: "The container to write into, init containers included, or a list of names. May be left out only on a webservice or a worker, where it means the main container.",
		}
	}
	return props
}

// targetPropertiesFor is targetProperties for a trait whose workload property needs its own
// words: what the trait writes there, and what it does not.
func targetPropertiesFor(takesContainer bool, workloadDescription string) map[string]oam.PropertySchema {
	props := targetProperties(takesContainer)
	w := props["workload"]
	w.Description = workloadDescription
	props["workload"] = w
	return props
}

// validWorkloadName reports whether name reads <Kind>/<name>.
func validWorkloadName(name string) bool {
	kind, n, ok := strings.Cut(name, "/")
	return ok && kind != "" && n != "" && !strings.Contains(n, "/")
}

// targetNames reads one property as a list of names, checking each with valid when set.
func targetNames(trait, property string, v any, valid func(string) bool) ([]string, error) {
	var items []any
	switch x := v.(type) {
	case nil:
		return nil, nil
	case string:
		items = []any{x}
	case []string:
		for _, s := range x {
			items = append(items, s)
		}
	case []any:
		items = x
	default:
		return nil, errors.Errorf("%s: %s must be a name or a list of names, got %T", trait, property, v)
	}
	if len(items) == 0 {
		return nil, errors.Errorf("%s: %s is an empty list; name a %s or leave it out", trait, property, property)
	}
	names := make([]string, 0, len(items))
	seen := make(map[string]bool, len(items))
	for i, item := range items {
		name, ok := item.(string)
		if !ok {
			return nil, errors.Errorf("%s: %s[%d] must be a name, got %T", trait, property, i, item)
		}
		switch {
		case name == "":
			return nil, errors.Errorf("%s: %s must not hold an empty name", trait, property)
		case valid != nil && !valid(name):
			return nil, errors.Errorf("%s: %s %q must be <Kind>/<name>, for example Deployment/web", trait, property, name)
		case seen[name]:
			return nil, errors.Errorf("%s: %s lists %q twice; list each name once", trait, property, name)
		}
		seen[name] = true
		names = append(names, name)
	}
	return names, nil
}

// resolve finds the workloads and containers the spec names among the objects a component
// generated, in the order the author listed them. A name that does not exist is refused
// with the real ones listed.
func (s targetSpec) resolve(ctx targetContext, objects []*client.Object) ([]resolvedTarget, error) {
	workloads, err := s.workloadsAmong(ctx, workloadRefs(objects))
	if err != nil {
		return nil, err
	}
	targets := make([]resolvedTarget, 0, len(workloads))
	for _, w := range workloads {
		t := resolvedTarget{workload: w}
		if s.takesContainer {
			if t.containers, err = s.containersOf(ctx, w); err != nil {
				return nil, err
			}
		}
		targets = append(targets, t)
	}
	return targets, nil
}

// workloadsAmong picks the named workloads, or the only one when none is named.
func (s targetSpec) workloadsAmong(ctx targetContext, refs []workloadRef) ([]workloadRef, error) {
	if len(refs) == 0 {
		return nil, noWorkloadError(ctx.trait, ctx.what, ctx.component, "")
	}
	if len(s.workloads) == 0 {
		if len(refs) > 1 {
			return nil, errors.Errorf("%s: component %q builds %d workloads (%s); set workload to one of them",
				ctx.trait, ctx.component, len(refs), strings.Join(workloadNames(refs), ", "))
		}
		return refs, nil
	}
	picked := make([]workloadRef, 0, len(s.workloads))
	for _, name := range s.workloads {
		var matches []workloadRef
		for _, r := range refs {
			if r.kind+"/"+r.name == name {
				matches = append(matches, r)
			}
		}
		switch len(matches) {
		case 0:
			return nil, errors.Errorf("%s: component %q has no workload %s; it has %s",
				ctx.trait, ctx.component, name, strings.Join(workloadNames(refs), ", "))
		case 1:
			picked = append(picked, matches[0])
		default:
			return nil, errors.Errorf("%s: workload %s matches %d workloads of component %q (%s); a name cannot tell them apart",
				ctx.trait, name, len(matches), ctx.component, matchNamespaces(matches))
		}
	}
	return picked, nil
}

// matchNamespaces reads the namespaces of workloads one name matched, "namespaces default and
// other" or "all in namespace default": the objects may share a namespace.
func matchNamespaces(matches []workloadRef) string {
	var spaces []string
	seen := map[string]bool{}
	for _, m := range matches {
		ns := m.namespace
		if ns == "" {
			ns = "none set"
		}
		if !seen[ns] {
			seen[ns] = true
			spaces = append(spaces, ns)
		}
	}
	if len(spaces) == 1 {
		return "all in namespace " + spaces[0]
	}
	return "namespaces " + wordList(spaces)
}

func workloadNames(refs []workloadRef) []string {
	names := make([]string, len(refs))
	for i, r := range refs {
		names[i] = r.kind + "/" + r.name
	}
	return names
}

// containersOf picks the named containers of w, or the main container when none is named
// and the component is a webservice or worker.
func (s targetSpec) containersOf(ctx targetContext, w workloadRef) ([]*corev1.Container, error) {
	if len(s.containers) == 0 {
		if ctx.componentType != roleWorkloadType || ctx.mainContainer == "" {
			return nil, errors.Errorf("%s: workload %s/%s has %s; set container to one of them (it may be left out only on a webservice or worker)",
				ctx.trait, w.kind, w.name, containerCount(w.podSpec))
		}
		// Only a regular container is the main container: an init container of that
		// name is not, and leaving `container` out must not reach it.
		var c *corev1.Container
		for i := range w.podSpec.Containers {
			if w.podSpec.Containers[i].Name == ctx.mainContainer {
				c = &w.podSpec.Containers[i]
				break
			}
		}
		if c == nil {
			return nil, errors.Errorf("%s: workload %s/%s has no main container %q; it has %s",
				ctx.trait, w.kind, w.name, ctx.mainContainer, containerNames(w.podSpec))
		}
		return []*corev1.Container{c}, nil
	}
	out := make([]*corev1.Container, 0, len(s.containers))
	for _, name := range s.containers {
		c := findContainer(w.podSpec, name)
		if c == nil {
			return nil, errors.Errorf("%s: workload %s/%s has no container %q; it has %s",
				ctx.trait, w.kind, w.name, name, containerNames(w.podSpec))
		}
		out = append(out, c)
	}
	return out, nil
}

// findContainer returns the container of the pod called name, init containers included:
// a pod's container names are unique across both lists.
func findContainer(ps *corev1.PodSpec, name string) *corev1.Container {
	for i := range ps.Containers {
		if ps.Containers[i].Name == name {
			return &ps.Containers[i]
		}
	}
	for i := range ps.InitContainers {
		if ps.InitContainers[i].Name == name {
			return &ps.InitContainers[i]
		}
	}
	return nil
}

// containerNames lists the pod's containers, then its init containers marked "(init)".
func containerNames(ps *corev1.PodSpec) string {
	var names []string
	for _, c := range ps.Containers {
		names = append(names, c.Name)
	}
	for _, c := range ps.InitContainers {
		names = append(names, c.Name+" (init)")
	}
	return strings.Join(names, ", ")
}

// containerCount reads "2 containers (app, proxy)".
func containerCount(ps *corev1.PodSpec) string {
	n := len(ps.Containers) + len(ps.InitContainers)
	noun := "containers"
	if n == 1 {
		noun = "container"
	}
	return fmt.Sprintf("%d %s (%s)", n, noun, containerNames(ps))
}
