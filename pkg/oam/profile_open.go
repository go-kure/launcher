package oam

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/go-kure/launcher/pkg/errors"
)

// This file says what a Cluster Profile leaves open: what a build would miss in
// it (go-kure/launcher#2299). It refuses nothing.

// ProfileOpenPoint is one thing a platform file does not state, or states only
// in part.
type ProfileOpenPoint struct {
	// NotOffered is set where the file has no such thing at all, which is right
	// for a cluster that has none. Otherwise the file has the thing and leaves it
	// incomplete, which the owner of any cluster can settle.
	NotOffered bool `yaml:"notOffered,omitempty"`
	// Subject names what the entry is about, as "IngressClass nginx".
	Subject string `yaml:"subject"`
	// Line is the line of the class, or of spec, and 0 where NotOffered is set.
	Line int `yaml:"line,omitempty"`
	// Missing is what the file does not state.
	Missing string `yaml:"missing"`
	// Effect is what a build does without it.
	Effect string `yaml:"effect"`
	// Advice says how to settle it, on one line or several.
	Advice string `yaml:"advice,omitempty"`
	// Fixes are the places that can take it. Several are a choice, unless
	// AllFixes is set.
	Fixes []ProfileFix `yaml:"fixes,omitempty"`
	// AllFixes is set where the fixes belong together: each one is wanted.
	AllFixes bool `yaml:"allFixes,omitempty"`
}

// ProfileFix is one place of a platform file that can take what an entry misses.
type ProfileFix struct {
	// Path is the mapping to write into, as "spec" or "spec.classes[2]".
	Path string `yaml:"path"`
	// Line is the line of a suggestion, a "#" line of the file that states it,
	// and 0 where the file has none.
	Line int `yaml:"line,omitempty"`
	// YAML is what settles it there: the suggestion, or else an example.
	YAML string `yaml:"yaml"`
	// When says what has to be true of the cluster for this fix to be the one,
	// where the fixes of an entry exclude each other.
	When string `yaml:"-"`
	// Example is set where the "##" lines above the suggestion call its value an
	// example, as a draft of pkg/discover does: it is not the cluster's until the
	// owner has written their own.
	Example bool `yaml:"-"`
	// Exact is set where YAML is what the entry asks to be written, with nothing
	// of the cluster's to put in it.
	Exact bool `yaml:"-"`
}

const (
	networkPolicyAPIName = "networking.k8s.io/v1/NetworkPolicy"

	trafficFromEffect = "kurel writes no NetworkPolicy rule that lets the router in to a route through this " +
		"class, so allow it yourself where a NetworkPolicy closes the pods."
)

// OpenProfilePoints reads a platform file and returns what it leaves open: first
// the points any cluster can settle, those of the classes in the order of the
// file, then what the file does not offer. A file that ParseClusterProfile
// refuses gives its error.
func OpenProfilePoints(data []byte) ([]ProfileOpenPoint, error) {
	profile, err := ParseClusterProfile(data)
	if err != nil {
		return nil, err
	}
	f, err := newProfileText(data)
	if err != nil {
		return nil, err
	}
	// A "#" line that does not settle the entry naming it is set aside, and the
	// file is looked through again.
	for {
		points := findOpenPoints(profile.Spec, f)
		unsettling := f.unsettling(points)
		if len(unsettling) == 0 {
			f.markExamples(points)
			return points, nil
		}
		for _, line := range unsettling {
			f.aside[line] = true
		}
	}
}

// markExamples sets Example on the fixes whose "#" line stands below "##" lines
// that call its value an example, and on the facts below a "#facts:" line that
// does. The words of "serves" are a choice the owner makes, and no example of
// one.
func (t *profileText) markExamples(points []ProfileOpenPoint) {
	for _, p := range points {
		for i, fix := range p.Fixes {
			var written map[string]any
			// A list item is no mapping, and no "serves" either.
			_ = yaml.Unmarshal([]byte(fix.YAML), &written)
			_, words := written["serves"]
			p.Fixes[i].Example = fix.Line > 0 && !words &&
				(t.calledExample(fix.Line) || fix.Path == "spec.facts" && t.factsBlockExample())
		}
	}
}

// factsBlockExample says whether the facts are suggested in a "#facts:" block
// that the "##" lines above it call an example.
func (t *profileText) factsBlockExample() bool {
	if stated, _ := mappingEntry(t.spec, "facts"); stated != nil {
		return false
	}
	block, ok := t.specSuggestion("facts")
	return ok && t.calledExample(block.line)
}

