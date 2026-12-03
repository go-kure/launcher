// Package definition loads a ComponentDefinition: a component type declared by a
// document and a CustomResourceDefinition file the document pins by SHA-256, with no
// Go code for the type (go-kure/launcher#1704).
//
// A component of such a type takes the custom resource's spec as its properties. The
// whole object is checked offline against the CRD's structural schema, unknown
// fields included, and is then emitted by the passthrough handler, so it meets the
// same per-object rules a passthrough object meets.
//
// The check is structural. The CRD's CEL rules (x-kubernetes-validations) are not
// evaluated and the API server's defaults are not applied. Only the version the
// document names is read, and only from a local file or the file system LoadFS is given.
package definition

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/go-kure/kure/pkg/stack"
	"gopkg.in/yaml.v3"
	apiext "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions"
	apiextv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	structural "k8s.io/apiextensions-apiserver/pkg/apiserver/schema"
	"k8s.io/apiextensions-apiserver/pkg/apiserver/schema/listtype"
	"k8s.io/apiextensions-apiserver/pkg/apiserver/schema/pruning"
	"k8s.io/apiextensions-apiserver/pkg/apiserver/validation"
	"k8s.io/apimachinery/pkg/runtime/schema"
	utiljson "k8s.io/apimachinery/pkg/util/json"
	sigsyaml "sigs.k8s.io/yaml"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin/components"
)

const (
	// APIVersion and Kind identify a ComponentDefinition document.
	APIVersion = "launcher.gokure.dev/v1alpha1"
	Kind       = "ComponentDefinition"
)

type document struct {
	APIVersion string `yaml:"apiVersion"`
	Kind       string `yaml:"kind"`
	Metadata   struct {
		// Name is the component type the document declares.
		Name string `yaml:"name"`
	} `yaml:"metadata"`
	Spec struct {
		Emits struct {
			APIVersion string `yaml:"apiVersion"`
			Kind       string `yaml:"kind"`
		} `yaml:"emits"`
		Schema struct {
			// CRD is a path inside the directory of the definition file.
			CRD    string `yaml:"crd"`
			SHA256 string `yaml:"sha256"`
		} `yaml:"schema"`
		// PodSpecs lists the nodes of the object that hold a pod spec, each a path
		// from the object root (components.ParsePodSpecPath). Empty, the pods the
		// resource's controller creates are not checked against the environment policy.
		PodSpecs []string `yaml:"podSpecs"`
		// Markers lists the nodes of the object that hold a secret, an image, a fetch URL,
		// a replica count, a storage size or a volume array, each a path in the grammar of
		// PodSpecs and the class of what it holds (go-kure/launcher#1818). Each node is
		// held to the check launcher has for its class.
		Markers []marker `yaml:"markers"`
		// MarkerClasses lists the classes the author read the CRD for. An empty list, or
		// none, says that no class was read; a class the environment policy bounds and
		// the list does not hold is refused at build.
		MarkerClasses []string `yaml:"markerClasses"`
	} `yaml:"spec"`
}

// marker is one entry of spec.markers.
type marker struct {
	Path  string `yaml:"path"`
	Class string `yaml:"class"`
}

// Handler is the component handler of one loaded definition. Nothing changes it after the
// load, so one handler may be registered on several transformers and used by them at once.
type Handler struct {
	typeName      string
	identity      oam.TypeID
	apiVersion    string
	kind          string
	clusterScoped bool
	properties    map[string]oam.PropertySchema
	// podSpecs are the paths of the pod spec nodes, as the document declares them.
	podSpecs []string
	// markers is what the document says about the fields of the kind: the classes it
	// states and the nodes of those classes. It is never nil.
	markers *components.FieldMarkers

	structural *structural.Structural
	validator  validation.SchemaValidator
}

// Load reads the ComponentDefinition at path and the CRD it pins. It refuses a CRD
// whose SHA-256 differs from the pinned one, one whose spec.scope is neither Namespaced
// nor Cluster, one that does not define the emitted kind in a served version with a
// structural schema, and a document with a field it does not know. The emitted object is namespaced or cluster-scoped as the CRD says.
func Load(path string) (*Handler, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, errors.Wrapf(err, "reading component definition %q", path)
	}
	return parse(data, path, diskCRD(filepath.Dir(path)))
}

