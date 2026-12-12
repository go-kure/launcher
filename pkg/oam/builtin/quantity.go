package builtin

import (
	"bytes"
	"encoding/json"
	"maps"
	"math"
	"math/big"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"k8s.io/apimachinery/pkg/api/resource"

	"github.com/go-kure/launcher/pkg/errors"
)

var (
	// errQuantityRange refuses a quantity that no signed 64-bit integer holds.
	errQuantityRange = errors.New("quantity is outside the signed 64-bit range")
	// errQuantityExponent refuses a decimal exponent no such quantity needs.
	errQuantityExponent = errors.New("quantity has a decimal exponent beyond 1000")
	// errQuantityFraction refuses a fraction no such quantity needs.
	errQuantityFraction = errors.New("quantity has more than 1000 digits after the decimal point")
)

// maxQuantityExponent bounds a decimal exponent and the digits of a fraction.
// The upstream parser keeps only the low 32 bits of an exponent, comparing a
// quantity with a very large one builds a number of that many digits, and it
// rounds a fraction with an int32 shift.
const maxQuantityExponent = 1000

// CheckQuantityText holds a quantity text to launcher's own bounds before the
// upstream parser reads it: no decimal exponent beyond 1000 either way, and no
// more than 1000 digits after the decimal point. It judges neither the value's
// size nor its syntax, so some text that is no quantity is refused with one of
// these two messages. ParseQuantity runs it first. The comparison with a policy
// maximum runs it without ParseQuantity, so that a number past int64 stays over
// the maximum.
func CheckQuantityText(s string) error {
	if _, fraction, ok := strings.Cut(s, "."); ok {
		if len(fraction)-len(strings.TrimLeft(fraction, "0123456789")) > maxQuantityExponent {
			return errQuantityFraction
		}
	}
	// The exponent is read where only digits, signs and points, or nothing, come
	// before the last "e": the parser reads "e5" as a quantity. A binary suffix
	// ("Ei") leaves no number behind its "E".
	if i := strings.LastIndexAny(s, "eE"); i >= 0 && strings.Trim(s[:i], "+-.0123456789") == "" {
		n, err := strconv.ParseInt(s[i+1:], 10, 64)
		if errors.Is(err, strconv.ErrRange) || (err == nil && (n > maxQuantityExponent || n < -maxQuantityExponent)) {
			return errQuantityExponent
		}
	}
	return nil
}

// ParseQuantity is resource.ParseQuantity that refuses a quantity outside the
// signed 64-bit range (go-kure/launcher#1958). The upstream parser caps one with
// a binary suffix at 9223372036854775807 either side of zero without a message
// ("16Ei"), and keeps a larger one with any other suffix, which no consumer that
// reads it as an integer can hold. What CheckQuantityText refuses is refused too.
func ParseQuantity(s string) (resource.Quantity, error) {
	if err := CheckQuantityText(s); err != nil {
		return resource.Quantity{}, err
	}
	q, err := resource.ParseQuantity(s)
	if err != nil {
		return q, err
	}
	var outside bool
	if q.Format == resource.BinarySI && (q.CmpInt64(math.MaxInt64) == 0 || q.CmpInt64(-math.MaxInt64) == 0) {
		// Capped, unless what is written is that value.
		outside = binaryBeyondInt64(s)
	} else {
		outside = q.CmpInt64(math.MaxInt64) > 0 || q.CmpInt64(math.MinInt64) < 0
	}
	if outside {
		return resource.Quantity{}, errQuantityRange
	}
	return q, nil
}

// binaryBeyondInt64 reports whether s, a number with a binary suffix, is larger
// in size than 9223372036854775807, read exactly.
func binaryBeyondInt64(s string) bool {
	number, suffix := s[:len(s)-2], s[len(s)-2]
	value, ok := new(big.Rat).SetString(number)
	if !ok {
		return true
	}
	shift := 10 * (strings.IndexByte("KMGTPE", suffix) + 1)
	value.Mul(value, new(big.Rat).SetInt(new(big.Int).Lsh(big.NewInt(1), uint(shift))))
	return value.Abs(value).Cmp(new(big.Rat).SetInt64(math.MaxInt64)) > 0
}

// quantityRangeInJSON returns the path of the first quantity field of T in data,
// the JSON text of an authored map, that ParseQuantity refuses for its size, and
// why; both are zero where there is none. The decoder of such a field caps or
// rounds it, so the text is read.
func quantityRangeInJSON[T any](data []byte) (string, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var value any
	if err := dec.Decode(&value); err != nil {
		// The caller's decode reports this; there is no quantity to refuse.
		return "", nil //nolint:nilerr // the cause returned is a refused quantity's, not this
	}
	return quantityRangePath(reflect.TypeFor[T](), value, "", true)
}

// quantityRangePath is quantityRangeInJSON for one decoded JSON value, the type
// it decodes into and the path it sits at; root says path is the root, since the
// path of a value below an empty key is empty too. It does not look inside a type
// that decodes itself, other than a quantity. A panic from reflection over an
// unusual type counts as nothing found.
func quantityRangePath(t reflect.Type, value any, path string, root bool) (found string, cause error) {
	defer func() {
		if recover() != nil {
			found, cause = "", nil
		}
	}()
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t == reflect.TypeFor[resource.Quantity]() {
		var text string
		switch v := value.(type) {
		case string:
			text = v
		case json.Number:
			text = v.String()
		}
		// Trimmed as resource.Quantity's own decoder trims it.
		_, err := ParseQuantity(strings.TrimSpace(text))
		if errors.Is(err, errQuantityRange) || errors.Is(err, errQuantityExponent) || errors.Is(err, errQuantityFraction) {
			return path, err
		}
		return "", nil
	}
	if decodesItself(t) {
		return "", nil
	}
	child := func(k string) string { return AppendPathStep(path, root, k) }
	switch v := value.(type) {
	case map[string]any:
		var fields []jsonField
		if t.Kind() == reflect.Struct {
			fields = decoderFields(t)
		}
		for _, k := range slices.Sorted(maps.Keys(v)) {
			var next reflect.Type
			switch t.Kind() {
			case reflect.Struct:
				ft, ok := jsonFieldType(t, fields, k)
				if !ok {
					continue
				}
				next = ft
			case reflect.Map:
				next = t.Elem()
			default:
				return "", nil
			}
			if p, err := quantityRangePath(next, v[k], child(k), false); err != nil {
				return p, err
			}
		}
	case []any:
		if t.Kind() != reflect.Slice && t.Kind() != reflect.Array {
			return "", nil
		}
		for i, item := range v {
			if p, err := quantityRangePath(t.Elem(), item, path+"["+strconv.Itoa(i)+"]", false); err != nil {
				return p, err
			}
		}
	}
	return "", nil
}
