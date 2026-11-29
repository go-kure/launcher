package components_test

import (
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin/components"
)

// The "at least one of" property groups the built-in components declare
// (oam.AtLeastOneGroup, go-kure/launcher#1770). Each handler refuses a component with
// neither key, an empty list counted as none, and the group publishes that rule.

// atLeastSite is one adopter: a component type, its handler, the group's keys, and
// property maps that set one key and neither.
type atLeastSite struct {
	compType string
	handler  oam.ComponentHandler
	keys     string // as the validation errors render them
	one      map[string]any
	neither  []map[string]any
	// The handler's own refusal of neither.
	handlerNeither string
}

func atLeastSites() []atLeastSite {
	rule := func() map[string]any {
		return map[string]any{
			"endpointSelector": map[string]any{},
			"ingress":          []any{map[string]any{"fromEndpoints": []any{map[string]any{}}}},
		}
	}
	match := func(extra map[string]any) map[string]any {
		p := map[string]any{"matchConstraints": map[string]any{"resourceRules": []any{map[string]any{
			"operations": []any{"DELETE"}, "apiGroups": []any{""}, "apiVersions": []any{"v1"}, "resources": []any{"namespaces"},
		}}}}
		for k, v := range extra {
			p[k] = v
		}
		return p
	}
	cilium := func(compType string, handler oam.ComponentHandler) atLeastSite {
		return atLeastSite{
			compType: compType, handler: handler, keys: `"spec" and "specs"`,
			one:            map[string]any{"specs": []any{rule()}},
			neither:        []map[string]any{{}, {"specs": []any{}}, {"spec": nil, "specs": []any{}}},
			handlerNeither: "at least one of 'spec' and 'specs' is required",
		}
	}
	return []atLeastSite{
		cilium("cilium-networkpolicy", &components.CiliumNetworkPolicyHandler{}),
		cilium("cilium-clusterwidenetworkpolicy", &components.CiliumClusterwideNetworkPolicyHandler{}),
		{
			compType: "validatingadmissionpolicy", handler: &components.ValidatingAdmissionPolicyHandler{},
			keys: `"validations" and "auditAnnotations"`,
			one:  match(map[string]any{"validations": []any{map[string]any{"expression": "true"}}}),
			neither: []map[string]any{
				match(nil),
				match(map[string]any{"validations": []any{}, "auditAnnotations": []any{}}),
			},
			handlerNeither: "at least one of validations and auditAnnotations is required",
		},
	}
}

// emitAtLeast is a lowering rule that emits one component of the site's type with the
// properties it holds, so the engine's check of emitted properties runs on them.
type emitAtLeast struct {
	compType string
	props    map[string]any
}

func (emitAtLeast) ComponentType() string { return "emit-at-least" }
func (r emitAtLeast) LowerComponent(c *oam.Component, _ oam.LoweringContext) (oam.LoweringResult, error) {
	return oam.LoweringResult{Components: []oam.Component{{Name: c.Name, Type: r.compType, Properties: r.props}}}, nil
}

func atLeastApp(compType string, props map[string]any) *oam.Application {
	return &oam.Application{
		APIVersion: oam.SupportedAPIVersion,
		Kind:       "Application",
		Metadata:   oam.Metadata{Name: "myapp", Namespace: "default"},
		Spec:       oam.ApplicationSpec{Components: []oam.Component{{Name: "app", Type: compType, Properties: props}}},
	}
}

func TestAtLeastOneAdopters_Publish(t *testing.T) {
	for _, s := range atLeastSites() {
		t.Run(s.compType, func(t *testing.T) {
			tr := oam.NewTransformer(map[string]oam.ComponentHandler{}, nil)
			tr.RegisterComponent(s.compType, s.handler)
			set := tr.HandlerSchemas()
			if set.AtLeastOne == nil {
				t.Fatalf("no at-least-one group published for %s", s.compType)
			}
			groups := set.AtLeastOne.Components[s.compType]
			if len(groups) != 1 || quoted(groups[0].Keys) != s.keys {
				t.Errorf("groups = %+v, want one of %s", groups, s.keys)
			}
		})
	}
}

// TestAtLeastOneAdopters_Refuse: the handler refuses neither; an emitted component is
// refused by the schema first; an authored one reaches the handler, since a top-level
// group is not enforced on an authored document.
func TestAtLeastOneAdopters_Refuse(t *testing.T) {
	for _, s := range atLeastSites() {
		t.Run(s.compType, func(t *testing.T) {
			handle := func(props map[string]any) error {
				_, err := s.handler.ToApplicationConfig(&oam.Component{Name: "app", Type: s.compType, Properties: props}, "default")
				return err
			}
			authored := func(props map[string]any) error {
				tr := oam.NewTransformer(map[string]oam.ComponentHandler{}, nil)
				tr.RegisterComponent(s.compType, s.handler)
				validated, err := tr.ValidateAuthoredProperties(atLeastApp(s.compType, props))
				if err != nil {
					t.Fatalf("ValidateAuthoredProperties: %v", err)
				}
				_, err = tr.Transform(validated, oam.TransformContext{Namespace: "default"})
				return err
			}
			emitted := func(props map[string]any) error {
				tr := oam.NewTransformer(map[string]oam.ComponentHandler{}, nil)
				tr.RegisterComponent(s.compType, s.handler)
				tr.RegisterComponentLowering(emitAtLeast{compType: s.compType, props: props})
				_, err := tr.Transform(atLeastApp("emit-at-least", map[string]any{}), oam.TransformContext{Namespace: "default"})
				return err
			}
			// The control: with one key set, all three accept.
			for name, build := range map[string]func(map[string]any) error{"handler": handle, "authored": authored, "emitted": emitted} {
				if err := build(s.one); err != nil {
					t.Fatalf("%s, one key set: %v", name, err)
				}
			}
			for _, neither := range s.neither {
				wantErrContaining(t, handle(neither), s.handlerNeither)
				wantErrContaining(t, authored(neither), s.handlerNeither)
				wantErrContaining(t, emitted(neither), "at least one of "+s.keys+" is required")
			}
		})
	}
}
