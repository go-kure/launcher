package kurel

import (
	"cmp"
	"context"
	"slices"
	"strings"

	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/model"
	"github.com/go-kure/launcher/pkg/oam/shipped"
)

// BuildInput is what Build builds from. It holds no path and no flag: reading
// files and resolving flags is the caller's.
type BuildInput struct {
	Package *Package
	// Name is the application's name. Namespace "" is "default".
	Name, Namespace string
	Values          Values
	Profile         ProfileSource
	// Domain is the label and annotation domain of the output, "" kurel's.
	Domain string
}

// BuildResult is what a package build generated.
type BuildResult struct {
	// Objects are every generated object, in output order
	// (docs/kurel/design.md §9 item 6).
	Objects []*client.Object
	// YAML is Objects encoded; nil when there are none.
	YAML   []byte
	Report BuildReport
}

// BuildReport says what a build decided, as data. No field is a copy of the
// values given, but for whether a feature is on, the answer to a fact that
// they state, and what a condition read (ConditionRead): a boolean, a number,
// an `enum` value, a class alias or the answer to a platform question, which
// for `platform.domain` and `platform.fact` is a text, and no other text. A
// secret given as a number or a boolean is shown there. A field
// that the package writes from an input can include that input's value: a name,
// a secret's description, a class alias, a warning that quotes a property.
// The When and ForEach of an entry are its expressions as the package writes
// them, so a value written into one of those is in the report. A fact is listed
// as stated, so it is no place for a secret.
type BuildReport struct {
	PackageName, PackageVersion string
	// Profile is the name of the profile source.
	Profile         string
	Name, Namespace string
	// NamespaceDefaulted says the input named no namespace.
	NamespaceDefaulted bool
	// ValueSources names the values files and then the paths set, never a value.
	ValueSources []string
	// Features are the features of the package by name, each on or off. A
	// model's own features are not among them.
	Features []BuiltFeature
	// Components are the components of the application by id, those of one
	// forEach in list order. The objects come in their own order.
	Components []BuiltComponent
	// NotBuilt are the entries of the package that gave no component, by id.
	NotBuilt []SkippedComponent
	// Checks are the checks of the package, in document order. All of them
	// held: a build with one that does not gives no report. The checks inside the
	// package's own Model and Trait documents are not among them.
	Checks []PassedCheck
	// Classes is the class each class property got.
	Classes []oam.ClassResolution
	// Questions are what the expressions asked the platform, each once, by
	// function and then by what they named. A question that no expression ran to,
	// such as one behind a condition that was false, is not listed.
	Questions []PlatformQuestion
	// Objects are the objects as they are applied, in output order: the members
	// of a list envelope, such as a `kind: List`, and not the envelope.
	Objects []BuiltObject
	// APIs are the distinct apiVersion and kind of Objects, sorted. They are
	// read from the objects, not from what the types declare they may need.
	APIs []string
	// Hosts are the host names the routes answer on, by component
	// (oam.PolicyResult.Hosts).
	Hosts []oam.RouteHost
	// Secrets are the Secrets or store keys to fill, each with the components
	// that declare it.
	Secrets []oam.RequiredSecret
	// UnrestartedSecrets are the Secrets whose change restarts no pod of a
	// workload that reads them, and every `secret` trait's Secret that the build
	// does not write or does not hash (oam.RestartReport). A ConfigMap or Secret
	// the build writes, a service account token Secret excepted, restarts its Deployments,
	// StatefulSets and DaemonSets instead: each carries a `checksum/` annotation
	// on its pod template. An `OnDelete` one gets it and keeps its pods, so its
	// Secrets are listed too.
	UnrestartedSecrets []oam.UnrestartedSecret
	// ReadsEachRun are the Jobs and CronJobs that read a ConfigMap or Secret.
	ReadsEachRun []oam.WorkloadRef
	// OmittedNetworkPolicies are the generated policies left out.
	OmittedNetworkPolicies []oam.OmittedNetworkPolicy
	// OmittedPeers says what the values took out of the NetworkPolicy rules
	// (Expansion.Omitted).
	OmittedPeers []string
	// Warnings are the unread inputs and the lines of the transform, sorted by
	// path and then text.
	Warnings []Warning
}

// BuiltComponent is one component of the built application.
type BuiltComponent struct {
	ID, Name, Type string
	// When and ForEach are the condition and the list the entry declares, "" for
	// none, and Reads is what they read.
	When, ForEach string
	Reads         []ConditionRead
	// Traits are the traits of the entry that have a `when`, those left out too.
	Traits []BuiltTrait
}

// The record of what decided a build, as pkg/oam/model makes it.
type (
	// ConditionRead is one thing a condition read, and how it prints.
	ConditionRead = model.ConditionRead
	// BuiltTrait is a trait with a `when`, added or left out.
	BuiltTrait = model.DecidedTrait
	// PassedCheck is a check of the package that held.
	PassedCheck = model.PassedCheck
)

// BuiltFeature is a feature of the package and who decided whether it is on:
// Source is the values file or the `--set` path that wrote its `enabled`, else
// "default".
type BuiltFeature struct {
	Name   string
	On     bool
	Source string
}

