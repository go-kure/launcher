package oam

import (
	"strings"
	"testing"

	"github.com/go-kure/kure/pkg/stack"
)

// authoredApp builds a one-component Application around the supplied properties and
// traits, so each case below reads as the document an author would have written.
func authoredApp(compType string, props map[string]any, traits ...Trait) *Application {
	return &Application{
		Spec: ApplicationSpec{
			Components: []Component{
				{Name: "web", Type: compType, Properties: props, Traits: traits},
			},
		},
	}
}

// TestValidateAuthoredProperties is the table for go-kure/launcher#408: an authored
// property no handler declares must be a build error rather than a silent drop.
// Cases are grouped by the decision each one pins, because several of them look like
// holes until the reason is stated.
func TestValidateAuthoredProperties(t *testing.T) {
	tests := []struct {
		name    string
		app     *Application
		wantErr string // "" means accept
	}{
		// The check itself.
		{
			name: "undeclared component property is rejected",
			app:  authoredApp("webservice", map[string]any{"image": "nginx", "replicaz": 3}),
			// The allowed list is part of the contract: a typo's fix is in the message.
			wantErr: `component "web" (type "webservice"): properties: unsupported field "replicaz" (allowed: image)`,
		},
		{
			name:    "declared component property of the wrong type is rejected",
			app:     authoredApp("webservice", map[string]any{"image": 8080}),
			wantErr: `properties.image: expected string, got int`,
		},
		{
			name: "undeclared trait property is rejected, and the path names the component",
			app: authoredApp("webservice", map[string]any{"image": "nginx"},
				Trait{Type: "pvc", Properties: map[string]any{"size": "1Gi", "storageclass": "fast"}}),
			wantErr: `component "web": trait "pvc": properties: unsupported field "storageclass"`,
		},
		{
			name: "undeclared key nested inside a declared object is rejected",
			app: authoredApp("rich", map[string]any{
				"resources": map[string]any{"cpu": "100m", "memmory": "1Gi"},
			}),
			wantErr: `unsupported field "memmory"`,
		},
		{
			// This function calls validatePropertyValue directly, for every
			// authored key, with no strip of its own first (unlike
			// validateObjectProperties, whose own callers never see a null
			// property value). validatePropertyValue's own top-level null check
			// is what makes this pass rather than fail with "expected integer,
			// got <nil>" — regression test for that early return.
			name: "authored optional scalar explicit null is accepted, not a type error",
			app: authoredApp("rich", map[string]any{
				"replicas": nil,
			}),
		},

		// Required: enforced at the top level and nested.
		{
			name:    "omitted top-level Required is rejected on a component",
			app:     authoredApp("webservice", map[string]any{}),
			wantErr: `"image" is required`,
		},
		{
			name: "omitted top-level Required is rejected on a trait no binding matches",
			app: authoredApp("webservice", map[string]any{"image": "nginx"},
				Trait{Type: "pvc", Properties: map[string]any{"accessModes": []any{"ReadWriteOnce"}}}),
			wantErr: `trait "pvc": properties: "size" is required`,
		},
		{
			name: "omitted Required inside a declared object IS rejected",
			app: authoredApp("rich", map[string]any{
				"resources": map[string]any{"memory": "1Gi"},
			}),
			wantErr: `"cpu" is required`,
		},

		// Positions with no schema to check against. Each is a deliberate pass-over,
		// not an unchecked hole — an unknown type is rejected elsewhere (validate()'s
		// type allowlists, and validateSettled after the lowering fixpoint).
		{
			name: "a handler declaring no schema accepts anything",
			app:  authoredApp("plain", map[string]any{"anything": "at all"}),
		},
		{
			name: "a component type no handler and no rule claims is passed over",
			app:  authoredApp("no-such-type", map[string]any{"anything": "at all"}),
		},
		{
			name: "a trait type no handler and no rule claims is passed over",
			app: authoredApp("webservice", map[string]any{"image": "nginx"},
				Trait{Type: "custom-capability-trait", Properties: map[string]any{"whatever": true}}),
		},

		// Ordering: components in document order, each component's own properties
		// before its traits, so a document with several problems always reports the
		// same one.
		{
			name: "a component's own property is reported before its trait's",
			app: authoredApp("webservice", map[string]any{"image": "nginx", "badcomp": 1},
				Trait{Type: "pvc", Properties: map[string]any{"badtrait": 1}}),
			wantErr: `unsupported field "badcomp"`,
		},
		{
			name: "nil application is accepted",
			app:  nil,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := newSchemaTransformer().ValidateAuthoredProperties(tc.app)
			switch {
			case tc.wantErr == "" && err != nil:
				t.Fatalf("expected no error, got %v", err)
			case tc.wantErr != "" && err == nil:
				t.Fatalf("expected error containing %q, got nil", tc.wantErr)
			case tc.wantErr != "" && !strings.Contains(err.Error(), tc.wantErr):
				t.Errorf("error = %v, want it to contain %q", err, tc.wantErr)
			}
		})
	}
}

