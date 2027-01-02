package kurel

import (
	"bytes"
	stderrors "errors"
	"io"
	"maps"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/model"
)

// ValuesFile is one values file: Name is what a refusal calls it, Data its text.
type ValuesFile struct {
	Name string
	Data []byte
}

// Values is what a user gives a package: the files, applied in order, then each
// Set entry, a "path=value", applied in order. Maps merge key by key, a list or a
// scalar replaces, and a null removes the key, so that the default applies.
type Values struct {
	Files []ValuesFile
	Set   []string
}

// ProfileSource is the Cluster Profile a package is used with, and the name a
// refusal calls it. A nil Profile is the empty profile.
type ProfileSource struct {
	Name    string
	Profile *oam.ClusterProfile
}

// fact is one fact and who states it.
type fact struct{ value, source string }

// The keys of the values that are no input.
const (
	factsKey   = "facts"
	presetsKey = "presets"
	secretsKey = "secrets"
)

// setPrefix begins the name a refusal gives a Set entry.
const setPrefix = "--set "

// merged is the values of all files and Set entries as one tree, and who wrote it.
type merged struct {
	tree  map[string]any
	wrote wrote
	// images follows the writes to each image input.
	images map[string]imageWrites
}

// wrote is the last source that wrote at or below a value, and for a map the same
// for each of its keys.
type wrote struct {
	source string
	keys   map[string]*wrote
	// removed says that source removed the value.
	removed bool
}

// mergeValues reads and merges values, typing each Set entry by inputs. images
// are the image inputs, as imageDefaults gives them. Each file is one source,
// and all Set entries together are one, since each writes one part.
func mergeValues(inputs map[string]oam.PropertySchema, images map[string]map[string]any, values Values) (*merged, error) {
	m := &merged{tree: map[string]any{}, wrote: wrote{keys: map[string]*wrote{}}, images: map[string]imageWrites{}}
	for _, f := range values.Files {
		tree, err := readValuesFile(f)
		if err != nil {
			return nil, err
		}
		if _, ok := tree[presetsKey]; ok {
			return nil, errors.Errorf("%s: %s: not supported yet", f.Name, presetsKey)
		}
		if err := m.readImages(images, tree, f.Name); err != nil {
			return nil, err
		}
		add(m.tree, tree, &m.wrote, f.Name)
		if err := m.endSource(images); err != nil {
			return nil, err
		}
	}
	for i, entry := range values.Set {
		path, text, ok := strings.Cut(entry, "=")
		segments := strings.Split(path, ".")
		if !ok || slices.Contains(segments, "") {
			// The entry is not printed: it may be a value alone.
			return nil, errors.Errorf("--set argument %d: want path=value", i+1)
		}
		source := setPrefix + path
		if segments[0] == presetsKey {
			return nil, errors.Errorf("%s: %s are not supported yet", source, presetsKey)
		}
		// A whole image is given as its string, though its value is an object.
		var value any = text
		if _, isImage := images[segments[0]]; !isImage || len(segments) > 1 || text == "null" {
			v, err := setValue(inputs, segments, text)
			if err != nil {
				if _, help := errors.HelpOf(err); help != nil {
					help.Where = valueFrom + source
					help.Repair = "change the value given with " + source + "."
				}
				return nil, errors.Errorf("%s: %w", source, err)
			}
			value = v
		}
		for _, segment := range slices.Backward(segments[1:]) {
			value = map[string]any{segment: value}
		}
		tree := map[string]any{segments[0]: value}
		if err := m.readImages(images, tree, source); err != nil {
			return nil, err
		}
		add(m.tree, tree, &m.wrote, source)
	}
	if err := m.endSource(images); err != nil {
		return nil, err
	}
	return m, nil
}

// add writes src onto the map dst, whose writers are w. It does the work of src
// alone, whatever dst holds: what src replaces is dropped with its writers.
func add(dst, src map[string]any, w *wrote, source string) {
	for key, value := range src {
		if value == nil {
			if _, had := dst[key]; had {
				delete(dst, key)
				// Below the top, who removed a part is kept: it is why the
				// part is missing. A removed input names no file.
				if w.source == "" {
					delete(w.keys, key)
				} else {
					w.keys[key] = &wrote{source: source, removed: true}
				}
			}
			continue
		}
		child, isMap := value.(map[string]any)
		if !isMap {
			dst[key] = value
			w.keys[key] = &wrote{source: source}
			continue
		}
		under, ok := dst[key].(map[string]any)
		if !ok {
			under = map[string]any{}
			dst[key] = under
			w.keys[key] = &wrote{keys: map[string]*wrote{}}
		}
		w.keys[key].source = source
		add(under, child, w.keys[key], source)
	}
}

