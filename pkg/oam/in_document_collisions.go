package oam

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/go-kure/kure/pkg/stack"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/go-kure/launcher/pkg/errors"
)

// GeneratedApplication is one application's generated output, as a caller that
// generates a transformed document holds it: the stack.Application's name, the OAM
// component it belongs to, every object it generated, and whether they are
// force-applied or covered by the ForceReplace delivery intent.
type GeneratedApplication struct {
	Name string // the stack.Application's name
	// Component is the authored OAM component the application belongs to
	// (go-kure/launcher#788): the component itself, one a lowering rule emitted
	// for it under any name, a sub-application one of its traits added, a
	// NetworkPolicy synthesized for it. It is empty for an application the
	// document as a whole owns: a generated source the application bundle holds,
	// and an external backend Service's synthesized NetworkPolicy. For an
	// application the transform did not build (one a caller added to the
	// cluster) it is the config's ComponentNamed answer, else Name.
	Component string
	Objects   []*client.Object
	// Forced reports that every object of the application is to be
	// force-applied, annotated or not, for either of two reasons. The
	// application carries the ForceReplace delivery intent
	// (stack.Application.Delivery), which the force-replace trait sets
	// (go-kure/launcher#782): the objects carry nothing for it, and it takes
	// effect where the delivery workflow maps it. Or its own bundle sets
	// Force, so its Flux Kustomization (spec.force) forces them: launcher never
	// sets a bundle's Force (go-kure/launcher#781), so that is a bundle whose
	// Force the caller set before generating.
	Forced bool
	// forceReplace and bundleForce keep Forced's two reasons apart for
	// WarnForcedVolumes; GenerateApplications sets them. Forced decides and they
	// only say why: they are not read when Forced is false, and a value a caller
	// built with Forced alone names neither and is read as its bundle's force.
	forceReplace, bundleForce bool
	// bundleLabels and bundleAnnotations are what the application's bundle adds to
	// its objects where missing (generateBundle). withoutSensitiveValues adds them
	// to the objects it renders without the sensitive values, so those are the
	// objects as generated apart from the values (go-kure/launcher#2038). Nil for
	// a value a caller built.
	bundleLabels, bundleAnnotations map[string]string
	// sensitive says what the application's objects are without the sensitive
	// values they can repeat (SensitiveRenderer), nil when they repeat none.
	// GenerateApplications reads it from the ownership wrapper; a value a caller
	// built has none (go-kure/launcher#1784).
	sensitive SensitiveRenderer
}

// withoutSensitiveValues returns apps with the objects of every application that
// can repeat a sensitive value replaced by the ones it has without them, none
// where it has none that way, and the components of those applications, each
// once. components is nil when no application is such a one. Each of them is
// rendered anew, so a check calls this only once it has something to report.
// Those objects get the bundle's labels and annotations where missing, as the
// objects as generated do (addBundleMetadata), so the two differ only in the
// values.
func withoutSensitiveValues(apps []GeneratedApplication) (plain []GeneratedApplication, components []string) {
	plain = slices.Clone(apps)
	for i, app := range apps {
		if app.sensitive == nil {
			continue
		}
		objects, sensitive := app.sensitive.RenderWithoutSensitiveValues()
		if !sensitive {
			continue
		}
		plain[i].Objects = nil
		for j := range objects {
			p := &objects[j]
			addBundleMetadata(p, app.bundleLabels, app.bundleAnnotations)
			plain[i].Objects = append(plain[i].Objects, p)
		}
		if name := app.componentOrName(); !slices.Contains(components, name) {
			components = append(components, name)
		}
	}
	return plain, components
}

// anyComponent names components as one of which a value belongs to: `component
// "a" or component "b"`.
func anyComponent(components []string) string {
	named := make([]string, len(components))
	for i, c := range components {
		named[i] = fmt.Sprintf("component %q", c)
	}
	return strings.Join(named, " or ")
}

