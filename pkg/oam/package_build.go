package oam

import (
	stderrors "errors"
	"fmt"
	"slices"
	"sync"

	"github.com/go-kure/kure/pkg/manifest"
	apiextv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	apiregistrationv1 "k8s.io/kube-aggregator/pkg/apis/apiregistration/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/go-kure/launcher/pkg/errors"
)

// What a package build refuses, in two stages: what the document asks for,
// before any object is generated and before anything is fetched
// (TransformContext.PackageBuild), and what the generated objects are
// (CheckPackageObjects). The caller of both is the package build's Build
// (go-kure/launcher#2080), which the kurel commands that build a package call.

// PackageBuildRefuser is an optional interface of a ComponentHandler, a
// TraitHandler and a PolicyHandler. Under TransformContext.PackageBuild it is
// asked, after lowering and before any handler runs, whether a package build
// takes the component, the trait or the policy with these properties.
type PackageBuildRefuser interface {
	// RefusePackageBuild returns why a package build does not take it, nil when
	// it does.
	RefusePackageBuild(properties map[string]any) error
}

// PackageBuildRefusalError is the refusal of a component, or of a trait of one,
// that a package build does not take, before any object is generated
// (TransformContext.PackageBuild). errors.HelpOf gives its repair, where the
// handler states one.
type PackageBuildRefusalError struct {
	// Component is the name of the authored component.
	Component string
	// Type is the type the author wrote that component with, which a lowering
	// rule can replace with another. A version or an identity written there is
	// held as the name it resolves to.
	Type string
	// Trait is the type of the refused trait, "" where the component is refused.
	// It is the type the trait has after lowering.
	Trait string
	// TraitIndex is the place of that trait among the traits the component was
	// written with, -1 where the component is refused or a lowering rule added
	// the trait.
	TraitIndex int
	// Reason says why it is refused.
	Reason string

	message string
}

func (e *PackageBuildRefusalError) Error() string { return e.message }

// refusePackageBuild returns everything in the lowered document app that a
// package build does not take, joined.
func (t *Transformer) refusePackageBuild(app *Application, domain string) error {
	var refusals []error
	seen := map[string]bool{}
	add := func(key string, refusal error) {
		if !seen[key] {
			seen[key] = true
			refusals = append(refusals, refusal)
		}
	}
	word := func(subject string, reason any) string {
		return fmt.Sprintf("%s is refused in a package build: %v", subject, reason)
	}
	// typed is the refusal of c, or of its trait, that reason states.
	typed := func(c Component, subject, trait string, index int, reason error) {
		refusal := &PackageBuildRefusalError{
			Component: authoredComponent(c), Type: authoredType(c), Trait: trait, TraitIndex: index,
			Reason: reason.Error(), message: word(subject, reason),
		}
		// Two traits of one type can be refused with one text, each its own.
		key := fmt.Sprintf("%d %s", index, refusal.message)
		if _, help := errors.HelpOf(reason); help != nil {
			add(key, errors.WithHelp(refusal, errors.Help{Repair: help.Repair}))
			return
		}
		add(key, refusal)
	}
	tierKey := TierAnnotationKey(domain)
	for _, c := range app.Spec.Components {
		if _, set := c.Annotations[tierKey]; set {
			message := word(fmt.Sprintf("component %q: the annotation %q", authoredComponent(c), tierKey),
				"a package orders its components by what they read and declare, not by a tier")
			add(message, errors.New(message))
		}
		if r, ok := t.findComponentHandler(c.Type).(PackageBuildRefuser); ok {
			if err := r.RefusePackageBuild(c.Properties); err != nil {
				typed(c, refusedComponent(c), "", -1, err)
			}
		}
		for i, trait := range c.Traits {
			if r, ok := t.findTraitHandler(trait.Type).(PackageBuildRefuser); ok {
				if err := r.RefusePackageBuild(trait.Properties); err != nil {
					typed(c, fmt.Sprintf("component %q: trait %q", authoredComponent(c), trait.Type), trait.Type, t.writtenIndex(trait, i), err)
				}
			}
		}
	}
	for _, p := range app.Spec.Policies {
		if r, ok := t.findPolicyHandler(p.Type).(PackageBuildRefuser); ok {
			if err := r.RefusePackageBuild(p.Properties); err != nil {
				message := word(fmt.Sprintf("policy %q: type %q%s", p.Name, p.Type, emittedBy(p.origin)), err)
				add(message, errors.New(message))
			}
		}
	}
	return stderrors.Join(refusals...)
}

// writtenIndex is the place of trait, the i-th of a lowered component, among
// the traits its author wrote, -1 where a lowering rule added it.
func (t *Transformer) writtenIndex(trait Trait, i int) int {
	switch {
	case trait.written != nil:
		return trait.written.index
	case !t.hasLoweringRules():
		// Nothing was lowered, so the place is the written one.
		return i
	}
	return -1
}