// BuiltObject is one object as it is applied.
type BuiltObject struct{ APIVersion, Kind, Name string }

// SkippedComponent is an entry of the package that gave no component, with the
// condition and the list it declares and what they read.
type SkippedComponent struct {
	ID, When, ForEach string
	Reads             []ConditionRead
}

// Build expands a package and builds it as a package build: what `kurel build`
// writes for it, with a report of what was decided. It uses the built-in
// handlers and the shipped types, and no others; a caller with its own kinds
// uses Expand and its own pipeline.
//
// The same input gives the same bytes, with one exception: the YAML library does
// not order all keys that hold digits consistently, such as x001, x00a and x01,
// or two keys with digit runs of 19 digits or more. Where one mapping of an
// object, such as the data of a ConfigMap or the annotations of a workload, has
// such keys, they can be written in another order (go-kure/launcher#2131).
//
// Build reads no config file and fetches nothing. A model render has a
// wall-clock limit, and a cronjob with a timeZone is checked against the host's
// time zone database: either can fail a build on one host, neither changes the
// bytes of one that passes. The output holds the values that the package or the
// inputs give a `secret` component or an s3-access credential.
//
// ctx stops the expansion and the transform as Expand and
// TransformContext.Cancellation do. An error gives no result. A refusal after
// the expansion can quote what a property holds (go-kure/launcher#2131).
func Build(ctx context.Context, in BuildInput) (*BuildResult, error) {
	namespace := cmp.Or(in.Namespace, "default")
	domain := cmp.Or(in.Domain, kurelDomain)
	// Each expansion takes a transformer of its own: a package's types are
	// registered on it once.
	var t *oam.Transformer
	var warnings []Warning
	expand := func(pkg *Package) (*expanded, error) {
		t = NewBuiltinTransformer()
		if _, err := shipped.Load(t); err != nil {
			return nil, errors.Wrap(err, "loading the shipped types")
		}
		t.SetWarningHandler(func(line string) { warnings = append(warnings, Warning{Text: line}) })
		return expandPackage(ctx, t, pkg, in.Name, namespace, in.Values, in.Profile)
	}
	var before expansionFound
	got, err := expand(in.Package)
	if err != nil {
		first := err
		before, got = expansionRefusals(in.Package, in.Name, first, func() []model.ComponentOrder { return readsOf(t, in.Package) },
			func(typ, path string) bool { return ruled(t, false, typ, path) }, expand)
		// A caller that stopped meanwhile gets that, not a part of a list.
		if err := stoppedError(ctx, first); err != nil {
			return nil, err
		}
		switch {
		case len(before.found) == 0:
			// A refusal of a part of the package: what follows it was not checked.
			var field *model.FieldError
			if errors.As(first, &field) && strings.HasPrefix(field.Path, "spec.") {
				return nil, listed([]error{first}, true)
			}
			return nil, first
		case got == nil:
			return nil, before.err()
		}
	}

	var profile oam.ClusterProfileSpec
	if in.Profile.Profile != nil {
		profile = in.Profile.Profile.Spec
	}
	metadata := in.Package.Metadata
	from := builtFrom{t: t, pkg: in.Package, app: got.application, ids: got.ids}
	subject := "package " + metadata.Name
	run := func(app *oam.Application) ([]oam.GeneratedApplication, *oam.PolicyResult, error) {
		return runPipeline(t, app, subject, from.placed, profile, oam.TransformContext{
			Cancellation:    ctx,
			Namespace:       namespace,
			Domain:          domain,
			PackageName:     metadata.Name,
			AppVersion:      metadata.Version,
			PackageBuild:    true,
			NetworkPolicies: profile.NetworkPolicies,
		})
	}
	var apps []oam.GeneratedApplication
	var result *oam.PolicyResult
	var refused error
	if len(before.found) == 0 {
		if err := refuseTier(got.application, domain); err != nil {
			return nil, listed([]error{err}, true)
		}
		apps, result, refused = run(got.application)
	}
	if refused != nil || len(before.found) > 0 {
		check := func(app *oam.Application) error {
			_, _, err := checkAuthored(t, app, subject, from.of(app).placed, profile)
			return err
		}
		build := func(app *oam.Application) error {
			_, _, err := run(app)
			return err
		}
		all := buildRefusals(from, before, refused, check, build)
		// A caller that stopped meanwhile gets that, not a part of a list.
		if err := stoppedError(ctx, refused); err != nil {
			return nil, err
		}
		return nil, all
	}
	if err := t.CheckPackageObjects(apps, namespace, profile); err != nil {
		return nil, err
	}
	// It changes the objects, so it runs after the checks and before the encoding.
	restart, err := oam.SetRestartChecksums(apps, result.Secrets)
	if err != nil {
		return nil, err
	}
	objects, yaml, err := encodeObjects(apps)
	if err != nil {
		return nil, err
	}
	// Generation takes no context: a caller that stopped meanwhile gets no result.
	if err := ctx.Err(); err != nil {
		return nil, errors.Wrap(err, "package build stopped")
	}

	warnings = append(warnings, got.warnings...)
	slices.SortFunc(warnings, func(a, b Warning) int {
		return cmp.Or(strings.Compare(a.Path, b.Path), strings.Compare(a.Text, b.Text))
	})
	applied := builtObjects(objects)
	report := BuildReport{
		PackageName:            metadata.Name,
		PackageVersion:         metadata.Version,
		Profile:                in.Profile.Name,
		Name:                   in.Name,
		Namespace:              namespace,
		NamespaceDefaulted:     in.Namespace == "",
		ValueSources:           valueSources(in.Values),
		Features:               got.features,
		NotBuilt:               notBuilt(in.Package.Spec.Components, got.ids),
		Checks:                 got.decided.Checks,
		Classes:                result.Classes,
		Questions:              got.questions,
		Objects:                applied,
		APIs:                   apiKinds(applied),
		Hosts:                  result.Hosts,
		Secrets:                result.Secrets,
		UnrestartedSecrets:     restart.UnrestartedSecrets,
		ReadsEachRun:           restart.ReadsEachRun,
		OmittedNetworkPolicies: result.OmittedNetworkPolicies,
		OmittedPeers:           got.omitted,
		Warnings:               warnings,
	}
	// A component by its name, and an entry that gave none by its id.
	decided := map[string]model.DecidedComponent{}
	skipped := map[string][]ConditionRead{}
	for _, d := range got.decided.Components {
		if d.Name == "" {
			skipped[d.ID] = d.Reads
			continue
		}
		decided[d.Name] = d
	}
	for i := range report.NotBuilt {
		report.NotBuilt[i].Reads = skipped[report.NotBuilt[i].ID]
	}
	for i, c := range got.application.Spec.Components {
		declared := entryConditions(in.Package.Spec.Components, got.ids[i])
		d := decided[c.Name]
		report.Components = append(report.Components, BuiltComponent{
			ID: got.ids[i], Name: c.Name, Type: c.Type, When: declared.When, ForEach: declared.ForEach,
			Reads: d.Reads, Traits: d.Traits,
		})
	}
	return &BuildResult{Objects: objects, YAML: yaml, Report: report}, nil
}

