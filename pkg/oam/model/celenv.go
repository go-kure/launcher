package model

import (
	"cel.dev/cel-go/cel"
	"cel.dev/cel-go/common/types"
	"cel.dev/cel-go/common/types/ref"
	"cel.dev/cel-go/ext"

	"github.com/go-kure/launcher/pkg/errors"
)

// Limits of the expression environment. They are start values, stated in the README as
// such. Raising one later is cheap and lowering one breaks models.
const (
	// maxExpressionSize is the length of one expression in code points.
	maxExpressionSize = 4096
	// maxRecursionDepth is the parser recursion depth.
	maxRecursionDepth = 64
	// maxNodeCount is the number of nodes the parser may expand macros into. It is a
	// defensive bound. No input was found that reaches it under the size limit above,
	// and that is not proven.
	maxNodeCount = 10000
	// maxBindDepth is the nesting depth of cel.bind.
	maxBindDepth = 8
	// maxExpressionCost is the runtime cost of one hole. An evaluation that would spend
	// more stops with ErrCostLimit.
	maxExpressionCost = 1000000
	// maxResultElements is the number of list elements, map entries and bytes, at every
	// depth, that the Go copy of one single-hole result can hold. The copy is made after the
	// evaluation, and a shared list or bytes value is copied once for each place that holds
	// it, so the cost limit does not bound it. A result over this stops with ErrCostLimit.
	maxResultElements = 1000000
)

// The versions of the cel-go extension libraries of the expression environment. The
// apiVersion of a document fixes that environment, and no document names it. Each library
// defaults to its newest version, so without a pin a cel-go upgrade would change what
// a model means. The golden file testdata/celenv1-functions.txt freezes the resulting
// function set. optionalVersion is 0, the smallest set of the optional values that the
// encoders and regex libraries give; scanForm refuses the optional syntax.
const (
	stringsVersion  = 5
	listsVersion    = 3
	bindingsVersion = 1
	optionalVersion = 0
	encodersVersion = 2
	mathVersion     = 3
	regexVersion    = 0
	networkVersion  = 1
)

// newEnv builds the expression environment: the CEL standard library, the optional values
// and the strings, lists, bindings, encoders, math, regex and network extensions at the
// pinned versions, the parser limits, and the validators of this package. vars declare the
// variables of one scope.
func newEnv(vars ...cel.EnvOption) (*cel.Env, error) {
	// how a value from outside an expression is read (times.go)
	adapter := cel.CustomTypeAdapter(offsetAdapter{types.DefaultTypeAdapter})
	opts := []cel.EnvOption{
		// first, for the encoders library, which keeps the adapter that it finds
		adapter,
		ext.Strings(ext.StringsVersion(stringsVersion)),
		ext.Lists(ext.ListsVersion(listsVersion)),
		ext.Bindings(ext.BindingsVersion(bindingsVersion)),
		// before the regex library, which requires it
		cel.OptionalTypes(cel.OptionalTypesVersion(optionalVersion)),
		ext.Encoders(ext.EncodersVersion(encodersVersion)),
		ext.Math(ext.MathVersion(mathVersion)),
		ext.Regex(ext.RegexVersion(regexVersion)),
		// the IP and CIDR functions of the Kubernetes CEL library
		ext.Network(ext.NetworkVersion(networkVersion)),
		// again: the network library wraps the adapter with one that reads a Go netip value,
		// without the checks of its parser
		adapter,
		cel.ParserExpressionSizeLimit(maxExpressionSize),
		cel.ParserRecursionLimit(maxRecursionDepth),
		cel.ExpressionNodeLimit(maxNodeCount),
		cel.ASTValidators(cel.ValidateBindNestingLimit(maxBindDepth), rangeValidator{}),
	}
	// after the libraries, whose string function gains an overload for a quantity
	opts = append(opts, sha256Function())
	opts = append(opts, quantityFunctions()...)
	opts = append(opts, vars...)
	// last: an option that registers a type needs cel-go's own provider
	opts = append(opts, func(e *cel.Env) (*cel.Env, error) {
		return cel.CustomTypeProvider(withoutAddressTypeNames{e.CELTypeProvider()})(e)
	})
	env, err := cel.NewEnv(opts...)
	if err != nil {
		return nil, errors.Wrap(err, "model: build the CEL environment")
	}
	return env, nil
}

// withoutAddressTypeNames keeps net.IP and net.CIDR, the two type names of the network library,
// from being identifiers. A forEach variable is declared for the whole environment, so with the
// names in place `net.IP` would read the type and not the field IP of a variable net.
type withoutAddressTypeNames struct{ types.Provider }

func (p withoutAddressTypeNames) FindIdent(name string) (ref.Val, bool) {
	if name == ext.IPType.TypeName() || name == ext.CIDRType.TypeName() {
		return nil, false
	}
	return p.Provider.FindIdent(name)
}
