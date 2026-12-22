package oam

import (
	"errors"
	"strings"
	"testing"
)

// capabilityEmitRule is a component-position rule whose emitted part carries a trait
// the rule wrote itself, plus the authored traits it was handed when forward is set.
type capabilityEmitRule struct {
	typ     string
	emit    string
	forward bool
}

func (r capabilityEmitRule) ComponentType() string { return r.typ }
func (r capabilityEmitRule) LowerComponent(c *Component, _ LoweringContext) (LoweringResult, error) {
	part := Component{Name: c.Name, Type: "part", Properties: map[string]any{}}
	if r.forward {
		part.Traits = append(part.Traits, c.Traits...)
	}
	if r.emit != "" {
		part.Traits = append(part.Traits, Trait{Type: r.emit, Properties: map[string]any{}})
	}
	return LoweringResult{Components: []Component{part}}, nil
}

func emittedTraitTransformer(rule capabilityEmitRule) *Transformer {
	tr := NewTransformer(
		map[string]ComponentHandler{"part": &pipelineComponentHandler{typ: "part"}},
		map[string]TraitHandler{
			"expose":  &stubTraitHandler{typ: "expose"},
			"metrics": &stubTraitHandler{typ: "metrics"},
		},
	)
	tr.RegisterComponentLowering(rule)
	return tr
}

func transformEmitted(t *testing.T, rule capabilityEmitRule, authored []Trait, policy EnvironmentPolicy) error {
	t.Helper()
	return transformEmittedWith(t, emittedTraitTransformer(rule), rule, authored, policy)
}

func transformEmittedWith(t *testing.T, tr *Transformer, rule capabilityEmitRule, authored []Trait, policy EnvironmentPolicy) error {
	t.Helper()
	_, _, err := tr.TransformWithPolicy(siblingDoc(Component{Name: "web", Type: rule.typ, Traits: authored}), TransformContext{Policy: policy})
	return err
}

func wantTraitCapabilityRefusal(t *testing.T, err error) {
	t.Helper()
	var ve *ViolationError
	if !errors.As(err, &ve) {
		t.Fatalf("want a ViolationError, got %T: %v", err, err)
	}
	if ve.Class != RefusalTraitCapability {
		t.Fatalf("want class %v, got %v (%v)", RefusalTraitCapability, ve.Class, err)
	}
}

func TestCapability_EmittedTraitForbidden(t *testing.T) {
	err := transformEmitted(t, capabilityEmitRule{typ: "bundle", emit: "expose"}, nil,
		&constrainedPolicy{forbidden: []string{"expose"}})
	wantTraitCapabilityRefusal(t, err)
}

func TestCapability_EmittedTraitOutsideAllowedList(t *testing.T) {
	err := transformEmitted(t, capabilityEmitRule{typ: "bundle", emit: "expose"}, nil,
		&constrainedPolicy{allowed: []string{"metrics"}})
	wantTraitCapabilityRefusal(t, err)
}

func TestCapability_EmittedTraitInsideAllowedList(t *testing.T) {
	err := transformEmitted(t, capabilityEmitRule{typ: "bundle", emit: "expose"}, nil,
		&constrainedPolicy{allowed: []string{"expose"}})
	if err != nil {
		t.Fatalf("an emitted trait inside the allowed list must pass: %v", err)
	}
}

// An emitted trait counts toward required: the policy judges the output.
func TestCapability_EmittedTraitSatisfiesRequired(t *testing.T) {
	policy := &constrainedPolicy{required: []string{"expose"}}
	if err := transformEmitted(t, capabilityEmitRule{typ: "bundle", emit: "expose"}, nil, policy); err != nil {
		t.Fatalf("a required trait carried only by an emitted part must pass: %v", err)
	}
	// The same policy refuses when nothing, authored or emitted, carries it.
	wantTraitCapabilityRefusal(t, transformEmitted(t, capabilityEmitRule{typ: "bundle"}, nil, policy))
}

