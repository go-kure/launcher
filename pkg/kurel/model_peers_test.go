package kurel_test

import (
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"

	networkingv1 "k8s.io/api/networking/v1"

	"github.com/go-kure/launcher/pkg/kurel"
	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/model"
)

// These tests pin a networkpolicy trait written inside a model
// (go-kure/launcher#2209): a `component` peer names an entry of that model, and
// the policy selects the pods of the trait's own part.

func modelDoc(name, spec string) string {
	return "apiVersion: launcher.gokure.dev/v1alpha1\nkind: Model\nmetadata:\n  name: " + name +
		"\n  version: v1\nspec:\n  outputs: {}\n" + spec
}

// entry is one spec.components entry; more are further lines of it.
func entry(id, typ, properties string, more ...string) string {
	out := "    - id: " + id + "\n      type: " + typ + "\n      properties: " + properties + "\n"
	for _, line := range more {
		out += "      " + line + "\n"
	}
	return out
}

func netpolOf(properties string) string {
	return "traits: [{type: networkpolicy@v1, properties: " + properties + "}]"
}

func fromPeer(id string) string { return `{ingress: [{from: [{component: ` + id + `}]}]}` }

const (
	webProperties  = `{image: "registry.example.test/web:1", port: 8080}`
	pgProperties   = `{version: "16", storageSize: 1Gi}`
	workerProps    = `{image: "registry.example.test/worker:1"}`
	svcProperties  = `{ports: [{port: 80}]}`
	loopOverInputs = `forEach: {as: i, in: "${ lists.range(inputs.n) }"}`
)

const countInput = "  inputs:\n    n: {type: integer, default: 2}\n  components:\n"

type modelBuild struct {
	policies map[string]*networkingv1.NetworkPolicy
	warnings []string
}

// buildModels builds app with the models docs, in the order given, registered.
func buildModels(t *testing.T, app string, docs ...string) (modelBuild, error) {
	t.Helper()
	return buildModelsOn(t, kurel.NewBuiltinTransformer(), app, docs...)
}

// buildModelsOn is buildModels on a transformer the test has added to.
func buildModelsOn(t *testing.T, tr *oam.Transformer, app string, docs ...string) (modelBuild, error) {
	t.Helper()
	registry := model.NewRegistry(tr)
	for _, doc := range docs {
		if strings.Contains(doc, "\nkind: Trait\n") {
			trait, err := model.LoadTrait([]byte(doc))
			if err != nil {
				t.Fatalf("model.LoadTrait: %v", err)
			}
			if err := registry.RegisterTrait(trait); err != nil {
				t.Fatalf("RegisterTrait: %v", err)
			}
			continue
		}
		m, err := model.Load([]byte(doc))
		if err != nil {
			t.Fatalf("model.Load: %v", err)
		}
		if err := registry.Register(m); err != nil {
			t.Fatalf("Register: %v", err)
		}
	}
	got := modelBuild{policies: map[string]*networkingv1.NetworkPolicy{}}
	tr.SetWarningHandler(func(line string) { got.warnings = append(got.warnings, line) })
	parsed, err := oam.ParseWithExtraTypes([]byte(app), nil, tr.LowerableTypes())
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	cluster, err := tr.Transform(parsed, oam.TransformContext{})
	if err != nil {
		return got, err
	}
	apps, err := oam.GenerateApplications(cluster)
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	for _, generated := range apps {
		for _, object := range generated.Objects {
			if policy, ok := (*object).(*networkingv1.NetworkPolicy); ok {
				got.policies[policy.Name] = policy
			}
		}
	}
	return got, nil
}

// frontApp is the Application "shop" whose component "front" is of the type
// model, with further lines of it, beside the components others.
func frontApp(model, more string, others ...string) string {
	return "apiVersion: launcher.gokure.dev/v1alpha1\nkind: Application\nmetadata:\n  name: shop\n  namespace: shop\n" +
		"spec:\n  components:\n    - name: front\n      type: " + model + "@v1\n" + more + strings.Join(others, "")
}

func partLabels(component, part string) map[string]string {
	labels := componentLabels(component)
	labels[oam.PartLabelKeyForDomain("")] = part
	return labels
}

