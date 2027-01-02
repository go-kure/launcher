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

// Key is the name a value of f is written under, and item says whether the value
// is one entry of the list of that name.
func (f ProfileFix) Key() (name string, item bool) {
	var written any
	// A fix that does not parse has no name, and WriteProfileFixes refuses it.
	_ = yaml.Unmarshal([]byte(f.YAML), &written)
	if mapping, ok := written.(map[string]any); ok {
		for key := range mapping {
			return key, false
		}
	}
	return f.Path[strings.LastIndex(f.Path, ".")+1:], true
}

// TakesValue says whether f writes a value, which a line that only opens a block
// does not.
func (f ProfileFix) TakesValue() bool {
	var written map[string]any
	if yaml.Unmarshal([]byte(f.YAML), &written) != nil || len(written) != 1 {
		return true
	}
	name, _ := f.Key()
	return written[name] != nil
}

// With is f writing value, one line of YAML, in place of the value it states.
func (f ProfileFix) With(value string) ProfileFix {
	if name, item := f.Key(); item {
		f.YAML = "- " + value
	} else {
		f.YAML = name + ": " + value
	}
	return f
}

// ProfileEdit is one line that WriteProfileFixes wrote.
type ProfileEdit struct {
	// Line is the number of the line in the written file, from 1.
	Line int
	// Was is the line that stood there, and "" where Added is set.
	Was string
	// Added is set for a line the file did not have.
	Added bool
}

// ErrProfileByHand is the refusal of a fix whose place cannot be written safely,
// so that it is left to the owner of the file.
var ErrProfileByHand = errors.New("that part of the file is not one this can write")

// WriteProfileFixes returns data with each fix written, the lines it wrote, and
// every other byte as it was. A fix with a Line has the "#" of that line removed,
// and its YAML written there where that differs from what the line says. A fix
// without one replaces the value of its key, or adds a line for it.
//
// It refuses where the file would then say anything else than it did with what
// the fixes write: a "#" line can stand in a text value, a value can hold more
// than one key, and a mapping can be used twice. It does not ask whether a build
// takes the result; ParseClusterProfile does.
func WriteProfileFixes(data []byte, fixes []ProfileFix) ([]byte, []ProfileEdit, error) {
	if err := CheckProfileLineEnds(data); err != nil {
		return nil, nil, err
	}
	for _, fix := range fixes {
		var written yaml.Node
		if err := yaml.Unmarshal([]byte(fix.YAML), &written); err != nil {
			return nil, nil, errors.Wrapf(err, "%q is not a line of YAML", fix.YAML)
		}
		// An anchor bound again changes what an alias further down reads.
		if anchored(&written) {
			return nil, nil, errors.Errorf("%q holds an anchor or an alias, which is written by hand", fix.YAML)
		}
	}
	lines := strings.Split(string(data), "\n")
	var edits []ProfileEdit
	// The "#" lines first: switching one on moves no line.
	for _, fix := range fixes {
		if fix.Line == 0 {
			continue
		}
		if fix.Line < 1 || fix.Line > len(lines) || !strings.Contains(lines[fix.Line-1], "#") {
			return nil, nil, errors.Errorf("line %d has no \"#\" to remove", fix.Line)
		}
		edits = append(edits, ProfileEdit{Line: fix.Line, Was: lines[fix.Line-1]})
		lines[fix.Line-1] = switchedLine(lines[fix.Line-1], fix.YAML)
	}
	for _, fix := range fixes {
		if fix.Line != 0 {
			continue
		}
		var added []ProfileEdit
		var err error
		if lines, added, err = writeLine(lines, fix.Path, fix.YAML); err != nil {
			return nil, nil, err
		}
		for _, edit := range added {
			if !edit.Added {
				continue
			}
			for i := range edits {
				if edits[i].Line >= edit.Line {
					edits[i].Line++
				}
			}
		}
		edits = append(edits, added...)
	}
	changed := []byte(strings.Join(lines, "\n"))
	if err := CheckProfileLineEnds(changed); err != nil {
		return nil, nil, err
	}
	if err := addsOnly(data, changed, fixes); err != nil {
		return nil, nil, err
	}
	return changed, edits, nil
}

// anchored says whether node holds an anchor or an alias.
func anchored(node *yaml.Node) bool {
	return node.Anchor != "" || node.Kind == yaml.AliasNode || slices.ContainsFunc(node.Content, anchored)
}

