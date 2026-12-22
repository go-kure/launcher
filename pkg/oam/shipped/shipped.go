// Package shipped holds the component definitions, models and traits that launcher ships in its
// binary, and registers them on a Transformer (go-kure/launcher#1735).
//
// The content is embedded from content/definitions (ComponentDefinition documents and the
// CRD files they pin by SHA-256), content/models (Model documents) and content/traits
// (`kind: Trait` documents). Definitions load first, then models, then traits, each in file
// name order, so a shipped model may name a shipped definition's type and a shipped trait may
// name a shipped model's type, and no shipped model names a shipped trait. Every file loads
// through the same loader as an application's own, so a CRD whose digest differs from the
// pinned one refuses the load. No trait ships yet: content/traits does not exist, and the
// route is the whole of it (go-kure/launcher#1923).
//
// A shipped type is never replaced: Set.Clash is how a caller refuses an application's
// definition, model or trait that names one.
//
// A caller that registers types through its own path reads the items with Definitions, Models
// and Traits instead of calling Load (go-kure/launcher#1776).
package shipped

import (
	"embed"
	"io/fs"
	"path"
	"slices"
	"sync"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/definition"
	"github.com/go-kure/launcher/pkg/oam/model"
)

//go:embed content
var content embed.FS

// Set records the types that were shipped, each with the file that declares it.
type Set struct {
	// origins maps a shipped definition's type name, and the canonical identity
	// (`name@version`) of every shipped definition and model, to its origin.
	origins map[string]string
}

// Load registers the embedded definitions and models on t and returns what it shipped.
//
// The shipped models name built-in kinds by identity (`secret@v1`), so t must have registered
// the built-ins and declared their type identities first (registry.DeclareTypes). On a
// transformer that has not, Load refuses and names a model file and a kind it cannot resolve:
// shipped model "<file>": model: spec.components[<n>].type: unknown type reference "<kind>@v1": no
// registered type is named "<kind>". The models load in file name order, so which file and kind
// it names changes when a model is added. Load does not declare them itself, because the caller
// owns what t registers.
//
// Every Load registers the handlers that Definitions returns, so the definitions and models are
// decoded once for the process, not on every Load.
func Load(t *oam.Transformer) (*Set, error) {
	definitions, err := Definitions()
	if err != nil {
		return nil, err
	}
	models, err := fs.Sub(content, "content/models")
	if err != nil {
		return nil, err
	}
	s := newSet()
	for _, d := range definitions {
		if err := s.addDefinition(t, d); err != nil {
			return nil, err
		}
	}
	if err := s.addModels(t, models); err != nil {
		return nil, err
	}
	traits, err := fs.Sub(content, "content/traits")
	if err != nil {
		return nil, err
	}
	if err := s.addTraits(t, traits); err != nil {
		return nil, err
	}
	return s, nil
}

// LoadFS is Load for definitions, models and traits read from the roots of three file systems.
// A root that does not exist holds nothing. Every *.yaml file directly in definitions is a
// ComponentDefinition, every one in models is a Model and every one in traits is a Trait; a
// file that does not load refuses the whole load, naming it.
//
// Like Load, it needs the built-in type identities declared on t (registry.DeclareTypes) when a
// model names a built-in kind, and refuses with an unknown type reference otherwise.
//
// It decodes the definitions on every call: the file systems are the caller's, and may hold
// other files each time.
func LoadFS(t *oam.Transformer, definitions, models, traits fs.FS) (*Set, error) {
	s := newSet()
	names, err := yamlFiles(definitions)
	if err != nil {
		return nil, errors.Wrap(err, "shipped definitions")
	}
	for _, name := range names {
		d, err := loadDefinition(definitions, name)
		if err != nil {
			return nil, err
		}
		if err := s.addDefinition(t, d); err != nil {
			return nil, err
		}
	}
	if err := s.addModels(t, models); err != nil {
		return nil, err
	}
	if err := s.addTraits(t, traits); err != nil {
		return nil, err
	}
	return s, nil
}

func newSet() *Set { return &Set{origins: map[string]string{}} }

// loadDefinition decodes the definition file name of fsys.
func loadDefinition(fsys fs.FS, name string) (DefinitionFile, error) {
	h, err := definition.LoadFS(fsys, name)
	if err != nil {
		return DefinitionFile{}, errors.Wrapf(err, "shipped definition %q", name)
	}
	return DefinitionFile{File: name, Handler: h}, nil
}

