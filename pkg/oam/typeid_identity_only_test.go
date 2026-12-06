package oam

import (
	"errors"
	"strings"
	"testing"
)

// identityOnlyTransformer has a component `widget`, an ordinary trait `sticky` and
// an identity-only trait `monitoring`, each declared under an identity, plus an
// identity-only trait `gizmo` whose registered key is no part of its identity.
func identityOnlyTransformer(t *testing.T) *Transformer {
	t.Helper()
	tr := NewTransformer(map[string]ComponentHandler{
		"widget":     &stubComponentHandler{typ: "widget"},
		"monitoring": &stubComponentHandler{typ: "monitoring"},
	}, map[string]TraitHandler{
		"sticky":     &stubTraitHandler{typ: "sticky"},
		"monitoring": &stubTraitHandler{typ: "monitoring"},
		"gizmo":      &stubTraitHandler{typ: "gizmo"},
	})
	if err := tr.DeclareComponentTypes(map[string]TypeID{
		"widget":     mustID(t, "widget.acme.example@v1"),
		"monitoring": mustID(t, "monitoring.other.example@v1"),
	}); err != nil {
		t.Fatal(err)
	}
	if err := tr.DeclareTraitTypes(map[string]TypeID{"sticky": mustID(t, "sticky.acme.example@v1")}); err != nil {
		t.Fatal(err)
	}
	if err := tr.DeclareIdentityOnlyTraitTypes(map[string]TypeID{
		"monitoring": mustID(t, "monitoring.acme.example@v1"),
		"gizmo":      mustID(t, "widget.acme.example@v2.1"),
	}); err != nil {
		t.Fatal(err)
	}
	return tr
}

func identityOnlyApp(typ string) *Application {
	return &Application{Spec: ApplicationSpec{Components: []Component{{Name: "a", Type: "widget", Traits: []Trait{{Type: typ}}}}}}
}

