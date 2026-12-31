package discover

import (
	"bytes"
	"fmt"
	"slices"
	"strings"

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
)

var (
	// The keys of a class and of spec, in the order a draft writes them.
	classKeys = []string{
		"name", "type", "serves", "default", "namespace", "tls", "hostnames", "preferred",
		"trafficFrom", "zones", "keyPattern", "auth", "controller", "copyStorageClass",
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
	return unmark(out.String()), nil
}

// unmark writes each marked line as a suggestion.
func unmark(text string) []byte {
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		indent := len(line) - len(strings.TrimLeft(line, " "))
		// An explanation that ends in the mark holds it as a cluster's text.
		if line, marked := strings.CutSuffix(line, suggestMark); marked && !strings.HasPrefix(line[indent:], "#") {
			lines[i] = line[:indent] + "#" + line[indent:]
		}
	}
	return []byte(strings.Join(lines, "\n"))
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
			const each = "One class of a type for each word."
			// serves suggests the words no class of the type states already.
			serves := func(words []string, lines ...string) {
				words = slices.DeleteFunc(words, func(word string) bool { return served[[2]string{c.Type, word}] })
				if len(words) > 0 {
					suggest("serves", words, lines...)
				}
			}
			switch {
			case !strings.HasSuffix(c.Type, "/"+clusterIssuer):
				serves(words, `"serves" holds the words packages ask for: keep those that are true.`, each)
			case p.signs == signsPublic:
				serves([]string{"public"}, "This issuer uses Let's Encrypt's production directory, which browsers trust.", each)
			case p.signs == signsPrivate:
				serves([]string{"internal"}, "This issuer signs with your own certificate, which browsers do not trust by itself.", each)
			case p.signs == signsStaging:
				about = append(about, `Let's Encrypt's staging directory: browsers do not trust it, so no "serves" word is suggested.`)
			default:
				serves([]string{"internal"},
					`"public" where browsers trust its certificates, "internal" for your own CA (example).`, each)
			}
		}
		if !marked[defaultGroup(c.Type)] {
			suggest("default", true, "No default of this type is stated: switch one on, one default per type "+
				"(an IngressClass and a Gateway count as one).")
		}
		isIngressClass := c.Type == ingressClassType
		if isIngressClass && c.Hostnames == nil {
			switch {
			case p.hostnames != nil:
				suggest("hostnames", p.hostnames, note("hostnames")...)
				if p.preferred != "" && c.Preferred == "" {
					w.suggest(item, classKeys, "preferred", p.preferred)
				}
			case w.d.noIngresses:
				suggest("hostnames", []string{exampleWildcard},
					"The Ingresses could not be read (example). A package makes its default host from hostnames.")
			case p.hosts:
				suggest("hostnames", []string{exampleWildcard},
					"No host of its Ingresses gives a usable wildcard (example). A package makes its default host from hostnames.")
			default:
				suggest("hostnames", []string{exampleWildcard},
					"No Ingress with a host name uses this class (example). A package makes its default host from hostnames.")
			}
		}
		if c.TrafficFrom == nil {
			from, where := p.trafficFrom, "Where the program that forwards the traffic runs (example)."
			if from == nil && isIngressClass {
				from = []oam.ClusterTrafficSource{{Namespace: ingressNginxNamespace}}
				if c.Controller == oam.IngressControllerNginx || p.controller {
					where = "guess: the namespace ingress-nginx is installed in by its own manifests: check it."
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
	key.HeadComment = comment(w.take("spec.classes")...)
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
			lines = []string{"The cluster does not enforce NetworkPolicies. Never with the NetworkPolicy line of apis."}
		}
		w.suggest(spec, specKeys, "networkPolicies", "unenforced", lines...)
	}
	const enforced = "The cluster enforces NetworkPolicies."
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
// the text does not name it.
func noteLines(n Note) []string {
	lines := strings.Split(string(n.Kind)+": "+n.Text, "\n")
	if n.Object != "" && !strings.Contains(n.Text, n.Object) {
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
