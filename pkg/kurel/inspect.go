package kurel

import (
	"context"
	"fmt"
	"maps"
	"path"
	"slices"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam/definition"
	"github.com/go-kure/launcher/pkg/oam/model"
)

// Finding is one thing Inspect says of a package.
type Finding struct {
	// Error is set where the package is not as the format asks. Another finding
	// is a warning.
	Error bool
	// Path names what the finding is about: a file of the package, or a field
	// such as `spec.components[0].name`.
	Path string
	// Text says what is the matter with it.
	Text string
}

const (
	strayFile       = "is neither a package document nor named by one"
	foreignImage    = "the image is not read from an input of type image, so `kurel images` and update bots do not see it"
	nameWithoutSelf = "the name does not hold self.name, so two installs in one namespace ask for the same name"
)

// Inspect reports what a package author should look at and no build says
// (docs/kurel/design.md §3.1, §3.3.1, §3.4): first the .yaml, .yml and .json
// files that are no package document and that none names, by path, then the
// components whose image or name a warning is about, in document order. It
// builds nothing and reads no values. A package whose documents or expressions
// do not compile is refused.
func Inspect(ctx context.Context, pkg *Package) ([]Finding, error) {
	if err := ctx.Err(); err != nil {
		return nil, errors.Wrap(err, "inspecting")
	}
	if pkg == nil {
		return nil, errors.New("inspecting: no package")
	}
	if _, err := checkPackageInputs(pkg); err != nil {
		return nil, err
	}
	t := NewBuiltinTransformer()
	if _, err := registerDocuments(t, pkg); err != nil {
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
	named, err := namedFiles(pkg, compiled)
	if err != nil {
		return nil, errors.Errorf("package %s: %w", pkg.Metadata.Name, err)
	}

	var findings []Finding
	for _, name := range slices.Sorted(maps.Keys(pkg.Files)) {
		if isYAMLName(name) && !named[name] {
			findings = append(findings, Finding{Error: true, Path: name, Text: strayFile})
		}
	}
	warn := func(i int, field, text string) {
		findings = append(findings, Finding{Path: fmt.Sprintf("spec.components[%d].%s", i, field), Text: text})
	}
	images := compiled.ForeignImages(slices.Collect(maps.Keys(imageDefaults(pkg))))
	names := compiled.NamesWithoutSelf()
	for i := range pkg.Spec.Components {
		if slices.Contains(names, i) {
			warn(i, "name", nameWithoutSelf)
		}
		if slices.Contains(images, i) {
			warn(i, "properties.image", foreignImage)
		}
	}
	return findings, nil
}

// namedFiles returns the data files of pkg that a package document names: the
// values and profiles of the examples, the files the expressions read and the
// CRD of each ComponentDefinition.
func namedFiles(pkg *Package, compiled *model.Package) (map[string]bool, error) {
	named := map[string]bool{}
	for _, example := range pkg.Spec.Examples {
		named[example.Profile] = true
		for _, values := range example.Values {
			named[values] = true
		}
	}
	for _, file := range compiled.ReadFiles() {
		named[file] = true
	}
	for _, d := range pkg.documents {
		if d.kind != definition.Kind {
			continue
		}
		_, data, err := documentData(d)
		if err != nil {
			return nil, errors.Wrapf(err, "document %q", d.path)
		}
		_, err = definition.Parse(data, d.path, func(name string) ([]byte, error) {
			named[path.Clean(name)] = true
			return pkg.dataFile(name)
		})
		if err != nil {
			return nil, err
		}
	}
	return named, nil
}
