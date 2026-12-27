package model

import (
	"context"
	"maps"
	"slices"
	"strconv"
	"strings"

	"cel.dev/cel-go/cel"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam"
)

// This file compiles and expands the expressions of a package document
// (go-kure/launcher#2071). A package's scope is that of a model with another
// `self`: self.name is the name of the application, and self.namespace,
// self.package.name and self.package.version name the build and the package.

// PackageDocument is the part of a package document that holds expressions, with
// the metadata that names it.
type PackageDocument struct {
	Name, Version string
	Inputs        map[string]oam.PropertySchema
	Exclusive     []oam.ExclusiveGroup
	Locals        []Local
	Checks        []Check
	Components    []Component
	// Files names every data file of the package by its path, and says whether
	// it is text, which it is where its bytes are UTF-8. An expression reads one
	// as files['<path>'], which needs text, or filesBase64['<path>'].
	Files map[string]bool
	// Secrets names every secret the package declares, and says whether it is
	// optional. An expression reads the name of its Secret as
	// secrets.<name>.name, which is null for an optional one with no name.
	Secrets map[string]bool
}

// Package is a compiled package document. It is safe for concurrent use.
type Package struct {
	compiled *Compiled
	inputs   map[string]oam.PropertySchema
	reads    []fileRead
	unread   []string // the declared inputs that no expression reads (UnreadInputs)
}

// PackageBuild is what one expansion of a package is given.
type PackageBuild struct {
	// Name and Namespace are those of the application.
	Name, Namespace string
	// Inputs are the input values as written, already held to the declarations.
	// Expand fills in the defaults.
	Inputs map[string]any
	// Files holds the content of the data files by path. It holds every file the
	// expressions read.
	Files map[string][]byte
	// Platform answers the `platform.` functions. Nil is a cluster that states
	// nothing.
	Platform Platform
	// Secrets is the name of the Secret of each secret that has one in this
	// build, by the secret's name.
	Secrets map[string]string
	// Decided, where set, takes what decided each condition and which checks
	// passed. Expand empties it first; where Expand fails, what it holds may be
	// partial and is not to be used.
	Decided *Decisions
}

// packageSelf is what `self` holds in a package beside its name, and the names of
// the secrets it declares.
type packageSelf struct {
	name, version string
	secrets       []string
	// inputs are a copy of the declarations, which say how a read value prints.
	inputs map[string]oam.PropertySchema
}

// CompilePackage checks d by the rules of a model's inputs, locals, checks and
// components, and compiles its expressions. A refusal names the package; one of a
// rule of the format wraps ErrInvalid.
func CompilePackage(d PackageDocument) (*Package, error) {
	doc := "package " + d.Name
	m := &Model{
		Metadata: Metadata{Name: d.Name, Version: d.Version},
		Spec:     Spec{Locals: d.Locals, Checks: d.Checks, Components: d.Components},
	}
	compile := func() (*Compiled, error) {
		inputs, err := CheckInputs(d.Inputs, d.Exclusive)
		if err != nil {
			return nil, err
		}
		m.Spec.Inputs = inputs
		if err := validateLocals(m.Spec.Locals); err != nil {
			return nil, err
		}
		if err := validateChecks(m.Spec.Checks); err != nil {
			return nil, err
		}
		if err := validateComponents(m.Spec.Components); err != nil {
			return nil, err
		}
		for i, p := range m.Spec.Components {
			if p.ForEach != nil && (fileMap(p.ForEach.As) || p.ForEach.As == "platform" || p.ForEach.As == secretsName) {
				return nil, invalid("spec.components["+strconv.Itoa(i)+"].forEach.as", "%q is a name of the scope of a package", p.ForEach.As)
			}
		}
		declared := scopeTypes(m)
		delete(declared, "self.application")
		delete(declared, "self.selector")
		for _, name := range []string{"self.namespace", "self.package.name", "self.package.version"} {
			declared[name] = cel.StringType
		}
		declared[filesVar] = cel.MapType(cel.StringType, cel.StringType)
		declared[base64Var] = declared[filesVar]
		for name, optional := range d.Secrets {
			t := cel.StringType
			if optional {
				t = cel.NullableType(t)
			}
			declared[secretVar(name)] = t
		}
		order, err := readOrder(m)
		if err != nil {
			return nil, err
		}
		c, err := CreateCache().compile(m, declared, d.Files, order)
		if err != nil {
			return nil, err
		}
		return c, c.checkLoopNames()
	}
	compiled, err := compile()
	if err != nil {
		return nil, packageError(doc, err)
	}
	compiled.doc = doc
	compiled.pkg = &packageSelf{name: d.Name, version: d.Version, secrets: slices.Sorted(maps.Keys(d.Secrets)), inputs: oam.PropertySchema{Properties: m.Spec.Inputs}.Clone().Properties}
	var reads []fileRead
	for _, path := range slices.Sorted(maps.Keys(compiled.sites)) {
		reads = append(reads, compiled.sites[path].files...)
	}
	return &Package{compiled: compiled, inputs: m.Spec.Inputs, reads: reads, unread: unreadInputs(m.Spec.Inputs, compiled)}, nil
}

