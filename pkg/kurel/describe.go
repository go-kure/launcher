package kurel

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"strconv"
	"strings"

	"k8s.io/apimachinery/pkg/util/validation"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin/registry"
	"github.com/go-kure/launcher/pkg/oam/model"
	"github.com/go-kure/launcher/pkg/oam/shipped"
)

// DescribeInput is what Describe reads.
type DescribeInput struct {
	Package *Package
	// Name and Namespace are those of the application, used in the names of
	// secrets and in store keys. An empty one is written as {name} or
	// {namespace}; neither changes anything else.
	Name, Namespace string
	// Profile is the cluster to answer for. A nil Profile.Profile is no cluster:
	// Describe then chooses no class and answers no question, unlike Build, to
	// which it is the empty profile.
	Profile ProfileSource
}

// Description is what a package can do, without values.
type Description struct {
	// PackageName, PackageVersion and Text are the package's name, version and
	// description; Text is "" where it has none.
	PackageName, PackageVersion, Text string
	// Profile is the name of the profile source, "" without a profile.
	Profile string
	// Inputs are the inputs as the package declares them, a copy. A feature's
	// default state is its EnabledByDefault.
	Inputs map[string]oam.PropertySchema
	// Exclusive are the groups of inputs of which one may be set.
	Exclusive []oam.ExclusiveGroup
	// Images are the images that the defaults of the image inputs give. An image
	// input without a default is in Inputs only.
	Images []Image
	// Classes are the inputs of type class, by path, and then the class
	// properties of the components and their traits, in the order of the
	// package.
	Classes []ClassUse
	// Conditions are the entries and traits that a `when` or a forEach decides.
	Conditions []Condition
	// Secrets are the secrets that the package declares, by name.
	Secrets []DescribedSecret
	// Questions are what the expressions of the package can ask the platform,
	// those behind a condition included.
	Questions []DescribedQuestion
	// Sources are the documents of the package, by kind and then name.
	Sources []Source
	// Warnings are the lines about the package's own documents.
	Warnings []Warning
}

// ClassUse is one place that takes a class alias: an input of type class, or a
// class property of a component or a trait. A property that its type declares and
// the package does not write is one, where the object that holds it is there.
type ClassUse struct {
	// Input is the path of the class input; "" for a property.
	Input string
	// Component is the id of the entry of spec.components; "" for an input.
	Component string
	// Trait is the trait's type as written; "" for a property of the component
	// itself and for an input.
	Trait string
	// Property is the path of the property below `properties`; "" for an input.
	Property string
	// Kinds are the class types the place takes.
	Kinds []string
	// Written is the text of the property, or the default of an input; "" where
	// there is none.
	Written string
	// Aliases are the aliases it can come to: none where it is not written. A
	// condition is not judged, so an alias that can never be taken can be among
	// them.
	Aliases []string
	// Bounded is false for an expression whose result is not read from its
	// shape. Aliases is then every alias the place takes.
	Bounded bool
	// MayBeUnset says that it can be left without an alias, so that the
	// cluster's default class is taken. Where Bounded is false it is true unless
	// the property is required.
	MayBeUnset bool
	// Choices are, with a profile, what each alias gets, and then what no alias
	// gets where MayBeUnset. It is nil without a profile.
	Choices []ClassChoice
}

// ClassChoice is what one alias gets on the cluster of the profile.
type ClassChoice struct {
	// Alias is the alias; "" for none written.
	Alias string
	// Class and Kind name the class taken; both are "" where the profile has
	// none to give.
	Class, Kind string
	// How says why that class is taken; "" where Refusal is set for the alias.
	How oam.ClassHow
	// Refusal is why a build refuses this choice; "" where it does not.
	Refusal string
	// Hosts are the host names the class of a route accepts; nil where it states
	// none.
	Hosts []string
	// CertificateZones are, for an `expose` trait on an Ingress, the zones of the
	// ClusterIssuer that signs for it; nil where none signs.
	CertificateZones []string
}

// Condition says what decides whether an entry or a trait is there.
type Condition struct {
	// Component is the id of the entry, and Trait the trait's type as written,
	// "" for the entry itself.
	Component, Trait string
	// When is the condition as written, "" for none.
	When string
	// ForEach is the list as written that makes one of the entry for each
	// element, "" for none.
	ForEach string
}

// DescribedSecret is one secret of a package, as a build of every trait that
// declares it would list it. A key that an expression names is not in Keys.
type DescribedSecret struct {
	oam.RequiredSecret
	// ComputedKeys says that a key is an expression, so that only a build knows
	// every key.
	ComputedKeys bool
	// Uses are the traits that declare the secret. When is the trait's, or else
	// its entry's; where both have one, Conditions lists both.
	Uses []Condition
	// Refusal is why a build finds no store for the secret; "" where it does.
	Refusal string
}

