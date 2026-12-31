package discover_test

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/go-kure/launcher/pkg/discover"
	"github.com/go-kure/launcher/pkg/oam"
)

// The tests of go-kure/launcher#2298: a draft is finished by removing "#". They
// find the suggestions of a text themselves, so a new one needs no new case.

// draftLine is one line of a draft: indent is the column of its first character.
type draftLine struct {
	text   string
	indent int
}

func (l draftLine) explains() bool {
	rest := l.text[l.indent:]
	return rest == "##" || strings.HasPrefix(rest, "## ")
}

func (l draftLine) suggests() bool {
	rest := l.text[l.indent:]
	return len(rest) > 1 && rest[0] == '#' && rest[1] != '#' && rest[1] != ' '
}

func draftLines(text string) []draftLine {
	var out []draftLine
	for _, line := range strings.Split(strings.TrimSuffix(text, "\n"), "\n") {
		out = append(out, draftLine{line, len(line) - len(strings.TrimLeft(line, " "))})
	}
	return out
}

// unwrap joins adjacent explanation lines, as they are before they are wrapped.
func unwrap(text string) string {
	var out []string
	explaining := false
	for _, line := range strings.Split(text, "\n") {
		rest, ok := strings.CutPrefix(strings.TrimLeft(line, " "), "## ")
		if ok && explaining {
			out[len(out)-1] += " " + rest
		} else {
			out = append(out, line)
		}
		explaining = ok
	}
	return strings.Join(out, "\n")
}

// checkCommentForm holds every comment to one of the two forms, and every
// explanation to 100 characters where it has a space to break at.
func checkCommentForm(t *testing.T, text string) {
	t.Helper()
	for _, l := range draftLines(text) {
		rest := l.text[l.indent:]
		if l.explains() && utf8.RuneCountInString(l.text) > 100 && strings.Count(rest, " ") > 1 {
			t.Errorf("an explanation of %d characters: %q", utf8.RuneCountInString(l.text), l.text)
		}
		if strings.HasPrefix(rest, "#") {
			if !l.explains() && !l.suggests() {
				t.Errorf("a comment that is neither explanation nor suggestion: %q", l.text)
			}
			continue
		}
		if strings.Contains(rest, " #") && !strings.Contains(rest, `'`) && !strings.Contains(rest, `"`) {
			t.Errorf("a comment behind YAML: %q", l.text)
		}
	}
}

// A reason from a cluster with a long run of spaces leaves no explanation
// without text.
func TestSuggest_WrapKeepsText(t *testing.T) {
	_, _, text := draft(t, discover.Cluster{Unread: []discover.Unread{
		{Group: "apps", Resource: "deployments", Reason: "timeout" + strings.Repeat(" ", 200) + "retry"},
	}})
	for _, l := range draftLines(text) {
		if strings.TrimSpace(l.text) == "##" {
			t.Errorf("an explanation with no text in:\n%s", text)
		}
	}
}

// A host counts for the longest wildcard of a Gateway that holds it, at any
// depth below it.
func TestSuggest_PreferredCountsDeepHosts(t *testing.T) {
	_, _, text := draft(t, discover.Cluster{Objects: objects(t, strings.Join([]string{
		"apiVersion: gateway.networking.k8s.io/v1\nkind: Gateway\nmetadata: {name: deep, namespace: infra}\n" +
			"spec: {gatewayClassName: x, listeners: [{name: a, port: 443, protocol: HTTPS, hostname: '*.a.example.org'}, " +
			"{name: z, port: 443, protocol: HTTPS, hostname: '*.z.example.org'}]}",
		"apiVersion: gateway.networking.k8s.io/v1\nkind: Gateway\nmetadata: {name: nested, namespace: infra}\n" +
			"spec: {gatewayClassName: x, listeners: [{name: a, port: 443, protocol: HTTPS, hostname: '*.example.org'}, " +
			"{name: z, port: 443, protocol: HTTPS, hostname: '*.z.example.org'}]}",
		"apiVersion: networking.k8s.io/v1\nkind: Ingress\nmetadata: {name: a, namespace: shop}\n" +
			"spec: {rules: [{host: x.deep.z.example.org}]}",
	}, "\n---\n"))})
	holds(t, "deep", block(t, text, "deep"), "#preferred: '*.z.example.org'")
	holds(t, "nested", block(t, text, "nested"), "#preferred: '*.z.example.org'")
}

