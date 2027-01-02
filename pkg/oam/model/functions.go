package model

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"regexp"
	"sort"
	"strings"
	"sync"
	"unicode/utf8"

	"cel.dev/cel-go/cel"
	"cel.dev/cel-go/common/cost"
	"cel.dev/cel-go/common/types"
	"cel.dev/cel-go/common/types/ref"
	"cel.dev/cel-go/common/types/traits"
	"cel.dev/cel-go/interpreter"
	"go.yaml.in/yaml/v3"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam"
)

// The functions of the encoders and regex extensions that the evaluation replaces. cel-go prices
// every json and yaml function as unbounded, so under a cost limit none of them can run, and it
// writes map entries in Go map order. regex builds its result before cel-go charges the call.

// The bytes of a text that a parse reads for one unit of cost. One hole, also with a loop, so
// parses at most maxExpressionCost times this, and one value more: 32 MB of JSON and 4 MB of
// YAML. YAML has the smaller number because yaml.parse reads the text more than once and builds
// a node for every value of it. One hole that spends the limit on a dense YAML list took 4.6 s
// on a CI-sized runner; at 32 bytes for each unit it took over 30 s.
const (
	jsonBytesPerCost = 32
	yamlBytesPerCost = 4
)

// yamlIndent is the indent of yaml.encode, the one of Helm's toYaml.
const yamlIndent = 2

// yamlStepsPerValue is the steps of the budget that yaml.encode pays for one value. It writes a
// value about an order of magnitude slower than json.encode does, which pays one.
const yamlStepsPerValue = 4

// callCosts are the costs that replace those of cel-go for the json and yaml functions. A parse
// costs by the length of its text and an encode by the length of its result.
func callCosts() []cost.TrackerOption {
	parsed := func(bytesPerCost uint64) func([]ref.Val, ref.Val) *uint64 {
		return func(args []ref.Val, _ ref.Val) *uint64 {
			text, _ := args[0].(types.String) // the overloads take a string only
			c := cost.CallCost + uint64(len(text))/bytesPerCost
			return &c
		}
	}
	encoded := func(_ []ref.Val, result ref.Val) *uint64 {
		c := cost.CallCost + uint64(math.Ceil(float64(scalarSize(result))*cost.StringTraversalCostFactor))
		return &c
	}
	var opts []cost.TrackerOption
	for _, id := range []string{"json_parse_string", "json_parse_string_type"} {
		opts = append(opts, cost.OverloadTracker(id, parsed(jsonBytesPerCost)))
	}
	for _, id := range []string{"yaml_parse_string", "yaml_parse_string_type"} {
		opts = append(opts, cost.OverloadTracker(id, parsed(yamlBytesPerCost)))
	}
	for _, id := range []string{"json_encode_dyn", "yaml_encode_dyn"} {
		opts = append(opts, cost.OverloadTracker(id, encoded))
	}
	// a hash reads its whole operand and gives 64 characters for any (budgetedHash names the call)
	hashed := func(args []ref.Val, _ ref.Val) *uint64 {
		c := cost.CallCost + uint64(math.Ceil(float64(scalarSize(args[0]))*cost.StringTraversalCostFactor))
		return &c
	}
	return append(opts, cost.OverloadTracker(sha256Overload, hashed))
}

// sha256Overload is the overload id by which sha256 is priced.
const sha256Overload = "sha256_string"

// sha256Function declares sha256 of a string or of bytes.
func sha256Function() cel.EnvOption {
	return cel.Function("sha256",
		cel.Overload(sha256Overload, []*cel.Type{cel.StringType}, cel.StringType, cel.UnaryBinding(sha256Hex)),
		cel.Overload("sha256_bytes", []*cel.Type{cel.BytesType}, cel.StringType, cel.UnaryBinding(sha256Hex)))
}

