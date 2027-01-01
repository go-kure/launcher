package kurel

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
)

// requireList checks that err lists the refusals holding want, in that order, and
// whether it says that more may show up.
func requireList(t *testing.T, err error, more bool, want ...string) {
	t.Helper()
	got := refusalsOf(t, err)
	if len(got) != len(want) {
		t.Fatalf("%d refusals, want %d:\n%v", len(got), len(want), err)
	}
	for i, w := range want {
		if !strings.Contains(got[i].Error(), w) {
			t.Errorf("refusal %d = %q, want one holding %q", i, got[i], w)
		}
	}
	if saysMore(err) != more {
		t.Errorf("says that more may show up: %v, want %v\n%v", saysMore(err), more, err)
	}
}

// A second unknown type is placed in the application that is checked, which no
// longer holds the first one.
func TestBuild_TwoUnknownTypes(t *testing.T) {
	err := buildRefused(t, "  components:\n    - id: a\n      type: nosuch@v1\n"+
		buildWeb("b", withTraits(refusingTrait("other@v1"))), "")
	requireList(t, err, true, `"nosuch@v1"`, `"other@v1"`)
}

// An entry that reads a refused one is switched off, so that it claims no name
// that it would not have.
func TestBuild_AReaderClaimsNoName(t *testing.T) {
	const cm = "      type: configmap@v1\n      properties: {data: {k: v}}\n"
	err := buildRefused(t, "  components:\n"+
		"    - id: a\n      type: configmap@v1\n      properties: {objectName: 123, data: {k: v}}\n"+
		"    - id: b\n      name: \"${ components.a.name + '-reader' }\"\n"+cm+
		"    - id: c\n      name: shop-a-reader\n"+cm, "")
	requireList(t, err, true, "objectName")
}

// A trait that reads its own component is not judged where a property of the
// component was refused.
func TestBuild_ATraitThatReadsItsComponent(t *testing.T) {
	err := buildRefused(t, "  components:\n"+buildWeb("a", "        deploymentObjectName: 123\n"+
		"      traits:\n        - type: expose@v1\n          when: \"${ components.a.deployment.name == 'shop-a' }\"\n"+
		"          properties: {hostnames: [a.apps.example.internal], nosuch: 1}\n"), "")
	requireList(t, err, true, "deploymentObjectName")
}

// A key written in another case than the schema's is the same key.
func TestFollows_WhateverTheCaseOfTheKey(t *testing.T) {
	_, err := oam.ValidateInputValues(map[string]oam.PropertySchema{
		"o": {Type: oam.PropertyTypeObject, Properties: map[string]oam.PropertySchema{
			"name": {Type: oam.PropertyTypeString, Required: true},
		}},
	}, nil, map[string]any{"o": map[string]any{}})
	var pe *oam.PropertyError
	if !errors.As(err, &pe) || !follows(pe, []string{"o.Name"}) {
		t.Errorf("%v does not follow from taking out o.Name", err)
	}
}

// A key written with a long s, which validation reads as secretName, is listed
// once: what is then reported missing follows from it.
func TestBuild_ALongSKeyIsListedOnce(t *testing.T) {
	err := buildRefused(t, "  components:\n    - id: a\n      type: issuer@v1\n      properties:\n        ca: {\u017fecretName: 123}\n", "")
	requireList(t, err, true, "expected string")
}

// A refusal dropped as a follow-on takes the rest of its object with it, so the
// report says that more may show up: serverName is not checked here.
func TestBuild_ADroppedFollowOnSaysMore(t *testing.T) {
	err := buildRefused(t, "  components:\n    - id: db\n      type: postgresql@v1\n      properties:\n        storageSize: 1Gi\n"+
		"        recovery: {source: {objectStoreName: 123, serverName: 5}}\n", "")
	requireList(t, err, true, "objectStoreName")
}