// calledExample says whether the "##" lines directly above line hold "(example)".
func (t *profileText) calledExample(line int) bool {
	for i := line - 2; i >= 0; i-- {
		text := strings.TrimSpace(t.lines[i])
		if !strings.HasPrefix(text, "##") {
			break
		}
		if strings.Contains(text, "(example)") {
			return true
		}
	}
	return false
}

// findOpenPoints is OpenProfilePoints with every "#" line of text that is not
// set aside taken as it reads.
func findOpenPoints(spec ClusterProfileSpec, text *profileText) []ProfileOpenPoint {
	o := &openFinder{spec: spec, text: text, servesPoint: map[string]bool{}}
	o.classPoints()
	o.defaultPoints()
	slices.SortStableFunc(o.points, func(a, b ProfileOpenPoint) int { return cmp.Compare(a.Line, b.Line) })
	o.networkPolicyPoint()
	o.routesNotOffered()
	o.storageNotOffered()
	o.issuersNotOffered()
	o.storesNotOffered()
	o.metricsNotOffered()
	o.factsNotOffered()
	return o.points
}

// lineSet is the "#" lines an entry says to switch on together. whole is set
// where they are all the entry asks for, and aside names the ones to set aside
// where they settle nothing.
type lineSet struct {
	lines, aside []int
	whole        bool
}

// switchedTogether are the line sets of the switches of p.
func switchedTogether(p ProfileOpenPoint) []lineSet {
	switches, separate := p.Switches()
	var sets []lineSet
	for _, fixes := range switches {
		var lines []int
		for _, fix := range fixes {
			lines = append(lines, fix.Line)
		}
		set := lineSet{lines: lines, aside: lines, whole: !p.AllFixes || separate || len(lines) == len(p.Fixes)}
		// A refused fact takes only its own line with it, not the one that
		// opens the block.
		if separate {
			set.aside = lines[len(lines)-1:]
		}
		sets = append(sets, set)
	}
	return sets
}

// unsettling are the "#" lines that do not settle the entry of points naming
// them.
func (t *profileText) unsettling(points []ProfileOpenPoint) []int {
	var found []int
	for _, p := range points {
		for _, set := range switchedTogether(p) {
			if !t.settles(points, p, set) {
				found = append(found, set.aside...)
			}
		}
	}
	return found
}

// settles says whether the file with the lines of set switched on is one a build
// takes, and, where they are all p asks for, one that has p no longer and no
// open point it did not have before.
func (t *profileText) settles(before []ProfileOpenPoint, p ProfileOpenPoint, set lineSet) bool {
	lines := slices.Clone(t.lines)
	for _, line := range set.lines {
		lines[line-1] = strings.Replace(lines[line-1], "#", "", 1)
	}
	data := []byte(strings.Join(lines, "\n"))
	profile, err := ParseClusterProfile(data)
	if err != nil {
		return false
	}
	if !set.whole {
		return true
	}
	switched, err := newProfileText(data)
	if err != nil {
		return false
	}
	switched.aside = t.aside
	// Two classes can have one name, so their line tells them apart. Switching a
	// "#" on moves no line.
	same := func(a, b ProfileOpenPoint) bool {
		return a.Subject == b.Subject && a.Missing == b.Missing && a.Line == b.Line
	}
	return !slices.ContainsFunc(findOpenPoints(profile.Spec, switched), func(after ProfileOpenPoint) bool {
		had := func(b ProfileOpenPoint) bool { return same(after, b) }
		return same(after, p) || !after.NotOffered && !slices.ContainsFunc(before, had)
	})
}

type openFinder struct {
	spec ClusterProfileSpec
	text *profileText
	// servesPoint holds the class types of which no class serves a word.
	servesPoint map[string]bool
	points      []ProfileOpenPoint
}

// unenforced says whether the file states that no NetworkPolicy is enforced.
func (o *openFinder) unenforced() bool { return o.spec.NetworkPolicies != "" }

// wordTypes are the class types that applications ask for by the words "public"
// and "internal".
func wordTypes() []string { return []string{gatewayKind, ingressClassKind, clusterIssuerKind} }

