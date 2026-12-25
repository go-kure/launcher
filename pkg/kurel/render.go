package kurel

import (
	"sigs.k8s.io/controller-runtime/pkg/client"

	kio "github.com/go-kure/kure/pkg/io"
	"github.com/go-kure/kure/pkg/stack"
	"github.com/go-kure/kure/pkg/stack/layout"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam"
)

// kurelDomain is the label/annotation domain kurel stamps into every transform.
// The library default is oam.DefaultDomain ("gokure.dev"); kurel uses its own subdomain so
// kurel-rendered manifests are self-describing. Embedders override via TransformContext.Domain.
const kurelDomain = "launcher.gokure.dev"

// RenderInput is the parsed documents and the settings Render builds from. It
// holds no path and no flag: reading files and resolving flags is the caller's.
type RenderInput struct {
	// Application is the parsed Application, after its parameters are resolved.
	Application *oam.Application
	// ApplicationSource names the document in error text (kurel build passes the
	// file path). It reads only in messages.
	ApplicationSource string

	// PackageName and PackageVersion are the metadata of the package the
	// application comes from, "" for a bare application. With a name, the
	// objects carry the app.kubernetes.io labels (oam.TransformContext).
	PackageName    string
	PackageVersion string

	// Profile is the parsed ClusterProfile.
	Profile *oam.ClusterProfile
	// ProfileSource names the profile in error text, as ApplicationSource does.
	ProfileSource string

	// ClusterID and Namespace are the TransformContext values; Namespace "" leaves
	// the application's own.
	ClusterID string
	Namespace string

	// CapabilityDefs are the loaded CapabilityDefinitions, keyed by trait type.
	CapabilityDefs map[string]*oam.CapabilityDefinition
	// StrictCapabilities makes an unvalidated custom capability an error, not a warning.
	StrictCapabilities bool

	// Warn receives each warning the build raises. A nil Warn drops them.
	Warn func(string)
}

// RenderResult is what a build generated.
type RenderResult struct {
	// Applications are the generated applications, in generation order.
	Applications []oam.GeneratedApplication
	// Objects are every generated object, flattened in output order.
	Objects []*client.Object
	// YAML is Objects encoded as the build writes them; nil when there are none.
	YAML []byte
}

// Render is the transitional entry point that the moved tests and the kurel
// command share: it runs the build pipeline from the parsed documents to the
// encoded manifests. A later Build may replace it.
//
// t carries what the caller registered (NewBuiltinTransformer, then anything
// shipped or loaded from the application's own definitions and models), and
// Render sets its capability definitions, strictness and warning handler.
func Render(t *oam.Transformer, in RenderInput) (*RenderResult, error) {
	warn := in.Warn
	if warn == nil {
		warn = func(string) {}
	}
	t.SetCapabilityDefs(in.CapabilityDefs)
	t.SetStrictCapabilities(in.StrictCapabilities)
	t.SetWarningHandler(warn)

	evaluatedProfile, err := t.EvaluateProfile(in.Profile)
	if err != nil {
		return nil, errors.Wrapf(err, "evaluating profile %q", in.ProfileSource)
	}

	// Strictness stops at the envelope without this: ParseWithExtraTypes decodes with
	// KnownFields(true), but every Properties field is map[string]any, so a component
	// or trait property no handler declares was accepted and silently dropped
	// (go-kure/launcher#408).
	//
	// It runs HERE, and the order is load-bearing twice over. It follows
	// ResolveParameters: a package-mode document authors `${...}` placeholders
	// that are still bare strings until parameters are substituted, so checking before
	// that point would fail an integer- or boolean-typed property on the placeholder's
	// own type. And it follows EvaluateProfile: a trait a capability binding matches is
	// checked for nested Required on the properties the rendering merges into, so the
	// evaluated bindings must exist (go-kure/launcher#765).
	//
	// The profile's kubernetesVersion, when it states one, makes the same pass refuse
	// an authored field whose Kubernetes feature gate is off by default at that release
	// (go-kure/launcher#1183), unless its spec.featureGates sets that gate on, or sets
	// a gate off that the release would enable (go-kure/launcher#1231). A profile
	// without a version is judged as before.
	var target *oam.KubernetesVersion
	if v, ok := evaluatedProfile.Spec.TargetVersion(); ok {
		target = &v
	}
	//
	// The validator returns the document it validated, with the nested nulls stripped
	// and the values normalized, and leaves the input alone: Transform takes that copy, since
	// it does not strip or normalize authored properties itself (go-kure/launcher#1282).
	validated, err := t.ValidateAuthoredPropertiesForTargetWithGates(in.Application, evaluatedProfile.Spec.Capabilities, target, evaluatedProfile.Spec.FeatureGates)
	if err != nil {
		return nil, errors.Wrapf(err, "validating application file %q", in.ApplicationSource)
	}

	ctx := oam.TransformContext{
		ClusterID:    in.ClusterID,
		Namespace:    in.Namespace,
		Capabilities: evaluatedProfile.Spec.Capabilities,
		Classes:      evaluatedProfile.Spec.Classes,
		Metrics:      evaluatedProfile.Spec.Metrics,
		Domain:       kurelDomain,
		PackageName:  in.PackageName,
		AppVersion:   in.PackageVersion,
		// The same release the gate pass judged the authored properties by: the
		// objects generated from them are held to it too (go-kure/launcher#1230).
		TargetVersion: target,
		// The profile's spec.featureGates ride with it (go-kure/launcher#1231).
		FeatureGates: evaluatedProfile.Spec.FeatureGates,
	}

	cluster, err := t.Transform(validated, ctx)
	if err != nil {
		return nil, errors.Wrap(err, "transforming application")
	}

	if err := rejectLayoutAugmenters(cluster.Node); err != nil {
		return nil, err
	}

	apps, err := oam.GenerateApplications(cluster)
	if err != nil {
		return nil, errors.Wrap(err, "generating manifests")
	}
	if err := oam.CheckInDocumentCollisions(apps); err != nil {
		return nil, errors.Wrapf(err, "application %q", in.Application.Metadata.Name)
	}
	t.WarnForcedVolumes(apps)

	res := &RenderResult{Applications: apps, Objects: generatedObjects(apps)}
	if len(res.Objects) == 0 {
		return res, nil
	}
	res.YAML, err = kio.EncodeObjectsToYAML(res.Objects)
	if err != nil {
		return nil, errors.Wrap(err, "encoding YAML output")
	}
	return res, nil
}

