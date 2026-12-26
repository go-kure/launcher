package kurel

import (
	"os"
	"path/filepath"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/internal/register"
	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/shipped"
)

// modelsDirName is the directory next to app.yaml that `kurel build` reads
// component models and traits from.
const modelsDirName = "models"

// loadModels registers on t the configuration-defined component models and traits of one
// build: every *.yaml file of dir, in file name order, and then the files of paths
// (register.Models holds the order and the refusals). A dir that does not exist holds no
// document.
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

	var docs []register.Document
	for _, file := range files {
		data, err := os.ReadFile(file)
		if err != nil {
			docs = append(docs, register.Document{Name: file, Err: errors.Wrapf(err, "reading model file %q", file)})
			break
		}
		docs = append(docs, register.Document{Name: file, Data: data})
	}
	return register.Models(t, ships, "model file", docs)
}
