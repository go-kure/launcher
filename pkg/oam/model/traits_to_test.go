package model_test

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/go-kure/kure/pkg/stack"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/model"
)

// A model names in spec.traitsTo the parts that take the traits of its component: exactly one of
// them is emitted, and it receives every trait that is not object-wide. An object-wide trait goes
// to every part of any model (go-kure/launcher#2051).

const (
	metadataIdentity = "metadata.launcher.gokure.dev@v1"
	pruneAnnotation  = "kustomize.toolkit.fluxcd.io/prune"
	forceAnnotation  = "kustomize.toolkit.fluxcd.io/force"
)

// traitsToDoc is a model named name. traitsTo is the whole `  traitsTo:` line, or empty.
func traitsToDoc(name, traitsTo, parts string) string {
	head := "apiVersion: launcher.gokure.dev/v1alpha1\nkind: Model\nmetadata:\n  name: " + name + "\n  version: v1\nspec:\n  celEnv: \"1\"\n"
	inputs := "  inputs:\n    off: {type: boolean, default: false}\n    alt: {type: boolean, default: false}\n    side: {type: boolean, default: false}\n"
	outputs := "  outputs:\n    claim: \"${ components.data.name }\"\n"
	return head + inputs + outputs + traitsTo + "  components:\n" + parts
}

// traitsToParts has a claim, two parts that can be the target and one more that runs pods.
const traitsToParts = `
    - id: data
      type: persistentvolumeclaim@v1
      properties: {size: 1Gi}
    - id: app
      type: webservice@v1
      when: ${ !inputs.off }
      properties: {image: nginx:1.27, port: 8080}
    - id: alt
      type: worker@v1
      when: ${ inputs.alt }
      properties: {image: busybox:1.36}
    - id: side
      type: worker@v1
      when: ${ inputs.side }
      properties: {image: busybox:1.36}
`

const targeted = "  traitsTo: [app, alt]\n"

func targetedDoc() string   { return traitsToDoc("webapp.acme.example", targeted, traitsToParts) }
func untargetedDoc() string { return traitsToDoc("webapp.acme.example", "", traitsToParts) }

func webapp(props map[string]any, traits ...oam.Trait) []oam.Component {
	if props == nil {
		props = map[string]any{}
	}
	return []oam.Component{{Name: "orders", Type: webappType, Properties: props, Traits: traits}}
}

func envTrait(name, value string) oam.Trait {
	return oam.Trait{Type: "env", Properties: map[string]any{"name": name, "value": value}}
}

func teamLabel(typ string) oam.Trait {
	return oam.Trait{Type: typ, Properties: map[string]any{"labels": map[string]any{"team": "a"}}}
}

// envNames is the names of the env entries of the containers of the Deployment name.
func envNames(t *testing.T, objs map[[2]string]map[string]any, name string) []string {
	t.Helper()
	dep, ok := objs[[2]string{"Deployment", name}]
	if !ok {
		t.Fatalf("no Deployment %s: %v", name, names(objs, "Deployment"))
	}
	var out []string
	containers, _ := prop(t, dep, "spec", "template", "spec", "containers").([]any)
	for _, c := range containers {
		env, _ := c.(map[string]any)["env"].([]any)
		for _, e := range env {
			out = append(out, e.(map[string]any)["name"].(string))
		}
	}
	return out
}

func meta(obj map[string]any, field, key string) any {
	md, _ := obj["metadata"].(map[string]any)
	m, _ := md[field].(map[string]any)
	return m[key]
}

func podLabel(obj map[string]any, key string) any {
	spec, _ := obj["spec"].(map[string]any)
	tpl, _ := spec["template"].(map[string]any)
	return meta(tpl, "labels", key)
}

func requireEvery(t *testing.T, objs map[[2]string]map[string]any, field, key, want string) {
	t.Helper()
	if len(objs) < 3 {
		t.Fatalf("only %d objects", len(objs))
	}
	for id, obj := range objs {
		if got := meta(obj, field, key); got != want {
			t.Errorf("%s %s: %s[%q] = %v, want %q", id[0], id[1], field, key, got, want)
		}
	}
}