// sha256Hex is the sha256 of a string or of bytes, in lower case hex.
func sha256Hex(v ref.Val) ref.Val {
	var data []byte
	switch x := v.(type) {
	case types.String:
		data = []byte(x)
	case types.Bytes:
		data = x
	default:
		return types.MaybeNoSuchOverloadErr(v)
	}
	h := sha256.Sum256(data)
	return types.String(hex.EncodeToString(h[:]))
}

// budgetedHash is sha256. cel-go prices a call by its overload, and where the type of the operand
// picks none, as for a value of type dyn, it prices one step for any length. So the node names one
// overload whatever the operand is; both cost the same.
type budgetedHash struct{ interpreter.InterpretableCall }

func (e *budgetedHash) OverloadID() string { return sha256Overload }

func (e *budgetedHash) Eval(a interpreter.Activation) ref.Val {
	return interpreter.EvalActivation(a, e.Exec)
}

func (e *budgetedHash) Exec(f *interpreter.ExecutionFrame) ref.Val {
	return execCall(f, e, func(vals []ref.Val) ref.Val { return sha256Hex(vals[0]) })
}

// celCall runs src, one call of a cel-go function over the variables a, b, c and d, on values
// that a replacement node already holds. The program has no decorator of this package.
func celCall(src string) func(vals []ref.Val) ref.Val {
	names := []string{"a", "b", "c", "d"}
	program := sync.OnceValues(func() (cel.Program, error) {
		var vars []cel.EnvOption
		for _, n := range names {
			vars = append(vars, cel.Variable(n, cel.DynType))
		}
		env, err := newEnv(vars...)
		if err != nil {
			return nil, err
		}
		ast, iss := env.Compile(src)
		if iss.Err() != nil {
			return nil, iss.Err()
		}
		return env.Program(ast)
	})
	return func(vals []ref.Val) ref.Val {
		prog, err := program()
		if err != nil {
			return types.NewErr("model: build %s: %v", src, err)
		}
		in := map[string]any{}
		for i, v := range vals {
			in[names[i]] = v
		}
		out, _, err := prog.Eval(in)
		if err != nil {
			return types.NewErr("%s", err.Error())
		}
		return out
	}
}

var (
	celJSONParse    = celCall("json.parse(a)")
	celYAMLParse    = celCall("yaml.parse(a)")
	celExtract      = celCall("regex.extract(a, b)")
	celExtractAll   = celCall("regex.extractAll(a, b)")
	celRegexReplace = celCall("regex.replace(a, b, c, d)")
	celGreatest     = celCall("math.greatest(a)")
	celLeast        = celCall("math.least(a)")
	celContainsIP   = celCall("a.containsIP(b)")
	celContainsCIDR = celCall("a.containsCIDR(b)")
)

// budgetedContains is containsIP or containsCIDR of an argument of no known type. Each takes a
// parsed value or a text, so cel-go names no overload there and prices one step for any length.
// A text is priced as the call with a text; anything else keeps the one step. A call whose
// argument has a known type stays cel-go's own.
type budgetedContains struct {
	interpreter.InterpretableCall
	text string
	call func(vals []ref.Val) ref.Val
}

func (e *budgetedContains) Eval(a interpreter.Activation) ref.Val {
	return interpreter.EvalActivation(a, e.Exec)
}

func (e *budgetedContains) Exec(f *interpreter.ExecutionFrame) ref.Val {
	args := e.Args()
	vals := make([]ref.Val, len(args))
	for i, arg := range args {
		if vals[i] = arg.Exec(f); types.IsError(vals[i]) {
			return vals[i]
		}
	}
	res := e.call(vals)
	var node interpreter.InterpretableCall = e
	if _, ok := vals[len(vals)-1].(types.String); ok {
		node = namedCall{InterpretableCall: e, overload: e.text}
	}
	reportCost(f, node, vals, res)
	return res
}

// namedCall is a call that the cost tracker prices by the overload it names.
type namedCall struct {
	interpreter.InterpretableCall
	overload string
}

func (c namedCall) OverloadID() string { return c.overload }

