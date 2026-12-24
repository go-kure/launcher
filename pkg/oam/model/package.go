package model

import (
	"context"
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
}

// Package is a compiled package document. It is safe for concurrent use.
type Package struct {
	compiled *Compiled
	inputs   map[string]oam.PropertySchema
}

// PackageBuild is what one expansion of a package is given.
type PackageBuild struct {
	// Name and Namespace are those of the application.
	Name, Namespace string
	// Inputs are the input values as written, already held to the declarations.
	// Expand fills in the defaults.
	Inputs map[string]any
}

// packageSelf is what `self` holds in a package beside its name.
type packageSelf struct{ name, version string }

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
		declared := scopeTypes(m)
		delete(declared, "self.application")
		delete(declared, "self.selector")
		for _, name := range []string{"self.namespace", "self.package.name", "self.package.version"} {
			declared[name] = cel.StringType
		}
		c, err := CreateCache().compile(m, declared)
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
	compiled.pkg = &packageSelf{name: d.Name, version: d.Version}
	return &Package{compiled: compiled, inputs: m.Spec.Inputs}, nil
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

// Expand evaluates the package for b as Compiled.Expand does a model: the locals,
// the checks, then the entries in document order. A component that states no name
// takes "<application>-<id>". It returns the components and, for each, the id of
// the entry that gave it. componentName is as for Compiled.Expand; its refusal is
// returned with the entry's id. A refusal names the package.
func (p *Package) Expand(ctx context.Context, tr *oam.Transformer, b PackageBuild, componentName func(string) (string, error)) ([]oam.Component, []string, error) {
	inputs, record := scopeInputs(p.inputs, b.Inputs)
	sc := Scope{
		Inputs:    inputs,
		Self:      Self{Name: b.Name, Application: b.Name},
		Ctx:       ctx,
		filled:    record,
		namespace: b.Namespace,
	}
	exp, err := p.compiled.expand(tr, sc, nil, componentName)
	if err != nil {
		return nil, nil, packageError(p.compiled.doc, err)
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
