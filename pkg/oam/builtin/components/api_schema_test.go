package components_test

import (
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin/registry"
)

// The test below holds the published schema of a pod, of a pod template and of a
// job template to the fields of the API type (go-kure/launcher#1946). The field
// names are read from the type's own SwaggerDoc, which the schema's walk over
// the json tags (api_schema.go) does not use for them.

// controllerLeftOut are the fields a controller's pod template does not publish:
// what a pod cannot be created with, and what the kind refuses.
var controllerLeftOut = []string{
	"template.spec.ephemeralContainers", "template.spec.priority", "template.spec.overhead",
	"template.spec.activeDeadlineSeconds",
}

// jobLeftOut is controllerLeftOut for a template whose pods run to completion.
var jobLeftOut = controllerLeftOut[:3]

// cronJobLeftOut is jobLeftOut under a job template, which also leaves its
// selector out.
var cronJobLeftOut = []string{
	"jobTemplate.spec.selector",
	"jobTemplate.spec.template.spec.ephemeralContainers", "jobTemplate.spec.template.spec.priority",
	"jobTemplate.spec.template.spec.overhead",
}

func TestPodSchemas_CoverAPITypes(t *testing.T) {
	template := reflect.TypeFor[corev1.PodTemplateSpec]()
	cases := []struct {
		kind, property string
		typ            reflect.Type
		leftOut        []string
	}{
		{"pod", "", reflect.TypeFor[corev1.PodSpec](), []string{"ephemeralContainers", "priority", "overhead"}},
		{"deployment", "template", template, controllerLeftOut},
		{"statefulset", "template", template, controllerLeftOut},
		{"daemonset", "template", template, controllerLeftOut},
		{"replicaset", "template", template, controllerLeftOut},
		{"replicationcontroller", "template", template, controllerLeftOut},
		{"cnpg-pooler", "template", template, controllerLeftOut},
		{"job", "template", template, jobLeftOut},
		{"podtemplate", "template", template, jobLeftOut},
		{"cronjob", "jobTemplate", reflect.TypeFor[batchv1.JobTemplateSpec](), cronJobLeftOut},
	}
	handlers := registry.ComponentHandlers()
	published := map[string]bool{}
	for _, tc := range cases {
		published[tc.kind] = true
		t.Run(tc.kind, func(t *testing.T) {
			schema := handlers[tc.kind].(oam.PropertySchemaProvider).PropertySchema()
			w := &apiWalk{t: t, leftOut: tc.leftOut, used: map[string]bool{}, namesPod: tc.kind == "cnpg-pooler"}
			if tc.property == "" {
				w.fields("", tc.typ, schema)
			} else {
				node, ok := schema[tc.property]
				if !ok {
					t.Fatalf("no %q property", tc.property)
				}
				w.node(tc.property, tc.typ, node)
			}
			for _, path := range tc.leftOut {
				if !w.used[path] {
					t.Errorf("leftOut names %s, which the walk did not reach", path)
				}
			}
		})
	}
	// A kind that gains a pod template or a job template is held here too.
	for kind, h := range handlers {
		p, ok := h.(oam.PropertySchemaProvider)
		if !ok || published[kind] {
			continue
		}
		schema := p.PropertySchema()
		for _, property := range []string{"template", "jobTemplate"} {
			if node, ok := schema[property]; ok && node.Type == oam.PropertyTypeObject {
				t.Errorf("%s declares %q and has no row in this test", kind, property)
			}
		}
	}
}

type apiWalk struct {
	t       *testing.T
	leftOut []string
	used    map[string]bool
	// namesPod: the template's metadata.name reaches the object.
	namesPod bool
}