// LoadFS is Load for the definition at name in fsys, with the CRD read from fsys too, as a path
// inside the definition's directory. It is how a definition embedded in the binary loads: every
// check of Load runs, the pinned digest included.
func LoadFS(fsys fs.FS, name string) (*Handler, error) {
	data, err := fs.ReadFile(fsys, name)
	if err != nil {
		return nil, errors.Wrapf(err, "reading component definition %q", name)
	}
	return parse(data, name, fsCRD(fsys, path.Dir(name)))
}

// crdReader returns the bytes of the CRD file a definition names, a path relative to the
// definition's directory.
type crdReader func(rel string) ([]byte, error)

// diskCRD reads a CRD from dir, and refuses a path that leaves it, a symlink included.
func diskCRD(dir string) crdReader {
	return func(rel string) ([]byte, error) {
		// The text is local; a symlink can still lead out of the directory.
		crdPath, err := oam.ResolveInside(dir, rel)
		if errors.Is(err, oam.ErrPathOutsideDirectory) {
			return nil, errors.Errorf("spec.schema.crd %q resolves outside the definition's directory", rel)
		}
		if err != nil {
			return nil, errors.Wrap(err, "reading the pinned CRD")
		}
		raw, err := os.ReadFile(crdPath)
		if err != nil {
			return nil, errors.Wrap(err, "reading the pinned CRD")
		}
		return raw, nil
	}
}

// fsCRD reads a CRD from dir of fsys. The path was already refused if it is not local.
func fsCRD(fsys fs.FS, dir string) crdReader {
	return func(rel string) ([]byte, error) {
		raw, err := fs.ReadFile(fsys, path.Join(dir, rel))
		if err != nil {
			return nil, errors.Wrap(err, "reading the pinned CRD")
		}
		return raw, nil
	}
}

// parse decodes the definition document data, which came from the file called name, and builds
// its handler.
func parse(data []byte, name string, readCRD crdReader) (*Handler, error) {
	var doc document
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&doc); err != nil {
		return nil, errors.Wrapf(err, "parsing component definition %q", name)
	}
	// One definition per file: a second document would be dropped unread.
	var next any
	if err := dec.Decode(&next); !errors.Is(err, io.EOF) {
		return nil, errors.Errorf("component definition %q: the file holds more than one YAML document; one definition goes in each file", name)
	}
	h, err := build(&doc, readCRD)
	if err != nil {
		return nil, errors.Wrapf(err, "component definition %q", name)
	}
	return h, nil
}