// Controls: a rule that only forwards authored traits changes nothing, and a
// policy with no constraints judges nothing.
func TestCapability_ForwardedTraitsAndNoopPolicyUnchanged(t *testing.T) {
	authored := []Trait{{Type: "metrics", Properties: map[string]any{}}}
	if err := transformEmitted(t, capabilityEmitRule{typ: "bundle", forward: true}, authored,
		&constrainedPolicy{allowed: []string{"metrics"}}); err != nil {
		t.Fatalf("forwarded authored trait inside the allowed list must pass: %v", err)
	}
	if err := transformEmitted(t, capabilityEmitRule{typ: "bundle", emit: "expose"}, nil, &NoopPolicy{}); err != nil {
		t.Fatalf("NoopPolicy must not refuse an emitted trait: %v", err)
	}
}

// A rule registered as launcher's own (RegisterBuiltinComponentLowering) is
// exempt: its traits are launcher's opinions, so the same rule and policy that the
// tests above refuse pass here, and a required trait it writes does not count.
func TestCapability_BuiltinRuleTraitsAreExempt(t *testing.T) {
	rule := capabilityEmitRule{typ: "bundle", emit: "expose"}
	builtin := func() *Transformer {
		tr := NewTransformer(
			map[string]ComponentHandler{"part": &pipelineComponentHandler{typ: "part"}},
			map[string]TraitHandler{"expose": &stubTraitHandler{typ: "expose"}},
		)
		tr.RegisterBuiltinComponentLowering(rule)
		return tr
	}
	for name, policy := range map[string]*constrainedPolicy{
		"forbidden":   {forbidden: []string{"expose"}},
		"not allowed": {allowed: []string{"metrics"}},
	} {
		if err := transformEmittedWith(t, builtin(), rule, nil, policy); err != nil {
			t.Errorf("%s: a builtin rule's trait must not be judged: %v", name, err)
		}
	}
	wantTraitCapabilityRefusal(t, transformEmittedWith(t, builtin(), rule, nil, &constrainedPolicy{required: []string{"expose"}}))
}

// A rule that writes a trait as a declared identity is judged under the registered name the
// policy lists use, never under the identity string.
func TestCapability_EmittedQualifiedTraitIsJudgedByRegisteredName(t *testing.T) {
	const qualified = "expose.acme.example@v1"
	rule := capabilityEmitRule{typ: "bundle", emit: qualified}
	build := func(t *testing.T) *Transformer {
		t.Helper()
		tr := emittedTraitTransformer(rule)
		if err := tr.DeclareTraitTypes(map[string]TypeID{"expose": mustID(t, qualified)}); err != nil {
			t.Fatal(err)
		}
		return tr
	}
	t.Run("forbidden", func(t *testing.T) {
		wantTraitCapabilityRefusal(t, transformEmittedWith(t, build(t), rule, nil, &constrainedPolicy{forbidden: []string{"expose"}}))
	})
	t.Run("allowed", func(t *testing.T) {
		if err := transformEmittedWith(t, build(t), rule, nil, &constrainedPolicy{allowed: []string{"expose"}}); err != nil {
			t.Fatalf("a qualified emitted trait whose registered name is allowed must pass: %v", err)
		}
	})
	t.Run("required", func(t *testing.T) {
		if err := transformEmittedWith(t, build(t), rule, nil, &constrainedPolicy{required: []string{"expose"}}); err != nil {
			t.Fatalf("a qualified emitted trait must satisfy a required registered name: %v", err)
		}
	})
	t.Run("outside allowed", func(t *testing.T) {
		wantTraitCapabilityRefusal(t, transformEmittedWith(t, build(t), rule, nil, &constrainedPolicy{allowed: []string{"metrics"}}))
	})
}

// capabilityTraitRule is a trait-position rule that claims the Trait Kind typ. It
// writes a trait of Kind emit and a part carrying a trait of Kind nested, when
// they are set.
type capabilityTraitRule struct{ typ, emit, nested string }

func (r capabilityTraitRule) TraitType() string { return r.typ }