// switchOn removes the "#" of the lines at the given indexes.
func switchOn(lines []draftLine, on map[int]bool) string {
	var out strings.Builder
	for i, l := range lines {
		text := l.text
		if on[i] {
			text = text[:l.indent] + text[l.indent+1:]
		}
		out.WriteString(text + "\n")
	}
	return out.String()
}

// suggestion is a run of adjacent "#" lines, with the "#" lines it stands under.
type suggestion []int

func suggestions(t *testing.T, lines []draftLine) []suggestion {
	t.Helper()
	var out []suggestion
	for i := 0; i < len(lines); i++ {
		if !lines[i].suggests() {
			continue
		}
		start := i
		for i+1 < len(lines) && lines[i+1].suggests() {
			i++
		}
		if start == 0 || !lines[start-1].explains() {
			t.Errorf("a suggestion with no explanation above it: %q", lines[start].text)
		}
		// A line that only holds the lines below it, as "#facts:" does, is not
		// one to switch on by itself.
		next := i + 1
		for next < len(lines) && lines[next].explains() {
			next++
		}
		if start == i && strings.HasSuffix(lines[i].text, ":") && next < len(lines) &&
			lines[next].suggests() && lines[next].indent > lines[i].indent {
			continue
		}
		var s suggestion
		for k := start; k <= i; k++ {
			s = append(s, k)
		}
		indent := lines[start].indent
		for k := start - 1; k >= 0; k-- {
			l := lines[k]
			if l.explains() || l.indent >= indent {
				continue
			}
			if !l.suggests() {
				break
			}
			s, indent = append(s, k), l.indent
		}
		out = append(out, s)
	}
	return out
}

// excludes names what only one switched-on line can hold, or nothing.
func excludes(lines []draftLine, i int) []string {
	rest := lines[i].text[lines[i].indent+1:]
	switch {
	case rest == "networkPolicies: unenforced" || strings.Contains(rest, "networking.k8s.io/v1/NetworkPolicy"):
		return []string{"NetworkPolicy"}
	case !strings.HasPrefix(rest, "default:") && !strings.HasPrefix(rest, "serves:"):
		return nil
	}
	kind := ""
	for k := i - 1; k >= 0 && kind == ""; k-- {
		if after, ok := strings.CutPrefix(strings.TrimSpace(lines[k].text), "type: "); ok {
			kind = after
		}
	}
	if words, ok := strings.CutPrefix(rest, "serves: "); ok {
		var out []string
		for _, word := range strings.Split(strings.Trim(words, "[]"), ", ") {
			out = append(out, "serves "+kind+" "+word)
		}
		return out
	}
	// An IngressClass and a Gateway share their one default.
	if strings.HasSuffix(kind, "/Gateway") || strings.HasSuffix(kind, "/IngressClass") {
		kind = "route"
	}
	return []string{"default " + kind}
}

// checkSwitchOn holds a draft to what it promises: it is a platform file as
// written, with each one suggestion switched on, and with all of them on that do
// not exclude each other.
func checkSwitchOn(t *testing.T, text string) {
	t.Helper()
	checkCommentForm(t, text)
	plain, err := oam.ParseClusterProfile([]byte(text))
	if err != nil {
		t.Fatalf("the draft is no platform file: %v\n%s", err, text)
	}
	lines := draftLines(text)
	all := suggestions(t, lines)
	parse := func(on map[int]bool, what string) {
		t.Helper()
		got, err := oam.ParseClusterProfile([]byte(switchOn(lines, on)))
		if err != nil {
			t.Errorf("with %s switched on: %v\n%s", what, err, switchOn(lines, on))
			return
		}
		if reflect.DeepEqual(got, plain) {
			t.Errorf("switching on %s changes nothing:\n%s", what, text)
		}
	}
	for _, s := range all {
		on := map[int]bool{}
		for _, i := range s {
			on[i] = true
		}
		parse(on, strings.TrimSpace(lines[s[0]].text))
	}
	if len(all) == 0 {
		return
	}
	// Both NetworkPolicy lines are tried: the first of them, and the last.
	for _, last := range []bool{false, true} {
		taken := map[string]bool{}
		on := map[int]bool{}
		order := slices.Clone(all)
		if last {
			slices.Reverse(order)
		}
		for _, s := range order {
			groups := excludes(lines, s[0])
			if slices.ContainsFunc(groups, func(g string) bool { return taken[g] }) {
				continue
			}
			for _, g := range groups {
				taken[g] = true
			}
			for _, i := range s {
				on[i] = true
			}
		}
		parse(on, "everything")
	}
}