func build(doc *document, readCRD crdReader) (*Handler, error) {
	if doc.APIVersion != APIVersion || doc.Kind != Kind {
		return nil, errors.Errorf("want apiVersion %q and kind %q, got %q and %q", APIVersion, Kind, doc.APIVersion, doc.Kind)
	}
	if doc.Metadata.Name == "" {
		return nil, errors.New("metadata.name is required")
	}
	group, version, ok := strings.Cut(doc.Spec.Emits.APIVersion, "/")
	if !ok || doc.Spec.Emits.Kind == "" {
		return nil, errors.New("spec.emits needs an apiVersion of the form group/version and a kind")
	}
	if !filepath.IsLocal(doc.Spec.Schema.CRD) {
		return nil, errors.Errorf("spec.schema.crd %q must be a relative path inside the definition's directory", doc.Spec.Schema.CRD)
	}

	raw, err := readCRD(doc.Spec.Schema.CRD)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(raw)
	if got := hex.EncodeToString(sum[:]); got != doc.Spec.Schema.SHA256 {
		return nil, errors.Errorf("CRD %q has sha256 %s, the definition pins %q", doc.Spec.Schema.CRD, got, doc.Spec.Schema.SHA256)
	}
	// One document: the parse below reads the first and would leave a second unread.
	crdStream := yaml.NewDecoder(bytes.NewReader(raw))
	var first, second yaml.Node
	if err := crdStream.Decode(&first); err == nil {
		if err := crdStream.Decode(&second); !errors.Is(err, io.EOF) {
			return nil, errors.Errorf("CRD %q holds more than one YAML document; pin a file with the one CustomResourceDefinition", doc.Spec.Schema.CRD)
		}
	}
	var crd apiextv1.CustomResourceDefinition
	if err := sigsyaml.Unmarshal(raw, &crd); err != nil {
		return nil, errors.Wrapf(err, "parsing CRD %q", doc.Spec.Schema.CRD)
	}
	if crd.APIVersion != apiextv1.SchemeGroupVersion.String() || crd.Kind != "CustomResourceDefinition" {
		return nil, errors.Errorf("%q is %s %s, not a %s CustomResourceDefinition",
			doc.Spec.Schema.CRD, crd.APIVersion, crd.Kind, apiextv1.SchemeGroupVersion)
	}
	if crd.Spec.Group != group || crd.Spec.Names.Kind != doc.Spec.Emits.Kind {
		return nil, errors.Errorf("CRD defines %s in group %s, spec.emits names %s in group %s",
			crd.Spec.Names.Kind, crd.Spec.Group, doc.Spec.Emits.Kind, group)
	}
	// The scope is read by the object kind check (DeclaredKindScope), which must not take
	// a value the API server would refuse as namespaced.
	if crd.Spec.Scope != apiextv1.NamespaceScoped && crd.Spec.Scope != apiextv1.ClusterScoped {
		return nil, errors.Errorf("CRD %q has spec.scope %q, want %q or %q",
			doc.Spec.Schema.CRD, crd.Spec.Scope, apiextv1.NamespaceScoped, apiextv1.ClusterScoped)
	}
	i := slices.IndexFunc(crd.Spec.Versions, func(v apiextv1.CustomResourceDefinitionVersion) bool {
		return v.Name == version && v.Served
	})
	if i < 0 {
		return nil, errors.Errorf("CRD does not serve version %q", version)
	}
	if crd.Spec.Versions[i].Schema == nil || crd.Spec.Versions[i].Schema.OpenAPIV3Schema == nil {
		return nil, errors.Errorf("CRD version %q has no schema", version)
	}

	internal := &apiext.JSONSchemaProps{}
	if err := apiextv1.Convert_v1_JSONSchemaProps_To_apiextensions_JSONSchemaProps(crd.Spec.Versions[i].Schema.OpenAPIV3Schema, internal, nil); err != nil {
		return nil, errors.Wrap(err, "converting the CRD schema")
	}
	s, err := structural.NewStructural(internal)
	if err != nil {
		return nil, errors.Wrap(err, "reading the CRD schema as a structural schema")
	}
	if errs := structural.ValidateStructural(nil, s); len(errs) > 0 {
		return nil, errors.Wrap(errs.ToAggregate(), "the CRD schema is not structural")
	}
	// The API server checks the apiVersion, kind and metadata of such a field apart from
	// the schema, a check this loader does not run, so the CRD is refused, not half checked.
	if path, found := embeddedResource(s); found {
		return nil, errors.Errorf("the CRD schema marks %s x-kubernetes-embedded-resource, whose apiVersion, kind and metadata checks a component definition does not run", path)
	}
	validator, _, err := validation.NewSchemaValidator(internal)
	if err != nil {
		return nil, errors.Wrap(err, "building the CRD schema validator")
	}
	spec, ok := internal.Properties["spec"]
	if !ok {
		return nil, errors.New("the CRD schema declares no spec")
	}
	// The top level is published as a closed set of properties, and the property
	// check refuses any key outside it before the CRD validator runs.
	if spec.AdditionalProperties != nil && (spec.AdditionalProperties.Allows || spec.AdditionalProperties.Schema != nil) ||
		spec.XPreserveUnknownFields != nil && *spec.XPreserveUnknownFields {
		return nil, errors.New("the CRD's spec is open (additionalProperties or x-kubernetes-preserve-unknown-fields), and a component definition publishes the spec's declared properties only; declare them in the CRD")
	}

	properties := topLevelProperties(spec)
	// The classes sit on the top-level property that holds a path: a consumer
	// sees the spec's top level only, whatever the node below it.
	bounds := map[string][]oam.RefusalClass{}
	if len(doc.Spec.PodSpecs) > 0 {
		holders, err := checkPodSpecs(s, doc.Spec.PodSpecs)
		if err != nil {
			return nil, err
		}
		for _, name := range holders {
			bounds[name] = components.PodSpecBounds()
		}
	}
	markers, err := checkMarkers(s, doc.Spec.Markers, doc.Spec.MarkerClasses, bounds)
	if err != nil {
		return nil, err
	}
	properties = oam.DeclareBounds(properties, bounds)

	return &Handler{
		typeName:      doc.Metadata.Name,
		identity:      oam.TypeID{Name: strings.ToLower(doc.Spec.Emits.Kind) + "." + group, Version: version},
		apiVersion:    doc.Spec.Emits.APIVersion,
		kind:          doc.Spec.Emits.Kind,
		clusterScoped: crd.Spec.Scope == apiextv1.ClusterScoped,
		properties:    properties,
		podSpecs:      slices.Clone(doc.Spec.PodSpecs),
		markers:       markers,
		structural:    s,
		validator:     validator,
	}, nil
}

