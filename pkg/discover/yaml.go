package discover

import (
	"bytes"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam"
)

// suggestMark ends a line of the encoded draft that is a suggestion. No value of
// a draft can put it there: a plain scalar with " #" in it is quoted, and a
// quoted one ends in its quote.
const suggestMark = " #\ue000"

const (
	networkPolicyAPI = "networking.k8s.io/v1/NetworkPolicy"
	exampleWildcard  = "*.apps.example.com"
	// metricsNamespace is the example of where a metrics collector runs.
	metricsNamespace = "monitoring"
	// width is the column an explanation is wrapped at.
	width = 100

	// What stands above classes, once for all of them.
	aboutServes  = `"serves" holds the words packages ask for: keep those that are true. One class of a type for each word.`
	aboutDefault = `"default" marks the class a package gets when it names none: one per type, ` +
		"an IngressClass and a Gateway counting as one."
)

var (
	// The keys of a class and of spec, in the order a draft writes them.
	classKeys = []string{
		"name", "type", "serves", "default", "namespace", "tls", "hostnames", "preferred",
		"trafficFrom", "zones", "keyPattern", "auth", "controller", "copyStorageClass", "driver",
	}
	specKeys = []string{"kubernetesVersion", "featureGates", "classes", "metrics", "facts", "policy", "networkPolicies", "apis"}
)

// writer builds the draft's document. Its suggestions are nodes of the document
// like any other, so that the encoder places and quotes them.
type writer struct {
	d      *Draft
	placed []bool
	err    error
}

// take returns the lines of the notes whose field is at or under field.
func (w *writer) take(field string) []string {
	var lines []string
	for i, n := range w.d.Notes {
		if !w.placed[i] && (n.Field == field || strings.HasPrefix(n.Field, field+".")) {
			w.placed[i] = true
			lines = append(lines, noteLines(n)...)
		}
	}
	return lines
}

// value is v as a node on one line, as a suggestion.
func (w *writer) value(v any) *yaml.Node {
	var n yaml.Node
	if err := n.Encode(v); err != nil && w.err == nil {
		w.err = err
	}
	flow(&n)
	n.LineComment = strings.TrimSpace(suggestMark)
	return &n
}

// suggest puts "#key: v" into mapping at the key's place, below lines.
func (w *writer) suggest(mapping *yaml.Node, order []string, key string, v any, lines ...string) {
	insert(mapping, order, &yaml.Node{Kind: yaml.ScalarNode, Value: key, HeadComment: comment(lines...)}, w.value(v))
}

// YAML is the draft as a platform file that a person finishes by removing "#". A
// comment line is "##" and an explanation, or "#" directly before YAML: without
// that "#" the line is part of the file.
func (d *Draft) YAML() ([]byte, error) {
	var root yaml.Node
	if err := root.Encode(d.Profile); err != nil {
		return nil, errors.Wrap(err, "encoding the draft")
	}
	w := &writer{d: d, placed: make([]bool, len(d.Notes))}
	specKey, spec := entry(&root, "spec")
	spec.Style = 0 // an empty spec is written "{}", which takes no comment
	w.classes(spec)
	w.metrics(spec)
	w.facts(spec)
	w.policy(spec)
	w.networkPolicies(spec)
	sortKeys(spec, specKeys)

	// Every note with no place of its own stands above spec.
	var rest []string
	for i, n := range d.Notes {
		if !w.placed[i] {
			rest = append(rest, noteLines(n)...)
		}
	}
	if rest != nil {
		specKey.HeadComment = comment(rest...)
	}
	root.HeadComment = comment(
		"A draft platform file, written from what a cluster showed. Check what it states.",
		`"##" is explanation. A line with a single "#" is a suggestion: remove that "#" to switch it on.`,
		`Adjacent "#" lines go together, and an indented one needs the "#" line it stands under.`,
		`"kurel profile check <file>" prints what is still open.`,
	)
	if w.err != nil {
		return nil, errors.Wrap(w.err, "encoding the draft")
	}

	var out bytes.Buffer
	encoder := yaml.NewEncoder(&out)
	encoder.SetIndent(2)
	if err := encoder.Encode(&root); err != nil {
		return nil, errors.Wrap(err, "encoding the draft")
	}
	if err := encoder.Close(); err != nil {
		return nil, errors.Wrap(err, "encoding the draft")
	}
	return finish(out.String()), nil
}

