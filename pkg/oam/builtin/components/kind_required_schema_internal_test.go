package components

import (
	"maps"
	"slices"
	"strings"
	"testing"

	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"

	"github.com/go-kure/launcher/pkg/oam"
)

// schemaNode returns the node of schema at path, and whether every node on the
// way is declared and able to hold the next one (an object for a field, an
// array of objects for a segment ending in `[]`, a typed map for one with `{}`
// before that).
func schemaNode(schema map[string]oam.PropertySchema, path string) (oam.PropertySchema, bool) {
	var node oam.PropertySchema
	properties := schema
	for _, segment := range strings.Split(path, ".") {
		key, isArray := strings.CutSuffix(segment, "[]")
		key, isMap := strings.CutSuffix(key, "{}")
		var ok bool
		if node, ok = properties[key]; !ok {
			return node, false
		}
		if isMap {
			if node.Type != oam.PropertyTypeObject || node.AdditionalPropertiesSchema == nil {
				return node, false
			}
			node = *node.AdditionalPropertiesSchema
		}
		if isArray {
			if node.Type != oam.PropertyTypeArray || node.Items == nil {
				return node, false
			}
			node = *node.Items
		}
		properties = node.Properties
	}
	return node, true
}

// nestedRefusedUnpublished lists, by kind component and path, the nested fields
// a kind refuses unauthored (apiSetKinds) that its schema does not publish as
// required, each with the reason.
var nestedRefusedUnpublished = map[string]string{
	"vm-alertmanager-config receivers[].webex_configs[].room_id": vmNotFullDepth,
	"vm-alertmanager-config time_intervals[].name":               vmNotFullDepth,
}

// vmNotFullDepth is why a field of vm-alertmanager-config is excepted; the
// change that publishes the VictoriaMetrics kinds in full removes it.
const vmNotFullDepth = "the kind's schema declares no field there; publishing the VictoriaMetrics kinds in full removes this exception"

// TestAPISetKinds_NestedRefusedIsPublished holds each nested field a row of
// apiSetKinds lists as refused to the kind's published schema: Required there,
// or excepted in nestedRefusedUnpublished.
func TestAPISetKinds_NestedRefusedIsPublished(t *testing.T) {
	seen := map[string]bool{}
	for _, kind := range apiSetKinds {
		for _, path := range slices.Concat(kind.refused, kind.defaultRefused) {
			if !strings.ContainsAny(path, ".[{") {
				continue
			}
			key := kind.component + " " + path
			seen[key] = true
			k, ok := requiredWrittenKind(kind.component)
			if !ok {
				t.Errorf("%s is not measured by requiredWrittenKinds", kind.component)
				continue
			}
			handler, ok := k.handler.(oam.PropertySchemaProvider)
			if !ok {
				t.Errorf("%s has no PropertySchema", kind.component)
				continue
			}
			node, ok := schemaNode(handler.PropertySchema(), path)
			published := ok && node.Required
			_, excepted := nestedRefusedUnpublished[key]
			switch {
			case published && excepted:
				t.Errorf("%s is published required, so its exception is stale", key)
			case !published && !excepted:
				t.Errorf("%s is refused unauthored and the schema does not publish it required", key)
			}
		}
	}
	if len(seen) == 0 {
		t.Fatal("apiSetKinds lists no nested refused field")
	}
	for _, key := range slices.Sorted(maps.Keys(nestedRefusedUnpublished)) {
		if !seen[key] {
			t.Errorf("nestedRefusedUnpublished holds %s, which no row lists as refused", key)
		}
	}
}