// TestValidateAuthoredProperties_ConsultsLoweringRuleSchemas pins the fallback that
// makes the check reach kinds a lowering rule claims: when no terminal handler claims an
// authored Kind, the ComponentLoweringRule / TraitLoweringRule that will consume it
// supplies the schema. Without this the whole D5 lowerable surface would be exempt —
// exactly the kinds whose properties are most likely to be mistyped, since they are
// the newest.
func TestValidateAuthoredProperties_ConsultsLoweringRuleSchemas(t *testing.T) {
	tr := newSchemaTransformer()
	tr.RegisterComponentLowering(schemaComponentLoweringRule{typ: "widget"})
	tr.RegisterTraitLowering(schemaTraitLoweringRule{typ: "route"})

	_, err := tr.ValidateAuthoredProperties(authoredApp("widget", map[string]any{"replicaz": 1}))
	if err == nil || !strings.Contains(err.Error(), `unsupported field "replicaz"`) {
		t.Errorf("component lowering rule schema not consulted: err = %v", err)
	}

	_, err = tr.ValidateAuthoredProperties(authoredApp("webservice", map[string]any{"image": "nginx"},
		Trait{Type: "route", Properties: map[string]any{"hostnamez": []any{"a"}}}))
	if err == nil || !strings.Contains(err.Error(), `unsupported field "hostnamez"`) {
		t.Errorf("trait lowering rule schema not consulted: err = %v", err)
	}
}

// TestValidateAuthoredProperties_Policies pins the policy position: an authored
// policy is checked against the schema its registered PolicyHandler (or the
// PolicyLoweringRule claiming its type) declares, so a misspelt or wrongly typed key
// is a build error instead of a setting the handler never reads. newSchemaTransformer
// registers schemaPolicy for "dependency"; the other types are registered per case.
func TestValidateAuthoredProperties_Policies(t *testing.T) {
	policyApp := func(pols ...ApplicationPolicy) *Application {
		return &Application{Spec: ApplicationSpec{Policies: pols}}
	}
	tests := []struct {
		name    string
		app     *Application
		wantErr string // "" means accept
	}{
		{
			name: "undeclared policy property is rejected, with the allowed list",
			app: policyApp(ApplicationPolicy{Name: "order", Type: "dependency",
				Properties: map[string]any{"components": []any{"api"}, "componentz": []any{"web"}}}),
			wantErr: `policy "order" (type "dependency"): properties: unsupported field "componentz" (allowed: components)`,
		},
		{
			name: "declared policy property of the wrong type is rejected",
			app: policyApp(ApplicationPolicy{Name: "order", Type: "dependency",
				Properties: map[string]any{"components": "api"}}),
			wantErr: `policy "order" (type "dependency"): properties.components: expected array, got string`,
		},
		{
			name: "a policy matching its schema is accepted",
			app: policyApp(ApplicationPolicy{Name: "order", Type: "dependency",
				Properties: map[string]any{"components": []any{"api", "web"}}}),
		},
		{
			// Same top-level rule as components, as written.
			name:    "omitted top-level Required is rejected on a policy",
			app:     policyApp(ApplicationPolicy{Name: "order", Type: "dependency", Properties: map[string]any{}}),
			wantErr: `policy "order" (type "dependency"): properties: "components" is required`,
		},
		{
			name: "a policy handler declaring no schema accepts anything",
			app: policyApp(ApplicationPolicy{Name: "p", Type: "schemaless",
				Properties: map[string]any{"anything": "at all"}}),
		},
		{
			// The transform rejects it ("no handler for Policy Kind"); there is no
			// schema to check here.
			name: "a policy type nothing is registered for is passed over",
			app: policyApp(ApplicationPolicy{Name: "p", Type: "no-such-policy",
				Properties: map[string]any{"anything": "at all"}}),
		},
		{
			name: "a PolicyLoweringRule's schema is consulted when no handler claims the type",
			app: policyApp(ApplicationPolicy{Name: "p", Type: "higher-dependency",
				Properties: map[string]any{"ownr": "team-a"}}),
			wantErr: `policy "p" (type "higher-dependency"): properties: unsupported field "ownr" (allowed: owner)`,
		},
		{
			name: "policies are checked in document order",
			app: policyApp(
				ApplicationPolicy{Name: "first", Type: "dependency", Properties: map[string]any{"bad1": true}},
				ApplicationPolicy{Name: "second", Type: "dependency", Properties: map[string]any{"bad2": true}},
			),
			wantErr: `policy "first"`,
		},
		{
			name: "a component's error is reported before a policy's",
			app: &Application{Spec: ApplicationSpec{
				Components: []Component{{Name: "web", Type: "webservice", Properties: map[string]any{"badcomp": 1}}},
				Policies:   []ApplicationPolicy{{Name: "order", Type: "dependency", Properties: map[string]any{"badpol": 1}}},
			}},
			wantErr: `unsupported field "badcomp"`,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			tr := newSchemaTransformer()
			tr.RegisterPolicy("schemaless", &stubPolicyHandler{typ: "schemaless"})
			tr.RegisterPolicyLowering(requiredSchemaPolicyLoweringRule{typ: "higher-dependency"})
			_, err := tr.ValidateAuthoredProperties(tc.app)
			switch {
			case tc.wantErr == "" && err != nil:
				t.Fatalf("expected no error, got %v", err)
			case tc.wantErr != "" && err == nil:
				t.Fatalf("expected error containing %q, got nil", tc.wantErr)
			case tc.wantErr != "" && !strings.Contains(err.Error(), tc.wantErr):
				t.Errorf("error = %v, want it to contain %q", err, tc.wantErr)
			}
		})
	}
}