// wantPolicy holds the policy name to select the pods of selects and to let in
// from, rule by rule.
func wantPolicy(t *testing.T, got modelBuild, name string, selects map[string]string, from ...map[string]string) {
	t.Helper()
	policy := got.policies[name]
	if policy == nil {
		t.Fatalf("no policy %q among %v", name, slices.Sorted(maps.Keys(got.policies)))
	}
	if !maps.Equal(policy.Spec.PodSelector.MatchLabels, selects) {
		t.Errorf("%s selects %v, want %v", name, policy.Spec.PodSelector.MatchLabels, selects)
	}
	var peers []map[string]string
	for _, rule := range policy.Spec.Ingress {
		peers = append(peers, peerSelectors(t, rule.From)...)
	}
	if !reflect.DeepEqual(peers, from) {
		t.Errorf("%s lets in %v, want %v", name, peers, from)
	}
}

func TestModelPeer(t *testing.T) {
	pg := map[string]string{"cnpg.io/cluster": "front-pg"}
	web := entry("web", "webservice@v1", webProperties)
	db := entry("db", "webservice@v1", webProperties, netpolOf(fromPeer("web")))
	for _, tc := range []struct {
		name  string
		spec  string
		other string
		want  map[string][]map[string]string // policy name: selector, then peers
	}{
		{
			name: "the parts web and db",
			spec: "  components:\n" + web + db,
			want: map[string][]map[string]string{"front-db-allow": {partLabels("front", "front-db"), partLabels("front", "front-web")}},
		},
		{
			name:  "the application has a web of its own",
			spec:  "  components:\n" + web + db,
			other: peerComponent("web", "webservice", webProperties),
			want:  map[string][]map[string]string{"front-db-allow": {partLabels("front", "front-db"), partLabels("front", "front-web")}},
		},
		{
			name: "a looped entry is every component it gave",
			spec: countInput +
				entry("web", "webservice@v1", webProperties, `name: "${ 'web-' + string(i) }"`, loopOverInputs) + db,
			want: map[string][]map[string]string{"front-db-allow": {partLabels("front", "front-db"), partLabels("front", "front-web-0"), partLabels("front", "front-web-1")}},
		},
		{
			name: "a trait of a looped entry selects its own component",
			spec: countInput + web +
				entry("db", "webservice@v1", webProperties, `name: "${ 'db-' + string(i) }"`, loopOverInputs, netpolOf(fromPeer("web"))),
			want: map[string][]map[string]string{
				"front-db-0-allow": {partLabels("front", "front-db-0"), partLabels("front", "front-web")},
				"front-db-1-allow": {partLabels("front", "front-db-1"), partLabels("front", "front-web")},
			},
		},
		{
			name: "an operator's part as a peer",
			spec: "  components:\n" + entry("pg", "postgresql@v1", pgProperties) +
				entry("web", "webservice@v1", webProperties, netpolOf(fromPeer("pg"))),
			want: map[string][]map[string]string{"front-web-allow": {partLabels("front", "front-web"), pg}},
		},
		{
			// The way the refusal of a policy on an operator's part names.
			name: "a networkpolicy component on an operator's part",
			spec: "  components:\n" + entry("pg", "postgresql@v1", pgProperties) + entry("guard", "networkpolicy@v1",
				`{podSelector: {matchLabels: {cnpg.io/cluster: "${ components.pg.cluster.name }"}}, ingress: [{from: [{podSelector: {matchLabels: {role: admin}}}]}]}`),
			want: map[string][]map[string]string{"front-guard": {pg, {"role": "admin"}}},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := buildModels(t, frontApp("stack.example.test", "", tc.other), modelDoc("stack.example.test", tc.spec))
			if err != nil {
				t.Fatalf("Transform: %v", err)
			}
			for name, want := range tc.want {
				wantPolicy(t, got, name, want[0], want[1:]...)
			}
		})
	}
}

