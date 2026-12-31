package kurel

import (
	"bytes"
	"cmp"
	"context"
	"encoding/binary"
	stderrors "errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"math"
	"path"
	"reflect"
	"slices"
	"strings"
	"unicode"
	"unicode/utf16"

	"go.yaml.in/yaml/v3"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/model"
)

// maxDataFile is the most a data file holds: the limit of a ConfigMap.
const maxDataFile = 1 << 20

// clusterProfileKind is the one other kind of the API group a package may hold:
// as a data file that an example names.
const clusterProfileKind = "ClusterProfile"

// packageKinds holds the kinds of a package document. The value is false for a
// kind that the format names and this loader does not read yet.
var packageKinds = map[string]bool{
	PackageKind:           true,
	model.Kind:            true,
	model.TraitKind:       true,
	"ComponentDefinition": true,
	"PackagePart":         false,
	"Schema":              false,
}

// Load reads the package in fsys, whatever its file layout.
//
// A package document is a YAML document of the launcher API group with a package
// kind, in a .yaml, .yml or .json file. A file that holds one holds nothing
// else. Every other file is data, a file of another API group included. A file
// or directory whose name starts with a dot is not part of the package, and a
// symlink or any other special file is refused.
//
// The Package document is decoded strictly: an unknown field fails with its
// line. A document of another kind is kept as written. Two documents of one kind
// and name are refused. No expression is evaluated.
//
// A file system error ends the load at once. Otherwise Load reads all files, and
// the error joins every failure it found, ordered by path and line. A Package
// that fails a check of its YAML is not decoded, so fixing it can show more.
func Load(ctx context.Context, fsys fs.FS) (*Package, error) {
	l := newLoader()
	err := fs.WalkDir(fsys, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return errors.Wrapf(err, "reading %q", name)
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		switch {
		case name == ".":
			return nil
		case strings.HasPrefix(d.Name(), "."):
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		case d.IsDir():
			return nil
		case !d.Type().IsRegular():
			l.fail(name, 0, "not a regular file: a package holds no symlink or other special file")
			return nil
		}
		return l.readFile(fsys, name)
	})
	if err != nil {
		return nil, errors.Wrap(err, "loading package")
	}
	return l.finish(ctx)
}

// LoadDocuments reads a package stored as documents: each element is a YAML
// stream of package documents, and the data files are inline in the spec.files
// of the Package. It gives the same package as Load, and names the element an
// error is about as documents[i].
func LoadDocuments(ctx context.Context, documents [][]byte) (*Package, error) {
	l := newLoader()
	for i, data := range documents {
		if err := ctx.Err(); err != nil {
			return nil, errors.Wrap(err, "loading package")
		}
		l.read(fmt.Sprintf("documents[%d]", i), data, true)
	}
	return l.finish(ctx)
}

// loader gathers the documents and data files of one package, and what is wrong
// with them.
type loader struct {
	documents []packageDocument
	// packages holds where each Package document stands, and passed says whether
	// it passed the checks of its node tree.
	packages []packageSource
	data     map[string][]byte
	onDisk   map[string]bool
	// profiles lists the data files that hold a ClusterProfile.
	profiles []profileFile
	failures []failure
}

// packageSource is one Package document in the stream it stands in.
type packageSource struct {
	path   string
	line   int
	data   []byte
	index  int
	node   *yaml.Node
	passed bool
}

// profileFile is a data file that holds a ClusterProfile, and where an error
// about it points: path, line and the words before the message.
type profileFile struct {
	name string
	path string
	line int
	at   string
}

type failure struct {
	path string
	line int
	msg  string
	help *errors.Help
}

func newLoader() *loader {
	return &loader{data: map[string][]byte{}, onDisk: map[string]bool{}}
}

func (l *loader) fail(path string, line int, format string, args ...any) {
	l.failures = append(l.failures, failure{path: path, line: line, msg: fmt.Sprintf(format, args...)})
}