// embeddedResource finds a field marked x-kubernetes-embedded-resource and returns its
// path (an array item is [], a map value {}); the root is "the schema root".
func embeddedResource(s *structural.Structural) (string, bool) {
	path, found := findInSchema(s, "", func(n *structural.Structural) bool { return n.XEmbeddedResource })
	if found && path == "" {
		return "the schema root", true
	}
	return path, found
}

// declaresDefault reports whether the CRD gives s a default. A default of null is dropped
// when the schema is read, so it reads as none.
func declaresDefault(s *structural.Structural) bool { return s.Default.Object != nil }

// findInSchema returns the path of the first node that match accepts, in s and below it:
// s, the items of an array, the properties by name, then the values of a map. The path of
// s is given; an array item is [], a map value {}.
func findInSchema(s *structural.Structural, path string, match func(*structural.Structural) bool) (string, bool) {
	if match(s) {
		return path, true
	}
	if s.Items != nil {
		if p, ok := findInSchema(s.Items, path+"[]", match); ok {
			return p, true
		}
	}
	for _, name := range slices.Sorted(maps.Keys(s.Properties)) {
		prop := s.Properties[name]
		child := name
		if path != "" {
			child = path + "." + name
		}
		if p, ok := findInSchema(&prop, child, match); ok {
			return p, true
		}
	}
	if ap := s.AdditionalProperties; ap != nil && ap.Structural != nil {
		return findInSchema(ap.Structural, path+"{}", match)
	}
	return "", false
}

// checkPodSpecs refuses a podSpecs path that cannot name a node of the CRD, so that
// a declaration that matches nothing never reads as a check that runs. It returns
// the top-level properties of the spec that hold a path.
//
// The walk follows the declared properties. It stops, and accepts, at a node the
// CRD leaves open (x-kubernetes-preserve-unknown-fields, or additionalProperties
// that takes any value): the schema says nothing below it, so what the node holds
// is judged only when an object is built.
func checkPodSpecs(root *structural.Structural, paths []string) ([]string, error) {
	var holders []string
	for i, path := range paths {
		steps, err := components.ParsePodSpecPath(path)
		if err == nil {
			if slices.Contains(paths[:i], path) {
				err = errors.New("the path is listed twice")
			} else {
				err = podSpecInSchema(root, steps)
			}
		}
		if err != nil {
			return nil, errors.Wrapf(err, "spec.podSpecs[%d] %q", i, path)
		}
		if holder := steps[1].Key; !slices.Contains(holders, holder) {
			holders = append(holders, holder)
		}
	}
	return holders, nil
}

// schemaIsOpen reports whether the CRD leaves the keys of s, and what they hold,
// undeclared. A map whose values have a schema is not open: the structural type sets
// AdditionalProperties.Bool for it too, so the flag alone does not tell, and the
// values are followed through that schema.
func schemaIsOpen(s *structural.Structural) bool {
	return s.XPreserveUnknownFields || s.AdditionalProperties != nil && s.AdditionalProperties.Bool && s.AdditionalProperties.Structural == nil
}

// podSpecInSchema follows steps from the schema root and reports why they name no
// node of an object, when the declared schema shows it.
//
// A node has the type the CRD declares, open or not: preserving unknown fields keeps
// an object an object, so a key, `[]` or `{}` below a node of another declared type
// names nothing. A value schema of additionalProperties is followed before the
// openness of the node, since a map can preserve unknown fields and still type its
// values. A node with no declared type, and an open one with a type that admits the
// step, accepts the rest of the path.
//
// The build applies no CRD defaults, and the API server adds them after the pod policy
// has run, so a default is refused wherever it could supply part of the node: on the
// node and below it (properties, array items and map values), and on an ancestor, the
// open node the walk stops at included, when its value holds the next step (the key, an
// item of the array, a value of the map). A default that holds only sibling keys, or
// nothing, supplies none of the node and loads.
//
// A {} step that stops at an open map selects values the schema does not describe, and
// each property the map declares is one of them. The rest of the path is not followed
// through them: a default anywhere below a declared property is refused, whatever the
// rest of the path, so that no nesting of closed objects below it can be missed. A
// definition whose open map declares such a default lists no path through that map.
func podSpecInSchema(root *structural.Structural, steps []components.PodSpecStep) error {
	cur, at, stopped, err := schemaNodeAt(root, steps)
	if err != nil || stopped {
		return err
	}
	declared := declaredType(cur)
	if declared != "" && declared != "object" {
		return errors.Errorf("the CRD declares %s as %s, and a pod spec is an object", at, declared)
	}
	if p, found := findInSchema(cur, at, declaresDefault); found {
		return defaultAt(p)
	}
	return nil
}

