package kurel

import (
	"context"
	"io"
	"strings"

	"github.com/spf13/cobra"
	"go.yaml.in/yaml/v3"

	"github.com/go-kure/launcher/pkg/errors"
	libkurel "github.com/go-kure/launcher/pkg/kurel"
	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/shipped"
)

// platformRefusal is in the refusal of an expression that asks the platform for
// what it does not state and gives no default (pkg/oam/model/platform.go).
const platformRefusal = "the platform file has no"

type imagesOptions struct {
	profile string
	values  []string
	set     []string
	output  string
}

func newImagesCommand() *cobra.Command {
	opts := &imagesOptions{}

	cmd := &cobra.Command{
		Use:   "images <package>",
		Short: "List the images a package uses",
		Long: `Images writes each image a package uses once, one reference per line: what its
image inputs give after the values, and what the type of a component chooses,
such as the database image of postgresql. A component that is switched off is
left out. An image that a component writes itself, not read from an image input,
is not listed. It builds no manifests.

With -o yaml each image has its registry, repository, tag and digest, the inputs
that give it and the components whose type chooses it.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runImages(cmd, args[0], opts)
		},
	}

	flags := cmd.Flags()
	flags.StringArrayVar(&opts.values, "values", nil, "values file (repeatable, applied in order)")
	flags.StringArrayVar(&opts.set, "set", nil, "set one value as path=value (repeatable, applied after the files)")
	flags.StringVar(&opts.profile, "profile", "", "platform file, a ClusterProfile (default: the empty profile)")
	flags.StringVarP(&opts.output, "output", "o", "", `"yaml" gives the parts of each image (default: one reference per line)`)

	return cmd
}

func runImages(cmd *cobra.Command, dir string, opts *imagesOptions) error {
	ctx := cmd.Context()

	asYAML := cmd.Flags().Changed("output")
	if asYAML && opts.output != "yaml" {
		return errors.Errorf(`-o %q: images takes "yaml" only; leave the flag out for one reference per line`, opts.output)
	}

	pkg, err := loadPackage(ctx, cmd.CommandPath(), dir)
	if err != nil {
		return err
	}
	images, err := listImages(ctx, cmd, pkg, opts)
	if err != nil {
		return err
	}

	out := cmd.OutOrStdout()
	if asYAML {
		return writeImagesYAML(out, images)
	}
	for _, image := range images {
		if _, err := io.WriteString(out, image.Reference+"\n"); err != nil {
			return errors.Wrap(err, "writing to stdout")
		}
	}
	return nil
}

func listImages(ctx context.Context, cmd *cobra.Command, pkg *libkurel.Package, opts *imagesOptions) ([]libkurel.Image, error) {
	values := libkurel.Values{Set: opts.set}
	var err error
	values.Files, err = readValuesFiles(opts.values)
	if err != nil {
		return nil, err
	}
	var profile libkurel.ProfileSource
	given := cmd.Flags().Changed("profile")
	if given {
		profile, err = readProfile(opts.profile)
		if err != nil {
			return nil, err
		}
	}

	t := libkurel.NewBuiltinTransformer()
	if _, err := shipped.Load(t); err != nil {
		return nil, errors.Wrap(err, "loading the shipped types")
	}
	images, err := libkurel.Images(ctx, t, pkg, defaultName(pkg), "default", values, profile)
	if err != nil && !given && strings.Contains(err.Error(), platformRefusal) {
		return nil, errors.Errorf("%w\nNo --profile was given, so the platform states nothing: give --profile.", err)
	}
	return images, err
}

// imageEntry is one image as -o yaml writes it.
type imageEntry struct {
	Reference  string       `yaml:"reference"`
	Registry   string       `yaml:"registry,omitempty"`
	Repository string       `yaml:"repository"`
	Tag        string       `yaml:"tag,omitempty"`
	Digest     string       `yaml:"digest,omitempty"`
	Inputs     []string     `yaml:"inputs,omitempty"`
	Models     []imageModel `yaml:"models,omitempty"`
}

type imageModel struct {
	Type      string `yaml:"type"`
	Component string `yaml:"component"`
}

func writeImagesYAML(w io.Writer, images []libkurel.Image) error {
	entries := make([]imageEntry, 0, len(images))
	for _, image := range images {
		parts := oam.SplitImageReference(image.Reference)
		entry := imageEntry{
			Reference:  image.Reference,
			Registry:   parts.Registry,
			Repository: parts.Repository,
			Tag:        parts.Tag,
			Digest:     parts.Digest,
			Inputs:     image.Inputs,
		}
		for _, use := range image.Models {
			entry.Models = append(entry.Models, imageModel{Type: use.Type, Component: use.Component})
		}
		entries = append(entries, entry)
	}
	encoder := yaml.NewEncoder(w)
	encoder.SetIndent(2)
	if err := encoder.Encode(entries); err != nil {
		return errors.Wrap(err, "writing to stdout")
	}
	return errors.Wrap(encoder.Close(), "writing to stdout")
}
