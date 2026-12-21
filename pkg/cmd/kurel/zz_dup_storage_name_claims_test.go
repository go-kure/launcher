package kurel

import (
	"github.com/go-kure/launcher/pkg/oam"
)

func secretTrait(name string) oam.Trait {
	return oam.Trait{Type: "secret", Properties: map[string]any{"name": name, "stringData": map[string]any{"K": "v"}}}
}