// rejectLayoutAugmenters walks the transform result and fails loudly if any
// component's config implements layout.LayoutAugmenter without also
// implementing oam.LayoutAugmentationCoverage returning true, i.e. one whose
// AugmentLayout adds resources its Generate output does not contain. The
// build's generation (oam.GenerateApplications) never constructs or walks a
// layout.ManifestLayout, so such resources would otherwise be silently
// dropped, leaving any reference to them in the generated objects dangling.
// No built-in component needs this today: the only built-in augmenter,
// helmtemplate, reports coverage. The guard stays fail-closed for a
// registered handler that does: a LayoutAugmenter that does not also
// implement LayoutAugmentationCoverage, or implements it but returns false, is
// rejected — only an explicit true (asserting that Generate's own output
// already covers everything AugmentLayout would add, as helmtemplate's hook
// partition does) is let through.
func rejectLayoutAugmenters(node *stack.Node) error {
	if node == nil {
		return nil
	}
	if node.Bundle != nil {
		if err := rejectLayoutAugmentersInBundle(node.Bundle); err != nil {
			return err
		}
	}
	for _, child := range node.Children {
		if err := rejectLayoutAugmenters(child); err != nil {
			return err
		}
	}
	return nil
}

// rejectLayoutAugmentersInBundle mirrors oam.GenerateApplications' traversal (a
// bundle's own applications, then its children) so every Application this build
// would actually generate is checked.
func rejectLayoutAugmentersInBundle(bundle *stack.Bundle) error {
	if bundle == nil {
		return nil
	}
	for _, app := range bundle.Applications {
		if _, ok := app.Config.(layout.LayoutAugmenter); !ok {
			continue
		}
		if cov, ok := app.Config.(oam.LayoutAugmentationCoverage); ok && cov.GenerateCoversAugmentLayout() {
			continue
		}
		return errors.Errorf(
			"kurel build: component %q needs layout-level resources that this build path cannot generate — kurel build does not walk a layout.ManifestLayout, so those resources would be silently missing from the output; switch the component to a mode that does not need one",
			app.Name)
	}
	for _, child := range bundle.Children {
		if err := rejectLayoutAugmentersInBundle(child); err != nil {
			return err
		}
	}
	return nil
}

// generatedObjects flattens the generated applications into the build's output
// order.
func generatedObjects(apps []oam.GeneratedApplication) []*client.Object {
	var objects []*client.Object
	for _, app := range apps {
		objects = append(objects, app.Objects...)
	}
	return objects
}