// DescribedQuestion is one question an expression can ask the platform.
type DescribedQuestion struct {
	// Function is hasAPI, hasClass, domain or fact, as in platform.<function>.
	Function string
	// Args are what the question names, as PlatformQuestion.Args.
	Args []string
	// Input is the class input that gives the alias of a domain, "" where the
	// expression names it.
	Input string
	// HasDefault says that every call of the question gives a default.
	HasDefault bool
	// Answer is, with a profile, what the platform says; nil without one.
	Answer *PlatformQuestion
	// Refusal is why the platform cannot answer; "" where it can.
	Refusal string
}

// Source is one document of a package.
type Source struct {
	Kind, Name string
	// File is the path of the file that holds it.
	File string
}

const (
	issuerClassKind = "cert-manager.io/v1/ClusterIssuer"
	storeClassKind  = "external-secrets.io/v1/ClusterSecretStore"
	ingressClass    = "networking.k8s.io/v1/IngressClass"
	exposeKindName  = "expose." + registry.LauncherDomain
)

// Describe says what a loaded package can do: its inputs, the classes it can ask
// for, its secrets and what it asks the platform. It takes no values and runs no
// expression, so it can describe a package that no build of a given cluster
// accepts. It uses the built-in handlers and the shipped types, as Build does,
// reads no file and fetches nothing. It does not check the policies or the
// examples.
func Describe(ctx context.Context, in DescribeInput) (*Description, error) {
	if err := ctx.Err(); err != nil {
		return nil, errors.Wrap(err, "describing")
	}
	pkg := in.Package
	if pkg == nil {
		return nil, errors.New("describing: no package")
	}
	if in.Name != "" && len(validation.IsDNS1123Subdomain(in.Name)) > 0 {
		return nil, errors.Errorf("describing: name %q is not a valid DNS-1123 subdomain", in.Name)
	}
	if in.Namespace != "" && len(validation.IsDNS1123Label(in.Namespace)) > 0 {
		return nil, errors.Errorf("describing: namespace %q is not a valid DNS-1123 label", in.Namespace)
	}
	declared, err := checkPackageInputs(pkg)
	if err != nil {
		return nil, err
	}
	d := &describer{in: in, t: NewBuiltinTransformer(), inputs: map[string]oam.PropertySchema{}}
	if _, err := shipped.Load(d.t); err != nil {
		return nil, errors.Wrap(err, "loading the shipped types")
	}
	warnings, err := registerDocuments(d.t, pkg)
	if err != nil {
		return nil, errors.Errorf("package %s: %w", pkg.Metadata.Name, err)
	}
	if err := ambiguousSecretTrait(d.t, pkg); err != nil {
		return nil, err
	}
	decls, err := packageSecrets(d.t, pkg)
	if err != nil {
		return nil, err
	}
	if d.compiled, err = compilePackage(pkg, decls); err != nil {
		return nil, err
	}
	d.classInputs("", pkg.Spec.Inputs)

	out := &Description{
		PackageName:    pkg.Metadata.Name,
		PackageVersion: pkg.Metadata.Version,
		Text:           pkg.Metadata.Description,
		Inputs:         maps.Clone(pkg.Spec.Inputs),
		Exclusive:      slices.Clone(pkg.Spec.Exclusive),
		Conditions:     conditions(pkg),
		Warnings:       warnings,
	}
	for name, schema := range out.Inputs {
		out.Inputs[name] = schema.Clone()
	}
	for i := range out.Exclusive {
		out.Exclusive[i].Keys = slices.Clone(out.Exclusive[i].Keys)
	}
	if in.Profile.Profile != nil {
		out.Profile = in.Profile.Name
	}
	defaults := map[string]any{}
	for name := range imageDefaults(pkg) {
		if value, ok := declared[name].Default.(map[string]any); ok {
			defaults[name] = value
		}
	}
	out.Images = inputImages(pkg, defaults).sorted()
	if out.Classes, err = d.classes(); err != nil {
		return nil, err
	}
	if out.Secrets, err = d.secrets(decls); err != nil {
		return nil, err
	}
	if out.Questions, err = d.questions(); err != nil {
		return nil, err
	}
	for _, doc := range pkg.documents {
		out.Sources = append(out.Sources, Source{Kind: doc.kind, Name: doc.name, File: doc.path})
	}
	return out, nil
}

