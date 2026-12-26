package components_test

import (
	"encoding/json"
	"maps"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/go-kure/kure/pkg/stack"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin/components"
	"github.com/go-kure/launcher/pkg/oam/builtin/registry"
)

// vmTypesPath starts the package path of each VictoriaMetrics API type.
const vmTypesPath = "github.com/go-kure/kure/pkg/kubernetes/victoriametrics/"

// requiredBelow appends the path of every required field at or below node, "[]"
// after the key of a list and "k" for the key of a map.
func requiredBelow(path []string, node oam.PropertySchema, out *[][]string) {
	for _, key := range slices.Sorted(maps.Keys(node.Properties)) {
		field := node.Properties[key]
		at := append(slices.Clone(path), key)
		if field.Required {
			*out = append(*out, at)
		}
		requiredBelow(at, field, out)
	}
	if node.Items != nil {
		at := slices.Clone(path)
		at[len(at)-1] += "[]"
		requiredBelow(at, *node.Items, out)
	}
	if node.AdditionalPropertiesSchema != nil {
		requiredBelow(append(slices.Clone(path), "k"), *node.AdditionalPropertiesSchema, out)
	}
}

// valueAtPath is the value at path in value, taking the first entry of each list.
func valueAtPath(value any, path []string) (any, bool) {
	for _, segment := range path {
		name, isList := strings.CutSuffix(segment, "[]")
		object, ok := value.(map[string]any)
		if !ok {
			return nil, false
		}
		if value, ok = object[name]; !ok {
			return nil, false
		}
		if isList {
			list, ok := value.([]any)
			if !ok || len(list) == 0 {
				return nil, false
			}
			value = list[0]
		}
	}
	return value, true
}

// completed is value with every field node requires that it lacks, and the same
// along path, whose parents it writes. A nil value is written anew.
func completed(value any, node oam.PropertySchema, path []string) any {
	switch {
	case node.Items != nil:
		list, _ := value.([]any)
		if len(list) == 0 {
			list = []any{nil}
		}
		list[0] = completed(list[0], *node.Items, path)
		return list
	case node.Type == oam.PropertyTypeObject:
		object, ok := value.(map[string]any)
		if !ok {
			object = map[string]any{}
		}
		for key, field := range node.Properties {
			if _, held := object[key]; !held && field.Required {
				object[key] = completed(nil, field, nil)
			}
		}
		if len(path) > 0 {
			key := strings.TrimSuffix(path[0], "[]")
			field, declared := node.Properties[key]
			if !declared {
				field = *node.AdditionalPropertiesSchema
			}
			object[key] = completed(object[key], field, path[1:])
		}
		return object
	case value != nil:
		return value
	case len(node.Enum) > 0:
		return node.Enum[0]
	case node.Type == oam.PropertyTypeBoolean:
		return true
	case node.Type == oam.PropertyTypeString:
		return "a"
	case node.Type == oam.PropertyTypeArray:
		return []any{}
	}
	// A number, or a union that takes one.
	return 1
}

// TestAPIRequired_IsPublishedAtEveryPosition holds that a field of the table is
// marked Required wherever a full-depth kind publishes it below a top-level
// property, and that each row is published somewhere. It walks the Go types, so
// it takes nothing from the marks it checks. It skips the fields listed in
// apiUnchecked, and the VictoriaMetrics kinds, which mark the fields of their
// CRD's required lists alone (TestVMKinds_KeepSetsAndMarks).
func TestAPIRequired_IsPublishedAtEveryPosition(t *testing.T) {
	handlers := registry.ComponentHandlers()
	published := map[string]bool{}
	// The kinds that publish MonitoringServerUnmarked without the mark.
	servers := []string{"alertmanager", "prometheus", "thanosruler"}
	var walk func(string, reflect.Type, oam.PropertySchema)
	walk = func(at string, typ reflect.Type, node oam.PropertySchema) {
		typ = components.BaseType(typ)
		switch {
		case node.Items != nil && typ.Kind() == reflect.Slice:
			walk(at+"[]", typ.Elem(), *node.Items)
		case node.AdditionalPropertiesSchema != nil && typ.Kind() == reflect.Map:
			walk(at+".k", typ.Elem(), *node.AdditionalPropertiesSchema)
		case node.Properties != nil && typ.Kind() == reflect.Struct:
			components.EachJSONField(typ, func(owner reflect.Type, name string, f reflect.StructField) {
				field, ok := node.Properties[name]
				if !ok || slices.Contains(components.APIUnchecked[owner], name) {
					return
				}
				if slices.Contains(components.APIRequired[owner], name) {
					published[owner.String()+"."+name] = true
					kind, below, _ := strings.Cut(at, " ")
					unmarked := slices.Contains(servers, kind) && slices.Contains(components.MonitoringServerUnmarked, below+"."+name)
					if field.Required == unmarked {
						t.Errorf("%s.%s: published Required %v, and %s requires it", at, name, field.Required, owner)
					}
				}
				walk(at+"."+name, f.Type, field)
			})
		}
	}
	for _, kind := range slices.Sorted(maps.Keys(components.APIDepthKinds)) {
		if strings.HasPrefix(components.APIDepthKinds[kind].PkgPath(), vmTypesPath) {
			continue
		}
		provider, ok := handlers[kind].(oam.PropertySchemaProvider)
		if !ok {
			t.Fatalf("%s: no component handler with a schema", kind)
		}
		schema := provider.PropertySchema()
		components.EachJSONField(components.APIDepthKinds[kind], func(_ reflect.Type, name string, f reflect.StructField) {
			// A Pooler's template is declared by the kind, not derived from the
			// type: its Deployment takes a template that names no container.
			if prop, ok := schema[name]; ok && kind+" "+name != "cnpg-pooler template" {
				walk(kind+" "+name, f.Type, prop)
			}
		})
	}
	// No kind takes an ephemeral container (podSpecRejectedKeys).
	const unpublished = "v1.EphemeralContainerCommon.name"
	for typ, names := range components.APIRequired {
		for _, name := range names {
			if row := typ.String() + "." + name; published[row] == (row == unpublished) {
				t.Errorf("%s: published %v, want %v", row, published[row], row != unpublished)
			}
		}
	}
}