func TestGoldens_SwitchOn(t *testing.T) {
	files, err := filepath.Glob(filepath.Join("testdata", "*.yaml"))
	if err != nil || len(files) == 0 {
		t.Fatalf("goldens: %v %v", files, err)
	}
	for _, file := range files {
		text, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		t.Run(filepath.Base(file), func(t *testing.T) { checkSwitchOn(t, string(text)) })
	}
}

// block returns the lines of the class with the name, its "- name:" line first.
func block(t *testing.T, text, name string) string {
	t.Helper()
	lines := draftLines(text)
	for i, l := range lines {
		if strings.TrimSpace(l.text) != "- name: "+name {
			continue
		}
		out := []string{strings.TrimSpace(l.text)}
		for _, next := range lines[i+1:] {
			if next.indent <= l.indent && !next.explains() && !next.suggests() {
				break
			}
			out = append(out, strings.TrimSpace(next.text))
		}
		return strings.Join(out, "\n")
	}
	t.Fatalf("no class %s:\n%s", name, text)
	return ""
}

func holds(t *testing.T, where, text string, parts ...string) {
	t.Helper()
	for _, p := range parts {
		if !strings.Contains(unwrap(text), p) {
			t.Errorf("%s lacks %q:\n%s", where, p, text)
		}
	}
}

func lacks(t *testing.T, where, text string, parts ...string) {
	t.Helper()
	for _, p := range parts {
		if strings.Contains(unwrap(text), p) {
			t.Errorf("%s holds %q:\n%s", where, p, text)
		}
	}
}

// A Gateway with several wildcards gives no domain without preferred: the one
// most Ingress hosts lie under is suggested, else the first.
func TestSuggest_GatewayPreferred(t *testing.T) {
	gateway := func(name string, hosts ...string) string {
		var listeners []string
		for i, h := range hosts {
			listeners = append(listeners, fmt.Sprintf("{name: l%d, port: 443, protocol: HTTPS, hostname: %q}", i, h))
		}
		return "apiVersion: gateway.networking.k8s.io/v1\nkind: Gateway\nmetadata: {name: " + name + ", namespace: infra}\n" +
			"spec: {gatewayClassName: x, listeners: [" + strings.Join(listeners, ", ") + "]}"
	}
	const ingress = "apiVersion: networking.k8s.io/v1\nkind: Ingress\nmetadata: {name: a, namespace: shop}\n" +
		"spec: {rules: [{host: x.b.example.org}]}"
	_, _, text := draft(t, discover.Cluster{Objects: objects(t, strings.Join([]string{
		gateway("used", "*.a.example.org", "*.b.example.org"),
		gateway("unused", "*.d.example.org", "*.c.example.org", "app.example.org"),
		gateway("one", "*.a.example.org", "app.example.org"),
		ingress,
	}, "\n---\n"))})

	holds(t, "used", block(t, text, "used"), "#preferred: '*.b.example.org'", "A package makes its default host from")
	holds(t, "unused", block(t, text, "unused"), "#preferred: '*.c.example.org'")
	lacks(t, "one", block(t, text, "one"), "preferred")
}

// Where the metrics collector runs is what no object tells.
func TestSuggest_Metrics(t *testing.T) {
	_, profile, text := draft(t, discover.Cluster{})
	if profile.Spec.Metrics != nil {
		t.Errorf("metrics is stated: %#v", profile.Spec.Metrics)
	}
	holds(t, "the draft", text, "a build of a component with monitoring and a NetworkPolicy stops.\n  #metrics: {trafficFrom: [{namespace: monitoring}]}\n")
}