// addDefinition registers d on t as a shipped definition.
func (s *Set) addDefinition(t *oam.Transformer, d DefinitionFile) error {
	if err := definition.Register(t, d.Handler); err != nil {
		return errors.Wrapf(err, "shipped definition %q", d.File)
	}
	// The object kind check counts the scope a shipped definition's CRD pins
	// whatever the policy says (go-kure/launcher#1758).
	t.MarkScopeTrusted(d.Handler.TypeName())
	origin := "definition " + d.File
	s.origins[d.Handler.TypeName()] = origin
	s.origins[d.Handler.Identity().Canonical().String()] = origin
	return nil
}

// addModels registers the models of the root of models on t as shipped models.
func (s *Set) addModels(t *oam.Transformer, models fs.FS) error {
	names, err := yamlFiles(models)
	if err != nil {
		return errors.Wrap(err, "shipped models")
	}
	registry := model.NewRegistry(t)
	for _, name := range names {
		data, err := fs.ReadFile(models, name)
		if err != nil {
			return errors.Wrapf(err, "shipped model %q", name)
		}
		m, err := loadModel(data)
		if err != nil {
			return errors.Wrapf(err, "shipped model %q", name)
		}
		// Compiled at the first use, not here: every build runs this, and compiling a model's
		// expressions costs most of the load. TestEmbeddedModelsCompile proves each one does.
		if err := registry.RegisterLazy(m, "shipped model "+name); err != nil {
			return errors.Wrapf(err, "shipped model %q", name)
		}
		s.origins[m.Key()] = "model " + name
	}
	return nil
}

// addTraits registers the traits of the root of traits on t as shipped traits. A trait compiles
// when it registers: Registry has no lazy registration for a trait, so a shipped trait costs
// its compile in every build.
func (s *Set) addTraits(t *oam.Transformer, traits fs.FS) error {
	names, err := yamlFiles(traits)
	if err != nil {
		return errors.Wrap(err, "shipped traits")
	}
	registry := model.NewRegistry(t)
	for _, name := range names {
		data, err := fs.ReadFile(traits, name)
		if err != nil {
			return errors.Wrapf(err, "shipped trait %q", name)
		}
		tr, err := model.LoadTrait(data)
		if err != nil {
			return errors.Wrapf(err, "shipped trait %q", name)
		}
		if err := registry.RegisterTrait(tr); err != nil {
			return errors.Wrapf(err, "shipped trait %q", name)
		}
		s.origins[tr.Key()] = "trait " + name
	}
	return nil
}

// DefinitionFile is one shipped ComponentDefinition and the file it was read from.
type DefinitionFile struct {
	// File is the base name of the file in content/definitions, such as "vmrule.yaml".
	File string
	// Handler is read-only and shared: every call returns the one the process decoded. It has
	// no method that changes it.
	Handler *definition.Handler
}

// ModelFile is one shipped Model and the file it was read from.
type ModelFile struct {
	// File is the base name of the file in content/models, such as "workload.yaml".
	File string
	// Model is read-only and shared: every call returns the one the process decoded. Never
	// modify it.
	Model *model.Model
}

// Definitions returns the shipped component definitions in the order Load registers them (file
// name order), each decoded and with the file it came from, and registers nothing. It is for a
// consumer that keeps its own type bookkeeping (type sets, published schemas, identity
// declarations) and registers the items through its own path. Definitions are decoded once for
// the process and shared, as Load shares them: every call returns a new slice of the same
// handlers, which are read-only.
//
// What Load does for each item, and a consumer that registers them itself must do too:
//
//   - Declare the built-ins' identities first (registry.DeclareTypes): a shipped model names
//     built-in kinds by identity.
//   - Register the definitions in the order returned, then the models of Models in its order, so
//     that a shipped model may name a shipped definition's type.
//   - Register each definition with definition.Register, then call
//     Transformer.MarkScopeTrusted with its Handler.TypeName(). Without the mark the object
//     kind check counts the scope the definition's pinned CRD gives its kind only for a kind
//     the policy names (go-kure/launcher#1758).
//
// A Set, for Set.Clash, comes only from Load and LoadFS: a consumer cannot build one for its own
// registration. It keeps its own record of what is shipped instead, keyed as Set.Clash reads: a
// definition by Handler.TypeName() and by Handler.Identity().Canonical().String(), a model by
// Model.Key(), each to its file.
//
// A file that does not load refuses the call with the text LoadFS gives for it: shipped
// definition "<file>": ....
func Definitions() ([]DefinitionFile, error) {
	definitions, err := decodedDefinitions()
	return slices.Clone(definitions), err
}