func (r capabilityTraitRule) LowerTrait(_ *Trait, _ LoweringContext) (LoweringResult, error) {
	var res LoweringResult
	if r.emit != "" {
		res.Traits = append(res.Traits, Trait{Type: r.emit, Properties: map[string]any{}})
	}
	if r.nested != "" {
		res.Components = append(res.Components, Component{
			Name: "web-part", Type: "part", Properties: map[string]any{},
			Traits: []Trait{{Type: r.nested, Properties: map[string]any{}}},
		})
	}
	return res, nil
}

// traitRuleTransformer registers rules (as built-in ones when builtin) and a stub
// handler for each of handlers.
func traitRuleTransformer(builtin bool, rules []capabilityTraitRule, handlers ...string) *Transformer {
	traits := map[string]TraitHandler{}
	for _, h := range handlers {
		traits[h] = &stubTraitHandler{typ: h}
	}
	tr := NewTransformer(map[string]ComponentHandler{"part": &pipelineComponentHandler{typ: "part"}}, traits)
	for _, r := range rules {
		if builtin {
			tr.RegisterBuiltinTraitLowering(r)
		} else {
			tr.RegisterTraitLowering(r)
		}
	}
	return tr
}

func transformTraits(tr *Transformer, authored []string, policy EnvironmentPolicy) error {
	traits := make([]Trait, len(authored))
	for i, typ := range authored {
		traits[i] = Trait{Type: typ, Properties: map[string]any{}}
	}
	_, _, err := tr.TransformWithPolicy(siblingDoc(Component{Name: "web", Type: "part", Traits: traits}), TransformContext{Policy: policy})
	return err
}

// The traits a trait rule that is not built in writes are judged, as a model's part
// traits are: forbidden, outside the allowed list, and counted toward required.
func TestCapability_TraitRuleOutputIsJudged(t *testing.T) {
	rule := []capabilityTraitRule{{typ: "carry", emit: "metrics"}}
	build := func() *Transformer { return traitRuleTransformer(false, rule, "metrics") }
	t.Run("forbidden", func(t *testing.T) {
		wantTraitCapabilityRefusal(t, transformTraits(build(), []string{"carry"}, &constrainedPolicy{forbidden: []string{"metrics"}}))
	})
	t.Run("outside the allowed list", func(t *testing.T) {
		wantTraitCapabilityRefusal(t, transformTraits(build(), []string{"carry"}, &constrainedPolicy{allowed: []string{"carry"}}))
	})
	t.Run("inside the allowed list", func(t *testing.T) {
		if err := transformTraits(build(), []string{"carry"}, &constrainedPolicy{allowed: []string{"carry", "metrics"}}); err != nil {
			t.Fatalf("an emitted trait inside the allowed list must pass: %v", err)
		}
	})
	t.Run("satisfies required", func(t *testing.T) {
		policy := &constrainedPolicy{required: []string{"metrics"}}
		if err := transformTraits(build(), []string{"carry"}, policy); err != nil {
			t.Fatalf("a required trait written by a trait rule must pass: %v", err)
		}
		wantTraitCapabilityRefusal(t, transformTraits(traitRuleTransformer(false, nil, "carry", "metrics"), []string{"carry"}, policy))
	})
}

// A trait rule that emits a part holding a trait is judged on that trait too: the
// part's traits are what a trait document that asks for built-in traits writes.
func TestCapability_TraitRuleNestedPartTraitIsJudged(t *testing.T) {
	rule := []capabilityTraitRule{{typ: "carry", nested: "metrics"}}
	build := func() *Transformer { return traitRuleTransformer(false, rule, "metrics") }
	wantTraitCapabilityRefusal(t, transformTraits(build(), []string{"carry"}, &constrainedPolicy{forbidden: []string{"metrics"}}))
	wantTraitCapabilityRefusal(t, transformTraits(build(), []string{"carry"}, &constrainedPolicy{allowed: []string{"carry"}}))
	if err := transformTraits(build(), []string{"carry"}, &constrainedPolicy{required: []string{"metrics"}}); err != nil {
		t.Fatalf("a required trait carried by an emitted part must pass: %v", err)
	}
}