// budgetedEncode is json.encode and yaml.encode. It writes map keys in byte order at every depth
// and stops before it writes more than maxValueSize bytes.
type budgetedEncode struct{ interpreter.InterpretableCall }

func (e *budgetedEncode) Eval(a interpreter.Activation) ref.Val {
	return interpreter.EvalActivation(a, e.Exec)
}

func (e *budgetedEncode) Exec(f *interpreter.ExecutionFrame) ref.Val {
	return execCall(f, e, func(vals []ref.Val) ref.Val { return e.run(budgetOf(f), vals[0]) })
}

func (e *budgetedEncode) run(b *compareBudget, v ref.Val) ref.Val {
	c := converter{left: maxResultElements, encoding: true, text: maxValueSize, filled: b.filled}
	if e.Function() == "yaml.encode" {
		c.indent = yamlIndent
	}
	data, err := c.toGo(v)
	// paid also when the walk fails: || drops an error, so a loop could walk the value again
	steps := maxResultElements - max(c.left, 0)
	if e.Function() == "yaml.encode" {
		steps *= yamlStepsPerValue
	}
	b.pay(steps)
	if errors.Is(err, errResultSize) {
		return chargeStop()
	}
	var out []byte
	if err == nil {
		if e.Function() == "yaml.encode" {
			out, err = encodeYAML(data)
		} else {
			out, err = encodeJSON(data)
		}
	}
	if err != nil {
		return refusef("%s: %w", e.Function(), err)
	}
	if len(out) > maxValueSize {
		return chargeStop()
	}
	return types.String(out)
}

// encodeJSON is json.Marshal with <, > and & written as they are: the text is no part of an HTML
// page, and a URL with & stays readable.
func encodeJSON(data any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(data); err != nil {
		return nil, errors.Wrap(err, "write JSON")
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), nil
}

func encodeYAML(data any) ([]byte, error) {
	node, err := yamlNode(data)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(yamlIndent)
	if err := enc.Encode(node); err != nil {
		return nil, errors.Wrap(err, "write YAML")
	}
	if err := enc.Close(); err != nil {
		return nil, errors.Wrap(err, "write YAML")
	}
	return buf.Bytes(), nil
}

// yamlNode builds the node of v with map keys in byte order, the order json.encode writes. The
// order of yaml.v3 for map keys reads digit runs as numbers, and a long run overflows it, so the
// order of such keys would follow the Go map. A bytes value is base64 text, as in JSON.
func yamlNode(v any) (*yaml.Node, error) {
	n := &yaml.Node{}
	switch x := v.(type) {
	case map[string]any:
		n.Kind = yaml.MappingNode
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			key, err := yamlNode(k)
			if err != nil {
				return nil, err
			}
			val, err := yamlNode(x[k])
			if err != nil {
				return nil, err
			}
			n.Content = append(n.Content, key, val)
		}
	case []any:
		n.Kind = yaml.SequenceNode
		for _, item := range x {
			val, err := yamlNode(item)
			if err != nil {
				return nil, err
			}
			n.Content = append(n.Content, val)
		}
	case []byte:
		return yamlNode(base64.StdEncoding.EncodeToString(x))
	default:
		if err := n.Encode(x); err != nil {
			return nil, errors.Wrap(err, "write YAML")
		}
	}
	return n, nil
}

// budgetedParse is json.parse and yaml.parse. cel-go reads some texts that are no JSON, such as
// "a","b", so a text that is no JSON gives no value here. A YAML alias can make a value far
// larger than the text, and two keys with one text would leave one of the two values to the Go
// map order, so both are refused.
//
// yaml.v3 does some work that the price of a byte does not cover. It compares the keys of a
// mapping in pairs, so a parse pays one step for each keyPairsPerStep pairs, and one mapping
// holds at most about 22,600 keys. For each pair of keys that are no scalars it also makes an
// error, so such a text gives no value without cel-go. It copies the prefix of a %TAG directive
// into every node that uses the handle, and compares the directives in pairs, so a text with a
// directive is refused.
type budgetedParse struct{ interpreter.InterpretableCall }

