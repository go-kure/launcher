package model

import (
	"reflect"

	"cel.dev/cel-go/cel"
	"cel.dev/cel-go/common/functions"
	"cel.dev/cel-go/common/types"
	"cel.dev/cel-go/common/types/ref"
	"k8s.io/apimachinery/pkg/api/resource"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam/builtin"
)

// The quantities of the Kubernetes CEL library (k8s.io/apiserver, pkg/cel/library), with the
// function names and overload ids it has there, and string(quantity) besides. A quantity is read
// as launcher reads one everywhere (builtin.ParseQuantity), so a text it gives is one that a
// property takes. A quantity lives inside one expression: a document holds its string.

var quantityType = cel.OpaqueType("kubernetes.Quantity")

// parseQuantity reads the text of a quantity, for quantity and isQuantity alike. The length is
// bounded before the parse, which takes seconds for a number of a million digits.
func parseQuantity(s string) (resource.Quantity, error) {
	if len(s) > maxNumberLength {
		return resource.Quantity{}, errors.Errorf("a quantity is written with more than %d characters", maxNumberLength)
	}
	return builtin.ParseQuantity(s)
}

// quantityValue is a quantity in an expression. No method changes q: resource.Quantity keeps
// its text once it wrote it, and adds into a number that a copy of the struct shares.
type quantityValue struct{ q resource.Quantity }

func (v quantityValue) ConvertToNative(reflect.Type) (any, error) {
	return nil, errors.Errorf("a %s value has no place in a document: write string(value)", quantityType.TypeName())
}

func (v quantityValue) ConvertToType(t ref.Type) ref.Val {
	switch t {
	case types.StringType:
		return types.String(v.text())
	case types.TypeType:
		return quantityType
	case quantityType:
		return v
	}
	return types.NewErr("type conversion error from '%s' to '%s'", quantityType.TypeName(), t.TypeName())
}

func (v quantityValue) Equal(other ref.Val) ref.Val {
	o, ok := other.(quantityValue)
	return types.Bool(ok && v.compare(o.q) == 0)
}

func (v quantityValue) Type() ref.Type { return quantityType }

func (v quantityValue) Value() any { return v.q.DeepCopy() }

func (v quantityValue) text() string {
	q := v.q.DeepCopy()
	return q.String()
}

func (v quantityValue) compare(o resource.Quantity) int {
	q := v.q.DeepCopy()
	return q.Cmp(o)
}

// combine is v+o, or v-o. A result that quantity would not read back is refused, so the values
// stay in the signed 64-bit range at every step.
func (v quantityValue) combine(o resource.Quantity, subtract bool) ref.Val {
	apply := func(a, b resource.Quantity) quantityValue {
		if subtract {
			a.Sub(b)
		} else {
			a.Add(b)
		}
		return quantityValue{a}
	}
	sum := apply(v.q.DeepCopy(), o)
	// resource.Quantity computes in an int64 where it can, which wraps where it negates the
	// smallest one. The arbitrary-precision form has no int form (asInteger), so it is taken
	// only where the two differ.
	a, b := v.q.DeepCopy(), o.DeepCopy()
	a.ToDec()
	b.ToDec()
	if exact := apply(a, b); sum.compare(exact.q) != 0 {
		sum = exact
	}
	if _, err := builtin.ParseQuantity(sum.text()); err != nil {
		return types.WrapErr(err)
	}
	return sum
}

func onQuantity(f func(quantityValue) ref.Val) functions.UnaryOp {
	return func(arg ref.Val) ref.Val {
		v, ok := arg.(quantityValue)
		if !ok {
			return types.MaybeNoSuchOverloadErr(arg)
		}
		return f(v)
	}
}

func onQuantities(f func(a, b quantityValue) ref.Val) functions.BinaryOp {
	return func(arg, other ref.Val) ref.Val {
		a, ok := arg.(quantityValue)
		if !ok {
			return types.MaybeNoSuchOverloadErr(arg)
		}
		b, ok := other.(quantityValue)
		if !ok {
			return types.MaybeNoSuchOverloadErr(other)
		}
		return f(a, b)
	}
}

func onQuantityAndInt(subtract bool) functions.BinaryOp {
	return func(arg, other ref.Val) ref.Val {
		v, ok := arg.(quantityValue)
		if !ok {
			return types.MaybeNoSuchOverloadErr(arg)
		}
		n, ok := other.(types.Int)
		if !ok {
			return types.MaybeNoSuchOverloadErr(other)
		}
		return v.combine(*resource.NewQuantity(int64(n), resource.DecimalExponent), subtract)
	}
}

