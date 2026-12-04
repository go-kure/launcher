package definition_test

import (
	"slices"
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
)

// A hint changes no check (go-kure/launcher#1833): the same definition, with the field a hint names
// marked by hand, refuses the same values, and reading the hints leaves what the handler publishes as it
// was.
func TestHints_ChangeNoCheck(t *testing.T) {
	h := loadMarkers(t, allClasses)
	hints := h.Hints()
	if len(hints) == 0 {
		t.Fatal("the synthetic kind of the marker tests draws no hint: the case proves nothing")
	}
	policy := newMarkerPolicy(func(p *markerPolicy) { p.noSecrets = true; p.registries = []string{"registry.example"} })
	// spec.password (a string named for a credential) and spec.image are hinted and covered by no marker: a
	// value that a marker would refuse builds, as it did before the hint existed.
	spec := map[string]any{"password": "hunter2", "image": "registry.other/team/app:1.2.3"}
	before := buildComponent(h, policy, spec)
	if before != nil {
		t.Fatalf("an unmarked field was refused: %v", before)
	}
	boundsBefore := h.PropertySchema()["password"].BoundedBy
	if got := h.Hints(); !slices.Equal(got, hints) {
		t.Errorf("Hints changed between two reads:\n%v\n%v", got, hints)
	}
	if after := buildComponent(h, policy, spec); after != nil {
		t.Errorf("a build after the hints were read was refused: %v", after)
	}
	if got := h.PropertySchema()["password"].BoundedBy; !slices.Equal(got, boundsBefore) {
		t.Errorf("the published bounds of password changed: %v, was %v", got, boundsBefore)
	}
	// The same definition with both fields marked refuses them, with the classes of their checks, and draws
	// no hint for them.
	marked := loadMarkers(t, allClasses, marker{"spec.password", "secret"}, marker{"spec.image", "image"})
	if err := buildComponent(marked, policy, spec); err == nil {
		t.Fatal("the marked fields were accepted")
	} else if class, ok := classOf(err); !ok || (class != oam.RefusalExplicitSecret && class != oam.RefusalRegistry) {
		t.Errorf("class = %q (violation %v), want explicit-secret or registry: %v", class, ok, err)
	}
	for _, hint := range marked.Hints() {
		for _, field := range []string{"spec.password:", "spec.image:"} {
			if len(hint) >= len(field) && hint[:len(field)] == field {
				t.Errorf("a marked field draws a hint: %s", hint)
			}
		}
	}
}
