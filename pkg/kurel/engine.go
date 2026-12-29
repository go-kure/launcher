package kurel

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"k8s.io/apimachinery/pkg/util/validation"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/model"
)

// Expansion is what a package and its values come to.
type Expansion struct {
	// Application is the expanded OAM Application, which Transform takes.
	Application *oam.Application
	// Warnings are what the package holds that its author should look at, sorted
	// by path. They fail nothing and quote no value.
	Warnings []Warning
	// Omitted says what the values took out of the package's NetworkPolicy rules,
	// a line each with the path: a peer whose component is switched off, and a
	// rule left with no peer. A line that two traits or two copies of a looped
	// entry share is listed once. It is no warning: nothing here needs the author.
	Omitted []string
}

// Warning is one remark on a package.
type Warning struct {
	// Path names what the warning is about, such as `inputs.database.size`; ""
	// for a line of the transform in a build report.
	Path string
	// Text says what is the matter with it.
	Text string
}

// unreadInput is the warning on a declared input that no expression reads
// (model.Package.UnreadInputs).
const unreadInput = "no expression of the package reads this input"

// Expand expands pkg into the Application named name in namespace, with values
// and profile as CheckValues holds them. It fills in neither name. t names the
// kinds the package may use, registered and declared as for a Transform; Expand
// asks it for the outputs of a component and builds no objects.
//
// Expand registers on t the types that the Model, Trait and ComponentDefinition
// documents of pkg declare, so give it a fresh transformer for each package. A
// second call on the same one, for a package that has such documents, is refused
// because the types are there already. An error of such a package can leave t
// with some of them registered. The hints of a definition are among the
// warnings, at the name of its type.
//
// The package's expressions are compiled before the values are read. Its locals
// and checks then run, every failing check reported, and its components, each
// after what it reads and otherwise in document order: a component that states no
// name takes "<name>-<id>", and each name must be a DNS-1123 subdomain that no
// other component has. The Application lists its components by id, those of one
// forEach in the order of the list, whatever the order of the document; the
// lines of Omitted follow that order. Each component holds the id of its entry
// (oam.Component.ID), which a build writes as the app.kubernetes.io/component
// label: a caller that copies the Application into types of its own loses it,
// and gets the component's name in the label. Its
// policies come last, with the ids of their rules turned
// into the component names, and after them, where a component reads another, a
// dependency policy that states those reads. A rule that would reverse a read is
// refused.
//
// A failed expression prints no value of an input and no content of a data file.
// Not held to that are the refusals of the output query of a component without
// forEach, by its kind or of a name, label or annotation, which can quote what a
// property holds, its property schema's refusal of a value outside an allowed
// set or a whole number outside the range, which can write the value, and a
// refusal of a read of an output, which can list the declared output keys, and
// those can hold a volume name (go-kure/launcher#2131).
func Expand(ctx context.Context, t *oam.Transformer, pkg *Package, name, namespace string, values Values, profile ProfileSource) (*Expansion, error) {
	got, err := expandPackage(ctx, t, pkg, name, namespace, values, profile)
	if err != nil {
		return nil, err
	}
	return &Expansion{Application: got.application, Warnings: got.warnings, Omitted: got.omitted}, nil
}

// expanded is what Expand gives, with what the values come to and, for each
// component of the application, the id of its entry.
type expanded struct {
	application *oam.Application
	ids         []string
	inputs      map[string]any
	warnings    []Warning
	omitted     []string
	questions   []PlatformQuestion
	features    []BuiltFeature
	decided     *model.Decisions
}

// sortByID puts components in the order of their ids, the elements of one
// forEach staying in the order of their list, so that the order of the document
// does not count.
func sortByID(components []oam.Component, ids []string) ([]oam.Component, []string) {
	order := make([]int, len(ids))
	for i := range order {
		order[i] = i
	}
	slices.SortStableFunc(order, func(a, b int) int { return strings.Compare(ids[a], ids[b]) })
	sorted, sortedIDs := make([]oam.Component, len(ids)), make([]string, len(ids))
	for i, from := range order {
		sorted[i], sortedIDs[i] = components[from], ids[from]
	}
	return sorted, sortedIDs
}