// classPoints adds what each class states only in part.
func (o *openFinder) classPoints() {
	for _, kind := range wordTypes() {
		o.servesPoint[kind] = o.spec.HasClass(kind, "") &&
			!slices.ContainsFunc(o.spec.Classes, func(c ClusterClass) bool { return c.Type == kind && len(c.Serves) > 0 })
	}
	for i, c := range o.spec.Classes {
		if !slices.Contains(wordTypes(), c.Type) {
			continue
		}
		subject := kindNames([]string{c.Type}) + " " + c.Name
		path := fmt.Sprintf("spec.classes[%d]", i)
		line := o.text.classLine(i)
		point := func(missing, effect, advice string, fixes ...ProfileFix) {
			o.points = append(o.points, ProfileOpenPoint{
				Subject: subject, Line: line, Missing: missing, Effect: effect, Advice: advice,
				Fixes: fixes, AllFixes: len(fixes) > 1,
			})
		}
		// add is a point that one line settles: the class's "#" line for key
		// where it has one, else the example.
		add := func(missing, effect, how, key, example string) {
			fix := ProfileFix{Path: path, YAML: example}
			// A class nobody asks for need not be completed.
			var drop string
			if key == "serves" && !c.Default {
				drop = ", or remove the class if no package uses it"
			}
			advice := how + drop + ":\n  " + example
			if s, ok := o.text.classSuggestion(i, key, ""); ok {
				fix.Line, fix.YAML = s.line, s.yaml
				rest := rightOrWords(key) + drop
				words := stringList(s.value)
				if key == "serves" && c.Type == clusterIssuerKind && c.Default && !slices.Contains(words, "public") {
					rest += `, with "public" added if the issuer gives public certificates`
				}
				advice = fmt.Sprintf("Remove the \"#\" on line %d %s.", s.line, rest)
			}
			point(missing, effect, advice, fix)
		}

		if o.servesPoint[c.Type] {
			effect := `a route that asks for "public" or "internal" cannot use it.`
			if c.Type == clusterIssuerKind {
				effect = `a certificate that asks for "public" or "internal" cannot name it.`
				// The word "internal" falls back to the default issuer.
				if c.Default {
					effect = `a certificate that asks for "public" cannot name it.`
				}
			}
			add("serves no word", effect, "Set in the class the words that are true",
				"serves", "serves: [public, internal]")
		}
		if c.Type == clusterIssuerKind || !c.Default && len(c.Serves) == 0 && !o.selectable(i) {
			continue
		}
		if domains := wildcardDomains(c.Hostnames); c.Preferred == "" && len(domains) != 1 && o.givesDomain(c) {
			const (
				effect  = "a package that asks for the domain of this class, with no default of its own, does not build."
				none    = "no wildcard in hostnames"
				several = "several wildcards in hostnames and no preferred"
				example = "hostnames: ['*.apps.example.com']"
				how     = "Set in the class, with your own domain"
			)
			suggested, hasSuggestion := o.text.classSuggestion(i, "hostnames", "")
			offered := wildcardDomains(stringList(suggested.value))
			switch {
			case len(domains) > 1:
				add(several, effect, "Set in the class the one that packages get",
					"preferred", "preferred: '*."+domains[0]+"'")
			case len(c.Hostnames) > 0:
				// A second "hostnames" key would refuse the file.
				point(none, effect, "Add to its hostnames, with your own domain:\n  - '*.apps.example.com'",
					ProfileFix{Path: path + ".hostnames", YAML: "- '*.apps.example.com'"})
			case !hasSuggestion || len(offered) == 0:
				point(none, effect, how+":\n  "+example, ProfileFix{Path: path, YAML: example})
			case len(offered) == 1:
				add(none, effect, how, "hostnames", example)
			default:
				// The suggested names settle it only with a preferred one.
				hosts := ProfileFix{Path: path, Line: suggested.line, YAML: suggested.yaml}
				preferred := ProfileFix{Path: path, YAML: "preferred: '*." + offered[0] + "'"}
				advice := fmt.Sprintf("Remove the \"#\" on line %d if it is right, and add the one that packages get:\n  %s",
					suggested.line, preferred.YAML)
				if s, ok := o.text.classSuggestion(i, "preferred", ""); ok {
					preferred.Line, preferred.YAML = s.line, s.yaml
					lines := []int{suggested.line, s.line}
					slices.Sort(lines)
					advice = fmt.Sprintf("Remove the \"#\" on lines %s if they are right.", joined(lines, "and"))
				}
				point(none, effect, advice, hosts, preferred)
			}
		}
		if len(c.TrafficFrom) == 0 && !o.unenforced() {
			cilium := "ciliumEntity: ingress"
			if !o.spec.ServesAPI(ciliumNetworkPolicyKind) {
				cilium += ", and " + ciliumNetworkPolicyKind + " under apis"
			}
			add("no trafficFrom", trafficFromEffect,
				"Set in the class, with the namespace and labels of your router (for Cilium's own router: "+cilium+")",
				"trafficFrom", "trafficFrom: [{namespace: router-example, podSelector: {matchLabels: {app: router-example}}}]")
		}
	}
}