const keyPairsPerStep = 256

// errNoValue marks a YAML text that cel-go gives no value for.
var errNoValue = errors.New("no value")

func (e *budgetedParse) Eval(a interpreter.Activation) ref.Val {
	return interpreter.EvalActivation(a, e.Exec)
}

func (e *budgetedParse) Exec(f *interpreter.ExecutionFrame) ref.Val {
	return execCall(f, e, func(vals []ref.Val) ref.Val { return e.run(budgetOf(f), vals) })
}

func (e *budgetedParse) run(b *compareBudget, vals []ref.Val) ref.Val {
	str, ok := vals[0].(types.String)
	isYAML := e.Function() == "yaml.parse"
	if ok {
		if len(str) > maxValueSize {
			return chargeStop()
		}
		if !isYAML {
			if !json.Valid([]byte(str)) {
				return types.OptionalNone
			}
			if _, ok := repeatedName(string(str)); ok {
				return refusef("json.parse: two members of one object have the same name")
			}
			if hasLongNumber(string(str)) {
				return refusef("json.parse: a number is written with more than %d characters", maxNumberLength)
			}
		}
		if isYAML {
			if hasTagDirective(string(str)) {
				return refusef("yaml.parse: a %%TAG directive is not allowed")
			}
			// every document is checked, although cel-go gives no value for a text with two: what is
			// refused gives the error wherever it stands. A text that does not parse is left to
			// cel-go, which gives no value for it
			dec := yaml.NewDecoder(strings.NewReader(string(str)))
			var seen yamlSeen
			noValue := false
			documents := 0
			for {
				var doc yaml.Node
				err := dec.Decode(&doc)
				if errors.Is(err, io.EOF) {
					break
				}
				// one that does not parse counts too
				documents++
				if err != nil {
					break
				}
				err = checkYAMLNode(&doc, &seen)
				if errors.Is(err, errNoValue) {
					noValue = true
					continue
				}
				if err != nil {
					return refusef("yaml.parse: %w", err)
				}
			}
			if noValue {
				return types.OptionalNone
			}
			// a text within maxValueSize has pairs that fit an int after the division
			b.pay(int(seen.pairs / keyPairsPerStep))
			// cel-go gets a text of two documents as it is written, and gives no value for it
			if seen.asText && documents == 1 {
				text, fits, err := writtenAgain(string(str))
				switch {
				case errors.Is(err, errNoValue):
					return types.OptionalNone
				case err != nil:
					return types.WrapErr(errors.Errorf("yaml.parse: %w", err))
				case !fits:
					return chargeStop()
				}
				// the price of the call counts the text as it stands in the expression, so what
				// cel-go reads instead is paid for here
				b.pay(len(text) / yamlBytesPerCost)
				vals = append([]ref.Val{types.String(text)}, vals[1:]...)
			}
		}
	}
	// cel-go's typed parse reads every number of a list or a map as a double, and a null as an
	// empty one, so the text is parsed without the type and the kind of the value is compared
	parse := celJSONParse
	if isYAML {
		parse = celYAMLParse
	}
	parsed := parse(vals[:1])
	if len(vals) == 2 {
		o, isOptional := parsed.(*types.Optional)
		kind, isType := vals[1].(ref.Type)
		if isOptional && isType && o.HasValue() && o.GetValue().Type().TypeName() != kind.TypeName() {
			return types.OptionalNone
		}
	}
	return parsed
}

// maxNumberLength is the length of the longest number that json.parse reads.
const maxNumberLength = 100

// hasLongNumber reports whether s, which is valid JSON, holds a number written with more than
// maxNumberLength characters. cel-go keeps the text of a number and converts it at every read,
// so a long one would cost its length for each read, which the parse pays only once.
func hasLongNumber(s string) bool {
	run := 0 // the characters of a number read so far
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case c == '"':
			for i++; s[i] != '"'; i++ {
				if s[i] == '\\' {
					i++
				}
			}
			run = 0
		case '0' <= c && c <= '9' || c == '.' || c == '-' || c == '+' || c == 'e' || c == 'E':
			run++
			if run > maxNumberLength {
				return true
			}
		default:
			run = 0
		}
	}
	return false
}