// authoredType is the type of the authored component c came from.
func authoredType(c Component) string {
	if origin, ok := c.Origin(); ok && origin.ComponentType != "" {
		return origin.ComponentType
	}
	return c.Type
}

// refusedComponent names a refused component by what the author wrote, and by
// the type that is refused where a model or a rule emitted it.
func refusedComponent(c Component) string {
	if origin, ok := c.Origin(); ok && origin.ComponentType != "" && origin.ComponentType != c.Type {
		return fmt.Sprintf("component %q (type %q): type %q", authoredComponent(c), origin.ComponentType, c.Type)
	}
	return fmt.Sprintf("component %q: type %q", authoredComponent(c), c.Type)
}

// apiServerScheme holds the kinds a Kubernetes API server serves by itself. It
// is not kure's scheme, which holds the custom resources of add-ons too.
var apiServerScheme = sync.OnceValues(func() (*runtime.Scheme, error) {
	scheme := runtime.NewScheme()
	builder := runtime.NewSchemeBuilder(clientgoscheme.AddToScheme, apiextv1.AddToScheme, apiregistrationv1.AddToScheme)
	return scheme, builder.AddToScheme(scheme)
})

// fluxHelmKinds are the kinds of Flux's Helm API, at any version.
func fluxHelmKinds() []schema.GroupKind {
	return []schema.GroupKind{
		{Group: "helm.toolkit.fluxcd.io", Kind: "HelmRelease"},
		{Group: "source.toolkit.fluxcd.io", Kind: "HelmRepository"},
		{Group: "source.toolkit.fluxcd.io", Kind: "HelmChart"},
	}
}

// packageRefusal is why a package build does not take one object. reason holds
// nothing read from the object, and detail may. inline is the part of detail
// that says how to repair it, and repair says that on its own line.
type packageRefusal struct{ reason, detail, inline, repair string }

// CheckPackageObjects refuses the generated objects a package build does not
// take: an object of Flux's Helm API whatever wrote it, an object whose API the
// profile does not serve, and a namespaced object outside namespace, the
// build's. A list is read by its members, which Flux applies. It returns every
// refusal, joined, and reads apps as GenerateApplications returned them.
func (t *Transformer) CheckPackageObjects(apps []GeneratedApplication, namespace string, spec ClusterProfileSpec) error {
	if namespace == "" {
		return errors.New("a package build needs a namespace")
	}
	// ParseClusterProfile refuses this; a spec built in code did not pass it.
	if spec.NetworkPolicies == networkPoliciesUnenforced && slices.Contains(spec.APIs, networkPolicyKind) {
		return errors.Errorf("the profile's networkPolicies: %s and the %s entry of its apis contradict each other", networkPoliciesUnenforced, networkPolicyKind)
	}
	served, err := apiServerScheme()
	if err != nil {
		return errors.Wrap(err, "registering the API server's kinds")
	}
	scopes := t.declaredKindScopes(objectKindSet{})
	brought := namespacedCRDKinds(apps)
	var refusals []error
	positions := map[string]int{}
	for _, app := range apps {
		component := app.componentOrName()
		withheld := sync.OnceValue(func() bool {
			if app.sensitive == nil {
				return false
			}
			_, sensitive := app.sensitive.RenderWithoutSensitiveValues()
			return sensitive
		})
		for _, object := range app.Objects {
			positions[component]++
			for _, obj := range entryObjects(object) {
				where, refused := packageObjectRefusal(obj, namespace, spec, served, scopes, brought)
				if refused.reason == "" {
					continue
				}
				if withheld() {
					// The name, and what the object states, can repeat a sensitive value.
					where, refused.detail, refused.inline, refused.repair = fmt.Sprintf("object %d of its output", positions[component]), refused.reason, "", ""
				}
				refusal := errors.WithHelp(errors.Errorf("%s is refused in a package build: %s", where, refused.detail),
					errors.Help{Component: component, Inline: refused.inline, Repair: refused.repair})
				refusals = append(refusals, errors.Errorf("component %q: %w", component, refusal))
			}
		}
	}
	return stderrors.Join(refusals...)
}

// entryObjects is what Flux applies of one entry of an application's objects: a
// list by its members, and nothing of a nil entry.
func entryObjects(object *client.Object) []client.Object {
	if object == nil || isNullValue(*object) {
		return nil
	}
	return kindAppliedObjects(*object)
}

// namespacedCRDKinds are the kinds that a CRD among the generated objects
// declares namespaced, wherever in apps the CRD stands.
func namespacedCRDKinds(apps []GeneratedApplication) map[schema.GroupKind]bool {
	namespaced := map[schema.GroupKind]bool{}
	for _, app := range apps {
		for _, object := range app.Objects {
			for _, obj := range entryObjects(object) {
				if gk, scope, ok := manifest.CRDScope(obj); ok && scope == apiextv1.NamespaceScoped {
					namespaced[gk] = true
				}
			}
		}
	}
	return namespaced
}

