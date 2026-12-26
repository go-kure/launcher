package kurel

import (
	"context"
	"io"
	"maps"
	"slices"

	"github.com/spf13/cobra"

	"github.com/go-kure/launcher/pkg/errors"
	libkurel "github.com/go-kure/launcher/pkg/kurel"
)

type validateOptions struct {
	profile string
	values  []string
}

func newValidateCommand() *cobra.Command {
	opts := &validateOptions{}

	cmd := &cobra.Command{
		Use:   "validate <package>",
		Short: "Build the examples of a package and report what fails",
		Long: `Validate builds every entry of spec.examples, each with its profile, values,
name and namespace, and writes what it finds to stderr. It writes no manifests.
It exits with 1 where an example fails.

With --values or --profile it runs one build with those instead of the
examples: it says whether the package can go to a given cluster.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runValidate(cmd, args[0], opts)
		},
	}

	cmd.Flags().StringArrayVar(&opts.values, "values", nil, "values file (repeatable, applied in order)")
	cmd.Flags().StringVar(&opts.profile, "profile", "", "platform file, a ClusterProfile (default: the empty profile)")

	return cmd
}

func runValidate(cmd *cobra.Command, dir string, opts *validateOptions) error {
	ctx := cmd.Context()
	out := cmd.ErrOrStderr()

	pkg, err := loadPackage(ctx, cmd.CommandPath(), dir)
	if err != nil {
		return err
	}

	if cmd.Flags().Changed("profile") || cmd.Flags().Changed("values") {
		in := libkurel.BuildInput{Package: pkg, Name: defaultName(pkg)}
		in.Values.Files, err = readValuesFiles(opts.values)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("profile") {
			in.Profile, err = readProfile(opts.profile)
			if err != nil {
				return err
			}
		}
		if !validateBuild(ctx, out, "build", in) {
			return errors.New("the build failed")
		}
		return nil
	}

	examples := slices.Sorted(maps.Keys(pkg.Spec.Examples))
	if len(examples) == 0 {
		printf(out, "no examples in spec.examples: the package loads, nothing was built\n")
		return nil
	}
	failed := 0
	for _, name := range examples {
		label := "example " + name
		in, err := exampleInput(pkg, pkg.Spec.Examples[name])
		if err != nil {
			printf(out, "%s: failed: %v\n", label, err)
			failed++
			continue
		}
		if !validateBuild(ctx, out, label, in) {
			failed++
		}
	}
	if failed > 0 {
		return errors.Errorf("%d of %d examples failed", failed, len(examples))
	}
	return nil
}

// exampleInput is what an example builds from. Load has checked that the paths
// it states name data files of the package.
func exampleInput(pkg *libkurel.Package, example libkurel.PackageExample) (libkurel.BuildInput, error) {
	in := libkurel.BuildInput{Package: pkg, Name: example.Name, Namespace: example.Namespace}
	if in.Name == "" {
		in.Name = defaultName(pkg)
	}
	for _, path := range example.Values {
		in.Values.Files = append(in.Values.Files, libkurel.ValuesFile{Name: path, Data: pkg.Files[path]})
	}
	var err error
	in.Profile, err = parseProfile(example.Profile, pkg.Files[example.Profile])
	return in, err
}

// validateBuild builds in, says under label how it went, and reports whether it
// passed.
func validateBuild(ctx context.Context, w io.Writer, label string, in libkurel.BuildInput) bool {
	res, err := libkurel.Build(ctx, in)
	if err != nil {
		printf(w, "%s: failed: %v\n", label, err)
		return false
	}
	objects := "objects"
	if len(res.Objects) == 1 {
		objects = "object"
	}
	printf(w, "%s: ok, %d %s\n", label, len(res.Objects), objects)
	printFindings(w, "  ", res.Report)
	return true
}
