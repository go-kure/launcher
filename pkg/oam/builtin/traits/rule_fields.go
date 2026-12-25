package traits

import (
	"encoding"
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam/builtin"
)

// A routing trait's parser reads a rule key by key, so what it does not read would be
// lost without a message and the route would match more than was written
// (go-kure/launcher#2146). Each rule is therefore also checked whole against the type it
// is written for: a key that type does not have, and a value of another type, are refused
// by their path. These refusals quote no authored string: a header's may be a credential.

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

// authoredRules is `rules` as asAuthored reads it, once it holds only what a decoded
// document holds: nil, bool, string, a built-in number kind, []any and map[string]any.
// Any other Go type is refused, a nil one too: a type that writes its own text does so
// where it is nil, and no list of such methods stays complete. A nil pointer alone is
// null, as it is to oam.IsNullValue: nothing writes text for it.
func authoredRules(v any) (any, error) {
	if err := checkDecoded(v, "rules", "rules", 0); err != nil {
		return nil, err
	}
	return asAuthored(v, "rules")
}

// checkDecoded refuses, by its path and Go type, what no decoded document holds. top and
// depth are authored's.
func checkDecoded(v any, path, top string, depth int) error {
	if depth <= 1 {
		top = path
	}
	if depth > maxAuthoredDepth {
		return nestedTooDeeply(top)
	}
	switch v := v.(type) {
	case nil, bool, string, float32, float64,
		int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64:
	case []any:
		for i, e := range v {
			if err := checkDecoded(e, fmt.Sprintf("%s[%d]", path, i), top, depth+1); err != nil {
				return err
			}
		}
	case map[string]any:
		for _, k := range slices.Sorted(maps.Keys(v)) {
			if err := checkDecoded(v[k], path+"."+k, top, depth+1); err != nil {
				return err
			}
		}
	default:
		if rv := reflect.ValueOf(v); rv.Kind() == reflect.Pointer && rv.IsNil() {
			return nil
		}
		return errors.Errorf("%s: not a value a document can hold: %T", path, v)
	}
	return nil
}

func nestedTooDeeply(path string) error {
	return errors.Errorf("%s: nested too deeply, or contains itself", path)
}

// asAuthored is v in the forms a document decodes to, so a Go caller's typed slices,
// maps and named kinds are read like a document's: map[string]any, []any, string, bool,
// int (int64 or uint64 where it does not fit), float64, and nil for a typed nil. Any
// other Go value is refused by its path: a parser would not read it and checkAuthored,
// which marshals what it is given, could, so the value would be lost without a message.
func asAuthored(v any, path string) (any, error) {
	return authored(v, path, path, 0)
}

// maxAuthoredDepth is far more than a routing rule nests, and stops a value that
// contains itself.
const maxAuthoredDepth = 16

// authored is asAuthored for v, depth levels below the value asked for. top is the path
// of the list entry that holds v, which is where a value nested too deeply is refused.
func authored(v any, path, top string, depth int) (any, error) {
	if depth <= 1 {
		top = path
	}
	if depth > maxAuthoredDepth {
		return nil, nestedTooDeeply(top)
	}
	rv := reflect.ValueOf(v)
	if !rv.IsValid() {
		return nil, nil
	}
	// A type that writes its own JSON or text is read by no parser, a json.Number
	// neither. The pointer type has the methods of both receivers, and encoding/json
	// calls a pointer one on an element of a typed slice. A nil value of such a type
	// can write text too, so this goes before the typed nil below.
	if p := reflect.PointerTo(rv.Type()); p.Implements(reflect.TypeFor[json.Marshaler]()) ||
		p.Implements(reflect.TypeFor[encoding.TextMarshaler]()) || rv.Type() == reflect.TypeFor[json.Number]() {
		return nil, notAuthorable(path)
	}
	nillable := rv.Kind() == reflect.Map || rv.Kind() == reflect.Slice || rv.Kind() == reflect.Pointer
	if nillable && rv.IsNil() {
		return nil, nil
	}
	switch {
	case rv.Kind() == reflect.String:
		// What is not UTF-8 would be written with other characters in its place.
		if s := rv.String(); utf8.ValidString(s) {
			return s, nil
		}
		return nil, errors.Errorf("%s: not valid UTF-8", path)
	case rv.Kind() == reflect.Bool:
		return rv.Bool(), nil
	case rv.CanInt():
		// Where int is 32 bits, a larger number stays itself and no range check is fooled.
		if i := rv.Int(); int64(int(i)) != i {
			return i, nil
		}
		return int(rv.Int()), nil
	case rv.CanUint():
		if u := rv.Uint(); u <= math.MaxInt {
			return int(u), nil
		}
		return rv.Uint(), nil
	case rv.CanFloat():
		if f := rv.Float(); !math.IsNaN(f) && !math.IsInf(f, 0) {
			return f, nil
		}
	case rv.Kind() == reflect.Map && rv.Type().Key().Kind() == reflect.String:
		return authoredMap(rv, path, top, depth)
	// Bytes are written as base64 text, which is not what they hold.
	case rv.Kind() == reflect.Slice && rv.Type().Elem().Kind() != reflect.Uint8:
		return authoredSlice(rv, path, top, depth)
	}
	return nil, notAuthorable(path)
}

