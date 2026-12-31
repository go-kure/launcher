package traits

import (
	"strings"
	"testing"

	"github.com/go-kure/kure/pkg/stack"
	"github.com/go-kure/kure/pkg/stack/layout"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/go-kure/launcher/pkg/oam"
)

type augmentingConfigMap struct{}

func (augmentingConfigMap) Generate(*stack.Application) ([]*client.Object, error) {
	obj := client.Object(&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "settings"}})
	return []*client.Object{&obj}, nil
}

func (augmentingConfigMap) AugmentLayout(*layout.ManifestLayout) error { return nil }

// A decorator over a config that augments the layout is wrapped
// (wrapIfAugmenter). The wrapper must still report the trait whose rule wrote a
// value, so a refusal of a second value names it (go-kure/launcher#2303).
func TestMetadataRefusalNamesAWriterInsideAnAugmentingWrapper(t *testing.T) {
	app := &stack.Application{Name: "web", Config: augmentingConfigMap{}}
	apply := func(value, writtenBy string) {
		object, err := oam.ParseObjectMetadata(map[string]any{"probe": value}, nil)
		if err != nil {
			t.Fatal(err)
		}
		cfg := &metadataConfig{decoratorBase: decoratorBase{Inner: app.Config}, object: object, writtenBy: writtenBy}
		app.Config = wrapIfAugmenter(cfg, app.Config)
	}
	apply("y", "asked")
	apply("other", "")

	_, err := app.Config.Generate(app)
	if err == nil || !strings.Contains(err.Error(), `takes metadata from trait "asked"`) {
		t.Fatalf("got %v, want a refusal that names trait %q", err, "asked")
	}
}
