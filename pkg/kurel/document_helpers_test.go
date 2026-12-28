package kurel_test

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/internal/register"
	libkurel "github.com/go-kure/launcher/pkg/kurel"
	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/definition"
	"github.com/go-kure/launcher/pkg/oam/shipped"
)

// The tests named document_* build an Application with its own definitions/ and
// models/ the way a caller of the library does: the shipped types, the
// documents beside the application registered, then Render.

// emptyProfilePath is a ClusterProfile that states nothing.
const emptyProfilePath = "testdata/empty-profile.yaml"

func writeTempFile(t *testing.T, dir, name, content string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("writeTempFile %s: %v", name, err)
	}
	return path
}

// runDocument runs runDocumentBoth and returns the manifests and the error.
func runDocument(t *testing.T, args ...string) (string, error) {
	t.Helper()
	stdout, _, err := runDocumentBoth(t, args...)
	return stdout, err
}

// runDocumentBoth builds what args states: "build", an application file or the
// directory holding app.yaml, --profile with a file, and --model with one
// model file each, read after those of models/. It returns the manifests and
// the warning and hint lines.
func runDocumentBoth(t *testing.T, args ...string) (string, string, error) {
	t.Helper()
	if len(args) < 2 || args[0] != "build" {
		t.Fatalf("runDocumentBoth takes \"build\" and a path, got %q", args)
	}
	var profilePath string
	var models []string
	for i := 2; i < len(args); i += 2 {
		switch {
		case i+1 < len(args) && args[i] == "--profile":
			profilePath = args[i+1]
		case i+1 < len(args) && args[i] == "--model":
			models = append(models, args[i+1])
		default:
			t.Fatalf("runDocumentBoth does not take %q", args[i:])
		}
	}
	var lines bytes.Buffer
	out, err := renderDocument(args[1], profilePath, models, &lines)
	return string(out), lines.String(), err
}

func renderDocument(path, profilePath string, models []string, lines io.Writer) ([]byte, error) {
	appPath, dir := path, filepath.Dir(path)
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if info.IsDir() {
		appPath, dir = filepath.Join(path, "app.yaml"), path
	}
	appData, err := os.ReadFile(appPath)
	if err != nil {
		return nil, err
	}

	transformer := libkurel.NewBuiltinTransformer()
	ships, err := shipped.Load(transformer)
	if err != nil {
		return nil, err
	}
	if err := registerDefinitions(transformer, ships, filepath.Join(dir, "definitions"), lines); err != nil {
		return nil, fmt.Errorf("loading component definitions: %w", err)
	}
	if err := registerModels(transformer, ships, filepath.Join(dir, "models"), models); err != nil {
		return nil, fmt.Errorf("loading component models: %w", err)
	}

	app, err := oam.ParseWithExtraTypes(appData, nil, transformer.LowerableTypes())
	if err != nil {
		return nil, fmt.Errorf("parsing application file %q: %w", appPath, err)
	}
	profileData, err := os.ReadFile(profilePath)
	if err != nil {
		return nil, err
	}
	profile, err := oam.ParseClusterProfile(profileData)
	if err != nil {
		return nil, fmt.Errorf("parsing profile file %q: %w", profilePath, err)
	}

	result, err := libkurel.Render(transformer, libkurel.RenderInput{
		Application:       app,
		ApplicationSource: appPath,
		Profile:           profile,
		ClusterID:         "local",
		Warn: func(message string) {
			_, _ = fmt.Fprintln(lines, "warning:", message)
		},
	})
	// Whatever Render hands back with an error reaches the caller, so that a
	// case can tell that it handed back no manifests.
	if result == nil {
		return nil, err
	}
	return result.YAML, err
}

// yamlFiles is every *.yaml file of dir, in name order; none where dir does
// not exist.
func yamlFiles(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	var files []string
	for _, entry := range entries {
		if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".yaml") {
			files = append(files, filepath.Join(dir, entry.Name()))
		}
	}
	return files, nil
}

func registerModels(t *oam.Transformer, ships *shipped.Set, dir string, more []string) error {
	files, err := yamlFiles(dir)
	if err != nil {
		return err
	}
	var docs []register.Document
	for _, file := range append(files, more...) {
		data, err := os.ReadFile(file)
		if err != nil {
			docs = append(docs, register.Document{Name: file, Err: fmt.Errorf("reading model file %q: %w", file, err)})
			break
		}
		docs = append(docs, register.Document{Name: file, Data: data})
	}
	return register.Models(t, ships, "model file", docs)
}

func registerDefinitions(t *oam.Transformer, ships *shipped.Set, dir string, hints io.Writer) error {
	files, err := yamlFiles(dir)
	if err != nil {
		return err
	}
	var definitions []register.Definition
	for _, file := range files {
		data, err := os.ReadFile(file)
		if err != nil {
			return err
		}
		is, err := holdsDefinition(data)
		if err != nil {
			return fmt.Errorf("%q: failed to parse YAML: %w", file, err)
		}
		if !is {
			continue
		}
		handler, err := definition.Load(file)
		if err != nil {
			return err
		}
		definitions = append(definitions, register.Definition{Name: file, Handler: handler})
	}
	return register.Definitions(t, ships, "definition file", definitions, func(typeName, text string) {
		_, _ = fmt.Fprintf(hints, "hint: %s: %s\n", typeName, text)
	})
}

// holdsDefinition reports whether any YAML document of data is a
// ComponentDefinition.
func holdsDefinition(data []byte) (bool, error) {
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	for {
		var probe struct {
			Kind string `yaml:"kind"`
		}
		err := decoder.Decode(&probe)
		if errors.Is(err, io.EOF) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		if probe.Kind == definition.Kind {
			return true, nil
		}
	}
}