// authoredSlice is authored for a slice.
func authoredSlice(rv reflect.Value, path, top string, depth int) ([]any, error) {
	out := make([]any, rv.Len())
	for i := range out {
		e, err := authored(rv.Index(i).Interface(), fmt.Sprintf("%s[%d]", path, i), top, depth+1)
		if err != nil {
			return nil, err
		}
		out[i] = e
	}
	return out, nil
}

// authoredMap is authored for a map with string keys, read in key order so the same
// map is always refused for the same key.
func authoredMap(rv reflect.Value, path, top string, depth int) (map[string]any, error) {
	keys := rv.MapKeys()
	slices.SortFunc(keys, func(a, b reflect.Value) int { return strings.Compare(a.String(), b.String()) })
	out := make(map[string]any, len(keys))
	for _, k := range keys {
		if !utf8.ValidString(k.String()) {
			return nil, errors.Errorf("%s: a key is not valid UTF-8", path)
		}
		e, err := authored(rv.MapIndex(k).Interface(), path+"."+k.String(), top, depth+1)
		if err != nil {
			return nil, err
		}
		out[k.String()] = e
	}
	return out, nil
}

func notAuthorable(path string) error {
	return errors.Errorf("%s: not a value a document can hold", path)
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
// field for, spelled exactly, whatever it holds, and a null list entry.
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
			field, ok := fields[k]
			if !ok {
				return nil, errors.Errorf("%s.%s: unknown field", path, k)
			}
			if v[k] == nil {
				continue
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
func checkRouteRule(rule map[string]any, path string) (*gatewayv1.HTTPRouteRule, error) {
	return checkAuthored[gatewayv1.HTTPRouteRule](withoutSelectors(rule), path)
}

// checkKeys refuses the keys T has no field for. It runs before a parser, which would
// otherwise answer a misspelled key with the field it then misses.
func checkKeys[T any](rule map[string]any, path string) error {
	_, err := knownFields(reflect.TypeFor[T](), rule, path)
	return err
}

// withoutSelectors is rule without backendSelector, launcher's own key of a backend,
// which is left to the parser.
func withoutSelectors(rule map[string]any) map[string]any {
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
	return rule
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
	return errors.Errorf("%s: a route does not render this field", path)
}

// checkServiceRef refuses a reference to anything but a Service of the route's own
// namespace: the trait writes a name and a port only. Its texts, and notRendered's, name
// no trait: `expose` lowers into `httproute`, so its author reads them too.
func checkServiceRef(ref gatewayv1.BackendObjectReference, namespace, path string) error {
	switch {
	case ref.Group != nil && *ref.Group != "":
		return errors.Errorf("%s.group: a route goes to a Service only", path)
	case ref.Kind != nil && *ref.Kind != "Service":
		return errors.Errorf("%s.kind: a route goes to a Service only", path)
	case ref.Namespace != nil && string(*ref.Namespace) != namespace:
		return errors.Errorf("%s.namespace: a route goes to a Service of its own namespace only", path)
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
