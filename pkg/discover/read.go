package discover

import (
	"cmp"
	"slices"
	"strings"
	"unicode"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/go-kure/launcher/pkg/errors"
)

// object is one input object.
type object struct {
	apiVersion, kind, namespace, name string
	// resource is the index in Resources, or -1 for a kind that is not read.
	resource int
	// content holds the fields of Resource.Fields and nothing else.
	content map[string]any
}

// ref names the object in a note or an error.
func (o object) ref() string {
	if o.namespace != "" {
		return o.namespace + "/" + o.name
	}
	return o.name
}

// decode reads the object's listed fields into a typed object.
func decode[T any](o object) (*T, error) {
	typed := new(T)
	if err := runtime.DefaultUnstructuredConverter.FromUnstructured(o.content, typed); err != nil {
		return nil, errors.Wrapf(err, "%s %s", o.kind, o.ref())
	}
	return typed, nil
}

// isCoreList reports the API server's own `kind: List`.
func isCoreList(content map[string]any) bool {
	return content["apiVersion"] == "v1" && content["kind"] == "List"
}

// isList reports a list of objects: the core List, or items and no name under a
// kind that ends in List. A custom object may have such a kind, and a name.
func isList(content map[string]any) bool {
	if isCoreList(content) {
		return true
	}
	u := &unstructured.Unstructured{Object: content}
	_, items := content["items"].([]any)
	return items && u.GetName() == "" && strings.HasSuffix(u.GetKind(), "List")
}

// holdsSecret reports whether content is a Secret or a list with one in it.
func holdsSecret(content map[string]any) bool {
	if kind, _ := content["kind"].(string); kind == "Secret" || kind == "SecretList" {
		return true
	}
	if !isList(content) {
		return false
	}
	items, _ := content["items"].([]any)
	return slices.ContainsFunc(items, func(item any) bool {
		m, ok := item.(map[string]any)
		return ok && holdsSecret(m)
	})
}

// expand appends content to out, a `kind: List` as its items. A list of one
// kind, as the API server answers it, is refused: its items state no kind.
func expand(out []map[string]any, content map[string]any) ([]map[string]any, error) {
	kind, _ := content["kind"].(string)
	items, list := content["items"].([]any)
	switch {
	case isCoreList(content) && !list && content["items"] != nil:
		return nil, errors.New("the items of a List are not a list")
	case kind == "List" && isList(content):
		for _, item := range items {
			m, ok := item.(map[string]any)
			if !ok {
				return nil, errors.New("an item of a List is not an object")
			}
			var err error
			if out, err = expand(out, m); err != nil {
				return nil, err
			}
		}
		return out, nil
	case isList(content):
		return nil, errors.Errorf("a %q is not read: send its items, each with its apiVersion and kind, or a kind: List", kind)
	}
	return append(out, content), nil
}

// readObjects checks the input and keeps what a draft reads of it, in the order
// of Resources, then by namespace and name.
func readObjects(input []unstructured.Unstructured) ([]object, error) {
	// Before anything else looks at an object, so that no error names a part of
	// a Secret.
	for _, u := range input {
		if holdsSecret(u.Object) {
			return nil, errors.New("the input holds a Secret: a draft never reads one, so send none")
		}
	}
	var contents []map[string]any
	for _, u := range input {
		var err error
		if contents, err = expand(contents, u.Object); err != nil {
			return nil, err
		}
	}

	resources := Resources()
	seen := map[objectID]bool{}
	out := make([]object, 0, len(contents))
	for i, content := range contents {
		u := unstructured.Unstructured{Object: content}
		o := object{apiVersion: u.GetAPIVersion(), kind: u.GetKind(), namespace: u.GetNamespace(), name: u.GetName()}
		if o.apiVersion == "" || o.kind == "" || o.name == "" {
			return nil, errors.Errorf("object %d of the input lacks apiVersion, kind or metadata.name", i+1)
		}
		o.resource = slices.IndexFunc(resources, func(r Resource) bool {
			return r.Kind == o.kind && schema.GroupVersion{Group: r.Group, Version: r.Version}.String() == o.apiVersion
		})
		namespaced := o.resource >= 0 && resources[o.resource].Namespaced
		// A cluster-scoped object has no namespace to read.
		if o.resource >= 0 && !namespaced {
			o.namespace = ""
		}
		if err := checkText("an object", o.apiVersion, o.kind, o.namespace, o.name); err != nil {
			return nil, err
		}
		if namespaced && o.namespace == "" {
			return nil, errors.Errorf("%s %s lacks metadata.namespace", o.kind, o.name)
		}
		if seen[o.identity()] {
			return nil, errors.Errorf("%s %s is in the input twice", o.kind, o.ref())
		}
		seen[o.identity()] = true
		if o.resource >= 0 {
			paths := make([][]string, len(resources[o.resource].Fields))
			for k, field := range resources[o.resource].Fields {
				paths[k] = strings.Split(field, ".")
			}
			o.content, _ = keep(content, paths).(map[string]any)
		}
		out = append(out, o)
	}
	slices.SortFunc(out, func(a, b object) int {
		return cmp.Or(cmp.Compare(a.resource, b.resource), strings.Compare(a.apiVersion, b.apiVersion),
			strings.Compare(a.kind, b.kind), strings.Compare(a.namespace, b.namespace), strings.Compare(a.name, b.name))
	})
	return out, nil
}

// objectID is what makes two input objects the same one.
type objectID struct{ apiVersion, kind, namespace, name string }

func (o object) identity() objectID {
	return objectID{o.apiVersion, o.kind, o.namespace, o.name}
}

// keep returns value with only the fields the paths name. A value that is no
// map or list stays as it is, so that a wrong type is still refused.
func keep(value any, paths [][]string) any {
	switch v := value.(type) {
	case []any:
		out := make([]any, len(v))
		for i := range v {
			out[i] = keep(v[i], paths)
		}
		return out
	case map[string]any:
		out := map[string]any{}
		for _, path := range paths {
			field, ok := v[path[0]]
			if !ok {
				continue
			}
			if len(path) == 1 {
				out[path[0]] = field
				continue
			}
			// The paths that share this step were taken together.
			if _, done := out[path[0]]; done {
				continue
			}
			var below [][]string
			for _, p := range paths {
				if len(p) > 1 && p[0] == path[0] {
					below = append(below, p[1:])
				}
			}
			out[path[0]] = keep(field, below)
		}
		return out
	}
	return value
}

// checkText refuses a control character or a line break in a text that goes
// into a draft or a comment of it.
func checkText(what string, texts ...string) error {
	for _, text := range texts {
		if strings.ContainsFunc(text, unwritable) {
			return errors.Errorf("%s holds a control character: %q", what, text)
		}
	}
	return nil
}

// unwritable reports a rune that a line of a YAML file cannot hold: a control
// character, a Unicode line or paragraph separator, or one of the two
// noncharacters YAML forbids.
func unwritable(r rune) bool {
	return unicode.IsControl(r) || r == '\u2028' || r == '\u2029' || r == '\ufffe' || r == '\uffff'
}