// describer holds what the parts of one description read.
type describer struct {
	in       DescribeInput
	t        *oam.Transformer
	compiled *model.Package
	// inputs are the declarations of type class by their path, at any depth of
	// an object input.
	inputs map[string]oam.PropertySchema
}

func (d *describer) classInputs(prefix string, schemas map[string]oam.PropertySchema) {
	for name, s := range schemas {
		if s.Type == oam.PropertyTypeClass {
			d.inputs[prefix+name] = s
		} else if s.Type == oam.PropertyTypeObject {
			d.classInputs(prefix+name+".", s.Properties)
		}
	}
}

// conditions are the entries and traits of pkg that are not always there.
func conditions(pkg *Package) []Condition {
	var out []Condition
	for _, c := range pkg.Spec.Components {
		if c.When != "" || c.ForEach != nil {
			out = append(out, Condition{Component: c.ID, When: c.When, ForEach: listOf(c)})
		}
		for _, trait := range c.Traits {
			if trait.When != "" {
				out = append(out, Condition{Component: c.ID, Trait: trait.Type, When: trait.When})
			}
		}
	}
	return out
}

func listOf(c model.Component) string {
	if c.ForEach == nil {
		return ""
	}
	return c.ForEach.In
}

func (d *describer) classes() ([]ClassUse, error) {
	var out []ClassUse
	for _, path := range slices.Sorted(maps.Keys(d.inputs)) {
		s := d.inputs[path]
		aliases, err := oam.ClassSchemaAliases(s)
		if err != nil {
			return nil, errors.Errorf("spec.inputs.%s: %w", path, err)
		}
		written, _ := s.Default.(string)
		use := ClassUse{Input: path, Kinds: slices.Clone(s.Of), Written: written, Aliases: aliases, Bounded: true, MayBeUnset: unsettable(s)}
		d.choose(&use, false)
		out = append(out, use)
	}
	for i, c := range d.in.Package.Spec.Components {
		at := indexed("spec.components", i)
		w := classWalk{d: d, component: c.ID, base: at + ".properties"}
		if err := w.node("", oam.PropertySchema{Type: oam.PropertyTypeObject, Properties: componentSchema(d.t, c.Type)}, c.Properties); err != nil {
			return nil, err
		}
		out = append(out, w.uses...)
		for j, trait := range c.Traits {
			w := classWalk{d: d, component: c.ID, trait: trait.Type, traitProperties: trait.Properties, base: indexed(at+".traits", j) + ".properties"}
			if id, err := d.t.ResolveTraitType(trait.Type); err == nil {
				w.expose = id.Name == exposeKindName
			}
			if err := w.node("", oam.PropertySchema{Type: oam.PropertyTypeObject, Properties: d.t.TraitPropertySchema(trait.Type)}, trait.Properties); err != nil {
				return nil, err
			}
			out = append(out, w.uses...)
		}
	}
	return out, nil
}

// unsettable tells whether an input declared as s can be without a value.
func unsettable(s oam.PropertySchema) bool { return s.Default == nil && !s.Required }

// componentSchema is the property schema of the component type ref, nil where it
// declares none.
func componentSchema(t *oam.Transformer, ref string) map[string]oam.PropertySchema {
	if h, ok := t.ComponentHandlerFor(ref); ok {
		if p, ok := h.(oam.PropertySchemaProvider); ok {
			return oam.BuildSchema(p)
		}
	}
	if r, ok := t.ComponentLoweringRuleFor(ref); ok {
		if p, ok := r.(oam.PropertySchemaProvider); ok {
			return oam.BuildSchema(p)
		}
	}
	return nil
}

// classWalk collects the class properties of one component or trait.
type classWalk struct {
	d                *describer
	component, trait string
	traitProperties  map[string]any
	expose           bool
	// base is the path of `properties`, as the compiler writes it.
	base string
	uses []ClassUse
}

// node walks v, written at path below `properties`, where the schema s holds.
func (w *classWalk) node(path string, s oam.PropertySchema, v any) error {
	if s.Type == oam.PropertyTypeClass {
		return w.use(path, s, v)
	}
	switch x := v.(type) {
	case map[string]any:
		keys := slices.Collect(maps.Keys(x))
		for key, child := range s.Properties {
			if _, written := x[key]; !written && child.Type == oam.PropertyTypeClass {
				keys = append(keys, key)
			}
		}
		slices.Sort(keys)
		for _, key := range keys {
			child, ok := s.Properties[key]
			if !ok && s.AdditionalPropertiesSchema != nil {
				child = *s.AdditionalPropertiesSchema
			}
			if err := w.node(strings.TrimPrefix(path+"."+key, "."), child, x[key]); err != nil {
				return err
			}
		}
	case []any:
		if s.Items == nil {
			return nil
		}
		for i, e := range x {
			if err := w.node(path+"["+strconv.Itoa(i)+"]", *s.Items, e); err != nil {
				return err
			}
		}
	}
	return nil
}

