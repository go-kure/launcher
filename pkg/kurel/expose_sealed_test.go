package kurel

import (
	"os"
	"testing"

	kio "github.com/go-kure/kure/pkg/io"

	"github.com/go-kure/launcher/pkg/oam"
)

// buildFixtureYAML runs the same pipeline runBuild uses (parse -> EvaluateProfile ->
// Transform -> collect -> encode) against a fixture's app.yaml and the given profile
// bytes, and returns the encoded manifest YAML. Unlike the spike's version, this
// calls transformer.Transform (not TransformAll, which does not exist on this
// branch): ExposeRule is a trait-position lowering rule, so it can only ever settle
// the single authored Application into itself — no document-position rule is
// registered anywhere in NewBuiltinTransformer, so a 1->N fan-out never occurs here.
func buildFixtureYAML(t *testing.T, appPath string, profileData []byte) []byte {
	t.Helper()
	appData, err := os.ReadFile(appPath)
	if err != nil {
		t.Fatalf("reading %q: %v", appPath, err)
	}
	transformer := NewBuiltinTransformer()
	app, err := oam.ParseWithExtraTypes(appData, nil, transformer.LowerableTypes())
	if err != nil {
		t.Fatalf("parsing %q: %v", appPath, err)
	}
	profile, err := oam.ParseClusterProfile(profileData)
	if err != nil {
		t.Fatalf("parsing profile: %v", err)
	}
	evaluatedProfile, err := transformer.EvaluateProfile(profile)
	if err != nil {
		t.Fatalf("evaluating profile: %v", err)
	}
	ctx := oam.TransformContext{Capabilities: evaluatedProfile.Spec.Capabilities, Classes: evaluatedProfile.Spec.Classes, Domain: kurelDomain}
	cluster, err := transformer.Transform(app, ctx)
	if err != nil {
		t.Fatalf("Transform: %v", err)
	}
	apps, err := oam.GenerateApplications(cluster)
	if err != nil {
		t.Fatalf("generating manifests: %v", err)
	}
	got, err := kio.EncodeObjectsToYAML(generatedObjects(apps))
	if err != nil {
		t.Fatalf("encoding YAML: %v", err)
	}
	return got
}