func TestResolveTypes_IdentityOnlyTrait(t *testing.T) {
	tr := identityOnlyTransformer(t)

	t.Run("a short or versionless reference is refused and names the identity", func(t *testing.T) {
		for _, ref := range []string{"monitoring", "monitoring@v1", "monitoring@v1.0.0", "monitoring.acme.example"} {
			got, err := tr.ResolveTypes(identityOnlyApp(ref))
			if !errors.Is(err, ErrTypeIdentityRequired) {
				t.Errorf("ResolveTypes(%q) error = %v, want ErrTypeIdentityRequired", ref, err)
				continue
			}
			if got != nil {
				t.Errorf("a refusal of %q returned an application", ref)
			}
			if !strings.Contains(err.Error(), "monitoring.acme.example@v1") || !strings.Contains(err.Error(), ref) {
				t.Errorf("the refusal of %q does not name the reference and the identity: %v", ref, err)
			}
		}
	})

	t.Run("the full identity resolves, in either spelling of its version", func(t *testing.T) {
		for _, ref := range []string{"monitoring.acme.example@v1", "monitoring.acme.example@v1.0.0"} {
			got, err := tr.ResolveTypes(identityOnlyApp(ref))
			if err != nil {
				t.Fatalf("ResolveTypes(%q) = %v", ref, err)
			}
			if typ := got.Spec.Components[0].Traits[0].Type; typ != "monitoring.acme.example@v1" {
				t.Errorf("ResolveTypes(%q) wrote %q", ref, typ)
			}
			if _, err := tr.resolveTypes(identityOnlyApp(ref)); err != nil {
				t.Errorf("resolveTypes(%q) = %v", ref, err)
			}
		}
		patch := NewTransformer(nil, map[string]TraitHandler{"patchy": &stubTraitHandler{typ: "patchy"}})
		if err := patch.DeclareIdentityOnlyTraitTypes(map[string]TypeID{"patchy": mustID(t, "patchy.acme.example@v1.0.0")}); err != nil {
			t.Fatal(err)
		}
		if _, err := patch.ResolveTraitType("patchy.acme.example@v1"); err != nil {
			t.Errorf("@v1 does not equal the declared @v1.0.0: %v", err)
		}
	})

	t.Run("other trait types and every component type keep their short names", func(t *testing.T) {
		app := &Application{Spec: ApplicationSpec{Components: []Component{
			{Name: "a", Type: "widget", Traits: []Trait{{Type: "sticky"}, {Type: "sticky@v1"}}},
			// The component position has its own type called monitoring: its short name is not refused.
			{Name: "b", Type: "monitoring"},
		}}}
		got, err := tr.ResolveTypes(app)
		if err != nil {
			t.Fatalf("ResolveTypes = %v", err)
		}
		if got.Spec.Components[1].Type != "monitoring.other.example@v1" || got.Spec.Components[0].Traits[0].Type != "sticky.acme.example@v1" {
			t.Errorf("short names were not resolved: %+v", got.Spec.Components)
		}
	})

	t.Run("a key that is no short name is refused too", func(t *testing.T) {
		// gizmo is registered under `gizmo`, but its identity is widget.acme.example: `gizmo`
		// is neither its short name nor its qualified name, and would dispatch with no identity.
		for _, ref := range []string{"gizmo", "widget.acme.example@v2.1.0"} {
			_, err := tr.ResolveTypes(identityOnlyApp(ref))
			if ref == "gizmo" && !errors.Is(err, ErrTypeIdentityRequired) {
				t.Errorf("ResolveTypes(gizmo) error = %v, want ErrTypeIdentityRequired", err)
			}
			if ref != "gizmo" && err != nil {
				t.Errorf("ResolveTypes(%q) = %v", ref, err)
			}
		}
	})

	t.Run("several identity-only versions: a name with no version is refused with every identity", func(t *testing.T) {
		many := NewTransformer(nil, map[string]TraitHandler{"mon1": &stubTraitHandler{typ: "mon1"}, "mon2": &stubTraitHandler{typ: "mon2"}})
		if err := many.DeclareIdentityOnlyTraitTypes(map[string]TypeID{
			"mon1": mustID(t, "monitoring.acme.example@v1"),
			"mon2": mustID(t, "monitoring.acme.example@v2"),
		}); err != nil {
			t.Fatal(err)
		}
		for _, ref := range []string{"monitoring", "monitoring.acme.example"} {
			_, err := many.ResolveTraitType(ref)
			if !errors.Is(err, ErrTypeIdentityRequired) {
				t.Errorf("ResolveTraitType(%q) error = %v, want ErrTypeIdentityRequired", ref, err)
				continue
			}
			if !strings.Contains(err.Error(), "monitoring.acme.example@v1") || !strings.Contains(err.Error(), "monitoring.acme.example@v2") {
				t.Errorf("the refusal of %q does not name both identities: %v", ref, err)
			}
		}
		if id, err := many.ResolveTraitType("monitoring.acme.example@v2"); err != nil || id.Version != "v2" {
			t.Errorf("ResolveTraitType(full identity) = %v, %v", id, err)
		}
	})

	t.Run("a registered key that two versions share still names every identity", func(t *testing.T) {
		keyed := NewTransformer(nil, map[string]TraitHandler{"monitoring": &stubTraitHandler{typ: "monitoring"}, "mon2": &stubTraitHandler{typ: "mon2"}})
		if err := keyed.DeclareIdentityOnlyTraitTypes(map[string]TypeID{
			"monitoring": mustID(t, "monitoring.acme.example@v1"),
			"mon2":       mustID(t, "monitoring.acme.example@v2"),
		}); err != nil {
			t.Fatal(err)
		}
		_, err := keyed.ResolveTraitType("monitoring")
		if !errors.Is(err, ErrTypeIdentityRequired) || !strings.Contains(err.Error(), "monitoring.acme.example@v1") || !strings.Contains(err.Error(), "monitoring.acme.example@v2") {
			t.Errorf("ResolveTraitType(monitoring) = %v, want ErrTypeIdentityRequired naming both identities", err)
		}
	})

	t.Run("ResolveTraitType refuses what the document refuses", func(t *testing.T) {
		if _, err := tr.ResolveTraitType("monitoring"); !errors.Is(err, ErrTypeIdentityRequired) {
			t.Errorf("ResolveTraitType(monitoring) error = %v", err)
		}
		if id, err := tr.ResolveTraitType("monitoring.acme.example@v1"); err != nil || id.String() != "monitoring.acme.example@v1" {
			t.Errorf("ResolveTraitType(identity) = %v, %v", id, err)
		}
		if _, err := tr.ResolveTraitType("sticky"); err != nil {
			t.Errorf("ResolveTraitType(sticky) = %v", err)
		}
	})

	t.Run("an authored text and an emitted key differ: resolveEmitted keeps a registered key", func(t *testing.T) {
		app := identityOnlyApp("monitoring")
		got, err := tr.resolveEmitted(app)
		if err != nil || got != app {
			t.Errorf("resolveEmitted refused or rewrote a registered key: %v", err)
		}
		if _, err := tr.resolveTypes(app); !errors.Is(err, ErrTypeIdentityRequired) {
			t.Errorf("resolveTypes accepted the authored key: %v", err)
		}
		// A short name nobody registered a key under is not kept: it is refused.
		other := NewTransformer(nil, map[string]TraitHandler{"plain": &stubTraitHandler{typ: "plain"}})
		if err := other.DeclareIdentityOnlyTraitTypes(map[string]TypeID{"plain": mustID(t, "keyed.acme.example@v1")}); err != nil {
			t.Fatal(err)
		}
		if _, err := other.resolveEmitted(identityOnlyApp("keyed")); !errors.Is(err, ErrTypeIdentityRequired) {
			t.Errorf("resolveEmitted kept an unregistered short name: %v", err)
		}
		if _, err := other.resolveEmitted(identityOnlyApp("keyed.acme.example@v1")); err != nil {
			t.Errorf("resolveEmitted refused the full identity: %v", err)
		}
	})
}