// finish writes each marked line as a suggestion, and wraps each explanation.
func finish(text string) []byte {
	var lines []string
	for _, line := range strings.Split(text, "\n") {
		indent := len(line) - len(strings.TrimLeft(line, " "))
		// An explanation is no suggestion, also where a cluster's text ends it
		// as the mark does.
		if explanation, ok := strings.CutPrefix(line[indent:], "## "); ok {
			lines = append(lines, wrap(line[:indent], explanation)...)
			continue
		}
		if cut, marked := strings.CutSuffix(line, suggestMark); marked {
			line = cut[:indent] + "#" + cut[indent:]
		}
		lines = append(lines, line)
	}
	return []byte(strings.Join(lines, "\n"))
}

// wrap writes an explanation on lines of at most width characters, each at
// indent. A longer word makes its line longer.
func wrap(indent, explanation string) []string {
	var lines []string
	start := indent + "##"
	line := start
	// A run of spaces in a cluster's text makes no line of its own.
	for _, word := range strings.Fields(explanation) {
		if line != start && utf8.RuneCountInString(line)+1+utf8.RuneCountInString(word) > width {
			lines, line = append(lines, line), start
		}
		line += " " + word
	}
	return append(lines, line)
}

// defaultGroup names the types among which one class is the default.
func defaultGroup(kind string) string {
	if kind == gatewayType {
		return ingressClassType
	}
	return kind
}

func (w *writer) classes(spec *yaml.Node) {
	key, classes := entry(spec, "classes")
	if classes == nil {
		return
	}
	marked := map[string]bool{}
	served := map[[2]string]bool{} // a type and a word a class of it states
	for _, c := range w.d.Profile.Spec.Classes {
		marked[defaultGroup(c.Type)] = marked[defaultGroup(c.Type)] || c.Default
		for _, word := range c.Serves {
			served[[2]string{c.Type, word}] = true
		}
	}
	var serving, defaulting bool // a class has that suggestion
	for i, item := range classes.Content {
		c := w.d.Profile.Spec.Classes[i]
		var p proposal
		if known := w.d.proposals[classID{c.Type, c.Namespace, c.Name}]; known != nil {
			p = *known
		}
		at := fmt.Sprintf("spec.classes[%d]", i)
		// What is about a stated key stands above it.
		for k := 0; k+1 < len(item.Content); k += 2 {
			if lines := w.take(at + "." + item.Content[k].Value); lines != nil {
				item.Content[k].HeadComment = comment(lines...)
			}
		}
		// note returns what is about a key that is only suggested.
		note := func(field string, otherwise ...string) []string {
			if lines := w.take(at + "." + field); lines != nil {
				return lines
			}
			return otherwise
		}
		suggest := func(key string, v any, lines ...string) { w.suggest(item, classKeys, key, v, lines...) }

		var about []string
		if words := aliasesOf(c.Type); words != nil && c.Serves == nil {
			const each = "; one class of a type for each word."
			// serves suggests the words no class of the type states already.
			serves := func(words []string, line string) {
				words = slices.DeleteFunc(words, func(word string) bool { return served[[2]string{c.Type, word}] })
				if len(words) > 0 {
					suggest("serves", words, line)
					serving = true
				}
			}
			switch {
			case !strings.HasSuffix(c.Type, "/"+clusterIssuer):
				serves(words, "Keep the words that are true"+each)
			case p.signs == signsPublic:
				serves([]string{"public"}, "Let's Encrypt production, which browsers trust"+each)
			case p.signs == signsPrivate:
				serves([]string{"internal"}, "Signs with your own certificate"+each)
			case p.signs == signsStaging:
				about = append(about, `Let's Encrypt's staging directory: browsers do not trust it, so no "serves" word is suggested.`)
			default:
				serves([]string{"internal"}, `"public" where browsers trust it, "internal" for your own CA (example).`)
			}
		}
		if !marked[defaultGroup(c.Type)] {
			suggest("default", true, "No default of this type is stated: switch one on.")
			defaulting = true
		}
		isIngressClass := c.Type == ingressClassType
		if isIngressClass && c.Hostnames == nil {
			// hosts suggests the list, which also limits what a build takes.
			hosts := func(names []string, lines ...string) {
				suggest("hostnames", names, append(lines, "Switched on, a build refuses a host that lies under none of them.")...)
			}
			switch {
			case p.hostnames != nil:
				hosts(p.hostnames, note("hostnames")...)
				if p.preferred != "" && c.Preferred == "" {
					w.suggest(item, classKeys, "preferred", p.preferred)
				}
			case w.d.noIngresses:
				hosts([]string{exampleWildcard},
					"The Ingresses could not be read (example). A package makes its default host from hostnames.")
			case p.hosts:
				hosts([]string{exampleWildcard},
					"No host of its Ingresses gives a usable wildcard (example). A package makes its default host from hostnames.")
			default:
				hosts([]string{exampleWildcard},
					"No Ingress with a host name uses this class (example). A package makes its default host from hostnames.")
			}
		}
		if c.Type == gatewayType && p.preferred != "" && c.Preferred == "" {
			suggest("preferred", p.preferred, "A package makes its default host from this wildcard: check it.")
		}
		if c.TrafficFrom == nil {
			from, where := p.trafficFrom, "Where the program that forwards the traffic runs (example)."
			if from == nil && isIngressClass {
				from = []oam.ClusterTrafficSource{{Namespace: ingressNginxNamespace}}
				if c.Controller == oam.IngressControllerNginx || p.controller {
					where = "guess: the namespace the controller's own manifests use: check it."
				}
			}
			if from != nil {
				suggest("trafficFrom", from, note("trafficFrom", where,
					"Without it a route adds no NetworkPolicy rule for its traffic.")...)
			}
		}
		if p.zones != nil && c.Zones == nil {
			suggest("zones", p.zones, note("zones", "The DNS zones this issuer can prove.")...)
		}
		if p.controller && c.Controller == "" {
			suggest("controller", oam.IngressControllerNginx, note("controller", "The program behind the class.")...)
		}
		item.HeadComment = comment(append(w.take(at), about...)...)
	}
	// What is about the classes together stands above them.
	var all []string
	if serving {
		all = append(all, aboutServes)
	}
	if defaulting {
		all = append(all, aboutDefault)
	}
	key.HeadComment = comment(append(all, w.take("spec.classes")...)...)
}