// at is who wrote the value under keys, or else the nearest map that holds it.
func (m *merged) at(keys []string) string {
	w := &m.wrote
	for _, key := range keys {
		next, ok := w.keys[key]
		if !ok {
			break
		}
		w = next
	}
	return w.source
}

// remover is who removed the part of the input name, "" where nobody did.
func (m *merged) remover(name, part string) string {
	if w := m.wrote.keys[name]; w != nil {
		if p := w.keys[part]; p != nil && p.removed {
			return p.source
		}
	}
	return ""
}

// writer is who wrote path, or else the nearest map or list that holds it. A key
// may hold a dot or a bracket, so of the keys that fit at a step the one is taken
// below which the rest of the path is found in the values, and else the longest.
// The key of a removed value is taken only where no other fits. A key may be
// empty too, so a dot is always followed by a key.
func (m *merged) writer(path string) string {
	at, values := &m.wrote, m.tree
	for rest := "." + path; ; {
		after, more := strings.CutPrefix(rest, ".")
		if !more {
			return at.source
		}
		found, ok, best := "", false, 0
		for key, next := range at.keys {
			left, fits := strings.CutPrefix(after, key)
			if !fits || left != "" && left[0] != '.' && left[0] != '[' {
				continue
			}
			rank := 1
			switch {
			case next.removed:
				rank = 0
			case reaches(values[key], left):
				rank = 2
			}
			if !ok || rank > best || rank == best && len(key) > len(found) {
				found, ok, best = key, true, rank
			}
		}
		if !ok {
			return at.source
		}
		at, rest = at.keys[found], after[len(found):]
		values, _ = values[found].(map[string]any)
	}
}

// reaches tells whether path, the rest of a path below value, names a value in it.
func reaches(value any, path string) bool {
	if path == "" {
		return true
	}
	switch v := value.(type) {
	case map[string]any:
		after, ok := strings.CutPrefix(path, ".")
		if !ok {
			return false
		}
		for key, below := range v {
			if left, fits := strings.CutPrefix(after, key); fits && reaches(below, left) {
				return true
			}
		}
	case []any:
		index, left, ok := strings.Cut(path, "]")
		if !ok || !strings.HasPrefix(index, "[") {
			return false
		}
		i, err := strconv.Atoi(index[1:])
		return err == nil && i >= 0 && i < len(v) && reaches(v[i], left)
	}
	return false
}

// setValue is the value text stands for at path, by the declaration there. A path
// that the declarations do not reach keeps the text, for the check of the merged
// values to refuse or take.
func setValue(inputs map[string]oam.PropertySchema, path []string, text string) (any, error) {
	const useFile = "cannot be given by --set; use a values file"
	if slices.ContainsFunc(path, func(s string) bool { return strings.Contains(s, "[") }) {
		return nil, errors.Errorf("an element of a list %s", useFile)
	}
	if text == "null" {
		return nil, nil
	}
	schema, ok := inputs[path[0]]
	if !ok {
		return text, nil
	}
	for _, key := range path[1:] {
		if schema.Type == oam.PropertyTypeArray {
			return nil, errors.Errorf("a list %s", useFile)
		}
		if schema.Type != oam.PropertyTypeObject {
			return text, nil
		}
		if field, ok := schema.Properties[key]; ok {
			schema = field
			continue
		}
		if schema.AdditionalPropertiesSchema == nil {
			return text, nil
		}
		schema = *schema.AdditionalPropertiesSchema
	}
	if schema.Type == oam.PropertyTypeObject {
		return nil, errors.Errorf("an object %s", useFile)
	}
	if schema.Type == oam.PropertyTypeArray {
		return nil, errors.Errorf("a list %s", useFile)
	}
	declared := schema.Types
	if schema.Type != "" {
		declared = []oam.PropertyType{schema.Type}
	}
	// A string takes any text, so it is tried last, whatever the order declared.
	for _, t := range []oam.PropertyType{oam.PropertyTypeInteger, oam.PropertyTypeNumber, oam.PropertyTypeBoolean} {
		if !slices.Contains(declared, t) {
			continue
		}
		if value, ok := scalar(t, text); ok {
			return value, nil
		}
	}
	if len(declared) == 0 || slices.Contains(declared, oam.PropertyTypeString) || slices.Contains(declared, oam.PropertyTypeClass) {
		return text, nil
	}
	names := make([]string, len(declared))
	for i, t := range declared {
		names[i] = string(t)
	}
	return nil, errors.WithHelp(errors.Errorf("inputs.%s wants type %s", strings.Join(path, "."), strings.Join(names, " or ")), errors.Help{})
}