// selectable says whether a point of this file can make class i, which serves
// no word and is not the default, one that routes use: what it lacks is then
// told before it is chosen.
func (o *openFinder) selectable(i int) bool {
	if o.servesPoint[o.spec.Classes[i].Type] {
		return true
	}
	if _, ok := defaultClass(o.spec.Classes, RouteClassTypes()); !ok {
		return true
	}
	s, ok := o.text.classSuggestion(i, "serves", "")
	return ok && slices.ContainsFunc(stringList(s.value), func(word string) bool {
		return !o.served(RouteClassTypes(), word)
	})
}

// givesDomain says whether a build can take a host name from route class c. A
// word that both route types serve takes the class of the default's type, so the
// other class never gives one. A class that serves no word yet could be given
// either.
func (o *openFinder) givesDomain(c ClusterClass) bool {
	picked, ok := defaultClass(o.spec.Classes, RouteClassTypes())
	words := c.Serves
	if len(words) == 0 {
		words = []string{"public", "internal"}
	}
	return c.Default || !ok || picked.Type == c.Type ||
		slices.ContainsFunc(words, func(word string) bool { return !o.spec.HasClass(picked.Type, word) })
}

// stringList is the strings of a YAML list, and nil for anything else.
func stringList(value any) []string {
	items, _ := value.([]any)
	var list []string
	for _, item := range items {
		if s, ok := item.(string); ok {
			list = append(list, s)
		}
	}
	return list
}

// rightOrWords is what to do with a suggestion line besides removing its "#".
func rightOrWords(key string) string {
	if key == "serves" {
		return "and keep the words that are true"
	}
	return "if it is right"
}

// defaultPoints adds a point for each group of classes with no default: a build
// that names no class of the group then stops, or takes none. Storage is left
// out, since a claim with no class takes the cluster's own default.
func (o *openFinder) defaultPoints() {
	groups := []struct {
		kinds  []string
		effect string
	}{
		{RouteClassTypes(), "an expose, ingress or httproute trait that names no class does not build."},
		{[]string{clusterIssuerKind}, "a certificate trait that names no class does not build."},
		{[]string{clusterSecretStoreKind}, "a secret or external-secret trait that is given no store does not build."},
		{[]string{volumeSnapshotKind}, "a volsync trait that names no snapshot class does not build, unless one has the driver of its volume."},
	}
	for _, group := range groups {
		if _, ok := defaultClass(o.spec.Classes, group.kinds); ok {
			continue
		}
		var listed []int
		var present []string
		for i, c := range o.spec.Classes {
			if !slices.Contains(group.kinds, c.Type) {
				continue
			}
			listed = append(listed, i)
			if !slices.Contains(present, c.Type) {
				present = append(present, c.Type)
			}
		}
		if len(listed) == 0 {
			continue
		}
		point := ProfileOpenPoint{
			Subject: kindNames(present), Line: o.text.classLine(listed[0]),
			Missing: "no default class", Effect: group.effect,
		}
		var lines []int
		for _, i := range listed {
			fix := ProfileFix{Path: fmt.Sprintf("spec.classes[%d]", i), YAML: "default: true", Exact: true}
			if s, ok := o.text.classSuggestion(i, "default", ""); ok {
				fix.Line, fix.YAML = s.line, s.yaml
				lines = append(lines, s.line)
			}
			point.Fixes = append(point.Fixes, fix)
		}
		// Where only one class can take it, the point is that class's.
		if len(listed) == 1 {
			point.Subject += " " + o.spec.Classes[listed[0]].Name
		}
		switch {
		case len(lines) == 1:
			point.Advice = fmt.Sprintf("Remove the \"#\" on line %d if it is right.", lines[0])
		case len(lines) > 1:
			point.Advice = fmt.Sprintf("Remove the \"#\" on one of lines %s.", joined(lines, "and"))
		case len(listed) == 1:
			point.Advice = "Set in the class:\n  default: true"
		default:
			point.Advice = "Set in one of the classes:\n  default: true"
		}
		o.points = append(o.points, point)
	}
}

