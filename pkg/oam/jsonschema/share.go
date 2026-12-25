package jsonschema

import (
	"encoding/json"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/go-kure/launcher/pkg/errors"
)

const defsPrefix = "#/$defs/"

// Share returns a document that says what document says and holds repeated parts
// once, under "$defs", with a "$ref" of the form "#/$defs/<name>" at each place.
// A name is made of letters, digits, ".", "_" and "-", and nothing stands beside
// a "$ref" that Share writes. It writes one only as a value of "properties", as
// "items" or as "additionalProperties": what stands under "allOf", "anyOf",
// "oneOf", "not", "if", "then" or "else" stays inline.
//
// A part moves where it stands at least twice in what is written and an estimate
// says that holding it once is shorter. The estimate takes the part written out
// in full, and its name before any suffix, so it can be some bytes off either
// way. The result as a whole is never longer than document.
//
// Give it a finished document, with every key the caller adds: two parts are
// equal where their JSON is, every key counting. document is not changed, and
// the result is new maps and lists, as JSON reads them. A document that already
// holds "$ref", "$defs" or "$dynamicRef", or "$id" below its root, is an error.
// Share looks for these at the root and in every schema under the keywords named
// above; what stands under any other keyword is copied unread.
func Share(document map[string]any) (map[string]any, error) {
	root, err := ownCopy(document)
	if err != nil {
		return nil, err
	}
	before, err := json.Marshal(root)
	if err != nil {
		return nil, errors.Wrap(err, "document")
	}

	p := &parts{ids: map[string]int{}}
	top, err := p.add(root, "root", true)
	if err != nil {
		return nil, err
	}
	p.choose(top)
	out := p.write(top)
	defs := map[string]any{}
	for id, part := range p.all {
		if part.def != "" {
			defs[part.def] = p.write(id)
		}
	}
	if len(defs) > 0 {
		out["$defs"] = defs
	}

	// choose only estimates what a part saves, so a small document can come out
	// longer.
	after, err := json.Marshal(out)
	if err != nil {
		return nil, errors.Wrap(err, "shared document")
	}
	if len(after) >= len(before) {
		return ownCopy(document)
	}
	return out, nil
}

// ownCopy returns document as JSON reads it back, in new maps and lists.
func ownCopy(document map[string]any) (map[string]any, error) {
	value, err := plain(document)
	if err != nil {
		return nil, errors.Wrap(err, "document")
	}
	out, ok := value.(map[string]any)
	if !ok {
		return nil, errors.New("no document")
	}
	return out, nil
}

// parts holds each distinct schema of a document once. A part's id is higher
// than the ids of the parts in it.
type parts struct {
	ids map[string]int // by the part's node as JSON
	all []part
}

type part struct {
	node map[string]any // each schema a reference may replace is {"$ref": id}
	held []int          // the ids in node
	size int            // bytes of the part written out in full
	name string         // the property it first stands under
	def  string         // its name under "$defs"; "" where it stays inline
}

// add returns the id of node, which it changes into the part's node.
func (p *parts) add(node map[string]any, name string, root bool) (int, error) {
	if err := refuse(node, name, root); err != nil {
		return 0, err
	}
	var held []int
	grown := 0
	err := eachSchema(node, name, func(child map[string]any, name string, refers bool) (map[string]any, error) {
		if !refers {
			return child, inline(child, name)
		}
		id, err := p.add(child, name, false)
		if err != nil {
			return nil, err
		}
		held = append(held, id)
		grown += p.all[id].size - len(`{"$ref":}`) - len(strconv.Itoa(id))
		return map[string]any{"$ref": id}, nil
	})
	if err != nil {
		return 0, err
	}
	key, err := json.Marshal(node)
	if err != nil {
		return 0, errors.Wrap(err, name)
	}
	if id, ok := p.ids[string(key)]; ok {
		return id, nil
	}
	p.ids[string(key)] = len(p.all)
	p.all = append(p.all, part{node: node, held: held, size: len(key) + grown, name: name})
	return len(p.all) - 1, nil
}

// inline looks through a schema that stays where it is.
func inline(node map[string]any, name string) error {
	if err := refuse(node, name, false); err != nil {
		return err
	}
	return eachSchema(node, name, func(child map[string]any, name string, _ bool) (map[string]any, error) {
		return child, inline(child, name)
	})
}