// valueFrom is what a refusal's help says before who wrote the refused value.
const valueFrom = "value from "

// scalar reads text as a value of the type t.
func scalar(t oam.PropertyType, text string) (any, bool) {
	if t == oam.PropertyTypeInteger {
		n, err := strconv.Atoi(text)
		return n, err == nil
	}
	if t == oam.PropertyTypeNumber {
		// ParseFloat also takes hexadecimal, Inf and NaN.
		f, err := strconv.ParseFloat(text, 64)
		return f, err == nil && !strings.ContainsAny(text, "xX_") && !math.IsNaN(f) && !math.IsInf(f, 0)
	}
	return text == "true", t == oam.PropertyTypeBoolean && (text == "true" || text == "false")
}

// yamlValue matches what a YAML decode error quotes from the document: a value,
// which may hold a backtick itself, and the name of an alias, which is what a
// value that begins with * is read as.
var yamlValue = regexp.MustCompile("(?s)`.*`|anchor '.*'")

// maxKeys is the most keys one mapping of a values file holds. The YAML library
// compares every pair of keys of a mapping, so its time grows with the square.
const maxKeys = 10000

// largeMapping is the line of the first mapping at or below n that holds more than
// maxKeys keys, or 0.
func largeMapping(n *yaml.Node) int {
	if n.Kind == yaml.MappingNode && len(n.Content) > 2*maxKeys {
		return n.Line
	}
	for _, child := range n.Content {
		if line := largeMapping(child); line > 0 {
			return line
		}
	}
	return 0
}

// maxPath is the longest path a values file holds, and longPath the refusal of a
// longer one.
const (
	maxPath  = 4096
	longPath = "a values file holds a path of at most 4096 bytes: the keys from the top, and one for each level"
)

// unreadable is the line of the first node at or below n that a values file does
// not hold, and why, or 0. path is the length of the path to n: the keys from the
// top, and one for each level. It is asked after oam.ReadAuthored, which refuses
// a null key and makes every number, boolean and date key a string. A key that is
// still none is refused before the decode: the decode would print what a mapping
// key holds, and read the mapping in a form no later check looks into. A long
// path is refused because a check writes the path of every value it reads, so its
// time grows with both.
func unreadable(n *yaml.Node, path int) (int, string) {
	if n.Kind == yaml.ScalarNode && n.ShortTag() == "!!float" {
		var f float64
		if n.Decode(&f) == nil && (math.IsNaN(f) || math.IsInf(f, 0)) {
			return n.Line, "NaN and Inf are not supported"
		}
	}
	for i, child := range n.Content {
		below := path
		switch {
		case n.Kind == yaml.MappingNode && i%2 == 0:
			if child.Kind != yaml.ScalarNode || child.ShortTag() != "!!str" {
				return child.Line, "a key of a values file is plain or quoted text"
			}
			if path+len(child.Value)+1 > maxPath {
				return child.Line, longPath
			}
		case n.Kind == yaml.MappingNode:
			below += len(n.Content[i-1].Value) + 1
		case n.Kind == yaml.SequenceNode:
			if below++; below > maxPath {
				return child.Line, longPath
			}
		}
		if line, why := unreadable(child, below); line > 0 {
			return line, why
		}
	}
	return 0, ""
}