// An explanation is said once, and repeats neither the value below it nor the
// name of the class it stands in.
func TestSuggest_ShortNotes(t *testing.T) {
	d, _, text := draft(t, discover.Cluster{Objects: objects(t, strings.Join([]string{
		"apiVersion: storage.k8s.io/v1\nkind: StorageClass\nmetadata: {name: a}",
		"apiVersion: storage.k8s.io/v1\nkind: StorageClass\nmetadata: {name: b}",
		"apiVersion: gateway.networking.k8s.io/v1\nkind: Gateway\nmetadata: {name: edge, namespace: infra}\n" +
			"spec: {gatewayClassName: x, listeners: [{name: a, port: 443, protocol: HTTPS, hostname: app.example.org}]}",
		"apiVersion: networking.k8s.io/v1\nkind: IngressClass\nmetadata: {name: web}\nspec: {controller: k8s.io/ingress-nginx}",
		"apiVersion: networking.k8s.io/v1\nkind: Ingress\nmetadata: {name: a, namespace: shop}\n" +
			"spec: {ingressClassName: web, rules: [{host: a.apps.example.org}]}",
	}, "\n---\n"))})

	for _, once := range []string{`"serves" holds the words packages ask for`, "an IngressClass and a Gateway counting as one"} {
		if n := strings.Count(unwrap(text), once); n != 1 {
			t.Errorf("%q %d times:\n%s", once, n, text)
		}
		if strings.Index(unwrap(text), once) > strings.Index(unwrap(text), "\n  classes:\n") {
			t.Errorf("%q does not stand above classes:\n%s", once, text)
		}
	}
	holds(t, "a", block(t, text, "a"),
		"## Keep the words that are true; one class of a type for each word.\n#serves:",
		"## No default of this type is stated: switch one on.\n#default: true")
	lacks(t, "edge", block(t, text, "edge"), "[infra/edge]", "namespace, infra")
	lacks(t, "web", block(t, text, "web"), "[web]", "suggest *.", "suggest '*.")
	for _, n := range d.Notes {
		for _, value := range []string{"*.apps.example.org", "namespace, infra"} {
			if strings.Contains(n.Text, value) {
				t.Errorf("a note repeats %q: %q", value, n.Text)
			}
		}
	}
	lacks(t, "the draft", text, "spec.policy", "spec.apis", "spec.networkPolicies")
	holds(t, "the draft", text,
		"## Host access is off; this line allows the host network. The other switches: allowPrivileged, allowHostPID, allowHostIPC, allowHostPathVolumes.\n  #policy:",
		"## Switch on where the cluster does not enforce NetworkPolicies. Where it does, switch on the line at the end of apis instead. One of the two.\n  #networkPolicies:",
		"## Switch on where the cluster enforces NetworkPolicies.\n  #apis:")
}

func TestSuggest_IssuerServes(t *testing.T) {
	issuer := func(name, spec string) string {
		return "apiVersion: cert-manager.io/v1\nkind: ClusterIssuer\nmetadata: {name: " + name + "}\nspec: " + spec
	}
	_, _, text := draft(t, discover.Cluster{Objects: objects(t, strings.Join([]string{
		issuer("prod", `{acme: {server: "https://acme-v02.api.letsencrypt.org/directory"}}`),
		issuer("staging", `{acme: {server: "https://acme-staging-v02.api.letsencrypt.org/directory"}}`),
		issuer("self", `{selfSigned: {}}`),
		issuer("own-ca", `{ca: {secretName: root}}`),
		issuer("mirror", `{acme: {server: "https://acme-v02.api.letsencrypt.org/directory/"}}`),
		issuer("vault", `{vault: {path: pki/sign/x, server: "https://vault.example.com"}}`),
	}, "\n---\n"))})

	holds(t, "prod", block(t, text, "prod"), "#serves: [public]")
	holds(t, "self", block(t, text, "self"), "#serves: [internal]")
	holds(t, "own-ca", block(t, text, "own-ca"), "#serves: [internal]")
	lacks(t, "staging", block(t, text, "staging"), "#serves")
	holds(t, "the draft", text, "Let's Encrypt's staging directory: browsers do not trust it, so no \"serves\" word is suggested.\n    - name: staging\n")
	for _, name := range []string{"mirror", "vault"} {
		holds(t, name, block(t, text, name), "#serves: [internal]", "(example)", "public", "internal")
	}
	lacks(t, "the draft", text, "root", "pki/sign")
}

