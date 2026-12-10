package builtin

import (
	"bytes"
	"encoding/json"
	"maps"
	"math"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"k8s.io/apimachinery/pkg/api/resource"

	"github.com/go-kure/launcher/pkg/errors"
)

// errQuantityRange refuses a quantity whose size no signed 64-bit integer holds.
var errQuantityRange = errors.New("quantity is above the signed 64-bit range")

// ParseQuantity is resource.ParseQuantity that refuses a quantity above the
// signed 64-bit range (go-kure/launcher#1958). The upstream parser caps one with
// a binary suffix at the largest such integer without a message ("16Ei" is read
// as 9223372036854775807), and keeps a larger one with any other suffix, which no
// consumer that reads it as an integer can hold.
func ParseQuantity(s string) (resource.Quantity, error) {
	q, err := resource.ParseQuantity(s)
	if err != nil {
		return q, err
	}
	size := q.DeepCopy()
	if size.Sign() < 0 {
		size.Neg()
	}
	// No binary suffix writes the largest integer, which is odd: one read as it
	// was capped there.
	if c := size.CmpInt64(math.MaxInt64); c > 0 || (c == 0 && q.Format == resource.BinarySI) {
		return resource.Quantity{}, errQuantityRange
	}
	return q, nil
}

// quantityRangeInJSON returns the path of the first quantity field of T in data,
// the JSON text of an authored map, that ParseQuantity refuses for its range, or
// "". The decode of such a field has already capped it, so the text is read.
func quantityRangeInJSON[T any](data []byte) string {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var value any
	if err := dec.Decode(&value); err != nil {
		return ""
	}
	return quantityRangePath(reflect.TypeFor[T](), value, "")
}

// quantityRangePath is quantityRangeInJSON for one decoded JSON value, the type
// it decodes into and the path it sits at. It does not look inside a type that
// decodes itself, other than a quantity. A panic from reflection over an unusual
// type counts as nothing found.
func quantityRangePath(t reflect.Type, value any, path string) (found string) {
	defer func() {
		if recover() != nil {
			found = ""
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
		if _, err := ParseQuantity(strings.TrimSpace(text)); errors.Is(err, errQuantityRange) {
			return path
		}
		return ""
	}
	if decodesItself(t) {
		return ""
	}
	child := func(k string) string {
		if path == "" {
			return pathKey(k)
		}
		return path + "." + pathKey(k)
	}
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
				return ""
			}
			if p := quantityRangePath(next, v[k], child(k)); p != "" {
				return p
			}
		}
	case []any:
		if t.Kind() != reflect.Slice && t.Kind() != reflect.Array {
			return ""
		}
		for i, item := range v {
			if p := quantityRangePath(t.Elem(), item, path+"["+strconv.Itoa(i)+"]"); p != "" {
				return p
			}
		}
	}
	return ""
}
