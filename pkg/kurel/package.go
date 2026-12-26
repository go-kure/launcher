package kurel

import (
	"encoding/base64"
	"maps"
	"regexp"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/model"
)

// PackageKind is the document kind of a package. A package holds exactly one
// document of it.
const PackageKind = "Package"

// Package is a loaded kurel package: its one Package document and the data
// files beside it. Load and LoadDocuments return it.
//
// A loaded package does not depend on its layout: whether the documents sit in
// one stream or in several files, and whether a data file is on disk or inline,
// gives the same exported fields, the digest included.
type Package struct {
	APIVersion string          `yaml:"apiVersion"`
	Kind       string          `yaml:"kind"`
	Metadata   PackageMetadata `yaml:"metadata"`
	Spec       PackageSpec     `yaml:"spec"`

	// Files holds every data file of the package by its path: the files on
	// disk and the entries of spec.files alike.
	Files map[string][]byte `yaml:"-"`

	// Digest identifies the content of the package, as "sha256:<64 hex>"
	// (docs/kurel/design.md §9 item 7).
	Digest string `yaml:"-"`

	// documents holds every package document, the Package included, ordered by
	// kind and name. The documents of the other kinds are decoded by the step
	// that registers them.
	documents []packageDocument
}

// packageDocument is one package document, with where it was read from.
type packageDocument struct {
	kind, name string
	path       string
	line       int
	node       *yaml.Node
	// source is the document as its stream writes it, after as many empty lines
	// as stand before it there. The Package document has none.
	source []byte
}

// PackageMetadata names a package. Name is `<name>.<domain>` and Version is
// `v<major>.<minor>.<patch>`.
type PackageMetadata struct {
	Name        string `yaml:"name"`
	Version     string `yaml:"version"`
	Description string `yaml:"description,omitempty"`
	// Annotations takes one key, launcher.gokure.dev/path.
	Annotations map[string]string `yaml:"annotations,omitempty"`
}

// PackageSpec is the body of a Package document.
type PackageSpec struct {
	// Inputs maps an input name to its declaration. The loader refuses an unknown
	// field of one; CheckValues holds them to the rules of an input.
	Inputs    map[string]oam.PropertySchema `yaml:"inputs,omitempty"`
	Exclusive []oam.ExclusiveGroup          `yaml:"exclusive,omitempty"`
	// Files holds the inline data files as written. It is nil on a loaded
	// package: Package.Files holds them.
	Files      map[string]*InlineFile    `yaml:"files,omitempty"`
	Locals     []model.Local             `yaml:"locals,omitempty"`
	Checks     []model.Check             `yaml:"checks,omitempty"`
	Components []model.Component         `yaml:"components"`
	Policies   []oam.ApplicationPolicy   `yaml:"policies,omitempty"`
	Examples   map[string]PackageExample `yaml:"examples,omitempty"`
}

// PackageExample is one named example build of a package. Values and Profile
// are paths of data files of the package.
type PackageExample struct {
	Values    []string `yaml:"values,omitempty"`
	Profile   string   `yaml:"profile"`
	Namespace string   `yaml:"namespace,omitempty"`
	Name      string   `yaml:"name,omitempty"`
}

// InlineFile is one entry of spec.files: a string is the file's text, and a
// mapping with the one key base64 gives its bytes. Either way the file is text
// where its bytes are UTF-8, and binary otherwise.
type InlineFile []byte

// UnmarshalYAML decodes the two forms of an inline file.
func (f *InlineFile) UnmarshalYAML(n *yaml.Node) error {
	switch {
	// an unquoted date is its text, and the strict decode of the Package still tags it
	case n.Kind == yaml.ScalarNode && (n.ShortTag() == "!!str" || n.ShortTag() == "!!timestamp"):
		*f = InlineFile(n.Value)
		return nil
	case n.Kind == yaml.MappingNode && len(n.Content) == 2 && n.Content[0].Value == "base64" && n.Content[1].ShortTag() == "!!str":
		data, err := base64.StdEncoding.DecodeString(n.Content[1].Value)
		if err != nil {
			return errors.Errorf("line %d: base64: %w", n.Content[1].Line, err)
		}
		*f = data
		return nil
	}
	return errors.Errorf("line %d: an inline file is a string or a mapping with the one key base64", n.Line)
}

// pathAnnotation records the file a document of a packed package came from.
const pathAnnotation = "launcher.gokure.dev/path"

var packageVersionRe = regexp.MustCompile(`^v(0|[1-9][0-9]*)(\.(0|[1-9][0-9]*)){2}$`)

// checkMetadata returns what is wrong with the metadata of a package.
func checkMetadata(md PackageMetadata) []error {
	var found []error
	switch {
	case md.Name == "":
		found = append(found, errors.New("metadata.name: is required"))
	case !strings.Contains(md.Name, "."):
		found = append(found, errors.Errorf("metadata.name: %q has no domain, want <name>.<domain>", md.Name))
	default:
		if _, err := oam.ValidateTypeIdentity(md.Name + "@v1"); err != nil {
			found = append(found, errors.Errorf("metadata.name: %w", err))
		}
	}
	if !packageVersionRe.MatchString(md.Version) {
		found = append(found, errors.Errorf("metadata.version: %q is not v<major>.<minor>.<patch>", md.Version))
	}
	// The path of the annotation is checked with that of every package document.
	for _, key := range slices.Sorted(maps.Keys(md.Annotations)) {
		if key != pathAnnotation {
			found = append(found, errors.Errorf("metadata.annotations: %q is not supported, only %s", key, pathAnnotation))
		}
	}
	return found
}