// withHelp gives the failure recorded last what a person is told beside it.
func (l *loader) withHelp(help errors.Help) {
	l.failures[len(l.failures)-1].help = &help
}

// failErr records err for path, reading the line out of a message that starts
// with one.
func (l *loader) failErr(path string, msg string) {
	var line int
	if _, err := fmt.Sscanf(msg, "line %d:", &line); err == nil {
		_, msg, _ = strings.Cut(msg, ": ")
	}
	l.fail(path, line, "%s", msg)
}

// failField records a refusal of a field of the Package document src, at the line of
// that field, and with no line where the field is not found.
func (l *loader) failField(src packageSource, err error) {
	line := 0
	var fe *model.FieldError
	if stderrors.As(err, &fe) {
		line = lineOfField(src.node.Content[0], fe.Path)
	}
	l.fail(src.path, line, "%s", err)
}

// readFile reads one regular file of a package directory.
func (l *loader) readFile(fsys fs.FS, name string) error {
	l.onDisk[name] = true
	if strings.ContainsFunc(name, unicode.IsControl) {
		l.fail(fmt.Sprintf("%q", name), 0, "the name holds a control character")
		return nil
	}
	f, err := fsys.Open(name)
	if err != nil {
		return errors.Wrapf(err, "reading %q", name)
	}
	defer func() { _ = f.Close() }()
	var r io.Reader = f
	isYAML := isYAMLName(name)
	if !isYAML {
		// One byte more than a data file holds, so that a longer one is seen.
		r = io.LimitReader(f, maxDataFile+1)
	}
	data, err := io.ReadAll(r)
	if err != nil {
		return errors.Wrapf(err, "reading %q", name)
	}
	if !isYAML {
		l.addData(name, data)
		return nil
	}
	l.read(name, data, false)
	return nil
}

func (l *loader) addData(name string, data []byte) {
	if len(data) > maxDataFile {
		l.fail(name, 0, "a data file holds at most 1 MiB")
		return
	}
	l.data[name] = data
}

// read sorts one YAML stream: package documents, or a data file. stored is true
// for a stream that LoadDocuments was given, which holds package documents only.
func (l *loader) read(name string, data []byte, stored bool) {
	nodes, err := decodeStream(data)
	if err != nil {
		// A file that is no YAML is data, unless it is a broken package document.
		if stored || bytes.Contains(utf8Stream(data), []byte(kurelDomain)) {
			l.failErr(name, err.Error())
			return
		}
		l.addData(name, data)
		return
	}
	type foreign struct {
		versionAt, kindAt int
		apiVersion, kind  string
	}
	var others []foreign
	packageFile, profile := stored, false
	for index, node := range nodes {
		if isEmptyDocument(node) {
			continue
		}
		line := node.Content[0].Line
		versionAt := cmp.Or(lineOfField(node.Content[0], "apiVersion"), line)
		kindAt := cmp.Or(lineOfField(node.Content[0], "kind"), line)
		if err := hiddenHeader(node); err != nil {
			l.failErr(name, err.Error())
			continue
		}
		apiVersion, kind := scalarField(node.Content[0], "apiVersion"), scalarField(node.Content[0], "kind")
		ours := strings.HasPrefix(apiVersion, kurelDomain+"/")
		loaded, known := packageKinds[kind]
		switch {
		case ours && apiVersion != oam.SupportedAPIVersion:
			l.fail(name, versionAt, "apiVersion %q, want %q", apiVersion, oam.SupportedAPIVersion)
		case ours && known && !loaded:
			packageFile = true
			l.fail(name, kindAt, "kind %q is not supported yet", kind)
		case ours && known:
			packageFile = true
			l.addDocument(name, data, index, node, kind)
		case ours && kind == clusterProfileKind && !stored:
			profile = true
			others = append(others, foreign{versionAt, kindAt, apiVersion, kind})
		case ours:
			l.fail(name, kindAt, "kind %q is not a package kind", kind)
		default:
			others = append(others, foreign{versionAt, kindAt, apiVersion, kind})
		}
	}
	if !packageFile {
		if profile {
			l.profiles = append(l.profiles, profileFile{name: name, path: name})
		}
		l.addData(name, data)
		return
	}
	for _, o := range others {
		if o.apiVersion == oam.SupportedAPIVersion {
			l.fail(name, o.kindAt, "kind %q is not a package kind", o.kind)
			continue
		}
		l.fail(name, o.versionAt, "apiVersion %q is not the package API group: a file of package documents holds nothing else", o.apiVersion)
	}
}