// packageObjectRefusal returns how to name obj and why a package build does not
// take it, the zero refusal when it does.
func packageObjectRefusal(obj client.Object, namespace string, spec ClusterProfileSpec, served *runtime.Scheme, scopes map[schema.GroupKind]apiextv1.ResourceScope, brought map[schema.GroupKind]bool) (string, packageRefusal) {
	gvk, ok := objectGroupVersionKind(obj)
	if !ok {
		why := "its kind cannot be told"
		return fmt.Sprintf("%T %q", obj, obj.GetName()), packageRefusal{reason: why, detail: why}
	}
	// A typed object may state no version.
	if registered, found := registeredKind(obj); gvk.Version == "" && found && registered.GroupKind() == gvk.GroupKind() {
		gvk = registered
	}
	gk := gvk.GroupKind()
	where := fmt.Sprintf("%s %q (%s)", gvk.Kind, obj.GetName(), groupKindLabel(gk))
	if slices.Contains(fluxHelmKinds(), gk) {
		why := "a package holds no object of Flux's Helm API"
		return where, packageRefusal{reason: why, detail: why}
	}
	probe := &unstructured.Unstructured{}
	probe.SetGroupVersionKind(gvk)
	scope := manifest.Scope(probe, scopes)
	// A CRD the package brings only tightens: it names a scope no one else knows.
	if scope == manifest.ScopeUnknown && brought[gk] {
		scope = manifest.ScopeNamespaced
	}
	return where, apiRefusal(gvk, spec, served).and(namespaceRefusal(obj.GetNamespace(), namespace, scope))
}

// and joins two refusals of one object. The zero value refuses nothing.
func (r packageRefusal) and(next packageRefusal) packageRefusal {
	switch {
	case r.reason == "":
		return next
	case next.reason == "":
		return r
	}
	// Only apiRefusal states a repair, so at most one side has one.
	return packageRefusal{reason: r.reason + "; " + next.reason, detail: r.detail + "; " + next.detail, inline: r.inline + next.inline, repair: r.repair + next.repair}
}

// apiRefusal refuses an object whose API the profile does not serve.
func apiRefusal(gvk schema.GroupVersionKind, spec ClusterProfileSpec, served *runtime.Scheme) packageRefusal {
	api := gvk.Group + "/" + gvk.Version + "/" + gvk.Kind
	// The extensions group held the NetworkPolicy before networking.k8s.io.
	networkPolicy := gvk.Kind == "NetworkPolicy" && (gvk.Group == "networking.k8s.io" || gvk.Group == "extensions")
	var why string
	switch {
	case networkPolicy && spec.NetworkPolicies == networkPoliciesUnenforced:
		// A generated one reaches here when TransformContext.NetworkPolicies was
		// not set, so the text is true for it too.
		why = "the profile states networkPolicies: unenforced; launcher leaves out only the policies it generates, and only when the transform is told so; guard one you write with `when`"
	case api == networkPolicyKind && !spec.ServesAPI(api):
		why = "this build generates NetworkPolicies; the profile lists neither " + networkPolicyKind + " nor networkPolicies: unenforced"
	case api != networkPolicyKind && !servedByItself(served, gvk) && !spec.ServesAPI(api):
		inline := "; if a controller on the cluster acts on it, add it to the profile's `apis`"
		return packageRefusal{reason: "the profile does not serve its API",
			detail: "the profile does not serve " + api + inline, inline: inline,
			repair: "if a controller on the cluster acts on it, add " + api + " to apis in the cluster profile."}
	}
	return packageRefusal{reason: why, detail: why}
}

// servedByItself reports whether an API server serves gvk with no entry in the
// profile: a type of its schemes with object metadata. The schemes also register
// request types, such as GetOptions, which are no resources, and the extensions
// group, which Kubernetes no longer serves.
func servedByItself(served *runtime.Scheme, gvk schema.GroupVersionKind) bool {
	if gvk.Group == "extensions" {
		return false
	}
	typed, err := served.New(gvk)
	if err != nil {
		return false
	}
	_, resource := typed.(metav1.Object)
	return resource
}

// namespaceRefusal refuses a namespaced object outside namespace, the build's,
// and an object of unknown scope in another one.
func namespaceRefusal(got, namespace string, scope manifest.ScopeResult) packageRefusal {
	switch {
	case scope == manifest.ScopeCluster || got == namespace:
		return packageRefusal{}
	case scope == manifest.ScopeUnknown && got == "":
		return packageRefusal{}
	case scope == manifest.ScopeUnknown:
		return packageRefusal{reason: "its scope is not known and it is not in the build's namespace",
			detail: fmt.Sprintf("it is in namespace %q and its scope is not known; a package's namespaced objects are in the build's namespace %q", got, namespace)}
	case got == "":
		return packageRefusal{reason: "it is namespaced and has no namespace",
			detail: fmt.Sprintf("it is namespaced and has no namespace; write the build's namespace %q", namespace)}
	}
	return packageRefusal{reason: "it is not in the build's namespace",
		detail: fmt.Sprintf("it is in namespace %q, not in the build's namespace %q", got, namespace)}
}