// String names the application as a collision error names its producer: a
// component's own application (or a sibling group, which deploys as one) and
// an application the document as a whole owns by its name, any other — a
// trait's sub-application, a lowered component named differently, a synthesized
// NetworkPolicy — by its name and component.
func (a GeneratedApplication) String() string {
	if a.componentOrName() == a.Name {
		return fmt.Sprintf("component %q", a.Name)
	}
	return fmt.Sprintf("sub-application %q of component %q", a.Name, a.Component)
}

func (a GeneratedApplication) componentOrName() string {
	if a.Component == "" {
		return a.Name
	}
	return a.Component
}

// GenerateApplications generates every application of a transformed document
// once and returns each one's objects with its producer, in generation order:
// each node's bundle, then the node's children; a bundle's own applications in
// order, then its children in order. That is the order a bundle is applied in:
// an ordered application's bundle holds its generated sources itself, ahead of
// the groups that consume them (go-kure/launcher#783). A bundle's labels and
// annotations are added to its own applications' objects where missing, exactly
// as stack.Bundle.Generate adds them, so the objects are the ones
// Bundle.Generate would return. An application's Generate error is returned
// unchanged.
//
// Generating a document once and checking that inventory is the point: a
// component may hand out objects it cached and a trait may change them in place,
// so a second generation of the same cluster can differ from the first.
func GenerateApplications(cluster *stack.Cluster) ([]GeneratedApplication, error) {
	if cluster == nil {
		return nil, nil
	}
	var out []GeneratedApplication
	if err := generateNode(cluster.Node, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func generateNode(node *stack.Node, out *[]GeneratedApplication) error {
	if node == nil {
		return nil
	}
	if err := generateBundle(node.Bundle, out); err != nil {
		return err
	}
	for _, child := range node.Children {
		if err := generateNode(child, out); err != nil {
			return err
		}
	}
	return nil
}

func generateBundle(bundle *stack.Bundle, out *[]GeneratedApplication) error {
	if bundle == nil {
		return nil
	}
	start := len(*out)
	bundleForce := bundle.Force != nil && *bundle.Force
	for _, app := range bundle.Applications {
		objs, err := app.Generate()
		if err != nil {
			return err
		}
		component := app.Name
		if owned, ok := app.Config.(componentOwner); ok {
			component = owned.owningComponent()
		} else if named, ok := app.Config.(ComponentNamed); ok && named.ComponentName() != "" {
			component = named.ComponentName()
		}
		// Copied at once, as Bundle.Generate appends each result at once: a config
		// that reuses its result slice must not change an earlier application's.
		objs = append([]*client.Object(nil), objs...)
		forceReplace := app.Delivery.ForceReplace
		*out = append(*out, GeneratedApplication{
			Name: app.Name, Component: component, Objects: objs,
			Forced: bundleForce || forceReplace, forceReplace: forceReplace, bundleForce: bundleForce,
			bundleLabels: maps.Clone(bundle.Labels), bundleAnnotations: maps.Clone(bundle.Annotations),
			sensitive: sensitiveRendererOf(app.Config),
		})
	}
	// Merged after every application of the bundle has generated, as
	// Bundle.Generate merges them: an application may change an object another
	// one generated earlier.
	for _, generated := range (*out)[start:] {
		for _, p := range generated.Objects {
			addBundleMetadata(p, bundle.Labels, bundle.Annotations)
		}
	}
	for _, child := range bundle.Children {
		if err := generateBundle(child, out); err != nil {
			return err
		}
	}
	return nil
}

// addBundleMetadata adds a bundle's labels and annotations to the object p holds
// where it lacks them, as stack.Bundle.Generate does: the object's own value wins.
// A nil entry, a nil object and a bundle with none of either are left as they are.
// It is the one place the rule is written, for the objects as generated and for
// the ones rendered without the sensitive values.
func addBundleMetadata(p *client.Object, labels, annotations map[string]string) {
	if p == nil || isNullValue(*p) {
		return
	}
	if len(labels) > 0 {
		(*p).SetLabels(withMissing((*p).GetLabels(), labels))
	}
	if len(annotations) > 0 {
		(*p).SetAnnotations(withMissing((*p).GetAnnotations(), annotations))
	}
}

// withMissing returns m with every key of bundleValues it lacks, as
// stack.Bundle.Generate merges a bundle's labels and annotations: the object's own
// value wins.
func withMissing(m, bundleValues map[string]string) map[string]string {
	if m == nil {
		m = make(map[string]string, len(bundleValues))
	}
	for k, v := range bundleValues {
		if _, exists := m[k]; !exists {
			m[k] = v
		}
	}
	return m
}

// CheckInDocumentCollisions reports every generated object that more than one
// application of one document generates (go-kure/launcher#646): a component and
// another component's trait, two components, or two traits that render one
// Kubernetes object would each deploy it, and whichever applied last would win.
// Nothing earlier compares them: the NameAllocator guards only the names it
// allocates, and CheckCrossDocumentCollisions compares documents, not the
// applications inside one. A caller passes GenerateApplications' result, or its
// own per-application generation of one document.
//
// Objects are keyed as CheckCrossDocumentCollisions keys them: API group, kind,
// namespace as generated, and name. They are read as Flux applies them
// (keyedObjects): a list envelope stands for its members, so a member another
// application also generates collides, and the envelope itself is no object. A
// generated object with no kind cannot be keyed and is an error, whatever it
// holds; so is a member with none, unless it is a List's member that holds items
// of its own and is read by them, one level (keyedObjects). A nil entry, or a nil
// object inside one, is skipped. An object one application generates twice is not
// reported here. Each colliding object is reported once, naming every application
// that generates it, in input order. An object kustomize's build drops
// (droppedByKustomize) is not compared.
//
// The refusal is a *GeneratedObjectCollisionError (errors.As), which answers to
// ErrGeneratedObjectCollision (errors.Is); its text is the one it has always had.
//
// An object a controller generates for a generated object is held as generated
// too (controllerClaims), for example the OCIRepository helm-controller
// generates for a HelmRelease's chart template of kind OCIRepository, or the
// Secret cert-manager creates for a Certificate. It collides with any
// generated object of its identity, the claimant's own application's included,
// and with another claim of it; those collisions follow the others, and an
// object both claimed and generated twice is reported once, among them.
//
// Where an application can repeat a sensitive value (SensitiveRenderer, carried
// by GenerateApplications), the same check runs on the objects without those
// values, and only what it reports in the same words is reported as it is
// (go-kure/launcher#1784). Any other collision keeps its place in the refusal
// with nothing of the object and no producer, and any other refusal is withheld
// whole. An inventory a caller built itself carries no such answer, and neither
// does a GeneratedDocument (CheckCrossDocumentCollisions): both are quoted as
// they come.
func CheckInDocumentCollisions(apps []GeneratedApplication) error {
	refusal := inDocumentCollisions(apps)
	if refusal == nil {
		return nil
	}
	plain, components := withoutSensitiveValues(apps)
	if components == nil {
		return refusal
	}
	return withheldCollisions(refusal, inDocumentCollisions(plain), components)
}

// withheldCollisions returns refusal, inDocumentCollisions' of an inventory in
// which components can repeat a sensitive value, as it may be reported beside
// without, the same check's answer on the objects without those values.
func withheldCollisions(refusal, without error, components []string) error {
	var found *GeneratedObjectCollisionError
	if !errors.As(refusal, &found) {
		// A refusal of one object, which it quotes.
		if without != nil && without.Error() == refusal.Error() {
			return refusal
		}
		return errors.Errorf("generated-object collision check: a generated object is refused, and not the same way without sensitive values; the cause is withheld because it can repeat a sensitive value of %s (render with placeholder values in values to read it)", anyComponent(components))
	}
	same := map[string]bool{}
	var plain *GeneratedObjectCollisionError
	if errors.As(without, &plain) {
		for _, c := range plain.Collisions {
			same[c.String()] = true
		}
	}
	collisions := slices.Clone(found.Collisions)
	for i, c := range collisions {
		if !same[c.String()] {
			collisions[i] = ObjectCollision{withheld: fmt.Sprintf("a generated object is generated more than once; its name and producers are withheld because they can repeat a sensitive value of %s (render with placeholder values in values to read them)", anyComponent(components))}
		}
	}
	return &GeneratedObjectCollisionError{Scope: found.Scope, Collisions: collisions}
}

// inDocumentCollisions is CheckInDocumentCollisions on the objects as they are.
func inDocumentCollisions(apps []GeneratedApplication) error {
	generators := map[objectIdentity][]int{}
	var colliding []objectIdentity
	var claims []claimAt
	for i, app := range apps {
		for _, p := range app.Objects {
			if p == nil || isNullValue(*p) {
				continue
			}
			for _, obj := range keyedObjects(*p) {
				gvk := obj.GetObjectKind().GroupVersionKind()
				if gvk.Kind == "" {
					return errors.Errorf("generated-object collision check: %s: object %q has no kind; set its apiVersion and kind so it can be compared",
						app, qualifiedName(obj.GetNamespace(), obj.GetName()))
				}
				made, err := controllerClaims(obj)
				if err != nil {
					return errors.Errorf("generated-object collision check: %s: object %q: %w", app, qualifiedName(obj.GetNamespace(), obj.GetName()), err)
				}
				for _, c := range made {
					claims = append(claims, claimAt{c, i})
				}
				id := objectIdentity{group: gvk.Group, kind: gvk.Kind, namespace: obj.GetNamespace(), name: obj.GetName()}
				gen := generators[id]
				if len(gen) > 0 && gen[len(gen)-1] == i {
					continue
				}
				generators[id] = append(gen, i)
				if len(gen) == 1 {
					colliding = append(colliding, id)
				}
			}
		}
	}
	collisions := make([]ObjectCollision, 0, len(colliding))
	claimed := claimedIDs(claims)
	for _, id := range colliding {
		if claimed[id] {
			continue
		}
		producers := make([]string, len(generators[id]))
		for k, i := range generators[id] {
			producers[k] = apps[i].String()
		}
		collisions = append(collisions, objectCollision(id, producers, applicationList(apps, generators[id])))
	}
	collisions = append(collisions, claimCollisions(claims, generators, func(i int) string { return apps[i].String() })...)
	if len(collisions) == 0 {
		return nil
	}
	return &GeneratedObjectCollisionError{Scope: CollisionWithinDocument, Collisions: collisions}
}

// applicationList names the applications at idx: "both A and B" for two, "A, B
// and C" for more. Applications that read alike are named once, where the first
// of them stands, with their count: "2 sub-applications "dup" of component
// "web"" for two traits of one component that create sub-applications of one
// name, "2 applications "web" of component "web"" for a trait named after its
// own component. Which one is which cannot be told from the cluster
// (go-kure/launcher#757).
func applicationList(apps []GeneratedApplication, idx []int) string {
	var names []string
	var first []int
	count := map[string]int{}
	for _, i := range idx {
		name := apps[i].String()
		if count[name] == 0 {
			names = append(names, name)
			first = append(first, i)
		}
		count[name]++
	}
	for k, name := range names {
		if n := count[name]; n > 1 {
			names[k] = apps[first[k]].countedString(n)
		}
	}
	last := len(names) - 1
	switch {
	case last == 0:
		return names[0]
	case len(idx) == 2:
		return "both " + names[0] + " and " + names[1]
	}
	return strings.Join(names[:last], ", ") + " and " + names[last]
}

// countedString names n applications that each read as a.String().
func (a GeneratedApplication) countedString(n int) string {
	if a.componentOrName() == a.Name {
		return fmt.Sprintf("%d applications %q of component %q", n, a.Name, a.Name)
	}
	return fmt.Sprintf("%d sub-applications %q of component %q", n, a.Name, a.Component)
}