// A built-in trait rule (expose) is unchanged: the authored type is judged, and
// what the rule writes is launcher's opinion.
func TestCapability_BuiltinTraitRuleOutputIsExempt(t *testing.T) {
	rule := []capabilityTraitRule{{typ: "expose", emit: "ingress"}}
	build := func() *Transformer { return traitRuleTransformer(true, rule, "ingress") }
	for name, policy := range map[string]*constrainedPolicy{
		"forbidden":   {forbidden: []string{"ingress"}},
		"not allowed": {allowed: []string{"expose"}},
	} {
		if err := transformTraits(build(), []string{"expose"}, policy); err != nil {
			t.Errorf("%s: a built-in trait rule's output must not be judged: %v", name, err)
		}
	}
	wantTraitCapabilityRefusal(t, transformTraits(build(), []string{"expose"}, &constrainedPolicy{forbidden: []string{"expose"}}))
	wantTraitCapabilityRefusal(t, transformTraits(build(), []string{"expose"}, &constrainedPolicy{required: []string{"ingress"}}))
}

const canonicalTraitKey = "x.example@v1.0.0"

// canonicalTraitTransformer registers a trait handler under the canonical key of a
// declared identity, as a trait loaded from a model is keyed, and a rule that
// writes the trait under the short spelling x.example@v1.
func canonicalTraitTransformer(t *testing.T) *Transformer {
	t.Helper()
	tr := traitRuleTransformer(false, []capabilityTraitRule{{typ: "carry", emit: "x.example@v1"}}, canonicalTraitKey, "metrics")
	if err := tr.DeclareTraitTypes(map[string]TypeID{canonicalTraitKey: mustID(t, canonicalTraitKey)}); err != nil {
		t.Fatal(err)
	}
	return tr
}

// A forbid, an allow and a require entry written x.example@v1 act on a trait keyed
// x.example@v1.0.0, whether the document wrote the trait or a rule did.
func TestCapability_ListEntryIsReadInCanonicalForm(t *testing.T) {
	for _, src := range []struct {
		name     string
		authored []string
	}{
		{"authored", []string{"x.example@v1"}},
		{"emitted by a rule", []string{"carry"}},
	} {
		t.Run(src.name, func(t *testing.T) {
			t.Run("forbid", func(t *testing.T) {
				wantTraitCapabilityRefusal(t, transformTraits(canonicalTraitTransformer(t), src.authored, &constrainedPolicy{forbidden: []string{"x.example@v1"}}))
			})
			t.Run("allow", func(t *testing.T) {
				allowed := []string{"x.example@v1", "carry"}
				if err := transformTraits(canonicalTraitTransformer(t), src.authored, &constrainedPolicy{allowed: allowed}); err != nil {
					t.Fatalf("an allow entry x.example@v1 must allow the trait keyed %s: %v", canonicalTraitKey, err)
				}
				wantTraitCapabilityRefusal(t, transformTraits(canonicalTraitTransformer(t), src.authored, &constrainedPolicy{allowed: []string{"carry", "metrics"}}))
			})
			t.Run("require", func(t *testing.T) {
				if err := transformTraits(canonicalTraitTransformer(t), src.authored, &constrainedPolicy{required: []string{"x.example@v1"}}); err != nil {
					t.Fatalf("a require entry x.example@v1 must be met by the trait keyed %s: %v", canonicalTraitKey, err)
				}
				wantTraitCapabilityRefusal(t, transformTraits(canonicalTraitTransformer(t), src.authored, &constrainedPolicy{required: []string{"x.example@v2"}}))
			})
			t.Run("canonical entry", func(t *testing.T) {
				wantTraitCapabilityRefusal(t, transformTraits(canonicalTraitTransformer(t), src.authored, &constrainedPolicy{forbidden: []string{canonicalTraitKey}}))
			})
		})
	}
}

// A refusal names the trait by its registered key, never by a rewritten policy string.
func TestCapability_RefusalNamesTheRegisteredKey(t *testing.T) {
	err := transformTraits(canonicalTraitTransformer(t), []string{"x.example@v1"}, &constrainedPolicy{forbidden: []string{"x.example@v1"}})
	wantTraitCapabilityRefusal(t, err)
	if want := `"` + canonicalTraitKey + `"`; !strings.Contains(err.Error(), want) {
		t.Fatalf("the refusal should name the trait as %s: %v", want, err)
	}
}

