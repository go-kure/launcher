package oam

import (
	"reflect"
	"slices"
	"testing"

	"github.com/go-kure/kure/pkg/stack"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

// schemaComponent is a stub ComponentHandler that declares a property schema.
type schemaComponent struct{ typ string }

func (h schemaComponent) CanHandle(t string) bool { return t == h.typ }
func (h schemaComponent) ToApplicationConfig(*Component, string) (stack.ApplicationConfig, error) {
	return nil, nil
}
func (h schemaComponent) PropertySchema() map[string]PropertySchema {
	return map[string]PropertySchema{"image": {Type: PropertyTypeString, Required: true}}
}

// plainComponent is a stub ComponentHandler with no schema.
type plainComponent struct{ typ string }

func (h plainComponent) CanHandle(t string) bool { return t == h.typ }
func (h plainComponent) ToApplicationConfig(*Component, string) (stack.ApplicationConfig, error) {
	return nil, nil
}

// schemaTrait is a stub TraitHandler that declares a property schema.
type schemaTrait struct{ typ string }

func (h schemaTrait) CanHandle(t string) bool                               { return t == h.typ }
func (h schemaTrait) Apply(*Trait, *stack.Application, *stack.Bundle) error { return nil }
func (h schemaTrait) PropertySchema() map[string]PropertySchema {
	return map[string]PropertySchema{
		"size":        {Type: PropertyTypeString, Required: true},
		"accessModes": {Type: PropertyTypeArray, Items: &PropertySchema{Type: PropertyTypeString}},
	}
}

func TestHandlerSchemas(t *testing.T) {
	tr := NewTransformer(
		map[string]ComponentHandler{
			"webservice": schemaComponent{typ: "webservice"},
			"plain":      plainComponent{typ: "plain"},
		},
		map[string]TraitHandler{
			"pvc": schemaTrait{typ: "pvc"},
		},
	)

	set := tr.HandlerSchemas()

	// Providers are included, split by kind; non-providers are omitted.
	if _, ok := set.Components["webservice"]; !ok {
		t.Errorf("expected component 'webservice' schema, got %v", set.Components)
	}
	if _, ok := set.Components["plain"]; ok {
		t.Error("plain component has no schema and must be omitted")
	}
	if _, ok := set.Traits["pvc"]; !ok {
		t.Errorf("expected trait 'pvc' schema, got %v", set.Traits)
	}

	// Component and trait maps are distinct (no cross-registry collision).
	if _, ok := set.Traits["webservice"]; ok {
		t.Error("component schema leaked into Traits map")
	}

	// Schema content round-trips.
	if got := set.Components["webservice"]["image"]; got.Type != PropertyTypeString || !got.Required {
		t.Errorf("webservice.image schema = %+v", got)
	}
	if got := set.Traits["pvc"]["accessModes"]; got.Type != PropertyTypeArray || got.Items == nil || got.Items.Type != PropertyTypeString {
		t.Errorf("pvc.accessModes schema = %+v", got)
	}
}

// schemaLoweringRule is a stub TraitLoweringRule (D5, trait position) that also
// declares a property schema, modeling ExposeRule: a Trait Kind reachable only
// through RegisterTraitLowering, never RegisterTrait/RegisterBuiltinTrait.
type schemaLoweringRule struct{ typ string }

func (r schemaLoweringRule) TraitType() string { return r.typ }
func (r schemaLoweringRule) LowerTrait(*Trait, LoweringContext) (LoweringResult, error) {
	return LoweringResult{}, nil
}
func (r schemaLoweringRule) PropertySchema() map[string]PropertySchema {
	return map[string]PropertySchema{
		"controllerType": {Type: PropertyTypeString, Description: "dispatch target"},
	}
}

// TestHandlerSchemas_IncludesTraitLoweringRules is the regression guard for the C6
// review Important #2 finding: HandlerSchemas() originally iterated only
// t.traitHandlers, so a trait claimed exclusively by a TraitLoweringRule (like
// ExposeRule claims "expose") silently disappeared from the published schema set
// the moment it stopped being a dispatchable TraitHandler. A rule-claimed trait must
// appear in set.Traits exactly like a handler-claimed one does.
func TestHandlerSchemas_IncludesTraitLoweringRules(t *testing.T) {
	tr := NewTransformer(nil, nil)
	tr.RegisterTraitLowering(schemaLoweringRule{typ: "expose"})

	set := tr.HandlerSchemas()

	schema, ok := set.Traits["expose"]
	if !ok {
		t.Fatalf("expected trait-lowering-rule 'expose' schema in set.Traits, got %v", set.Traits)
	}
	if got := schema["controllerType"]; got.Type != PropertyTypeString || got.Description == "" {
		t.Errorf("expose.controllerType schema = %+v", got)
	}
}

// schemaComponentLoweringRule is a stub ComponentLoweringRule (D5, component position)
// that also declares a property schema — the component-position counterpart of
// schemaLoweringRule above.
type schemaComponentLoweringRule struct{ typ string }

func (r schemaComponentLoweringRule) ComponentType() string { return r.typ }
func (r schemaComponentLoweringRule) LowerComponent(*Component, LoweringContext) (LoweringResult, error) {
	return LoweringResult{}, nil
}
func (r schemaComponentLoweringRule) PropertySchema() map[string]PropertySchema {
	return map[string]PropertySchema{
		"replicas": {Type: PropertyTypeInteger, Description: "replica count"},
	}
}

// TestHandlerSchemas_IncludesComponentLoweringRules is the component-position mirror
// of TestHandlerSchemas_IncludesTraitLoweringRules above, for a second-round Codex
// review finding: HandlerSchemas() folded t.traitLoweringRules implementing
// PropertySchemaProvider into set.Traits but had no matching loop for
// t.componentLoweringRules into set.Components — the identical C6-class bug, just
// unaddressed on the component side. A downstream validator could not check a
// Composite Component's user-facing properties before its lowering rule ran.
func TestHandlerSchemas_IncludesComponentLoweringRules(t *testing.T) {
	tr := NewTransformer(nil, nil)
	tr.RegisterComponentLowering(schemaComponentLoweringRule{typ: "widget"})

	set := tr.HandlerSchemas()

	schema, ok := set.Components["widget"]
	if !ok {
		t.Fatalf("expected component-lowering-rule 'widget' schema in set.Components, got %v", set.Components)
	}
	if got := schema["replicas"]; got.Type != PropertyTypeInteger || got.Description == "" {
		t.Errorf("widget.replicas schema = %+v", got)
	}
}

// plainPolicy is a stub PolicyHandler with no schema; schemaPolicy
// (property_validate_test.go) is the schema-carrying one.
type plainPolicy struct{ typ string }

func (h plainPolicy) CanHandle(t string) bool                                 { return t == h.typ }
func (h plainPolicy) Apply(*ApplicationPolicy, []string, *PolicyResult) error { return nil }

// schemaPolicyLoweringRule is a stub PolicyLoweringRule that declares a property
// schema — the policy-position counterpart of schemaLoweringRule above.
type schemaPolicyLoweringRule struct{ typ string }

func (r schemaPolicyLoweringRule) PolicyType() string { return r.typ }
func (r schemaPolicyLoweringRule) LowerPolicy(*ApplicationPolicy, LoweringContext) (LoweringResult, error) {
	return LoweringResult{}, nil
}
func (r schemaPolicyLoweringRule) PropertySchema() map[string]PropertySchema {
	return map[string]PropertySchema{
		"targets": {Type: PropertyTypeArray, Items: &PropertySchema{Type: PropertyTypeString}, Description: "target components"},
	}
}

// TestHandlerSchemas_IncludesPolicies: a policy claimed by a PolicyHandler or by a
// PolicyLoweringRule publishes its schema in set.Policies, and nowhere else, exactly
// as ValidateAuthoredProperties looks it up (handler first, then rule). Without it a
// caller that registers the built-in policy handlers could not discover their
// property surface through the transformer.
func TestHandlerSchemas_IncludesPolicies(t *testing.T) {
	tr := NewTransformer(nil, nil)
	tr.RegisterPolicy("reconciliation", schemaPolicy{typ: "reconciliation"})
	tr.RegisterPolicy("plain", plainPolicy{typ: "plain"})
	tr.RegisterPolicyLowering(schemaPolicyLoweringRule{typ: "spread"})

	set := tr.HandlerSchemas()

	if got := set.Policies["reconciliation"]["components"]; got.Type != PropertyTypeArray || !got.Required {
		t.Errorf("reconciliation.components schema = %+v, policies = %v", got, set.Policies)
	}
	if got := set.Policies["spread"]["targets"]; got.Type != PropertyTypeArray || got.Items == nil || got.Items.Type != PropertyTypeString {
		t.Errorf("spread.targets schema = %+v, policies = %v", got, set.Policies)
	}
	if _, ok := set.Policies["plain"]; ok {
		t.Error("plain policy has no schema and must be omitted")
	}
	for _, name := range []string{"reconciliation", "spread"} {
		if _, ok := set.Components[name]; ok {
			t.Errorf("policy schema %q leaked into Components", name)
		}
		if _, ok := set.Traits[name]; ok {
			t.Errorf("policy schema %q leaked into Traits", name)
		}
	}
}

// objectLoweringRule is schemaComponentLoweringRule declaring an object as well.
type objectLoweringRule struct{ schemaComponentLoweringRule }

func (objectLoweringRule) ComponentObject() (schema.GroupKind, ObjectScope) {
	return widgetKind, ObjectScopeNamespaced
}

// TestComponentSchema: one component type's schema by its registered name. A handler
// that declares an object takes the object properties and a lowering rule that declares
// one does not, as in HandlerSchemas. A handler and a lowering rule with no schema and
// an unknown name answer false.
func TestComponentSchema(t *testing.T) {
	tr := NewTransformer(map[string]ComponentHandler{
		"object": kindStub("object", widgetKind, ObjectScopeNamespaced),
		"plain":  plainComponent{typ: "plain"},
	}, nil)
	tr.RegisterComponentLowering(objectLoweringRule{schemaComponentLoweringRule{typ: "widget"}})
	tr.RegisterComponentLowering(contractComponentLoweringRule{typ: "bare"})

	for name, want := range map[string]map[string]PropertySchema{
		"object": {
			"size":                    {Type: PropertyTypeString},
			ObjectNameProperty:        objectNameSchema,
			ObjectLabelsProperty:      objectLabelsSchema,
			ObjectAnnotationsProperty: objectAnnotationsSchema,
		},
		"widget": {"replicas": {Type: PropertyTypeInteger, Description: "replica count"}},
	} {
		got, ok := tr.ComponentSchema(name)
		if !ok || !reflect.DeepEqual(got, want) {
			t.Errorf("ComponentSchema(%q) = %+v, %v; want %+v, true", name, got, ok, want)
		}
	}
	for _, name := range []string{"plain", "bare", "unknown"} {
		if got, ok := tr.ComponentSchema(name); ok || got != nil {
			t.Errorf("ComponentSchema(%q) = %v, %v; want nil, false", name, got, ok)
		}
	}
}

// TestHandlerSchemas_MapsNonNil: every map is non-nil on an empty transformer, as
// HandlerSchemas documents, so a caller can range or index without a nil check.
func TestHandlerSchemas_MapsNonNil(t *testing.T) {
	set := NewTransformer(nil, nil).HandlerSchemas()
	if set.Components == nil || set.Traits == nil || set.Policies == nil {
		t.Errorf("HandlerSchemas() on an empty transformer = %+v, want every map non-nil", set)
	}
}

// --- ContractDescriber / HandlerContracts (R9): mirrors the PropertySchemaProvider /
// HandlerSchemas tests above, including their two lowering-rule-registry regression
// guards — HandlerContracts must cover the same four component/trait registries
// HandlerSchemas does (transform.go), for the identical reason.

// contractComponent is a stub ComponentHandler that declares contract metadata.
type contractComponent struct{ typ string }

func (h contractComponent) CanHandle(t string) bool { return t == h.typ }
func (h contractComponent) ToApplicationConfig(*Component, string) (stack.ApplicationConfig, error) {
	return nil, nil
}
func (h contractComponent) ContractMetadata() ContractMetadata {
	return ContractMetadata{Family: "webservice", Version: "v1"}
}

// contractTrait is a stub TraitHandler that declares contract metadata.
type contractTrait struct{ typ string }

func (h contractTrait) CanHandle(t string) bool                               { return t == h.typ }
func (h contractTrait) Apply(*Trait, *stack.Application, *stack.Bundle) error { return nil }
func (h contractTrait) ContractMetadata() ContractMetadata {
	return ContractMetadata{Family: "pvc", Version: "v2"}
}

func TestHandlerContracts(t *testing.T) {
	tr := NewTransformer(
		map[string]ComponentHandler{
			"webservice": contractComponent{typ: "webservice"},
			"plain":      plainComponent{typ: "plain"}, // no ContractMetadata method
		},
		map[string]TraitHandler{
			"pvc": contractTrait{typ: "pvc"},
		},
	)

	set := tr.HandlerContracts()

	// Providers are included, split by kind; non-providers are omitted.
	got, ok := set.Components["webservice"]
	if !ok {
		t.Fatalf("expected component 'webservice' contract metadata, got %v", set.Components)
	}
	if got.Family != "webservice" || got.Version != "v1" {
		t.Errorf("webservice contract metadata = %+v", got)
	}
	if _, ok := set.Components["plain"]; ok {
		t.Error("plain component has no ContractMetadata method and must be omitted")
	}

	traitGot, ok := set.Traits["pvc"]
	if !ok {
		t.Fatalf("expected trait 'pvc' contract metadata, got %v", set.Traits)
	}
	if traitGot.Family != "pvc" || traitGot.Version != "v2" {
		t.Errorf("pvc contract metadata = %+v", traitGot)
	}

	// Component and trait maps are distinct (no cross-registry collision).
	if _, ok := set.Traits["webservice"]; ok {
		t.Error("component contract metadata leaked into Traits map")
	}
}

// readinessComponent is a stub ComponentHandler that declares two readiness
// entries, one signalled by a condition and one by a field.
type readinessComponent struct{ typ string }

func (h readinessComponent) CanHandle(t string) bool { return t == h.typ }
func (h readinessComponent) ToApplicationConfig(*Component, string) (stack.ApplicationConfig, error) {
	return nil, nil
}
func (h readinessComponent) ContractMetadata() ContractMetadata {
	return ContractMetadata{Family: "db", Version: "v1", Readiness: slices.Clone(contractReadinessWant)}
}

// contractReadinessWant is what readinessComponent and
// readinessComponentLoweringRule declare.
var contractReadinessWant = []ContractReadiness{
	{Group: "example.test", Kind: "Cluster", NamePattern: "the component name", Condition: "Ready", Generic: GenericJudges},
	{Group: "example.test", Kind: "Pooler", NamePattern: "<component>-pooler", Field: "status.phase", Value: "Healthy", Generic: GenericCannotJudge},
}

// undeclaredReadinessComponent describes its contract and leaves Readiness nil.
type undeclaredReadinessComponent struct{ typ string }

func (h undeclaredReadinessComponent) CanHandle(t string) bool { return t == h.typ }
func (h undeclaredReadinessComponent) ToApplicationConfig(*Component, string) (stack.ApplicationConfig, error) {
	return nil, nil
}
func (h undeclaredReadinessComponent) ContractMetadata() ContractMetadata {
	return ContractMetadata{Family: "plain", Version: "v1"}
}

// TestHandlerContracts_Readiness: HandlerContracts publishes a declared Readiness
// unchanged and a nil one as nil (go-kure/launcher#1134). Map membership is
// asserted first: a non-describer is omitted, and indexing its absent entry would
// also read nil.
func TestHandlerContracts_Readiness(t *testing.T) {
	tr := NewTransformer(
		map[string]ComponentHandler{
			"db":    readinessComponent{typ: "db"},
			"plain": undeclaredReadinessComponent{typ: "plain"},
		},
		nil,
	)

	set := tr.HandlerContracts()

	declared, ok := set.Components["db"]
	if !ok {
		t.Fatalf("expected component 'db' contract metadata, got %v", set.Components)
	}
	if !slices.Equal(declared.Readiness, contractReadinessWant) {
		t.Errorf("db Readiness = %+v, want %+v", declared.Readiness, contractReadinessWant)
	}

	undeclared, ok := set.Components["plain"]
	if !ok {
		t.Fatalf("expected component 'plain' contract metadata, got %v", set.Components)
	}
	if undeclared.Readiness != nil {
		t.Errorf("plain Readiness = %+v, want nil (undeclared)", undeclared.Readiness)
	}
}

// readinessComponentLoweringRule declares the same readiness through a component
// lowering rule, the other source of contracts.
type readinessComponentLoweringRule struct{ typ string }

func (r readinessComponentLoweringRule) ComponentType() string { return r.typ }
func (r readinessComponentLoweringRule) LowerComponent(*Component, LoweringContext) (LoweringResult, error) {
	return LoweringResult{}, nil
}
func (r readinessComponentLoweringRule) ContractMetadata() ContractMetadata {
	return ContractMetadata{Family: "dbrule", Version: "v1", Readiness: slices.Clone(contractReadinessWant)}
}

// TestHandlerContracts_ReadinessOnLoweringRule: a lowering rule's Readiness reaches
// HandlerContracts like a handler's.
func TestHandlerContracts_ReadinessOnLoweringRule(t *testing.T) {
	tr := NewTransformer(nil, nil)
	tr.RegisterComponentLowering(readinessComponentLoweringRule{typ: "dbrule"})

	got, ok := tr.HandlerContracts().Components["dbrule"]
	if !ok {
		t.Fatalf("expected lowering rule 'dbrule' contract metadata in set.Components")
	}
	if !slices.Equal(got.Readiness, contractReadinessWant) {
		t.Errorf("dbrule Readiness = %+v, want %+v", got.Readiness, contractReadinessWant)
	}
}

// contractTraitLoweringRule mirrors schemaLoweringRule above (D5, trait position),
// modeling a versioned, deprecated ExposeRule-like rule.
type contractTraitLoweringRule struct{ typ string }

func (r contractTraitLoweringRule) TraitType() string { return r.typ }
func (r contractTraitLoweringRule) LowerTrait(*Trait, LoweringContext) (LoweringResult, error) {
	return LoweringResult{}, nil
}
func (r contractTraitLoweringRule) ContractMetadata() ContractMetadata {
	return ContractMetadata{
		Family:             "expose",
		Version:            "v1",
		Deprecated:         true,
		DeprecationMessage: "use httproute directly",
	}
}

// TestHandlerContracts_IncludesTraitLoweringRules is the ContractDescriber/
// HandlerContracts mirror of TestHandlerSchemas_IncludesTraitLoweringRules: a Trait
// Kind claimed exclusively by a TraitLoweringRule (like ExposeRule claims "expose")
// must still appear in set.Traits, not just a dispatchable TraitHandler.
func TestHandlerContracts_IncludesTraitLoweringRules(t *testing.T) {
	tr := NewTransformer(nil, nil)
	tr.RegisterTraitLowering(contractTraitLoweringRule{typ: "expose"})

	set := tr.HandlerContracts()

	got, ok := set.Traits["expose"]
	if !ok {
		t.Fatalf("expected trait-lowering-rule 'expose' contract metadata in set.Traits, got %v", set.Traits)
	}
	if !got.Deprecated || got.DeprecationMessage == "" {
		t.Errorf("expose contract metadata = %+v, want Deprecated=true with a non-empty message", got)
	}
}

// contractComponentLoweringRule is the component-position mirror of
// contractTraitLoweringRule above.
type contractComponentLoweringRule struct{ typ string }

func (r contractComponentLoweringRule) ComponentType() string { return r.typ }
func (r contractComponentLoweringRule) LowerComponent(*Component, LoweringContext) (LoweringResult, error) {
	return LoweringResult{}, nil
}
func (r contractComponentLoweringRule) ContractMetadata() ContractMetadata {
	return ContractMetadata{Family: "widget", Version: "v1"}
}

// TestHandlerContracts_IncludesComponentLoweringRules is the component-position
// mirror of TestHandlerSchemas_IncludesComponentLoweringRules above: a Component Kind
// claimed exclusively by a ComponentLoweringRule must still appear in set.Components.
func TestHandlerContracts_IncludesComponentLoweringRules(t *testing.T) {
	tr := NewTransformer(nil, nil)
	tr.RegisterComponentLowering(contractComponentLoweringRule{typ: "widget"})

	set := tr.HandlerContracts()

	got, ok := set.Components["widget"]
	if !ok {
		t.Fatalf("expected component-lowering-rule 'widget' contract metadata in set.Components, got %v", set.Components)
	}
	if got.Family != "widget" || got.Version != "v1" {
		t.Errorf("widget contract metadata = %+v", got)
	}
}