func TestParseWithExtraTypes_RefusesAShortNameOfAnIdentityOnlyTrait(t *testing.T) {
	tr := NewTransformer(map[string]ComponentHandler{
		"webservice": &stubComponentHandler{typ: "webservice"},
	}, map[string]TraitHandler{"scaler": &stubTraitHandler{typ: "scaler"}})
	if err := tr.DeclareComponentTypes(map[string]TypeID{"webservice": mustID(t, "webservice.launcher.gokure.dev@v1")}); err != nil {
		t.Fatal(err)
	}
	if err := tr.DeclareIdentityOnlyTraitTypes(map[string]TypeID{"scaler": mustID(t, "scaler.launcher.gokure.dev@v1")}); err != nil {
		t.Fatal(err)
	}
	lowerable := tr.LowerableTypes()
	for _, ref := range []string{"scaler", "scaler@v1", "scaler.launcher.gokure.dev"} {
		if _, err := ParseWithExtraTypes(identityDoc("webservice", ref), nil, lowerable); !errors.Is(err, ErrTypeIdentityRequired) {
			t.Errorf("ParseWithExtraTypes(%q) error = %v, want ErrTypeIdentityRequired", ref, err)
		}
	}
	if _, err := ParseWithExtraTypes(identityDoc("webservice", "scaler.launcher.gokure.dev@v1.0.0"), nil, lowerable); err != nil {
		t.Errorf("ParseWithExtraTypes(full identity) = %v", err)
	}
	// A snapshot keeps the flags it was taken with: a later declaration does not reach it.
	tr.RegisterTrait("later", &stubTraitHandler{typ: "later"})
	if err := tr.DeclareIdentityOnlyTraitTypes(map[string]TypeID{"later": mustID(t, "later.acme.example@v1")}); err != nil {
		t.Fatal(err)
	}
	if got, live := len(lowerable.identities.traits.only), len(tr.LowerableTypes().identities.traits.only); got != 1 || live != 2 {
		t.Errorf("flags in the snapshot = %d, in the live index = %d; want 1 and 2", got, live)
	}
}

func TestDeclareIdentityOnlyTraitTypes(t *testing.T) {
	t.Run("refuses what DeclareTraitTypes refuses and leaves the transformer as it was", func(t *testing.T) {
		tr := identityOnlyTransformer(t)
		before := tr.traitTypes
		for name, ids := range map[string]map[string]TypeID{
			"a name with no handler or rule": {"nothing": mustID(t, "nothing.acme.example@v1")},
			"a name declared twice":          {"sticky": mustID(t, "sticky.acme.example@v2")},
			"a duplicate version":            {"gizmo": mustID(t, "widget.acme.example@v2.1")},
		} {
			if err := tr.DeclareIdentityOnlyTraitTypes(ids); !errors.Is(err, ErrTypeRegistration) {
				t.Errorf("%s: error = %v, want ErrTypeRegistration", name, err)
			}
			if tr.traitTypes != before {
				t.Errorf("%s: a refused declaration changed the transformer", name)
			}
		}
	})

	t.Run("every version of a type is identity-only or none is", func(t *testing.T) {
		for name, declare := range map[string][2]func(*Transformer, map[string]TypeID) error{
			"ordinary then identity-only": {(*Transformer).DeclareTraitTypes, (*Transformer).DeclareIdentityOnlyTraitTypes},
			"identity-only then ordinary": {(*Transformer).DeclareIdentityOnlyTraitTypes, (*Transformer).DeclareTraitTypes},
		} {
			tr := NewTransformer(nil, map[string]TraitHandler{"mon1": &stubTraitHandler{typ: "mon1"}, "mon2": &stubTraitHandler{typ: "mon2"}})
			if err := declare[0](tr, map[string]TypeID{"mon1": mustID(t, "monitoring.acme.example@v1")}); err != nil {
				t.Fatal(err)
			}
			before := tr.traitTypes
			if err := declare[1](tr, map[string]TypeID{"mon2": mustID(t, "monitoring.acme.example@v2")}); !errors.Is(err, ErrTypeRegistration) {
				t.Errorf("%s: error = %v, want ErrTypeRegistration", name, err)
			}
			if tr.traitTypes != before {
				t.Errorf("%s: a refused declaration changed the transformer", name)
			}
		}
	})

	t.Run("flags only what it declared, and a later declaration keeps the flags", func(t *testing.T) {
		tr := identityOnlyTransformer(t)
		tr.RegisterTrait("late", &stubTraitHandler{typ: "late"})
		if err := tr.DeclareTraitTypes(map[string]TypeID{"late": mustID(t, "late.acme.example@v1")}); err != nil {
			t.Fatal(err)
		}
		for ref, wantRefused := range map[string]bool{"monitoring": true, "sticky": false, "late": false} {
			_, err := tr.ResolveTraitType(ref)
			if refused := errors.Is(err, ErrTypeIdentityRequired); refused != wantRefused {
				t.Errorf("ResolveTraitType(%q) = %v, refused %v, want %v", ref, err, refused, wantRefused)
			}
		}
	})
}