// refusalNames says the refusal at `at` names the field left out: the field, a
// parent or a child of it. Whole field names: a refusal of secretRef.namespace
// is none of secretRef.name.
func refusalNames(at, left string) bool {
	return at == left || strings.HasPrefix(left, at+".") ||
		strings.HasPrefix(at, left+".") || strings.HasPrefix(at, left+" ")
}

func TestRefusalNames(t *testing.T) {
	left := "importKey.secretRef.name"
	for name, tc := range map[string]struct {
		at   string
		want bool
	}{
		"the field":                    {left, true},
		"the field, with words after":  {left + " (and more)", true},
		"a parent":                     {"importKey.secretRef", true},
		"a child":                      {left + ".first", true},
		"a sibling with a longer name": {"importKey.secretRef.namespace", false},
	} {
		if got := refusalNames(tc.at, left); got != tc.want {
			t.Errorf("%s: refusalNames(%q, %q) = %v", name, tc.at, left, got)
		}
	}
}

// TestAPIRequired_NoBuildFillsARequiredField holds that no kind writes a value
// for a nested required field the document leaves out: requiring one of those
// would refuse a document that built a complete object.
func TestAPIRequired_NoBuildFillsARequiredField(t *testing.T) {
	t.Parallel()
	handlers := registry.ComponentHandlers()
	built, refused := 0, 0
	for _, kind := range slices.Sorted(maps.Keys(enumKindTypes(t))) {
		provider, ok := handlers[kind].(oam.PropertySchemaProvider)
		pkg := enumKindTypes(t)[kind][0].PkgPath()
		if !ok || fullDepthOwnShape[kind] || !slices.ContainsFunc(requiredPackages, func(prefix string) bool { return strings.HasPrefix(pkg, prefix) }) {
			continue
		}
		root := oam.PropertySchema{Type: oam.PropertyTypeObject, Properties: provider.PropertySchema()}
		var paths [][]string
		for _, key := range slices.Sorted(maps.Keys(root.Properties)) {
			requiredBelow([]string{key}, root.Properties[key], &paths)
		}
		for _, path := range paths {
			// The parent is written, with every other field it and its parents
			// require, and the field is taken out of it again.
			parent, field := path[:len(path)-1], path[len(path)-1]
			base := enumBase(kind)
			if kind == "helmrelease" && path[0] == "chart" {
				base = chartTemplate(path)
			}
			if isStoreProviderPath(kind, path[0]) {
				base = map[string]any{}
			}
			props := completed(base, root, parent).(map[string]any)
			monitoringSiblings(kind, path, props)
			if kind == "service" && path[0] == "sessionAffinityConfig" {
				props["sessionAffinity"] = "ClientIP" // the only affinity that takes it
			}
			holder, ok := valueAtPath(props, parent)
			if !ok {
				t.Fatalf("%s %s: the document does not hold the parent", kind, strings.Join(path, "."))
			}
			delete(holder.(map[string]any), strings.TrimSuffix(field, "[]"))
			// A basic auth of the Prometheus operator is refused without both of
			// its keys, so the username's fields are measured beside a password.
			if i := slices.Index(path, "basicAuth"); i >= 0 && i+1 < len(path) && path[i+1] == "username" && strings.HasPrefix(pkg, "github.com/prometheus-operator/") {
				if auth, ok := valueAtPath(props, path[:i+1]); ok {
					auth.(map[string]any)["password"] = map[string]any{"name": "a", "key": "a"}
				}
			}
			if kind == "certificate" && field == "cron" {
				holder.(map[string]any)["windowDuration"] = "1h" // completed writes "a", no duration
			}
			// A mariadb init container's image needs a tag; completed writes "a".
			if kind == "mariadb" && len(path) > 2 && path[1] == "initContainer" {
				if container, ok := valueAtPath(props, path[:2]); ok && container.(map[string]any)["image"] != nil {
					container.(map[string]any)["image"] = "a:1"
				}
			}

			name := kind + " " + strings.Join(path, ".")
			var objects []*client.Object
			config, err := handlers[kind].ToApplicationConfig(&oam.Component{Name: "web", Type: kind, Properties: props}, "data")
			if err == nil {
				objects, err = config.Generate(stack.NewApplication("web", "data", config))
			}
			if err != nil {
				// A build that refuses the field fills nothing. One that refuses
				// another part of the document has checked nothing.
				// The Garage kinds name the field after their operator's preamble.
				message := strings.TrimPrefix(err.Error(), kind+": ")
				message = strings.TrimPrefix(message, "refused by the Garage operator's validation: ")
				at, _, _ := strings.Cut(message, ": ")
				// The refusal names a map's key as [k], the walk as .k.
				at = strings.ReplaceAll(at, "[k]", ".k")
				at, left := listIndex.ReplaceAllString(at, ""), listIndex.ReplaceAllString(strings.Join(path, "."), "")
				if !refusalNames(at, left) {
					t.Errorf("%s: left out, the build refuses another field: %v", name, err)
				}
				refused++
				continue
			}
			found := false
			for _, object := range objects {
				data, err := json.Marshal(*object)
				if err != nil {
					t.Fatal(err)
				}
				var written map[string]any
				if err := json.Unmarshal(data, &written); err != nil {
					t.Fatal(err)
				}
				for _, root := range []any{written["spec"], written} {
					if _, ok := valueAtPath(root, parent); !ok {
						continue
					}
					found = true
					value, ok := valueAtPath(root, path)
					if ok && !isZeroValue(value) {
						t.Errorf("%s: left out, the build writes %v", name, value)
					}
					break
				}
			}
			if !found {
				t.Errorf("%s: no built object holds the parent", name)
			}
			built++
		}
	}
	// Vacuity guard: the walk finds required fields and the builds write their
	// parents.
	if built < 500 {
		t.Errorf("held %d required fields to a built object, want the fields of the pod specs and more", built)
	}
	t.Logf("%d required fields held to a built object, %d refused by the build", built, refused)
}