// networkPolicyPoint adds the point of a file that does not say whether the
// cluster enforces NetworkPolicies.
func (o *openFinder) networkPolicyPoint() {
	if o.unenforced() || o.spec.ServesAPI(networkPolicyAPIName) {
		return
	}
	enforced := ProfileFix{Path: "spec", YAML: "apis: [" + networkPolicyAPIName + "]"}
	how := "Set under spec, if the cluster enforces NetworkPolicies:\n  " + enforced.YAML
	if len(o.spec.APIs) > 0 {
		enforced = ProfileFix{Path: "spec.apis", YAML: "- " + networkPolicyAPIName}
		how = "Add to apis, if the cluster enforces NetworkPolicies:\n  " + enforced.YAML
	}
	if s, ok := o.text.apiSuggestion(); ok {
		enforced.Line, enforced.YAML = s.line, s.yaml
		how = fmt.Sprintf("Remove the \"#\" on line %d if the cluster enforces NetworkPolicies", s.line)
	}
	open := ProfileFix{Path: "spec", YAML: "networkPolicies: unenforced"}
	var otherwise string
	s, suggested := o.text.specSuggestion("networkPolicies")
	switch {
	case suggested:
		open.Line, open.YAML = s.line, s.yaml
		if enforced.Line > 0 {
			otherwise = fmt.Sprintf(", or on line %d if it does not.", s.line)
		} else {
			otherwise = fmt.Sprintf("\nand if it does not, remove the \"#\" on line %d.", s.line)
		}
	case enforced.Line > 0:
		otherwise = ", and if it does not, set under spec:\n  " + open.YAML
	case enforced.Path == "spec.apis":
		otherwise = "\nand if it does not, set under spec:\n  " + open.YAML
	default:
		otherwise = "\nand if it does not:\n  " + open.YAML
	}
	// Both say one thing of the cluster, and hold nothing of it to fill in.
	enforced.Exact, open.Exact = true, true
	enforced.When = "the cluster enforces NetworkPolicies"
	open.When = "the cluster does not enforce NetworkPolicies"
	o.points = append(o.points, ProfileOpenPoint{
		Subject: "NetworkPolicy", Line: o.text.specLine(),
		Missing: "the file does not say whether the cluster enforces it",
		Effect: "a build that writes a NetworkPolicy stops, for example for a route to a backend through a class " +
			"whose trafficFrom names a namespace.",
		Advice: how + otherwise,
		Fixes:  []ProfileFix{enforced, open},
	})
}

// notOffered adds an entry for something the file does not have. fixes hold the
// suggestion lines of it, where there are any; several are a choice, except for
// facts, which are all wanted.
func (o *openFinder) notOffered(subject, missing, effect string, fixes []ProfileFix) {
	var lines []int
	for _, fix := range fixes {
		if fix.Line > 0 {
			lines = append(lines, fix.Line)
		}
	}
	var advice string
	switch {
	case len(lines) == 0:
	case subject == "facts" && len(lines) > 1:
		advice = fmt.Sprintf("Remove the \"#\" on lines %s where they are right.", joined(lines, "and"))
	case len(lines) == 1:
		advice = fmt.Sprintf("Remove the \"#\" on line %d if it is right.", lines[0])
	default:
		advice = fmt.Sprintf("Remove the \"#\" on one of lines %s, and keep the words that are true.", joined(lines, "and"))
	}
	o.points = append(o.points, ProfileOpenPoint{
		NotOffered: true, Subject: subject, Missing: missing, Effect: effect, Advice: advice,
		Fixes: fixes, AllFixes: subject == "facts" && len(fixes) > 1,
	})
}

// wordFixes are the classes of kinds whose suggestion holds word.
func (o *openFinder) wordFixes(kinds []string, word string) []ProfileFix {
	var fixes []ProfileFix
	for i, c := range o.spec.Classes {
		if !slices.Contains(kinds, c.Type) {
			continue
		}
		if s, ok := o.text.classSuggestion(i, "serves", word); ok {
			fixes = append(fixes, ProfileFix{Path: fmt.Sprintf("spec.classes[%d]", i), Line: s.line, YAML: s.yaml})
		}
	}
	return fixes
}

