package kurel

import (
	stderrors "errors"
	"fmt"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/internal/register"
	"github.com/go-kure/launcher/pkg/oam/definition"
	"github.com/go-kure/launcher/pkg/oam/model"
)

// This file says where in a file an error of a package stands. A line is named
// only where it is known: an error names no line rather than a wrong one.

// placedError is err worded with the file, and the line, it is about.
type placedError struct {
	text string
	err  error
}

func (e *placedError) Error() string { return e.text }

func (e *placedError) Unwrap() error { return e.err }

// inFile words msg as a refusal at line of file, where 0 is a line not known.
func inFile(file string, line int, msg string) string {
	if line > 0 {
		return fmt.Sprintf("%s: line %d: %s", file, line, msg)
	}
	return file + ": " + msg
}

// fieldErrorf refuses the field at path.
func fieldErrorf(path, format string, args ...any) error {
	return &model.FieldError{Path: path, Err: errors.Errorf("%s: %s", path, fmt.Sprintf(format, args...))}
}

// placed returns err, a refusal of a field of the Package document of p, with
// its file and line. Any other error it returns as it is.
func (p *Package) placed(err error) error {
	var fe *model.FieldError
	if !stderrors.As(err, &fe) {
		return err
	}
	for _, d := range p.documents {
		if d.kind == PackageKind {
			return &placedError{text: inFile(d.path, lineOfField(d.node.Content[0], fe.Path), err.Error()), err: err}
		}
	}
	return err
}

// readDocument is a Model, Trait or ComponentDefinition document: the copy of it
// that its loader reads, and the node tree the copy is written from. That tree has
// the lines of the file.
type readDocument struct {
	written *yaml.Node
	data    []byte
}

// documentNames gives each document of docs the name its errors use: its file,
// with its kind and name where the file holds more than one such document. No two
// documents get one name, since an error is placed by it: where the kind and name
// do not tell them apart, the line the document starts at does.
func documentNames(docs []packageDocument) []string {
	taken := map[string]bool{}
	in := map[string]int{}
	for _, d := range docs {
		if d.kind == model.Kind || d.kind == model.TraitKind || d.kind == definition.Kind {
			in[d.path]++
		}
	}
	names := make([]string, len(docs))
	for i, d := range docs {
		names[i] = d.path
		if in[d.path] > 1 {
			names[i] = fmt.Sprintf("%s (%s %s)", d.path, d.kind, d.name)
			if d.name == "" || taken[names[i]] {
				names[i] = fmt.Sprintf("%s (%s at line %d)", d.path, d.kind, d.line)
			}
			taken[names[i]] = true
		}
	}
	return names
}

// placedDocument returns a refusal of register about one of the documents in
// read with its file and line. Any other error it returns as it is.
func placedDocument(read map[string]readDocument, err error) error {
	var de *register.DocumentError
	if !stderrors.As(err, &de) {
		return err
	}
	d, ok := read[de.Name]
	if !ok {
		return err
	}
	file := de.Name + de.Note
	var typeErr *yaml.TypeError
	if stderrors.As(de.Err, &typeErr) {
		return &placedError{text: typeErrors(file, d, typeErr), err: err}
	}
	line, msg := 0, de.Err.Error()
	var fe *model.FieldError
	if stderrors.As(de.Err, &fe) {
		line = lineOfField(d.written, fe.Path)
		if fe.Line > 0 {
			// The line of the copy, which is not a line of the file.
			msg = strings.Replace(msg, fmt.Sprintf("line %d: ", fe.Line), "", 1)
		}
	}
	return &placedError{text: inFile(file, line, msg), err: err}
}

// placedParse returns the refusal err of definition.Parse with the lines of the
// file in place of those of the copy. Only a YAML type error names a line.
func placedParse(name string, d readDocument, err error) error {
	var typeErr *yaml.TypeError
	if !stderrors.As(err, &typeErr) {
		return err
	}
	return &placedError{text: typeErrors(name, d, typeErr), err: err}
}

// typeErrors words the entries of a YAML type error of the copy of d, each with
// the line of file it is about.
func typeErrors(file string, d readDocument, typeErr *yaml.TypeError) string {
	var copied yaml.Node
	parsed := yaml.Unmarshal(d.data, &copied) == nil && len(copied.Content) == 1
	entries := make([]string, len(typeErr.Errors))
	lines := make([]int, len(typeErr.Errors))
	for i, entry := range typeErr.Errors {
		entries[i] = entry
		var at int
		if _, err := fmt.Sscanf(entry, "line %d:", &at); err != nil {
			continue
		}
		_, entries[i], _ = strings.Cut(entry, ": ")
		if parsed {
			lines[i] = fileLine(copied.Content[0], d.written, at)
		}
	}
	if len(entries) == 1 {
		return inFile(file, lines[0], entries[0])
	}
	for i := range entries {
		if lines[i] > 0 {
			entries[i] = fmt.Sprintf("line %d: %s", lines[i], entries[i])
		}
	}
	return file + ": yaml: unmarshal errors:\n  " + strings.Join(entries, "\n  ")
}

// fileLine returns the line of the file that line at of copied stands for, written
// being the tree copied is written from. It is 0 where the nodes of that line stand
// on more than one line of the file, or the two trees do not walk in step.
func fileLine(copied, written *yaml.Node, at int) int {
	line, one := 0, true
	var walk func(c, w *yaml.Node) bool
	walk = func(c, w *yaml.Node) bool {
		if c.Kind != w.Kind || len(c.Content) != len(w.Content) {
			return false
		}
		if c.Line == at {
			one = one && (line == 0 || line == w.Line)
			line = w.Line
		}
		for i := range c.Content {
			if !walk(c.Content[i], w.Content[i]) {
				return false
			}
		}
		return true
	}
	if !walk(copied, written) || !one {
		return 0
	}
	return line
}

// lineOfField returns the line of the field of the document content doc at path,
// as "spec.components[0].properties.image": that of its key, or of the list
// item. A last key that is not written has the line of what holds it. It is 0
// where the path names no one line. A key may hold a dot, so every reading of
// the path is followed, and all that lead somewhere must agree.
func lineOfField(doc *yaml.Node, path string) int {
	found := map[int]bool{}
	var walk func(n *yaml.Node, line int, rest string)
	walk = func(n *yaml.Node, line int, rest string) {
		if rest == "" {
			found[line] = true
			return
		}
		switch n.Kind {
		case yaml.MappingNode:
			written := false
			for i := 0; i+1 < len(n.Content); i += 2 {
				key := n.Content[i]
				tail, ok := strings.CutPrefix(rest, key.Value)
				if !ok || tail != "" && tail[0] != '.' && tail[0] != '[' {
					continue
				}
				written = true
				walk(n.Content[i+1], key.Line, strings.TrimPrefix(tail, "."))
			}
			if !written && !strings.ContainsAny(rest, ".[") {
				found[line] = true
			}
		case yaml.SequenceNode:
			index, tail, ok := strings.Cut(strings.TrimPrefix(rest, "["), "]")
			i, err := strconv.Atoi(index)
			if rest[0] != '[' || !ok || err != nil || i < 0 || i >= len(n.Content) {
				return
			}
			walk(n.Content[i], n.Content[i].Line, strings.TrimPrefix(tail, "."))
		case yaml.DocumentNode, yaml.ScalarNode, yaml.AliasNode:
			// A path goes no further here.
		}
	}
	walk(doc, 0, path)
	if len(found) != 1 {
		return 0
	}
	for line := range found {
		return line
	}
	return 0
}