// compilePackage compiles the expressions of pkg, whose secrets are decls.
func compilePackage(pkg *Package, decls map[string]secretDecl) (*model.Package, error) {
	// A data file is text where its bytes are UTF-8, however it was written: two
	// packages of one digest expand alike (docs/kurel/design.md §9 item 7).
	text := make(map[string]bool, len(pkg.Files))
	for file, content := range pkg.Files {
		text[file] = utf8.Valid(content)
	}
	optional := make(map[string]bool, len(decls))
	for secret, decl := range decls {
		optional[secret] = decl.optional
	}
	compiled, err := model.CompilePackage(model.PackageDocument{
		Secrets:    optional,
		Files:      text,
		Name:       pkg.Metadata.Name,
		Version:    pkg.Metadata.Version,
		Inputs:     pkg.Spec.Inputs,
		Exclusive:  pkg.Spec.Exclusive,
		Locals:     pkg.Spec.Locals,
		Checks:     pkg.Spec.Checks,
		Components: pkg.Spec.Components,
	})
	if err != nil {
		return nil, pkg.placed(err)
	}
	return compiled, nil
}

func expandPackage(ctx context.Context, t *oam.Transformer, pkg *Package, name, namespace string, values Values, profile ProfileSource) (*expanded, error) {
	if t == nil {
		return nil, errors.New("expanding: no transformer")
	}
	if pkg == nil {
		return nil, errors.New("expanding: no package")
	}
	if len(validation.IsDNS1123Subdomain(name)) > 0 {
		return nil, errors.Errorf("expanding: name %q is not a valid DNS-1123 subdomain", name)
	}
	if len(validation.IsDNS1123Label(namespace)) > 0 {
		return nil, errors.Errorf("expanding: namespace %q is not a valid DNS-1123 label", namespace)
	}
	// The declarations are checked before the compile, in the words CheckValues
	// refuses them with.
	declared, err := checkPackageInputs(pkg)
	if err != nil {
		return nil, err
	}
	// The package's own types, before anything reads the type of a component.
	hints, err := registerDocuments(t, pkg)
	if err != nil {
		return nil, errors.Errorf("package %s: %w", pkg.Metadata.Name, err)
	}
	decls, err := packageSecrets(t, pkg)
	if err != nil {
		return nil, err
	}
	compiled, err := compilePackage(pkg, decls)
	if err != nil {
		return nil, err
	}
	policies, err := parsePolicies(t, pkg)
	if err != nil {
		return nil, pkg.placed(errors.Errorf("package %s: %w", pkg.Metadata.Name, err))
	}
	reads := compiled.Order()
	if err := checkPolicyOrder(policies, reads); err != nil {
		return nil, pkg.placed(errors.Errorf("package %s: %w", pkg.Metadata.Name, err))
	}
	if len(reads) > 0 {
		policies = append(policies, readPolicy(policies, reads))
	}
	resolved, err := resolveValues(ctx, t, pkg, values, profile)
	if err != nil {
		return nil, err
	}

	named, err := secretNames(name, resolved)
	if err != nil {
		return nil, errors.Errorf("package %s: %w", pkg.Metadata.Name, err)
	}

	used := map[string]bool{}
	platform := newAsked(newCluster(profile, resolved.facts))
	decided := &model.Decisions{}
	build := model.PackageBuild{Name: name, Namespace: namespace, Inputs: resolved.written, Files: pkg.Files, Platform: platform, Secrets: named, Decided: decided}
	components, ids, err := compiled.Expand(ctx, t, build, func(component string) (string, error) {
		// Neither refusal quotes the name: an input may have gone into it.
		if len(validation.IsDNS1123Subdomain(component)) > 0 {
			return "", errors.New("the component name is not a valid DNS-1123 subdomain")
		}
		if used[component] {
			return "", errors.New("the component name is that of an earlier component")
		}
		used[component] = true
		return component, nil
	})
	if err != nil {
		return nil, pkg.placed(err)
	}
	// Before the secrets and the peers, so that their lines follow this order too.
	components, ids = sortByID(components, ids)
	// Not wrapped: it is a refusal of the values, as resolveValues words one.
	if err := fillSecrets(t, components, resolved.decls, resolved.secrets, resolved.values); err != nil {
		return nil, err
	}

	names := map[string][]string{}
	for i, c := range components {
		names[ids[i]] = append(names[ids[i]], c.Name)
	}
	omitted, err := namedPeers(t, pkg, components, ids, names)
	if err != nil {
		return nil, pkg.placed(errors.Errorf("package %s: %w", pkg.Metadata.Name, err))
	}
	warnings := hints
	for _, path := range compiled.UnreadInputs() {
		warnings = append(warnings, Warning{Path: path, Text: unreadInput})
	}
	slices.SortStableFunc(warnings, func(a, b Warning) int { return strings.Compare(a.Path, b.Path) })
	return &expanded{decided: decided, ids: ids, inputs: resolved.inputs, warnings: warnings, omitted: omitted, questions: platform.list(), features: builtFeatures(declared, resolved), application: &oam.Application{
		APIVersion: oam.SupportedAPIVersion,
		Kind:       "Application",
		Metadata:   oam.Metadata{Name: name, Namespace: namespace},
		Spec:       oam.ApplicationSpec{Components: components, Policies: namedPolicies(policies, names)},
	}}, nil
}