// hiddenHeader fails for a document whose apiVersion and kind read as the API
// group only through an alias, a merge key or a tag: it could be a package
// document that would pass as data.
func hiddenHeader(node *yaml.Node) error {
	m := node.Content[0]
	if m.Kind != yaml.MappingNode {
		return nil
	}
	// Only the pairs that can give the header are decoded.
	pairs := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map", Line: m.Line}
	for i := 0; i+1 < len(m.Content); i += 2 {
		k := m.Content[i]
		key := k
		if k.Kind == yaml.AliasNode {
			key = k.Alias
		}
		if key.Value == "apiVersion" || key.Value == "kind" || k.ShortTag() == "!!merge" {
			pairs.Content = append(pairs.Content, k, m.Content[i+1])
		}
	}
	var header struct {
		APIVersion string `yaml:"apiVersion"`
		Kind       string `yaml:"kind"`
	}
	// A header that does not decode is judged as it is written.
	if err := pairs.Decode(&header); err != nil {
		return nil //nolint:nilerr // not a header YAML can read, so it hides nothing
	}
	if !strings.HasPrefix(header.APIVersion, kurelDomain+"/") ||
		header.APIVersion == scalarField(m, "apiVersion") && header.Kind == scalarField(m, "kind") {
		return nil
	}
	if err := model.RefuseIndirection(node); err != nil {
		return err
	}
	return errors.Errorf("line %d: apiVersion and kind must be written as plain strings", m.Line)
}

// inline sorts one YAML file of spec.files. It is data: a package document
// stands in the stream or in a file of its own, never here.
func (l *loader) inline(src packageSource, name string, data []byte) {
	line := lineAt(src.node, "spec", "files", name)
	// The name stands in every message about the file, so a long one is cut.
	at := fmt.Sprintf("spec.files: %q", clip(name))
	nodes, err := decodeStream(data)
	if err != nil {
		if bytes.Contains(data, []byte(kurelDomain)) {
			l.fail(src.path, line, "%s: %s", at, err)
		}
		return
	}
	profile := false
	for _, node := range nodes {
		if isEmptyDocument(node) {
			continue
		}
		if err := hiddenHeader(node); err != nil {
			l.fail(src.path, line, "%s: %s", at, err)
			continue
		}
		apiVersion, kind := scalarField(node.Content[0], "apiVersion"), scalarField(node.Content[0], "kind")
		switch {
		case !strings.HasPrefix(apiVersion, kurelDomain+"/"):
		case apiVersion == oam.SupportedAPIVersion && kind == clusterProfileKind:
			profile = true
		default:
			l.fail(src.path, line, "%s: holds a launcher document of kind %q: spec.files holds data files only", at, kind)
		}
	}
	if profile {
		l.profiles = append(l.profiles, profileFile{name: name, path: src.path, line: line, at: at + ": "})
	}
}

// clip cuts a name that a message repeats to 64 bytes.
func clip(name string) string {
	if len(name) > 64 {
		return name[:64] + "..."
	}
	return name
}