func requireError(t *testing.T, err, sentinel error, wants ...string) {
	t.Helper()
	if err == nil {
		t.Fatal("accepted")
	}
	if sentinel != nil && !errors.Is(err, sentinel) {
		t.Errorf("error does not wrap %v: %v", sentinel, err)
	}
	for _, want := range wants {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error does not name %q: %v", want, err)
		}
	}
}

func TestTraitsTo_TheTargetTakesTheTraitAndNoOtherPart(t *testing.T) {
	tr, _ := registered(t, targetedDoc())
	objs := objectsOK(t, tr, webapp(map[string]any{"side": true}, envTrait("MODE", "blue")), nil)
	if got := envNames(t, objs, "orders-app"); !reflect.DeepEqual(got, []string{"MODE"}) {
		t.Errorf("env of the target = %v, want [MODE]", got)
	}
	if got := envNames(t, objs, "orders-side"); len(got) != 0 {
		t.Errorf("env of a part that is no target = %v, want none", got)
	}
}

// The other listed part is the target where the first is not emitted.
func TestTraitsTo_TheEmittedListedPartIsTheTarget(t *testing.T) {
	tr, _ := registered(t, targetedDoc())
	objs := objectsOK(t, tr, webapp(map[string]any{"off": true, "alt": true}, envTrait("MODE", "blue")), nil)
	if got := envNames(t, objs, "orders-alt"); !reflect.DeepEqual(got, []string{"MODE"}) {
		t.Errorf("env of the target = %v, want [MODE]", got)
	}
}

func TestTraitsTo_ZeroOrTwoEmittedIsAnError(t *testing.T) {
	for name, props := range map[string]map[string]any{
		"zero": {"off": true},
		"two":  {"alt": true},
	} {
		for with, traits := range map[string][]oam.Trait{"no trait": nil, "a trait": {envTrait("MODE", "blue")}} {
			t.Run(name+", "+with, func(t *testing.T) {
				tr, _ := registered(t, targetedDoc())
				wants := []string{`"orders"`, webappType, `"app"`, `"alt"`, "traitsTo"}
				_, err := objects(t, tr, webapp(props, traits...), nil)
				requireError(t, err, model.ErrInvalid, wants...)

				// The queries of a model that publishes outputs render it as the build does.
				c := webapp(props, traits...)[0]
				_, err = tr.ComponentOutputs(&c)
				requireError(t, err, model.ErrInvalid, wants...)
				_, err = tr.ComponentEndpoints(&c)
				requireError(t, err, model.ErrInvalid, wants...)
			})
		}
	}
}

func TestTraitsTo_ObjectWideTraitsGoToEveryPart(t *testing.T) {
	for name, doc := range map[string]string{"with traitsTo": targetedDoc(), "without": untargetedDoc()} {
		t.Run(name, func(t *testing.T) {
			tr, _ := registered(t, doc)
			comps := webapp(map[string]any{"side": true},
				teamLabel("metadata"), oam.Trait{Type: "prune-protection"}, oam.Trait{Type: "force-replace"})
			requireEvery(t, objectsOK(t, tr, comps, nil), "labels", "team", "a")
			requireEveryIntent(t, tr, comps, nil)
		})
	}
}

// requireEveryIntent fails unless every application of the build of comps is kept from pruning
// and replaced by force: the two traits set a delivery intent, not an annotation.
func requireEveryIntent(t *testing.T, tr *oam.Transformer, comps []oam.Component, caps map[string]oam.CapabilityBinding) {
	t.Helper()
	cluster, err := tr.Transform(&oam.Application{
		APIVersion: oam.SupportedAPIVersion, Kind: "Application",
		Metadata: oam.Metadata{Name: "shop", Namespace: "demo"},
		Spec:     oam.ApplicationSpec{Components: comps},
	}, oam.TransformContext{Namespace: "demo", Capabilities: caps})
	if err != nil {
		t.Fatalf("Transform: %v", err)
	}
	want := stack.DeliveryIntent{PruneProtection: true, ForceReplace: true}
	seen := 0
	var walk func(n *stack.Node)
	walk = func(n *stack.Node) {
		if n == nil {
			return
		}
		if n.Bundle != nil {
			for _, a := range n.Bundle.Applications {
				seen++
				if a.Delivery != want {
					t.Errorf("application %s: delivery %+v, want %+v", a.Name, a.Delivery, want)
				}
			}
		}
		for _, c := range n.Children {
			walk(c)
		}
	}
	walk(cluster.Node)
	// The claim, the target and the other part that runs pods, at least.
	if seen < 3 {
		t.Fatalf("only %d applications", seen)
	}
}