// yamlSeen is what checkYAMLNode finds in a text.
type yamlSeen struct {
	// the pairs of keys of every mapping; 64 bits wide also on a 32-bit platform, where the pairs
	// of one large mapping overflow an int
	pairs int64
	// there is a date, or a map key that is a number or a boolean: cel-go would not give its text,
	// so it reads the text written again (writtenAgain)
	asText bool
}

// boundedText takes at most maxValueSize bytes.
type boundedText struct {
	text strings.Builder
	over bool
}

func (t *boundedText) Write(p []byte) (int, error) {
	if t.text.Len()+len(p) > maxValueSize {
		t.over = true
		return 0, errors.New("the text is too long")
	}
	return t.text.Write(p)
}

// writtenAgain writes the YAML text s as a document reads it (oam.ReadAuthored): a date, and a map
// key that is a number or a boolean, as a string of its own text. Every document of s is written,
// so a text with two still has no value. Every other string is written in double quotes and no
// comment is written, so that each reads as before (quoteStrings). fits is false where the result
// holds more than maxValueSize bytes: it can be much longer than s.
func writtenAgain(s string) (text string, fits bool, err error) {
	var out boundedText
	dec := yaml.NewDecoder(strings.NewReader(s))
	enc := yaml.NewEncoder(&out)
	enc.SetIndent(yamlIndent)
	for {
		var doc yaml.Node
		if err := dec.Decode(&doc); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			return "", true, errNoValue
		}
		if _, err := oam.ReadAuthored(&doc); err != nil {
			return "", true, err
		}
		quoteStrings(&doc)
		if err := enc.Encode(&doc); err != nil {
			return "", !out.over, unlessOver(out.over, err)
		}
	}
	if err := enc.Close(); err != nil {
		return "", !out.over, unlessOver(out.over, err)
	}
	return out.text.String(), true, nil
}

// quoteStrings gives every string of the node the double quoted style and drops its comments.
// The encoder does not write every block string as it read it (a blank line lost or added), and
// a comment after a block can become a line of it.
func quoteStrings(n *yaml.Node) {
	n.HeadComment, n.LineComment, n.FootComment = "", "", ""
	if n.Kind == yaml.ScalarNode && n.ShortTag() == "!!str" {
		n.Tag, n.Style = "!!str", yaml.DoubleQuotedStyle
	}
	for _, c := range n.Content {
		quoteStrings(c)
	}
}

// unlessOver is err, or nothing where the writer stopped because the text got too long.
func unlessOver(over bool, err error) error {
	if over {
		return nil
	}
	return err
}

// checkYAMLNode refuses an alias, a merge key and a mapping with two keys that have one text.
// A merge key adds the keys of another mapping, which the check of one mapping does not see.
// It reads the nodes of go.yaml.in/yaml/v3, the parser of cel-go's yaml.parse, so both read one
// document. It records in seen what it finds, and gives errNoValue for a key that has no value in
// cel-go, only when it found nothing to refuse in the whole node.
func checkYAMLNode(n *yaml.Node, seen *yamlSeen) error {
	if n.Kind == yaml.AliasNode {
		return errors.New("an alias is not allowed")
	}
	if n.Kind == yaml.ScalarNode {
		if err := checkYAMLScalar(n); err != nil {
			return err
		}
		if n.ShortTag() == "!!timestamp" {
			seen.asText = true
		}
	}
	var noValue error
	if n.Kind == yaml.MappingNode {
		keys := len(n.Content) / 2
		seen.pairs += int64(keys) * int64(keys-1) / 2
		// cel-go names a key by its text, and yaml.v3 holds the keys in a Go map
		texts := map[string]bool{}
		for i := 0; i < len(n.Content); i += 2 {
			k := n.Content[i]
			if isMergeKey(k) {
				return errors.New("a merge key (<<) is not allowed")
			}
			if err := checkKeyIsText(k); err != nil {
				return err
			}
			var key any
			if k.Kind != yaml.ScalarNode || k.Decode(&key) != nil {
				noValue = errNoValue
				continue
			}
			// the name of a key is the text of a string, and the written text of any other scalar
			text := fmt.Sprint(key)
			switch k.ShortTag() {
			case "!!int", "!!float", "!!bool":
				text, seen.asText = k.Value, true
			case "!!timestamp":
				text = k.Value
			}
			if texts[text] {
				return errors.New("two map keys have the same text")
			}
			texts[text] = true
		}
	}
	for _, c := range n.Content {
		err := checkYAMLNode(c, seen)
		if errors.Is(err, errNoValue) {
			noValue = err
			continue
		}
		if err != nil {
			return err
		}
	}
	return noValue
}

