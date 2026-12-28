package kurel

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"maps"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/go-kure/launcher/pkg/errors"
)

// digest is the content digest of a package (docs/kurel/design.md §9 item 7):
// the hash of one line per package document and per data file, the lines sorted.
// No name or path holds a control character, so no line reads as two, and a space
// in a path does no harm: the hash at the end of a line has a fixed length.
func digest(documents []packageDocument, files map[string][]byte) (string, error) {
	lines := make([]string, 0, len(documents)+len(files))
	for _, d := range documents {
		var b bytes.Buffer
		if err := writeCanonical(&b, hashedContent(d)); err != nil {
			return "", errors.Wrapf(err, "digest of %s %q", d.kind, d.name)
		}
		lines = append(lines, "doc "+d.kind+" "+d.name+" "+sha256Hex(b.Bytes())+"\n")
	}
	for name, content := range files {
		lines = append(lines, "file "+name+" "+sha256Hex(content)+"\n")
	}
	slices.Sort(lines)
	return "sha256:" + sha256Hex([]byte(strings.Join(lines, ""))), nil
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// hashedContent is the content of d as the digest reads it: without the path
// annotation and, for the Package, without its inline files, which have lines of
// their own.
func hashedContent(d packageDocument) *yaml.Node {
	content := pruned(d.node.Content[0], "metadata", "annotations", pathAnnotation)
	if d.kind == PackageKind {
		content = pruned(content, "spec", "files")
	}
	return content
}

// pruned returns the mapping n without the entry at the path of keys. A key on
// the way whose value is then an empty mapping, or is null, is left out, so that
// a document that held only what is removed equals one that never did. Null
// counts because packing adds spec.files to a bare `spec:`, and a path
// annotation to a bare `annotations:`. n is not changed.
func pruned(n *yaml.Node, path ...string) *yaml.Node {
	if n.Kind != yaml.MappingNode {
		return n
	}
	out := *n
	out.Content = nil
	for i := 0; i+1 < len(n.Content); i += 2 {
		k, v := n.Content[i], n.Content[i+1]
		if len(path) > 0 && k.Value == path[0] {
			if len(path) == 1 {
				continue
			}
			v = pruned(v, path[1:]...)
			if v.ShortTag() == "!!null" || v.Kind == yaml.MappingNode && len(v.Content) == 0 {
				continue
			}
		}
		out.Content = append(out.Content, k, v)
	}
	return &out
}

// writeCanonical writes n as compact JSON with sorted keys, except that a number,
// a boolean or a date stands as writeScalar writes it. n is the content of a
// package document, so checkValues has passed it: its keys are strings, each
// once, and it holds no alias.
func writeCanonical(b *bytes.Buffer, n *yaml.Node) error {
	switch n.Kind {
	case yaml.MappingNode:
		values := make(map[string]*yaml.Node, len(n.Content)/2)
		for i := 0; i+1 < len(n.Content); i += 2 {
			values[n.Content[i].Value] = n.Content[i+1]
		}
		b.WriteByte('{')
		for i, key := range slices.Sorted(maps.Keys(values)) {
			if i > 0 {
				b.WriteByte(',')
			}
			if err := writeJSON(b, key); err != nil {
				return err
			}
			b.WriteByte(':')
			if err := writeCanonical(b, values[key]); err != nil {
				return err
			}
		}
		b.WriteByte('}')
	case yaml.SequenceNode:
		b.WriteByte('[')
		for i, child := range n.Content {
			if i > 0 {
				b.WriteByte(',')
			}
			if err := writeCanonical(b, child); err != nil {
				return err
			}
		}
		b.WriteByte(']')
	default:
		return writeScalar(b, n)
	}
	return nil
}

// writeScalar writes a string as a JSON string and a null as null. Any other
// scalar is its YAML type and its text as written, "!!float 1.50": a string field
// keeps that text and a number field does not, so 1.5 and 1.50 are two contents.
// The three forms start differently, so none reads as another.
func writeScalar(b *bytes.Buffer, n *yaml.Node) error {
	switch tag := n.ShortTag(); tag {
	// A plain `<<` as a value is the string, although yaml.v3 tags it !!merge.
	case "!!str", "!!merge":
		return writeJSON(b, n.Value)
	case "!!null":
		b.WriteString("null")
	default:
		b.WriteString(tag + " " + n.Value)
	}
	return nil
}

func writeJSON(b *bytes.Buffer, text string) error {
	enc := json.NewEncoder(b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(text); err != nil {
		return errors.Wrap(err, "writing JSON")
	}
	b.Truncate(b.Len() - 1) // Encode ends with a newline
	return nil
}