func TestSuggest_IngressHostnames(t *testing.T) {
	class := func(name, annotations, controller string) string {
		return "apiVersion: networking.k8s.io/v1\nkind: IngressClass\nmetadata: {name: " + name + ", annotations: {" + annotations + "}}\nspec: {controller: " + controller + "}"
	}
	ingress := func(name, extra, spec string) string {
		return "apiVersion: networking.k8s.io/v1\nkind: Ingress\nmetadata: {name: " + name + ", namespace: shop" + extra + "}\nspec: " + spec
	}
	d, profile, text := draft(t, discover.Cluster{Objects: objects(t, strings.Join([]string{
		class("main", `ingressclass.kubernetes.io/is-default-class: "true"`, "k8s.io/ingress-nginx"),
		class("second", "", "k8s.io/ingress-nginx-second"),
		class("unused", "", "example.com/other"),
		ingress("a", "", `{ingressClassName: main, rules: [{host: a.apps.example.com}, {host: B.apps.example.com}]}`),
		ingress("b", "", `{rules: [{host: "*.int.example.com"}, {host: c.apps.example.com}]}`),
		ingress("c", ", annotations: {kubernetes.io/ingress.class: second}", `{rules: [{host: x.second.example.com}, {host: example.com}, {}]}`),
		ingress("d", "", `{ingressClassName: gone, rules: [{host: a.gone.example.com}]}`),
	}, "\n---\n"))})

	for _, c := range profile.Spec.Classes {
		if c.Hostnames != nil || c.TrafficFrom != nil {
			t.Errorf("class %s states what is only suggested: %#v", c.Name, c)
		}
	}
	// Switched on, the list also limits the hosts a build takes.
	for _, name := range []string{"main", "second", "unused"} {
		holds(t, name, block(t, text, name), "Switched on, a build refuses a host that lies under none of them.")
	}
	holds(t, "main", block(t, text, "main"),
		"#hostnames: ['*.apps.example.com', '*.int.example.com']\n#preferred: '*.apps.example.com'",
		"#trafficFrom: [{namespace: ingress-nginx}]", "\ncontroller: ingress-nginx")
	second := block(t, text, "second")
	holds(t, "second", second, "#hostnames: ['*.second.example.com']\n", "#controller: ingress-nginx", "#trafficFrom: [{namespace: ingress-nginx}]")
	lacks(t, "second", second, "#preferred", "*.com")
	unused := block(t, text, "unused")
	holds(t, "unused", unused, "No Ingress with a host name uses this class (example). A package makes its default host from hostnames",
		"#hostnames: ['*.apps.example.com']", "#trafficFrom: [{namespace: ingress-nginx}]")
	lacks(t, "unused", unused, "controller:")
	lacks(t, "the draft", text, "gone.example.com")
	if !noteHas(d.Notes, discover.NoteGuess, "hostnames", "main") {
		t.Errorf("no note about the host names of main: %#v", d.Notes)
	}
	if noteHas(d.Notes, discover.NoteGuess, "hostnames", "unused") {
		t.Errorf("an example is no guess of the cluster: %#v", d.Notes)
	}

	// Ingresses that could not be read say so.
	_, _, text = draft(t, discover.Cluster{
		Objects: objects(t, class("main", "", "k8s.io/ingress-nginx")),
		Unread:  []discover.Unread{{Group: "networking.k8s.io", Resource: "ingresses", Reason: "you may not list it"}},
	})
	holds(t, "main", block(t, text, "main"), "The Ingresses could not be read (example)", "#hostnames: ['*.apps.example.com']")
}

func TestSuggest_Default(t *testing.T) {
	const snapshot = "apiVersion: snapshot.storage.k8s.io/v1\nkind: VolumeSnapshotClass\nmetadata: {name: %}"
	named := func(name string) string { return strings.Replace(snapshot, "%", name, 1) }
	_, _, text := draft(t, discover.Cluster{Objects: objects(t, strings.Join([]string{
		named("csi-a"), named("csi-b"),
		"apiVersion: storage.k8s.io/v1\nkind: StorageClass\nmetadata: {name: only}",
		"apiVersion: networking.k8s.io/v1\nkind: IngressClass\nmetadata: {name: web, annotations: {ingressclass.kubernetes.io/is-default-class: \"true\"}}",
		"apiVersion: gateway.networking.k8s.io/v1\nkind: Gateway\nmetadata: {name: gw, namespace: infra}\nspec: {listeners: [{protocol: HTTP}]}",
	}, "\n---\n"))})
	for _, name := range []string{"csi-a", "csi-b", "only"} {
		holds(t, name, block(t, text, name), "#default: true", "switch one on")
	}
	holds(t, "the draft", text, "one per type")
	// The IngressClass holds the one default of the two route types.
	lacks(t, "gw", block(t, text, "gw"), "#default")
}

