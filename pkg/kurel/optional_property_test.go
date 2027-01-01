package kurel

import (
	"context"
	"strings"
	"testing"
)

// recoveryPackage is a database whose recovery property is the expression given,
// or absent for "".
func recoveryPackage(expr string) string {
	doc := buildPkgHead + "  inputs:\n    restoreFrom: {type: string}\n  components:\n" +
		"    - id: db\n      type: postgresql@v1\n      properties:\n        version: \"17\"\n        storageSize: 10Gi\n"
	if expr != "" {
		doc += "        recovery: \"${ " + expr + " }\"\n"
	}
	return doc
}

// buildOptional builds doc with the --set values given and returns its YAML, or
// the text of the refusal.
func buildOptional(t *testing.T, doc string, set ...string) (string, string) {
	t.Helper()
	in := buildInput(t, doc)
	in.Values = Values{Set: set}
	in.Profile = ProfileSource{Name: "p.yaml", Profile: packageProfile(t, "apis: [postgresql.cnpg.io/v1/Cluster, barmancloud.cnpg.io/v1/ObjectStore]")}
	res, err := Build(context.Background(), in)
	if err != nil {
		return "", err.Error()
	}
	return string(res.YAML), ""
}

// sameBuild requires doc to build what other builds, or to be refused in the
// same words, and returns both.
func sameBuild(t *testing.T, doc, other string, set ...string) (string, string) {
	t.Helper()
	yaml, refusal := buildOptional(t, doc, set...)
	wantYAML, wantRefusal := buildOptional(t, other, set...)
	if yaml != wantYAML || refusal != wantRefusal {
		t.Fatalf("got %q %q\nwant %q %q", yaml, refusal, wantYAML, wantRefusal)
	}
	return yaml, refusal
}

// A property given by an optional value builds what the same package builds
// without the condition: none as with no property, a value as the value.
func TestOptionalPropertyOfABuiltPackage(t *testing.T) {
	const unset = "inputs.restoreFrom == null ? optional.none() : optional.of("
	mapping := func(source string) (string, string) {
		m := "{'source': {" + source + "}}"
		return recoveryPackage(unset + m + ")"), recoveryPackage(m)
	}
	const both = "'serverName': inputs.restoreFrom, 'objectStoreName': 'shop-store'"

	t.Run("left out", func(t *testing.T) {
		doc, _ := mapping(both)
		if yaml, refusal := sameBuild(t, doc, recoveryPackage("")); refusal != "" || strings.Contains(yaml, "recovery") {
			t.Fatalf("got %q %q", yaml, refusal)
		}
	})
	t.Run("given", func(t *testing.T) {
		doc, plain := mapping(both)
		if yaml, refusal := sameBuild(t, doc, plain, "restoreFrom=old"); !strings.Contains(yaml, "recovery") {
			t.Fatalf("got %q %q", yaml, refusal)
		}
	})
	for name, tc := range map[string]struct{ source, want string }{
		"a wrong shape":             {"'server': inputs.restoreFrom", "server"},
		"a required key is missing": {"'serverName': inputs.restoreFrom", "objectStoreName"},
	} {
		t.Run(name, func(t *testing.T) {
			doc, plain := mapping(tc.source)
			if _, refusal := sameBuild(t, doc, plain, "restoreFrom=old"); !strings.Contains(refusal, tc.want) {
				t.Fatalf("got %q", refusal)
			}
		})
	}
}

// None does not drop an item of a list: it is a null item, which is refused.
func TestOptionalNoneAsAListItem(t *testing.T) {
	doc := buildPkgHead + "  inputs:\n    level: {type: string}\n  components:\n" + buildWeb("web",
		"        env:\n          - \"${ inputs.level == null ? optional.none() : optional.of({'name': 'LEVEL', 'value': inputs.level}) }\"\n")
	if _, refusal := buildOptional(t, doc); !strings.Contains(refusal, "null is not a valid array element") {
		t.Fatalf("got %q", refusal)
	}
	if yaml, refusal := buildOptional(t, doc, "level=debug"); !strings.Contains(yaml, "LEVEL") {
		t.Fatalf("got %q %q", yaml, refusal)
	}
}

// A refusal of a secret's value reads as it does without the condition, and
// holds no value.
func TestOptionalSecretValueIsWithheld(t *testing.T) {
	doc := func(expr string) string {
		return buildPkgHead + "  inputs:\n    pin: {type: integer}\n  components:\n" +
			"    - id: login\n      type: secret@v1\n      properties:\n        stringData: \"${ " + expr + " }\"\n"
	}
	_, refusal := sameBuild(t,
		doc("inputs.pin == null ? optional.none() : optional.of({'pin': inputs.pin})"),
		doc("{'pin': inputs.pin}"), "pin=424242")
	if refusal == "" || strings.Contains(refusal, "424242") {
		t.Fatalf("got %q", refusal)
	}
}