// A switched-off entry, and a loop that gives nothing, leave their peer out, and
// a rule left with no peer goes with it: the policy is never wider for it.
func TestModelPeer_SwitchedOff(t *testing.T) {
	spec := "  inputs:\n    n: {type: integer, default: 0}\n    on: {type: boolean, default: false}\n  components:\n" +
		entry("web", "webservice@v1", webProperties) +
		entry("off", "webservice@v1", webProperties, `when: "${ inputs.on }"`) +
		entry("none", "webservice@v1", webProperties, `name: "${ 'none-' + string(i) }"`, loopOverInputs) +
		entry("db", "webservice@v1", webProperties,
			netpolOf(`{ingress: [{from: [{component: web}, {component: off}]}, {from: [{component: none}]}]}`))
	got, err := buildModels(t, frontApp("stack.example.test", ""), modelDoc("stack.example.test", spec))
	if err != nil {
		t.Fatalf("Transform: %v", err)
	}
	wantPolicy(t, got, "front-db-allow", partLabels("front", "front-db"), partLabels("front", "front-web"))
	if types := got.policies["front-db-allow"].Spec.PolicyTypes; !slices.Equal(types, []networkingv1.PolicyType{networkingv1.PolicyTypeIngress}) {
		t.Errorf("policyTypes = %v, want Ingress", types)
	}
	const at = `component "front-db" trait "networkpolicy": `
	want := []string{
		at + `ingress[0].from[1].component: component "off" is switched off; the peer is left out`,
		at + `ingress[1].from[0].component: component "none" is switched off; the peer is left out`,
		at + `ingress[1]: every peer is switched off; the rule is left out`,
	}
	if !slices.Equal(got.warnings, want) {
		t.Errorf("warnings = %q, want %q", got.warnings, want)
	}
}

// A part that is a model is every pod it makes, and that model's own traits name
// its own entries.
func TestModelPeer_Nested(t *testing.T) {
	inner := modelDoc("inner.example.test", "  traitsTo: [web]\n  components:\n"+
		entry("web", "webservice@v1", webProperties)+
		entry("db", "webservice@v1", webProperties, netpolOf(fromPeer("web"))))
	single := modelDoc("single.example.test", "  traitsTo: [main]\n  components:\n"+
		entry("main", "webservice@v1", webProperties))
	outer := modelDoc("outer.example.test", "  components:\n"+
		entry("app", "inner.example.test@v1", "{}")+
		entry("one", "single.example.test@v1", "{}", netpolOf(fromPeer("app"))))
	got, err := buildModels(t, frontApp("outer.example.test", ""), inner, single, outer)
	if err != nil {
		t.Fatalf("Transform: %v", err)
	}
	wantPolicy(t, got, "front-one-main-allow", partLabels("front", "front-one-main"),
		partLabels("front", "front-app-web"), partLabels("front", "front-app-db"))
	wantPolicy(t, got, "front-app-db-allow", partLabels("front", "front-app-db"), partLabels("front", "front-app-web"))
}

// copyRule adds beside its carrier a copy of it under a name of its own, as a
// trait that adds a second workload does. A typ makes the added component one of
// that type, without properties.
type copyRule struct {
	name func(carrier string) string
	typ  string
}

func (copyRule) TraitType() string { return "copy" }

func (r copyRule) LowerTrait(_ *oam.Trait, lctx oam.LoweringContext) (oam.LoweringResult, error) {
	added := *lctx.Component
	added.Name = r.name(added.Name)
	added.Traits = nil
	if r.typ != "" {
		added.Type, added.Properties = r.typ, map[string]any{}
	}
	return oam.LoweringResult{Components: []oam.Component{added}}, nil
}

// aliasRule lowers a component of type alias to a webservice of the same name.
type aliasRule struct{}

func (aliasRule) ComponentType() string { return "alias" }

func (aliasRule) LowerComponent(c *oam.Component, _ oam.LoweringContext) (oam.LoweringResult, error) {
	return oam.LoweringResult{Components: []oam.Component{{
		Name:       c.Name,
		Type:       "webservice@v1",
		Properties: map[string]any{"image": "registry.example.test/web:1", "port": 8080},
	}}}, nil
}