// dependencyType is the one Policy Kind a package takes.
const dependencyType = "dependency"

// packagePolicy is a dependency policy of a package, its rules naming ids.
type packagePolicy struct {
	name, typ string
	rules     []dependencyRule
}

type dependencyRule struct {
	component string
	dependsOn []string
}

// parsePolicies reads spec.policies: each is a dependency policy whose rules name
// the ids of spec.components.
func parsePolicies(t *oam.Transformer, pkg *Package) ([]packagePolicy, error) {
	ids := map[string]bool{}
	for _, c := range pkg.Spec.Components {
		ids[c.ID] = true
	}
	var policies []packagePolicy
	names := map[string]bool{}
	for i, p := range pkg.Spec.Policies {
		at := indexed("spec.policies", i)
		// The names of an Application's policies, which a Transform does not check.
		switch {
		case p.Name == "":
			return nil, fieldErrorf(at+".name", "is required")
		case len(validation.IsDNS1123Subdomain(p.Name)) > 0:
			return nil, fieldErrorf(at+".name", "%q is not a valid DNS-1123 subdomain", p.Name)
		case names[p.Name]:
			return nil, fieldErrorf(at+".name", "%q is used twice", p.Name)
		}
		names[p.Name] = true
		if !isDependency(t, p.Type) {
			return nil, fieldErrorf(at+".type", "%q is not supported in a package, only %q", p.Type, dependencyType)
		}
		policy := packagePolicy{name: p.Name, typ: p.Type}
		rules, ok := p.Properties["rules"].([]any)
		if !ok || len(rules) == 0 || len(p.Properties) != 1 {
			return nil, fieldErrorf(at+".properties", "want the one property rules, a list of {component, dependsOn}")
		}
		for j, r := range rules {
			at := indexed(at+".properties.rules", j)
			rule, ok := r.(map[string]any)
			component, isText := rule["component"].(string)
			dependsOn, isList := rule["dependsOn"].([]any)
			if !ok || !isText || !isList || len(dependsOn) == 0 || len(rule) != 2 {
				return nil, fieldErrorf(at, "want a component and a list dependsOn")
			}
			if !ids[component] {
				return nil, fieldErrorf(at+".component", "%q is no id of spec.components", component)
			}
			parsed := dependencyRule{component: component}
			for k, d := range dependsOn {
				at := indexed(at+".dependsOn", k)
				dep, ok := d.(string)
				switch {
				case !ok:
					return nil, fieldErrorf(at, "want a component id")
				case !ids[dep]:
					return nil, fieldErrorf(at, "%q is no id of spec.components", dep)
				case dep == component:
					return nil, fieldErrorf(at, "%q cannot depend on itself", dep)
				}
				parsed.dependsOn = append(parsed.dependsOn, dep)
			}
			policy.rules = append(policy.rules, parsed)
		}
		policies = append(policies, policy)
	}
	return policies, nil
}

// indexed is the path of element i of the list at path.
func indexed(path string, i int) string { return fmt.Sprintf("%s[%d]", path, i) }

// isDependency tells whether typ names the dependency policy, short or as an
// identity t declares.
func isDependency(t *oam.Transformer, typ string) bool {
	if typ == dependencyType {
		return true
	}
	got, err := t.ResolvePolicyType(typ)
	if err != nil {
		return false
	}
	want, err := t.ResolvePolicyType(dependencyType)
	return err == nil && got == want
}

// namedPolicies turns the ids of the rules into the names of the components that
// entries gave: an id of a looped entry stands for each of them, and one that gave
// none is left out, with a rule or a policy that is left with nothing.
func namedPolicies(policies []packagePolicy, names map[string][]string) []oam.ApplicationPolicy {
	var out []oam.ApplicationPolicy
	for _, p := range policies {
		var rules []any
		for _, r := range p.rules {
			var dependsOn []any
			for _, id := range r.dependsOn {
				for _, name := range names[id] {
					dependsOn = append(dependsOn, name)
				}
			}
			if len(dependsOn) == 0 {
				continue
			}
			for _, name := range names[r.component] {
				rules = append(rules, map[string]any{"component": name, "dependsOn": dependsOn})
			}
		}
		if len(rules) > 0 {
			out = append(out, oam.ApplicationPolicy{Name: p.name, Type: p.typ, Properties: map[string]any{"rules": rules}})
		}
	}
	return out
}
