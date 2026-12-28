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
// key is a string. A number or boolean value keeps its type. A value with a tag it does not fit is
// left for the decoder to report. It reports whether it changed the tree.
//
// A mapping key is written as plain or quoted text. It refuses a key that is an alias, that has an
// anchor or that has a tag, and two keys of one mapping that read as one text, with the path of the
// mapping and the line of the key. A null key, the merge key `<<` and a key that is a mapping or a
// sequence are left as they are, except that in a mapping that a `<<` merges a null key and the key
// "<<" are refused, because the decode can drop either without a word. It refuses nothing else.
//
// Every read of an authored document in this module calls it: see NewAuthoredDecoder.
func ReadAuthored(n *yaml.Node) (bool, error) {
	changed, refused := readAuthored(n, map[*yaml.Node]bool{})
	if refused != nil {
		return false, refused
	}
	return changed, nil
}

// readAuthored is ReadAuthored below n. merged holds the nodes refuseDropped has read.
func readAuthored(n *yaml.Node, merged map[*yaml.Node]bool) (bool, *refusedKey) {
	changed := false
	// an alias is not followed: the node it names is read where that node stands
	if n.Kind == yaml.ScalarNode && n.ShortTag() == "!!timestamp" && decodes(n) {
		n.Tag, n.Style = "!!str", n.Style&^yaml.TaggedStyle
		changed = true
	}
	if n.Kind == yaml.MappingNode {
		keysChanged, refused := readAuthoredKeys(n, merged)
		if refused != nil {
			return false, refused
		}
		changed = keysChanged
	}
	for i, c := range n.Content {
		childChanged, refused := readAuthored(c, merged)
		if refused != nil {
			refused.under(n, i)
			return false, refused
		}
		changed = changed || childChanged
	}
	return changed, nil
}

// refusedKey is a mapping key that ReadAuthored refuses.
type refusedKey struct {
	// the way to the mapping, from the mapping outwards
	path []string
	line int
	why  string
}

// under adds the step from n to its i'th child to the path.
func (r *refusedKey) under(n *yaml.Node, i int) {
	switch {
	case n.Kind == yaml.SequenceNode:
		r.path = append(r.path, "["+strconv.Itoa(i)+"]")
	case n.Kind == yaml.MappingNode && i%2 == 1:
		r.path = append(r.path, "."+n.Content[i-1].Value)
	}
}

func (r *refusedKey) Error() string {
	var path strings.Builder
	for _, step := range slices.Backward(r.path) {
		path.WriteString(step)
	}
	msg := fmt.Sprintf("line %d: %s", r.line, r.why)
	if path.Len() == 0 {
		return msg
	}
	return strings.TrimPrefix(path.String(), ".") + ": " + msg
}

// asText is what the refusal of a key that is not written as text asks for.
const asText = ": write the key as plain or quoted text"

// readAuthoredKeys refuses a key of the mapping that is not written as text, makes each number,
// boolean or time key a string, and refuses two keys of one text.
func readAuthoredKeys(n *yaml.Node, merged map[*yaml.Node]bool) (bool, *refusedKey) {
	changed := false
	written := map[string]bool{}
	for i := 0; i+1 < len(n.Content); i += 2 {
		key := n.Content[i]
		refuse := func(format string) *refusedKey {
			return &refusedKey{line: key.Line, why: fmt.Sprintf(format, key.Value)}
		}
		switch {
		case key.Kind == yaml.AliasNode:
			return false, refuse("mapping key *%.64s is an alias" + asText)
		case key.Kind != yaml.ScalarNode, key.ShortTag() == "!!null":
			continue
		// yaml.v3 merges at a `<<` scalar with this tag only
		case key.Value == "<<" && key.ShortTag() == "!!merge":
			if refused := refuseDropped(n.Content[i+1], merged); refused != nil {
				return false, refused
			}
			continue
		case key.Anchor != "":
			return false, refuse("mapping key %.64q has an anchor" + asText)
		case key.Style&yaml.TaggedStyle != 0:
			return false, refuse("mapping key %.64q has a tag" + asText)
		}
		if key.ShortTag() != "!!str" {
			key.Tag = "!!str"
			changed = true
		}
		// written alike too: a decode skips some mappings, so it does not see every one
		if written[key.Value] {
			return false, refuse("duplicate mapping key %.64q: two keys read as one text, and one would replace the other")
		}
		written[key.Value] = true
	}
	return changed, nil
}

