package traits

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strconv"
	"strings"

	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam/builtin"
)

// A routing trait's parser reads a rule key by key, so what it does not read would be
// lost without a message and the route would match more than was written
// (go-kure/launcher#2146). Each rule is therefore also checked whole against the type it
// is written for: a key that type does not have, and a value of another type, are refused
// by their path. No message quotes a value: a header's may be a credential.

// ingressRuleFields is what one `rules[]` entry of the ingress trait may hold.
type ingressRuleFields struct {
	Host  string `json:"host"`
	Paths []struct {
		Path            string `json:"path"`
		PathType        string `json:"pathType"`
		Backend         string `json:"backend"`
		BackendSelector any    `json:"backendSelector"`
		Port            any    `json:"port"`
		PortName        string `json:"portName"`
	} `json:"paths"`
}

// parentRefFields is what one `parentRefs[]` entry of the httproute trait may hold.
type parentRefFields struct {
	Name      string `json:"name"`
	Namespace string `json:"namespace"`
}

// asAuthored is v as a document holds it, so a Go caller's typed slices and maps are
// read like a document's: map[string]any, []any, string, bool, int or float64, and
// nil for a typed nil.
func asAuthored(v any, path string) (any, error) {
	data, err := json.Marshal(v)
	if err != nil {
		return nil, errors.Wrap(err, path)
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var out any
	if err := dec.Decode(&out); err != nil {
		return nil, errors.Wrap(err, path)
	}
	return plainNumbers(out), nil
}

// plainNumbers replaces each json.Number of v, in place, by an int where it is one, as a
// document decodes it, so a message that names a value's type stays the same.
func plainNumbers(v any) any {
	switch v := v.(type) {
	case map[string]any:
		for k, e := range v {
			v[k] = plainNumbers(e)
		}
	case []any:
		for i, e := range v {
			v[i] = plainNumbers(e)
		}
	case json.Number:
		if n, err := strconv.Atoi(v.String()); err == nil {
			return n
		}
		f, _ := v.Float64()
		return f
	}
	return v
}

// authoredList is asAuthored for a property that is a list: nil where it is left out.
func authoredList(props map[string]any, key string) ([]any, error) {
	v, err := asAuthored(props[key], key)
	if err != nil || v == nil {
		return nil, err
	}
	list, ok := v.([]any)
	if !ok {
		return nil, errors.Errorf("%s: expected array, got %s", key, jsonKind(v))
	}
	return list, nil
}

func jsonKind(v any) string {
	switch v.(type) {
	case map[string]any:
		return "object"
	case []any:
		return "array"
	case string:
		return "string"
	case bool:
		return "bool"
	default:
		return "number"
	}
}

// checkAuthored refuses, by its path under path, a key of v that is not spelled as a
// field of T and a value of a type T does not hold, and returns v decoded into T.
func checkAuthored[T any](v map[string]any, path string) (*T, error) {
	// The decoder matches a key in any letter case and the parsers do not, so the keys
	// are walked first.
	checked, err := knownFields(reflect.TypeFor[T](), v, path)
	if err != nil {
		return nil, err
	}
	object, _ := checked.(map[string]any)
	out, _, err := builtin.DecodeStrictJSON[T](object)
	if err != nil {
		var typed *json.UnmarshalTypeError
		if errors.As(err, &typed) {
			return nil, errors.Errorf("%s: expected %s, got %s", fieldPath(path, typed.Field), expectedKind(typed.Type), typed.Value)
		}
		return nil, errors.Wrap(err, path)
	}
	return out, nil
}

// knownFields is v without its null keys, which state nothing. It refuses a key t has no
// field for, spelled exactly, and a null list entry.
func knownFields(t reflect.Type, v any, path string) (any, error) {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	switch v := v.(type) {
	case map[string]any:
		if t.Kind() != reflect.Struct {
			return v, nil
		}
		fields := map[string]reflect.Type{}
		jsonFieldsOf(t, fields)
		out := make(map[string]any, len(v))
		for _, k := range slices.Sorted(maps.Keys(v)) {
			if v[k] == nil {
				continue
			}
			field, ok := fields[k]
			if !ok {
				return nil, errors.Errorf("%s.%s: unknown field", path, k)
			}
			e, err := knownFields(field, v[k], path+"."+k)
			if err != nil {
				return nil, err
			}
			out[k] = e
		}
		return out, nil
	case []any:
		if t.Kind() != reflect.Slice {
			return v, nil
		}
		out := make([]any, len(v))
		for i, e := range v {
			entry := fmt.Sprintf("%s[%d]", path, i)
			if e == nil {
				return nil, errors.Errorf("%s: expected a value, got null", entry)
			}
			e, err := knownFields(t.Elem(), e, entry)
			if err != nil {
				return nil, err
			}
			out[i] = e
		}
		return out, nil
	}
	return v, nil
}

// jsonFieldsOf adds the fields of struct type t by their JSON names, an inlined struct's
// among them.
func jsonFieldsOf(t reflect.Type, fields map[string]reflect.Type) {
	for i := range t.NumField() {
		f := t.Field(i)
		name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		if name == "" && f.Anonymous {
			jsonFieldsOf(f.Type, fields)
			continue
		}
		fields[name] = f.Type
	}
}

// fieldPath writes the decoder's dotted field, such as matches.1.path, under path with
// its indices in brackets, as the parsers write one.
func fieldPath(path, field string) string {
	for _, step := range strings.Split(field, ".") {
		if _, err := strconv.Atoi(step); err == nil {
			path += "[" + step + "]"
		} else if step != "" {
			path += "." + step
		}
	}
	return path
}

func expectedKind(t reflect.Type) string {
	switch t.Kind() {
	case reflect.String:
		return "string"
	case reflect.Bool:
		return "bool"
	case reflect.Slice:
		return "array"
	case reflect.Struct, reflect.Map:
		return "object"
	default:
		return "integer"
	}
}

// checkRouteRule checks one httproute rule against the Gateway API rule type.
// backendSelector is launcher's own key of a backend and is left to the parser.
func checkRouteRule(rule map[string]any, path string) (*gatewayv1.HTTPRouteRule, error) {
	if refs, ok := rule["backendRefs"].([]any); ok {
		stripped := make([]any, len(refs))
		for i, ref := range refs {
			if m, ok := ref.(map[string]any); ok {
				m = maps.Clone(m)
				delete(m, "backendSelector")
				ref = m
			}
			stripped[i] = ref
		}
		rule = maps.Clone(rule)
		rule["backendRefs"] = stripped
	}
	return checkAuthored[gatewayv1.HTTPRouteRule](rule, path)
}

// carryRouteFields copies into rule what authored holds and the parser does not read,
// and refuses what the trait does not render. rule's matches and backends are the
// parser's, one for each authored entry.
func carryRouteFields(rule *HTTPRouteRule, authored *gatewayv1.HTTPRouteRule, namespace, path string) error {
	if authored.SessionPersistence != nil { //nolint:staticcheck // SA1019: deprecated, still authorable; read here only to refuse it
		return notRendered(path + ".sessionPersistence")
	}
	rule.Name = authored.Name
	rule.Retry = authored.Retry
	for i, m := range authored.Matches {
		rule.Matches[i].Method = m.Method
		rule.Matches[i].QueryParams = m.QueryParams
	}
	for i, ref := range authored.BackendRefs {
		refPath := fmt.Sprintf("%s.backendRefs[%d]", path, i)
		if len(ref.Filters) > 0 {
			return notRendered(refPath + ".filters")
		}
		if err := checkServiceRef(ref.BackendObjectReference, namespace, refPath); err != nil {
			return err
		}
		rule.BackendRefs[i].Weight = ref.Weight
	}
	for i, f := range authored.Filters {
		if err := checkFilterFields(f, namespace, fmt.Sprintf("%s.filters[%d]", path, i)); err != nil {
			return err
		}
	}
	return nil
}

func notRendered(path string) error {
	return errors.Errorf("%s: the httproute trait does not render this field", path)
}

// checkServiceRef refuses a reference to anything but a Service of the route's own
// namespace: the trait writes a name and a port only.
func checkServiceRef(ref gatewayv1.BackendObjectReference, namespace, path string) error {
	switch {
	case ref.Group != nil && *ref.Group != "":
		return errors.Errorf("%s.group: the httproute trait routes to a Service only", path)
	case ref.Kind != nil && *ref.Kind != "Service":
		return errors.Errorf("%s.kind: the httproute trait routes to a Service only", path)
	case ref.Namespace != nil && string(*ref.Namespace) != namespace:
		return errors.Errorf("%s.namespace: the httproute trait routes to a Service of its own namespace only", path)
	}
	return nil
}

// checkFilterFields refuses what a filter holds beside what its type reads.
func checkFilterFields(f gatewayv1.HTTPRouteFilter, namespace, path string) error {
	blocks := []struct {
		name    string
		of      gatewayv1.HTTPRouteFilterType
		written bool
	}{
		{"requestHeaderModifier", gatewayv1.HTTPRouteFilterRequestHeaderModifier, f.RequestHeaderModifier != nil},
		{"responseHeaderModifier", gatewayv1.HTTPRouteFilterResponseHeaderModifier, f.ResponseHeaderModifier != nil},
		{"requestMirror", gatewayv1.HTTPRouteFilterRequestMirror, f.RequestMirror != nil},
		{"requestRedirect", gatewayv1.HTTPRouteFilterRequestRedirect, f.RequestRedirect != nil},
		{"urlRewrite", gatewayv1.HTTPRouteFilterURLRewrite, f.URLRewrite != nil},
		{"cors", gatewayv1.HTTPRouteFilterCORS, f.CORS != nil},
		{"externalAuth", gatewayv1.HTTPRouteFilterExternalAuth, f.ExternalAuth != nil},
		{"extensionRef", gatewayv1.HTTPRouteFilterExtensionRef, f.ExtensionRef != nil},
	}
	for _, b := range blocks {
		if b.written && b.of != f.Type {
			return errors.Errorf("%s.%s: not read for a filter of type %q", path, b.name, f.Type)
		}
	}
	switch {
	case f.RequestRedirect != nil:
		return checkPathModifierFields(f.RequestRedirect.Path, path+".requestRedirect.path")
	case f.URLRewrite != nil:
		return checkPathModifierFields(f.URLRewrite.Path, path+".urlRewrite.path")
	case f.RequestMirror != nil:
		return checkServiceRef(f.RequestMirror.BackendRef, namespace, path+".requestMirror.backendRef")
	case f.ExternalAuth != nil:
		return checkServiceRef(f.ExternalAuth.BackendRef, namespace, path+".externalAuth.backendRef")
	}
	return nil
}

// checkPathModifierFields refuses the value of the other modifier type.
func checkPathModifierFields(m *gatewayv1.HTTPPathModifier, path string) error {
	if m == nil {
		return nil
	}
	other, value := "replacePrefixMatch", m.ReplacePrefixMatch
	if m.Type == gatewayv1.PrefixMatchHTTPPathModifier {
		other, value = "replaceFullPath", m.ReplaceFullPath
	}
	if value != nil && *value != "" {
		return errors.Errorf("%s.%s: not read for a path modifier of type %q", path, other, m.Type)
	}
	return nil
}