// declaredType is the type the CRD declares for s. An int-or-string node has no declared
// type, so the type alone does not tell it from a node that may hold anything.
func declaredType(s *structural.Structural) string {
	if s.XIntOrString {
		return "int-or-string"
	}
	return s.Type
}

// schemaNodeAt follows steps from the schema root to the node a path names, and refuses the
// path where the declared schema shows that it names none, or where a default would supply
// part of the node (podSpecInSchema describes the rules). It is the one walk of a podSpecs
// path and of a marker path, so a definition's paths are read alike
// (go-kure/launcher#1818). It returns the node and its path; stopped is true where the walk
// ended at a node the CRD leaves open, which accepts the rest of the path and has no
// node of its own to judge, and the error is then the refusal of a default there, if any.
func schemaNodeAt(root *structural.Structural, steps []components.PodSpecStep) (node *structural.Structural, at string, stopped bool, err error) {
	cur := root
	for _, step := range steps {
		parent := at
		at = strings.TrimPrefix(at+"."+step.Key, ".")
		if err := typedAs(cur, parent, "object"); err != nil {
			return nil, "", false, err
		}
		child, ok := cur.Properties[step.Key]
		if !ok {
			switch {
			case cur.AdditionalProperties != nil && cur.AdditionalProperties.Structural != nil:
				// A literal key of a map whose values have a schema: that schema
				// describes what the key holds.
				child = *cur.AdditionalProperties.Structural
			case schemaIsOpen(cur):
				return nil, "", true, holdsKey(cur, parent, step.Key)
			default:
				return nil, "", false, errors.Errorf("the CRD declares no %s", at)
			}
		}
		if err := holdsKey(cur, parent, step.Key); err != nil {
			return nil, "", false, err
		}
		cur = &child
		switch {
		case step.Items:
			if err := typedAs(cur, at, "array"); err != nil {
				return nil, "", false, err
			}
			if cur.Items == nil {
				if schemaIsOpen(cur) {
					// A node of no declared type that preserves unknown fields has no items
					// schema, and its default may still hold the items.
					return nil, "", true, holdsItems(cur, at)
				}
				return nil, "", false, errors.Errorf("the CRD declares %s as no array", at)
			}
			if err := holdsItems(cur, at); err != nil {
				return nil, "", false, err
			}
			cur, at = cur.Items, at+"[]"
		case step.Values:
			if err := typedAs(cur, at, "object"); err != nil {
				return nil, "", false, err
			}
			if cur.AdditionalProperties == nil || cur.AdditionalProperties.Structural == nil {
				if schemaIsOpen(cur) {
					return nil, "", true, openValues(cur, at)
				}
				return nil, "", false, errors.Errorf("the CRD declares %s as no map", at)
			}
			if err := holdsValues(cur, at); err != nil {
				return nil, "", false, err
			}
			cur, at = cur.AdditionalProperties.Structural, at+"{}"
		}
	}
	return cur, at, false, nil
}

// markerInSchema follows a marker's path through the CRD and refuses it where it names no
// node, where the node's declared type cannot hold the class, and where the CRD gives the
// node, or anything below it, a default: the API server applies it after the policy has run,
// so the value the policy read would not be the one the cluster runs. A node the CRD leaves
// open accepts the path, as for podSpecs, and the build judges the value found there.
func markerInSchema(root *structural.Structural, steps []components.PodSpecStep, class components.MarkerClass) error {
	cur, at, stopped, err := schemaNodeAt(root, steps)
	if err != nil || stopped {
		return err
	}
	if err := markerTypeFits(cur, at, class); err != nil {
		return err
	}
	if p, found := findInSchema(cur, at, declaresDefault); found {
		return defaultAt(p)
	}
	return nil
}

