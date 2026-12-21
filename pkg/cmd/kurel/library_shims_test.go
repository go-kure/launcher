package kurel

import (
	libkurel "github.com/go-kure/launcher/pkg/kurel"
	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin/registry"
)

// The names below are what the tests in this package read from the library.
// The engine moved to pkg/kurel; a test that exercises it moves there too, and
// takes its own copy of what it needs. This file shrinks with each such move.

// kurelDomain is the domain pkg/kurel stamps into every transform.
const kurelDomain = "launcher.gokure.dev"

func newBuiltinTransformer() *oam.Transformer { return libkurel.NewBuiltinTransformer() }

func builtinTraitHandlers() map[string]oam.TraitHandler {
	return registry.TraitHandlers()
}
