package oam

import (
	"maps"
	"testing"
)

// selectorReader is a handler that declares outputs and records the selector
// labels of the component each query asks it about.
type selectorReader struct {
	*objectOutputHandler
	seen *[]map[string]string
}

func (h selectorReader) Outputs(c *Component, lctx LoweringContext) ([]OutputDecl, error) {
	*h.seen = append(*h.seen, c.SelectorLabels())
	return h.objectOutputHandler.Outputs(c, lctx)
}

// TestOutputQueries_CarryTheSelectorScope: an output query answers about the
// component with the selector labels the build gives it, as an endpoint query
// does (go-kure/launcher#2075).
func TestOutputQueries_CarryTheSelectorScope(t *testing.T) {
	const domain = "example.org"
	var asked, own any
	var seen []map[string]string
	tr := NewTransformer(map[string]ComponentHandler{
		"probe-h": selectorReader{objectOutputHandler: &objectOutputHandler{typ: "probe-h"}, seen: &seen},
	}, nil)
	tr.RegisterComponentLowering(runStateProbe{tr: tr, asked: &asked, own: &own, ask: "probe-h", emit: "probe-h"})

	comp := Component{Name: "web", Type: "probe-h", Properties: map[string]any{}}.WithDomain(domain)
	if _, err := tr.ComponentOutputsNamed("shop", &comp, nil); err != nil {
		t.Fatalf("ComponentOutputsNamed: %v", err)
	}
	named := map[string]string{domain + "/application": "shop", domain + "/component": "web"}
	if len(seen) != 1 || !maps.Equal(seen[0], named) {
		t.Errorf("ComponentOutputsNamed asked about %v, want %v", seen, named)
	}

	// The rule asks about a member it emits (ComponentOutputsWithin), and the
	// build asks the handler of the emitted component again.
	seen = nil
	app := terminalApp(Component{Name: "pg", Type: "outer"})
	app.Metadata.Name = "shop"
	if _, err := tr.Transform(app, TransformContext{Domain: domain}); err != nil {
		t.Fatalf("Transform: %v", err)
	}
	if len(seen) < 2 {
		t.Fatalf("the handler was asked %d times, want at least 2", len(seen))
	}
	built := map[string]string{domain + "/application": "shop", domain + "/component": "pg"}
	for i, got := range seen {
		if !maps.Equal(got, built) {
			t.Errorf("ask %d of the handler saw %v, want %v", i, got, built)
		}
	}
}