// checkKeyIsText is the rule of oam.ReadAuthored for a key, on the nodes of a yaml.parse text: a
// key is not null, and is written as plain or quoted text, not as an alias, with an anchor or with a
// tag. A key that is a mapping or a sequence is not its business.
func checkKeyIsText(k *yaml.Node) error {
	var why string
	switch {
	case k.Kind == yaml.AliasNode:
		why = "is an alias"
	case k.Kind != yaml.ScalarNode:
		return nil
	case k.ShortTag() == "!!null":
		return errors.Errorf("line %d: a mapping key is null: quote it to keep it as text, or remove the entry", k.Line)
	case k.Anchor != "":
		why = "has an anchor"
	case k.Style&yaml.TaggedStyle != 0:
		why = "has a tag"
	default:
		return nil
	}
	return errors.Errorf("line %d: a mapping key %s: write the key as plain or quoted text", k.Line, why)
}

// checkYAMLScalar refuses the two scalars that cel-go would not give as written: it writes the
// value as JSON, which changes bytes that are no UTF-8 and has no infinity and no NaN.
func checkYAMLScalar(n *yaml.Node) error {
	switch n.ShortTag() {
	case "!!binary":
		var s string
		if n.Decode(&s) == nil && !utf8.ValidString(s) {
			return errors.New("a !!binary value that is not UTF-8 text is not allowed")
		}
	case "!!float":
		var f float64
		if n.Decode(&f) == nil && (math.IsInf(f, 0) || math.IsNaN(f)) {
			return errors.New("an infinite value or NaN is no number of a document")
		}
	}
	return nil
}

// repeatedName gives the first member name that one object of s has twice, of which cel-go
// would keep the last value. s is valid JSON, so a string before a colon is a member name.
func repeatedName(s string) (string, bool) {
	var open []map[string]bool // the names of each object that is open
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '{':
			open = append(open, nil)
		case '}':
			open = open[:len(open)-1]
		case '"':
			end := i + 1
			for ; s[end] != '"'; end++ {
				if s[end] == '\\' {
					end++
				}
			}
			literal := s[i : end+1]
			i = end
			if !strings.HasPrefix(strings.TrimLeft(s[end+1:], " \t\r\n"), ":") {
				continue
			}
			name := literal[1 : len(literal)-1]
			// two ways of writing one name, such as a and \u0061, are one name
			if strings.ContainsRune(name, '\\') && json.Unmarshal([]byte(literal), &name) != nil {
				continue
			}
			top := len(open) - 1
			if open[top][name] {
				return name, true
			}
			if open[top] == nil {
				open[top] = map[string]bool{}
			}
			open[top][name] = true
		}
	}
	return "", false
}