// UndoProfileFixes returns data without what WriteProfileFixes wrote for fixes,
// as edits say where it stands now. It refuses where the file would then say
// anything else than data without what the fixes write, as where another line
// stands in a block that one of them opens.
func UndoProfileFixes(data []byte, fixes []ProfileFix, edits []ProfileEdit) ([]byte, error) {
	lines := strings.Split(string(data), "\n")
	var added []int
	// Two fixes can write one line, so the earlier text is put back last.
	for _, edit := range slices.Backward(edits) {
		if edit.Line < 1 || edit.Line > len(lines) {
			return nil, errors.Errorf("the file has no line %d", edit.Line)
		}
		if edit.Added {
			added = append(added, edit.Line)
			continue
		}
		lines[edit.Line-1] = edit.Was
	}
	slices.Sort(added)
	for _, line := range slices.Backward(added) {
		lines = slices.Delete(lines, line-1, line)
	}
	without := []byte(strings.Join(lines, "\n"))
	if err := addsOnly(without, data, fixes); err != nil {
		return nil, err
	}
	return without, nil
}

// switchedLine is a "#" line with its "#" removed, and written in place of what
// it says where the two differ. A comment at its end stays.
func switchedLine(line, written string) string {
	indent, rest, _ := strings.Cut(line, "#")
	body := strings.TrimRight(rest, " \t\r")
	if body == written {
		return indent + rest
	}
	return indent + written + trailingComment(body) + rest[len(body):]
}

// trailingComment is the comment at the end of a line of YAML, with the space
// before it, and "" where it has none.
func trailingComment(line string) string {
	var doc yaml.Node
	if yaml.Unmarshal([]byte(line), &doc) != nil {
		return ""
	}
	comment := lineComment(&doc)
	at := strings.LastIndex(line, comment)
	if comment == "" || at < 0 {
		return ""
	}
	return line[len(strings.TrimRight(line[:at], " \t")):]
}

func lineComment(node *yaml.Node) string {
	if node.LineComment != "" {
		return node.LineComment
	}
	for _, child := range node.Content {
		if comment := lineComment(child); comment != "" {
			return comment
		}
	}
	return ""
}

// writeLine writes written, a key with its value or a list entry, at path of
// the file of lines.
func writeLine(lines []string, path, written string) ([]string, []ProfileEdit, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(strings.Join(lines, "\n")), &doc); err != nil {
		return nil, nil, errors.Wrap(err, "reading the file")
	}
	if len(doc.Content) == 0 {
		return nil, nil, ErrProfileByHand
	}
	// A file with no "spec" key gets one at its end, with written below it.
	if root := doc.Content[0]; path == "spec" && addsSpec(lines, root) {
		// The root begins at its tag, where it has one, and not at its keys.
		first := root.Content[0]
		column := first.Column - 1
		var head, edits []ProfileEdit
		lines, head = insertLine(lines, blockEnd(lines, first.Line-1, column, false), column, path+":")
		lines, edits = insertLine(lines, head[len(head)-1].Line, column+2, written)
		return lines, append(head, edits...), nil
	}
	node, key, ok := writtenNode(doc.Content[0], path)
	if !ok {
		return nil, nil, ErrProfileByHand
	}
	flow := node.Style&yaml.FlowStyle != 0

	if entry, item := strings.CutPrefix(written, "- "); item {
		switch {
		case node.Kind != yaml.SequenceNode:
			return nil, nil, ErrProfileByHand
		case flow:
			return intoFlow(lines, node, entry)
		}
		column := node.Column - 1
		lines, edits := insertLine(lines, blockEnd(lines, node.Line-1, column, true), column, written)
		return lines, edits, nil
	}

	var mapping map[string]any
	if err := yaml.Unmarshal([]byte(written), &mapping); err != nil || len(mapping) != 1 {
		return nil, nil, errors.Errorf("%q is not one key with its value", written)
	}
	var name string
	for k := range mapping {
		name = k
	}
	switch {
	// A key with no value: the line goes below it, further in.
	case node.Kind == yaml.ScalarNode && node.ShortTag() == "!!null":
		lines, edits := insertLine(lines, key.Line, key.Column+1, written)
		return lines, edits, nil
	case node.Kind != yaml.MappingNode:
		return nil, nil, ErrProfileByHand
	}
	if name, value := ownEntry(node, name); name != nil {
		return replaceValue(lines, name, value, written, flow)
	}
	if flow {
		return intoFlow(lines, node, written)
	}
	column := node.Content[0].Column - 1
	lines, edits := insertLine(lines, blockEnd(lines, node.Line-1, column, false), column, written)
	return lines, edits, nil
}