// An entry that is not a valid identity is compared as written, and so is a plain
// entry: neither is rewritten.
func TestCapability_EntryThatIsNotAnIdentityIsLeftAsWritten(t *testing.T) {
	for _, entry := range []string{"metrics", "X@v1", "x@", "x@vfoo", "@v1"} {
		if got := canonicalCapabilityEntry(entry); got != entry {
			t.Errorf("canonicalCapabilityEntry(%q) = %q, want it unchanged", entry, got)
		}
	}
	tr := traitRuleTransformer(false, nil, "metrics")
	wantTraitCapabilityRefusal(t, transformTraits(tr, []string{"metrics"}, &constrainedPolicy{forbidden: []string{"metrics"}}))
}

// A handler registered under a plain key that holds an @ and no declared identity
// still matches its own list entry: the types the lists compare against are read
// in the same form as the entries.
func TestCapability_UndeclaredKeyWithAtMatchesItsOwnEntry(t *testing.T) {
	build := func() *Transformer { return traitRuleTransformer(false, nil, "custom@v1") }
	wantTraitCapabilityRefusal(t, transformTraits(build(), []string{"custom@v1"}, &constrainedPolicy{forbidden: []string{"custom@v1"}}))
	if err := transformTraits(build(), []string{"custom@v1"}, &constrainedPolicy{allowed: []string{"custom@v1"}}); err != nil {
		t.Fatalf("an entry equal to an undeclared key must still allow it: %v", err)
	}
	if err := transformTraits(build(), []string{"custom@v1"}, &constrainedPolicy{required: []string{"custom@v1"}}); err != nil {
		t.Fatalf("an entry equal to an undeclared key must still satisfy required: %v", err)
	}
}

func TestCanonicalCapabilityEntry(t *testing.T) {
	for entry, want := range map[string]string{
		"x.example@v1":       "x.example@v1.0.0",
		"x.example@v1.0":     "x.example@v1.0.0",
		"x.example@v1.0.0":   "x.example@v1.0.0",
		"x.example@v2.1":     "x.example@v2.1.0",
		"expose":             "expose",
		"x.example@v1beta1":  "x.example@v1beta1",
		"deployment.apps@v1": "deployment.apps@v1.0.0", // the grammar cannot tell a GA kind from a semver type
	} {
		if got := canonicalCapabilityEntry(entry); got != want {
			t.Errorf("canonicalCapabilityEntry(%q) = %q, want %q", entry, got, want)
		}
	}
}

// listPolicies returns one policy for each of the three lists, holding entry.
func listPolicies(entry string) map[string]*constrainedPolicy {
	return map[string]*constrainedPolicy{
		"forbid":  {forbidden: []string{entry}},
		"allow":   {allowed: []string{entry}},
		"require": {required: []string{entry}},
	}
}

// listTransformer registers a trait handler for each key of declared, declares it
// under its identity (identity-only for the keys of only), and registers the extra handlers.
func listTransformer(t *testing.T, only, normal map[string]string, extra ...string) *Transformer {
	t.Helper()
	handlers := append([]string(nil), extra...)
	ids := func(m map[string]string) map[string]TypeID {
		out := map[string]TypeID{}
		for key, id := range m {
			handlers = append(handlers, key)
			out[key] = mustID(t, id)
		}
		return out
	}
	onlyIDs, normalIDs := ids(only), ids(normal)
	tr := traitRuleTransformer(false, nil, handlers...)
	if len(onlyIDs) > 0 {
		if err := tr.DeclareIdentityOnlyTraitTypes(onlyIDs); err != nil {
			t.Fatal(err)
		}
	}
	if len(normalIDs) > 0 {
		if err := tr.DeclareTraitTypes(normalIDs); err != nil {
			t.Fatal(err)
		}
	}
	return tr
}

