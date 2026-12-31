// Package definition loads a ComponentDefinition: a component type declared by a
// document and a CustomResourceDefinition file the document pins by SHA-256, with no
// Go code for the type (go-kure/launcher#1704).
//
// A component of such a type takes the custom resource's spec as its properties, or, for a
// CRD with no spec (a VolumeSnapshotClass), the fields of the object's top level other than
// apiVersion, kind, metadata and status (go-kure/launcher#1821). The
// whole object is checked offline against the CRD's structural schema, unknown
// fields included, and is then emitted by the passthrough handler, so it meets the
// same per-object rules a passthrough object meets.
//
// The check is structural. The CRD's CEL rules (x-kubernetes-validations) are not
// evaluated and the API server's defaults are not applied to the object that is checked or
// emitted; the environment policy alone reads the object with the CRD's defaults applied
// (go-kure/launcher#1833). Only the version the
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
	"strings"

	"github.com/go-kure/kure/pkg/stack"
	"go.yaml.in/yaml/v3"
	apiext "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions"
	apiextv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	structural "k8s.io/apiextensions-apiserver/pkg/apiserver/schema"
	"k8s.io/apiextensions-apiserver/pkg/apiserver/schema/defaulting"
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
		// a replica count, a storage size, a volume array, resource requirements or a claim
		// spec, each a path in the grammar of PodSpecs and the class of what it holds
		// (go-kure/launcher#1818). Each node is held to the check launcher has for its class.
		// The CRD is read for the nodes of the stated classes outside a pod spec too
		// (go-kure/launcher#1833), so a node the document leaves out is still held to it.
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

// The build reads less of a definition's schema than a form is given.
var _ oam.BuildSchemaProvider = (*Handler)(nil)