// markerTypeFits refuses a node whose declared type cannot hold what the class reads. A node
// of no declared type accepts any value, and the build refuses a value of the wrong kind.
func markerTypeFits(s *structural.Structural, at string, class components.MarkerClass) error {
	declared := declaredType(s)
	var need string
	var fits bool
	switch class {
	case components.MarkerSecret, components.MarkerImage, components.MarkerURL:
		need, fits = "a string", declared == "string"
	case components.MarkerReplicas:
		need, fits = "an integer", declared == "integer"
	case components.MarkerStorage:
		need, fits = "a string or an int-or-string", declared == "string" || declared == "int-or-string"
	case components.MarkerHostPath:
		// An items schema of no declared type holds anything; an int-or-string one is not that.
		need, fits = "an array of volume objects", declared == "array" && s.Items != nil &&
			(declaredType(s.Items) == "object" || declaredType(s.Items) == "")
	}
	if declared == "" || fits {
		return nil
	}
	return errors.Errorf("the CRD declares %s as %s, and a %s marker needs %s", at, declared, class, need)
}

// checkMarkers reads the markers and the classes of the document, and holds each marker to
// the CRD. It refuses a class that is unknown or listed twice, a marker of a class the
// document does not state, a path that does not read, one listed twice and one that names no
// suitable node. It never returns nil, and it adds the classes of each marker to bounds under
// the top-level property that holds its path.
func checkMarkers(root *structural.Structural, markers []marker, classes []string, bounds map[string][]oam.RefusalClass) (*components.FieldMarkers, error) {
	out := &components.FieldMarkers{}
	for i, name := range classes {
		class, err := components.ParseMarkerClass(name)
		if err == nil && slices.Contains(out.Stated, class) {
			err = errors.New("the class is listed twice")
		}
		if err != nil {
			return nil, errors.Wrapf(err, "spec.markerClasses[%d] %q", i, name)
		}
		out.Stated = append(out.Stated, class)
	}
	for i, m := range markers {
		class, err := components.ParseMarkerClass(m.Class)
		var steps []components.PodSpecStep
		if err == nil {
			steps, err = components.ParsePodSpecPath(m.Path)
		}
		switch {
		case err != nil:
		case !slices.Contains(out.Stated, class):
			err = errors.Errorf("the class %s is not listed in spec.markerClasses, which names the classes the definition was checked for", class)
		case slices.ContainsFunc(out.Fields, func(f components.FieldMarker) bool { return f.Path == m.Path }):
			err = errors.New("the path is listed twice")
		default:
			err = markerInSchema(root, steps, class)
		}
		if err != nil {
			return nil, errors.Wrapf(err, "spec.markers[%d] %q", i, m.Path)
		}
		out.Fields = append(out.Fields, components.FieldMarker{Path: m.Path, Class: class})
		holder := steps[1].Key
		bounds[holder] = slices.Concat(bounds[holder], components.MarkerBounds(class))
	}
	return out, nil
}

// typedAs errors when the node's declared type cannot hold what the step names.
func typedAs(s *structural.Structural, at, want string) error {
	if s.Type != "" && s.Type != want {
		return errors.Errorf("the CRD declares %s as %s, which cannot be stepped into as %s", at, s.Type, want)
	}
	return nil
}

// defaultAt is the refusal of a default on the node, or below it, that a podSpecs path names.
func defaultAt(at string) error {
	return errors.Errorf("the CRD declares a default at %s, which the API server applies after the environment policy has run; a node a podSpecs or markers path names, and what is below it, declare none", at)
}

// defaultReaches is the refusal of a default on an ancestor that holds what the next step of
// the path selects.
func defaultReaches(at, what string) error {
	if at == "" {
		at = "the schema root"
	}
	return errors.Errorf("the CRD declares a default at %s that holds %s, so the API server supplies the node after the environment policy has run", at, what)
}

// holdsKey errors when a default of the node at at holds key, the next step of the path.
func holdsKey(s *structural.Structural, at, key string) error {
	if defaults, _ := s.Default.Object.(map[string]any); defaults != nil {
		if _, holds := defaults[key]; holds {
			return defaultReaches(at, "the key "+strconv.Quote(key)+" of this path")
		}
	}
	return nil
}

// holdsItems errors when a default of the array at at holds an item.
func holdsItems(s *structural.Structural, at string) error {
	if items, _ := s.Default.Object.([]any); len(items) > 0 {
		return defaultReaches(at, "items of the array this path steps into")
	}
	return nil
}

// holdsValues errors when a default of the map at at holds an entry.
func holdsValues(s *structural.Structural, at string) error {
	if values, _ := s.Default.Object.(map[string]any); len(values) > 0 {
		return defaultReaches(at, "values of the map this path steps into")
	}
	return nil
}

