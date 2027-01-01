package oam

import (
	"reflect"
	"slices"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/go-kure/launcher/pkg/errors"
)

// This file writes into a platform file what OpenProfilePoints offers
// (go-kure/launcher#2300). It changes text, never a document it encodes again,
// so every byte it is not asked to change stays.

// Switches are the ways the "#" lines of the fixes of p are switched on, each
// the fixes that go on together, and none where no fix has such a line. Where
// separate is set every one of them is wanted and each is decided by itself.
// Otherwise one of them is taken.
func (p ProfileOpenPoint) Switches() (sets [][]ProfileFix, separate bool) {
	var lines []ProfileFix
	for _, fix := range p.Fixes {
		if fix.Line > 0 {
			lines = append(lines, fix)
		}
	}
	switch {
	// Each fact is wanted, also where only one has a line left: it stays the
	// same thing to decide while the others are settled.
	case p.Subject == "facts":
		// A suggested block of facts is opened with the fact that goes in it.
		var opening []ProfileFix
		if len(lines) > 0 && lines[0].Path == "spec" {
			opening, lines = lines[:1], lines[1:]
		}
		for _, fix := range lines {
			sets = append(sets, append(slices.Clone(opening), fix))
		}
		return sets, true
	case !p.AllFixes:
		for _, fix := range lines {
			sets = append(sets, []ProfileFix{fix})
		}
		return sets, false
	case len(lines) > 0:
		sets = [][]ProfileFix{lines}
	}
	return sets, false
}

// SwitchOnProfile returns data with the "#" removed from the line of each fix,
// and every other byte as it was. It refuses where the file would then say
// anything else than it did with what the fixes write added: a "#" line can
// stand in a text value, or in a mapping that the file uses twice. It does not
// ask whether a build takes the result; ParseClusterProfile does.
func SwitchOnProfile(data []byte, fixes []ProfileFix) ([]byte, error) {
	if err := CheckProfileLineEnds(data); err != nil {
		return nil, err
	}
	lines := strings.Split(string(data), "\n")
	for _, fix := range fixes {
		if fix.Line < 1 || fix.Line > len(lines) || !strings.Contains(lines[fix.Line-1], "#") {
			return nil, errors.Errorf("line %d has no \"#\" to remove", fix.Line)
		}
		lines[fix.Line-1] = strings.Replace(lines[fix.Line-1], "#", "", 1)
	}
	changed := []byte(strings.Join(lines, "\n"))
	if err := addsOnly(data, changed, fixes); err != nil {
		return nil, err
	}
	return changed, nil
}

// CheckProfileLineEnds refuses a file with a line that ends in anything but LF
// or CRLF. YAML ends a line at more than that, and the lines of the file are
// counted by LF, so a line number would then name another line.
func CheckProfileLineEnds(data []byte) error {
	if strings.ContainsAny(strings.ReplaceAll(string(data), "\r\n", "\n"), "\r\u0085\u2028\u2029") {
		return errors.New(`a line of the file ends in something other than LF or CRLF (a lone CR, U+0085, U+2028 or U+2029)`)
	}
	return nil
}

// textDocument is the document of data with every value as the text it is
// written as, and nothing for an empty one. A build reads a text field that way,
// so "1" and "01" are two values there.
func textDocument(data []byte) (any, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, err
	}
	keepText(&doc)
	var value any
	if doc.Kind == 0 {
		return value, nil
	}
	return value, doc.Decode(&value)
}

// keepText tags each value below node as text, except where the file writes the
// tag itself: a build reads that one. An alias has no content of its own, so
// this ends.
func keepText(node *yaml.Node) {
	if node.Kind == yaml.ScalarNode && node.Style&yaml.TaggedStyle == 0 {
		if tag := node.ShortTag(); tag != "!!null" && tag != "!!merge" {
			node.Tag = "!!str"
		}
	}
	for _, child := range node.Content {
		keepText(child)
	}
}

// addsOnly refuses a changed file that is not data with what fixes write.
func addsOnly(data, changed []byte, fixes []ProfileFix) error {
	before, err := textDocument(data)
	if err != nil {
		return errors.Wrap(err, "reading the file")
	}
	after, err := textDocument(changed)
	if err != nil {
		return errors.Wrap(err, "reading the changed file")
	}
	// What was added last is taken out first: a block opens before its keys.
	for _, fix := range slices.Backward(fixes) {
		added, err := textDocument([]byte(fix.YAML))
		if err != nil {
			return errors.Wrapf(err, "reading %q", fix.YAML)
		}
		var found bool
		if after, found = takenOut(after, strings.Split(fix.Path, "."), added); !found {
			return errors.Errorf("the file would not take %q at %s", fix.YAML, fix.Path)
		}
	}
	if !reflect.DeepEqual(emptied(before), emptied(after)) {
		return errors.New("the file would change in more than what is added")
	}
	return nil
}

// takenOut returns node without added, a key or a list item, at path below it,
// and false where node does not hold added there.
func takenOut(node any, path []string, added any) (any, bool) {
	if len(path) > 0 {
		name, index, indexed := strings.Cut(path[0], "[")
		mapping, ok := node.(map[string]any)
		if !ok {
			return nil, false
		}
		if !indexed {
			inner, found := takenOut(mapping[name], path[1:], added)
			mapping[name] = inner
			return mapping, found
		}
		list, ok := mapping[name].([]any)
		i, err := strconv.Atoi(strings.TrimSuffix(index, "]"))
		if !ok || err != nil || i < 0 || i >= len(list) {
			return nil, false
		}
		inner, found := takenOut(list[i], path[1:], added)
		list[i] = inner
		return mapping, found
	}
	switch added := added.(type) {
	case map[string]any:
		mapping, ok := node.(map[string]any)
		if !ok {
			return nil, false
		}
		for key, value := range added {
			got, ok := mapping[key]
			if !ok || !reflect.DeepEqual(emptied(got), emptied(value)) {
				return nil, false
			}
			delete(mapping, key)
		}
		return mapping, true
	case []any:
		list, ok := node.([]any)
		if !ok || len(added) != 1 {
			return nil, false
		}
		i := slices.IndexFunc(list, func(item any) bool { return reflect.DeepEqual(item, added[0]) })
		if i < 0 {
			return nil, false
		}
		return slices.Delete(list, i, i+1), true
	}
	return nil, false
}

// emptied is value with every empty mapping and list as nothing, which is what
// a key with no value reads as.
func emptied(value any) any {
	switch v := value.(type) {
	case map[string]any:
		if len(v) == 0 {
			return nil
		}
		out := make(map[string]any, len(v))
		for key, item := range v {
			out[key] = emptied(item)
		}
		return out
	case []any:
		if len(v) == 0 {
			return nil
		}
		out := make([]any, len(v))
		for i, item := range v {
			out[i] = emptied(item)
		}
		return out
	}
	return value
}
