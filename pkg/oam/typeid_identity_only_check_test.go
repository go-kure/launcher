package oam

import (
	"errors"
	"testing"
)

// CheckIdentityOnlyTraitTypes returns the refusal DeclareIdentityOnlyTraitTypes would give and
// declares nothing, for a name whose handler or rule is not registered yet.
func TestCheckIdentityOnlyTraitTypes(t *testing.T) {
	tr := identityOnlyTransformer(t)

	t.Run("takes a name with no handler registered, and declares nothing", func(t *testing.T) {
		ids := map[string]TypeID{"later.acme.example@v1": mustID(t, "later.acme.example@v1")}
		if err := tr.CheckIdentityOnlyTraitTypes(ids); err != nil {
			t.Fatalf("CheckIdentityOnlyTraitTypes = %v, want nil", err)
		}
		if _, err := tr.ResolveTraitType("later.acme.example@v1"); err == nil {
			t.Fatal("the check declared the type")
		}
	})

	t.Run("gives the refusal the declaration would", func(t *testing.T) {
		for name, ids := range map[string]map[string]TypeID{
			"a key declared already":        {"sticky": mustID(t, "other.acme.example@v1")},
			"a version of a flagless name":  {"later": mustID(t, "sticky.acme.example@v2")},
			"an identity that is not valid": {"later": {Name: "x", Version: "not-a-version"}},
		} {
			t.Run(name, func(t *testing.T) {
				if err := tr.CheckIdentityOnlyTraitTypes(ids); err == nil {
					t.Fatal("CheckIdentityOnlyTraitTypes took what the declaration refuses")
				}
			})
		}
	})

	t.Run("a checked name is then declared by the declaration", func(t *testing.T) {
		ids := map[string]TypeID{"later.acme.example@v1": mustID(t, "later.acme.example@v1")}
		if err := tr.CheckIdentityOnlyTraitTypes(ids); err != nil {
			t.Fatal(err)
		}
		tr.RegisterTrait("later.acme.example@v1", &stubTraitHandler{typ: "later.acme.example@v1"})
		if err := tr.DeclareIdentityOnlyTraitTypes(ids); err != nil {
			t.Fatalf("declaration after a clean check: %v", err)
		}
		if _, err := tr.ResolveTraitType("later.acme.example"); !errors.Is(err, ErrTypeIdentityRequired) {
			t.Fatalf("the short name resolves after the declaration: %v", err)
		}
	})
}

// TraitTypeRegistered says whether a trait handler or a trait lowering rule is registered
// under a plain key, declared or not.
func TestTraitTypeRegistered(t *testing.T) {
	tr := identityOnlyTransformer(t)
	for key, want := range map[string]bool{"sticky": true, "gizmo": true, "nothing": false, "": false} {
		if got := tr.TraitTypeRegistered(key); got != want {
			t.Errorf("TraitTypeRegistered(%q) = %v, want %v", key, got, want)
		}
	}
}
