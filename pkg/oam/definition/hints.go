package definition

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"unicode"

	structural "k8s.io/apiextensions-apiserver/pkg/apiserver/schema"

	"github.com/go-kure/launcher/pkg/oam/builtin/components"
)

// Hints (go-kure/launcher#1833): warnings at load for a node of the CRD that the definition does not
// cover, where a pod spec path or a marker may be wanted. A hint is a pure function of the schema,
// what recognition found and what the definition lists. It changes no check: a node a hint names
// stays unchecked until the author writes it down.
//
// Two kinds. Structural hints name a node recognition found and did not use: a pod spec or marker whose
// path cannot be listed, a trimmed pod spec, a node that is a pod spec but for a property of its own, and
// a node of a marker class the document does not state. Field hints are rule v2 of the measurement of
// go-kure/launcher#1828 without its URL rule: a string, an integer or a size-like field that no marker
// covers, whose name and type suggest a class.

// hint is a warning about the node at Path.
type hint struct{ Path, Text string }

// noSpecNotRead ends the hint of a node shaped nearly as a pod spec, in a kind with no spec.
const noSpecNotRead = "a definition of a kind with no spec lists no podSpecs path: the pod policy does not read this node, so author no pod in it that the policy must hold"

// noSpecUnchecked ends the hint of a node of a marker class, in a kind with no spec; its argument is
// the class.
const noSpecUnchecked = "no check reads it: a definition of a kind with no spec lists no marker; with %s left out of markerClasses, a policy that bounds it refuses the type at build"

// hintsOf returns the hints of the schema below the spec, sorted by path and then by text, so that the
// output does not follow the order of a map. markers is what the definition holds after the recognized
// markers of the classes it states were added; podSpecs are the pod spec paths it holds. Where rec is
// of a kind with no spec, the paths start at the object's top level, and no hint advises to list one.
func hintsOf(root *structural.Structural, rec recognition, podSpecs []string, markers *components.FieldMarkers) []hint {
	trimmed := "meets the anchor of a pod spec with fewer than half of its properties, so it is not read as one; if its fields are core/v1's, list the path in podSpecs to hold it to the pod policy"
	nearMiss := "meets the anchor of a pod spec and holds a property of its own, or a field of another kind, so it is not read as a pod spec; list the path in podSpecs by hand (the pod checks refuse a property a pod spec does not declare)"
	if rec.noSpec {
		trimmed = "meets the anchor of a pod spec with fewer than half of its properties, so it is not read as one; " + noSpecNotRead
		nearMiss = "meets the anchor of a pod spec and holds a property of its own, or a field of another kind, so it is not read as a pod spec; " + noSpecNotRead
	}
	var out []hint
	named := map[string]bool{}
	add := func(path, text string) {
		out = append(out, hint{Path: path, Text: text})
		named[path] = true
	}
	for _, d := range rec.Dropped {
		add(d.Path, "recognition found a node here that it cannot list: "+d.Reason)
	}
	// A pod spec the author listed is checked, so the advice to list it is none.
	for _, p := range rec.Trimmed {
		if !slices.Contains(podSpecs, p) {
			add(p, trimmed)
		}
	}
	for _, p := range rec.NearMisses {
		if !slices.Contains(podSpecs, p) {
			add(p, nearMiss)
		}
	}
	for _, m := range usableMarkers(root, markers, rec.Markers, podSpecs) {
		if slices.Contains(markers.Stated, m.Class) {
			continue
		}
		if rec.noSpec {
			add(m.Path, fmt.Sprintf("holds what a %s marker reads, and "+noSpecUnchecked, m.Class, m.Class))
		} else {
			add(m.Path, fmt.Sprintf("holds what a %s marker reads, and markerClasses does not state %s: state it once the CRD is read for fields of that class, and the node is held to its check", m.Class, m.Class))
		}
	}
	// A marker covers its node and what its check reads below: a claimSpec marker holds the storage
	// request of its claim to the maximum, and no other marker's check reads a field below it (a
	// hostPath marker reads whether a volume has a hostPath, never a size).
	covered := map[string]bool{}
	for _, f := range markers.Fields {
		covered[f.Path] = true
		if f.Class == components.MarkerClaimSpec {
			covered[f.Path+".resources.requests.storage"] = true
		}
	}
	w := &fieldHints{covered: covered, named: named, podSpecs: podSpecs, noSpec: rec.noSpec}
	if spec, ok := root.Properties["spec"]; ok {
		w.walk(&spec, []segment{{key: "spec"}})
	}
	out = append(out, w.out...)
	if rec.noSpec {
		for i := range out {
			out[i].Path = topPath(out[i].Path)
		}
	}
	slices.SortStableFunc(out, func(a, b hint) int {
		if c := strings.Compare(a.Path, b.Path); c != 0 {
			return c
		}
		return strings.Compare(a.Text, b.Text)
	})
	return out
}