func TestTraitsTo_PodMetadataGoesToTheTargetOnly(t *testing.T) {
	tr, _ := registered(t, targetedDoc())
	trait := teamLabel("metadata")
	trait.Properties["podMetadata"] = map[string]any{"labels": map[string]any{"tier": "web"}}
	objs := objectsOK(t, tr, webapp(map[string]any{"side": true}, trait), nil)
	requireEvery(t, objs, "labels", "team", "a")
	if got := podLabel(objs[[2]string{"Deployment", "orders-app"}], "tier"); got != "web" {
		t.Errorf("pod label of the target = %v, want web", got)
	}
	if got := podLabel(objs[[2]string{"Deployment", "orders-side"}], "tier"); got != nil {
		t.Errorf("pod label of a part that is no target = %v, want none", got)
	}
	// The trait of the document is as it was.
	if _, ok := trait.Properties["podMetadata"]; !ok {
		t.Error("the authored trait lost its podMetadata")
	}
}

func TestTraitsTo_PodMetadataIsRefusedWithoutATarget(t *testing.T) {
	tr, _ := registered(t, untargetedDoc())
	trait := teamLabel("metadata")
	trait.Properties["podMetadata"] = map[string]any{"labels": map[string]any{"tier": "web"}}
	_, err := objects(t, tr, webapp(nil, trait), nil)
	requireError(t, err, model.ErrTraitsUnsupported, `"orders"`, webappType, "podMetadata")
}

// A null reads as not set, so it asks for no pod labels and needs no target.
func TestTraitsTo_ANullPodMetadataNeedsNoTarget(t *testing.T) {
	tr, _ := registered(t, untargetedDoc())
	trait := teamLabel("metadata")
	trait.Properties["podMetadata"] = nil
	trait.Properties["workload"] = nil
	requireEvery(t, objectsOK(t, tr, webapp(map[string]any{"side": true}, trait), nil), "labels", "team", "a")
}

// The workload of a metadata trait chooses among the pods of one part, with or without a
// podMetadata beside it, so the endpoints query refuses it as the build does.
func TestTraitsTo_AWorkloadChoiceIsRefusedWithoutATarget(t *testing.T) {
	for name, podMetadata := range map[string]bool{"no podMetadata": false, "a null podMetadata": true} {
		t.Run(name, func(t *testing.T) {
			tr, _ := registered(t, untargetedDoc())
			trait := teamLabel("metadata")
			if podMetadata {
				trait.Properties["podMetadata"] = nil
			}
			trait.Properties["workload"] = "Deployment/orders-app"
			wants := []string{`"orders"`, webappType, "(workload)"}
			_, err := objects(t, tr, webapp(nil, trait), nil)
			requireError(t, err, model.ErrTraitsUnsupported, wants...)
			c := webapp(nil, trait)[0]
			_, err = tr.ComponentEndpoints(&c)
			requireError(t, err, model.ErrTraitsUnsupported, wants...)
		})
	}
}

// An outputs query answers names and is no validation: a model that publishes nothing answers
// none, while its build and its endpoints query refuse.
func TestTraitsTo_AnOutputsQueryOfAModelThatPublishesNothingChecksNoTarget(t *testing.T) {
	doc := strings.Replace(targetedDoc(), "  outputs:\n    claim: \"${ components.data.name }\"\n", "  outputs: {}\n", 1)
	tr, _ := registered(t, doc)
	c := webapp(map[string]any{"alt": true})[0]
	outs, err := tr.ComponentOutputs(&c)
	if err != nil || len(outs) != 0 {
		t.Errorf("ComponentOutputs = %+v, %v; want none", outs, err)
	}
	_, err = tr.ComponentEndpoints(&c)
	requireError(t, err, model.ErrInvalid, "traitsTo")
	_, err = objects(t, tr, webapp(map[string]any{"alt": true}), nil)
	requireError(t, err, model.ErrInvalid, "traitsTo")
}

