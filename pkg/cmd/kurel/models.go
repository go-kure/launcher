package kurel

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/model"
	"github.com/go-kure/launcher/pkg/oam/shipped"
)

// modelsDirName is the directory next to app.yaml that `kurel build` reads
// component models from.
const modelsDirName = "models"

// loadModels registers on t the configuration-defined component models of one
// build (go-kure/launcher#1570): every *.yaml file of dir and the files of paths. It reads
// them all first, then registers each model after the models its parts name, so a model of
// dir may name one of paths and the reverse, whatever the file names (go-kure/launcher#1873).
// Otherwise the files keep their order, dir in file name order and then paths: a model moves
// only as far as the models it names require. Two
// models that name each other in a cycle are refused, naming the files. A dir that does not
// exist holds no model. Each other refusal of a model is the library's, with the file it is
// about, a part type that no file and nothing registered declares included. A model that
// names a type launcher ships (go-kure/launcher#1735) is refused, naming both files.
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

	models := make([]*model.Model, len(files))
	provides := make([][]string, len(files))
	needs := make([][]string, len(files))
	for i, file := range files {
		data, err := os.ReadFile(file)
		if err != nil {
			return errors.Wrapf(err, "reading model file %q", file)
		}
		m, err := model.Load(data)
		if err != nil {
			return errors.Wrapf(err, "model file %q", file)
		}
		models[i] = m
		// A part names a type as name@version, the name qualified or short (model.Load).
		id := m.Identity()
		provides[i] = []string{
			id.Canonical().String(),
			oam.TypeID{Name: id.ShortName(), Version: id.Version}.Canonical().String(),
		}
		for _, p := range m.Spec.Parts {
			name, version, _ := strings.Cut(p.Type, "@")
			needs[i] = append(needs[i], oam.TypeID{Name: name, Version: version}.Canonical().String())
		}
	}
	order, err := registerOrder("model files", files, provides, needs)
	if err != nil {
		return err
	}

	registry := model.NewRegistry(t)
	for _, i := range order {
		file, m := files[i], models[i]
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
