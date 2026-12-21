package kurel

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/shipped"
)

// buildFiles renders the application and profile files and returns what the
// build prints to stdout and to stderr: the manifests, and the "warning: ..."
// lines. It does what `kurel build <app> --profile <profile>` does with a file
// pair and nothing else: no flag, no package-local definitions or models
// directory.
func buildFiles(t *testing.T, appPath, profilePath string) (stdout, stderr string, err error) {
	t.Helper()
	var out, errOut bytes.Buffer
	err = buildInto(&out, &errOut, appPath, profilePath, "")
	return out.String(), errOut.String(), err
}

// buildBytes is buildFiles for a build that must succeed, returning stdout and
// stderr as one string. A values file, when given, resolves the package's
// parameters.
func buildBytes(t *testing.T, appPath, profilePath string, valuesPath ...string) string {
	t.Helper()
	var out bytes.Buffer
	vp := ""
	if len(valuesPath) > 0 {
		vp = valuesPath[0]
	}
	if err := buildInto(&out, &out, appPath, profilePath, vp); err != nil {
		t.Fatalf("build %s: %v\n%s", appPath, err, out.String())
	}
	return out.String()
}

// buildInto is the part of `kurel build` that is not about flags or files: the
// order is the command's (parameters, capability definitions, the transformer
// with what launcher ships, parse, profile, Render). The directory of the
// application may hold a kurel.yaml (resolved with valuesPath), and nothing
// else that changes the registry.
func buildInto(stdout, stderr io.Writer, appPath, profilePath, valuesPath string) error {
	appDir := filepath.Dir(appPath)
	appData, err := os.ReadFile(appPath)
	if err != nil {
		return errors.Wrapf(err, "reading application file %q", appPath)
	}
	if kurelData, err := os.ReadFile(filepath.Join(appDir, "kurel.yaml")); err == nil {
		pkg, err := oam.ParsePackage(kurelData)
		if err != nil {
			return errors.Wrap(err, "parsing the package file")
		}
		supplied := map[string]any{}
		if valuesPath != "" {
			data, err := os.ReadFile(valuesPath)
			if err != nil {
				return errors.Wrapf(err, "reading values file %q", valuesPath)
			}
			if err := yaml.Unmarshal(data, &supplied); err != nil {
				return errors.Wrapf(err, "parsing values file %q", valuesPath)
			}
		}
		appData, err = oam.ResolveParameters(appData, pkg.Spec.Parameters, supplied)
		if err != nil {
			return errors.Wrap(err, "resolving parameters")
		}
	}

	capDefs, err := oam.LoadCapabilityDefinitions(nil, filepath.Join(appDir, "definitions"))
	if err != nil {
		return errors.Wrap(err, "loading capability definitions")
	}
	customTraitTypes := make([]string, 0, len(capDefs))
	for name := range capDefs {
		customTraitTypes = append(customTraitTypes, name)
	}

	transformer := NewBuiltinTransformer()
	if _, err := shipped.Load(transformer); err != nil {
		return errors.Wrap(err, "loading shipped definitions and models")
	}
	app, err := oam.ParseWithExtraTypes(appData, customTraitTypes, transformer.LowerableTypes())
	if err != nil {
		return errors.Wrapf(err, "parsing application file %q", appPath)
	}
	profileData, err := os.ReadFile(profilePath)
	if err != nil {
		return errors.Wrapf(err, "reading profile file %q", profilePath)
	}
	profile, err := oam.ParseClusterProfile(profileData)
	if err != nil {
		return errors.Wrapf(err, "parsing profile file %q", profilePath)
	}

	res, err := Render(transformer, RenderInput{
		Application:       app,
		ApplicationSource: appPath,
		Profile:           profile,
		ProfileSource:     profilePath,
		ClusterID:         "local",
		CapabilityDefs:    capDefs,
		Warn: func(msg string) {
			_, _ = io.WriteString(stderr, "warning: "+msg+"\n")
		},
	})
	if err != nil {
		return err
	}
	if len(res.Objects) == 0 {
		_, _ = io.WriteString(stderr, "warning: no resources generated\n")
		return nil
	}
	_, err = stdout.Write(res.YAML)
	return err
}

// fileExists reports whether path names a file or directory.
func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}
