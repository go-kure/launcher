package oam_test

import (
	"flag"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
)

var updateVocabulary = flag.Bool("update-vocabulary", false, "write docs/oam/vocabulary.md from the vocabulary table")

const vocabularyPage = "../../docs/oam/vocabulary.md"

// apiKindForm is group/version/Kind. Every class of the vocabulary has a group.
var apiKindForm = regexp.MustCompile(`^[a-z0-9.-]+\.[a-z]+/v[a-z0-9]+/[A-Z][A-Za-z0-9]*$`)

// The forms of an alias name and a fact name leave no room for a space, so two names that look alike are one name.
var (
	aliasNameForm = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)
	factNameForm  = regexp.MustCompile(`^[a-z][A-Za-z0-9]*$`)
)

// secretStoreKind takes no alias, which the page says in a sentence of its own.
const secretStoreKind = "external-secrets.io/v1/ClusterSecretStore"

// sameText is a meaning without the differences a reader of the page cannot see.
func sameText(meaning string) string {
	return strings.ToLower(strings.Join(strings.Fields(meaning), " "))
}

// vocabularyProblems reports every way a table breaks the rules of the vocabulary.
func vocabularyProblems(aliases []oam.ClassAlias, facts []oam.WellKnownFact) []string {
	var problems []string
	problem := func(format string, args ...any) { problems = append(problems, fmt.Sprintf(format, args...)) }
	aliasMeaning := map[string]string{}
	named := map[string]bool{}
	for _, alias := range aliases {
		id := fmt.Sprintf("alias %q of %s", alias.Name, strings.Join(alias.APIKinds, ", "))
		if alias.Name == "" || len(alias.APIKinds) == 0 || alias.Meaning == "" {
			problem("%s: it needs a name, an API kind and a meaning", id)
		}
		if !aliasNameForm.MatchString(alias.Name) {
			problem("%s: the name is not one lower-case word", id)
		}
		switch alias.Fallback {
		case oam.FallbackDefault:
			if alias.Refusal != "" {
				problem("%s: a fallback to the default takes no refusal text", id)
			}
		case oam.FallbackError:
			if alias.Refusal == "" {
				problem("%s: a fallback to an error needs the refusal text", id)
			}
		default:
			problem("%s: its fallback chain has no end: fallback %q is neither %q nor %q",
				id, alias.Fallback, oam.FallbackDefault, oam.FallbackError)
		}
		meaning := sameText(alias.Meaning)
		if other, ok := aliasMeaning[meaning]; ok {
			problem("%s: it has the same meaning as %s", id, other)
		}
		aliasMeaning[meaning] = id
		for _, kind := range alias.APIKinds {
			if !apiKindForm.MatchString(kind) {
				problem("%s: API kind %q is not group/version/Kind", id, kind)
			}
			if kind == secretStoreKind {
				problem("%s: %s takes no alias", id, kind)
			}
			if key := kind + " " + alias.Name; named[key] {
				problem("%s: the name is listed twice for %s", id, kind)
			} else {
				named[key] = true
			}
		}
	}
	factNames := map[string]bool{}
	factMeaning := map[string]string{}
	for _, fact := range facts {
		if fact.Name == "" || fact.Meaning == "" || fact.Example == "" {
			problem("fact %q: it needs a name, a meaning and an example", fact.Name)
		}
		if factNames[fact.Name] {
			problem("fact %q: the name is listed twice", fact.Name)
		}
		factNames[fact.Name] = true
		if !factNameForm.MatchString(fact.Name) {
			problem("fact %q: the name is not one camel-case word", fact.Name)
		}
		meaning := sameText(fact.Meaning)
		if other, ok := factMeaning[meaning]; ok {
			problem("fact %q: it has the same meaning as fact %q", fact.Name, other)
		}
		factMeaning[meaning] = fact.Name
	}
	return problems
}

func TestVocabularyTable(t *testing.T) {
	aliases, facts := oam.ClassAliases(), oam.WellKnownFacts()
	if len(aliases) == 0 || len(facts) == 0 {
		t.Fatalf("the table is empty: %d aliases, %d facts", len(aliases), len(facts))
	}
	for _, problem := range vocabularyProblems(aliases, facts) {
		t.Error(problem)
	}
}