// addsSpec says whether a "spec" key can be added at the end of the file of
// lines: root is a block mapping that has none and merges no keys in, and no
// document marker stands below its first key.
func addsSpec(lines []string, root *yaml.Node) bool {
	if root.Kind != yaml.MappingNode || root.Style&yaml.FlowStyle != 0 {
		return false
	}
	spec, _ := ownEntry(root, "spec")
	merge, _ := ownEntry(root, "<<")
	return spec == nil && merge == nil && !slices.ContainsFunc(lines[root.Content[0].Line:], func(line string) bool {
		return strings.HasPrefix(line, "---") || strings.HasPrefix(line, "...")
	})
}

// writtenNode is the node at path below root, and the key it stands under. It
// fails where the path is not written there itself: through an alias or a merge,
// or in a node that an anchor lets the file use again.
func writtenNode(root *yaml.Node, path string) (node, key *yaml.Node, ok bool) {
	node = root
	for _, part := range strings.Split(path, ".") {
		name, index, indexed := strings.Cut(part, "[")
		if key, node = ownEntry(node, name); key == nil {
			return nil, nil, false
		}
		if indexed {
			i, err := strconv.Atoi(strings.TrimSuffix(index, "]"))
			if err != nil || node.Kind != yaml.SequenceNode || node.Anchor != "" || i < 0 || i >= len(node.Content) {
				return nil, nil, false
			}
			node = node.Content[i]
		}
		if node.Kind == yaml.AliasNode || node.Anchor != "" {
			return nil, nil, false
		}
	}
	return node, key, true
}

// ownEntry is the key and value that mapping writes itself, and nil where it
// does not.
func ownEntry(mapping *yaml.Node, key string) (*yaml.Node, *yaml.Node) {
	if mapping.Kind == yaml.MappingNode {
		for i := 0; i+1 < len(mapping.Content); i += 2 {
			if mapping.Content[i].Value == key {
				return mapping.Content[i], mapping.Content[i+1]
			}
		}
	}
	return nil, nil
}

// replaceValue writes the value of written over value, which stands on one line
// with key. The key stays as the file spells it.
func replaceValue(lines []string, key, value *yaml.Node, written string, inFlow bool) ([]string, []ProfileEdit, error) {
	_, replacement, _ := strings.Cut(written, ":")
	replacement = strings.TrimLeft(replacement, " \t")
	line := lines[key.Line-1]
	start := byteAt(line, key.Column)
	colon := strings.Index(line[start:], ":")
	if colon < 0 || value.Kind == yaml.AliasNode || value.Anchor != "" {
		return nil, nil, ErrProfileByHand
	}
	from := start + colon + 1
	end := from
	if value.Kind == yaml.ScalarNode && value.Value == "" && value.Style == 0 {
		replacement = " " + replacement
	} else {
		for from < len(line) && (line[from] == ' ' || line[from] == '\t') {
			from++
		}
		if value.Line != key.Line || value.Style&(yaml.LiteralStyle|yaml.FoldedStyle) != 0 {
			return nil, nil, ErrProfileByHand
		}
		if end = flowEnd(line, from, inFlow); end < 0 {
			return nil, nil, ErrProfileByHand
		}
	}
	lines[key.Line-1] = line[:from] + replacement + line[end:]
	return lines, []ProfileEdit{{Line: key.Line, Was: line}}, nil
}

// intoFlow adds entry at the end of a "{}" or "[]" that ends on its first line.
func intoFlow(lines []string, node *yaml.Node, entry string) ([]string, []ProfileEdit, error) {
	line := lines[node.Line-1]
	open := byteAt(line, node.Column)
	// The place of a tagged node is that of its tag, not of its bracket.
	if open >= len(line) || line[open] != '{' && line[open] != '[' {
		return nil, nil, ErrProfileByHand
	}
	end := flowEnd(line, open, false)
	if end < 0 {
		return nil, nil, ErrProfileByHand
	}
	inner := strings.Trim(line[open+1:end-1], " \t")
	separator := ", "
	switch {
	case inner == "":
		separator = ""
	case strings.HasSuffix(inner, ","):
		separator = " "
	}
	at := len(strings.TrimRight(line[:end-1], " \t"))
	lines[node.Line-1] = line[:at] + separator + entry + line[at:]
	return lines, []ProfileEdit{{Line: node.Line, Was: line}}, nil
}

// byteAt is the place in line of the column that a YAML node gives, which counts
// characters from 1.
func byteAt(line string, column int) int {
	n := 0
	for i := range line {
		if n++; n == column {
			return i
		}
	}
	return len(line)
}