// checkLoopNames refuses an entry with forEach whose name does not hold its loop
// variable, and one with no name: it would build with a list of one element and
// fail with two. A model is not held to this.
func (c *Compiled) checkLoopNames() error {
	for i, p := range c.components {
		path := "spec.components[" + strconv.Itoa(i) + "].name"
		if p.ForEach == nil || p.Name != "" && c.sites[path].readsLoop {
			continue
		}
		return invalid(path, "entry %q has forEach, so its name must hold the loop variable %q", p.ID, p.ForEach.As)
	}
	return nil
}

// Order is the reads between the entries, a read through locals included, sorted
// by document order.
func (p *Package) Order() []ComponentOrder { return slices.Clone(p.compiled.order.edges) }

// Expand evaluates the package for b as Compiled.Expand does a model, in another
// order: the locals that read no entry, the checks, then the other locals and the
// entries, each after what it reads and otherwise in document order. A component
// that states no name takes "<application>-<id>". It returns the components in
// the order they were built and, for each, the id of the entry that gave it,
// which each component holds as its ID too.
// componentName is as for Compiled.Expand; its refusal is returned with the
// entry's id. A refusal names the package. Once ctx is done the call fails with
// an error that matches ctx's own, whatever the evaluation had found; a nil ctx
// is context.Background.
func (p *Package) Expand(ctx context.Context, tr *oam.Transformer, b PackageBuild, componentName func(string) (string, error)) ([]oam.Component, []string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if b.Decided != nil {
		*b.Decided = Decisions{}
	}
	if stopped := ctx.Err(); stopped != nil {
		return nil, nil, packageError(p.compiled.doc, errors.Wrap(stopped, "expansion stopped"))
	}
	files, err := readFiles(p.reads, b.Files)
	if err != nil {
		return nil, nil, packageError(p.compiled.doc, err)
	}
	inputs, record := scopeInputs(p.inputs, b.Inputs)
	sc := Scope{
		files:     files,
		Inputs:    inputs,
		Self:      Self{Name: b.Name, Application: b.Name},
		Ctx:       ctx,
		caller:    ctx,
		filled:    record,
		namespace: b.Namespace,
		platform:  b.Platform,
		secrets:   b.Secrets,
		decided:   b.Decided,
	}
	exp, err := p.compiled.expand(tr, sc, nil, componentName)
	if stopped := ctx.Err(); stopped != nil {
		return nil, nil, packageError(p.compiled.doc, errors.Wrap(stopped, "expansion stopped"))
	}
	if err != nil {
		return nil, nil, packageError(p.compiled.doc, err)
	}
	for i := range exp.comps {
		exp.comps[i].ID = exp.ids[i]
	}
	return exp.comps, exp.ids, nil
}

// packageRefusal is a failure the engine words for a model, said of a package.
type packageRefusal struct {
	doc string
	err error
}

func (e *packageRefusal) Error() string {
	msg := strings.TrimPrefix(e.err.Error(), "model: ")
	return e.doc + ": " + strings.TrimPrefix(msg, ErrInvalid.Error()+": ")
}

func (e *packageRefusal) Unwrap() error { return e.err }

// packageError names doc in err. A refusal of the checks of doc names it already.
func packageError(doc string, err error) error {
	var checks *checkError
	if errors.As(err, &checks) && checks.doc == doc {
		return err
	}
	return &packageRefusal{doc: doc, err: err}
}
