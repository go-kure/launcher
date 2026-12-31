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
	"unicode/utf8"

	"go.yaml.in/yaml/v3"

	"github.com/go-kure/launcher/pkg/errors"
)

// YAML types an unquoted date as a time and an unquoted number or boolean key as no string. In a
// document an author writes both are the text written: a time prints with the zone of the machine,
// and a key that is no string is not found by its text.

// ReadAuthored makes the node tree of an authored document hold what its author wrote, before it is
// decoded: an unquoted date or time is a string, as a value and as a key, and a number or boolean
// key is a string. A number or boolean value keeps its type. A value with a tag it does not fit is
// left for the decoder to report, a !!binary value that is not base64 among them, to which
// AuthoredDecoder.Decode gives a path and a line. It reports whether it changed the tree.
//
// A mapping key is written as plain or quoted text. It refuses a key that is null, that is an alias,
// that has an anchor or that has a tag, and two keys of one mapping that read as one text, with the
// path of the mapping and the line of the key. A null key is refused because the decode can drop it
// with its value without a word, and so is the key "<<" of a mapping that a `<<` merges. The merge
// key `<<` and a key that is a mapping or a sequence are left as they are.
//
// It also refuses a !!binary value that is not UTF-8 text, with its path and line and without the
// value: the steps that go through JSON would replace its bytes. It refuses nothing else. This
// check follows no alias, so it reads what an alias names only where n holds the anchor too.
//
// yaml.v3 cannot decode a key that is a list or a mapping in a mapping that has a merge key or that
// one merges, and its error names no line. ReadAuthored does not refuse it, so its caller does
// before it decodes; AuthoredDecoder.Decode refuses it itself.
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
	if n.Kind == yaml.ScalarNode && n.ShortTag() == "!!binary" && !holdsText(n) {
		return false, &refusedKey{line: n.Line, why: notText}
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

// notText is the refusal of bytes that are no text. It names no value.
const notText = "a !!binary value that is not UTF-8 text is not allowed: " +
	"give bytes in base64 under a secret's data or a configmap's binaryData"

// holdsText reports whether a !!binary scalar is UTF-8 text. One that does not
// decode is not judged here: see refuseBadBinary.
func holdsText(n *yaml.Node) bool {
	var s string
	return n.Decode(&s) != nil || utf8.ValidString(s)
}

// notBase64 is the refusal of a !!binary scalar that does not decode. It names no value.
const notBase64 = "a !!binary value that is not base64 is not allowed"

// refuseBadBinary finds, below n, the first !!binary scalar that the YAML library cannot decode,
// for a document whose decode failed on one: the library's own error names no line. The library is
// the judge, by its decode of the node. An alias is not followed: the node it names stands before
// it.
func refuseBadBinary(n *yaml.Node) *refusedKey {
	if n.Kind == yaml.ScalarNode && n.ShortTag() == "!!binary" && !decodes(n) {
		return &refusedKey{line: n.Line, why: notBase64}
	}
	for i, c := range n.Content {
		if refused := refuseBadBinary(c); refused != nil {
			refused.under(n, i)
			return refused
		}
	}
	return nil
}

// refusedKey is a mapping key or a value that ReadAuthored or the readers of bytes refuse.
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

// Line is the line of the key in the input.
func (r *refusedKey) Line() int { return r.line }

// asText is what the refusal of a key that is not written as text asks for.
const asText = ": write the key as plain or quoted text"

// nullKey is the refusal of a key that is null.
const nullKey = "a mapping key is null: quote it to keep it as text, or remove the entry"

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
		case key.Kind != yaml.ScalarNode:
			continue
		case key.ShortTag() == "!!null":
			return false, &refusedKey{line: key.Line, why: nullKey}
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
// followed: the mapping it names loses the text "<<" where it is merged and keeps it where it stands,
// and it may stand outside the tree that is read. read holds the nodes already read, which bounds
// the walk over aliases.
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
				return &refusedKey{line: key.Line, why: nullKey}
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
// The nodes are read first, to refuse what the checks of a document cannot see and what a decode
// into a value reports without a line: see refuseEarlierAliases and refuseUnhashableKeys. The decode
// into v then reads the bytes, so that an unknown field and a type error are reported as ever:
// yaml.v3 refuses no unknown field when it decodes a node. Where that decode fails on a !!binary
// value that is not base64, the nodes give its place: see refuseBadBinary.
//
// A type error, an unknown field and a refused key give their line: errors.As finds them as
// interface{ Line() int }.
func (d *AuthoredDecoder) Decode(v any) error {
	return withLine(d.decode(v))
}

// typeError is a type error of the YAML library with the line of its first entry.
type typeError struct {
	err  error
	line int
}

func (e *typeError) Error() string { return e.err.Error() }

func (e *typeError) Unwrap() error { return e.err }

// Line is the line of the error in the input.
func (e *typeError) Line() int { return e.line }

// withLine gives a type error of the YAML library the Line method that a refused key has, so that a
// caller reads the line of either without knowing the library. Any other error stays as it is, and
// so does a type error that names no line, such as one from a caller's own UnmarshalYAML.
func withLine(err error) error {
	var typed *yaml.TypeError
	if !stderrors.As(err, &typed) || len(typed.Errors) == 0 {
		return err
	}
	line := extractYAMLLine(typed.Errors[0])
	if line == 0 {
		return err
	}
	return &typeError{err: err, line: line}
}

// decode is Decode without the line of a type error.
func (d *AuthoredDecoder) decode(v any) error {
	var doc yaml.Node
	nodeErr := d.nodes.Decode(&doc)
	if nodeErr == nil {
		refused := refuseEarlierAliases(&doc, map[*yaml.Node]bool{})
		if refused == nil {
			refused = refuseUnhashableKeys(&doc, map[*yaml.Node]bool{})
		}
		if refused != nil {
			var passed yaml.Node // the other stream passes over the document too
			if err := d.strict.Decode(&passed); err != nil {
				return err // as it is, as below
			}
			return refused
		}
	}
	// read whatever the node decode says, so that both stay at one document
	err := d.strict.Decode(v)
	if err != nil {
		if nodeErr == nil {
			err = placeBadBinary(&doc, err)
		}
		return err // else as it is: the callers read io.EOF and the YAML errors
	}
	if nodeErr != nil {
		return errors.Wrap(nodeErr, "reading the document")
	}
	return decodeAuthoredNode(&doc, v)
}

// refuseEarlierAliases refuses an alias below n that names a node of an earlier document. YAML
// gives an anchor one document, but yaml.v3 keeps the anchors for the whole stream, so the checks
// of this document would not see what such an alias brings in. own holds the nodes of the document
// read so far: an anchor stands before its aliases.
func refuseEarlierAliases(n *yaml.Node, own map[*yaml.Node]bool) error {
	own[n] = true
	if n.Kind == yaml.AliasNode && !own[n.Alias] {
		return errors.Errorf("line %d: the alias *%.64s names an anchor of an earlier document: define the anchor in this document, or write the value out", n.Line, n.Value)
	}
	for _, c := range n.Content {
		if err := refuseEarlierAliases(c, own); err != nil {
			return err
		}
	}
	return nil
}

// refuseUnhashableKeys refuses, below n, a key that is a list or a mapping in a mapping that has a
// merge key or that such a key merges. yaml.v3 puts those keys in a Go map of its own to merge,
// and its error for one that cannot be a map key names no line. read holds the mappings already
// read, which bounds the work over aliases.
func refuseUnhashableKeys(n *yaml.Node, read map[*yaml.Node]bool) error {
	for i := 0; n.Kind == yaml.MappingNode && i+1 < len(n.Content); i += 2 {
		if !isMergeKey(n.Content[i]) {
			continue
		}
		merged := []*yaml.Node{n.Content[i+1]}
		if merged[0].Kind == yaml.SequenceNode {
			merged = merged[0].Content
		}
		for _, m := range append([]*yaml.Node{n}, merged...) {
			if m.Kind == yaml.AliasNode {
				m = m.Alias
			}
			if err := refuseListKeys(m, read); err != nil {
				return err
			}
		}
	}
	for _, c := range n.Content {
		if err := refuseUnhashableKeys(c, read); err != nil {
			return err
		}
	}
	return nil
}

// refuseListKeys refuses a key of the mapping n that is a list or a mapping, or an alias of one. n
// may be nil, or no mapping.
func refuseListKeys(n *yaml.Node, read map[*yaml.Node]bool) error {
	if n == nil || n.Kind != yaml.MappingNode || read[n] {
		return nil
	}
	read[n] = true
	for i := 0; i+1 < len(n.Content); i += 2 {
		key := n.Content[i]
		named := key
		if key.Kind == yaml.AliasNode && key.Alias != nil {
			named = key.Alias
		}
		if named.Kind == yaml.SequenceNode || named.Kind == yaml.MappingNode {
			return &refusedKey{line: key.Line, why: "a key that is a list or a mapping cannot be read beside a merge key \"<<\"" + asText}
		}
	}
	return nil
}

// isMergeKey reports whether yaml.v3 merges at this key.
func isMergeKey(key *yaml.Node) bool {
	return key.Kind == yaml.ScalarNode && key.Value == "<<" &&
		(key.Tag == "" || key.Tag == "!" || key.ShortTag() == "!!merge")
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
	// a YAML error, as from the first decode
	return placeBadBinary(doc, doc.Decode(v))
}

// placeBadBinary returns err, an error of decoding doc, or, where err is yaml.v3's for a !!binary
// value that is not base64, the refusal with that value's place: the library names no line. The
// place is looked for only after a failed decode, because a decode skips some values, such as one a
// merge brings in for a key written beside it.
func placeBadBinary(doc *yaml.Node, err error) error {
	// the whole text: another error can quote it, as for an unknown field of that name
	if err != nil && err.Error() == "yaml: !!binary value contains invalid base64 data" {
		if refused := refuseBadBinary(doc); refused != nil {
			return refused
		}
	}
	return err
}

// DecodeAuthored decodes the one document of data as an AuthoredDecoder does, and refuses a second
// one as End does. Data with no document leaves v as it is.
func DecodeAuthored(data []byte, v any) error {
	if err := decodeOne(data, v); !stderrors.Is(err, io.EOF) {
		return err
	}
	return nil
}
