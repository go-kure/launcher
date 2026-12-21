package kurel

import (
	"fmt"
	"reflect"
	"strings"
)

// indentLines prefixes every non-empty line of s with n spaces.
func indentLines(s string, n int) string {
	pad := strings.Repeat(" ", n)
	var b strings.Builder
	for _, line := range strings.Split(strings.TrimRight(s, "\n"), "\n") {
		b.WriteString(pad + line + "\n")
	}
	return b.String()
}

// resolveGatedPathType is resolveGatedPath returning the type the path ends at, with
// pointers removed, so a test can hold a ValueGatedPaths value to that type's enum.
func resolveGatedPathType(typ reflect.Type, path string) (reflect.Type, error) {
	for _, key := range strings.Split(path, ".") {
		name, each := strings.CutSuffix(key, "[]")
		typ = derefType(typ)
		if typ.Kind() != reflect.Struct {
			return nil, fmt.Errorf("%q: %s is not an object", key, typ)
		}
		f, ok := jsonField(typ, name)
		if !ok {
			return nil, fmt.Errorf("%q: %s has no field with json name %q", key, typ, name)
		}
		typ = f.Type
		if each {
			typ = derefType(typ)
			if typ.Kind() != reflect.Slice {
				return nil, fmt.Errorf("%q: %s is not a list", key, typ)
			}
			typ = typ.Elem()
		}
	}
	return derefType(typ), nil
}

// derefType strips pointers from typ.
func derefType(typ reflect.Type) reflect.Type {
	for typ.Kind() == reflect.Pointer {
		typ = typ.Elem()
	}
	return typ
}

// jsonField is the field of struct type typ whose json name is name, looking into
// an embedded struct that is inlined.
func jsonField(typ reflect.Type, name string) (reflect.StructField, bool) {
	for i := 0; i < typ.NumField(); i++ {
		f := typ.Field(i)
		tag, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		if tag == name {
			return f, true
		}
		if f.Anonymous && tag == "" {
			if inner, ok := jsonField(derefType(f.Type), name); ok {
				return inner, true
			}
		}
	}
	return reflect.StructField{}, false
}