// readValuesFile reads one values file: a mapping, or nothing.
func readValuesFile(f ValuesFile) (map[string]any, error) {
	if len(f.Data) > maxDataFile {
		return nil, errors.Errorf("%s: a values file holds at most 1 MiB", f.Name)
	}
	refused := func(err error) error {
		return errors.Errorf("%s: %s", f.Name, yamlValue.ReplaceAllString(err.Error(), "`...`"))
	}
	// Parsing to nodes compares no keys, so the sizes are checked before a decode.
	dec := yaml.NewDecoder(bytes.NewReader(f.Data))
	var node, next yaml.Node
	err := dec.Decode(&node)
	if err == nil {
		if err = dec.Decode(&next); err == nil {
			return nil, errors.Errorf("%s: holds more than one document; a values file is one document", f.Name)
		}
	}
	if err != nil && !stderrors.Is(err, io.EOF) {
		return nil, refused(err)
	}
	// As for a package document, and before the decode: each alias of a mapping
	// would be decoded, and its keys compared, again.
	if err := model.RefuseIndirection(&node); err != nil {
		return nil, errors.Errorf("%s: %w", f.Name, err)
	}
	if line := largeMapping(&node); line > 0 {
		return nil, errors.Errorf("%s: line %d: a mapping of a values file holds at most %d keys", f.Name, line, maxKeys)
	}
	// As every document an author writes: a date and a key are the text written.
	if _, err := oam.ReadAuthored(&node); err != nil {
		return nil, errors.Errorf("%s: %w", f.Name, err)
	}
	if line, why := unreadable(&node, 0); line > 0 {
		return nil, errors.Errorf("%s: line %d: %s", f.Name, line, why)
	}
	var document any
	// An empty file parses to no node.
	if node.Kind != 0 {
		if err := node.Decode(&document); err != nil {
			return nil, refused(err)
		}
	}
	if document == nil {
		return nil, nil
	}
	tree, ok := document.(map[string]any)
	if !ok {
		return nil, errors.Errorf("%s: a values file is a mapping of names to values", f.Name)
	}
	return tree, nil
}

// resolveFacts joins the facts of the values to those the profile states. The
// values may add a fact and never change one.
func resolveFacts(m *merged, profile ProfileSource) (map[string]fact, error) {
	name := profile.Name
	var stated *oam.ClusterFacts
	if profile.Profile != nil {
		stated = profile.Profile.Spec.Facts
	}
	facts := map[string]fact{}
	var known []string
	for _, k := range oam.WellKnownFacts() {
		known = append(known, k.Name)
		if value, ok := stated.Fact(k.Name); ok {
			facts[k.Name] = fact{value, name}
		}
	}
	if stated != nil {
		for custom := range stated.Custom {
			// An empty one is not stated, as Fact says, and one of no name is no fact.
			if value, ok := stated.Fact("custom." + custom); ok && custom != "" {
				facts["custom."+custom] = fact{value, name}
			}
		}
	}

	written, ok := m.tree[factsKey]
	if !ok {
		return facts, nil
	}
	refuse := func(path, text string) error {
		return errors.Errorf("%s: %s: %s", m.writer(path), path, text)
	}
	tree, ok := written.(map[string]any)
	if !ok {
		return nil, refuse(factsKey, "is a mapping of fact names to strings")
	}
	added := map[string]any{}
	for _, key := range slices.Sorted(maps.Keys(tree)) {
		switch {
		case key == "custom":
			custom, ok := tree[key].(map[string]any)
			if !ok {
				return nil, refuse(factsKey+".custom", "is a mapping of fact names to strings")
			}
			for name, value := range custom {
				if name == "" {
					// By the keys themselves: the path of the map is that of a later writer too.
					return nil, errors.Errorf("%s: %s.custom: a fact has a name", m.at([]string{factsKey, "custom", ""}), factsKey)
				}
				added["custom."+name] = value
			}
		case slices.Contains(known, key):
			added[key] = tree[key]
		default:
			return nil, errors.Errorf("%s: fact %q is not a well-known fact (%s); a fact of your own is facts.custom.<name>",
				m.writer(factsKey+"."+key), key, strings.Join(known, ", "))
		}
	}
	for _, key := range slices.Sorted(maps.Keys(added)) {
		path := factsKey + "." + key
		value, ok := added[key].(string)
		if !ok || value == "" {
			return nil, refuse(path, "a fact is a non-empty string")
		}
		if was, ok := facts[key]; ok {
			// The one refusal that prints values: a fact is no secret.
			return nil, errors.Errorf("fact %s is stated by the profile %s (%s);\n%s may not change it (%s)",
				key, was.source, was.value, m.writer(path), value)
		}
		// By the keys themselves: writer searches every sibling, once per fact here.
		facts[key] = fact{value, m.at(append([]string{factsKey}, strings.SplitN(key, ".", 2)...))}
	}
	return facts, nil
}