// served says whether a class of one of kinds serves word, or will be asked to
// by a serves point.
func (o *openFinder) served(kinds []string, word string) bool {
	return slices.ContainsFunc(kinds, func(kind string) bool {
		return o.servesPoint[kind] || o.spec.HasClass(kind, word)
	})
}

func (o *openFinder) routesNotOffered() {
	for _, word := range []string{"public", "internal"} {
		if o.served(RouteClassTypes(), word) {
			continue
		}
		o.notOffered("route", fmt.Sprintf("no class serves %q", word),
			fmt.Sprintf("an expose, ingress or httproute trait that asks for %q does not build.", word),
			o.wordFixes(RouteClassTypes(), word))
	}
}

func (o *openFinder) storageNotOffered() {
	kinds := []string{storageClassKind}
	if o.spec.HasClass(storageClassKind, "shared") {
		return
	}
	o.notOffered("storage", `no class serves "shared"`,
		`a pvc trait or a postgresql component that asks for class "shared" does not build.`, o.wordFixes(kinds, "shared"))
}

func (o *openFinder) issuersNotOffered() {
	kinds := []string{clusterIssuerKind}
	switch {
	case !o.spec.HasClass(clusterIssuerKind, ""):
		effect := "a certificate that names no issuer of its own does not build."
		if o.spec.HasClass(ingressClassKind, "") {
			// An annotation of the author's may still name an issuer of the
			// cluster.
			effect = "the build itself asks for no certificate for an Ingress, and " + effect
		}
		o.notOffered("certificate", "no ClusterIssuer", effect, nil)
	case !o.served(kinds, "public"):
		o.notOffered("certificate", `no ClusterIssuer serves "public"`,
			`a certificate that asks for "public" does not build.`, o.wordFixes(kinds, "public"))
	}
}

func (o *openFinder) storesNotOffered() {
	if !o.spec.HasClass(clusterSecretStoreKind, "") {
		o.notOffered("secret store", "no ClusterSecretStore",
			"an external-secret trait does not build, and neither does a secret trait that the values give a store.", nil)
	}
}

func (o *openFinder) metricsNotOffered() {
	if o.spec.Metrics != nil || o.unenforced() {
		return
	}
	const effect = "a monitoring trait on pods that a NetworkPolicy closes does not build."
	var fixes []ProfileFix
	if s, ok := o.text.specSuggestion("metrics"); ok {
		fixes = []ProfileFix{{Path: "spec", Line: s.line, YAML: s.yaml}}
	}
	o.notOffered("metrics", "no metrics", effect, fixes)
}

// factsNotOffered adds one entry for the well-known facts the file does not
// state. environment is left out: not stating it says the cluster serves several
// stages.
func (o *openFinder) factsNotOffered() {
	var missing []string
	var fixes []ProfileFix
	for _, fact := range WellKnownFacts() {
		if fact.Name == "environment" {
			continue
		}
		if _, stated := o.spec.Facts.Fact(fact.Name); stated {
			continue
		}
		missing = append(missing, fact.Name)
		if s, ok := o.text.factSuggestion(fact.Name); ok {
			fixes = append(fixes, ProfileFix{Path: "spec.facts", Line: s.line, YAML: s.yaml})
		}
	}
	if len(missing) == 0 {
		return
	}
	// A suggested facts block is switched on with its first line. Beside a stated
	// block that line would write the key twice.
	stated, _ := mappingEntry(o.text.spec, "facts")
	if s, ok := o.text.specSuggestion("facts"); ok && stated == nil && len(fixes) > 0 {
		fixes = append([]ProfileFix{{Path: "spec", Line: s.line, YAML: s.yaml}}, fixes...)
	}
	o.notOffered("facts", "no fact "+strings.Join(missing, ", "),
		"a package that reads one does not build, unless it has a default of its own or the values give the fact.", fixes)
}

// joined writes numbers as "3", "3 or 5" or "3, 5 or 7", with word for the last
// join.
func joined(numbers []int, word string) string {
	text := make([]string, len(numbers))
	for i, n := range numbers {
		text[i] = strconv.Itoa(n)
	}
	if len(text) == 1 {
		return text[0]
	}
	return strings.Join(text[:len(text)-1], ", ") + " " + word + " " + text[len(text)-1]
}

// profileText is a platform file as text and as YAML nodes: the lines its
// entries name, and its suggestions. A suggestion is a line of one "#" directly
// before YAML, at the column of the keys it stands among, as `kurel profile
// discover` writes it. A "##" line and a "# " line are explanation and are not
// read.
type profileText struct {
	lines         []string
	specKey, spec *yaml.Node
	classes       []*yaml.Node
	// aside holds the "#" lines that settle nothing.
	aside map[int]bool
}

