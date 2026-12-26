package kurel

import (
	"fmt"

	"sigs.k8s.io/controller-runtime/pkg/client"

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

	// ClusterID and Namespace are the TransformContext values; Namespace "" leaves
	// the application's own.
	ClusterID string
	Namespace string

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
// encoded manifests. Build is the entry point for a package; it runs the same
// pipeline as a package build (go-kure/launcher#2081 moves the command to it).
//
// t carries what the caller registered (NewBuiltinTransformer, then anything
// shipped or loaded from the application's own definitions and models), and
// Render sets its warning handler.
func Render(t *oam.Transformer, in RenderInput) (*RenderResult, error) {
	warn := in.Warn
	if warn == nil {
		warn = func(string) {}
	}
	t.SetWarningHandler(warn)

	apps, _, err := runPipeline(t, in.Application, fmt.Sprintf("application file %q", in.ApplicationSource), in.Profile.Spec, oam.TransformContext{
		ClusterID:   in.ClusterID,
		Namespace:   in.Namespace,
		Domain:      kurelDomain,
		PackageName: in.PackageName,
		AppVersion:  in.PackageVersion,
	})
	if err != nil {
		return nil, err
	}
	objects, yaml, err := encodeObjects(apps)
	if err != nil {
		return nil, err
	}
	return &RenderResult{Applications: apps, Objects: objects, YAML: yaml}, nil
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