// openValues judges a {} step that stops at an open map. The map may hold entries by default,
// and each property it declares is a value the step visits, so a default anywhere below one
// is refused, whatever the rest of the path.
func openValues(s *structural.Structural, at string) error {
	if err := holdsValues(s, at); err != nil {
		return err
	}
	for _, key := range slices.Sorted(maps.Keys(s.Properties)) {
		prop := s.Properties[key]
		if p, found := findInSchema(&prop, at+"."+key, declaresDefault); found {
			return defaultAt(p)
		}
	}
	return nil
}

// topLevelProperties publishes the top level of the CRD's spec. The nested shape is
// left open here and checked in full by the CRD validator. A property of no declared
// type (the CRD leaves it to x-kubernetes-preserve-unknown-fields) is published as
// one that accepts any value.
func topLevelProperties(spec apiext.JSONSchemaProps) map[string]oam.PropertySchema {
	out := make(map[string]oam.PropertySchema, len(spec.Properties))
	for name, p := range spec.Properties {
		field := oam.PropertySchema{Description: p.Description, Required: slices.Contains(spec.Required, name)}
		switch {
		case p.XIntOrString:
			field.Types = []oam.PropertyType{oam.PropertyTypeString, oam.PropertyTypeInteger}
		case p.Type == "object":
			field.Type, field.AdditionalProperties = oam.PropertyTypeObject, true
		default:
			field.Type = oam.PropertyType(p.Type)
		}
		out[name] = field
	}
	return out
}

// TypeName is the component type the document declares.
func (h *Handler) TypeName() string { return h.typeName }

// Identity is the type identity a model names the type by: <kind>.<group>@<version>.
func (h *Handler) Identity() oam.TypeID { return h.identity }

// DeclaredKindScope is the kind the definition emits and the scope its pinned CRD gives it
// (oam.KindScopeDeclarer), which the object kind check reads for an object of the kind
// whatever component or trait emits it (go-kure/launcher#1744).
func (h *Handler) DeclaredKindScope() (schema.GroupKind, apiextv1.ResourceScope) {
	group, _, _ := strings.Cut(h.apiVersion, "/")
	scope := apiextv1.NamespaceScoped
	if h.clusterScoped {
		scope = apiextv1.ClusterScoped
	}
	return schema.GroupKind{Group: group, Kind: h.kind}, scope
}

// CanHandle claims the definition's own type.
func (h *Handler) CanHandle(componentType string) bool { return componentType == h.typeName }

// PropertySchema is the published top level of the CRD's spec. Each call returns a copy, which
// is the caller's to change: the handler may be shared (see Handler).
func (h *Handler) PropertySchema() map[string]oam.PropertySchema {
	out := maps.Clone(h.properties)
	// Types and BoundedBy are the references a property holds.
	for name, p := range out {
		p.Types = slices.Clone(p.Types)
		p.BoundedBy = slices.Clone(p.BoundedBy)
		out[name] = p
	}
	return out
}