// wantIdentityOnlyRefusal wants a trait-capability refusal for entry that names each of the
// identities, in order, and none of the others.
func wantIdentityOnlyRefusal(t *testing.T, err error, entry string, names []string, absent ...string) {
	t.Helper()
	wantTraitCapabilityRefusal(t, err)
	var ce *CapabilityError
	if !errors.As(err, &ce) || ce.Capability != entry {
		t.Fatalf("want a CapabilityError for %q, got %v", entry, err)
	}
	msg, at := err.Error(), 0
	if !strings.Contains(msg, "identity-only") {
		t.Fatalf("the refusal should say the type is identity-only: %v", err)
	}
	for _, name := range names {
		i := strings.Index(msg[at:], name)
		if i < 0 {
			t.Fatalf("the refusal should name %s, in order: %v", name, err)
		}
		at += i + len(name)
	}
	for _, name := range absent {
		if strings.Contains(msg, name) {
			t.Fatalf("the refusal should not name %s: %v", name, err)
		}
	}
}

const identityOnlyKey = "x.example@v1.0.0"

// A list entry that is the short name of an identity-only Trait Kind matches nothing, so a forbid
// entry would forbid nothing: it is refused, naming the identity to write.
func TestCapability_ShortNameEntryOfIdentityOnlyTypeIsRefused(t *testing.T) {
	only := map[string]string{identityOnlyKey: identityOnlyKey}
	for _, entry := range []string{"x", "x@v1", "x.example"} {
		for list, policy := range listPolicies(entry) {
			t.Run(list+" "+entry, func(t *testing.T) {
				err := transformTraits(listTransformer(t, only, nil), nil, policy)
				wantIdentityOnlyRefusal(t, err, entry, []string{identityOnlyKey})
			})
		}
	}
}

// The full identity, in any spelling of the version, is not refused.
func TestCapability_FullIdentityEntryOfIdentityOnlyTypeIsNotRefused(t *testing.T) {
	only := map[string]string{identityOnlyKey: identityOnlyKey}
	for _, entry := range []string{"x.example@v1", "x.example@v1.0.0"} {
		for list, policy := range listPolicies(entry) {
			if list == "require" {
				continue // required with nothing carrying it is the ordinary refusal, not this one
			}
			t.Run(list+" "+entry, func(t *testing.T) {
				if err := transformTraits(listTransformer(t, only, nil), nil, policy); err != nil {
					t.Fatalf("a full identity must not be refused: %v", err)
				}
			})
		}
	}
	tr := listTransformer(t, only, nil)
	if err := transformTraits(tr, []string{"x.example@v1"}, &constrainedPolicy{required: []string{"x.example@v1"}}); err != nil {
		t.Fatalf("a required full identity carried by the application must pass: %v", err)
	}
}

// The refusal names every declared version, in version order.
func TestCapability_ShortNameEntryNamesEveryVersion(t *testing.T) {
	only := map[string]string{"x.example@v2.0.0": "x.example@v2.0.0", "x.example@v1.0.0": "x.example@v1.0.0"}
	err := transformTraits(listTransformer(t, only, nil), nil, &constrainedPolicy{forbidden: []string{"x"}})
	wantIdentityOnlyRefusal(t, err, "x", []string{"x.example@v1.0.0", "x.example@v2.0.0"})
}

// An identity-only type registered under a plain key is refused by that key, in every list: the
// key is not a spelling the author may write, so the entry would match nothing the engine keeps.
func TestCapability_RegisteredPlainKeyOfIdentityOnlyTypeIsRefused(t *testing.T) {
	only := map[string]string{"plain": identityOnlyKey}
	for list, policy := range listPolicies("plain") {
		t.Run(list, func(t *testing.T) {
			err := transformTraits(listTransformer(t, only, nil), nil, policy)
			wantIdentityOnlyRefusal(t, err, "plain", []string{identityOnlyKey})
		})
	}
}