// addDocument checks one package document and keeps it.
func (l *loader) addDocument(name string, data []byte, index int, node *yaml.Node, kind string) {
	line := node.Content[0].Line
	before := len(l.failures)
	if err := model.RefuseIndirection(node); err != nil {
		l.failErr(name, err.Error())
	} else {
		checkValues(node, func(line int, format string, args ...any) { l.fail(name, line, format, args...) })
	}
	// After the check, which refuses a key that is no string: here only a date changes, to its
	// text, so that a quoted and an unquoted date are one content.
	if len(l.failures) == before {
		if _, err := oam.ReadAuthored(node); err != nil {
			l.failErr(name, err.Error())
		}
	}
	passed := len(l.failures) == before
	// The path annotation says where a packed document goes back to.
	metadata := field(node.Content[0], "metadata")
	if metadata != nil {
		if annotations := field(metadata, "annotations"); annotations != nil && field(annotations, pathAnnotation) != nil {
			v := field(annotations, pathAnnotation)
			if p := v.Value; v.ShortTag() != "!!str" || !insidePackage(p) {
				l.fail(name, v.Line, "metadata.annotations: %s %q is outside the package", pathAnnotation, p)
			}
		}
	}
	if kind == PackageKind {
		l.packages = append(l.packages, packageSource{path: name, line: line, data: data, index: index, node: node, passed: passed})
		return
	}
	var documentName string
	if metadata != nil {
		// A null or a number reads as its text, which is not a name.
		if v := field(metadata, "name"); v != nil && v.ShortTag() == "!!str" {
			documentName = v.Value
		}
	}
	if documentName == "" || strings.ContainsFunc(documentName, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) {
		l.fail(name, cmp.Or(lineOfField(node.Content[0], "metadata.name"), line), "metadata.name is required and is a string that holds no space")
		return
	}
	l.documents = append(l.documents, packageDocument{kind: kind, name: documentName, path: name, line: line, node: node})
}

// utf8Stream returns a UTF-16 stream, which its byte order mark tells, as UTF-8,
// and every other stream as it is, without a byte order mark.
func utf8Stream(data []byte) []byte {
	var order binary.ByteOrder
	switch {
	case bytes.HasPrefix(data, []byte{0xff, 0xfe}):
		order = binary.LittleEndian
	case bytes.HasPrefix(data, []byte{0xfe, 0xff}):
		order = binary.BigEndian
	default:
		return bytes.TrimPrefix(data, []byte("\ufeff"))
	}
	units := make([]uint16, len(data)/2-1)
	for i := range units {
		units[i] = order.Uint16(data[2*i+2:])
	}
	return []byte(string(utf16.Decode(units)))
}

// finish assembles the package, unless ctx was cancelled meanwhile.
func (l *loader) finish(ctx context.Context) (*Package, error) {
	pkg, err := l.assemble()
	if cancelled := ctx.Err(); cancelled != nil {
		return nil, errors.Wrap(cancelled, "loading package")
	}
	return pkg, err
}

// ownDirs says that each of dirs holds one package: none is the directory that
// was loaded, comes twice or lies below another.
func ownDirs(dirs []string) bool {
	for i, dir := range dirs {
		if dir == "." {
			return false
		}
		for j, other := range dirs {
			if i != j && (other == dir || strings.HasPrefix(other, dir+"/")) {
				return false
			}
		}
	}
	return true
}