// refuse refuses a schema with a reference of its own, or a key that would
// change what one means.
func refuse(node map[string]any, name string, root bool) error {
	for _, keyword := range []string{"$ref", "$defs", "$dynamicRef", "$id"} {
		if _, written := node[keyword]; written && (keyword != "$id" || !root) {
			return errors.Errorf("%s: the document already holds %s", name, keyword)
		}
	}
	return nil
}

// choose names the parts that move to "$defs". It goes from the outermost
// inwards, so a part that repeats only because its parent does stays in it.
func (p *parts) choose(top int) {
	uses := make([]int, len(p.all))
	uses[top] = 1
	var moved []int
	for id := top; id >= 0; id-- {
		n := uses[id]
		ref := len(`{"$ref":""}`) + len(defsPrefix) + len(p.all[id].name)
		entry := len(`"":,`) + len(p.all[id].name)
		if n > 1 && (n-1)*p.all[id].size > n*ref+entry {
			moved = append(moved, id)
			n = 1
		}
		for _, child := range p.all[id].held {
			uses[child] += n
		}
	}

	taken := map[string]bool{}
	for _, id := range slices.Backward(moved) {
		base := defName(p.all[id].name)
		def := base
		for i := 2; taken[def]; i++ {
			def = base + "_" + strconv.Itoa(i)
		}
		taken[def] = true
		p.all[id].def = def
	}
}

// defName makes of name one that a "$ref" holds without escaping.
func defName(name string) string {
	name = strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '.' || r == '_' || r == '-' {
			return r
		}
		return '-'
	}, name)
	if name == "" {
		return "part"
	}
	return name
}

// write returns the part in new maps and lists, with a reference in each place
// whose part moved.
func (p *parts) write(id int) map[string]any {
	out := make(map[string]any, len(p.all[id].node))
	for key, value := range p.all[id].node {
		out[key] = clone(value)
	}
	// The function never fails, so neither does the walk.
	_ = eachSchema(out, "", func(child map[string]any, _ string, refers bool) (map[string]any, error) {
		if !refers {
			return child, nil
		}
		held, _ := child["$ref"].(int)
		if def := p.all[held].def; def != "" {
			return map[string]any{"$ref": defsPrefix + def}, nil
		}
		return p.write(held), nil
	})
	return out
}

// clone copies the maps and lists of v.
func clone(v any) any {
	switch v := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(v))
		for key, child := range v {
			out[key] = clone(child)
		}
		return out
	case []any:
		out := make([]any, len(v))
		for i, child := range v {
			out[i] = clone(child)
		}
		return out
	}
	return v
}

// places are the keywords a schema is looked for under, and whether a reference
// may stand there. The suffix goes on the name of a part found there.
var places = []struct {
	keyword, suffix string
	refers          bool
}{
	{"additionalProperties", "-value", true},
	{"allOf", "", false},
	{"anyOf", "", false},
	{"else", "", false},
	{"if", "", false},
	{"items", "-item", true},
	{"not", "", false},
	{"oneOf", "", false},
	{"properties", "", true},
	{"then", "", false},
}

// eachSchema puts what fn returns in place of each schema that stands directly
// in node. A value, as under "default", "enum", "const" or an extension key, is
// not one.
func eachSchema(node map[string]any, name string, fn func(child map[string]any, name string, refers bool) (map[string]any, error)) error {
	for _, place := range places {
		visit := func(v any, name string) (any, error) {
			child, ok := v.(map[string]any)
			if !ok {
				return v, nil
			}
			return fn(child, name, place.refers)
		}
		var err error
		switch v := node[place.keyword].(type) {
		case []any:
			for i := range v {
				if v[i], err = visit(v[i], name); err != nil {
					return err
				}
			}
		case map[string]any:
			if place.keyword != "properties" {
				if node[place.keyword], err = visit(v, name+place.suffix); err != nil {
					return err
				}
				continue
			}
			for _, key := range slices.Sorted(maps.Keys(v)) {
				if v[key], err = visit(v[key], key); err != nil {
					return err
				}
			}
		}
	}
	return nil
}