// quantityFunctions are the options of newEnv that declare the quantity functions.
func quantityFunctions() []cel.EnvOption {
	of := func(types ...*cel.Type) []*cel.Type { return types }
	q := quantityType
	member := func(name, id string, result *cel.Type, f func(a, b quantityValue) ref.Val) cel.EnvOption {
		return cel.Function(name, cel.MemberOverload(id, of(q, q), result, cel.BinaryBinding(onQuantities(f))))
	}
	read := func(name, id string, result *cel.Type, f func(quantityValue) ref.Val) cel.EnvOption {
		return cel.Function(name, cel.MemberOverload(id, of(q), result, cel.UnaryBinding(onQuantity(f))))
	}
	arithmetic := func(name string, subtract bool) cel.EnvOption {
		return cel.Function(name,
			cel.MemberOverload("quantity_"+name, of(q, q), q, cel.BinaryBinding(onQuantities(func(a, b quantityValue) ref.Val {
				return a.combine(b.q, subtract)
			}))),
			cel.MemberOverload("quantity_"+name+"_int", of(q, cel.IntType), q, cel.BinaryBinding(onQuantityAndInt(subtract))))
	}
	return []cel.EnvOption{
		cel.Function("quantity", cel.Overload("string_to_quantity", of(cel.StringType), q, cel.UnaryBinding(func(arg ref.Val) ref.Val {
			s, ok := arg.(types.String)
			if !ok {
				return types.MaybeNoSuchOverloadErr(arg)
			}
			parsed, err := parseQuantity(string(s))
			if err != nil {
				return types.WrapErr(errors.Errorf("quantity: %w", err))
			}
			return quantityValue{parsed}
		}))),
		cel.Function("isQuantity", cel.Overload("is_quantity_string", of(cel.StringType), cel.BoolType, cel.UnaryBinding(func(arg ref.Val) ref.Val {
			s, ok := arg.(types.String)
			if !ok {
				return types.MaybeNoSuchOverloadErr(arg)
			}
			_, err := parseQuantity(string(s))
			return types.Bool(err == nil)
		}))),
		cel.Function("string", cel.Overload("quantity_to_string", of(q), cel.StringType, cel.UnaryBinding(onQuantity(func(v quantityValue) ref.Val {
			return types.String(v.text())
		})))),
		cel.Function("sign", cel.Overload("quantity_sign", of(q), cel.IntType, cel.UnaryBinding(onQuantity(func(v quantityValue) ref.Val {
			c := v.q.DeepCopy()
			return types.Int(c.Sign())
		})))),
		member("isGreaterThan", "quantity_is_greater_than", cel.BoolType, func(a, b quantityValue) ref.Val {
			return types.Bool(a.compare(b.q) > 0)
		}),
		member("isLessThan", "quantity_is_less_than", cel.BoolType, func(a, b quantityValue) ref.Val {
			return types.Bool(a.compare(b.q) < 0)
		}),
		member("compareTo", "quantity_compare_to", cel.IntType, func(a, b quantityValue) ref.Val {
			return types.Int(a.compare(b.q))
		}),
		read("asApproximateFloat", "quantity_get_float", cel.DoubleType, func(v quantityValue) ref.Val {
			c := v.q.DeepCopy()
			// A zero can be held with a large exponent, where AsApproximateFloat64 multiplies it by
			// infinity and gives NaN.
			if c.Sign() == 0 {
				return types.Double(0)
			}
			return types.Double(c.AsApproximateFloat64())
		}),
		read("asInteger", "quantity_get_int", cel.IntType, func(v quantityValue) ref.Val {
			c := v.q.DeepCopy()
			n, ok := c.AsInt64()
			if !ok {
				// as in the Kubernetes library, also for 1000m or 1.0: it depends on how the
				// quantity is held, not only on its value
				return types.NewErr("asInteger: the quantity %s has no int form: test it with isInteger()", v.text())
			}
			return types.Int(n)
		}),
		read("isInteger", "quantity_is_integer", cel.BoolType, func(v quantityValue) ref.Val {
			c := v.q.DeepCopy()
			_, ok := c.AsInt64()
			return types.Bool(ok)
		}),
		arithmetic("add", false),
		arithmetic("sub", true),
	}
}