// use records the class property at path, declared as s, that holds v.
func (w *classWalk) use(path string, s oam.PropertySchema, v any) error {
	use := ClassUse{Component: w.component, Trait: w.trait, Property: path, Bounded: true}
	if w.trait != "" {
		// A narrowing property that an expression writes narrows nothing here.
		written := maps.Clone(w.traitProperties)
		maps.DeleteFunc(written, func(_ string, value any) bool { return isExpression(value) })
		kinds, err := w.d.t.TraitClassTypes(w.trait, path, written)
		if err != nil {
			return errors.Errorf("package %s: component id %s: %w", w.d.in.Package.Metadata.Name, w.component, err)
		}
		if kinds != nil {
			s.Of = kinds
		}
	}
	all, err := oam.ClassSchemaAliases(s)
	if err != nil {
		return errors.Errorf("package %s: component id %s: %s: %w", w.d.in.Package.Metadata.Name, w.component, path, err)
	}
	use.Kinds = slices.Clone(s.Of)
	switch text := v.(type) {
	case nil:
		use.MayBeUnset = !s.Required
	case string:
		use.Written = text
		if !isExpression(text) {
			use.Aliases = []string{text}
			break
		}
		values, inputs, bounded := w.d.compiled.Possible(w.base + "." + path)
		if !bounded {
			use.Aliases, use.Bounded, use.MayBeUnset = all, false, !s.Required
			break
		}
		use.Aliases = values
		for _, input := range inputs {
			declared := w.d.compiled.InputSchema(input)
			aliases, err := oam.ClassSchemaAliases(declared)
			if err != nil {
				return errors.Errorf("spec.inputs.%s: %w", input, err)
			}
			for _, alias := range aliases {
				if !slices.Contains(use.Aliases, alias) {
					use.Aliases = append(use.Aliases, alias)
				}
			}
			use.MayBeUnset = use.MayBeUnset || unsettable(declared)
		}
	default:
		// No class property takes it: a build refuses it.
		return nil
	}
	w.d.choose(&use, w.expose)
	w.uses = append(w.uses, use)
	return nil
}

func isExpression(v any) bool {
	text, ok := v.(string)
	return ok && strings.Contains(text, "${")
}

// choose fills use.Choices where there is a profile. expose says that the place
// is a property of an `expose` trait.
func (d *describer) choose(use *ClassUse, expose bool) {
	if d.in.Profile.Profile == nil {
		return
	}
	classes := d.in.Profile.Profile.Spec.Classes
	aliases := slices.Clone(use.Aliases)
	if use.MayBeUnset {
		aliases = append(aliases, "")
	}
	for _, alias := range aliases {
		choice := ClassChoice{Alias: alias}
		class, how, err := oam.ClassFor(classes, use.Kinds, alias)
		if err != nil {
			choice.Refusal = err.Error()
			use.Choices = append(use.Choices, choice)
			continue
		}
		choice.Class, choice.Kind, choice.How = class.Name, class.Type, how
		choice.Hosts = slices.Clone(class.Hostnames)
		if expose && class.Type == ingressClass && slices.ContainsFunc(classes, func(c oam.ClusterClass) bool { return c.Type == issuerClassKind }) {
			// As the trait asks for it: by the alias, else by the one alias the
			// class serves.
			asked := alias
			if asked == "" && len(class.Serves) == 1 {
				asked = class.Serves[0]
			}
			issuer, _, err := oam.ClassFor(classes, []string{issuerClassKind}, asked)
			if err != nil {
				choice.Refusal = err.Error()
			}
			choice.CertificateZones = slices.Clone(issuer.Zones)
		}
		use.Choices = append(use.Choices, choice)
	}
}