// Two emitted targets of one name are refused by the name check, which names the later part,
// before the number of targets is counted.
func TestTraitsTo_TwoTargetsOfOneNameAreRefusedByTheName(t *testing.T) {
	doc := strings.Replace(targetedDoc(), "    - id: alt\n", "    - id: alt\n      name: app\n", 1)
	tr, _ := registered(t, doc)
	wants := []string{`spec.components entry "alt"`, "orders-app"}
	_, err := objects(t, tr, webapp(map[string]any{"alt": true}), nil)
	requireError(t, err, nil, wants...)
	c := webapp(map[string]any{"alt": true})[0]
	_, err = tr.ComponentEndpoints(&c)
	requireError(t, err, nil, wants...)
}

// ownEnvFroms is the traits a model writes on a part to import the ConfigMaps a and b.
const ownEnvFroms = `      traits:
        - type: env-from.launcher.gokure.dev@v1
          properties: {configMapRef: {name: a}}
        - type: env-from.launcher.gokure.dev@v1
          properties: {configMapRef: {name: b}}
`

func envFromTrait(name string) oam.Trait {
	return oam.Trait{Type: "env-from", Properties: map[string]any{"configMapRef": map[string]any{"name": name}}}
}

// requireEnvFrom fails unless the one container of the Deployment name imports the ConfigMaps
// want, in this order: the later one wins a duplicate key.
func requireEnvFrom(t *testing.T, objs map[[2]string]map[string]any, name string, want ...string) {
	t.Helper()
	dep, ok := objs[[2]string{"Deployment", name}]
	if !ok {
		t.Fatalf("no Deployment %s: %v", name, names(objs, "Deployment"))
	}
	containers, _ := prop(t, dep, "spec", "template", "spec", "containers").([]any)
	if len(containers) != 1 {
		t.Fatalf("containers of %s = %v", name, containers)
	}
	var got []string
	sources, _ := containers[0].(map[string]any)["envFrom"].([]any)
	for _, s := range sources {
		ref, _ := s.(map[string]any)["configMapRef"].(map[string]any)
		got = append(got, ref["name"].(string))
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("envFrom of %s = %v, want %v", name, got, want)
	}
}

// objectsWithCapabilities is objectsOK under the profile binding of expose.
func objectsWithCapabilities(t *testing.T, tr *oam.Transformer, comps []oam.Component) map[[2]string]map[string]any {
	t.Helper()
	cluster, _, err := tr.TransformWithPolicy(&oam.Application{
		APIVersion: oam.SupportedAPIVersion, Kind: "Application",
		Metadata: oam.Metadata{Name: "shop", Namespace: "demo"},
		Spec:     oam.ApplicationSpec{Components: comps},
	}, oam.TransformContext{Namespace: "demo", Capabilities: exposeCapabilities()})
	if err != nil {
		t.Fatalf("TransformWithPolicy: %v", err)
	}
	apps, err := oam.GenerateApplications(cluster)
	if err != nil {
		t.Fatalf("GenerateApplications: %v", err)
	}
	out := map[[2]string]map[string]any{}
	for _, a := range apps {
		for _, o := range a.Objects {
			raw, err := json.Marshal(*o)
			if err != nil {
				t.Fatalf("marshal %s: %v", (*o).GetName(), err)
			}
			var m map[string]any
			if err := json.Unmarshal(raw, &m); err != nil {
				t.Fatalf("unmarshal %s: %v", (*o).GetName(), err)
			}
			out[[2]string{(*o).GetObjectKind().GroupVersionKind().Kind, (*o).GetName()}] = m
		}
	}
	return out
}

func exposeTrait() oam.Trait {
	return oam.Trait{Type: "expose", Properties: map[string]any{"scope": "internal", "hostnames": []any{"app.example"}}}
}

