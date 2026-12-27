package kurel

import (
	"bytes"
	"io"
	"os"
	"testing"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/shipped"
)

// buildBytes renders the application and profile files like `kurel build <app>
// --profile <profile>` with a file pair and nothing else (no flag, no
// package-local definitions or models directory). The build must succeed; it
// returns stdout and stderr as one string.
func buildBytes(t *testing.T, appPath, profilePath string) string {
	t.Helper()
	var out bytes.Buffer
	if err := buildInto(&out, &out, appPath, profilePath); err != nil {
		t.Fatalf("build %s: %v\n%s", appPath, err, out.String())
	}
	return out.String()
}

// buildInto is the part of `kurel build` that is not about flags or files: the
// order is the command's (the transformer with what launcher ships, parse,
// profile, Render). A package metadata, when given, is that of the package the
// application came from; its name and version set the plain labels.
func buildInto(stdout, stderr io.Writer, appPath, profilePath string, from ...PackageMetadata) error {
	appData, err := os.ReadFile(appPath)
	if err != nil {
		return errors.Wrapf(err, "reading application file %q", appPath)
	}
	var packageMeta PackageMetadata
	if len(from) > 0 {
		packageMeta = from[0]
	}

	transformer := NewBuiltinTransformer()
	if _, err := shipped.Load(transformer); err != nil {
		return errors.Wrap(err, "loading shipped definitions and models")
	}
	app, err := oam.ParseWithExtraTypes(appData, nil, transformer.LowerableTypes())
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
		PackageName:       packageMeta.Name,
		PackageVersion:    packageMeta.Version,
		Profile:           profile,
		ClusterID:         "local",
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
