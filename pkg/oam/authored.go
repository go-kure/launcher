package oam

import (
	"bytes"
	stderrors "errors"
	"fmt"
	"io"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/go-kure/launcher/pkg/errors"
)

// YAML types an unquoted date as a time and an unquoted number or boolean key as no string. In a
// document an author writes both are the text written: a time prints with the zone of the machine,
// and a key that is no string is not found by its text.

// ReadAuthored makes the node tree of an authored document hold what its author wrote, before it is
// decoded: an unquoted date or time is a string, as a value and as a key, and a number or boolean
// key is a string. A number or boolean value keeps its type. Null keys and merge keys are left as
// they are, and so is a value with a tag it does not fit, for the decoder to report. It reports
// whether it changed the tree. It refuses two keys of one mapping that read as one text, of which a
// decode would silently keep one, with the path of the mapping and the line of the second. Two keys
// written alike, with one tag, it leaves to the decoder, which refuses them. It refuses nothing
// else.
//
// Every read of an authored document in this module calls it: see NewAuthoredDecoder.
func ReadAuthored(n *yaml.Node) (bool, error) {
	changed, dup := readAuthored(n, map[*yaml.Node]bool{})
	if dup != nil {
		return false, dup
	}
	return changed, nil
}

// readAuthored reads the tree under n. replaced holds the anchored keys that a string took the place
// of: an alias of one still means the value the key was.
func readAuthored(n *yaml.Node, replaced map[*yaml.Node]bool) (bool, *duplicateKey) {
	changed := false
	// an alias is not followed: the node it names is read where that node stands
	if n.Kind == yaml.ScalarNode && n.ShortTag() == "!!timestamp" && decodes(n) {
		n.Tag, n.Style = "!!str", n.Style&^yaml.TaggedStyle
		changed = true
	}
	if n.Kind == yaml.MappingNode {
		keysChanged, dup := readAuthoredKeys(n, replaced)
		if dup != nil {
			return false, dup
		}
		changed = keysChanged
	}
	for i, c := range n.Content {
		// the node it names is no longer in the tree, so the tree could not be written out
		if c.Kind == yaml.AliasNode && replaced[c.Alias] {
			value := *c.Alias
			value.Anchor, value.Line, value.Column = "", c.Line, c.Column
			n.Content[i] = &value
			changed = true
			continue
		}
		childChanged, dup := readAuthored(c, replaced)
		if dup != nil {
			dup.under(n, i)
			return false, dup
		}
		changed = changed || childChanged
	}
	return changed, nil
}

// duplicateKey is two keys of one mapping that read as one text.
type duplicateKey struct {
	// the way to the mapping, from the mapping outwards
	path []string
	line int
	key  string
}

// under adds the step from n to its i'th child to the path.
func (d *duplicateKey) under(n *yaml.Node, i int) {
	switch {
	case n.Kind == yaml.SequenceNode:
		d.path = append(d.path, "["+strconv.Itoa(i)+"]")
	case n.Kind == yaml.MappingNode && i%2 == 1:
		d.path = append(d.path, "."+keyText(n.Content[i-1]))
	}
}

func (d *duplicateKey) Error() string {
	var path strings.Builder
	for _, step := range slices.Backward(d.path) {
		path.WriteString(step)
	}
	msg := fmt.Sprintf("line %d: duplicate mapping key %.64q: two keys read as one text, and one would replace the other", d.line, d.key)
	if path.Len() == 0 {
		return msg
	}
	return strings.TrimPrefix(path.String(), ".") + ": " + msg
}

// keyText is the text a key is read as.
func keyText(key *yaml.Node) string {
	if key.Kind == yaml.AliasNode && key.Alias != nil {
		key = key.Alias
	}
	var decoded string
	if key.ShortTag() == "!!binary" && key.Decode(&decoded) == nil {
		return decoded
	}
	return key.Value
}

// writtenKey is a key as its author wrote it.
type writtenKey struct {
	kind       yaml.Kind
	tag, value string
}