// Handler is the component handler of one loaded definition. Nothing changes it after the
// load, so one handler may be registered on several transformers and used by them at once.
type Handler struct {
	typeName      string
	identity      oam.TypeID
	apiVersion    string
	kind          string
	clusterScoped bool
	// noSpec says the CRD has no spec: the component's properties are the fields of the object's
	// top level, and are emitted there (go-kure/launcher#1821).
	noSpec bool
	// spec is the node the properties are published from, and bounds the refusal
	// classes by the top-level property that holds them (PropertySchema).
	spec   apiext.JSONSchemaProps
	bounds map[string][]oam.RefusalClass
	// podSpecs are the paths of the pod spec nodes, as the document declares them.
	podSpecs []string
	// markers is what the document says about the fields of the kind: the classes it
	// states and the nodes of those classes. It is never nil.
	markers *components.FieldMarkers
	// hints are the warnings of the load, sorted by path (hints.go). They change no check.
	hints []hint

	structural *structural.Structural
	// defaulted is a copy of structural whose defaults are pruned as the API server prunes
	// them before it serves the CRD, so defaulting it adds what the server stores.
	defaulted *structural.Structural
	validator validation.SchemaValidator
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

// Parse is Load for a definition the caller has already read: data is the document, name
// what an error calls it, and readCRD returns the bytes of the CRD at the path the document
// writes, which is relative and does not climb out. It is how the definition of a kurel
// package loads, whose CRD is a data file of the package. Every check of Load runs, the
// pinned digest included.
func Parse(data []byte, name string, readCRD func(path string) ([]byte, error)) (*Handler, error) {
	return parse(data, name, readCRD)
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
	dec := oam.NewAuthoredDecoder(data)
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
	// The name is the one the Kind is registered under, and what a rule emits takes a
	// registered name before an identity: `leaf.example@v1` would stand in for one.
	if strings.Contains(doc.Metadata.Name, "@") {
		return nil, errors.Errorf("metadata.name %q holds \"@\", which starts a version in a type reference; give the definition a plain name", doc.Metadata.Name)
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
	// The properties are the spec's, or, for a CRD with no spec (a VolumeSnapshotClass), the
	// fields of the object's own top level (go-kure/launcher#1821).
	spec, hasSpec := internal.Properties["spec"]
	noSpec := !hasSpec
	what := "spec"
	if noSpec {
		spec, what = ownFields(internal), "top level"
		if len(spec.Properties) == 0 {
			return nil, errors.New("the CRD schema declares no spec and no field of its own")
		}
		// A pod spec and a marker are named by a path that starts at spec.
		for _, listed := range []struct {
			name string
			n    int
		}{{"podSpecs", len(doc.Spec.PodSpecs)}, {"markers", len(doc.Spec.Markers)}} {
			if listed.n > 0 {
				return nil, errors.Errorf("spec.%s is listed, and the CRD declares no spec: a path starts at spec, so a definition of such a kind lists none", listed.name)
			}
		}
	}
	// The top level is published as a closed set of properties, and the property
	// check refuses any key outside it before the CRD validator runs.
	if spec.AdditionalProperties != nil && (spec.AdditionalProperties.Allows || spec.AdditionalProperties.Schema != nil) ||
		spec.XPreserveUnknownFields != nil && *spec.XPreserveUnknownFields {
		return nil, errors.Errorf("the CRD's %s is open (additionalProperties or x-kubernetes-preserve-unknown-fields), and a component definition publishes the %s's declared properties only; declare them in the CRD", what, what)
	}

	// The classes sit on the top-level property that holds a path.
	bounds := map[string][]oam.RefusalClass{}
	// Recognition and the hints read the CRD's schema. For a kind with no spec they read the
	// fields a component authors in the place of a spec, so that both kinds are read alike.
	read := s
	if noSpec {
		read = asSpec(s)
	}
	// The pod specs the author lists, and those recognition finds in the schema.
	podSpecs := slices.Clone(doc.Spec.PodSpecs)
	rec := recognize(read)
	rec.noSpec = noSpec
	// A definition of a kind with no spec lists no path, so a pod spec of it cannot be checked.
	if noSpec && len(rec.PodSpecs) > 0 {
		return nil, errors.Errorf("%s is a pod spec, and the CRD declares no spec: a definition of such a kind lists no podSpecs path, so its pods cannot be checked", topPath(rec.PodSpecs[0]))
	}
	for _, p := range rec.PodSpecs {
		if !slices.Contains(podSpecs, p) {
			podSpecs = append(podSpecs, p)
		}
	}
	if len(podSpecs) > 0 {
		holders, err := checkPodSpecs(s, podSpecs)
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
	if noSpec {
		// A recognized node of a stated class would need a marker, which this kind cannot list.
		for _, m := range usableMarkers(read, markers, rec.Markers, podSpecs) {
			if slices.Contains(markers.Stated, m.Class) {
				return nil, errors.Errorf("%s holds what a %s marker reads, and a definition of a kind with no spec lists no marker: leave %s out of spec.markerClasses; a policy that bounds it then refuses the type at build", topPath(m.Path), m.Class, m.Class)
			}
		}
	} else {
		addRecognizedMarkers(s, markers, rec.Markers, podSpecs, bounds)
	}
	hints := hintsOf(read, rec, podSpecs, markers)

	defaulted := s.DeepCopy()
	if err := defaulting.PruneDefaults(defaulted); err != nil {
		return nil, errors.Wrap(err, "pruning the defaults of the CRD schema")
	}

	return &Handler{
		typeName:      doc.Metadata.Name,
		identity:      oam.TypeID{Name: strings.ToLower(doc.Spec.Emits.Kind) + "." + group, Version: version},
		apiVersion:    doc.Spec.Emits.APIVersion,
		kind:          doc.Spec.Emits.Kind,
		clusterScoped: crd.Spec.Scope == apiextv1.ClusterScoped,
		noSpec:        noSpec,
		spec:          spec,
		bounds:        bounds,
		podSpecs:      podSpecs,
		markers:       markers,
		hints:         hints,
		structural:    s,
		defaulted:     defaulted,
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
// A default the CRD declares anywhere on or above the node is no concern of the walk: the policy
// reads the object with the CRD's defaults applied (Handler.PolicyView).
func podSpecInSchema(root *structural.Structural, steps []components.PodSpecStep) error {
	cur, at, stopped, err := schemaNodeAt(root, steps)
	if err != nil || stopped {
		return err
	}
	declared := declaredType(cur)
	if declared != "" && declared != "object" {
		return errors.Errorf("the CRD declares %s as %s, and a pod spec is an object", at, declared)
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
// path where the declared schema shows that it names none (podSpecInSchema describes the
// rules). It is the one walk of a podSpecs path and of a marker path, so a definition's paths
// are read alike (go-kure/launcher#1818). It returns the node and its path; stopped is true
// where the walk ended at a node the CRD leaves open, which accepts the rest of the path and
// has no node of its own to judge.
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
				return nil, "", true, nil
			default:
				return nil, "", false, errors.Errorf("the CRD declares no %s", at)
			}
		}
		cur = &child
		switch {
		case step.Items:
			if err := typedAs(cur, at, "array"); err != nil {
				return nil, "", false, err
			}
			if cur.Items == nil {
				if schemaIsOpen(cur) {
					// A node of no declared type that preserves unknown fields has no items schema.
					return nil, "", true, nil
				}
				return nil, "", false, errors.Errorf("the CRD declares %s as no array", at)
			}
			cur, at = cur.Items, at+"[]"
		case step.Values:
			if err := typedAs(cur, at, "object"); err != nil {
				return nil, "", false, err
			}
			if cur.AdditionalProperties == nil || cur.AdditionalProperties.Structural == nil {
				if schemaIsOpen(cur) {
					return nil, "", true, nil
				}
				return nil, "", false, errors.Errorf("the CRD declares %s as no map", at)
			}
			cur, at = cur.AdditionalProperties.Structural, at+"{}"
		}
	}
	return cur, at, false, nil
}

// markerInSchema follows a marker's path through the CRD and refuses it where it names no
// node, and where the node's declared type cannot hold the class. A node the CRD leaves
// open accepts the path, as for podSpecs, and the build judges the value found there.
func markerInSchema(root *structural.Structural, steps []components.PodSpecStep, class components.MarkerClass) error {
	cur, at, stopped, err := schemaNodeAt(root, steps)
	if err != nil || stopped {
		return err
	}
	return markerTypeFits(cur, at, class)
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
	case components.MarkerResources, components.MarkerClaimSpec:
		need, fits = "an object", declared == "object"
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

// addRecognizedMarkers adds to markers the nodes recognition read as a marker of a class the
// definition states, so that a node the author did not write down is held to the check of its class
// all the same. Recognition states no class: a class the document leaves out stays unstated, and
// the policy refuses it where it bounds it. A node is not added below a pod spec, which the pod
// policy already reads whole (a container's image, its resources, the volumes), where the path
// is already a marker, where the CRD does not show a node that can hold the class, or where the
// path does not read.
func addRecognizedMarkers(root *structural.Structural, markers *components.FieldMarkers, found []recognizedMarker, podSpecs []string, bounds map[string][]oam.RefusalClass) {
	for _, m := range usableMarkers(root, markers, found, podSpecs) {
		if !slices.Contains(markers.Stated, m.Class) ||
			slices.ContainsFunc(markers.Fields, func(f components.FieldMarker) bool { return f.Path == m.Path }) {
			continue
		}
		steps, _ := components.ParsePodSpecPath(m.Path)
		markers.Fields = append(markers.Fields, components.FieldMarker{Path: m.Path, Class: m.Class})
		holder := steps[1].Key
		bounds[holder] = slices.Concat(bounds[holder], components.MarkerBounds(m.Class))
	}
}

// usableMarkers returns the recognized markers a definition could hold whatever classes it states:
// none below a pod spec, none for the resources of a claim spec, none whose path is already a marker,
// none the CRD shows no node of the class for, and none whose path does not read. The resources of a
// claim spec are what it requests of storage, not the cpu and memory of a container; a claim spec the
// author marked counts as one, though its schema may not show it so.
func usableMarkers(root *structural.Structural, markers *components.FieldMarkers, found []recognizedMarker, podSpecs []string) []recognizedMarker {
	claimResources := map[string]bool{}
	for _, m := range found {
		if m.Class == components.MarkerClaimSpec {
			claimResources[m.Path+".resources"] = true
		}
	}
	for _, f := range markers.Fields {
		if f.Class == components.MarkerClaimSpec {
			claimResources[f.Path+".resources"] = true
		}
	}
	var out []recognizedMarker
	for _, m := range found {
		if underAPodSpec(m.Path, podSpecs) || m.Class == components.MarkerResources && claimResources[m.Path] ||
			slices.ContainsFunc(markers.Fields, func(f components.FieldMarker) bool { return f.Path == m.Path }) {
			continue
		}
		steps, err := components.ParsePodSpecPath(m.Path)
		if err != nil || markerInSchema(root, steps, m.Class) != nil {
			continue
		}
		out = append(out, m)
	}
	return out
}

// underAPodSpec reports whether path is a node of one of the pod spec paths, or sits below one.
func underAPodSpec(path string, podSpecs []string) bool {
	for _, p := range podSpecs {
		if rest, ok := strings.CutPrefix(path, p); ok && (rest == "" || strings.ContainsRune(".[{", rune(rest[0]))) {
			return true
		}
	}
	return false
}

// typedAs errors when the node's declared type cannot hold what the step names.
func typedAs(s *structural.Structural, at, want string) error {
	if s.Type != "" && s.Type != want {
		return errors.Errorf("the CRD declares %s as %s, which cannot be stepped into as %s", at, s.Type, want)
	}
	return nil
}

// objectOwnKeys are the top-level keys of an object that a component of a CRD with no spec never
// authors: launcher sets the first three, and the cluster owns status.
var objectOwnKeys = []string{"apiVersion", "kind", "metadata", "status"}

// ownFields is the root schema of a CRD with no spec, reduced to the fields a component
// authors: the root's declared properties without objectOwnKeys, with its required list and its
// openness as they are (only a published name is read from the list).
func ownFields(root *apiext.JSONSchemaProps) apiext.JSONSchemaProps {
	out := *root
	out.Properties = make(map[string]apiext.JSONSchemaProps, len(root.Properties))
	for name, p := range root.Properties {
		if !slices.Contains(objectOwnKeys, name) {
			out.Properties[name] = p
		}
	}
	return out
}

// asSpec is the schema of a CRD with no spec as recognition reads it: the fields a component
// authors, in the place of a spec. A path found in it starts with a "spec." the object does not
// have, which topPath takes off.
func asSpec(root *structural.Structural) *structural.Structural {
	object := structural.Generic{Type: "object"}
	fields := maps.Clone(root.Properties)
	maps.DeleteFunc(fields, func(name string, _ structural.Structural) bool { return isObjectOwnKey(name) })
	return &structural.Structural{Generic: object, Properties: map[string]structural.Structural{
		"spec": {Generic: object, Properties: fields},
	}}
}

// isObjectOwnKey reports whether name is one of objectOwnKeys in any case, so a name no
// component can author.
func isObjectOwnKey(name string) bool {
	return slices.ContainsFunc(objectOwnKeys, func(own string) bool { return strings.EqualFold(own, name) })
}

// topPath is the path from the object's top level of a path found in the schema asSpec made.
func topPath(path string) string { return strings.TrimPrefix(path, "spec.") }

// topLevelProperties is the schema the build reads: the top level of the CRD's
// spec, its nested shape left open and checked in full by the CRD validator. A
// property of no declared type (the CRD leaves it to
// x-kubernetes-preserve-unknown-fields) accepts any value.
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

// depth says where a node is below the spec. It decides how the node's null is
// published, where the node states no type (nodeSchema).
type depth int

const (
	// atProperty is a property of the spec, and atItem an item of one that is a
	// list. The build reads a null there itself.
	atProperty depth = iota
	atItem
	// deeper is every other node: a null there is the CRD validator's to answer.
	deeper
)

// declaredProperties publishes the properties node declares, each to its full depth
// (go-kure/launcher#2069), all from the CRD. It is for a form: the build reads
// topLevelProperties.
func declaredProperties(node apiext.JSONSchemaProps, at depth) map[string]oam.PropertySchema {
	out := make(map[string]oam.PropertySchema, len(node.Properties))
	for name, p := range node.Properties {
		field := nodeSchema(p, at)
		field.Required = slices.Contains(node.Required, name)
		out[name] = field
	}
	return out
}

// nodeSchema publishes one node. An object is published open, declared fields or
// not: the build prunes a field the CRD does not declare and refuses it in its own
// words. A node of no declared type (x-kubernetes-preserve-unknown-fields)
// accepts any value, and a null too where it is deeper than a property and its
// list items. Map values are published for an object alone.
func nodeSchema(p apiext.JSONSchemaProps, at depth) oam.PropertySchema {
	untyped := p.Type == "" && !p.XIntOrString
	s := oam.PropertySchema{Description: p.Description, Nullable: p.Nullable || untyped && at == deeper}
	if p.XIntOrString {
		s.Types = []oam.PropertyType{oam.PropertyTypeString, oam.PropertyTypeInteger}
		return s
	}
	s.Type = oam.PropertyType(p.Type)
	if len(p.Properties) > 0 {
		s.Properties = declaredProperties(p, deeper)
	}
	if p.Items != nil && p.Items.Schema != nil {
		item := nodeSchema(*p.Items.Schema, min(at+1, deeper))
		s.Items = &item
	}
	if p.Type != "object" {
		return s
	}
	if p.AdditionalProperties != nil && p.AdditionalProperties.Schema != nil {
		value := nodeSchema(*p.AdditionalProperties.Schema, deeper)
		s.AdditionalPropertiesSchema = &value
	} else {
		s.AdditionalProperties = true
	}
	return s
}

// TypeName is the component type the document declares.
func (h *Handler) TypeName() string { return h.typeName }

// Hints returns the warnings of the load (go-kure/launcher#1833), each "<path>: <text>" with the path of a
// node of the CRD's spec in the grammar of the markers, sorted by path. They name a node the definition does
// not cover, where a podSpecs path or a marker may be wanted, and they change no check. For a CRD with no
// spec the path starts at the object's top level, so it is no marker path, and the node is one no definition
// can list. The slice is the caller's.
func (h *Handler) Hints() []string {
	out := make([]string, len(h.hints))
	for i, hint := range h.hints {
		out[i] = hint.Path + ": " + hint.Text
	}
	return out
}

// Identity is the type identity a model names the type by: <kind>.<group>@<version>.
func (h *Handler) Identity() oam.TypeID { return h.identity }

// ContractMetadata (oam.ContractDescriber) states the contract of the type: the handler builds
// one object of the emitted kind from the authored properties, composing no other component
// type, so it is a base type (oam.LevelBase). Its family and version are its identity's
// (go-kure/launcher#1871).
func (h *Handler) ContractMetadata() oam.ContractMetadata {
	return oam.ContractMetadata{Family: h.identity.Name, Version: h.identity.Version, Level: oam.LevelBase}
}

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

// PropertySchema is the published schema of the CRD's spec, or of the object's own
// fields for a CRD with no spec, to full depth. Each call builds it anew, so it is
// the caller's to change: the handler may be shared (see Handler). The classes sit
// on the top-level property that holds a path: a consumer reads them there,
// whatever the node below.
func (h *Handler) PropertySchema() map[string]oam.PropertySchema {
	return oam.DeclareBounds(declaredProperties(h.spec, atProperty), h.bounds)
}

// BuildPropertySchema (oam.BuildSchemaProvider) is the schema the build judges
// and rewrites a component's properties by: PropertySchema's top level alone.
// Each call builds it anew.
func (h *Handler) BuildPropertySchema() map[string]oam.PropertySchema {
	return oam.DeclareBounds(topLevelProperties(h.spec), h.bounds)
}

// object is the custom resource the component authors: its properties as the spec, or, for a
// CRD with no spec, as the fields of its top level. The map is new, and holds the component's
// own values.
func (h *Handler) object(component *oam.Component) (map[string]any, error) {
	object := map[string]any{
		"apiVersion": h.apiVersion,
		"kind":       h.kind,
		"metadata":   map[string]any{"name": component.Name},
	}
	if !h.noSpec {
		// A component that authors no properties has the empty spec, never a null one.
		spec := component.Properties
		if spec == nil {
			spec = map[string]any{}
		}
		object["spec"] = spec
		return object, nil
	}
	for _, key := range slices.Sorted(maps.Keys(component.Properties)) {
		// The match is case-insensitive, as the API server's decode of the identity is.
		if isObjectOwnKey(key) {
			return nil, errors.Errorf("component %q: %s: not authorable: launcher sets the object's apiVersion, kind and metadata (its name is the component's), and status is the cluster's", component.Name, key)
		}
		object[key] = component.Properties[key]
	}
	return object, nil
}

// ToApplicationConfig checks the properties as the custom resource's spec, or as its top-level
// fields for a CRD with no spec, and emits the object through the passthrough handler.
func (h *Handler) ToApplicationConfig(component *oam.Component, namespace string) (stack.ApplicationConfig, error) {
	authored, err := h.object(component)
	if err != nil {
		return nil, err
	}
	// The validator and the pruner read JSON values (int64, float64), not the Go
	// values a YAML decode gives.
	encoded, err := json.Marshal(authored)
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
	// Nothing above changed authored: the checks read the JSON copy of it.
	// Always stated, false included: unset, passthrough would let its own table of
	// kinds decide a scope the pinned CRD has already settled.
	properties := map[string]any{"object": authored, "clusterScoped": h.clusterScoped}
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
	// The API server adds the CRD's defaults after the build, so the policy reads the object with
	// them applied (go-kure/launcher#1833).
	passthrough.PolicyView = h.applyDefaults
	// Always set: a definition that states no class is refused where the policy bounds one.
	passthrough.Markers = &components.FieldMarkers{
		Stated: slices.Clone(h.markers.Stated),
		Fields: slices.Clone(h.markers.Fields),
	}
	return passthrough, nil
}

// applyDefaults adds to object, the JSON form of the whole custom resource, what the API server
// stores for it beyond what was authored: the defaults of the CRD's structural schema, pruned
// and applied by the API server's own algorithm. It is the PolicyView of the config this handler makes, so the pod spec
// and marker checks read the object the cluster will run, and nothing else sees the defaults.
func (h *Handler) applyDefaults(object map[string]any) {
	defaulting.Default(object, h.defaulted)
}

// Register makes the definition's type authorable on t and declares its identity, so
// that a model can name the type in spec.components. It refuses a type name t already holds, and an
// identity whose short or qualified name is a handler or a lowering rule registered under it
// that no declared type claims.
func Register(t *oam.Transformer, h *Handler) (err error) {
	// A declared identity or a registered handler holds the name.
	held, resolveErr := t.ResolveComponentType(h.typeName)
	_, registered := t.ComponentHandlerFor(h.typeName)
	if resolveErr == nil {
		// A declared type answers to the name, a model's short name for one: say which.
		return errors.Errorf("component definition: the Component Kind %q is already declared, as %s", h.typeName, held)
	}
	if registered {
		return errors.Errorf("component definition: the Component Kind %q is already declared", h.typeName)
	}
	// The identity is also known by its short name and by its qualified name, which would
	// take over a plain key of that name, a handler or a lowering rule, that no declared
	// type claims. A declared type that holds the name is another type or another version,
	// and the resolver and CheckComponentTypes judge that.
	short := h.identity.ShortName()
	if holdsUnclaimedPlainKey(t, short) {
		return errors.Errorf("component definition %q: the short name %q of %s is a Component Kind that is already registered", h.typeName, short, h.identity)
	}
	if name := h.identity.Name; name != short && holdsUnclaimedPlainKey(t, name) {
		return errors.Errorf("component definition %q: the qualified name %q of %s is a Component Kind that is already registered", h.typeName, name, h.identity)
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
