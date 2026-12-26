package components_test

import (
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"

	certv1 "github.com/cert-manager/cert-manager/pkg/apis/certmanager/v1"
	barmanapi "github.com/cloudnative-pg/barman-cloud/pkg/api"
	helmv2 "github.com/fluxcd/helm-controller/api/v2"
	fluxmeta "github.com/fluxcd/pkg/apis/meta"
	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin/registry"
)

// A field of a node derived from the API type is held to its fixed set in any
// letter case, as the build reads it (go-kure/launcher#2044).
func TestNestedKeyCase_DerivedNodesOfAKind(t *testing.T) {
	container := func(extra map[string]any) map[string]any {
		out := map[string]any{"name": "a", "image": "nginx:1.27"}
		maps.Copy(out, extra)
		return out
	}
	template := func(spec string, fields map[string]any) map[string]any {
		if fields["containers"] == nil {
			fields["containers"] = []any{container(nil)}
		}
		return map[string]any{"template": map[string]any{spec: fields}}
	}
	for name, tc := range map[string]struct {
		kind  string
		props map[string]any
		want  string
	}{
		"a list item": {
			"pod",
			map[string]any{"containers": []any{container(map[string]any{"ImagePullPolicy": "nonsense"})}},
			"properties.containers[0].ImagePullPolicy",
		},
		"a list in a list": {
			"pod",
			map[string]any{"containers": []any{container(map[string]any{
				"ports": []any{map[string]any{"containerPort": 80, "Protocol": "nonsense"}},
			})}},
			"properties.containers[0].ports[0].Protocol",
		},
		"a pod template": {
			"daemonset", template("spec", map[string]any{"DNSPolicy": "nonsense"}),
			"properties.template.spec.DNSPolicy",
		},
		"a list in a pod template": {
			"daemonset",
			template("spec", map[string]any{"containers": []any{container(map[string]any{"ImagePullPolicy": "nonsense"})}}),
			"properties.template.spec.containers[0].ImagePullPolicy",
		},
		"under a key in another case": {
			"daemonset", template("Spec", map[string]any{"dnsPolicy": "nonsense"}),
			"properties.template.Spec.dnsPolicy",
		},
		// The two below are read from the fields a kind published to full depth
		// takes over from its API type (go-kure/launcher#2069).
		"a kind published to full depth": {
			"ingress",
			map[string]any{"rules": []any{map[string]any{"host": "example.com", "http": map[string]any{"paths": []any{
				map[string]any{
					"path": "/", "PathType": "Regex",
					"backend": map[string]any{"service": map[string]any{"name": "web", "port": map[string]any{"number": 80}}},
				},
			}}}}},
			"properties.rules[0].http.paths[0].PathType",
		},
		"below a list declared by hand": {
			"validatingwebhookconfiguration",
			map[string]any{"webhooks": []any{map[string]any{
				"name": "check.example.com", "SideEffects": "nonsense", "admissionReviewVersions": []any{"v1"},
				"clientConfig": map[string]any{"url": "https://example.com/check"},
			}}},
			"properties.webhooks[0].SideEffects",
		},
	} {
		t.Run(name, func(t *testing.T) {
			handler := registry.ComponentHandlers()[tc.kind]
			app := &oam.Application{Spec: oam.ApplicationSpec{Components: []oam.Component{
				{Name: "web", Type: tc.kind, Properties: tc.props},
			}}}
			_, err := oam.NewTransformer(map[string]oam.ComponentHandler{tc.kind: handler}, nil).ValidateAuthoredProperties(app)
			if err == nil || !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), "not in allowed set") {
				t.Errorf("got %v, want the value at %s refused", err, tc.want)
			}
		})
	}
}

// postgresqlDecodedProperties is the part of postgresql's properties that is
// decoded into an API type: its two object stores.
type postgresqlDecodedProperties struct {
	Backup struct {
		ObjectStore barmanapi.BarmanObjectStoreConfiguration `json:"objectStore"`
	} `json:"backup"`
	Recovery struct {
		Source struct {
			ObjectStore barmanapi.BarmanObjectStoreConfiguration `json:"objectStore"`
		} `json:"source"`
	} `json:"recovery"`
}