// copying is a transformer on which rule runs for the trait copy@v1.
func copying(t *testing.T, rule copyRule) *oam.Transformer {
	t.Helper()
	tr := kurel.NewBuiltinTransformer()
	tr.RegisterTraitLowering(rule)
	tr.RegisterComponentLowering(aliasRule{})
	if err := tr.DeclareTraitTypes(map[string]oam.TypeID{"copy": {Name: "copy", Version: "v1"}}); err != nil {
		t.Fatalf("DeclareTraitTypes: %v", err)
	}
	return tr
}

// The copy is a workload beside the part, so a peer that names the part which
// holds its carrier does not let it in.
func TestModelPeer_TraitAddedWorkload(t *testing.T) {
	inner := modelDoc("inner.example.test", "  traitsTo: [web]\n  components:\n"+
		entry("web", "webservice@v1", webProperties, "traits: [{type: copy@v1, properties: {}}]"))
	outer := modelDoc("outer.example.test", "  components:\n"+
		entry("app", "inner.example.test@v1", "{}")+
		entry("db", "webservice@v1", webProperties, netpolOf(fromPeer("app"))))
	// The name the nested part had before its model replaced it.
	partName := func(string) string { return "front-app" }
	for name, rule := range map[string]copyRule{
		"a name of its own":    {name: func(carrier string) string { return carrier + "-copy" }},
		"the name of the part": {name: partName},
		// Lowered in its turn, the copy records that name as what it came from.
		"the name of the part, lowered again": {name: partName, typ: "alias"},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := buildModelsOn(t, copying(t, rule), frontApp("outer.example.test", ""), inner, outer)
			if err != nil {
				t.Fatalf("Transform: %v", err)
			}
			wantPolicy(t, got, "front-db-allow", partLabels("front", "front-db"), partLabels("front", "front-app-web"))
		})
	}
}

// A model a trait adds as a component finds its own parts, and only those.
func TestModelPeer_TraitAddedModel(t *testing.T) {
	side := modelDoc("side.example.test", "  components:\n"+
		entry("web", "webservice@v1", webProperties)+
		entry("db", "webservice@v1", webProperties, netpolOf(fromPeer("web"))))
	stack := modelDoc("stack.example.test", "  traitsTo: [web]\n  components:\n"+
		entry("web", "webservice@v1", webProperties, "traits: [{type: copy@v1, properties: {}}]"))
	rule := copyRule{name: func(carrier string) string { return carrier + "-side" }, typ: "side.example.test@v1"}
	got, err := buildModelsOn(t, copying(t, rule), frontApp("stack.example.test", ""), side, stack)
	if err != nil {
		t.Fatalf("Transform: %v", err)
	}
	wantPolicy(t, got, "front-web-side-db-allow", partLabels("front", "front-web-side-db"), partLabels("front", "front-web-side-web"))
}

// A part that is a model of one workload and objects without pods has one set of
// pods, so a trait on it selects them.
func TestModelPeer_NestedPodless(t *testing.T) {
	inner := modelDoc("inner.example.test", "  traitsTo: [web]\n  components:\n"+
		entry("web", "webservice@v1", webProperties)+
		entry("cfg", "manifests@v1", `{inline: "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: cfg\n"}`))
	outer := modelDoc("outer.example.test", "  components:\n"+
		entry("web", "webservice@v1", webProperties)+
		entry("app", "inner.example.test@v1", "{}", netpolOf(fromPeer("web"))))
	got, err := buildModels(t, frontApp("outer.example.test", ""), inner, outer)
	if err != nil {
		t.Fatalf("Transform: %v", err)
	}
	wantPolicy(t, got, "front-app-web-allow", partLabels("front", "front-app-web"), partLabels("front", "front-web"))
}

// Written on a component from outside, the trait keeps its meaning: the whole
// component, and peers that are components of the application.
func TestModelPeer_FromOutside(t *testing.T) {
	spec := "  traitsTo: [web]\n  components:\n" + entry("web", "webservice@v1", webProperties) +
		entry("pg", "postgresql@v1", pgProperties)
	more := "      traits:\n        - type: networkpolicy\n          properties: " + fromPeer("other") + "\n"
	got, err := buildModels(t, frontApp("stack.example.test", more, peerComponent("other", "webservice", webProperties)),
		modelDoc("stack.example.test", spec))
	if err != nil {
		t.Fatalf("Transform: %v", err)
	}
	wantPolicy(t, got, "front-web-allow", componentLabels("front"), componentLabels("other"))
}