// requiredPackages are the API modules whose kinds publish required marks.
var requiredPackages = []string{
	"k8s.io/", "sigs.k8s.io/gateway-api/", "github.com/cert-manager/",
	"github.com/fluxcd/", "github.com/controlplaneio-fluxcd/",
	"github.com/external-secrets/",
	"github.com/cloudnative-pg/",
	"github.com/mariadb-operator/",
	"github.com/prometheus-operator/",
	"github.com/cilium/cilium/", "go.universe.tf/metallb/", "github.com/rajsinghtech/garage-operator/",
}

// isStoreProviderPath says name is the provider of a secret store: a document
// that writes below it takes no provider from the fixture, since a store takes
// exactly one.
func isStoreProviderPath(kind, name string) bool {
	return name == "provider" && (kind == "secretstore" || kind == "clustersecretstore")
}

// chartTemplate is a HelmRelease that writes a chart template, which stands
// instead of the fixture's chartRef, of the source kind that reads path.
func chartTemplate(path []string) map[string]any {
	if len(path) > 2 && slices.Contains([]string{"certSecretRef", "layerSelector", "proxySecretRef", "secretRef", "url"}, path[2]) {
		return map[string]any{"chart": map[string]any{"kind": "OCIRepository", "spec": map[string]any{"url": "oci://reg.example.com/c"}}}
	}
	return map[string]any{"chart": map[string]any{"spec": map[string]any{
		"chart": "c", "sourceRef": map[string]any{"kind": "HelmRepository", "name": "r"},
	}}}
}

// listIndex is the index of a list element in a refusal, or the mark of one in a
// schema path.
var listIndex = regexp.MustCompile(`\[[0-9]*\]`)