// suggestion is the YAML of one suggestion line.
type suggestion struct {
	line  int
	yaml  string
	key   string // "" for a list item
	value any
}

func newProfileText(data []byte) (*profileText, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, errors.Wrap(err, "parsing ClusterProfile")
	}
	t := &profileText{lines: strings.Split(string(data), "\n"), aside: map[int]bool{}}
	if len(doc.Content) > 0 {
		t.specKey, t.spec = mappingEntry(doc.Content[0], "spec")
	}
	if _, classes := mappingEntry(t.spec, "classes"); classes != nil {
		t.classes = classes.Content
	}
	return t, nil
}

// mappingEntry returns the key and value nodes of key in a mapping, following
// aliases and merge keys, and nil where it is absent.
func mappingEntry(mapping *yaml.Node, key string) (*yaml.Node, *yaml.Node) {
	return mergedEntry(mapping, key, map[*yaml.Node]bool{})
}

// mergedEntry is mappingEntry with the mappings already looked through: a file
// can merge a mapping into itself.
func mergedEntry(mapping *yaml.Node, key string, seen map[*yaml.Node]bool) (*yaml.Node, *yaml.Node) {
	mapping = unaliased(mapping)
	if mapping == nil || mapping.Kind != yaml.MappingNode || seen[mapping] {
		return nil, nil
	}
	seen[mapping] = true
	var merged []*yaml.Node
	for i := 0; i+1 < len(mapping.Content); i += 2 {
		name, value := mapping.Content[i], unaliased(mapping.Content[i+1])
		switch {
		case name.Value == key:
			return name, value
		case name.ShortTag() != "!!merge":
		case value.Kind == yaml.SequenceNode:
			merged = append(merged, value.Content...)
		default:
			merged = append(merged, value)
		}
	}
	// A key the mapping writes itself wins over a merged one, and an earlier
	// merged mapping over a later one.
	for _, from := range merged {
		if name, value := mergedEntry(from, key, seen); name != nil {
			return name, value
		}
	}
	return nil, nil
}

// unaliased is the node an alias stands for, and any other node itself.
func unaliased(node *yaml.Node) *yaml.Node {
	if node != nil && node.Kind == yaml.AliasNode {
		return node.Alias
	}
	return node
}

func (t *profileText) specLine() int {
	if t.specKey == nil {
		return 1
	}
	return t.specKey.Line
}

func (t *profileText) classLine(i int) int {
	if i >= len(t.classes) {
		return t.specLine()
	}
	return t.classes[i].Line
}

// among returns the suggestions that stand at column indent (from 0) below line
// after, up to the first line of YAML that stands further left.
func (t *profileText) among(after, indent int) []suggestion {
	var found []suggestion
	for i := after; i < len(t.lines); i++ {
		line := strings.TrimRight(t.lines[i], " \t\r")
		body := strings.TrimLeft(line, " ")
		if body == "" {
			continue
		}
		at := len(line) - len(body)
		if !strings.HasPrefix(body, "#") {
			if at < indent {
				break
			}
			continue
		}
		s, ok := readSuggestion(body, i+1)
		switch {
		case !ok || t.aside[i+1]:
		case at == indent:
			found = append(found, s)
		case at < indent:
			// It opens something of the block around this one.
			return found
		}
	}
	return found
}

// readSuggestion reads body as a suggestion line: "#" and then YAML that writes
// one key or one list item.
func readSuggestion(body string, line int) (suggestion, bool) {
	text, ok := strings.CutPrefix(body, "#")
	if !ok || text == "" || text[0] == '#' || text[0] == ' ' {
		return suggestion{}, false
	}
	var written any
	if yaml.Unmarshal([]byte(text), &written) != nil {
		return suggestion{}, false
	}
	switch v := written.(type) {
	case map[string]any:
		for key, value := range v {
			if len(v) == 1 {
				return suggestion{line: line, yaml: text, key: key, value: value}, true
			}
		}
	case []any:
		if len(v) == 1 {
			return suggestion{line: line, yaml: text, value: v[0]}, true
		}
	}
	return suggestion{}, false
}

