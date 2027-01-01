package kurel

import (
	"context"
	"errors"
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