func TestModelPeer_TraitDocument(t *testing.T) {
	// A kind: Trait document's policy sits on the user's component, so it keeps
	// naming components of the application.
	doc := "apiVersion: launcher.gokure.dev/v1alpha1\nkind: Trait\nmetadata:\n  name: guard.example.test\n  version: v1\n" +
		"spec:\n  supports: [\"*\"]\n  carrierTraits:\n    - id: guard\n      type: networkpolicy@v1\n      properties: " + fromPeer("other") + "\n"
	app := frontApp("webservice", "      properties: "+webProperties+"\n      traits:\n        - {type: guard.example.test@v1, properties: {}}\n",
		peerComponent("other", "webservice", webProperties))
	got, err := buildModels(t, app, doc)
	if err != nil {
		t.Fatalf("Transform: %v", err)
	}
	wantPolicy(t, got, "front-allow", componentLabels("front"), componentLabels("other"))
}

func TestModelPeer_Refused(t *testing.T) {
	web := entry("web", "webservice@v1", webProperties)
	api := entry("api", "worker@v1", workerProps)
	svc := func(more ...string) string { return entry("svc", "service@v1", svcProperties, more...) }
	inner := modelDoc("inner.example.test", "  traitsTo: [web]\n  components:\n"+web+entry("db", "webservice@v1", webProperties))
	for _, tc := range []struct {
		name string
		spec string
		want []string
		not  string
	}{
		{
			name: "no entry of the model",
			spec: "  inputs:\n    peer: {type: string, default: secretive}\n  components:\n" +
				entry("db", "webservice@v1", webProperties, netpolOf(fromPeer(`"${ inputs.peer }"`))),
			want: []string{`ingress[0].from[0]: component: not an id of spec.components of model "stack.example.test@v1.0.0"`, `"db"`, "podSelector"},
			not:  "secretive",
		},
		{
			name: "a peer with no pods",
			spec: "  components:\n" + entry("web", "webservice@v1", webProperties, netpolOf(fromPeer("svc"))) + svc(),
			want: []string{`part "svc" runs no pods`},
		},
		{
			name: "a policy on an operator's part",
			spec: "  components:\n" + web + entry("pg", "postgresql@v1", pgProperties, netpolOf(fromPeer("web"))),
			want: []string{`part "pg"`, "no label launcher writes", "component of kind networkpolicy"},
		},
		{
			name: "a policy with two parts beside it",
			spec: "  components:\n" + web + api + svc(netpolOf(fromPeer("web"))),
			want: []string{"runs no pods, and more than one part"},
		},
		{
			name: "a policy on a model of two parts",
			spec: "  components:\n" + web + entry("app", "inner.example.test@v1", "{}", netpolOf(fromPeer("web"))),
			want: []string{`part "app"`, "more than one part", "write the trait in that model"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := buildModels(t, frontApp("stack.example.test", ""), inner, modelDoc("stack.example.test", tc.spec))
			if err == nil {
				t.Fatal("Transform: no error")
			}
			for _, want := range tc.want {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("err = %v, want %q in it", err, want)
				}
			}
			if tc.not != "" && strings.Contains(err.Error(), tc.not) {
				t.Errorf("err = %v, want no %q in it", err, tc.not)
			}
		})
	}
}

// A Service takes the pods of the one part beside it, as a budget does.
func TestModelPeer_PolicyBeside(t *testing.T) {
	spec := "  components:\n" + entry("api", "worker@v1", workerProps) +
		entry("svc", "service@v1", svcProperties, netpolOf(`{ingress: [{from: [{podSelector: {matchLabels: {role: admin}}}]}]}`))
	got, err := buildModels(t, frontApp("stack.example.test", ""), modelDoc("stack.example.test", spec))
	if err != nil {
		t.Fatalf("Transform: %v", err)
	}
	wantPolicy(t, got, "front-svc-allow", partLabels("front", "front-api"), map[string]string{"role": "admin"})
}
