package oam_test

import (
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
)

// A fact that Fact does not know reads as not stated, and the values of a package
// may then change it, so every well-known fact is read back from a profile.
func TestClusterFacts_FactKnowsEveryWellKnownName(t *testing.T) {
	for _, known := range oam.WellKnownFacts() {
		profile, err := oam.ParseClusterProfile([]byte("apiVersion: launcher.gokure.dev/v1alpha1\nkind: ClusterProfile\n" +
			"metadata: {name: facts}\nspec:\n  facts:\n    " + known.Name + ": " + known.Example + "\n"))
		if err != nil {
			t.Fatalf("%s: %v", known.Name, err)
		}
		if got, ok := profile.Spec.Facts.Fact(known.Name); !ok || got != known.Example {
			t.Errorf("Fact(%q) = %q, %v, want %q", known.Name, got, ok, known.Example)
		}
	}
}