// assemble decodes the Package document, joins the inline files with the files
// on disk and checks every path a document states.
func (l *loader) assemble() (*Package, error) {
	var pkg *Package
	switch len(l.packages) {
	case 0:
		l.fail("", 0, "no Package document: a package holds exactly one")
		l.withHelp(errors.Help{Repair: "give the directory that holds the Package document."})
	case 1:
		pkg = l.decodePackage(l.packages[0])
	default:
		places := make([]string, len(l.packages))
		for i, p := range l.packages {
			places[i] = fmt.Sprintf("%s line %d", p.path, p.line)
		}
		list := strings.Join(places, ", ")
		l.fail("", 0, "more than one Package document: %s", list)
		help := errors.Help{Inline: ": " + list, Repair: "give the directory of one package.", ListLabel: "Package documents", Items: places}
		// Where each document is in a directory of its own, the directories are
		// what a person gives.
		dirs := make([]string, len(l.packages))
		for i, p := range l.packages {
			dirs[i] = path.Dir(p.path)
		}
		slices.Sort(dirs)
		if ownDirs(dirs) {
			help.ListLabel, help.Items, help.ItemsArePaths = "packages in it", dirs, true
		}
		l.withHelp(help)
	}
	if pkg != nil {
		l.joinFiles(pkg, l.packages[0])
		l.checkExamples(pkg, l.packages[0])
		if _, err := checkPackageInputs(pkg); err != nil {
			l.failField(l.packages[0], err)
		}
	}
	l.sortDocuments()
	if len(l.failures) > 0 {
		return nil, l.err()
	}
	pkg.documents = l.documents
	sum, err := digest(pkg.documents, pkg.Files)
	if err != nil {
		return nil, errors.Wrap(err, "loading package")
	}
	pkg.Digest = sum
	return pkg, nil
}

// sortDocuments orders the documents by kind and name, and refuses two of one
// kind and name. The Package documents are counted on their own.
func (l *loader) sortDocuments() {
	slices.SortStableFunc(l.documents, func(a, b packageDocument) int {
		return cmp.Or(cmp.Compare(a.kind, b.kind), cmp.Compare(a.name, b.name))
	})
	for i := 1; i < len(l.documents); i++ {
		a, b := l.documents[i-1], l.documents[i]
		if a.kind == b.kind && a.name == b.name && a.kind != PackageKind {
			l.fail("", 0, "more than one %s document named %q: %s line %d, %s line %d", a.kind, a.name, a.path, a.line, b.path, b.line)
		}
	}
}

// decodePackage decodes the Package strictly. It returns nil where the document
// did not pass the checks of its node tree or does not decode.
func (l *loader) decodePackage(src packageSource) *Package {
	if !src.passed {
		return nil
	}
	if err := model.RefuseNullElements(src.node.Content[0], reflect.TypeFor[Package]()); err != nil {
		l.failErr(src.path, err.Error())
		return nil
	}
	if err := model.RefuseEmptyText(src.node.Content[0]); err != nil {
		l.failField(src, err)
		return nil
	}
	l.refuseAnnotations(src)
	// The whole stream is decoded again, so that an error names the line of the file.
	dec := oam.NewAuthoredDecoder(src.data)
	for range src.index {
		if err := dec.Skip(); err != nil {
			l.failErr(src.path, err.Error())
			return nil
		}
	}
	var pkg Package
	if err := dec.Decode(&pkg); err != nil {
		var typeErr *yaml.TypeError
		if !stderrors.As(err, &typeErr) {
			l.failErr(src.path, err.Error())
			return nil
		}
		for _, msg := range typeErr.Errors {
			l.failErr(src.path, msg)
		}
		return nil
	}
	for _, err := range checkMetadata(pkg.Metadata) {
		l.failField(src, err)
	}
	l.documents = append(l.documents, packageDocument{kind: PackageKind, name: pkg.Metadata.Name, path: src.path, line: src.line, node: src.node})
	return &pkg
}

// refuseAnnotations fails for the annotations of a component, which a model's
// component has and a package's has not (docs/kurel/design.md §3.5).
func (l *loader) refuseAnnotations(src packageSource) {
	spec := field(src.node.Content[0], "spec")
	if spec == nil {
		return
	}
	components := field(spec, "components")
	if components == nil || components.Kind != yaml.SequenceNode {
		return
	}
	for _, c := range components.Content {
		for i := 0; c.Kind == yaml.MappingNode && i+1 < len(c.Content); i += 2 {
			if k := c.Content[i]; k.Value == "annotations" {
				l.fail(src.path, k.Line, "field annotations not found in component %q of a package: the metadata trait gives a component its labels and annotations", clip(scalarField(c, "id")))
			}
		}
	}
}

