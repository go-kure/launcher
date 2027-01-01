package kurel

import (
	"sigs.k8s.io/controller-runtime/pkg/client"

	kio "github.com/go-kure/kure/pkg/io"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam"
)

// runPipeline is what Render and Build share: the authored-property check, the
// transform and the generation of app for profile. subject names the document in
// the check's refusal, and place, where it is not nil, says where in the
// caller's file that refusal stands. It sets ctx's classes, metrics, target
// version and feature gates from profile, and its policy where profile states
// one; every other setting is the caller's.
func runPipeline(t *oam.Transformer, app *oam.Application, subject string, place func(error) error, profile oam.ClusterProfileSpec, ctx oam.TransformContext) ([]oam.GeneratedApplication, *oam.PolicyResult, error) {
	// Strictness stops at the envelope without this: ParseWithExtraTypes decodes with
	// KnownFields(true), but every Properties field is map[string]any, so a component
	// or trait property no handler declares was accepted and silently dropped
	// (go-kure/launcher#408).
	//
	// It runs HERE, on the application as it is built: a package's expressions
	// are evaluated before this (Build), so no property still holds an
	// expression's text where its type wants a number or a boolean.
	//
	// The profile's kubernetesVersion, when it states one, makes the same pass refuse
	// an authored field whose Kubernetes feature gate is off by default at that release
	// (go-kure/launcher#1183), unless its spec.featureGates sets that gate on, or sets
	// a gate off that the release would enable (go-kure/launcher#1231). A profile
	// without a version is judged as before.
	validated, target, err := checkAuthored(t, app, subject, place, profile)
	if err != nil {
		return nil, nil, err
	}

	ctx.Classes = profile.Classes
	ctx.Metrics = profile.Metrics
	// The same release the gate pass judged the authored properties by: the
	// objects generated from them are held to it too (go-kure/launcher#1230).
	ctx.TargetVersion = target
	// A chart is rendered for the patch level too, where one is written.
	ctx.TargetPatch = nil
	if patch, ok := profile.TargetPatch(); ok {
		ctx.TargetPatch = &patch
	}
	// The profile's spec.featureGates ride with it (go-kure/launcher#1231).
	ctx.FeatureGates = profile.FeatureGates
	// With no spec.policy the transform takes NoopPolicy, which allows no host access.
	if profile.Policy != nil {
		ctx.Policy = &profilePolicy{allow: *profile.Policy}
	}

	cluster, result, err := t.TransformWithPolicy(validated, ctx)
	if err != nil {
		return nil, nil, errors.Wrap(nameProfileField(err), "transforming application")
	}

	if err := rejectLayoutAugmenters(cluster.Node); err != nil {
		return nil, nil, err
	}

	apps, err := oam.GenerateApplications(cluster)
	if err != nil {
		return nil, nil, errors.Wrap(nameProfileField(err), "generating manifests")
	}
	if err := oam.CheckInDocumentCollisions(apps); err != nil {
		return nil, nil, errors.Wrapf(err, "application %q", app.Metadata.Name)
	}
	t.WarnForcedVolumes(apps)
	return apps, result, nil
}

// checkAuthored is the authored-property check of runPipeline. It returns the
// document it validated, with the nested nulls stripped and the values
// normalized, and the release the profile states, nil for none. app is not
// changed: Transform takes that copy, since it does not strip or normalize
// authored properties itself (go-kure/launcher#1282).
func checkAuthored(t *oam.Transformer, app *oam.Application, subject string, place func(error) error, profile oam.ClusterProfileSpec) (*oam.Application, *oam.KubernetesVersion, error) {
	var target *oam.KubernetesVersion
	if v, ok := profile.TargetVersion(); ok {
		target = &v
	}
	validated, err := t.ValidateAuthoredPropertiesForTargetWithGates(app, target, profile.FeatureGates)
	if err != nil {
		err = errors.Wrapf(err, "validating %s", subject)
		if place != nil {
			err = place(err)
		}
		return nil, nil, err
	}
	return validated, target, nil
}

// encodeObjects is the objects of apps in output order, and their YAML, nil when
// there are none.
func encodeObjects(apps []oam.GeneratedApplication) ([]*client.Object, []byte, error) {
	objects := generatedObjects(apps)
	if len(objects) == 0 {
		return objects, nil, nil
	}
	yaml, err := kio.EncodeObjectsToYAML(objects)
	if err != nil {
		return nil, nil, errors.Wrap(err, "encoding YAML output")
	}
	return objects, yaml, nil
}