// An outer trait applies after every trait the model wrote on the part, on a role part too, so
// an outer env-from wins a duplicate key over each of the model's. A trait that a trait rule
// lowers, as expose, keeps its place among them.
func TestTraitsTo_AnOuterTraitAppliesAfterTheModelsOwn(t *testing.T) {
	const webapp8080 = "      properties: {image: nginx:1.27, port: 8080}\n"
	webservice := strings.Replace(targetedDoc(), webapp8080, webapp8080+ownEnvFroms, 1)
	worker := strings.Replace(targetedDoc(),
		"      type: webservice@v1\n      when: ${ !inputs.off }\n"+webapp8080,
		"      type: worker@v1\n      when: ${ !inputs.off }\n      properties: {image: nginx:1.27}\n"+ownEnvFroms, 1)
	for name, doc := range map[string]string{"webservice": webservice, "worker": worker} {
		t.Run(name, func(t *testing.T) {
			tr, _ := registered(t, doc)
			requireEnvFrom(t, objectsOK(t, tr, webapp(nil, envFromTrait("c")), nil), "orders-app", "a", "b", "c")
		})
	}
	t.Run("with expose among them", func(t *testing.T) {
		tr, _ := registered(t, webservice)
		objs := objectsWithCapabilities(t, tr, webapp(nil, exposeTrait(), envFromTrait("c")))
		requireEnvFrom(t, objs, "orders-app", "a", "b", "c")
		if got := names(objs, "Ingress"); len(got) != 1 {
			t.Errorf("Ingresses = %v, want one", got)
		}
	})
}

// Through a target that is a model, the outer model's own trait comes after the inner part's and
// the authored one comes last.
func TestTraitsTo_AnOuterTraitKeepsItsPlaceThroughAModelTarget(t *testing.T) {
	const webProps = "      properties: {image: nginx:1.27, port: 8080}\n"
	inner := strings.Replace(innerTargeted, "id: claim", "id: data", 1)
	inner = strings.Replace(inner, webProps, webProps+ownEnvFroms, 1)
	outer := outerParts + `      traits:
        - type: env-from.launcher.gokure.dev@v1
          properties: {configMapRef: {name: o}}
`
	tr, reg := registered(t, traitsToDoc("inner.acme.example", "  traitsTo: [web]\n", inner))
	m, err := model.Load([]byte(traitsToDoc("webapp.acme.example", "  traitsTo: [app]\n", outer)))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if err := reg.Register(m); err != nil {
		t.Fatalf("Register: %v", err)
	}
	requireEnvFrom(t, objectsOK(t, tr, webapp(nil, envFromTrait("c")), nil), "orders-app-web", "a", "b", "o", "c")
}

// prune-protection and force-replace also cover what other traits generate. Written by the model
// on the part and again by the author, they reach every application, the one of expose included.
func TestTraitsTo_ADecoratorOnBothSidesCoversSubApplications(t *testing.T) {
	const own = `      traits:
        - type: prune-protection.launcher.gokure.dev@v1
        - type: force-replace.launcher.gokure.dev@v1
`
	const webProps = "      properties: {image: nginx:1.27, port: 8080}\n"
	tr, _ := registered(t, strings.Replace(targetedDoc(), webProps, webProps+own, 1))
	comps := webapp(nil, oam.Trait{Type: "prune-protection"}, oam.Trait{Type: "force-replace"}, exposeTrait())
	requireEveryIntent(t, tr, comps, exposeCapabilities())
}

// Where every part is skipped, the refusal still names the list.
func TestTraitsTo_NothingEmittedNamesTheList(t *testing.T) {
	const parts = `
    - id: data
      type: persistentvolumeclaim@v1
      when: ${ !inputs.off }
      properties: {size: 1Gi}
    - id: app
      type: worker@v1
      when: ${ !inputs.off }
      properties: {image: nginx:1.27}
`
	doc := strings.Replace(traitsToDoc("webapp.acme.example", "  traitsTo: [app]\n", parts),
		"  outputs:\n    claim: \"${ components.data.name }\"\n", "  outputs: {}\n", 1)
	tr, _ := registered(t, doc)
	wants := []string{`"orders"`, webappType, `"app"`, "traitsTo"}
	_, err := objects(t, tr, webapp(map[string]any{"off": true}), nil)
	requireError(t, err, model.ErrInvalid, wants...)
	c := webapp(map[string]any{"off": true})[0]
	_, err = tr.ComponentEndpoints(&c)
	requireError(t, err, model.ErrInvalid, wants...)
}

