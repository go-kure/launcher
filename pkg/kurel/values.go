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

	"gopkg.in/yaml.v3"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam"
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

// merged is the values of all files and Set entries as one tree, and for each
// dotted path the last source that wrote at or below it.
type merged struct {
	tree    map[string]any
	writers map[string]string
}

// mergeValues reads and merges values, typing each Set entry by inputs.
func mergeValues(inputs map[string]oam.PropertySchema, values Values) (*merged, error) {
	m := &merged{tree: map[string]any{}, writers: map[string]string{}}
	for _, f := range values.Files {
		tree, err := readValuesFile(f)
		if err != nil {
			return nil, err
		}
		for _, key := range []string{presetsKey, secretsKey} {
			if _, ok := tree[key]; ok {
				return nil, errors.Errorf("%s: %s: not supported yet", f.Name, key)
			}
		}
		m.add(m.tree, tree, "", f.Name)
	}
	for i, entry := range values.Set {
		path, text, ok := strings.Cut(entry, "=")
		segments := strings.Split(path, ".")
		if !ok || slices.Contains(segments, "") {
			// The entry is not printed: it may be a value alone.
			return nil, errors.Errorf("--set argument %d: want path=value", i+1)
		}
		source := setPrefix + path
		if head := segments[0]; head == presetsKey || head == secretsKey {
			return nil, errors.Errorf("%s: %s are not supported yet", source, head)
		}
		value, err := setValue(inputs, segments, text)
		if err != nil {
			return nil, errors.Errorf("%s: %w", source, err)
		}
		for _, segment := range slices.Backward(segments[1:]) {
			value = map[string]any{segment: value}
		}
		m.add(m.tree, map[string]any{segments[0]: value}, "", source)
	}
	return m, nil
}

// add writes src onto dst, the map at the path at.
func (m *merged) add(dst, src map[string]any, at, source string) {
	for key, value := range src {
		path := key
		if at != "" {
			path = at + "." + key
		}
		if child, ok := value.(map[string]any); ok {
			under, ok := dst[key].(map[string]any)
			if !ok {
				m.forget(path)
				under = map[string]any{}
				dst[key] = under
			}
			m.writers[path] = source
			m.add(under, child, path, source)
			continue
		}
		m.forget(path)
		if value == nil {
			delete(dst, key)
			continue
		}
		dst[key] = value
		m.writers[path] = source
	}
}

// forget drops the writers of path and of everything below it.
func (m *merged) forget(path string) {
	maps.DeleteFunc(m.writers, func(at, _ string) bool {
		return at == path || strings.HasPrefix(at, path+".")
	})
}

// writer is who wrote path, or else the nearest map or list that holds it.
func (m *merged) writer(path string) string {
	for {
		if source, ok := m.writers[path]; ok {
			return source
		}
		i := strings.LastIndexAny(path, ".[")
		if i < 0 {
			return ""
		}
		path = path[:i]
	}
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
	return nil, errors.Errorf("inputs.%s wants type %s", strings.Join(path, "."), strings.Join(names, " or "))
}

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

// readValuesFile reads one values file: a mapping, or nothing.
func readValuesFile(f ValuesFile) (map[string]any, error) {
	if len(f.Data) > maxDataFile {
		return nil, errors.Errorf("%s: a values file holds at most 1 MiB", f.Name)
	}
	dec := yaml.NewDecoder(bytes.NewReader(f.Data))
	var document, next any
	err := dec.Decode(&document)
	if err == nil {
		if err = dec.Decode(&next); err == nil {
			return nil, errors.Errorf("%s: holds more than one document; a values file is one document", f.Name)
		}
	}
	if err != nil && !stderrors.Is(err, io.EOF) {
		return nil, errors.Errorf("%s: %s", f.Name, yamlValue.ReplaceAllString(err.Error(), "`...`"))
	}
	if document == nil {
		return nil, nil
	}
	tree, ok := document.(map[string]any)
	if !ok {
		return nil, errors.Errorf("%s: a values file is a mapping of names to values", f.Name)
	}
	if !finite(tree) {
		return nil, errors.Errorf("%s: NaN and Inf are not supported", f.Name)
	}
	return tree, nil
}

// finite says whether no number at or below v is NaN or Inf.
func finite(v any) bool {
	switch x := v.(type) {
	case float64:
		return !math.IsNaN(x) && !math.IsInf(x, 0)
	case map[string]any:
		for _, e := range x {
			if !finite(e) {
				return false
			}
		}
	case []any:
		return !slices.ContainsFunc(x, func(e any) bool { return !finite(e) })
	}
	return true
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
		for custom, value := range stated.Custom {
			facts["custom."+custom] = fact{value, name}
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
		facts[key] = fact{value, m.writer(path)}
	}
	return facts, nil
}