// stoppedError is nil while ctx is not done. After that it is first where that
// already says so, and else the stop: the rounds that list refusals were cut.
func stoppedError(ctx context.Context, first error) error {
	err := ctx.Err()
	switch {
	case err == nil:
		return nil
	case errors.Is(first, err):
		return first
	}
	return errors.Wrap(err, "package build stopped")
}

// readsOf are the reads between the entries of pkg, whose types are registered
// on t; nil where they cannot be told.
func readsOf(t *oam.Transformer, pkg *Package) []model.ComponentOrder {
	decls, err := packageSecrets(t, pkg)
	if err != nil {
		return nil
	}
	compiled, err := compilePackage(pkg, decls)
	if err != nil {
		return nil
	}
	return compiled.Order()
}

// refuseTier refuses the tier annotation on the expanded components: a package
// orders its components by what they read and declare. The transform's own
// refusal reads the lowered document, which no longer carries the annotation of
// a component a model expands.
func refuseTier(app *oam.Application, domain string) error {
	key := oam.TierAnnotationKey(domain)
	for _, c := range app.Spec.Components {
		if _, set := c.Annotations[key]; set {
			return errors.Errorf("component %q: the annotation %q is refused in a package build: a package orders its components by what they read and declare, not by a tier", c.Name, key)
		}
	}
	return nil
}

func valueSources(values Values) []string {
	var out []string
	for _, f := range values.Files {
		out = append(out, f.Name)
	}
	for _, entry := range values.Set {
		path, _, _ := strings.Cut(entry, "=")
		out = append(out, setPrefix+path)
	}
	return out
}

func notBuilt(declared []model.Component, built []string) []SkippedComponent {
	var out []SkippedComponent
	for _, c := range declared {
		if slices.Contains(built, c.ID) {
			continue
		}
		out = append(out, entryConditions(declared, c.ID))
	}
	slices.SortFunc(out, func(a, b SkippedComponent) int { return strings.Compare(a.ID, b.ID) })
	return out
}

// entryConditions is what the entry id of declared says about being built.
func entryConditions(declared []model.Component, id string) SkippedComponent {
	out := SkippedComponent{ID: id}
	for _, c := range declared {
		if c.ID != id {
			continue
		}
		out.When = c.When
		if c.ForEach != nil {
			out.ForEach = c.ForEach.In
		}
	}
	return out
}

func builtObjects(objects []*client.Object) []BuiltObject {
	var out []BuiltObject
	for _, o := range objects {
		for _, applied := range oam.AppliedObjects(*o) {
			apiVersion, kind := applied.GetObjectKind().GroupVersionKind().ToAPIVersionAndKind()
			out = append(out, BuiltObject{APIVersion: apiVersion, Kind: kind, Name: applied.GetName()})
		}
	}
	return out
}

func apiKinds(objects []BuiltObject) []string {
	var out []string
	for _, o := range objects {
		out = append(out, o.APIVersion+"/"+o.Kind)
	}
	slices.Sort(out)
	return slices.Compact(out)
}