// A model with no traitsTo takes the object-wide traits and no other.
func TestTraitsTo_AModelWithoutItRefusesOtherTraits(t *testing.T) {
	tr, _ := registered(t, untargetedDoc())
	_, err := objects(t, tr, webapp(nil, teamLabel("metadata"), envTrait("MODE", "blue")), nil)
	requireError(t, err, model.ErrTraitsUnsupported, `"orders"`, webappType, `"env"`, "written in the document")
}

// A reserved key is refused on a part that is no target too.
func TestTraitsTo_AReservedKeyOnEveryPartIsRefused(t *testing.T) {
	tr, _ := registered(t, targetedDoc())
	app := &oam.Application{
		APIVersion: oam.SupportedAPIVersion, Kind: "Application",
		Metadata: oam.Metadata{Name: "shop", Namespace: "demo"},
		Spec: oam.ApplicationSpec{Components: webapp(nil,
			oam.Trait{Type: "metadata", Properties: map[string]any{"labels": map[string]any{"platform.example/x": "y"}}})},
	}
	cluster, err := tr.Transform(app, oam.TransformContext{Namespace: "demo", ReservedMetadataKeys: []string{"platform.example/"}})
	if err == nil {
		_, err = oam.GenerateApplications(cluster)
	}
	var reserved *oam.ReservedMetadataKeyError
	if !errors.As(err, &reserved) {
		t.Fatalf("want a *ReservedMetadataKeyError, got %v", err)
	}
	// The refusal names the component the author wrote.
	if reserved.Component != "orders" {
		t.Errorf("Component = %q, want orders", reserved.Component)
	}
}

const innerTargeted = `
    - id: claim
      type: persistentvolumeclaim@v1
      properties: {size: 1Gi}
    - id: web
      type: webservice@v1
      properties: {image: nginx:1.27, port: 8080}
`

const outerParts = `
    - id: data
      type: persistentvolumeclaim@v1
      properties: {size: 1Gi}
    - id: app
      type: inner.acme.example@v1
      properties: {}
`

// modelTarget registers an inner model with the given traitsTo line and an outer model whose
// target is that inner model.
func modelTarget(t *testing.T, innerTraitsTo string) *oam.Transformer {
	t.Helper()
	tr, reg := registered(t, traitsToDoc("inner.acme.example", innerTraitsTo, strings.Replace(innerTargeted, "id: claim", "id: data", 1)))
	m, err := model.Load([]byte(traitsToDoc("webapp.acme.example", "  traitsTo: [app]\n", outerParts)))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if err := reg.Register(m); err != nil {
		t.Fatalf("Register: %v", err)
	}
	return tr
}

func TestTraitsTo_AModelTargetForwardsAgain(t *testing.T) {
	tr := modelTarget(t, "  traitsTo: [web]\n")
	objs := objectsOK(t, tr, webapp(nil, envTrait("MODE", "blue"), teamLabel(metadataIdentity)), nil)
	if got := envNames(t, objs, "orders-app-web"); !reflect.DeepEqual(got, []string{"MODE"}) {
		t.Errorf("env of the inner target = %v, want [MODE]", got)
	}
	requireEvery(t, objs, "labels", "team", "a")
}

func TestTraitsTo_AModelTargetWithoutItRefuses(t *testing.T) {
	tr := modelTarget(t, "")
	objs := objectsOK(t, tr, webapp(nil, teamLabel(metadataIdentity)), nil)
	requireEvery(t, objs, "labels", "team", "a")

	_, err := objects(t, tr, webapp(nil, envTrait("MODE", "blue")), nil)
	requireError(t, err, model.ErrTraitsUnsupported, "inner.acme.example@v1", `"env"`)
}

// A Trait Kind written as an identity is known on every path: the build and both queries.
func TestTraitsTo_ATraitTypeWrittenAsAnIdentity(t *testing.T) {
	for name, doc := range map[string]string{"with traitsTo": targetedDoc(), "without": untargetedDoc()} {
		t.Run(name, func(t *testing.T) {
			tr, _ := registered(t, doc)
			comps := webapp(nil, teamLabel(metadataIdentity))
			requireEvery(t, objectsOK(t, tr, comps, nil), "labels", "team", "a")

			c := webapp(nil, teamLabel(metadataIdentity))[0]
			if _, err := tr.ComponentOutputs(&c); err != nil {
				t.Errorf("ComponentOutputs: %v", err)
			}
			if _, err := tr.ComponentEndpoints(&c); err != nil {
				t.Errorf("ComponentEndpoints: %v", err)
			}
			if c.Traits[0].Type != metadataIdentity {
				t.Errorf("the query changed the trait type of the caller's component: %q", c.Traits[0].Type)
			}
		})
	}
}