// hasTagDirective reports whether a line of s starts with %TAG, where yaml.v3 reads a
// directive: at the start of the text or after a line break or a byte order mark.
func hasTagDirective(s string) bool {
	const directive, before = "%TAG", "\n\r\u0085\u2028\u2029\ufeff"
	for i := 0; ; i += len(directive) {
		j := strings.Index(s[i:], directive)
		if j < 0 {
			return false
		}
		i += j
		if r, _ := utf8.DecodeLastRuneInString(s[:i]); i == 0 || strings.ContainsRune(before, r) {
			return true
		}
	}
}

// isMergeKey is the test of go.yaml.in/yaml/v3 for a merge key (decode.go, isMerge).
func isMergeKey(n *yaml.Node) bool {
	return n.Kind == yaml.ScalarNode && n.Value == "<<" && (n.Tag == "" || n.Tag == "!" || n.ShortTag() == "!!merge")
}

// budgetedExtremum is math.greatest and math.least of one operand. cel-go charges a list by its
// length only where the type of the list picks one overload, and one step where it does not, so
// a loop read a long list again for one step each time. The node pays one step for each element.
type budgetedExtremum struct{ interpreter.InterpretableCall }

func (e *budgetedExtremum) Eval(a interpreter.Activation) ref.Val {
	return interpreter.EvalActivation(a, e.Exec)
}

func (e *budgetedExtremum) Exec(f *interpreter.ExecutionFrame) ref.Val {
	return execCall(f, e, func(vals []ref.Val) ref.Val {
		if list, ok := vals[0].(traits.Lister); ok {
			if sz, ok := list.Size().(types.Int); ok {
				budgetOf(f).pay(int(sz))
			}
		}
		if e.Function() == "math.@min" {
			return celLeast(vals)
		}
		return celGreatest(vals)
	})
}

// budgetedRegex is the three regex functions, with the work of the match checked and paid before
// it runs (payMatch, countMatches), and the size of a replacement checked before it is built.
type budgetedRegex struct{ interpreter.InterpretableCall }

func (e *budgetedRegex) Eval(a interpreter.Activation) ref.Val {
	return interpreter.EvalActivation(a, e.Exec)
}

func (e *budgetedRegex) Exec(f *interpreter.ExecutionFrame) ref.Val {
	return execCall(f, e, func(vals []ref.Val) ref.Val { return e.run(budgetOf(f), vals) })
}

func (e *budgetedRegex) run(b *compareBudget, vals []ref.Val) ref.Val {
	str, ok1 := vals[0].(types.String)
	pat, ok2 := vals[1].(types.String)
	size := 0
	if ok1 && ok2 {
		size = b.payMatch(string(str), string(pat), 1)
	}
	// a pattern that does not compile is left to cel-go, which names the fault
	all := func() (int, bool) {
		re, err := regexp.Compile(string(pat))
		if !ok1 || !ok2 || err != nil {
			return 0, false
		}
		return b.countMatches(re, string(str), size), true
	}
	switch e.Function() {
	case "regex.extract":
		return celExtract(vals)
	case "regex.extractAll":
		all()
		return celExtractAll(vals)
	}
	count := ref.Val(types.IntNegOne)
	if len(vals) == 4 {
		count = vals[3]
	}
	repl, ok3 := vals[2].(types.String)
	// with a count of 0 cel-go gives the text back; with any other it searches every match
	if n, ok := count.(types.Int); ok && ok3 && n != 0 {
		if matches, ok := all(); ok {
			if n > 0 {
				matches = int(min(int64(matches), int64(n)))
			}
			if replaceTooLarge(string(str), string(repl), matches) {
				return chargeStop()
			}
		}
	}
	return celRegexReplace([]ref.Val{vals[0], vals[1], vals[2], count})
}

// replaceTooLarge bounds the result of regex.replace: the text, the replacement once for each
// match, and for each \N in the replacement the text once more, because the matches do not
// overlap.
func replaceTooLarge(str, repl string, count int) bool {
	if count == 0 {
		return false
	}
	refs := strings.Count(repl, `\`)
	return float64(len(str))+float64(count)*float64(len(repl))+float64(refs)*float64(len(str)) > maxValueSize
}