// readAuthoredKeys makes each number, boolean or time key of the mapping a string.
func readAuthoredKeys(n *yaml.Node, replaced map[*yaml.Node]bool) (bool, *duplicateKey) {
	changed := false
	// the key each text was first written with
	written := map[string]writtenKey{}
	for i := 0; i+1 < len(n.Content); i += 2 {
		key := n.Content[i]
		target := key
		if key.Kind == yaml.AliasNode && key.Alias != nil {
			target = key.Alias
		}
		if target.Kind != yaml.ScalarNode {
			continue
		}
		text := keyText(target)
		// before the key is changed
		as := writtenKey{kind: key.Kind, tag: target.ShortTag(), value: key.Value}
		// a key under any other tag, as `!local a`, reads as its text and takes part
		switch as.tag {
		case "!!null", "!!merge":
			continue
		case "!!binary":
			var decoded string
			if target.Decode(&decoded) != nil {
				continue
			}
		case "!!timestamp":
			if !decodes(target) {
				continue
			}
			// in place: a date is its text also where an alias reads this key as a value
			target.Tag, target.Style = "!!str", target.Style&^yaml.TaggedStyle
			changed = true
		case "!!int", "!!float", "!!bool":
			if !decodes(target) {
				continue
			}
			// a copy: a value that shares the node through an alias keeps its type
			str := *target
			str.Tag, str.Style, str.Anchor = "!!str", 0, ""
			str.Line, str.Column = key.Line, key.Column
			n.Content[i] = &str
			changed = true
			if key.Kind == yaml.ScalarNode && key.Anchor != "" {
				replaced[key] = true
			}
		}
		// two keys written alike are the decoder's to refuse
		if first, ok := written[text]; ok && first != as {
			return false, &duplicateKey{line: key.Line, key: text}
		}
		written[text] = as
	}
	return changed, nil
}

// decodes reports whether the scalar is a value of its tag.
func decodes(n *yaml.Node) bool {
	var v any
	return n.Decode(&v) == nil
}

// AuthoredDecoder decodes the documents of a stream an author wrote, strictly: an unknown field is
// refused. Each document is read by ReadAuthored.
type AuthoredDecoder struct {
	strict, nodes *yaml.Decoder
}

// NewAuthoredDecoder returns a decoder of the documents of data.
func NewAuthoredDecoder(data []byte) *AuthoredDecoder {
	strict := yaml.NewDecoder(bytes.NewReader(data))
	strict.KnownFields(true)
	return &AuthoredDecoder{strict: strict, nodes: yaml.NewDecoder(bytes.NewReader(data))}
}

// Decode decodes the next document into v, which must be a pointer to a zero value: where the
// document holds a date or a key that is no string, v is set to zero and decoded a second time. It
// returns io.EOF at the end of the stream. After a document it refuses for what it holds, the next
// call reads the next document.
//
// The first decode reads the bytes, so that an unknown field and a type error are reported as ever:
// yaml.v3 refuses no unknown field when it decodes a node.
func (d *AuthoredDecoder) Decode(v any) error {
	err := d.strict.Decode(v)
	// read whatever the first decode says, so that both stay at one document
	var doc yaml.Node
	nodeErr := d.nodes.Decode(&doc)
	if err != nil {
		return err // as it is: the callers read io.EOF and the YAML errors
	}
	if nodeErr != nil {
		return errors.Wrap(nodeErr, "reading the document")
	}
	return decodeAuthoredNode(&doc, v)
}

// Skip passes over the next document of the stream.
func (d *AuthoredDecoder) Skip() error {
	var strict, nodes yaml.Node
	err := d.strict.Decode(&strict)
	nodeErr := d.nodes.Decode(&nodes)
	if err != nil {
		return err // as it is, as from Decode
	}
	return nodeErr //nolint:wrapcheck // the same stream, read a second time
}

// decodeAuthoredNode decodes the document a second time into v where ReadAuthored changes it.
func decodeAuthoredNode(doc *yaml.Node, v any) error {
	changed, err := ReadAuthored(doc)
	if err != nil || !changed {
		return err
	}
	reflect.ValueOf(v).Elem().SetZero()
	return doc.Decode(v) // a YAML error, as from the first decode
}

// DecodeAuthored decodes the first document of data as an AuthoredDecoder does. Data with no
// document leaves v as it is.
func DecodeAuthored(data []byte, v any) error {
	if err := NewAuthoredDecoder(data).Decode(v); !stderrors.Is(err, io.EOF) {
		return err
	}
	return nil
}