// TestKindSchemas_PublishNestedRequired holds the published property schema of
// every generated kind and every kind of handRefusedRequired to the fields its
// build refuses unauthored: each unconditional generated path and each hand
// path is declared in the schema, on declared objects and arrays, and Required.
func TestKindSchemas_PublishNestedRequired(t *testing.T) {
	components := slices.Sorted(maps.Keys(kindRequiredAPI))
	for component := range handRefusedRequired {
		if !slices.Contains(components, component) {
			components = append(components, component)
		}
	}
	checked := 0
	for _, component := range components {
		k, ok := requiredWrittenKind(component)
		if !ok {
			t.Fatalf("%s is not measured by requiredWrittenKinds", component)
		}
		handler, ok := k.handler.(interface {
			PropertySchema() map[string]oam.PropertySchema
		})
		if !ok {
			t.Fatalf("%s has no PropertySchema", component)
		}
		schema := handler.PropertySchema()
		paths := nestedRequiredPaths(component)
		for _, path := range slices.Sorted(maps.Keys(paths)) {
			checked++
			node, ok := schemaNode(schema, path)
			switch {
			// The cluster writes a claim's status, so apiFields publishes no
			// field of it; the build holds the marks of what is authored there.
			case !ok && strings.HasPrefix(path, "storage.volumeClaimTemplate.status."):
			case !ok:
				_, hasRow := nestedRequiredTypes[component+" "+path]
				t.Errorf("%s: %s is refused unauthored by the build, and the published schema does not declare it (nestedRequiredTypes row: %v; a gap with no row needs one)", component, path, hasRow)
			case !node.Required:
				t.Errorf("%s: %s is refused unauthored by the build, and the published schema does not require it", component, path)
			case node.Type == "" && len(node.Types) == 0:
				t.Errorf("%s: %s is published required with no type; record its type in nestedRequiredTypes", component, path)
			case node.Description == "":
				t.Errorf("%s: %s is published required with no description", component, path)
			}
		}
	}
	// Vacuity guards: the walk reaches a generated path, a hand one, a path
	// through an array and a field under a Required object, and checked a
	// number of paths of the size the measurement found (46 generated and 8
	// hand-refused at go-kure/launcher#1831; a bump of a module may move it).
	for _, guard := range []struct{ component, path string }{
		{"cnpg-pooler", "cluster.name"},
		{"cnpg-pooler", "pgbouncer"},
		{"artifactgenerator", "artifacts[].copy"},
		{"cnpg-databaserole", "cluster.name"},
		{"tcproute", "rules[].backendRefs"},
		{"prometheus-probe", "prober.url"},
		{"mariadb-sqljob", "passwordSecretKeyRef.key"},
	} {
		if _, ok := nestedRequiredPaths(guard.component)[guard.path]; !ok {
			t.Errorf("the walk does not hold %s of %s", guard.path, guard.component)
		}
	}
	if checked < 54 {
		t.Errorf("the walk checked %d paths, want at least 54", checked)
	}
	t.Logf("%d paths of %d kinds", checked, len(components))
}

// TestUnconditionalPaths: a path is unconditional where every ancestor is in
// the list; a path under an ancestor the list leaves out is not, and an array
// mark is no part of the lookup.
func TestUnconditionalPaths(t *testing.T) {
	list := []string{"a", "a.b", "a.b.c", "d.e", "arr", "arr[].x", "arr[].x.y", "p.q.r", "p"}
	got := unconditionalPaths(list)
	want := []string{"a", "a.b", "a.b.c", "arr", "arr[].x", "arr[].x.y", "p"}
	if !slices.Equal(got, want) {
		t.Errorf("unconditionalPaths = %v, want %v", got, want)
	}
}

// TestPublishNestedRequired_Declares: the helper declares what is missing and
// keeps what is declared, and leaves its input alone.
func TestPublishNestedRequired_Declares(t *testing.T) {
	// cnpg-pooler: `cluster` is declared (open, Required) and `cluster.name` is
	// not; `pgbouncer` is declared with its own description.
	in := map[string]oam.PropertySchema{
		"cluster":   {Type: oam.PropertyTypeObject, AdditionalProperties: true, Required: true, Description: "kept"},
		"pgbouncer": {Type: oam.PropertyTypeObject, AdditionalProperties: true, Required: true},
	}
	out := publishNestedRequired("cnpg-pooler", in)
	name, ok := schemaNode(out, "cluster.name")
	if !ok || !name.Required || name.Type != oam.PropertyTypeString || !strings.HasPrefix(name.Description, "Required: ") {
		t.Errorf("cluster.name = %+v (declared %v), want a Required string node saying why", name, ok)
	}
	if cluster := out["cluster"]; cluster.Description != "kept" || !cluster.AdditionalProperties || cluster.Type != oam.PropertyTypeObject {
		t.Errorf("cluster = %+v, want it kept open with its description", cluster)
	}
	if len(in["cluster"].Properties) != 0 {
		t.Errorf("the input schema was modified: %+v", in["cluster"])
	}

	// A field inside an array element: the array is declared, its element is not
	// described further, and the field is declared as an array of open objects.
	routeIn := map[string]oam.PropertySchema{"rules": {
		Type: oam.PropertyTypeArray, Required: true, Description: "rules",
		Items: &oam.PropertySchema{Type: oam.PropertyTypeObject, AdditionalProperties: true, Description: "a rule"},
	}}
	route := publishNestedRequired("tcproute", routeIn)
	backends, ok := schemaNode(route, "rules[].backendRefs")
	if !ok || !backends.Required || backends.Type != oam.PropertyTypeArray || backends.Items == nil || backends.Items.Type != oam.PropertyTypeObject {
		t.Fatalf("rules[].backendRefs = %+v (declared %v), want a Required array of objects", backends, ok)
	}
	if len(routeIn["rules"].Items.Properties) != 0 {
		t.Errorf("the input schema was modified: %+v", routeIn["rules"].Items)
	}

	// A field that is the parent of another is declared with its own type, and
	// the field below it is declared in it (artifactgenerator `copy` and
	// `copy[].from`).
	artifactIn := map[string]oam.PropertySchema{"artifacts": {
		Type: oam.PropertyTypeArray, Required: true, Description: "artifacts",
		Items: &oam.PropertySchema{Type: oam.PropertyTypeObject, AdditionalProperties: true, Description: "an artifact"},
	}}
	artifact := publishNestedRequired("artifactgenerator", artifactIn)
	if from, ok := schemaNode(artifact, "artifacts[].copy[].from"); !ok || !from.Required || from.Type != oam.PropertyTypeString {
		t.Errorf("artifacts[].copy[].from = %+v (declared %v), want a Required string", from, ok)
	}
	if copyNode, ok := schemaNode(artifact, "artifacts[].copy"); !ok || !copyNode.Required || copyNode.Type != oam.PropertyTypeArray {
		t.Errorf("artifacts[].copy = %+v (declared %v), want a Required array", copyNode, ok)
	}

	// A path whose ancestor the schema does not declare is left out, never
	// declared untyped or half; and publishing twice changes nothing.
	if bare := publishNestedRequired("tcproute", map[string]oam.PropertySchema{}); len(bare) != 0 {
		t.Errorf("a schema without rules was changed: %+v", bare)
	}
	if again := publishNestedRequired("tcproute", route); !equalSchemas(again, route) {
		t.Errorf("publishing twice changed the schema")
	}
}

