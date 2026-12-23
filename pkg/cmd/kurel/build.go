package kurel

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"
	"gopkg.in/yaml.v3"

	"github.com/go-kure/launcher/pkg/errors"
	libkurel "github.com/go-kure/launcher/pkg/kurel"
	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/shipped"
)

type buildOptions struct {
	profilePath        string
	outputDir          string
	namespace          string
	clusterID          string
	valuesPath         string
	setValues          []string // "key=value" strings from --set
	capabilityDefPaths []string
	modelPaths         []string // --model: component model files, after <app dir>/models
	strictCapabilities bool
	environment        string // --environment: a name resolved to profilePath/valuesPath
	environmentsPath   string // --environments: the file declaring those names
}

func newBuildCommand() *cobra.Command {
	opts := &buildOptions{}

	cmd := &cobra.Command{
		Use:   "build <app.yaml|package-dir>",
		Short: "Build Kubernetes manifests from an OAM Application",
		Long: `Build generates static Kubernetes manifests from an OAM Application YAML file
or package directory and a platform ClusterProfile. The positional argument accepts
either a path to an app.yaml file or a directory containing app.yaml (and optionally
kurel.yaml for parameterized packages). Output is written to stdout (default) or a directory.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runBuild(cmd, args[0], opts)
		},
	}

	cmd.Flags().StringVar(&opts.profilePath, "profile", "", "path to ClusterProfile YAML (required unless --environment is set)")
	cmd.Flags().StringVarP(&opts.outputDir, "output", "o", "", "output directory (default: stdout)")
	cmd.Flags().StringVarP(&opts.namespace, "namespace", "n", "", "namespace override")
	cmd.Flags().StringVar(&opts.clusterID, "cluster-id", "local", "cluster identifier")
	cmd.Flags().StringVar(&opts.valuesPath, "values", "", "path to values YAML file")
	cmd.Flags().StringArrayVar(&opts.setValues, "set", nil, "set a parameter value (key=value, repeatable)")
	cmd.Flags().StringArrayVar(&opts.capabilityDefPaths, "capability-def", nil, "CapabilityDefinition file (repeatable)")
	cmd.Flags().StringArrayVar(&opts.modelPaths, "model", nil, "component model or trait file, loaded after the package's models/ directory in the order given (repeatable)")
	cmd.Flags().BoolVar(&opts.strictCapabilities, "strict-capabilities", false, "error instead of warn on unvalidated custom capabilities")

	cmd.Flags().StringVar(&opts.environment, "environment", "", "named environment whose profile and values replace --profile/--values")
	cmd.Flags().StringVar(&opts.environmentsPath, "environments", "", "EnvironmentSet file declaring --environment names (default: "+environmentsFileName+" next to app.yaml)")

	cmd.MarkFlagsOneRequired("profile", "environment")
	cmd.MarkFlagsMutuallyExclusive("profile", "environment")
	cmd.MarkFlagsMutuallyExclusive("values", "environment")

	return cmd
}

func runBuild(cmd *cobra.Command, arg string, opts *buildOptions) error {
	// The global -f/--output-file names one file for the whole stream; --output
	// names a directory. Each says where the manifests go, so both is a conflict.
	outputFile, err := outputFileFlag(cmd)
	if err != nil {
		return err
	}
	if outputFile != "" && opts.outputDir != "" {
		return errors.New("--output-file (-f) and --output (-o) cannot be used together: -f writes the manifests to one file, -o writes <app name>.yaml into a directory")
	}

	// Resolve positional arg: file path or directory containing app.yaml.
	var appPath, appDir string
	info, err := os.Stat(arg)
	if err != nil {
		return errors.Wrapf(err, "accessing %q", arg)
	}
	if info.IsDir() {
		appDir = arg
		appPath = filepath.Join(arg, "app.yaml")
	} else {
		appPath = arg
		appDir = filepath.Dir(arg)
	}

	if err := resolveEnvironment(opts, appDir, cmd.Flags()); err != nil {
		return err
	}

	appData, err := os.ReadFile(appPath)
	if err != nil {
		return errors.Wrapf(err, "reading application file %q", appPath)
	}

	// Parameter resolution: look for kurel.yaml next to app.yaml.
	kurelPath := filepath.Join(appDir, "kurel.yaml")
	_, kurelExists := os.Stat(kurelPath)
	hasValues := opts.valuesPath != "" || len(opts.setValues) > 0

	if kurelExists != nil && hasValues {
		return errors.Errorf("--values and --set require a kurel.yaml package descriptor in %q", appDir)
	}

	var packageMeta oam.PackageMetadata
	if kurelExists == nil {
		// Package mode: resolve parameters before parsing.
		kurelData, err := os.ReadFile(kurelPath)
		if err != nil {
			return errors.Wrapf(err, "reading package file %q", kurelPath)
		}
		pkg, err := oam.ParsePackage(kurelData)
		if err != nil {
			return errors.Wrapf(err, "parsing package file %q", kurelPath)
		}
		packageMeta = pkg.Metadata

		supplied, err := loadSuppliedValues(opts)
		if err != nil {
			return err
		}

		appData, err = oam.ResolveParameters(appData, pkg.Spec.Parameters, supplied)
		if err != nil {
			return errors.Wrap(err, "resolving parameters")
		}
	}

	// Load capability definitions before parsing the app so that custom trait
	// types from --capability-def pass the trait type validation in oam.Parse.
	capDefs, err := oam.LoadCapabilityDefinitions(opts.capabilityDefPaths, filepath.Join(appDir, "definitions"))
	if err != nil {
		return errors.Wrap(err, "loading capability definitions")
	}

	customTraitTypes := make([]string, 0, len(capDefs))
	for name := range capDefs {
		customTraitTypes = append(customTraitTypes, name)
	}

	transformer := libkurel.NewBuiltinTransformer()
	// What launcher ships in the binary (go-kure/launcher#1735) registers first, so an
	// application's own definition or model that names a shipped type is refused.
	ships, err := shipped.Load(transformer)
	if err != nil {
		return errors.Wrap(err, "loading shipped definitions and models")
	}
	// Before LowerableTypes is read below, so parse accepts a type a definition declares.
	if err := loadComponentDefinitions(transformer, filepath.Join(appDir, "definitions"), ships, cmd.ErrOrStderr()); err != nil {
		return errors.Wrap(err, "loading component definitions")
	}
	// Likewise a model's type, after the definitions so that a model may name a defined type.
	// The registry refuses a model whose short name is a defined type's name.
	if err := loadModels(transformer, filepath.Join(appDir, modelsDirName), opts.modelPaths, ships); err != nil {
		return errors.Wrap(err, "loading component models")
	}

	app, err := oam.ParseWithExtraTypes(appData, customTraitTypes, transformer.LowerableTypes())
	if err != nil {
		return errors.Wrapf(err, "parsing application file %q", appPath)
	}

	profileData, err := os.ReadFile(opts.profilePath)
	if err != nil {
		return errors.Wrapf(err, "reading profile file %q", opts.profilePath)
	}

	profile, err := oam.ParseClusterProfile(profileData)
	if err != nil {
		return errors.Wrapf(err, "parsing profile file %q", opts.profilePath)
	}

	// The pipeline from here on, profile evaluation to encoded manifests, is the
	// library's: the order its steps run in is documented where it lives.
	res, err := libkurel.Render(transformer, libkurel.RenderInput{
		Application:        app,
		ApplicationSource:  appPath,
		PackageName:        packageMeta.Name,
		PackageVersion:     packageMeta.Version,
		Profile:            profile,
		ProfileSource:      opts.profilePath,
		ClusterID:          opts.clusterID,
		Namespace:          opts.namespace,
		CapabilityDefs:     capDefs,
		StrictCapabilities: opts.strictCapabilities,
		Warn: func(msg string) {
			_, _ = fmt.Fprintln(cmd.ErrOrStderr(), "warning:", msg)
		},
	})
	if err != nil {
		return err
	}

	if len(res.Objects) == 0 {
		_, _ = fmt.Fprintln(cmd.ErrOrStderr(), "warning: no resources generated")
		if outputFile != "" {
			// The named file holds the (empty) stream, never an earlier build's.
			return writeOutputFile(outputFile, nil)
		}
		return nil
	}

	switch {
	case outputFile != "":
		return writeOutputFile(outputFile, res.YAML)
	case opts.outputDir != "":
		return writeOutputDir(opts.outputDir, app.Metadata.Name, res.YAML)
	default:
		_, err = cmd.OutOrStdout().Write(res.YAML)
		return errors.Wrap(err, "writing to stdout")
	}
}

// loadSuppliedValues merges --values file and --set flags into a single map.
// --set entries override --values entries for the same key.
func loadSuppliedValues(opts *buildOptions) (map[string]any, error) {
	supplied := make(map[string]any)

	if opts.valuesPath != "" {
		data, err := os.ReadFile(opts.valuesPath)
		if err != nil {
			return nil, errors.Wrapf(err, "reading values file %q", opts.valuesPath)
		}
		var raw any
		if err := yaml.Unmarshal(data, &raw); err != nil {
			return nil, errors.Wrapf(err, "parsing values file %q", opts.valuesPath)
		}
		if raw == nil {
			// Empty file — treat as empty map, not an error.
		} else {
			m, ok := raw.(map[string]any)
			if !ok {
				return nil, errors.Errorf("values file %q must be a YAML mapping (key: value pairs), got %T", opts.valuesPath, raw)
			}
			supplied = m
		}
	}

	// --set entries override --values.
	for _, kv := range opts.setValues {
		k, v, ok := strings.Cut(kv, "=")
		if !ok {
			return nil, errors.Errorf("--set %q: expected key=value format", kv)
		}
		supplied[k] = v // string; coercion happens in resolver based on schema type
	}

	return supplied, nil
}

// outputFileFlag returns the global -f/--output-file, or "" when it was not
// given. An explicitly empty value is refused rather than read as no flag, which
// would send the manifests to stdout. -f is refused together with --dry-run,
// which promises to write no files.
func outputFileFlag(cmd *cobra.Command) (string, error) {
	f := cmd.Flags().Lookup("output-file")
	if f == nil || !f.Changed {
		return "", nil
	}
	path := f.Value.String()
	if path == "" {
		return "", errors.New("--output-file (-f) needs a file path")
	}
	if d := cmd.Flags().Lookup("dry-run"); d != nil && d.Value.String() == "true" {
		return "", errors.New("--output-file (-f) and --dry-run cannot be used together: --dry-run writes no files")
	}
	return path, nil
}

// writeOutputFile writes the stream to path, the -f/--output-file the invoking
// operator passed on their own command line. The file's directory must exist.
// A new file is created owner-only, since the stream can carry Secret values in
// base64; an existing file keeps the mode its owner set.
func writeOutputFile(path string, data []byte) error {
	//nolint:gosec // G703: path is the -f/--output-file the invoking operator
	// passed directly on their own command line (same trust boundary as the
	// process itself, like writeOutputDir's dir and `go build -o`), not
	// attacker-supplied input crossing a privilege boundary, so the CLI Safety
	// standard's path-escape rule does not apply to it.
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0600)
	if err != nil {
		return errors.Wrapf(err, "opening output file %q", path)
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return errors.Wrapf(err, "writing output file %q", path)
	}
	return errors.Wrapf(f.Close(), "closing output file %q", path)
}

func writeOutputDir(dir, appName string, data []byte) error {
	if err := os.MkdirAll(dir, 0755); err != nil {
		return errors.Wrapf(err, "creating output directory %q", dir)
	}
	outPath := filepath.Join(dir, appName+".yaml")
	//nolint:gosec // G304: gosec's taint analysis flags appName as attacker-controlled,
	// but oam.validateWithExtraTypes rejects any Metadata.Name that fails
	// validation.IsDNS1123Subdomain before parsing succeeds, so it can never contain
	// '/' or '..'. dir is intentionally unrestricted: it is the --output flag the
	// invoking operator passed directly on their own command line (same trust
	// boundary as the process itself, like `go build -o`), not attacker-supplied
	// input crossing a privilege boundary, so the CLI Safety standard's
	// path-escape rule does not apply to it.
	if err := os.WriteFile(outPath, data, 0644); err != nil {
		return errors.Wrapf(err, "writing output file %q", outPath)
	}
	return nil
}
