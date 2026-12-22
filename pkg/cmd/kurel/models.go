package kurel

import (
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/model"
	"github.com/go-kure/launcher/pkg/oam/shipped"
)

// modelsDirName is the directory next to app.yaml that `kurel build` reads
// component models and traits from.
const modelsDirName = "models"

// loadModels registers on t the configuration-defined component models and traits of one
// build (go-kure/launcher#1570, go-kure/launcher#1923): every *.yaml file of dir and the files
// of paths. A file is a `kind: Trait` document or a model, as its own kind says. It reads
// them all first, then registers each document after the documents its components, their traits and
// carrier traits name, so a document of dir may name one of paths and the reverse, whatever the
// file names (go-kure/launcher#1873). Otherwise the files keep their order, dir in file name
// order and then paths: a document moves only as far as the documents it names require. Two
// documents that name each other in a cycle are refused, naming the files. A dir that does not
// exist holds no document. Each other refusal of a document is the library's, with the file it
// is about, a type that no file and nothing registered declares included. A document that names
// a type launcher ships (go-kure/launcher#1735) is refused, naming both files.
func loadModels(t *oam.Transformer, dir string, paths []string, ships *shipped.Set) error {
	entries, err := os.ReadDir(dir)
	if err != nil && !os.IsNotExist(err) {
		return errors.Wrapf(err, "reading models directory %q", dir)
	}
	var files []string
	for _, e := range entries {
		if !e.IsDir() && filepath.Ext(e.Name()) == ".yaml" {
			files = append(files, filepath.Join(dir, e.Name()))
		}
	}
	files = append(files, paths...)

	// models[i] or traits[i] holds files[i], by its kind.
	models := make([]*model.Model, len(files))
	traits := make([]*model.Trait, len(files))
	provides := make([][]string, len(files))
	needs := make([][]string, len(files))
	for i, file := range files {
		data, err := os.ReadFile(file)
		if err != nil {
			return errors.Wrapf(err, "reading model file %q", file)
		}
		var components []model.Component
		if documentKind(data) == model.TraitKind {
			tr, err := model.LoadTrait(data)
			if err != nil {
				return errors.Wrapf(err, "model file %q", file)
			}
			traits[i] = tr
			// A trait is identity-only: its canonical identity is the one name it answers to.
			provides[i] = []string{traitSpace + tr.Identity().Canonical().String()}
			components = tr.Spec.Components
			for _, c := range tr.Spec.CarrierTraits {
				needs[i] = append(needs[i], typeNeed(traitSpace, c.Type))
			}
		} else {
			m, err := model.Load(data)
			if err != nil {
				return errors.Wrapf(err, "model file %q", file)
			}
			models[i] = m
			// An entry of spec.components names a type as name@version, the name qualified or
			// short (model.Load).
			id := m.Identity()
			provides[i] = []string{
				componentSpace + id.Canonical().String(),
				componentSpace + oam.TypeID{Name: id.ShortName(), Version: id.Version}.Canonical().String(),
			}
			components = m.Spec.Components
		}
		// The trait types of an entry are declared before the document registers, as its type is.
		for _, p := range components {
			needs[i] = append(needs[i], typeNeed(componentSpace, p.Type))
			for _, pt := range p.Traits {
				needs[i] = append(needs[i], typeNeed(traitSpace, pt.Type))
			}
		}
	}
	order, err := registerOrder("model files", files, provides, needs)
	if err != nil {
		return err
	}

	registry := model.NewRegistry(t)
	for _, i := range order {
		file := files[i]
		if tr := traits[i]; tr != nil {
			// A trait answers to its identity alone, so there is no short name to clash.
			if err := ships.Clash("", tr.Identity()); err != nil {
				return errors.Wrapf(err, "model file %q", file)
			}
			if err := registry.RegisterTrait(tr); err != nil {
				return errors.Wrapf(err, "model file %q", file)
			}
			continue
		}
		m := models[i]
		// The short name too: a model answers to it, and it would take a shipped type's place.
		if err := ships.Clash(m.Identity().ShortName(), m.Identity()); err != nil {
			return errors.Wrapf(err, "model file %q", file)
		}
		if err := registry.Register(m); err != nil {
			return errors.Wrapf(err, "model file %q", file)
		}
	}
	return nil
}

// documentKind returns the kind a document states, or "" when it states none or does not
// decode: the loader of the kind it falls to reports the failure. It reads the node tree
// and decodes nothing into a Go value, as the loaders do before they decode: a decode into a
// struct panics on a sequence key beside a merge key, where the loaders refuse with an error.
func documentKind(data []byte) string {
	var root yaml.Node
	if err := yaml.Unmarshal(data, &root); err != nil {
		return ""
	}
	n := &root
	if n.Kind == yaml.DocumentNode && len(n.Content) == 1 {
		n = n.Content[0]
	}
	if n.Kind != yaml.MappingNode {
		return ""
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		if k, v := n.Content[i], n.Content[i+1]; k.Value == "kind" && k.Kind == yaml.ScalarNode && v.Kind == yaml.ScalarNode {
			return v.Value
		}
	}
	return ""
}

// A component type and a trait type are declared apart, so a model and a trait may share one
// identity. registerOrder links names, so each name carries the position it is declared in.
const (
	componentSpace = "component "
	traitSpace     = "trait "
)

// typeNeed is the name registerOrder links a type reference (name@version) of the given
// position to: its canonical form, in that position.
func typeNeed(space, typ string) string {
	name, version, _ := strings.Cut(typ, "@")
	return space + oam.TypeID{Name: name, Version: version}.Canonical().String()
}