// TestNestedRequiredTypes_MatchTheAPI holds nestedRequiredTypes to the kinds:
// each entry is a path the kind publishes, and its type is the one the kind's
// API (its CRD, or the source of its type) gives the field.
func TestNestedRequiredTypes_MatchTheAPI(t *testing.T) {
	for _, key := range slices.Sorted(maps.Keys(nestedRequiredTypes)) {
		component, path, _ := strings.Cut(key, " ")
		if _, ok := nestedRequiredPaths(component)[path]; !ok {
			t.Errorf("nestedRequiredTypes holds %s, which the kind publishes no such path of; drop it", key)
			continue
		}
		k, ok := requiredWrittenKind(component)
		if !ok {
			t.Errorf("%s is not measured by requiredWrittenKinds", component)
			continue
		}
		field, ok := k.schema(t).props[path]
		switch {
		case !ok:
			t.Errorf("%s: the API has no field %s", component, path)
		case field.XIntOrString:
			t.Errorf("%s: %s is an int-or-string in the API, and nestedRequiredTypes holds %q", component, path, nestedRequiredTypes[key])
		case field.Type != string(nestedRequiredTypes[key]):
			t.Errorf("%s: %s is a %q in the API, and nestedRequiredTypes holds %q", component, path, field.Type, nestedRequiredTypes[key])
		}
	}
}

func equalSchemas(a, b map[string]oam.PropertySchema) bool {
	return len(a) == len(b) && slices.EqualFunc(slices.Sorted(maps.Keys(a)), slices.Sorted(maps.Keys(b)), func(x, y string) bool {
		return x == y && schemaEqual(a[x], b[y])
	})
}

func schemaEqual(a, b oam.PropertySchema) bool {
	if a.Type != b.Type || a.Required != b.Required || a.Description != b.Description || a.AdditionalProperties != b.AdditionalProperties {
		return false
	}
	if (a.Items == nil) != (b.Items == nil) || (a.Items != nil && !schemaEqual(*a.Items, *b.Items)) {
		return false
	}
	return equalSchemas(a.Properties, b.Properties)
}

// handRefusedBases is the base of a handRefusedRequired entry that the kind's
// base in the harness cannot author, by kind and path: an advertisement takes
// `interface` or `service` by its type alone.
var handRefusedBases = map[string]map[string]any{
	"cilium-bgpadvertisement advertisements[].interface.name": {"advertisements": []any{map[string]any{
		"advertisementType": "Interface", "interface": map[string]any{"name": "lo"},
	}}},
	"cilium-bgpadvertisement advertisements[].service.addresses": {"advertisements": []any{map[string]any{
		"advertisementType": "Service", "service": map[string]any{"addresses": []any{"ClusterIP"}},
	}}},
}

