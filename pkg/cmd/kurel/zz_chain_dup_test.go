package kurel

import (
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/go-kure/kure/pkg/stack"
	"github.com/go-kure/kure/pkg/stack/layout"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam"
)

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