// metrics suggests where the metrics collector runs, which no object tells.
func (w *writer) metrics(spec *yaml.Node) {
	if w.d.Profile.Spec.Metrics != nil {
		return
	}
	w.suggest(spec, specKeys, "metrics",
		oam.ClusterMetrics{TrafficFrom: []oam.ClusterTrafficSource{{Namespace: metricsNamespace}}},
		"Where the metrics collector runs (example). Without it a build of a component with monitoring and a NetworkPolicy stops.")
}

// facts suggests every well-known fact the draft does not state.
func (w *writer) facts(spec *yaml.Node) {
	var pairs []*yaml.Node
	for _, f := range oam.WellKnownFacts() {
		if _, set := w.d.Profile.Spec.Facts.Fact(f.Name); set {
			continue
		}
		found := map[string]string{"region": w.d.region, "baseDomain": w.d.baseDomain}[f.Name]
		value, meaning := found, f.Meaning+"."
		if found == "" {
			value, meaning = f.Example, f.Meaning+" (example)."
		}
		lines := append([]string{meaning}, w.take("spec.facts."+f.Name)...)
		pairs = append(pairs, &yaml.Node{Kind: yaml.ScalarNode, Value: f.Name, HeadComment: comment(lines...)}, w.value(value))
	}
	lines := append([]string{"Facts about the cluster. Each value is a guess or an example: state what is true."},
		w.take("spec.facts")...)
	if key, stated := entry(spec, "facts"); stated != nil {
		key.HeadComment = comment(lines...)
		stated.Style = 0
		stated.Content = append(stated.Content, pairs...)
	} else if pairs != nil {
		insert(spec, specKeys,
			&yaml.Node{Kind: yaml.ScalarNode, Value: "facts", HeadComment: comment(lines...), LineComment: strings.TrimSpace(suggestMark)},
			&yaml.Node{Kind: yaml.MappingNode, Content: pairs})
	}
}