// ToApplicationConfig checks the properties as the custom resource's spec and emits
// the object through the passthrough handler.
func (h *Handler) ToApplicationConfig(component *oam.Component, namespace string) (stack.ApplicationConfig, error) {
	// A component that authors no properties has the empty spec, never a null one.
	spec := component.Properties
	if spec == nil {
		spec = map[string]any{}
	}
	// The validator and the pruner read JSON values (int64, float64), not the Go
	// values a YAML decode gives.
	encoded, err := json.Marshal(map[string]any{
		"apiVersion": h.apiVersion,
		"kind":       h.kind,
		"metadata":   map[string]any{"name": component.Name},
		"spec":       spec,
	})
	if err != nil {
		return nil, errors.Wrapf(err, "component %q: encoding the properties", component.Name)
	}
	var object map[string]any
	if err := utiljson.Unmarshal(encoded, &object); err != nil {
		return nil, errors.Wrapf(err, "component %q: decoding the properties", component.Name)
	}

	// Pruning removes what it reports, so it runs on its own copy.
	var pruned map[string]any
	if err := utiljson.Unmarshal(encoded, &pruned); err != nil {
		return nil, errors.Wrapf(err, "component %q: decoding the properties", component.Name)
	}
	unknown := pruning.PruneWithOptions(pruned, h.structural, true,
		structural.UnknownFieldPathOptions{TrackUnknownFieldPaths: true})
	if len(unknown) > 0 {
		return nil, errors.Errorf("component %q (%s): fields the CRD does not declare: %s",
			component.Name, h.kind, strings.Join(unknown, ", "))
	}
	// The API server checks list-type map and set uniqueness apart from the schema.
	errs := validation.ValidateCustomResource(nil, object, h.validator)
	errs = append(errs, listtype.ValidateListSetsAndMaps(nil, h.structural, object)...)
	if len(errs) > 0 {
		return nil, errors.Wrapf(errs.ToAggregate(), "component %q (%s)", component.Name, h.kind)
	}

	// What is emitted is what was authored: the checks above ran on a JSON-converted
	// copy, which rounds an integer beyond int64. Passthrough keeps every number exact.
	emitted := map[string]any{
		"apiVersion": h.apiVersion,
		"kind":       h.kind,
		"metadata":   map[string]any{"name": component.Name},
		"spec":       spec,
	}
	// Always stated, false included: unset, passthrough would let its own table of
	// kinds decide a scope the pinned CRD has already settled.
	properties := map[string]any{"object": emitted, "clusterScoped": h.clusterScoped}
	cfg, err := (&components.PassthroughHandler{}).ToApplicationConfig(
		&oam.Component{Name: component.Name, Type: "passthrough", Properties: properties}, namespace)
	if err != nil {
		return nil, err
	}
	// The pods the resource's controller creates are held to the policy where the
	// definition says they sit. Only a loaded definition sets the paths: the
	// authored passthrough type has no property for them.
	passthrough, ok := cfg.(*components.PassthroughConfig)
	if !ok {
		return nil, errors.Errorf("component %q: the passthrough handler returned a %T, not a passthrough config", component.Name, cfg)
	}
	passthrough.PodSpecPaths = slices.Clone(h.podSpecs)
	// Always set: a definition that states no class is refused where the policy bounds one.
	passthrough.Markers = &components.FieldMarkers{
		Stated: slices.Clone(h.markers.Stated),
		Fields: slices.Clone(h.markers.Fields),
	}
	return passthrough, nil
}

// Register makes the definition's type authorable on t and declares its identity, so
// that a model can name the type as a part. It refuses a type name t already holds, and an
// identity whose short or qualified name is a handler or a lowering rule registered under it
// that no declared type claims.
func Register(t *oam.Transformer, h *Handler) (err error) {
	// A declared identity or a registered handler holds the name.
	held, resolveErr := t.ResolveComponentType(h.typeName)
	_, registered := t.ComponentHandlerFor(h.typeName)
	if resolveErr == nil {
		// A declared type answers to the name, a model's short name for one: say which.
		return errors.Errorf("component definition: the type %q is already declared, as %s", h.typeName, held)
	}
	if registered {
		return errors.Errorf("component definition: the type %q is already declared", h.typeName)
	}
	// The identity is also known by its short name and by its qualified name, which would
	// take over a plain key of that name, a handler or a lowering rule, that no declared
	// type claims. A declared type that holds the name is another type or another version,
	// and the resolver and CheckComponentTypes judge that.
	short := h.identity.ShortName()
	if holdsUnclaimedPlainKey(t, short) {
		return errors.Errorf("component definition %q: the short name %q of %s is a type that is already registered", h.typeName, short, h.identity)
	}
	if name := h.identity.Name; name != short && holdsUnclaimedPlainKey(t, name) {
		return errors.Errorf("component definition %q: the qualified name %q of %s is a type that is already registered", h.typeName, name, h.identity)
	}
	ids := map[string]oam.TypeID{h.typeName: h.identity}
	if err := t.CheckComponentTypes(ids); err != nil {
		return errors.Wrapf(err, "component definition %q", h.typeName)
	}
	// The Transformer panics on a name it holds with no declared identity, such as
	// a lowering rule a library caller registered.
	defer func() {
		if p := recover(); p != nil {
			err = errors.Errorf("component definition %q: %v", h.typeName, p)
		}
	}()
	t.RegisterAuthoredComponent(h.typeName, h)
	return errors.Wrapf(t.DeclareComponentTypes(ids), "component definition %q", h.typeName)
}

// holdsUnclaimedPlainKey reports whether a handler or a lowering rule is registered under name
// and no declared type claims name. A name a declared type claims resolves to that type, or is
// reported ambiguous, and so never reads as another's (the same test as the model registry's).
func holdsUnclaimedPlainKey(t *oam.Transformer, name string) bool {
	_, handler := t.ComponentHandlerFor(name)
	_, rule := t.ComponentLoweringRuleFor(name)
	if !handler && !rule {
		return false
	}
	_, err := t.ResolveComponentType(name)
	return errors.Is(err, oam.ErrTypeReferenceUnknown)
}