// A whole object taken out to go on takes values with it that no check has
// read, so the report says that more may show up.
func TestBuild_ACutObjectSaysMore(t *testing.T) {
	err := buildRefused(t, "  components:\n    - id: db\n      type: postgresql@v1\n      properties:\n        storageSize: 1Gi\n"+
		"        recovery:\n          source: {objectStoreName: s, serverName: a}\n          target: {time: a, lsn: b, timeline: 5}\n", "")
	requireList(t, err, true, "mutually exclusive")

	err = buildRefused(t, "  inputs:\n    db:\n      type: object\n      enabledByDefault: false\n      properties:\n"+
		"        host: {type: string, required: true}\n        port: {type: integer}\n  components:\n"+buildWeb("api", ""),
		"db: {enabled: true, port: nope}\n")
	requireList(t, err, true, `"host" is required`)

	err = buildRefused(t, "  components:\n"+
		buildWeb("a", withTraits(refusingTrait("pvc@v1", "name: data", "size: [1]", "mountPath: /data"))), "")
	requireList(t, err, true, "expected string")
}

// A rule over top-level keys is not judged once one of its keys is taken out,
// and so the report says that more may show up.
func TestBuild_ACutKeyOfARuleSaysMore(t *testing.T) {
	err := buildRefused(t, "  inputs:\n    a: {type: string}\n    b: {type: integer}\n  exclusive:\n    - {keys: [a, b]}\n"+
		"  components:\n"+buildWeb("api", ""), "a: s\nb: x\n")
	requireList(t, err, true, "wants type integer")

	err = buildRefused(t, "  components:\n"+
		buildWeb("a", withTraits(refusingTrait("env-from@v1", "configMapRef: 5", "secretRef: {name: s}"))), "")
	requireList(t, err, true, "configMapRef")

	err = buildRefused(t, "  components:\n    - id: defs\n      type: crd@v1\n      properties: {inline: 5, url: s}\n", "")
	requireList(t, err, true, "inline")

	// A component model's rule: checked after the expansion, or, where the
	// model's own rendering fails on the value, while the package is expanded.
	model := func(outputs, value, reader string) string {
		return "  components:\n    - id: db\n      type: ruled.example.test@v1\n      properties: {a: s, b: x}\n" + reader +
			"---\napiVersion: launcher.gokure.dev/v1alpha1\nkind: Model\nmetadata:\n  name: ruled.example.test\n  version: v1\n" +
			"spec:\n  inputs:\n    a: {type: string}\n    b: {type: integer}\n  exclusive:\n    - {keys: [a, b]}\n" + outputs +
			"  components:\n    - id: cm\n      type: configmap@v1\n      properties: {data: {k: " + value + "}}\n"
	}
	requireList(t, buildRefused(t, model("  outputs: {}\n", "v", ""), ""), true, "properties.b")
	requireList(t, buildRefused(t, model("  outputs:\n    config: \"${ components.cm.name }\"\n", "\"${ inputs.b == null ? 'v' : string(inputs.b + 1) }\"", ""), ""),
		true, "properties.b")
}

// One plain value taken out leaves nothing unchecked: the report is the error
// alone.
func TestBuild_OnePlainValueHasNoLine(t *testing.T) {
	err := buildRefused(t, "  components:\n"+buildWeb("a", "        replicas: two\n"), "")
	requireList(t, err, false, "replicas")
}

// Two traits of one kind are not told apart, so the second one's value is not
// read again, and the report says that more may show up.
func TestBuild_TwoTraitsOfOneKindSayMore(t *testing.T) {
	claim := func(name string) string {
		return refusingTrait("pvc@v1", "name: "+name, "size: 1Gi", "accessModes: "+name)
	}
	err := buildRefused(t, "  components:\n"+buildWeb("a", withTraits(claim("one"), claim("two"))), "")
	requireList(t, err, true, "accessModes")
}

// A list written as one expression is taken out whole, so its later items are
// not read, and the report says that more may show up.
func TestBuild_AListWrittenAsOneExpressionSaysMore(t *testing.T) {
	err := buildRefused(t, "  components:\n"+buildWeb("a", "        command: \"${ [1, 2] }\"\n"), "")
	requireList(t, err, true, "command[0]")
}

