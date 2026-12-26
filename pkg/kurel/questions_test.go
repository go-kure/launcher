package kurel

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
)

// askingPackage asks each of the four questions. web and worker ask one of them
// twice over, and the branch that asks for custom/unasked is not taken.
func askingPackage(first, second string) string {
	ask := map[string]string{
		"web": buildWeb("web", `        env:
          - {name: DOMAIN, value: "${ platform.domain('public') }"}
          - {name: NO_DOMAIN, value: "${ platform.domain('internal', 'here.test') }"}
          - {name: CLUSTER, value: "${ platform.fact('clusterName', 'laptop') }"}
          - {name: REGION, value: "${ platform.fact('region', 'here') }"}
          - {name: TEAM, value: "${ platform.fact('custom/team', 'none') }"}
          - {name: NEVER, value: "${ platform.hasAPI('apps') ? 'x' : platform.fact('custom/unasked', 'y') }"}
          - {name: DB, value: "${ string(platform.hasAPI('postgresql.cnpg.io')) }"}
`),
		"worker": buildWeb("worker", `        env:
          - {name: DB, value: "${ string(platform.hasAPI('postgresql.cnpg.io')) }"}
          - {name: CLASS, value: "${ string(platform.hasClass('storage.k8s.io/v1/StorageClass')) }"}
`),
	}
	return buildPkgHead + "  components:\n" + ask[first] + ask[second]
}

func askingProfile() ProfileSource {
	return ProfileSource{Name: "prod.yaml", Profile: &oam.ClusterProfile{Spec: oam.ClusterProfileSpec{
		APIs: []string{"apps", "postgresql.cnpg.io"},
		Classes: []oam.ClusterClass{{
			Name: "edge", Type: "gateway.networking.k8s.io/v1/Gateway", Namespace: "gateway-system", TLS: "gateway",
			Serves: []string{"public"}, Hostnames: []string{"*.example.com"},
		}},
		Facts: &oam.ClusterFacts{ClusterName: "prod-eu-1"},
	}}}
}

// The report lists each question the expressions asked once, by function and
// then by what it named, with the answer and, for a fact, who states it.
func TestBuild_ReportPlatformQuestions(t *testing.T) {
	want := []PlatformQuestion{
		{Function: "domain", Args: []string{"internal"}},
		{Function: "domain", Args: []string{"public"}, Answer: "example.com", Found: true},
		{Function: "fact", Args: []string{"clusterName"}, Answer: "prod-eu-1", Found: true, Source: "prod.yaml"},
		{Function: "fact", Args: []string{"custom/team"}},
		{Function: "fact", Args: []string{"region"}, Answer: "eu-west", Found: true, Source: "values.yaml"},
		{Function: "hasAPI", Args: []string{"apps"}, Answer: "true", Found: true},
		{Function: "hasAPI", Args: []string{"postgresql.cnpg.io"}, Answer: "true", Found: true},
		{Function: "hasClass", Args: []string{"storage.k8s.io/v1/StorageClass", ""}, Answer: "false", Found: true},
	}
	for _, order := range [][2]string{{"web", "worker"}, {"worker", "web"}} {
		in := buildInput(t, askingPackage(order[0], order[1]))
		in.Profile = askingProfile()
		in.Values = Values{Files: []ValuesFile{{Name: "values.yaml", Data: []byte("facts:\n  region: eu-west\n")}}}
		if got := mustBuild(t, in).Report.Questions; !reflect.DeepEqual(got, want) {
			t.Errorf("%v: questions =\n%#v\nwant\n%#v", order, got, want)
		}
	}
}

// A domain that fails can still leave a condition true. The question is listed
// without an answer, and what the failure itself looked up is no question of the
// package.
func TestBuild_QuestionsOfAnAbsorbedDomain(t *testing.T) {
	ambiguous := ProfileSource{Name: "both.yaml", Profile: &oam.ClusterProfile{Spec: oam.ClusterProfileSpec{
		Classes: []oam.ClusterClass{
			{Name: "edge", Type: "gateway.networking.k8s.io/v1/Gateway", Namespace: "gateway-system", TLS: "gateway", Serves: []string{"public"}},
			{Name: "nginx", Type: "networking.k8s.io/v1/IngressClass", Serves: []string{"public"}},
		},
	}}}
	doc := buildPkgHead + "  components:\n" + strings.Replace(buildWeb("web", ""), "type: webservice@v1",
		"type: webservice@v1\n      when: \"${ platform.domain('public') == 'x' || true }\"", 1)
	want := []PlatformQuestion{{Function: "domain", Args: []string{"public"}}}
	for name, profile := range map[string]ProfileSource{"no class serves it": {}, "two types serve it": ambiguous} {
		t.Run(name, func(t *testing.T) {
			in := buildInput(t, doc)
			in.Profile = profile
			if got := mustBuild(t, in).Report.Questions; !reflect.DeepEqual(got, want) {
				t.Errorf("questions = %#v, want %#v", got, want)
			}
		})
	}
}

// What a package asks is written in it, so no value of a secret or of any other
// component can be the argument of a question.
func TestBuild_QuestionArgumentIsNoComponentOutput(t *testing.T) {
	for _, call := range []string{
		"platform.hasAPI(components.cred.name)",
		"platform.hasClass(components.cred.name)",
		"platform.domain(components.cred.name)",
		"platform.fact(components.cred.name)",
	} {
		t.Run(call, func(t *testing.T) {
			doc := buildPkgHead + "  components:\n" +
				"    - id: cred\n      type: secret@v1\n      properties:\n        stringData: {password: hunter2}\n" +
				buildWeb("web", "        env:\n          - {name: X, value: \"${ string("+call+") }\"}\n")
			_, err := Build(context.Background(), buildInput(t, doc))
			if err == nil || !strings.Contains(err.Error(), "literal") {
				t.Errorf("err = %v, want the refusal of an argument that is no literal", err)
			}
		})
	}
}