// The preferred wildcard is the one most hosts lie under, not most rules, and
// hosts that give none are not reported as absent.
func TestSuggest_PreferredCountsHosts(t *testing.T) {
	ingress := func(name, class string, hosts ...string) string {
		return "apiVersion: networking.k8s.io/v1\nkind: Ingress\nmetadata: {name: " + name + ", namespace: shop}\n" +
			"spec: {ingressClassName: " + class + ", rules: [{host: " + strings.Join(hosts, "}, {host: ") + "}]}"
	}
	class := func(name string) string {
		return "apiVersion: networking.k8s.io/v1\nkind: IngressClass\nmetadata: {name: " + name + "}\nspec: {controller: k8s.io/ingress-nginx}"
	}
	_, _, text := draft(t, discover.Cluster{Objects: objects(t, strings.Join([]string{
		class("web"), class("apex"),
		ingress("a", "web", "shop.a.example.org", "shop.a.example.org", "Shop.a.example.org"),
		ingress("b", "web", "one.b.example.org", "two.b.example.org"),
		ingress("c", "apex", "example.com"),
	}, "\n---\n"))})
	holds(t, "web", block(t, text, "web"), "#preferred: '*.b.example.org'")
	holds(t, "apex", block(t, text, "apex"), "No host of its Ingresses gives a usable wildcard")
}

// A word a class states already is not suggested for another class of its type.
func TestSuggest_ServesLeftFree(t *testing.T) {
	d, _, _ := draft(t, discover.Cluster{Objects: objects(t,
		"apiVersion: storage.k8s.io/v1\nkind: StorageClass\nmetadata: {name: a}\n---\n"+
			"apiVersion: storage.k8s.io/v1\nkind: StorageClass\nmetadata: {name: b}")})
	d.Profile.Spec.Classes[0].Serves = []string{"fast"}
	text, err := d.YAML()
	if err != nil {
		t.Fatal(err)
	}
	holds(t, "b", block(t, string(text), "b"), "#serves: [bulk, local, shared]")
	checkSwitchOn(t, string(text))
}

// A cluster's text that ends as the writer's mark does stays an explanation.
func TestSuggest_MarkInAClusterText(t *testing.T) {
	node := func(name, region string) unstructured.Unstructured {
		return unstructured.Unstructured{Object: map[string]any{
			"apiVersion": "v1", "kind": "Node",
			"metadata": map[string]any{"name": name, "labels": map[string]any{"topology.kubernetes.io/region": region}},
		}}
	}
	_, _, text := draft(t, discover.Cluster{Objects: []unstructured.Unstructured{node("a", "a"), node("b", "z #\ue000")}})
	holds(t, "the draft", text, "a, z #\ue000")
}

// What a cluster says goes into a suggestion without leaving its line.
func TestSuggest_ValuesStayInTheirLine(t *testing.T) {
	long := strings.Repeat("region-", 40)
	for _, region := range []string{`a"]} #x`, `- {b: c}`, `it's, [here]`, long, "null"} {
		_, _, text := draft(t, discover.Cluster{Objects: []unstructured.Unstructured{{Object: map[string]any{
			"apiVersion": "v1", "kind": "Node",
			"metadata": map[string]any{"name": "n", "labels": map[string]any{"topology.kubernetes.io/region": region}},
		}}}})
		lines := draftLines(text)
		on := map[int]bool{}
		for i, l := range lines {
			if rest := l.text[l.indent:]; rest == "#facts:" || strings.HasPrefix(rest, "#region: ") {
				on[i] = true
			}
		}
		got, err := oam.ParseClusterProfile([]byte(switchOn(lines, on)))
		if err != nil || got.Spec.Facts == nil || got.Spec.Facts.Region != region {
			t.Errorf("region %q: %v\n%s", region, err, text)
		}
	}
}