func (d *describer) secrets(decls map[string]secretDecl) ([]DescribedSecret, error) {
	namespace := cmp.Or(d.in.Namespace, "{namespace}")
	application := cmp.Or(d.in.Name, "{name}")
	var out []DescribedSecret
	for _, name := range slices.Sorted(maps.Keys(decls)) {
		secret := DescribedSecret{
			RequiredSecret: oam.RequiredSecret{Name: name, Optional: decls[name].optional, Namespace: namespace, SecretName: application + "-" + name},
			ComputedKeys:   decls[name].computed,
		}
		if d.in.Name != "" {
			generated, err := oam.GeneratedName(d.in.Name, name)
			if err != nil {
				return nil, errors.Errorf("%s.%s: %w", secretsKey, name, err)
			}
			secret.SecretName = generated
		}
		required := d.declarations(&secret)
		d.store(&secret, namespace, application)
		for _, key := range slices.Sorted(maps.Keys(required)) {
			entry := oam.RequiredSecretKey{Key: key, Required: required[key]}
			if secret.Store != "" {
				entry.Property = key
			}
			secret.Keys = append(secret.Keys, entry)
		}
		out = append(out, secret)
	}
	return out, nil
}

// declarations adds to secret what the traits of its name write, and returns its
// plain keys, each with whether one of them requires it.
func (d *describer) declarations(secret *DescribedSecret) map[string]bool {
	required := map[string]bool{}
	for _, c := range d.in.Package.Spec.Components {
		for _, trait := range c.Traits {
			if !isSecretTrait(d.t, trait.Type) || trait.Properties["name"] != secret.Name {
				continue
			}
			text, _ := trait.Properties["description"].(string)
			secret.Description = cmp.Or(secret.Description, text)
			secret.Uses = append(secret.Uses, Condition{Component: c.ID, Trait: trait.Type, When: cmp.Or(trait.When, c.When), ForEach: listOf(c)})
			entries, _ := trait.Properties["keys"].([]any)
			for _, entry := range entries {
				fields, _ := entry.(map[string]any)
				key, ok := fields["key"].(string)
				if !ok || isExpression(key) {
					continue
				}
				written, isBool := fields["required"].(bool)
				required[key] = required[key] || written || !isBool
			}
		}
	}
	return required
}

// store says where secret lives: in the default store of the profile, as a build
// finds it, and without a profile under the key a store with no pattern takes.
func (d *describer) store(secret *DescribedSecret, namespace, application string) {
	if d.in.Profile.Profile == nil {
		secret.RemoteKey = oam.ClusterClass{}.RemoteKey(namespace, application, secret.Name)
		return
	}
	var listed []string
	for _, class := range d.in.Profile.Profile.Spec.Classes {
		if class.Type != storeClassKind {
			continue
		}
		if class.Default {
			secret.Store, secret.RemoteKey = class.Name, class.RemoteKey(namespace, application, secret.Name)
			return
		}
		listed = append(listed, class.Name)
	}
	if len(listed) > 0 {
		secret.Refusal = "the Cluster Profile has no default ClusterSecretStore class: mark one `default: true`, or give secrets." +
			secret.Name + ".store (" + strings.Join(listed, ", ") + ")"
	}
}

func (d *describer) questions() ([]DescribedQuestion, error) {
	var out []DescribedQuestion
	for _, q := range d.compiled.Questions() {
		if q.Input == "" {
			out = append(out, DescribedQuestion{Function: q.Function, Args: q.Args, HasDefault: q.HasDefault})
			continue
		}
		s := d.compiled.InputSchema(q.Input)
		aliases, err := oam.ClassSchemaAliases(s)
		if err != nil {
			return nil, errors.Errorf("spec.inputs.%s: %w", q.Input, err)
		}
		if unsettable(s) {
			aliases = append(aliases, "")
		}
		for _, alias := range aliases {
			out = append(out, DescribedQuestion{Function: q.Function, Args: []string{alias}, Input: q.Input, HasDefault: q.HasDefault})
		}
	}
	if d.in.Profile.Profile == nil {
		return out, nil
	}
	facts, err := resolveFacts(&merged{tree: map[string]any{}}, d.in.Profile)
	if err != nil {
		return nil, err
	}
	platform := newCluster(d.in.Profile, facts)
	for i := range out {
		answer(&out[i], newAsked(platform))
	}
	return out, nil
}

// answer puts q to a, so that the answer is written as a build report writes it.
func answer(q *DescribedQuestion, a *asked) {
	switch q.Function {
	case "hasAPI":
		a.HasAPI(q.Args[0])
	case "hasClass":
		a.HasClass(q.Args[0], q.Args[1])
	case "domain":
		if _, _, err := a.Domain(q.Args[0]); err != nil {
			q.Refusal = err.Error()
		}
	case "fact":
		name := q.Args[0]
		if custom, ok := strings.CutPrefix(name, "custom/"); ok {
			name = "custom." + custom
		}
		a.Fact(name)
	}
	if list := a.list(); len(list) == 1 {
		q.Answer = &list[0]
	}
}