func (w *writer) policy(spec *yaml.Node) {
	if w.d.Profile.Spec.Policy != nil {
		return
	}
	lines := w.take("spec.policy")
	if lines == nil {
		lines = []string{"What the cluster allows that a build refuses otherwise (example)."}
	}
	w.suggest(spec, specKeys, "policy", map[string]bool{"allowHostNetwork": true}, lines...)
}

// networkPolicies suggests the two NetworkPolicy statements, of which a platform
// file takes one.
func (w *writer) networkPolicies(spec *yaml.Node) {
	stated := w.d.Profile.Spec
	open := stated.NetworkPolicies == "" && !stated.ServesAPI(networkPolicyAPI)
	if open {
		lines := w.take("spec.networkPolicies")
		if lines == nil {
			lines = []string{"Switch on where the cluster does not enforce NetworkPolicies. Never with the NetworkPolicy line of apis."}
		}
		w.suggest(spec, specKeys, "networkPolicies", "unenforced", lines...)
	}
	const enforced = "Switch on where the cluster enforces NetworkPolicies."
	key, apis := entry(spec, "apis")
	if apis == nil {
		if open {
			w.suggest(spec, specKeys, "apis", []string{networkPolicyAPI}, enforced)
		}
		return
	}
	key.HeadComment = comment(w.take("spec.apis")...)
	if open {
		item := w.value(networkPolicyAPI)
		item.HeadComment = comment(enforced)
		apis.Style = 0
		apis.Content = append(apis.Content, item)
	}
}

// entry returns the key and value nodes of key in a mapping, nil where absent.
func entry(mapping *yaml.Node, key string) (*yaml.Node, *yaml.Node) {
	if mapping != nil {
		for i := 0; i+1 < len(mapping.Content); i += 2 {
			if mapping.Content[i].Value == key {
				return mapping.Content[i], mapping.Content[i+1]
			}
		}
	}
	return nil, nil
}

// insert puts a pair into mapping before the first key that follows it in order.
func insert(mapping *yaml.Node, order []string, key, value *yaml.Node) {
	rank := slices.Index(order, key.Value)
	at := 0
	for at < len(mapping.Content) && slices.Index(order, mapping.Content[at].Value) <= rank {
		at += 2
	}
	mapping.Content = slices.Insert(mapping.Content, at, key, value)
}

// sortKeys puts the pairs of mapping into order.
func sortKeys(mapping *yaml.Node, order []string) {
	pairs := slices.Collect(slices.Chunk(mapping.Content, 2))
	slices.SortStableFunc(pairs, func(a, b []*yaml.Node) int {
		return slices.Index(order, a[0].Value) - slices.Index(order, b[0].Value)
	})
	mapping.Content = slices.Concat(pairs...)
}

// flow writes a collection on one line.
func flow(n *yaml.Node) {
	if n.Kind == yaml.SequenceNode || n.Kind == yaml.MappingNode {
		n.Style = yaml.FlowStyle
	}
	for _, child := range n.Content {
		flow(child)
	}
}

// noteLines is a note as comment lines. The object follows the first line where
// neither the text nor the class the note stands in names it. A note that says
// which line to switch on is no guess of a value, so it is not called one.
func noteLines(n Note) []string {
	text := n.Text
	if n.Field != "spec.policy" && n.Field != "spec.networkPolicies" {
		text = string(n.Kind) + ": " + text
	}
	lines := strings.Split(text, "\n")
	if n.Object != "" && !strings.Contains(n.Text, n.Object) && !strings.HasPrefix(n.Field, "spec.classes[") {
		lines[0] += " [" + n.Object + "]"
	}
	return lines
}

// comment writes lines as explanation, "" for none. A line break inside a line
// would end its comment, so it is written as a space.
func comment(lines ...string) string {
	out := make([]string, len(lines))
	for i, line := range lines {
		out[i] = "## " + strings.Map(func(r rune) rune {
			if unwritable(r) {
				return ' '
			}
			return r
		}, line)
	}
	return strings.Join(out, "\n")
}

// aliasesOf lists the vocabulary's aliases for a class type.
func aliasesOf(kind string) []string {
	var names []string
	for _, a := range oam.ClassAliases() {
		if slices.Contains(a.APIKinds, kind) {
			names = append(names, a.Name)
		}
	}
	return names
}