// A written expose refused in the ingress trait built from it is named by both
// types, at the line of the expose, and another mistake is listed beside it.
func TestBuild_ARefusedWrittenTraitHasItsNameAndLine(t *testing.T) {
	profile, err := os.ReadFile("../../examples/cluster-profiles/nginx-certmanager-vault.yaml")
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := oam.ParseClusterProfile(profile)
	if err != nil {
		t.Fatal(err)
	}
	expose := refusingTrait("expose@v1", "class: public", "hostnames: [a.example.org]",
		"annotations: {cert-manager.io/issuer: mine}")
	doc := buildPkgHead + "  components:\n" + buildWeb("a", withTraits(expose)) +
		buildWeb("b", "        replicas: two\n")
	in := buildInput(t, doc)
	in.Profile = ProfileSource{Name: "nginx.yaml", Profile: parsed}
	_, err = Build(context.Background(), in)

	requireList(t, err, true, `trait "expose" (built as "ingress")`, "replicas")
	before, _, _ := strings.Cut(doc, "type: expose@v1")
	line := fmt.Sprintf("line %d: ", strings.Count(before, "\n")+1)
	if got := refusalsOf(t, err)[0].Error(); !strings.Contains(got, line) {
		t.Errorf("refusal = %q, want %q", got, line)
	}
}

// The traits one entry makes are refused alike and set aside together, so that
// a later mistake is still listed however many they are. Here there are more of
// them than a build has rounds.
func TestBuild_ManyAlikeRefusalsHideNoLaterOne(t *testing.T) {
	route := "        - type: httproute@v1\n          properties: {parentRefs: [{name: shared, namespace: infra}], rules: [{}]}\n"
	err := buildRefused(t, "  components:\n    - id: web\n      name: \"web-${ i }\"\n"+
		"      forEach: {in: \"${ lists.range(30) }\", as: i}\n      type: webservice@v1\n"+
		"      properties: {image: \"nginx:1.27\", port: 80}\n"+withTraits(route, route)+
		"    - id: extra\n      type: manifests@v1\n      properties:\n        inline: \"just text\"\n", "")
	requireList(t, err, true, `component "web"`, `component "web"`, "extra")
}

// A secret that the values complete still has the line of its trait.
func TestBuild_ARefusedSecretFilledByValuesHasItsLine(t *testing.T) {
	in := buildInput(t, secretPkgHead+secretPkgComponent("api", "", dbTrait))
	in.Profile = secretProfile(t, classlessProfile)
	in.Values.Files = files("secrets: {db: {remoteKey: a/b}}\n")
	_, err := Build(context.Background(), in)
	if err == nil || !strings.Contains(err.Error(), "line 12: ") {
		t.Errorf("err = %v, want the line of the secret trait", err)
	}
}

// A value refusal that is left out makes the report say that more may show up.
func TestBuild_ALeftOutValueSaysMore(t *testing.T) {
	err := buildRefused(t, "  inputs:\n    a: {type: string}\n    b: {type: string}\n"+
		"  exclusive:\n    - {keys: [a, b], required: true}\n  components:\n"+buildWeb("api", ""), "a: 5\n")
	requireList(t, err, true, "inputs.a: wants type string")
}

// A stop while the values are listed gives the stop, not a list.
func TestCheckValues_StoppedBetweenTheRounds(t *testing.T) {
	in := buildInput(t, buildPkgHead+valueInputs+buildWeb("api", ""))
	in.Values.Files = files("replicas: two\nmemory: 5\n")
	ctx := &countdown{Context: context.Background(), n: 1}
	if err := CheckValues(ctx, in.Package, in.Values, in.Profile); !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want the stop", err)
	}
}

// A refused tier annotation ends the run, and the report says so.
func TestBuild_ARefusedTierSaysMore(t *testing.T) {
	in := buildInput(t, buildPkgHead+"  components:\n"+buildWeb("a", "")+buildWeb("b", withTraits(host("b.other.net"))))
	in.Profile = prodProfile(t)
	components := slices.Clone(in.Package.Spec.Components)
	components[0].Annotations = map[string]string{kurelDomain + "/tier": "infra"}
	in.Package.Spec.Components = components
	_, err := Build(context.Background(), in)
	requireList(t, err, true, "/tier")
}
