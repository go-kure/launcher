package oam

import (
	"strings"
	"testing"
)

const (
	// builtinStyleKey is the plain key a built-in trait is registered under, and
	// builtinStyleID the identity it declares: the engine keeps an authored trait of
	// either spelling under the key.
	builtinStyleKey = "metadata"
	builtinStyleID  = "metadata.launcher.gokure.dev@v1"
)

// builtinStyleTransformer registers handlers under the plain keys metadata and metrics and
// declares the identity of metadata, as registry.DeclareTypes does for a built-in trait
// (go-kure/launcher#1931). rules are registered as rules that are not built in.
func builtinStyleTransformer(t *testing.T, rules ...capabilityTraitRule) *Transformer {
	t.Helper()
	tr := traitRuleTransformer(false, rules, builtinStyleKey, "metrics")
	if err := tr.DeclareTraitTypes(map[string]TypeID{builtinStyleKey: mustID(t, builtinStyleID)}); err != nil {
		t.Fatal(err)
	}
	return tr
}

// builtinStyleEntries are the spellings of a list entry that resolve to the declared type.
var builtinStyleEntries = []string{
	builtinStyleKey,
	builtinStyleID,
	"metadata.launcher.gokure.dev@v1.0.0",
	"metadata.launcher.gokure.dev@v1.0",
	"metadata.launcher.gokure.dev",
}

// A forbid, an allow and a require entry that names a declared type by its full identity act
// exactly as the plain entry does, whichever way the trait was authored. The forbid entry used
// to forbid nothing, with no message: the trait is kept under its key, and the entry became the
// canonical identity, which is not that key.
func TestCapability_EntryThatResolvesToABuiltinActsAsItsRegisteredKey(t *testing.T) {
	authored := map[string][]string{
		"authored by key":      {builtinStyleKey},
		"authored by identity": {builtinStyleID},
	}
	for _, entry := range builtinStyleEntries {
		for how, types := range authored {
			t.Run("forbid "+entry+" "+how, func(t *testing.T) {
				err := transformTraits(builtinStyleTransformer(t), types, &constrainedPolicy{forbidden: []string{entry}})
				wantTraitCapabilityRefusal(t, err)
				if want := `"` + builtinStyleKey + `"`; !strings.Contains(err.Error(), want) {
					t.Fatalf("the refusal should name the trait as %s: %v", want, err)
				}
			})
			t.Run("allow "+entry+" "+how, func(t *testing.T) {
				if err := transformTraits(builtinStyleTransformer(t), types, &constrainedPolicy{allowed: []string{entry}}); err != nil {
					t.Fatalf("an allow entry %q must allow the trait kept under %q: %v", entry, builtinStyleKey, err)
				}
				wantTraitCapabilityRefusal(t, transformTraits(builtinStyleTransformer(t), types, &constrainedPolicy{allowed: []string{"metrics"}}))
			})
			t.Run("require "+entry+" "+how, func(t *testing.T) {
				if err := transformTraits(builtinStyleTransformer(t), types, &constrainedPolicy{required: []string{entry}}); err != nil {
					t.Fatalf("a require entry %q must be met by the trait kept under %q: %v", entry, builtinStyleKey, err)
				}
				wantTraitCapabilityRefusal(t, transformTraits(builtinStyleTransformer(t), types, &constrainedPolicy{required: []string{"metrics"}}))
			})
		}
	}
}

// The same holds for a trait a rule wrote as the full identity: it is judged under its key.
func TestCapability_EntryThatResolvesToABuiltinJudgesAnEmittedTrait(t *testing.T) {
	build := func(t *testing.T) *Transformer {
		t.Helper()
		return builtinStyleTransformer(t, capabilityTraitRule{typ: "carry", emit: builtinStyleID})
	}
	for _, entry := range []string{builtinStyleID, "metadata.launcher.gokure.dev@v1.0.0"} {
		t.Run(entry, func(t *testing.T) {
			wantTraitCapabilityRefusal(t, transformTraits(build(t), []string{"carry"}, &constrainedPolicy{forbidden: []string{entry}}))
			if err := transformTraits(build(t), []string{"carry"}, &constrainedPolicy{allowed: []string{"carry", entry}}); err != nil {
				t.Fatalf("an allow entry %q must allow the emitted trait: %v", entry, err)
			}
			if err := transformTraits(build(t), []string{"carry"}, &constrainedPolicy{required: []string{entry}}); err != nil {
				t.Fatalf("a require entry %q must be met by the emitted trait: %v", entry, err)
			}
		})
	}
}

// Controls: an entry that resolves to nothing stays as written and matches nothing, as before.
func TestCapability_EntryThatResolvesToNothingIsLeftAsWritten(t *testing.T) {
	for _, entry := range []string{"metadata.launcher.gokure.dev@v2", "nope", "nope@v1", "metadata@garbage"} {
		t.Run(entry, func(t *testing.T) {
			if err := transformTraits(builtinStyleTransformer(t), []string{builtinStyleKey}, &constrainedPolicy{forbidden: []string{entry}}); err != nil {
				t.Fatalf("a forbid entry %q names no declared type and must stay unmatched: %v", entry, err)
			}
			wantTraitCapabilityRefusal(t, transformTraits(builtinStyleTransformer(t), []string{builtinStyleKey}, &constrainedPolicy{allowed: []string{entry}}))
			wantTraitCapabilityRefusal(t, transformTraits(builtinStyleTransformer(t), []string{builtinStyleKey}, &constrainedPolicy{required: []string{entry}}))
		})
	}
}