// joinFiles gives pkg the data files of the package: those on disk and those of
// spec.files, which it then drops.
func (l *loader) joinFiles(pkg *Package, src packageSource) {
	for _, name := range slices.Sorted(maps.Keys(pkg.Spec.Files)) {
		content := pkg.Spec.Files[name]
		fail := func(format string) {
			l.fail(src.path, lineAt(src.node, "spec", "files", name), format, name)
		}
		switch {
		case !insidePackage(name):
			fail("spec.files: %q is outside the package")
		case slices.ContainsFunc(strings.Split(name, "/"), func(s string) bool { return strings.HasPrefix(s, ".") }):
			fail("spec.files: %q holds a name that starts with a dot")
		case l.onDisk[name]:
			fail("spec.files: %q is also a file on disk: a path is in one of the two places only")
		case content == nil:
			fail("spec.files: %q: is null, want a string or a mapping with the one key base64")
		case len(*content) > maxDataFile:
			fail("spec.files: %q: a data file holds at most 1 MiB")
		default:
			l.data[name] = *content
			if isYAMLName(name) {
				l.inline(src, name, *content)
			}
		}
	}
	pkg.Spec.Files = nil
	pkg.Files = l.data
}

// checkExamples checks that the paths the examples state name data files, and
// that every ClusterProfile of the package is a profile of one.
func (l *loader) checkExamples(pkg *Package, src packageSource) {
	check := func(line int, at, name string) {
		_, isData := pkg.Files[name]
		switch {
		case !insidePackage(name):
			l.fail(src.path, line, "%s: %q is outside the package", at, name)
		case !isData:
			l.fail(src.path, line, "%s: %q is no data file of the package", at, name)
		}
	}
	profiles := map[string]bool{}
	for _, name := range slices.Sorted(maps.Keys(pkg.Spec.Examples)) {
		example := pkg.Spec.Examples[name]
		// The name stands in every message about the example, so a long one is cut.
		at := "spec.examples." + clip(name)
		for i, values := range example.Values {
			check(lineAt(src.node, "spec", "examples", name, "values", i), fmt.Sprintf("%s.values[%d]", at, i), values)
		}
		if example.Profile == "" {
			l.fail(src.path, lineOfField(src.node.Content[0], "spec.examples."+name+".profile"), "%s.profile: is required", at)
			continue
		}
		check(lineAt(src.node, "spec", "examples", name, "profile"), at+".profile", example.Profile)
		profiles[example.Profile] = true
	}
	for _, p := range l.profiles {
		if !profiles[p.name] {
			l.fail(p.path, p.line, "%sholds a ClusterProfile, which a package may hold only at a path an example names as profile", p.at)
		}
	}
}

// err joins the failures, ordered by path and then line.
func (l *loader) err() error {
	slices.SortStableFunc(l.failures, func(a, b failure) int {
		return cmp.Or(cmp.Compare(a.path, b.path), cmp.Compare(a.line, b.line))
	})
	found := make([]error, len(l.failures))
	for i, f := range l.failures {
		msg := f.msg
		if f.line > 0 {
			msg = fmt.Sprintf("line %d: %s", f.line, msg)
		}
		if f.path != "" {
			msg = f.path + ": " + msg
		}
		found[i] = errors.New(msg)
		if f.help != nil {
			found[i] = errors.WithHelp(found[i], *f.help)
		}
	}
	return stderrors.Join(found...)
}

// insidePackage reports whether name is a path of a file of a package: relative,
// with no `.` or `..` element and no control character.
func insidePackage(name string) bool {
	return name != "." && fs.ValidPath(name) && !strings.ContainsFunc(name, unicode.IsControl)
}

// isYAMLName reports whether a file of this name can hold package documents.
func isYAMLName(name string) bool {
	return slices.Contains([]string{".yaml", ".yml", ".json"}, path.Ext(name))
}