// The queries give the answer they give without a trait.
func TestTraitsTo_QueriesAcceptAnOuterTrait(t *testing.T) {
	tr, _ := registered(t, targetedDoc())
	plain, with := webapp(nil)[0], webapp(nil, envTrait("MODE", "blue"))[0]
	wantOut, err := tr.ComponentOutputs(&plain)
	if err != nil {
		t.Fatalf("ComponentOutputs: %v", err)
	}
	gotOut, err := tr.ComponentOutputs(&with)
	if err != nil || !reflect.DeepEqual(gotOut, wantOut) {
		t.Errorf("ComponentOutputs = %+v, %v; want %+v", gotOut, err, wantOut)
	}
	wantEps, err := tr.ComponentEndpoints(&plain)
	if err != nil || len(wantEps) == 0 {
		t.Fatalf("ComponentEndpoints = %+v, %v; want at least one", wantEps, err)
	}
	gotEps, err := tr.ComponentEndpoints(&with)
	if err != nil || !reflect.DeepEqual(gotEps, wantEps) {
		t.Errorf("ComponentEndpoints = %+v, %v; want %+v", gotEps, err, wantEps)
	}
}

// What clashes on one component clashes here too: the outer trait and another of its type land on
// the target.
func TestTraitsTo_Clashes(t *testing.T) {
	tr, _ := registered(t, targetedDoc())
	scaler := oam.Trait{Type: "scaler", Properties: map[string]any{"minReplicas": 2, "maxReplicas": 3}}
	_, err := objects(t, tr, webapp(nil, scaler, scaler), nil)
	requireError(t, err, nil, "scaler")

	_, err = objects(t, tr, webapp(nil, envTrait("MODE", "blue"), envTrait("MODE", "green")), nil)
	requireError(t, err, nil, "MODE", "env")

	objs := objectsOK(t, tr, webapp(nil, envTrait("MODE", "blue"), envTrait("TIER", "web")), nil)
	if got := envNames(t, objs, "orders-app"); !reflect.DeepEqual(got, []string{"MODE", "TIER"}) {
		t.Errorf("env = %v, want [MODE TIER]", got)
	}
}

// A trait that does not fit the target's kind is refused by the trait, as on that kind.
func TestTraitsTo_ATraitThatDoesNotFitTheTarget(t *testing.T) {
	tr, _ := registered(t, traitsToDoc("webapp.acme.example", "  traitsTo: [run]\n", `
    - id: data
      type: persistentvolumeclaim@v1
      properties: {size: 1Gi}
    - id: run
      type: job@v1
      properties:
        template:
          spec:
            restartPolicy: OnFailure
            containers:
              - {name: app, image: "busybox:1.36"}
`))
	_, err := objects(t, tr, webapp(nil, oam.Trait{Type: "scaler", Properties: map[string]any{"minReplicas": 2, "maxReplicas": 3}}), nil)
	requireError(t, err, nil, "scaler")
}

// A trait made by a kind: Trait document is forwarded as any trait is and lowers on the target.
func TestTraitsTo_ATraitDocumentTraitLowersOnTheTarget(t *testing.T) {
	tr, reg := registered(t, targetedDoc())
	tt, err := model.LoadTrait([]byte(traitHeader + stampParts))
	if err != nil {
		t.Fatalf("LoadTrait: %v", err)
	}
	if err := reg.RegisterTrait(tt); err != nil {
		t.Fatalf("RegisterTrait: %v", err)
	}
	objs := objectsOK(t, tr, webapp(map[string]any{"side": true}, oam.Trait{Type: stampType}), nil)
	extra, ok := objs[[2]string{"ConfigMap", "orders-app-extra"}]
	if !ok {
		t.Fatalf("no ConfigMap orders-app-extra: %v", names(objs, "ConfigMap"))
	}
	if got := prop(t, extra, "data", "carrier"); got != "orders-app" {
		t.Errorf("self.name = %v, want orders-app", got)
	}
	if got := meta(objs[[2]string{"Deployment", "orders-app"}], "labels", "tier"); got != "web" {
		t.Errorf("label of the target = %v, want web", got)
	}
}