// isZeroValue says value is what a field nobody set writes: nothing, a zero
// scalar, an empty list, or an object of those.
func isZeroValue(value any) bool {
	switch v := value.(type) {
	case nil:
		return true
	case map[string]any:
		for _, entry := range v {
			if !isZeroValue(entry) {
				return false
			}
		}
		return true
	case []any:
		return len(v) == 0
	}
	return reflect.ValueOf(value).IsZero()
}

// A nested field its kind's API requires is required by the published schema
// whenever its parent is written, under an optional parent too, and a parent left
// out asks for nothing (go-kure/launcher#2069).
func TestAPIRequired_UnderOptionalParents(t *testing.T) {
	handlers := registry.ComponentHandlers()
	// A selector expression with neither key nor operator.
	selector := map[string]any{"matchExpressions": []any{map[string]any{}}}
	claim := func(extra map[string]any) map[string]any {
		out := map[string]any{"size": "1Gi"}
		maps.Copy(out, extra)
		return out
	}
	backend := map[string]any{"service": map[string]any{"name": "web", "port": map[string]any{"number": 80}}}
	ingress := func(path map[string]any) map[string]any {
		return map[string]any{"rules": []any{map[string]any{"http": map[string]any{"paths": []any{path}}}}}
	}
	gateway := func(extra map[string]any) map[string]any {
		out := map[string]any{
			"gatewayClassName": "example",
			"listeners":        []any{map[string]any{"name": "web", "port": 80, "protocol": "HTTP"}},
		}
		maps.Copy(out, extra)
		return out
	}
	for name, tc := range map[string]struct {
		kind  string
		props map[string]any
		// want is nil where the document is accepted.
		want []string
	}{
		"a path without pathType": {
			"ingress", ingress(map[string]any{"path": "/", "backend": backend}),
			[]string{"properties.rules[0].http.paths[0]", `"pathType" is required`},
		},
		"a path with a null pathType": {
			"ingress", ingress(map[string]any{"path": "/", "pathType": nil, "backend": backend}),
			[]string{"properties.rules[0].http.paths[0]", `"pathType" is required`},
		},
		"a path without backend": {
			"ingress", ingress(map[string]any{"path": "/", "pathType": "Prefix"}),
			[]string{"properties.rules[0].http.paths[0]", `"backend" is required`},
		},
		"a required key in another letter case": {
			"ingress", ingress(map[string]any{"path": "/", "PathType": "Prefix", "Backend": backend}), nil,
		},
		"an optional parent left out": {
			"ingress", map[string]any{"rules": []any{map[string]any{"host": "example.com"}}}, nil,
		},
		"a gateway reference without a name": {
			"gateway", gateway(map[string]any{"tls": map[string]any{"backend": map[string]any{"clientCertificateRef": map[string]any{}}}}),
			[]string{"properties.tls.backend.clientCertificateRef", `"name" is required`},
		},
		"a route parent without a name": {
			"httproute", map[string]any{"parentRefs": []any{map[string]any{}}},
			[]string{"properties.parentRefs[0]", `"name" is required`},
		},
		"a gateway without the optional parent": {"gateway", gateway(nil), nil},
		"a selector expression without a key": {
			"deployment", map[string]any{"selector": selector},
			[]string{"properties.selector.matchExpressions[0]", `is required`},
		},
		// The API server does not validate a metric's selector.
		"a metric selector expression without a key": {
			"horizontalpodautoscaler",
			map[string]any{
				"maxReplicas":    2,
				"scaleTargetRef": map[string]any{"apiVersion": "apps/v1", "kind": "Deployment", "name": "web"},
				"metrics": []any{map[string]any{"type": "External", "external": map[string]any{
					"metric": map[string]any{"name": "queue", "selector": selector},
					"target": map[string]any{"type": "Value", "value": "1"},
				}}},
			},
			nil,
		},
		"a claim data source reference without a name": {
			"persistentvolumeclaim", claim(map[string]any{"dataSourceRef": map[string]any{"kind": "Foo"}}),
			[]string{"properties.dataSourceRef", `"name" is required`},
		},
	} {
		t.Run(name, func(t *testing.T) {
			app := &oam.Application{Spec: oam.ApplicationSpec{Components: []oam.Component{{Name: "web", Type: tc.kind, Properties: tc.props}}}}
			_, err := oam.NewTransformer(handlers, nil).ValidateAuthoredProperties(app)
			if tc.want == nil {
				if err != nil {
					t.Fatalf("ValidateAuthoredProperties = %v, want the document accepted", err)
				}
				return
			}
			for _, want := range tc.want {
				if err == nil || !strings.Contains(err.Error(), want) {
					t.Fatalf("ValidateAuthoredProperties = %v, want a refusal containing %s", err, want)
				}
			}
		})
	}
}
