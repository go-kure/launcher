package components

import (
	"reflect"

	helmv2 "github.com/fluxcd/helm-controller/api/v2"

	"github.com/go-kure/launcher/pkg/oam"
)

// helmActionTypes are the types of the HelmReleaseSpec fields that configure
// drift detection and the Helm actions, by the field's json name.
var helmActionTypes = map[string]reflect.Type{
	"driftDetection": reflect.TypeFor[helmv2.DriftDetection](),
	"install":        reflect.TypeFor[helmv2.Install](),
	"upgrade":        reflect.TypeFor[helmv2.Upgrade](),
	"test":           reflect.TypeFor[helmv2.Test](),
	"rollback":       reflect.TypeFor[helmv2.Rollback](),
	"uninstall":      reflect.TypeFor[helmv2.Uninstall](),
}

// helmActionSchema is the schema of the HelmReleaseSpec field key, described by
// desc: its fields at every depth, derived from its type (apiSchema), each with
// the description the HelmRelease CRD gives it (fluxFieldDescriptions) and its
// fixed value set. Every object is open and no field is required.
func helmActionSchema(key, desc string) oam.PropertySchema {
	typ := helmActionTypes[key]
	s := apiSchema(typ, desc)
	describeFluxFields(s.Properties, typ, key)
	return s
}

// describeFluxFields completes fields, derived from the struct type typ found at
// path, at every depth. The fixed sets are set here because a derived node is
// one withNestedEnums leaves as it is. A field with a set directly below an
// action object is no GoValue node: helmrelease published it that way before the
// fields were derived, and a pointer a program puts there stays refused.
func describeFluxFields(fields map[string]oam.PropertySchema, typ reflect.Type, path string) {
	eachJSONField(typ, func(owner reflect.Type, name string, f reflect.StructField) {
		field, at := fields[name], path+"."+name
		field.Description = fluxFieldDescriptions[at]
		ft := baseType(f.Type)
		if ft.Kind() == reflect.Slice {
			ft = baseType(ft.Elem())
			item := *field.Items
			if d := fluxFieldDescriptions[at+"[]"]; d != "" {
				item.Description = d
			}
			if item.Properties != nil {
				describeFluxFields(item.Properties, ft, at)
			}
			item.Enum = fieldSet(owner, name, ft)
			field.Items = &item
		} else {
			if field.Properties != nil {
				describeFluxFields(field.Properties, ft, at)
			}
			field.Enum = fieldSet(owner, name, ft)
			if field.Enum != nil {
				_, direct := helmActionTypes[path]
				field.GoValue = !direct
			}
		}
		fields[name] = field
	})
}
