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

// YAML is the draft as a platform file, with its notes as comments.
func (d *Draft) YAML() ([]byte, error) {
	var root yaml.Node
	if err := root.Encode(d.Profile); err != nil {
		return nil, errors.Wrap(err, "encoding the draft")
	}
	placed := make([]bool, len(d.Notes))
	// take returns the texts of the notes whose field is at or under field.
	take := func(field string) []string {
		var lines []string
		for i, n := range d.Notes {
			if !placed[i] && (n.Field == field || strings.HasPrefix(n.Field, field+".")) {
				placed[i] = true
				lines = append(lines, noteLines(n)...)
			}
		}
		return lines
	}

	_, spec := entry(&root, "spec")
	if key, classes := entry(spec, "classes"); classes != nil {
		for i, item := range classes.Content {
			lines := take(fmt.Sprintf("spec.classes[%d]", i))
			if aliases := aliasesOf(d.Profile.Spec.Classes[i].Type); aliases != "" {
				lines = append(lines, "aliases to add under serves: "+aliases)
			}
			item.HeadComment = comment(lines...)
		}
		// What is about the classes together stands above them.
		key.HeadComment = comment(take("spec.classes")...)
	}
	if key, apis := entry(spec, "apis"); apis != nil {
		key.HeadComment = comment(take("spec.apis")...)
		group := ""
		for _, item := range apis.Content {
			if g := item.Value[:max(strings.LastIndex(item.Value, "/"), 0)]; g != group {
				group = g
				item.HeadComment = comment(g)
			}
		}
	}
	var facts []string
	for _, f := range oam.WellKnownFacts() {
		if _, set := d.Profile.Spec.Facts.Fact(f.Name); !set {
			facts = append(facts, fmt.Sprintf("  %s: %s   (%s)", f.Name, f.Example, f.Meaning))
		}
	}
	// The comments go under `facts`, before its first fact.
	lines := take("spec.facts")
	if _, stated := entry(spec, "facts"); stated != nil && len(stated.Content) > 0 {
		if facts != nil {
			lines = append(append(lines, "also well known, state what is true:"), facts...)
		}
		stated.Content[0].HeadComment = comment(lines...)
	} else {
		lines = append(lines, "spec.facts, state what is true:", "facts:")
		root.FootComment = comment(append(lines, facts...)...)
	}

	// Every note that has no place of its own goes to the top, the first first.
	top := []string{"A draft platform file, written from what a cluster showed. Check it before use."}
	for i, n := range d.Notes {
		if !placed[i] {
			top = append(top, noteLines(n)...)
		}
	}
	root.HeadComment = comment(top...)

	var out bytes.Buffer
	encoder := yaml.NewEncoder(&out)
	encoder.SetIndent(2)
	if err := encoder.Encode(&root); err != nil {
		return nil, errors.Wrap(err, "encoding the draft")
	}
	if err := encoder.Close(); err != nil {
		return nil, errors.Wrap(err, "encoding the draft")
	}
	return out.Bytes(), nil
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

// noteLines is a note as comment lines. The object follows the first line where
// the text does not name it.
func noteLines(n Note) []string {
	lines := strings.Split(string(n.Kind)+": "+n.Text, "\n")
	if n.Object != "" && !strings.Contains(n.Text, n.Object) {
		lines[0] += " [" + n.Object + "]"
	}
	return lines
}

// comment writes lines as comments. A line break inside a line would end its
// comment, so it is written as a space.
func comment(lines ...string) string {
	out := make([]string, len(lines))
	for i, line := range lines {
		out[i] = "# " + strings.Map(func(r rune) rune {
			if unwritable(r) {
				return ' '
			}
			return r
		}, line)
	}
	return strings.Join(out, "\n")
}

// aliasesOf lists the vocabulary's aliases for a class type.
func aliasesOf(kind string) string {
	var names []string
	for _, a := range oam.ClassAliases() {
		if slices.Contains(a.APIKinds, kind) {
			names = append(names, a.Name)
		}
	}
	return strings.Join(names, ", ")
}