// A type that is not identity-only is never refused, whatever else is declared.
func TestCapability_EntryOfOtherTypesIsNotRefused(t *testing.T) {
	only := map[string]string{identityOnlyKey: identityOnlyKey}
	normal := map[string]string{"y.example@v1.0.0": "y.example@v1.0.0"}
	for _, entry := range []string{"expose", "y", "y@v1", "y.example", "nope"} {
		t.Run(entry, func(t *testing.T) {
			tr := listTransformer(t, only, normal, "expose")
			if err := transformTraits(tr, nil, &constrainedPolicy{forbidden: []string{entry}, allowed: []string{entry}}); err != nil {
				t.Fatalf("entry %q names no identity-only type and must not be refused: %v", entry, err)
			}
		})
	}
}

// A short name that an identity-only type shares with another type is ambiguous. It is refused,
// naming only the identity-only candidates, with or without a version.
func TestCapability_AmbiguousShortNameWithIdentityOnlyCandidateIsRefused(t *testing.T) {
	only := map[string]string{identityOnlyKey: identityOnlyKey}
	normal := map[string]string{"x.other@v1.0.0": "x.other@v1.0.0"}
	for _, entry := range []string{"x", "x@v1"} {
		for list, policy := range listPolicies(entry) {
			t.Run(list+" "+entry, func(t *testing.T) {
				err := transformTraits(listTransformer(t, only, normal), nil, policy)
				wantIdentityOnlyRefusal(t, err, entry, []string{identityOnlyKey}, "x.other")
			})
		}
	}
}

// An entry whose version is not a version is no identity, ambiguous name or not: it stays an
// unmatched string, as for a name with one claimant.
func TestCapability_InvalidVersionOnAmbiguousShortNameIsNotRefused(t *testing.T) {
	only := map[string]string{identityOnlyKey: identityOnlyKey}
	normal := map[string]string{"x.other@v1.0.0": "x.other@v1.0.0"}
	for _, entry := range []string{"x@garbage", "x@", "x@v1.x"} {
		for list, policy := range listPolicies(entry) {
			if list == "require" {
				continue // an unmatched required entry is the ordinary refusal
			}
			t.Run(list+" "+entry, func(t *testing.T) {
				if err := transformTraits(listTransformer(t, only, normal), nil, policy); err != nil {
					t.Fatalf("an entry with an invalid version must stay unmatched, not refused: %v", err)
				}
			})
		}
	}
	// The same entry on a name with one claimant is not refused either (the resolver's own order).
	if err := transformTraits(listTransformer(t, only, nil), nil, &constrainedPolicy{forbidden: []string{"x@garbage"}}); err != nil {
		t.Fatalf("an entry with an invalid version on an unambiguous name must not be refused: %v", err)
	}
}

// An ambiguous short name with no identity-only candidate is refused too, in every list, naming
// each type that claims it: it would match nothing, so a forbid entry would forbid nothing
// (go-kure/launcher#1931). It was left unmatched before.
func TestCapability_AmbiguousShortNameWithoutIdentityOnlyCandidateIsRefused(t *testing.T) {
	normal := map[string]string{"x.one@v1.0.0": "x.one@v1.0.0", "x.other@v1.0.0": "x.other@v1.0.0"}
	for list, policy := range listPolicies("x") {
		t.Run(list, func(t *testing.T) {
			err := transformTraits(listTransformer(t, nil, normal), nil, policy)
			wantTraitCapabilityRefusal(t, err)
			for _, name := range []string{"ambiguous", "x.one", "x.other"} {
				if !strings.Contains(err.Error(), name) {
					t.Fatalf("the refusal should contain %q: %v", name, err)
				}
			}
		})
	}
}

// With no type declared, or no list, the check runs nothing.
func TestCapability_NoDeclaredTypesOrNoListsRefusesNothing(t *testing.T) {
	if err := transformTraits(traitRuleTransformer(false, nil, "expose"), nil, &constrainedPolicy{forbidden: []string{"x.example"}}); err != nil {
		t.Fatalf("with no declared type nothing is refused: %v", err)
	}
	only := map[string]string{identityOnlyKey: identityOnlyKey}
	if err := transformTraits(listTransformer(t, only, nil), nil, &constrainedPolicy{}); err != nil {
		t.Fatalf("with no list nothing is refused: %v", err)
	}
}