// Each case breaks one rule in an otherwise good table, so that a check that stopped looking fails here.
func TestVocabularyProblemsAreFound(t *testing.T) {
	const storage = "storage.k8s.io/v1/StorageClass"
	good := func() ([]oam.ClassAlias, []oam.WellKnownFact) {
		return []oam.ClassAlias{
			{Name: "one", APIKinds: []string{storage}, Meaning: "First", Fallback: oam.FallbackDefault},
			{Name: "two", APIKinds: []string{storage}, Meaning: "Second", Fallback: oam.FallbackError, Refusal: "no"},
		}, []oam.WellKnownFact{
			{Name: "a", Meaning: "Fact a", Example: "x"},
			{Name: "b", Meaning: "Fact b", Example: "y"},
		}
	}
	if aliases, facts := good(); len(vocabularyProblems(aliases, facts)) != 0 {
		t.Fatalf("the good table has problems: %v", vocabularyProblems(aliases, facts))
	}
	cases := map[string]struct {
		breakIt func([]oam.ClassAlias, []oam.WellKnownFact)
		want    string
	}{
		"no fallback":      {func(a []oam.ClassAlias, _ []oam.WellKnownFact) { a[0].Fallback = "" }, "has no end"},
		"unknown fallback": {func(a []oam.ClassAlias, _ []oam.WellKnownFact) { a[0].Fallback = "two" }, "has no end"},
		"one meaning":      {func(a []oam.ClassAlias, _ []oam.WellKnownFact) { a[1].Meaning = "first" }, "same meaning"},
		"one name twice":   {func(a []oam.ClassAlias, _ []oam.WellKnownFact) { a[1].Name = "one" }, "listed twice"},
		"spaced meaning":   {func(a []oam.ClassAlias, _ []oam.WellKnownFact) { a[1].Meaning = " first " }, "same meaning"},
		"spaced name":      {func(a []oam.ClassAlias, _ []oam.WellKnownFact) { a[1].Name = "one " }, "lower-case word"},
		"spaced fact name": {func(_ []oam.ClassAlias, f []oam.WellKnownFact) { f[1].Name = "a " }, "camel-case word"},
		"secret store": {func(a []oam.ClassAlias, _ []oam.WellKnownFact) {
			a[0].APIKinds = []string{"external-secrets.io/v1/ClusterSecretStore"}
		}, "takes no alias"},
		"no API kind":      {func(a []oam.ClassAlias, _ []oam.WellKnownFact) { a[0].APIKinds = nil }, "needs a name"},
		"bad API kind":     {func(a []oam.ClassAlias, _ []oam.WellKnownFact) { a[0].APIKinds = []string{"StorageClass"} }, "group/version/Kind"},
		"no refusal":       {func(a []oam.ClassAlias, _ []oam.WellKnownFact) { a[1].Refusal = "" }, "needs the refusal"},
		"stray refusal":    {func(a []oam.ClassAlias, _ []oam.WellKnownFact) { a[0].Refusal = "no" }, "takes no refusal"},
		"empty fact":       {func(_ []oam.ClassAlias, f []oam.WellKnownFact) { f[0].Meaning = "" }, "needs a name"},
		"fact twice":       {func(_ []oam.ClassAlias, f []oam.WellKnownFact) { f[1].Name = "a" }, "listed twice"},
		"one fact meaning": {func(_ []oam.ClassAlias, f []oam.WellKnownFact) { f[1].Meaning = "fact A" }, "same meaning"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			aliases, facts := good()
			c.breakIt(aliases, facts)
			problems := vocabularyProblems(aliases, facts)
			if !slices.ContainsFunc(problems, func(p string) bool { return strings.Contains(p, c.want) }) {
				t.Errorf("problems = %q, want one that says %q", problems, c.want)
			}
		})
	}
}

func renderVocabulary(aliases []oam.ClassAlias, facts []oam.WellKnownFact) string {
	var page strings.Builder
	// The site build drops a heading on line 1 and writes its own title, so the heading stays first.
	page.WriteString("# Vocabulary\n\n" +
		"<!-- Written by `mise run gen-vocabulary` from pkg/oam/vocabulary.go. Do not edit. -->\n\n" +
		"The names that mean the same on every cluster: the aliases an application can ask a class by, and the facts\n" +
		"a cluster states about itself. A Cluster Profile is refused when it uses another alias or fact name. A build\n" +
		"resolves the aliases; it does not read the facts yet (go-kure/launcher#2074).\n\n" +
		"## Class aliases\n\n" +
		"| API kind | Alias | Means | No class of the cluster serves it |\n" +
		"|---|---|---|---|\n")
	for _, alias := range aliases {
		unserved := "The default class, with a line in the build report"
		if alias.Fallback == oam.FallbackError {
			unserved = "Build error: " + alias.Refusal
		}
		fmt.Fprintf(&page, "| `%s` | `%s` | %s | %s |\n",
			strings.Join(alias.APIKinds, "`, `"), alias.Name, alias.Meaning, unserved)
	}
	page.WriteString("\n`" + secretStoreKind + "` has no aliases.\n\n" +
		"A cluster may name an IngressClass and a Gateway for one alias: `ingress` takes the IngressClass,\n" +
		"`httproute` the Gateway, and `expose` the one of the default route class's type, or of the type its\n" +
		"`classType` names. With no default route class, an `expose` without `classType` and\n" +
		"`platform.domain` stop the build.\n\n" +
		"## Well-known cluster facts\n\n" +
		"| Fact | Means | Example |\n" +
		"|---|---|---|\n")
	for _, fact := range facts {
		fmt.Fprintf(&page, "| `%s` | %s | `%s` |\n", fact.Name, fact.Meaning, fact.Example)
	}
	return page.String()
}

func TestVocabularyPageIsCurrent(t *testing.T) {
	want := renderVocabulary(oam.ClassAliases(), oam.WellKnownFacts())
	if *updateVocabulary {
		if err := os.WriteFile(vocabularyPage, []byte(want), 0o644); err != nil { //nolint:gosec // a committed document
			t.Fatal(err)
		}
		return
	}
	got, err := os.ReadFile(vocabularyPage)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != want {
		t.Error("docs/oam/vocabulary.md is stale: run `mise run gen-vocabulary` and commit the result.")
	}
}