// refuseDropped refuses a key of a merged mapping that yaml.v3 can drop without a word: a null key,
// which is lost where the keys decode as text, and the text "<<", which is taken for the merge key.
// n is the value of a merge key, so a mapping, an alias of one or a list of those. Here an alias is
// followed, because the mapping it names loses the key where it is merged and keeps it where it
// stands. read holds the nodes already read, which bounds the walk over aliases.
func refuseDropped(n *yaml.Node, read map[*yaml.Node]bool) *refusedKey {
	if read[n] {
		return nil
	}
	read[n] = true
	switch n.Kind {
	case yaml.DocumentNode, yaml.ScalarNode:
		// no mapping to read
	case yaml.AliasNode:
		// a tree built in Go may hold an alias of nothing
		if n.Alias != nil {
			return refuseDropped(n.Alias, read)
		}
	case yaml.SequenceNode:
		for _, c := range n.Content {
			if refused := refuseDropped(c, read); refused != nil {
				return refused
			}
		}
	case yaml.MappingNode:
		for i := 0; i+1 < len(n.Content); i += 2 {
			key := n.Content[i]
			switch {
			case key.Kind != yaml.ScalarNode:
			case key.ShortTag() == "!!null":
				return &refusedKey{line: key.Line, why: "a null key of a merged mapping can be dropped: quote the key to keep it as text"}
			case key.Value != "<<":
			case key.ShortTag() == "!!merge":
				if refused := refuseDropped(n.Content[i+1], read); refused != nil {
					return refused
				}
			default:
				return &refusedKey{line: key.Line, why: `the key "<<" of a merged mapping would be dropped: write the entries out instead of merging them`}
			}
		}
	}
	return nil
}

// decodes reports whether the scalar is a value of its tag.
func decodes(n *yaml.Node) bool {
	var v any
	return n.Decode(&v) == nil
}

// ErrMoreThanOneDocument is the refusal of a second document where one document is read.
var ErrMoreThanOneDocument = stderrors.New("more than one document")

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
// returns io.EOF at the end of the stream. After an unknown field, a type error or a refused
// key, the next call reads the next document; after a syntax error or an unknown anchor, do not
// call it again.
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

// End reads what is left of the stream, for a caller that reads one document. An empty or null
// document passes. Any other is refused with ErrMoreThanOneDocument and its line, and what does not
// parse is its YAML error. Do not call Decode after End.
func (d *AuthoredDecoder) End() error {
	for {
		var doc yaml.Node
		if err := d.nodes.Decode(&doc); stderrors.Is(err, io.EOF) {
			return nil
		} else if err != nil {
			return errors.Wrap(err, "reading the document")
		}
		if len(doc.Content) == 0 {
			continue
		}
		// a `!!null` tag written over a text is not an empty document
		if n := doc.Content[0]; n.Kind != yaml.ScalarNode || n.ShortTag() != "!!null" || !decodes(n) {
			return errors.Errorf("line %d: %w: one is read, so remove this one or put it in a file of its own", n.Line, ErrMoreThanOneDocument)
		}
	}
}

// decodeOne decodes the one document of data into v.
func decodeOne(data []byte, v any) error {
	dec := NewAuthoredDecoder(data)
	if err := dec.Decode(v); err != nil {
		return err
	}
	return dec.End()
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

// DecodeAuthored decodes the one document of data as an AuthoredDecoder does, and refuses a second
// one as End does. Data with no document leaves v as it is.
func DecodeAuthored(data []byte, v any) error {
	if err := decodeOne(data, v); !stderrors.Is(err, io.EOF) {
		return err
	}
	return nil
}