// An outer trait that needs a capability resolves it on the target, and a missing one is reported.
func TestTraitsTo_AnOuterTraitThatNeedsACapability(t *testing.T) {
	tr, _ := registered(t, targetedDoc())
	comps := func() []oam.Component {
		return webapp(nil, oam.Trait{Type: "expose", Properties: map[string]any{"scope": "internal", "hostnames": []any{"app.example"}}})
	}
	result, err := transformModelApp(t, tr, comps(), exposeCapabilities())
	if err != nil {
		t.Fatalf("Transform: %v", err)
	}
	if want := []string{"expose.internal"}; !reflect.DeepEqual(result.ConsumedCapabilities, want) {
		t.Errorf("consumed %v, want %v", result.ConsumedCapabilities, want)
	}
	_, err = transformModelApp(t, tr, comps(), nil)
	requireError(t, err, oam.ErrMissingCapability, "expose.internal")
}

// The consumer hook tells the traits the model wrote, not the forwarded ones.
func TestTraitsTo_TheHookSeesTheModelsTraitsOnly(t *testing.T) {
	parts := strings.Replace(traitsToParts, "properties: {image: nginx:1.27, port: 8080}",
		"properties: {image: nginx:1.27, port: 8080}\n      traits:\n        - type: force-replace.launcher.gokure.dev@v1", 1)
	tr, _ := registered(t, traitsToDoc("webapp.acme.example", targeted, parts))
	seen := map[string][]string{}
	_, err := objectsWith(t, tr, webapp(nil, teamLabel("metadata"), envTrait("MODE", "blue")), nil, func(e oam.ModelEmit) error {
		for _, trait := range e.Traits {
			seen[e.ComponentID] = append(seen[e.ComponentID], trait.Type)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("Transform: %v", err)
	}
	if want := map[string][]string{"app": {"force-replace.launcher.gokure.dev@v1"}}; !reflect.DeepEqual(seen, want) {
		t.Errorf("the hook saw %v, want %v", seen, want)
	}
}

func TestLoadTraitsTo(t *testing.T) {
	const loopParts = `
    - id: data
      type: persistentvolumeclaim@v1
      properties: {size: 1Gi}
    - id: many
      name: "w${ item }"
      type: worker@v1
      forEach: {as: item, in: "${ ['a'] }"}
      properties: {image: busybox:1.36}
`
	for name, tc := range map[string]struct {
		traitsTo, parts string
		wants           []string
	}{
		"empty":    {"  traitsTo: []\n", traitsToParts, []string{"spec.traitsTo"}},
		"unknown":  {"  traitsTo: [app, nope]\n", traitsToParts, []string{"spec.traitsTo[1]", `"nope"`}},
		"repeated": {"  traitsTo: [app, app]\n", traitsToParts, []string{"spec.traitsTo[1]", `"app"`}},
		"forEach":  {"  traitsTo: [many]\n", loopParts, []string{"spec.traitsTo[0]", "forEach"}},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := model.Load([]byte(traitsToDoc("webapp.acme.example", tc.traitsTo, tc.parts)))
			requireError(t, err, model.ErrInvalid, tc.wants...)
		})
	}
	t.Run("null reads as left out", func(t *testing.T) {
		m, err := model.Load([]byte(traitsToDoc("webapp.acme.example", "  traitsTo: null\n", traitsToParts)))
		if err != nil {
			t.Fatalf("Load: %v", err)
		}
		if m.Spec.TraitsTo != nil {
			t.Errorf("TraitsTo = %v, want nil", m.Spec.TraitsTo)
		}
	})
	t.Run("a trait document has no such field", func(t *testing.T) {
		_, err := model.LoadTrait([]byte(traitHeader + "  traitsTo: [extra]\n" + stampParts))
		requireError(t, err, nil, "traitsTo")
	})
}