// TestHandRefusedRequired_RefusedByBuild holds each handRefusedRequired entry
// to the kind's own refusal: the document that builds with the field refuses
// without it, naming it. An entry the kind no longer refuses fails here, so the
// published schema never requires what the build accepts.
func TestHandRefusedRequired_RefusedByBuild(t *testing.T) {
	for _, component := range slices.Sorted(maps.Keys(handRefusedRequired)) {
		k, ok := requiredWrittenKind(component)
		if !ok {
			t.Fatalf("%s is not measured by requiredWrittenKinds", component)
		}
		schema := k.schema(t)
		// A CRD types no path below an object it leaves open, so a sample of a
		// match expression there is typed here: Exists takes no values.
		for path := range handRefusedRequired[component] {
			if _, typed := schema.props[path]; typed {
				continue
			}
			switch {
			case strings.HasSuffix(path, ".matchExpressions[].key"):
				schema.props[path] = apiextensionsv1.JSONSchemaProps{Type: "string"}
			case strings.HasSuffix(path, ".matchExpressions[].operator"):
				schema.props[path] = apiextensionsv1.JSONSchemaProps{Type: "string", Enum: []apiextensionsv1.JSON{{Raw: []byte(`"Exists"`)}}}
			}
		}
		for _, path := range slices.Sorted(maps.Keys(handRefusedRequired[component])) {
			base := pinCopy(k.base)
			if own, ok := handRefusedBases[component+" "+path]; ok {
				base = pinCopy(own)
			}
			pinFill(base, schema, "")
			if _, err := pinBuild(k, base); err != nil {
				t.Fatalf("%s: the base of %s does not build: %v", component, path, err)
			}
			with, err := pinControl(k, base, path, schema)
			if err != nil {
				t.Errorf("%s: no document builds with %s authored: %v", component, path, err)
				continue
			}
			without := pinCopy(with)
			parent, name, _ := pinParent(without, path, false)
			delete(parent, name)
			if _, err := pinBuild(k, without); err == nil || !pinRefusalNames(path, err) {
				t.Errorf("%s: the document without %s builds or is refused for another reason: %v", component, path, err)
			}
		}
	}
}

// TestCnpgPooler_KeyInAnotherCase pins what a key authored in another case
// does. Below the top level the schema takes it, as the build's decoder reads
// it: `Name` satisfies the required `name` and builds as `name`. At the top
// level it is refused as an unsupported field. The behaviour is documented in
// the conventions page; a change to it is made on purpose.
func TestCnpgPooler_KeyInAnotherCase(t *testing.T) {
	h := &CnpgPoolerHandler{}
	validate := func(component oam.Component) error {
		app := &oam.Application{Spec: oam.ApplicationSpec{Components: []oam.Component{component}}}
		_, err := oam.NewTransformer(map[string]oam.ComponentHandler{"cnpg-pooler": h}, nil).ValidateAuthoredProperties(app)
		return err
	}

	nested := oam.Component{Name: "web", Type: "cnpg-pooler", Properties: map[string]any{"cluster": map[string]any{"Name": "db"}, "pgbouncer": map[string]any{}}}
	if err := validate(nested); err != nil {
		t.Fatalf("nested: ValidateAuthoredProperties = %v, want the key taken", err)
	}
	config, err := h.ToApplicationConfig(&nested, "default")
	if err != nil {
		t.Fatalf("nested: build: %v", err)
	}
	if got := config.(*CnpgPoolerConfig).Spec.Cluster.Name; got != "db" {
		t.Errorf("nested: spec.cluster.name = %q, want db", got)
	}

	top := oam.Component{Name: "web", Type: "cnpg-pooler", Properties: map[string]any{"Cluster": map[string]any{"name": "db"}, "pgbouncer": map[string]any{}}}
	if err := validate(top); err == nil || !strings.Contains(err.Error(), `unsupported field "Cluster"`) {
		t.Errorf("top: ValidateAuthoredProperties = %v, want the unsupported field refusal", err)
	}
}

// TestCnpgPooler_OmittedClusterNameFailsSchema: a cnpg-pooler without
// cluster.name fails schema validation, not the build.
func TestCnpgPooler_OmittedClusterNameFailsSchema(t *testing.T) {
	h := &CnpgPoolerHandler{}
	app := &oam.Application{Spec: oam.ApplicationSpec{Components: []oam.Component{{
		Name: "web", Type: "cnpg-pooler",
		Properties: map[string]any{"cluster": map[string]any{}, "pgbouncer": map[string]any{}},
	}}}}
	_, err := oam.NewTransformer(map[string]oam.ComponentHandler{"cnpg-pooler": h}, nil).ValidateAuthoredProperties(app)
	if err == nil || !strings.Contains(err.Error(), `"name" is required`) {
		t.Errorf("ValidateAuthoredProperties = %v, want the required refusal of cluster.name", err)
	}
}
