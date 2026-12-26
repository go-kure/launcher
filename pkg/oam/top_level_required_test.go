package oam

import (
	"strings"
	"testing"
)

// Top-level Required is checked by authored validation (go-kure/launcher#1463), on
// what is written for a component, a policy and a trait, and by Transform for a trait.
// A null counts as absent, as it does on the emitted path.

func TestValidateAuthoredProperties_TopLevelRequired(t *testing.T) {
	policyApp := func(props map[string]any) *Application {
		return &Application{Spec: ApplicationSpec{Policies: []ApplicationPolicy{
			{Name: "order", Type: "dependency", Properties: props},
		}}}
	}
	tests := []struct {
		name    string
		app     *Application
		trait   bool   // run on issuerTransformer, which registers the issuer trait
		wantErr string // "" means accept
	}{
		{
			name:    "component: absent key is refused",
			app:     authoredApp("webservice", map[string]any{}),
			wantErr: `component "web" (type "webservice"): properties: "image" is required`,
		},
		{
			name:    "component: nil property map is refused",
			app:     authoredApp("webservice", nil),
			wantErr: `component "web" (type "webservice"): properties: "image" is required`,
		},
		{
			name:    "component: explicit null counts as absent",
			app:     authoredApp("webservice", map[string]any{"image": nil}),
			wantErr: `component "web" (type "webservice"): properties: "image" is required`,
		},
		{
			// A zero value is present. Only absence and null are refused.
			name: "component: an empty string is present",
			app:  authoredApp("webservice", map[string]any{"image": ""}),
		},
		{
			name: "component: a multiline string is present",
			app:  authoredApp("webservice", map[string]any{"image": "a\nb"}),
		},
		{
			name:    "trait: absent key is refused",
			app:     issuerApp("issuer", map[string]any{}),
			trait:   true,
			wantErr: `component "web": trait "issuer": properties: "secretName" is required`,
		},
		{
			name:    "trait: explicit null counts as absent",
			app:     issuerApp("issuer", map[string]any{"secretName": nil}),
			trait:   true,
			wantErr: `component "web": trait "issuer": properties: "secretName" is required`,
		},
		{
			name:  "trait: key present is accepted",
			app:   issuerApp("issuer", map[string]any{"secretName": "tls"}),
			trait: true,
		},
		{
			name:    "policy: absent key is refused as written",
			app:     policyApp(map[string]any{}),
			wantErr: `policy "order" (type "dependency"): properties: "components" is required`,
		},
		{
			name:    "policy: nil property map is refused",
			app:     policyApp(nil),
			wantErr: `policy "order" (type "dependency"): properties: "components" is required`,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			tr := newSchemaTransformer()
			if tc.trait {
				tr = issuerTransformer(&issuerTrait{}, new(map[string]any))
			}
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

// Transform checks top-level Required at both trait sites (applyTraits and the
// lowering fixpoint), with no authored validation run first.
func TestTransform_TopLevelRequired(t *testing.T) {
	for _, traitType := range []string{"issuer", "issuer-rule"} {
		t.Run(traitType, func(t *testing.T) {
			build := func(props map[string]any) error {
				tr := issuerTransformer(&issuerTrait{}, new(map[string]any))
				_, err := tr.Transform(issuerApp(traitType, props), TransformContext{})
				return err
			}
			if err := build(map[string]any{"secretName": "tls"}); err != nil {
				t.Fatalf("Transform: %v", err)
			}
			for name, props := range map[string]map[string]any{"absent": {}, "null": {"secretName": nil}} {
				if err := build(props); err == nil || !strings.Contains(err.Error(), `properties: "secretName" is required`) {
					t.Errorf("%s: error = %v, want a refusal naming secretName", name, err)
				}
			}
		})
	}
}

// The authored and the emitted path word the refusal alike for the same schema and
// document, so the two cannot drift.
func TestValidateAuthoredProperties_TopLevelRequiredReadsLikeEmitted(t *testing.T) {
	tr := newSchemaTransformer()
	_, authored := tr.ValidateAuthoredProperties(authoredApp("webservice", map[string]any{}))
	emitted := tr.validateEmittedComponent(&Component{Name: "web", Type: "webservice", Properties: map[string]any{}})
	if authored == nil || emitted == nil {
		t.Fatalf("both paths must refuse: authored = %v, emitted = %v", authored, emitted)
	}
	if !strings.HasSuffix(authored.Error(), `"image" is required`) || !strings.HasSuffix(emitted.Error(), `"image" is required`) {
		t.Errorf("the paths word the refusal differently: authored = %q, emitted = %q", authored, emitted)
	}
}