// flowEnd is the place after the value that starts at start of line, and -1
// where it does not end on that line. A value inside a "{}" or "[]" also ends
// before a ",".
func flowEnd(line string, start int, inFlow bool) int {
	depth := 0
	var quote byte
	// opens says whether a quote here begins a value: one inside a word is a
	// part of it.
	opens := true
	for i := start; i < len(line); i++ {
		c := line[i]
		switch {
		case quote == '"' && c == '\\':
			i++
		case quote == '\'' && c == '\'' && i+1 < len(line) && line[i+1] == '\'':
			i++
		case quote != 0:
			if c == quote {
				if quote = 0; depth == 0 {
					return i + 1
				}
			}
		case (c == '"' || c == '\'') && opens:
			quote = c
		case c == '[' || c == '{':
			depth++
			opens = true
		case c == ']' || c == '}':
			if depth == 0 {
				return len(strings.TrimRight(line[:i], " \t"))
			}
			if depth--; depth == 0 {
				return i + 1
			}
		case c == ',' && depth == 0 && inFlow:
			return len(strings.TrimRight(line[:i], " \t"))
		case c == '#' && i > 0 && (line[i-1] == ' ' || line[i-1] == '\t'):
			if depth > 0 {
				return -1
			}
			return len(strings.TrimRight(line[:i], " \t"))
		case c == ',' || c == ':':
			opens = true
		case c != ' ' && c != '\t':
			opens = false
		}
	}
	if depth > 0 || quote != 0 {
		return -1
	}
	return len(strings.TrimRight(line, " \t\r"))
}

// blockEnd is the place after the last line of the block that starts at line
// from (from 0) with its keys, or with list set its dashes, at column.
// Explanation and "#" lines after it are not part of it.
func blockEnd(lines []string, from, column int, list bool) int {
	last := from
	for i := from + 1; i < len(lines); i++ {
		line := strings.TrimRight(lines[i], " \t\r")
		body := strings.TrimLeft(line, " ")
		if body == "" || body[0] == '#' {
			continue
		}
		at := len(line) - len(body)
		if at < column || list && at == column && body != "-" && !strings.HasPrefix(body, "- ") {
			break
		}
		last = i
	}
	return last + 1
}

// insertLine puts text at column as the line at place at (from 0), with the line
// end of the file.
func insertLine(lines []string, at, column int, text string) ([]string, []ProfileEdit) {
	var end string
	if len(lines) > 1 && strings.HasSuffix(lines[0], "\r") {
		end = "\r"
	}
	line := strings.Repeat(" ", column) + text
	added := ProfileEdit{Line: at + 1, Added: true}
	// After a last line that has no line end, that one gets it instead.
	if at == len(lines) {
		var edits []ProfileEdit
		if end != "" {
			edits = append(edits, ProfileEdit{Line: at, Was: lines[at-1]})
			lines[at-1] += end
		}
		return append(lines, line), append(edits, added)
	}
	return slices.Insert(lines, at, line+end), []ProfileEdit{added}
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
		path := strings.Split(fix.Path, ".")
		var found bool
		if after, found = takenOut(after, path, added); !found {
			return errors.Errorf("the file would not take %q at %s", fix.YAML, fix.Path)
		}
		// A fix with no "#" line may replace the value its key has.
		if mapping, ok := added.(map[string]any); ok && fix.Line == 0 {
			drop(before, path, mapping)
		}
	}
	was, is := emptied(before), emptied(after)
	// A "spec" with nothing in it says what none says: a fix can open one.
	for _, doc := range []any{was, is} {
		if mapping, ok := doc.(map[string]any); ok && mapping["spec"] == nil {
			delete(mapping, "spec")
		}
	}
	if !reflect.DeepEqual(was, is) {
		return errors.New("the file would change in more than what is added")
	}
	return nil
}

// drop removes the keys of added from the mapping at path below node, where
// node has one.
func drop(node any, path []string, added map[string]any) {
	for _, part := range path {
		name, index, indexed := strings.Cut(part, "[")
		mapping, _ := node.(map[string]any)
		node = mapping[name]
		if indexed {
			list, _ := node.([]any)
			i, err := strconv.Atoi(strings.TrimSuffix(index, "]"))
			if err != nil || i < 0 || i >= len(list) {
				return
			}
			node = list[i]
		}
	}
	if mapping, ok := node.(map[string]any); ok {
		for key := range added {
			delete(mapping, key)
		}
	}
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