// TestValidateAuthoredProperties_WritesNormalizedValuesBack is the reason the loop
// assigns props[key] rather than discarding validatePropertyValue's return: the
// handler downstream must see the shape validation actually checked. A rule or a
// decoder can hand over a typed slice, and asArrayValue normalizes it to []any —
// dropping that would leave the handler reading the un-normalized original. The
// write-back lands in the copy the validator returns; the caller's document keeps
// the typed slice (go-kure/launcher#1282).
func TestValidateAuthoredProperties_WritesNormalizedValuesBack(t *testing.T) {
	props := map[string]any{
		"env": []map[string]any{{"name": "LOG_LEVEL", "value": "info"}},
	}

	validated, err := newSchemaTransformer().ValidateAuthoredProperties(authoredApp("rich", props))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	got := validated.Spec.Components[0].Properties["env"]
	if _, ok := got.([]any); !ok {
		t.Errorf("env = %T, want []any — the normalized value was not written back", got)
	}
	if _, ok := props["env"].([]map[string]any); !ok {
		t.Errorf("the caller's env = %T, want the typed slice it passed in", props["env"])
	}
}

// booleanSchemaTrait declares one boolean property and reads none.
type booleanSchemaTrait struct{}

func (booleanSchemaTrait) CanHandle(t string) bool                               { return t == "scaler" }
func (booleanSchemaTrait) Apply(*Trait, *stack.Application, *stack.Bundle) error { return nil }
func (booleanSchemaTrait) PropertySchema() map[string]PropertySchema {
	return map[string]PropertySchema{"enablePDB": {Type: PropertyTypeBoolean, Description: "Generate a PodDisruptionBudget."}}
}

// Transform does not check the type of a trait property; the check of the
// authored document is what refuses it. A caller that drives Transform directly
// has to make that call itself.
func TestValidateAuthoredProperties_TraitShapeIsNotCheckedByTransform(t *testing.T) {
	tr := NewTransformer(
		map[string]ComponentHandler{"webservice": &pipelineComponentHandler{typ: "webservice"}},
		map[string]TraitHandler{"scaler": booleanSchemaTrait{}},
	)
	app := authoredApp("webservice", map[string]any{"image": "nginx"},
		Trait{Type: "scaler", Properties: map[string]any{"enablePDB": "true"}})
	app.APIVersion, app.Kind, app.Metadata.Name = SupportedAPIVersion, "Application", "shop"

	if _, err := tr.Transform(app, TransformContext{Namespace: "default"}); err != nil {
		t.Fatalf("Transform now checks the type of a trait property; update the validation docs: %v", err)
	}
	_, err := tr.ValidateAuthoredProperties(app)
	if err == nil || !strings.Contains(err.Error(), `trait "scaler": properties.enablePDB`) {
		t.Fatalf("err = %v, want the string enablePDB refused", err)
	}
}

// The engine reads no property off a trait of its own, so `scope` is a key like
// any other: a trait whose handler or rule declares a schema without it refuses it
// (go-kure/launcher#2074).
func TestValidateAuthoredProperties_ScopeOnATraitIsAnUnknownProperty(t *testing.T) {
	tr := newSchemaTransformer()
	tr.RegisterTraitLowering(schemaTraitLoweringRule{typ: "route"})

	for name, trait := range map[string]Trait{
		"handler": {Type: "pvc", Properties: map[string]any{"size": "1Gi", "scope": "fast"}},
		"rule":    {Type: "route", Properties: map[string]any{"hostnames": []any{"a"}, "scope": "public"}},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := tr.ValidateAuthoredProperties(authoredApp("webservice", map[string]any{"image": "nginx"}, trait))
			if err == nil || !strings.Contains(err.Error(), `unsupported field "scope"`) {
				t.Errorf("err = %v, want `scope` refused as an unsupported field", err)
			}
		})
	}
}
