package shipped

import (
	"encoding/json"
	"slices"
	"sync"
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
)

// TestDefinitionsAreShared (go-kure/launcher#1790): the definitions are decoded once for the
// process, so every call returns the same handlers, in a slice that is the caller's own.
func TestDefinitionsAreShared(t *testing.T) {
	first, err := Definitions()
	if err != nil {
		t.Fatal(err)
	}
	second, err := Definitions()
	if err != nil {
		t.Fatal(err)
	}
	if len(first) == 0 || len(first) != len(second) {
		t.Fatalf("Definitions returned %d then %d items", len(first), len(second))
	}
	for i := range first {
		if first[i].Handler != second[i].Handler {
			t.Errorf("%s: the second call decoded the definition again", first[i].File)
		}
	}

	want := slices.Clone(second)
	first[0] = DefinitionFile{}
	third, err := Definitions()
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(third, want) {
		t.Errorf("a caller's change to a returned slice reached the next call: %v, want %v", third, want)
	}
}

// TestLoadSharesTheDefinitions: every Load registers the handlers Definitions returns, so a
// build after the first decodes no definition.
func TestLoadSharesTheDefinitions(t *testing.T) {
	defs, err := Definitions()
	if err != nil {
		t.Fatal(err)
	}
	for load := 1; load <= 2; load++ {
		tr := builtinTransformer(t)
		if _, err := Load(tr); err != nil {
			t.Fatal(err)
		}
		for _, d := range defs {
			if h, ok := tr.ComponentHandlerFor(d.Handler.TypeName()); !ok || h != d.Handler {
				t.Errorf("load %d, %s: registered %p, want the shared handler %p", load, d.File, h, d.Handler)
			}
		}
	}
}

// TestSecondDefinitionsCallCost records what a call after the first costs. A decode makes tens
// of thousands of allocations, so the bound separates the two with or without the race detector.
func TestSecondDefinitionsCallCost(t *testing.T) {
	if _, err := Definitions(); err != nil {
		t.Fatal(err)
	}
	var err error
	allocs := testing.AllocsPerRun(10, func() { _, err = Definitions() })
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("a Definitions call after the first: %.0f allocations", allocs)
	if allocs > 100 {
		t.Errorf("a Definitions call after the first makes %.0f allocations: it decodes again", allocs)
	}
}

// TestSharedDefinitionsBuildConcurrently runs builds on transformers of their own that share
// the shipped handlers, so that the race detector sees what they share. Each build reads the
// published schemas, and builds one document the CRDs accept and two they refuse: one by the
// pruning check and one by the schema validator.
func TestSharedDefinitionsBuildConcurrently(t *testing.T) {
	rule := func(group map[string]any) []oam.Component {
		return []oam.Component{{Name: "alerts", Type: "vm-rule", Properties: map[string]any{"groups": []any{group}}}}
	}
	alerts := []any{map[string]any{"alert": "Down", "expr": "up == 0"}}
	selector := map[string]any{"matchLabels": map[string]any{"app": "web"}}
	accepted := append(rule(map[string]any{"name": "g", "rules": alerts}),
		oam.Component{Name: "services", Type: "vm-service-scrape", Properties: map[string]any{
			"selector": selector, "endpoints": []any{map[string]any{"port": "http"}},
		}},
		oam.Component{Name: "pods", Type: "vm-pod-scrape", Properties: map[string]any{
			"selector": selector, "podMetricsEndpoints": []any{map[string]any{"port": "http"}},
		}},
	)
	documents := [][]oam.Component{
		accepted,
		rule(map[string]any{"name": "g", "rules": alerts, "nosuch": true}),
		rule(map[string]any{"name": int64(1), "rules": alerts}),
	}

	// build returns the generated objects, or the refusal.
	build := func(tr *oam.Transformer, components []oam.Component) (string, error) {
		app := &oam.Application{
			APIVersion: oam.SupportedAPIVersion, Kind: "Application",
			Metadata: oam.Metadata{Name: "shop", Namespace: "demo"},
			Spec:     oam.ApplicationSpec{Components: components},
		}
		cluster, err := tr.Transform(app, oam.TransformContext{Namespace: "demo"})
		if err != nil {
			return "", err
		}
		generated, err := oam.GenerateApplications(cluster)
		if err != nil {
			return "", err
		}
		out, err := json.Marshal(generated)
		return string(out), err
	}

	const builders = 4
	transformers := make([]*oam.Transformer, builders)
	for i := range transformers {
		transformers[i] = builtinTransformer(t)
	}
	results := make([][]string, builders)
	var wg sync.WaitGroup
	for i, tr := range transformers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := Load(tr); err != nil {
				t.Errorf("builder %d: %v", i, err)
				return
			}
			for n, components := range documents {
				_ = tr.HandlerSchemas()
				out, err := build(tr, components)
				if (err != nil) != (n > 0) {
					t.Errorf("builder %d, document %d: error = %v", i, n, err)
				}
				if err != nil {
					out = err.Error()
				}
				results[i] = append(results[i], out)
			}
		}()
	}
	wg.Wait()
	for i := 1; i < builders; i++ {
		if !slices.Equal(results[i], results[0]) {
			t.Errorf("builder %d got %q, builder 0 got %q", i, results[i], results[0])
		}
	}
	for n, out := range results[0] {
		t.Logf("document %d: %.200s", n, out)
	}
}
