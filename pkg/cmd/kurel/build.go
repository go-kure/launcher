package kurel

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"
	"gopkg.in/yaml.v3"
	"sigs.k8s.io/controller-runtime/pkg/client"

	kio "github.com/go-kure/kure/pkg/io"
	"github.com/go-kure/kure/pkg/stack"
	"github.com/go-kure/kure/pkg/stack/layout"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin/registry"
	"github.com/go-kure/launcher/pkg/oam/shipped"
)

// kurelDomain is the label/annotation domain the kurel CLI stamps into every transform.
// The library default is oam.DefaultDomain ("gokure.dev"); kurel uses its own subdomain so
// kurel-rendered manifests are self-describing. Embedders override via TransformContext.Domain.
const kurelDomain = "launcher.gokure.dev"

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

	transformer := newBuiltinTransformer()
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

	transformer.SetCapabilityDefs(capDefs)
	transformer.SetStrictCapabilities(opts.strictCapabilities)
	transformer.SetWarningHandler(func(msg string) {
		_, _ = fmt.Fprintln(cmd.ErrOrStderr(), "warning:", msg)
	})

	evaluatedProfile, err := transformer.EvaluateProfile(profile)
	if err != nil {
		return errors.Wrapf(err, "evaluating profile %q", opts.profilePath)
	}

	// Strictness stops at the envelope without this: ParseWithExtraTypes decodes with
	// KnownFields(true), but every Properties field is map[string]any, so a component
	// or trait property no handler declares was accepted and silently dropped
	// (go-kure/launcher#408).
	//
	// It runs HERE, and the order is load-bearing twice over. It follows
	// ResolveParameters above: a package-mode document authors `${...}` placeholders
	// that are still bare strings until parameters are substituted, so checking before
	// that point would fail an integer- or boolean-typed property on the placeholder's
	// own type. And it follows EvaluateProfile: a trait a capability binding matches is
	// checked for nested Required on the properties the rendering merges into, so the
	// evaluated bindings must exist (go-kure/launcher#765).
	//
	// The profile's kubernetesVersion, when it states one, makes the same pass refuse
	// an authored field whose Kubernetes feature gate is off by default at that release
	// (go-kure/launcher#1183), unless its spec.featureGates sets that gate on, or sets
	// a gate off that the release would enable (go-kure/launcher#1231). A profile
	// without a version is judged as before.
	var target *oam.KubernetesVersion
	if v, ok := evaluatedProfile.Spec.TargetVersion(); ok {
		target = &v
	}
	//
	// The validator returns the document it validated, with the nested nulls stripped
	// and the values normalized, and leaves app alone: Transform takes that copy, since
	// it does not strip or normalize authored properties itself (go-kure/launcher#1282).
	validated, err := transformer.ValidateAuthoredPropertiesForTargetWithGates(app, evaluatedProfile.Spec.Capabilities, target, evaluatedProfile.Spec.FeatureGates)
	if err != nil {
		return errors.Wrapf(err, "validating application file %q", appPath)
	}

	ctx := oam.TransformContext{
		ClusterID:    opts.clusterID,
		Namespace:    opts.namespace,
		Capabilities: evaluatedProfile.Spec.Capabilities,
		Domain:       kurelDomain,
		// The same release the gate pass judged the authored properties by: the
		// objects generated from them are held to it too (go-kure/launcher#1230).
		TargetVersion: target,
		// The profile's spec.featureGates ride with it (go-kure/launcher#1231).
		FeatureGates: evaluatedProfile.Spec.FeatureGates,
	}

	cluster, err := transformer.Transform(validated, ctx)
	if err != nil {
		return errors.Wrap(err, "transforming application")
	}

	if err := rejectLayoutAugmenters(cluster.Node); err != nil {
		return err
	}

	apps, err := oam.GenerateApplications(cluster)
	if err != nil {
		return errors.Wrap(err, "generating manifests")
	}
	if err := oam.CheckInDocumentCollisions(apps); err != nil {
		return errors.Wrapf(err, "application %q", app.Metadata.Name)
	}
	transformer.WarnForcedVolumes(apps)
	objects := generatedObjects(apps)

	if len(objects) == 0 {
		_, _ = fmt.Fprintln(cmd.ErrOrStderr(), "warning: no resources generated")
		if outputFile != "" {
			// The named file holds the (empty) stream, never an earlier build's.
			return writeOutputFile(outputFile, nil)
		}
		return nil
	}

	yamlBytes, err := kio.EncodeObjectsToYAML(objects)
	if err != nil {
		return errors.Wrap(err, "encoding YAML output")
	}

	switch {
	case outputFile != "":
		return writeOutputFile(outputFile, yamlBytes)
	case opts.outputDir != "":
		return writeOutputDir(opts.outputDir, app.Metadata.Name, yamlBytes)
	default:
		_, err = cmd.OutOrStdout().Write(yamlBytes)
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

// The five functions below are kurel's registration: newBuiltinTransformer and
// the handler-schema tests read them. Each returns the library's exported set
// (pkg/oam/builtin/registry), which holds every built-in launcher implements,
// unfiltered: launcher has no handler for a type kurel leaves out. So
// app-dependency, which orders one application after others while a
// single-application build has nothing to order it against, keeps failing with
// "no handler for policy type"; so do reconciliation and health-checks, and the
// fluxcd-patches and fluxcd-postbuild traits: they configure delivery, which
// kurel does not do (go-kure/launcher#781), and the error says so.

// builtinComponentHandlers returns the built-in component handlers keyed by type.
func builtinComponentHandlers() map[string]oam.ComponentHandler {
	return registry.ComponentHandlers()
}

// builtinTraitHandlers returns the built-in trait handlers keyed by type.
func builtinTraitHandlers() map[string]oam.TraitHandler {
	return registry.TraitHandlers()
}

// builtinTraitLoweringRules returns the built-in trait-position lowering rules
// (oam.TraitLoweringRule, D5) keyed by the trait type they claim.
func builtinTraitLoweringRules() map[string]oam.TraitLoweringRule {
	return registry.TraitLoweringRules()
}

// builtinComponentLoweringRules returns the built-in component-position lowering
// rules (oam.ComponentLoweringRule, D1) keyed by the component type they claim.
func builtinComponentLoweringRules() map[string]oam.ComponentLoweringRule {
	return registry.ComponentLoweringRules()
}

// builtinPolicyHandlers returns the built-in application policy handlers keyed
// by policy type.
func builtinPolicyHandlers() map[string]oam.PolicyHandler {
	return registry.PolicyHandlers()
}

// newBuiltinTransformer creates a Transformer pre-loaded with all supported
// built-in component, trait and policy handlers and lowering rules.
func newBuiltinTransformer() *oam.Transformer {
	t := oam.NewTransformer(builtinComponentHandlers(), nil)
	// "worker" is a component-position lowering rule, not a dispatchable handler:
	// it lowers into a terminal "role-deployment" component (plus a synthesized
	// "topology-spread" trait) for RoleDeploymentHandler/TopologySpreadHandler to
	// dispatch on the next fixpoint round. "webservice" lowers into a same-name
	// "role-deployment" and "service" pair, with the same synthesized trait on the
	// "role-deployment". "helm" likewise lowers into the
	// "helmrelease" or "helmtemplate" terminal, plus a generated Flux source for
	// an inline URL, and "postgresql" into the CNPG kinds ("cnpg-cluster" with a
	// post-policy step for its policy-dependent defaults, "cnpg-objectstore",
	// "cnpg-pooler", "cnpg-database", "cnpg-scheduledbackup"), and "oci" into a same-name "ocirepository"
	// and "fluxcd-kustomization" pair, or into the "fluxcd-kustomization" alone
	// beside a generated "ocirepository" that several "oci" components share.
	// None may also appear in
	// builtinComponentHandlers — RegisterBuiltinComponentLowering panics on that
	// collision.
	for _, r := range builtinComponentLoweringRules() {
		t.RegisterBuiltinComponentLowering(r)
	}
	for name, h := range builtinTraitHandlers() {
		t.RegisterBuiltinTrait(name, h)
	}
	for name, h := range builtinPolicyHandlers() {
		t.RegisterPolicy(name, h)
	}
	// "expose" is a trait-position lowering rule (D5), not a dispatchable handler:
	// it lowers into a terminal "ingress" or "httproute" trait for IngressHandler/
	// HTTPRouteHandler (registered above) to dispatch on the next fixpoint round.
	// It must not also appear in builtinTraitHandlers — RegisterTraitLowering
	// panics on that collision, which is the guard doing its job.
	// RegisterBuiltinTraitLowering (not RegisterTraitLowering) so EvaluateProfile
	// exempts "expose" from CapabilityDefinition schema application exactly like a
	// built-in TraitHandler is exempt.
	for _, r := range builtinTraitLoweringRules() {
		t.RegisterBuiltinTraitLowering(r)
	}
	// Every registered type is also known by its identity (`deployment.apps@v1`,
	// `webservice@v1`); a failure here is a defect in the built-in declarations,
	// which TestTypeIDs_* hold to.
	if err := registry.DeclareTypes(t); err != nil {
		panic(fmt.Sprintf("kurel: declaring the built-in type identities: %v", err))
	}
	return t
}

// rejectLayoutAugmenters walks the transform result and fails loudly if any
// component's config implements layout.LayoutAugmenter without also
// implementing oam.LayoutAugmentationCoverage returning true, i.e. one whose
// AugmentLayout adds resources its Generate output does not contain. The
// build's generation (oam.GenerateApplications) never constructs or walks a
// layout.ManifestLayout, so such resources would otherwise be silently
// dropped, leaving any reference to them in the generated objects dangling.
// No built-in component needs this today: the only built-in augmenter,
// helmtemplate, reports coverage. The guard stays fail-closed for a
// registered handler that does: a LayoutAugmenter that does not also
// implement LayoutAugmentationCoverage, or implements it but returns false, is
// rejected — only an explicit true (asserting that Generate's own output
// already covers everything AugmentLayout would add, as helmtemplate's hook
// partition does) is let through.
func rejectLayoutAugmenters(node *stack.Node) error {
	if node == nil {
		return nil
	}
	if node.Bundle != nil {
		if err := rejectLayoutAugmentersInBundle(node.Bundle); err != nil {
			return err
		}
	}
	for _, child := range node.Children {
		if err := rejectLayoutAugmenters(child); err != nil {
			return err
		}
	}
	return nil
}

// rejectLayoutAugmentersInBundle mirrors oam.GenerateApplications' traversal (a
// bundle's own applications, then its children) so every Application this build
// would actually generate is checked.
func rejectLayoutAugmentersInBundle(bundle *stack.Bundle) error {
	if bundle == nil {
		return nil
	}
	for _, app := range bundle.Applications {
		if _, ok := app.Config.(layout.LayoutAugmenter); !ok {
			continue
		}
		if cov, ok := app.Config.(oam.LayoutAugmentationCoverage); ok && cov.GenerateCoversAugmentLayout() {
			continue
		}
		return errors.Errorf(
			"kurel build: component %q needs layout-level resources that this build path cannot generate — kurel build does not walk a layout.ManifestLayout, so those resources would be silently missing from the output; switch the component to a mode that does not need one",
			app.Name)
	}
	for _, child := range bundle.Children {
		if err := rejectLayoutAugmentersInBundle(child); err != nil {
			return err
		}
	}
	return nil
}

// generatedObjects flattens the generated applications into the build's output
// order.
func generatedObjects(apps []oam.GeneratedApplication) []*client.Object {
	var objects []*client.Object
	for _, app := range apps {
		objects = append(objects, app.Objects...)
	}
	return objects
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