// fieldHints is one walk of the spec for field hints.
type fieldHints struct {
	covered  map[string]bool // the paths of the markers and of the fields below them that their check reads
	named    map[string]bool // the paths a structural hint names already
	podSpecs []string
	noSpec   bool // the kind has no spec, and its definition lists no marker
	out      []hint
}

// walk reads n, which sits at segs, and the nodes below it.
func (w *fieldHints) walk(n *structural.Structural, segs []segment) {
	if len(segs) >= 2 {
		w.check(n, segs)
	}
	for _, key := range slices.Sorted(maps.Keys(n.Properties)) {
		child := n.Properties[key]
		w.walk(&child, append(slices.Clone(segs), segment{key: key}))
	}
	if n.Items != nil && len(segs) > 1 {
		w.walk(n.Items, stepped(segs, "[]"))
	}
	if ap := n.AdditionalProperties; ap != nil && ap.Structural != nil && len(segs) > 1 {
		w.walk(ap.Structural, stepped(segs, "{}"))
	}
}

// check adds the field hint of the property at segs, when its name and type suggest a class.
func (w *fieldHints) check(n *structural.Structural, segs []segment) {
	last := segs[len(segs)-1]
	if last.step != "" {
		return
	}
	path, ok := writablePath(segs)
	if !ok || w.covered[path] || w.named[path] || underAPodSpec(path, w.podSpecs) {
		return
	}
	class, ok := hintClass(last.key, path, kindOf(n))
	if !ok {
		return
	}
	text := fmt.Sprintf("looks like a field of the %s class and no marker covers it: if it holds one, add a marker with this path and class %s (and %s to markerClasses once the CRD is read for it)", class, class, class)
	if w.noSpec {
		text = fmt.Sprintf("looks like a field of the %s class: if it holds one, "+noSpecUnchecked, class, class)
	}
	w.out = append(w.out, hint{Path: path, Text: text})
}

// writablePath is the path of segs in the grammar of the markers, and false where a key holds a
// character the grammar cannot write.
func writablePath(segs []segment) (string, bool) {
	parts := make([]string, 0, len(segs))
	for _, s := range segs {
		if s.key == "" || strings.ContainsAny(s.key, ".[]{}") || (s.step != "" && s.step != "[]" && s.step != "{}") {
			return "", false
		}
		parts = append(parts, s.key+s.step)
	}
	return strings.Join(parts, "."), true
}

// hintClass is the class a property of this name and kind suggests (rule v2 without the URL rule):
//   - secret: a string whose name ends in a credential word (password, passwd, secret, token,
//     credential, apiKey, accessKey): what ends in file, ref, name, policy, url, location or path
//     is not the credential;
//   - image: a string named image, not the image of a block device (rbd.image);
//   - replicas: an integer named replicas;
//   - storage: a string or an int-or-string named size, storage, storageSize or sizeLimit.
//
// A hostPath hint was right 0 times in 8 in the measurement, and the URL rule is not built.
func hintClass(name, path, kind string) (components.MarkerClass, bool) {
	words := nameWords(name)
	switch {
	case kind == "string" && credentialWords(words):
		return components.MarkerSecret, true
	case kind == "string" && name == "image" && !strings.HasSuffix(path, ".rbd.image"):
		return components.MarkerImage, true
	case kind == "integer" && name == "replicas":
		return components.MarkerReplicas, true
	case (kind == "string" || kind == "int-or-string") && slices.Contains([]string{"size", "storage", "storageSize", "sizeLimit"}, name):
		return components.MarkerStorage, true
	}
	return "", false
}

// nameWords splits a property name into lower-case words at camelCase boundaries, underscores and hyphens.
func nameWords(name string) []string {
	var words []string
	var cur []rune
	flush := func() {
		if len(cur) > 0 {
			words = append(words, strings.ToLower(string(cur)))
			cur = nil
		}
	}
	runes := []rune(name)
	for i, r := range runes {
		switch {
		case r == '_' || r == '-':
			flush()
		case unicode.IsUpper(r) && i > 0 && unicode.IsLower(runes[i-1]):
			flush()
			cur = append(cur, r)
		default:
			cur = append(cur, r)
		}
	}
	flush()
	return words
}

// credentialWords reports whether the words of a name say it holds a credential: the name ends in
// password, passwd, secret, token, credential or credentials, or in apiKey or accessKey. A credential
// word that does not end the name qualifies something else (secretKey names a key, tokenFile a file,
// gmsaCredentialSpec a spec, orgSecretVisibility a setting), which the measurement showed to be noise.
func credentialWords(words []string) bool {
	if len(words) == 0 {
		return false
	}
	last := words[len(words)-1]
	switch last {
	case "password", "passwd", "secret", "token", "credential", "credentials":
		return true
	case "key":
		return len(words) > 1 && (words[len(words)-2] == "api" || words[len(words)-2] == "access")
	}
	return false
}
