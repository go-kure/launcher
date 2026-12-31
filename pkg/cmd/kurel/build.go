package kurel

import (
	"context"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/go-kure/launcher/pkg/errors"
	libkurel "github.com/go-kure/launcher/pkg/kurel"
	"github.com/go-kure/launcher/pkg/oam"
)

// oldPackageHint follows a refusal of what the command built before it took a
// package.
const oldPackageHint = `An app.yaml, with or without kurel.yaml, is not built any more. A package is a directory with one Package document; "kurel init" writes one.`

type buildOptions struct {
	name, namespace string
	profile         string
	values, set     []string
	outputFile      string
}

func newBuildCommand() *cobra.Command {
	opts := &buildOptions{}

	cmd := &cobra.Command{
		Use:   "build <package>",
		Short: "Build a package into Kubernetes manifests",
		Long: `Build builds a package directory with the values and the platform file given,
and writes the manifests as YAML to stdout, or to the file -f names. What a
person has to know, such as the Secrets to fill before applying, goes to stderr.
A build that fails writes nothing to stdout and leaves the file of -f as it was.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runBuild(cmd, args[0], opts)
		},
	}

	addInstallFlags(cmd, opts)
	cmd.Flags().StringVarP(&opts.outputFile, "output-file", "f", "", "write the manifests to this file (default: stdout)")

	return cmd
}

// addInstallFlags adds the flags that say which install is meant.
func addInstallFlags(cmd *cobra.Command, opts *buildOptions) {
	flags := cmd.Flags()
	flags.StringVar(&opts.name, "name", "", "application name (default: the first label of the package name)")
	flags.StringVarP(&opts.namespace, "namespace", "n", "", `namespace (default "default")`)
	flags.StringArrayVar(&opts.values, "values", nil, "values file (repeatable, applied in order)")
	flags.StringArrayVar(&opts.set, "set", nil, "set one value as path=value (repeatable, applied after the files)")
	flags.StringVar(&opts.profile, "profile", "", "platform file, a ClusterProfile (default: the empty profile)")
}

// checkNamespace refuses an empty -n. An unset variable of a script gives one,
// which would otherwise build for "default". The library refuses an empty name
// itself.
func checkNamespace(cmd *cobra.Command, namespace string) error {
	if cmd.Flags().Changed("namespace") && namespace == "" {
		return errors.New(`-n needs a namespace; leave the flag out for "default"`)
	}
	return nil
}

// buildInput is what the install flags ask to build of pkg.
func buildInput(cmd *cobra.Command, pkg *libkurel.Package, opts *buildOptions) (libkurel.BuildInput, error) {
	in := libkurel.BuildInput{
		Package:   pkg,
		Name:      opts.name,
		Namespace: opts.namespace,
		Values:    libkurel.Values{Set: opts.set},
	}
	if !cmd.Flags().Changed("name") {
		in.Name = defaultName(pkg)
	}
	var err error
	in.Values.Files, err = readValuesFiles(opts.values)
	if err != nil {
		return in, err
	}
	if cmd.Flags().Changed("profile") {
		in.Profile, err = readProfile(opts.profile)
	}
	return in, err
}

func runBuild(cmd *cobra.Command, dir string, opts *buildOptions) error {
	ctx := cmd.Context()

	if err := checkNamespace(cmd, opts.namespace); err != nil {
		return err
	}

	pkg, err := loadPackage(ctx, cmd.CommandPath(), dir)
	if err != nil {
		return err
	}

	// Before the build, so that a file that cannot be written costs no build.
	toFile := cmd.Flags().Changed("output-file")
	var target string
	if toFile {
		target, err = outputTarget(opts.outputFile, dir, opts.values, opts.profile)
		if err != nil {
			return err
		}
	}

	in, err := buildInput(cmd, pkg, opts)
	if err != nil {
		return err
	}

	res, err := libkurel.Build(ctx, in)
	if err != nil {
		return err
	}
	// Read before anything is written, so that a refusal here writes nothing.
	secrets, err := secretValues(res.YAML)
	if err != nil {
		return err
	}

	if toFile {
		// No objects give an empty file, never an earlier build's content.
		if err := writeOutputFile(target, res.YAML); err != nil {
			return errors.Wrapf(err, "writing %q", opts.outputFile)
		}
	} else if _, err := cmd.OutOrStdout().Write(res.YAML); err != nil {
		return errors.Wrap(err, "writing to stdout")
	}

	printReport(cmd.ErrOrStderr(), res, secrets)
	return nil
}

// loadPackage loads the package in dir. command is what a refusal calls the
// command that was run.
func loadPackage(ctx context.Context, command, dir string) (*libkurel.Package, error) {
	info, err := os.Stat(dir)
	if err != nil {
		return nil, errors.Wrapf(err, "package %q", dir)
	}
	if !info.IsDir() {
		// A directory is named only where it is seen to hold a package.
		repair := "give the directory that holds the Package document, not a file."
		if found, statErr := os.Stat(filepath.Join(filepath.Dir(dir), "package.yaml")); statErr == nil && found.Mode().IsRegular() {
			repair = "give the directory that holds the package: " + shellWord(filepath.Dir(dir))
		}
		return nil, errors.WithHelp(errors.Errorf("%q is a file: %s takes a package directory\n%s", dir, command, oldPackageHint),
			errors.Help{
				Inline: "\n" + oldPackageHint,
				Repair: repair,
				Note:   oldPackageHint,
			})
	}
	pkg, err := libkurel.Load(ctx, os.DirFS(dir))
	if err != nil {
		_, statErr := os.Lstat(filepath.Join(dir, "app.yaml"))
		old := statErr == nil
		// The help says nothing of the directory, which a load is not given.
		if _, help := errors.HelpOf(err); help != nil {
			help.Where = sprintf("package %q", dir)
			if help.ItemsArePaths {
				for i, item := range help.Items {
					help.Items[i] = shellWord(filepath.Join(dir, item))
				}
			}
			if old {
				help.Appended, help.Note = "\n"+oldPackageHint, oldPackageHint
			}
		}
		if old {
			return nil, errors.Errorf("package %q: %w\n%s", dir, err, oldPackageHint)
		}
		return nil, errors.Wrapf(err, "package %q", dir)
	}
	return pkg, nil
}

// defaultName is the first label of the package name.
func defaultName(pkg *libkurel.Package) string {
	name, _, _ := strings.Cut(pkg.Metadata.Name, ".")
	return name
}

func readValuesFiles(paths []string) ([]libkurel.ValuesFile, error) {
	var files []libkurel.ValuesFile
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, errors.Wrapf(err, "reading values file %q", path)
		}
		files = append(files, libkurel.ValuesFile{Name: path, Data: data})
	}
	return files, nil
}

func readProfile(path string) (libkurel.ProfileSource, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return libkurel.ProfileSource{}, errors.Wrapf(err, "reading profile file %q", path)
	}
	return parseProfile(path, data)
}

// parseProfile parses the platform file data, which a refusal calls name.
func parseProfile(name string, data []byte) (libkurel.ProfileSource, error) {
	profile, err := oam.ParseClusterProfile(data)
	if err != nil {
		return libkurel.ProfileSource{}, errors.Wrapf(err, "parsing profile file %q", name)
	}
	return libkurel.ProfileSource{Name: name, Profile: profile}, nil
}