// keyColumn is the column (from 0) of the keys of mapping, or fallback where it
// has none.
func keyColumn(mapping *yaml.Node, fallback int) int {
	if mapping != nil && mapping.Kind == yaml.MappingNode && len(mapping.Content) > 0 {
		return mapping.Content[0].Column - 1
	}
	return fallback
}

// classSuggestion is the suggestion of key in class i. With word, the suggested
// value has to hold it.
func (t *profileText) classSuggestion(i int, key, word string) (suggestion, bool) {
	if i >= len(t.classes) || t.classes[i].Style&yaml.FlowStyle != 0 {
		return suggestion{}, false
	}
	class := t.classes[i]
	for _, s := range t.among(class.Line, keyColumn(class, 0)) {
		// The next item of the list ends the class, and among stops there.
		if s.key != key {
			continue
		}
		if words, list := s.value.([]any); word != "" && (!list || !slices.Contains(words, any(word))) {
			continue
		}
		return s, true
	}
	return suggestion{}, false
}

// specSuggestion is the suggestion of key in spec.
func (t *profileText) specSuggestion(key string) (suggestion, bool) {
	if t.specKey == nil {
		return suggestion{}, false
	}
	for _, s := range t.among(t.specKey.Line, keyColumn(t.spec, t.specKey.Column+1)) {
		if s.key == key {
			return s, true
		}
	}
	return suggestion{}, false
}

// apiSuggestion is the suggestion that states NetworkPolicies are served: an
// item of apis, or the whole list.
func (t *profileText) apiSuggestion() (suggestion, bool) {
	key, apis := mappingEntry(t.spec, "apis")
	if key == nil {
		s, ok := t.specSuggestion("apis")
		list, _ := s.value.([]any)
		return s, ok && slices.Contains(list, any(networkPolicyAPIName))
	}
	if apis.Kind != yaml.SequenceNode || apis.Style&yaml.FlowStyle != 0 {
		return suggestion{}, false
	}
	for _, s := range t.among(key.Line, apis.Column-1) {
		if s.key == "" && s.value == networkPolicyAPIName {
			return s, true
		}
	}
	return suggestion{}, false
}

// factSuggestion is the suggestion of the fact name, in the stated facts or
// below a suggested "#facts:" line.
func (t *profileText) factSuggestion(name string) (suggestion, bool) {
	if key, facts := mappingEntry(t.spec, "facts"); key != nil {
		if facts.Style&yaml.FlowStyle != 0 {
			return suggestion{}, false
		}
		for _, s := range t.among(key.Line, keyColumn(facts, key.Column+1)) {
			if s.key == name {
				return s, true
			}
		}
		return suggestion{}, false
	}
	block, ok := t.specSuggestion("facts")
	if !ok {
		return suggestion{}, false
	}
	// Its keys are the "#" lines below it that stand further in.
	outer := strings.Index(t.lines[block.line-1], "#")
	inner := -1
	for i := block.line; i < len(t.lines); i++ {
		// YAML's spaces only, as among reads a line: a no-break space is part
		// of the value or the comment.
		body := strings.Trim(t.lines[i], " \t\r")
		if body == "" {
			continue
		}
		at := strings.Index(t.lines[i], "#")
		if !strings.HasPrefix(body, "#") || at <= outer && !strings.HasPrefix(body, "##") {
			break
		}
		s, ok := readSuggestion(body, i+1)
		if !ok || t.aside[i+1] {
			continue
		}
		// A line further in than the first belongs to a fact's own block.
		if inner < 0 {
			inner = at
		}
		if at == inner && s.key == name {
			return s, true
		}
	}
	return suggestion{}, false
}

// ProfileFieldLine is the line of a platform file that holds field, a path as
// "spec.classes[1].serves", or the nearest part of it the file writes. It is 0
// where the file does not parse or writes no part of it.
func ProfileFieldLine(data []byte, field string) int {
	var doc yaml.Node
	if yaml.Unmarshal(data, &doc) != nil || len(doc.Content) == 0 {
		return 0
	}
	node, line := doc.Content[0], 0
	for _, part := range strings.Split(field, ".") {
		name, index, indexed := strings.Cut(part, "[")
		key, value := mappingEntry(node, name)
		if key == nil {
			return line
		}
		node, line = value, key.Line
		if !indexed {
			continue
		}
		i, err := strconv.Atoi(strings.TrimSuffix(index, "]"))
		if err != nil || i < 0 || i >= len(node.Content) {
			return line
		}
		node = node.Content[i]
		line = node.Line
	}
	return line
}