// decodedDefinitions decodes the embedded definitions once for the process: every build loads
// them, and decoding them is costly (go-kure/launcher#1790). A refusal is kept, because the
// bytes are embedded and a second decode could not differ.
var decodedDefinitions = sync.OnceValues(func() ([]DefinitionFile, error) {
	root, err := fs.Sub(content, "content/definitions")
	if err != nil {
		return nil, err
	}
	names, err := yamlFiles(root)
	if err != nil {
		return nil, errors.Wrap(err, "shipped definitions")
	}
	out := make([]DefinitionFile, 0, len(names))
	for _, name := range names {
		d, err := loadDefinition(root, name)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, nil
})

// Models returns the shipped models in the order Load registers them (file name order), each
// with the file it came from, and registers nothing. The consumer registers them after the
// definitions of Definitions, whose doc comment lists what registering them involves. Register
// each with model.NewRegistry(t).RegisterLazy(m.Model, "shipped model "+m.File), or with
// Register to compile it now: the shipped models compile (TestEmbeddedModelsCompile), and a
// lazy registration's source text names the file when a compile at first use fails. Models are
// decoded once for the process and shared, as Load shares them.
//
// A file that does not load refuses the call with the text LoadFS gives for it: shipped model
// "<file>": ....
func Models() ([]ModelFile, error) {
	root, err := fs.Sub(content, "content/models")
	if err != nil {
		return nil, err
	}
	names, err := yamlFiles(root)
	if err != nil {
		return nil, errors.Wrap(err, "shipped models")
	}
	out := make([]ModelFile, 0, len(names))
	for _, name := range names {
		data, err := fs.ReadFile(root, name)
		if err != nil {
			return nil, errors.Wrapf(err, "shipped model %q", name)
		}
		m, err := loadModel(data)
		if err != nil {
			return nil, errors.Wrapf(err, "shipped model %q", name)
		}
		out = append(out, ModelFile{File: name, Model: m})
	}
	return out, nil
}

// TraitFile is one shipped Trait and the file it was read from.
type TraitFile struct {
	// File is the base name of the file in content/traits, such as "stamp.yaml".
	File string
	// Trait is read-only: never modify it.
	Trait *model.Trait
}

// Traits returns the shipped traits in the order Load registers them (file name order), each
// with the file it came from, and registers nothing. The consumer registers them after the
// models of Models, with model.NewRegistry(t).RegisterTrait(trait.Trait). No trait ships yet, so
// the list is empty. A file that does not load refuses the call with the text LoadFS gives for
// it: shipped trait "<file>": ....
func Traits() ([]TraitFile, error) {
	root, err := fs.Sub(content, "content/traits")
	if err != nil {
		return nil, err
	}
	names, err := yamlFiles(root)
	if err != nil {
		return nil, errors.Wrap(err, "shipped traits")
	}
	out := make([]TraitFile, 0, len(names))
	for _, name := range names {
		data, err := fs.ReadFile(root, name)
		if err != nil {
			return nil, errors.Wrapf(err, "shipped trait %q", name)
		}
		tr, err := model.LoadTrait(data)
		if err != nil {
			return nil, errors.Wrapf(err, "shipped trait %q", name)
		}
		out = append(out, TraitFile{File: name, Trait: tr})
	}
	return out, nil
}

// decodedModels holds each model decoded so far by its text. Every build loads the shipped set,
// decoding a model costs about 1 ms, and a decoded model is read-only (model.Rule), so a build
// after the first reads the one the process already holds. decodedMu is held across a decode,
// so builds that start together decode a text once and share the result.
var (
	decodedMu     sync.Mutex
	decodedModels = map[string]*model.Model{} // text of the model -> decoded model
)

// loadModel is model.Load through decodedModels. A refusal is not kept.
func loadModel(data []byte) (*model.Model, error) {
	decodedMu.Lock()
	defer decodedMu.Unlock()
	if m, ok := decodedModels[string(data)]; ok {
		return m, nil
	}
	m, err := model.Load(data)
	if err != nil {
		return nil, err
	}
	decodedModels[string(data)] = m
	return m, nil
}

// Clash returns the refusal for an application's type that is shipped: typeName is the
// name the type is authored by (a definition's type name, or the short name a model answers
// to) and id the identity it declares. It reports the first of the two that is shipped, and
// names the shipped file. A nil Set ships nothing.
func (s *Set) Clash(typeName string, id oam.TypeID) error {
	if s == nil {
		return nil
	}
	for _, key := range []string{typeName, id.Canonical().String()} {
		if origin, ok := s.origins[key]; ok && key != "" {
			return errors.Errorf("the type %q is shipped by launcher (%s); an application cannot redefine it", key, origin)
		}
	}
	return nil
}

// yamlFiles lists the *.yaml files directly in the root of fsys, in file name order. A root
// that does not exist holds none.
func yamlFiles(fsys fs.FS) ([]string, error) {
	entries, err := fs.ReadDir(fsys, ".")
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var names []string
	for _, e := range entries {
		if !e.IsDir() && path.Ext(e.Name()) == ".yaml" {
			names = append(names, e.Name())
		}
	}
	return names, nil
}