// nestedKeyOtherTypes names the type of each component with a node that reads
// keys in any case and no row in enumKindTypes.
var nestedKeyOtherTypes = map[string]reflect.Type{
	"hardened-cronjob":     reflect.TypeFor[batchv1.CronJobSpec](),
	"hardened-daemonset":   reflect.TypeFor[appsv1.DaemonSetSpec](),
	"hardened-deployment":  reflect.TypeFor[appsv1.DeploymentSpec](),
	"hardened-job":         reflect.TypeFor[batchv1.JobSpec](),
	"hardened-statefulset": reflect.TypeFor[appsv1.StatefulSetSpec](),
	"helm":                 reflect.TypeFor[helmv2.HelmReleaseSpec](),
	"oci":                  reflect.TypeFor[ociDecodedProperties](),
	"postgresql":           reflect.TypeFor[postgresqlDecodedProperties](),
	"tls-certificate":      reflect.TypeFor[certv1.CertificateSpec](),
	// The source objects of a volume are fields of corev1.Volume.
	"webservice": reflect.TypeFor[corev1.PodSpec](),
	"worker":     reflect.TypeFor[corev1.PodSpec](),
}

// ociDecodedProperties are the oci component's blocks whose keys the
// ocirepository it lowers into decodes: its source's references.
type ociDecodedProperties struct {
	Source struct {
		SecretRef      *fluxmeta.LocalObjectReference `json:"secretRef"`
		CertSecretRef  *fluxmeta.LocalObjectReference `json:"certSecretRef"`
		ProxySecretRef *fluxmeta.LocalObjectReference `json:"proxySecretRef"`
	} `json:"source"`
}

// foldingNodes returns the paths under schema whose declared keys the document
// check reads in any letter case.
func foldingNodes(path string, node oam.PropertySchema) []string {
	var out []string
	if node.GoValue && node.AdditionalProperties && node.AdditionalPropertiesSchema == nil && len(node.Properties) > 0 {
		out = append(out, path)
	}
	for _, key := range slices.Sorted(maps.Keys(node.Properties)) {
		out = append(out, foldingNodes(path+"."+key, node.Properties[key])...)
	}
	if node.Items != nil {
		out = append(out, foldingNodes(path+"[]", *node.Items)...)
	}
	if node.AdditionalPropertiesSchema != nil {
		out = append(out, foldingNodes(path+".*", *node.AdditionalPropertiesSchema)...)
	}
	return out
}

// foldWalk walks a schema beside the Go type it is published for. seen holds the
// folding nodes met over a struct; defects, those the decode does not read in any
// letter case.
type foldWalk struct {
	seen    map[string]bool
	defects []string
}

func (w *foldWalk) node(path string, typ reflect.Type, node oam.PropertySchema) {
	typ = deref(typ)
	if node.GoValue && node.AdditionalProperties && node.AdditionalPropertiesSchema == nil && len(node.Properties) > 0 {
		if typ.Kind() != reflect.Struct {
			w.defects = append(w.defects, path+": folds over "+typ.String())
			return
		}
		w.seen[path] = true
		// A schema holds no field order, so of two names that differ only in case
		// the check could hold a key to the one the decode does not fill.
		lower := map[string]bool{}
		for _, name := range slices.Sorted(maps.Keys(node.Properties)) {
			if lower[strings.ToLower(name)] {
				w.defects = append(w.defects, path+"."+name+": differs from another name only in case")
			}
			lower[strings.ToLower(name)] = true
		}
	}
	switch {
	case typ.Kind() == reflect.Struct:
		w.fields(path, typ, node.Properties)
	case typ.Kind() == reflect.Slice && node.Items != nil:
		w.node(path+"[]", typ.Elem(), *node.Items)
	case typ.Kind() == reflect.Map && node.AdditionalPropertiesSchema != nil:
		w.node(path+".*", typ.Elem(), *node.AdditionalPropertiesSchema)
	}
}

