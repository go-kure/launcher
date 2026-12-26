package oam

import "github.com/go-kure/kure/pkg/stack"

// storeApp is a terminal Application holding comp, as the lowering pass requires.
func storeApp(comp Component) *Application {
	app := makeApp("myapp", comp)
	app.APIVersion = SupportedAPIVersion
	app.Kind = terminalDocumentKind
	return app
}

// recordingTraitHandler records the properties a dispatched trait of its type was
// handed.
type recordingTraitHandler struct {
	typ string
	got map[string]any
}

func (h *recordingTraitHandler) CanHandle(t string) bool { return t == h.typ }

func (h *recordingTraitHandler) Apply(trait *Trait, _ *stack.Application, _ *stack.Bundle) error {
	h.got = trait.Properties
	return nil
}
