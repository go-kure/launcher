package oam

import (
	"bytes"

	"gopkg.in/yaml.v3"

	"github.com/go-kure/launcher/pkg/errors"
)

// CheckMapKeys refuses a map key that YAML reads as a timestamp, such as an unquoted 2026-01-01,
// in any document of data, and gives the line of the key. A time written with a numeric offset that
// is the machine's is read in the machine's zone: whether two spellings of one time are one key can
// depend on the machine, and as text such a key holds the name of the zone. So a package would not
// build the same everywhere. The check reads the node tree, before any decode can drop one of two
// keys.
//
// The parse functions of an Application call it, as does the model loader. Data that is no YAML
// passes, for the decode that follows to report.
func CheckMapKeys(data []byte) (int, error) {
	dec := yaml.NewDecoder(bytes.NewReader(data))
	// the loop ends at the end of the stream, or where the data is no YAML
	for doc := new(yaml.Node); dec.Decode(doc) == nil; doc = new(yaml.Node) {
		if key := timestampKey(doc); key != nil {
			return key.Line, timestampKeyError(key.Value)
		}
	}
	return 0, nil
}

// timestampKeyError is the refusal of a time as a map key.
func timestampKeyError(key string) error {
	return errors.Errorf("map key %.64q is a timestamp: write the key as a quoted string, without a !!timestamp tag", key)
}

// timestampKey returns the first map key of the tree that is a timestamp, or nil. An alias is read
// where it is a key; the keys of the node it names are read where that node stands.
func timestampKey(n *yaml.Node) *yaml.Node {
	for i, c := range n.Content {
		if n.Kind == yaml.MappingNode && i%2 == 0 {
			key := c
			if key.Kind == yaml.AliasNode && key.Alias != nil {
				key = key.Alias
			}
			if key.Kind == yaml.ScalarNode && key.ShortTag() == "!!timestamp" {
				// the line of the place in the mapping, which for an alias is not that of its target
				return &yaml.Node{Line: c.Line, Value: key.Value}
			}
		}
		if found := timestampKey(c); found != nil {
			return found
		}
	}
	return nil
}
