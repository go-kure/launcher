// Command renderapp renders one Application document with a ClusterProfile
// through the library's Render and writes the manifests to stdout.
//
// It holds the repository's Application documents, its examples and the build
// fences of its pages, to the code. It is no part of a release: kurel builds
// packages.
package main

import (
	"fmt"
	"io"
	"os"

	"github.com/go-kure/launcher/pkg/errors"
	libkurel "github.com/go-kure/launcher/pkg/kurel"
	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/shipped"
)

func main() {
	if len(os.Args) != 3 {
		fmt.Fprintln(os.Stderr, "usage: renderapp <application.yaml> <cluster-profile.yaml>")
		os.Exit(2)
	}
	if err := render(os.Args[1], os.Args[2], os.Stdout, os.Stderr); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
}

func render(appPath, profilePath string, stdout, stderr io.Writer) error {
	transformer := libkurel.NewBuiltinTransformer()
	if _, err := shipped.Load(transformer); err != nil {
		return err
	}

	data, err := os.ReadFile(appPath) //nolint:gosec // the caller names the file
	if err != nil {
		return err
	}
	app, err := oam.ParseWithExtraTypes(data, nil, transformer.LowerableTypes())
	if err != nil {
		return errors.Wrapf(err, "parsing application file %q", appPath)
	}

	data, err = os.ReadFile(profilePath) //nolint:gosec // the caller names the file
	if err != nil {
		return err
	}
	profile, err := oam.ParseClusterProfile(data)
	if err != nil {
		return errors.Wrapf(err, "parsing profile file %q", profilePath)
	}

	result, err := libkurel.Render(transformer, libkurel.RenderInput{
		Application:       app,
		ApplicationSource: appPath,
		Profile:           profile,
		ClusterID:         "local",
		Warn: func(message string) {
			_, _ = fmt.Fprintln(stderr, "warning:", message)
		},
	})
	if err != nil {
		return err
	}
	_, err = stdout.Write(result.YAML)
	return err
}