// lineAt follows keys, a string for a mapping key and an int for a list index,
// from the document node doc and returns the line of the last node it found.
func lineAt(doc *yaml.Node, keys ...any) int {
	n := doc.Content[0]
	for _, key := range keys {
		var next *yaml.Node
		switch k := key.(type) {
		case string:
			next = field(n, k)
		case int:
			if n.Kind == yaml.SequenceNode && k < len(n.Content) {
				next = n.Content[k]
			}
		}
		if next == nil {
			break
		}
		n = next
	}
	return n.Line
}

// decodeStream reads the documents of a YAML stream as node trees.
func decodeStream(data []byte) ([]*yaml.Node, error) {
	dec := yaml.NewDecoder(bytes.NewReader(data))
	var nodes []*yaml.Node
	for {
		var node yaml.Node
		switch err := dec.Decode(&node); {
		case stderrors.Is(err, io.EOF):
			return nodes, nil
		case err != nil:
			return nil, err
		}
		nodes = append(nodes, &node)
	}
}

func isEmptyDocument(n *yaml.Node) bool {
	return len(n.Content) == 0 || n.Content[0].Kind == yaml.ScalarNode && n.Content[0].ShortTag() == "!!null"
}

// field returns the value of the key name of the mapping n, or nil.
func field(n *yaml.Node, name string) *yaml.Node {
	if n.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		if k := n.Content[i]; k.Kind == yaml.ScalarNode && k.Value == name {
			return n.Content[i+1]
		}
	}
	return nil
}

// scalarField returns the text of the scalar value of the key name, or "".
func scalarField(n *yaml.Node, name string) string {
	if v := field(n, name); v != nil && v.Kind == yaml.ScalarNode {
		return v.Value
	}
	return ""
}

// checkValues reports what a package document may not hold, because it has no
// JSON form: a key that is null or no string, a key written twice, a tag of its
// own, NaN and Inf. The tree holds no alias.
func checkValues(n *yaml.Node, report func(line int, format string, args ...any)) {
	switch tag := n.ShortTag(); {
	case n.Kind == yaml.MappingNode && tag != "!!map", n.Kind == yaml.SequenceNode && tag != "!!seq":
		report(n.Line, "tag %q is not supported", tag)
	case n.Kind == yaml.ScalarNode:
		switch tag {
		// A plain `<<` as a value is the string, although yaml.v3 tags it !!merge.
		case "!!str", "!!merge":
		case "!!null", "!!bool", "!!int", "!!float", "!!timestamp":
			// A value that does not fit its tag is found here, where its line is
			// known.
			var v any
			if err := n.Decode(&v); err != nil {
				report(n.Line, "%s", strings.TrimPrefix(err.Error(), "yaml: "))
			} else if f, ok := v.(float64); ok && (math.IsNaN(f) || math.IsInf(f, 0)) {
				report(n.Line, "NaN and Inf are not supported")
			}
		default:
			report(n.Line, "tag %q is not supported", tag)
		}
	}
	if n.Kind != yaml.MappingNode {
		for _, child := range n.Content {
			checkValues(child, report)
		}
		return
	}
	seen := make(map[string]bool, len(n.Content)/2)
	for i := 0; i+1 < len(n.Content); i += 2 {
		switch k := n.Content[i]; {
		// the refusal of oam.ReadAuthored, which this check answers before
		case k.Kind == yaml.ScalarNode && k.ShortTag() == "!!null":
			report(k.Line, "a mapping key is null: quote it to keep it as text, or remove the entry")
		case k.Kind != yaml.ScalarNode || k.ShortTag() != "!!str":
			report(k.Line, "a mapping key must be a string")
		case seen[k.Value]:
			report(k.Line, "duplicate mapping key %q", k.Value)
		default:
			seen[k.Value] = true
		}
		checkValues(n.Content[i+1], report)
	}
}