func (w *foldWalk) fields(path string, typ reflect.Type, props map[string]oam.PropertySchema) {
	for i := range typ.NumField() {
		f := typ.Field(i)
		name, options, _ := strings.Cut(f.Tag.Get("json"), ",")
		// An embedded field that is no struct (resource.Quantity's Format) adds no
		// keys.
		if f.Anonymous && name == "" && deref(f.Type).Kind() == reflect.Struct {
			w.fields(path, deref(f.Type), props)
			continue
		}
		node, declared := props[name]
		if !declared || !f.IsExported() || name == "-" {
			continue
		}
		// The decode fills a case:strict field by its exact name only.
		if slices.Contains(strings.Split(options, ","), "case:strict") && w.seen[path] {
			w.defects = append(w.defects, path+"."+name+": folds onto a case:strict field")
		}
		w.node(path+"."+name, f.Type, node)
	}
}

// A node that reads its keys in any case sits over a struct the decode reads the
// same way, never over a map, whose keys are data.
func TestNestedKeyCase_FoldingNodesSitOverStructs(t *testing.T) {
	schemas := map[string]map[string]oam.PropertySchema{}
	for name, h := range registry.ComponentHandlers() {
		if p, ok := h.(oam.PropertySchemaProvider); ok {
			schemas[name] = p.PropertySchema()
		}
	}
	for name, r := range registry.ComponentLoweringRules() {
		if p, ok := r.(oam.PropertySchemaProvider); ok {
			schemas[name] = p.PropertySchema()
		}
	}
	types := enumKindTypes(t)
	folding := 0
	for _, kind := range slices.Sorted(maps.Keys(schemas)) {
		var want []string
		for _, key := range slices.Sorted(maps.Keys(schemas[kind])) {
			want = append(want, foldingNodes(key, schemas[kind][key])...)
		}
		if len(want) == 0 {
			continue
		}
		folding += len(want)
		of := types[kind]
		if typ, ok := nestedKeyOtherTypes[kind]; ok {
			of = append(of, typ)
		}
		walk := &foldWalk{seen: map[string]bool{}}
		for _, typ := range of {
			// The properties are the fields of the type; the top level itself is closed.
			walk.fields("", deref(typ), schemas[kind])
		}
		for _, defect := range walk.defects {
			t.Errorf("%s: %s", kind, defect)
		}
		for _, path := range want {
			if !walk.seen["."+path] {
				t.Errorf("%s: %s reads keys in any case, and no struct of its types is found under it", kind, path)
			}
		}
	}
	if folding < 1000 {
		t.Errorf("the walk found %d folding nodes, want at least 1000: it no longer reaches the schemas", folding)
	}
}

// The control of the walk: it reports a folding node over a map and one over a
// case:strict field.
func TestNestedKeyCase_WalkReportsADefect(t *testing.T) {
	type inner struct {
		Name string `json:"name"`
	}
	type spec struct {
		Labels map[string]string `json:"labels"`
		Outer  struct {
			Strict inner `json:"strict,case:strict"` //nolint:staticcheck // SA5008: the option is the case under test
		} `json:"outer"`
	}
	node := oam.PropertySchema{
		Type: oam.PropertyTypeObject, AdditionalProperties: true, GoValue: true,
		Properties: map[string]oam.PropertySchema{"name": {Type: oam.PropertyTypeString}},
	}
	outer := node
	outer.Properties = map[string]oam.PropertySchema{"strict": node}
	walk := &foldWalk{seen: map[string]bool{}}
	walk.fields("", reflect.TypeFor[spec](), map[string]oam.PropertySchema{"labels": node, "outer": outer})
	want := []string{
		".labels: folds over map[string]string",
		".outer.strict: folds onto a case:strict field",
	}
	if !slices.Equal(walk.defects, want) {
		t.Errorf("defects = %q, want %q", walk.defects, want)
	}
}