// A trait document is an identity-only type keyed by its canonical identity: an entry written
// as its full identity keeps acting on it, in either spelling of the version.
func TestCapability_FullIdentityEntryOfIdentityOnlyTypeActsOnTheType(t *testing.T) {
	only := map[string]string{identityOnlyKey: identityOnlyKey}
	for _, entry := range []string{"x.example@v1", "x.example@v1.0.0"} {
		t.Run(entry, func(t *testing.T) {
			wantTraitCapabilityRefusal(t, transformTraits(listTransformer(t, only, nil), []string{"x.example@v1"}, &constrainedPolicy{forbidden: []string{entry}}))
			if err := transformTraits(listTransformer(t, only, nil), []string{"x.example@v1"}, &constrainedPolicy{allowed: []string{entry}}); err != nil {
				t.Fatalf("an allow entry %q must allow the trait document: %v", entry, err)
			}
			if err := transformTraits(listTransformer(t, only, nil), []string{"x.example@v1"}, &constrainedPolicy{required: []string{entry}}); err != nil {
				t.Fatalf("a require entry %q must be met by the trait document: %v", entry, err)
			}
		})
	}
}

// An entry the resolver finds ambiguous between declared types that are not identity-only would
// match nothing, so a forbid entry would forbid nothing, with no message. It is refused, in all
// three lists, in the words the resolver uses for an author's ambiguous reference.
func TestCapability_AmbiguousEntryIsRefusedNamingEveryCandidate(t *testing.T) {
	normal := map[string]string{"x.one@v1.0.0": "x.one@v1.0.0", "x.other@v1.0.0": "x.other@v1.0.0"}
	versions := map[string]string{"y.example@v1.0.0": "y.example@v1.0.0", "y.example@v2.0.0": "y.example@v2.0.0"}
	for _, c := range []struct {
		entry string
		types map[string]string
		names []string
	}{
		{"x", normal, []string{"x.one", "x.other"}},
		{"x@v1", normal, []string{"x.one", "x.other"}},
		{"y.example", versions, []string{"v1.0.0", "v2.0.0"}},
	} {
		for list, policy := range listPolicies(c.entry) {
			t.Run(list+" "+c.entry, func(t *testing.T) {
				err := transformTraits(listTransformer(t, nil, c.types), nil, policy)
				wantTraitCapabilityRefusal(t, err)
				if !strings.Contains(err.Error(), "ambiguous") {
					t.Fatalf("the refusal should say the entry is ambiguous: %v", err)
				}
				for _, name := range c.names {
					if !strings.Contains(err.Error(), name) {
						t.Fatalf("the refusal should name %s: %v", name, err)
					}
				}
			})
		}
	}
}

// Controls: a version that is none is no identity, so the entry stays unmatched; and a name that
// is itself a registered key is matched as that key, so it is no fail-open and is not refused.
func TestCapability_AmbiguousEntryThatIsNoIdentityOrIsAKeyIsNotRefused(t *testing.T) {
	normal := map[string]string{"x.one@v1.0.0": "x.one@v1.0.0", "x.other@v1.0.0": "x.other@v1.0.0"}
	for _, entry := range []string{"x@garbage", "x@", "x@v1.x"} {
		if err := transformTraits(listTransformer(t, nil, normal), nil, &constrainedPolicy{forbidden: []string{entry}, allowed: []string{entry}}); err != nil {
			t.Errorf("entry %q has no valid version and must stay unmatched, not refused: %v", entry, err)
		}
	}
	if err := transformTraits(listTransformer(t, nil, normal, "x"), nil, &constrainedPolicy{forbidden: []string{"x"}}); err != nil {
		t.Errorf("an entry equal to a registered key is matched as that key and is not refused: %v", err)
	}
}

// An entry that reads as a registered trait key does is matched as that key, as it was before the
// ambiguity refusal, so it is not refused even where its short name is shared by two types (x is
// claimed by x.one and x.other). One rule decides: the entry matches a key when capabilityKey of
// the key equals capabilityKey of the entry, whichever way each is spelled (as written, in the
// canonical form of the version, or in the shorter form of it). The key is registered for the type
// x.one@v1.0.0 under each spelling, and the entry is written in each spelling, in all three lists.
func TestCapability_AmbiguousEntryThatReadsAsARegisteredKeyActsAsThatKey(t *testing.T) {
	spellings := []string{"x@v1", "x@v1.0", "x@v1.0.0"}
	for _, key := range spellings {
		for _, entry := range spellings {
			t.Run("key "+key+" entry "+entry, func(t *testing.T) {
				build := func(t *testing.T) *Transformer {
					return listTransformer(t, nil, map[string]string{key: "x.one@v1.0.0", "other": "x.other@v1.0.0"})
				}
				authored := []string{"x.one@v1"}
				wantTraitCapabilityRefusal(t, transformTraits(build(t), authored, &constrainedPolicy{forbidden: []string{entry}}))
				if err := transformTraits(build(t), authored, &constrainedPolicy{allowed: []string{entry}}); err != nil {
					t.Fatalf("an allow entry %q must allow the trait keyed %q: %v", entry, key, err)
				}
				if err := transformTraits(build(t), authored, &constrainedPolicy{required: []string{entry}}); err != nil {
					t.Fatalf("a require entry %q must be met by the trait keyed %q: %v", entry, key, err)
				}
			})
		}
	}
	// Control: an entry of another version reads as no key, so it stays the ambiguity it is.
	for list, policy := range listPolicies("x@v2") {
		t.Run("other version "+list, func(t *testing.T) {
			tr := listTransformer(t, nil, map[string]string{"x@v1": "x.one@v1.0.0", "other": "x.other@v1.0.0"})
			err := transformTraits(tr, nil, policy)
			wantTraitCapabilityRefusal(t, err)
			if !strings.Contains(err.Error(), "ambiguous") {
				t.Fatalf("the refusal should say the entry is ambiguous: %v", err)
			}
		})
	}
}