// node holds one published node to the API type it describes.
func (w *apiWalk) node(path string, typ reflect.Type, node oam.PropertySchema) {
	w.t.Helper()
	for typ.Kind() == reflect.Pointer {
		typ = typ.Elem()
	}
	// The cap holds below the component's own properties, whose descriptions the
	// kind writes itself and states more than the type does.
	if d := strings.TrimSpace(node.Description); d == "" || (len(d) > 400 && strings.ContainsAny(path, ".[")) {
		w.t.Errorf("%s: description of %d bytes, want 1 to 400", path, len(d))
	}
	switch typ {
	case reflect.TypeFor[resource.Quantity]():
		w.union(path, node, oam.PropertyTypeString, oam.PropertyTypeNumber)
		return
	case reflect.TypeFor[intstr.IntOrString]():
		w.union(path, node, oam.PropertyTypeInteger, oam.PropertyTypeString)
		return
	case reflect.TypeFor[metav1.Time]():
		w.typed(path, node, oam.PropertyTypeString)
		return
	case reflect.TypeFor[metav1.ObjectMeta]():
		// Only the two maps an author writes are described, and the name a
		// kind writes to its object; the rest stays open.
		w.typed(path, node, oam.PropertyTypeObject)
		want := []string{"annotations", "labels"}
		if w.namesPod && path == "template.metadata" {
			want = append(want, "name")
		}
		if got := slices.Sorted(maps.Keys(node.Properties)); !slices.Equal(got, want) {
			w.t.Errorf("%s: describes %v, want %v", path, got, want)
		}
		return
	}
	switch typ.Kind() {
	case reflect.Struct:
		w.typed(path, node, oam.PropertyTypeObject)
		w.fields(path+".", typ, node.Properties)
	case reflect.Slice:
		w.typed(path, node, oam.PropertyTypeArray)
		if node.Items == nil {
			w.t.Errorf("%s: no items", path)
			return
		}
		w.node(path+"[]", typ.Elem(), *node.Items)
	case reflect.Map:
		w.typed(path, node, oam.PropertyTypeObject)
		if node.AdditionalPropertiesSchema != nil {
			w.node(path+".*", typ.Elem(), *node.AdditionalPropertiesSchema)
		} else if !node.AdditionalProperties {
			w.t.Errorf("%s: a map that takes no key", path)
		}
	case reflect.String:
		w.typed(path, node, oam.PropertyTypeString)
	case reflect.Bool:
		w.typed(path, node, oam.PropertyTypeBoolean)
	case reflect.Int32, reflect.Int64:
		w.typed(path, node, oam.PropertyTypeInteger)
	default:
		w.t.Errorf("%s: %s is a kind this test does not read", path, typ)
	}
}

// fields holds the published fields of the struct type typ.
func (w *apiWalk) fields(prefix string, typ reflect.Type, got map[string]oam.PropertySchema) {
	w.t.Helper()
	types := apiFieldTypes(typ)
	var want []string
	for _, name := range swaggerNames(w.t, typ) {
		if slices.Contains(w.leftOut, prefix+name) {
			w.used[prefix+name] = true
			continue
		}
		want = append(want, name)
	}
	slices.Sort(want)
	if keys := slices.Sorted(maps.Keys(got)); !slices.Equal(keys, want) {
		w.t.Errorf("%s: describes %v\nwant %v", strings.TrimSuffix(prefix, "."), keys, want)
		return
	}
	for _, name := range want {
		w.node(prefix+name, types[name], got[name])
	}
}

func (w *apiWalk) typed(path string, node oam.PropertySchema, want oam.PropertyType) {
	w.t.Helper()
	if node.Type != want {
		w.t.Errorf("%s: type %q, want %q", path, node.Type, want)
	}
}

func (w *apiWalk) union(path string, node oam.PropertySchema, want ...oam.PropertyType) {
	w.t.Helper()
	if !slices.Equal(node.Types, want) {
		w.t.Errorf("%s: types %v, want %v", path, node.Types, want)
	}
}

// swaggerNames are the json field names typ documents, with those of the structs
// it embeds inline.
func swaggerNames(t *testing.T, typ reflect.Type) []string {
	t.Helper()
	doc, ok := reflect.Zero(typ).Interface().(interface{ SwaggerDoc() map[string]string })
	if !ok {
		t.Fatalf("%s has no SwaggerDoc", typ)
	}
	names := slices.DeleteFunc(slices.Collect(maps.Keys(doc.SwaggerDoc())), func(n string) bool { return n == "" })
	for f := range typ.Fields() {
		if name, _, _ := strings.Cut(f.Tag.Get("json"), ","); name == "" && f.Anonymous {
			names = append(names, swaggerNames(t, f.Type)...)
		}
	}
	return names
}

// apiFieldTypes maps each json field name of typ to its Go type.
func apiFieldTypes(typ reflect.Type) map[string]reflect.Type {
	out := map[string]reflect.Type{}
	for f := range typ.Fields() {
		name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		switch {
		case name == "" && f.Anonymous:
			maps.Copy(out, apiFieldTypes(f.Type))
		case name != "" && name != "-":
			out[name] = f.Type
		}
	}
	return out
}
