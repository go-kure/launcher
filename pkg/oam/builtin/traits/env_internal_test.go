package traits

import (
	"testing"

	"github.com/go-kure/kure/pkg/stack"
	"github.com/go-kure/kure/pkg/stack/layout"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

type augmentingStub struct{}

func (augmentingStub) Generate(*stack.Application) ([]*client.Object, error) { return nil, nil }
func (augmentingStub) AugmentLayout(*layout.ManifestLayout) error            { return nil }

// An env trait over a layout-augmenting config is wrapped by wrapIfAugmenter, and a second env
// trait over that still finds the first one's variable: the writer record survives the wrapper,
// since envWriterReporter is part of decoratedConfig.
func TestEnvWriters_SurviveAnAugmentingWrapper(t *testing.T) {
	first := wrapIfAugmenter(&envEntryConfig{
		decoratorBase: decoratorBase{Inner: augmentingStub{}},
		trait:         "env", variable: "MODE",
	}, augmentingStub{})
	if _, ok := first.(layout.LayoutAugmenter); !ok {
		t.Fatal("the wrapped config lost LayoutAugmenter")
	}
	second := decoratorBase{Inner: first}
	writers := second.EnvWriters()
	if len(writers) != 1 || writers[0].variable != "MODE" {
		t.Fatalf("writers = %+v, want the first trait's MODE through the wrapper", writers)
	}
}

// An inner config that is not an env trait reports no writers.
func TestEnvWriters_NoneWithoutAnEnvTrait(t *testing.T) {
	if writers := (decoratorBase{Inner: augmentingStub{}}).EnvWriters(); len(writers) != 0 {
		t.Fatalf("writers = %+v, want none", writers)
	}
}
