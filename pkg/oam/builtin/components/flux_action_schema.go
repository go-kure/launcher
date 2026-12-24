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
// the description the HelmRelease CRD gives it (crdDescriptions) and its fixed
// value set. Every object is open and no field is required. The helm type
// publishes these; helmrelease takes its fields from HelmReleaseSpec
// (withAPIDepth).
func helmActionSchema(key, desc string) oam.PropertySchema {
	typ := helmActionTypes[key]
	s := apiSchema(typ, desc)
	setFluxSets(s.Properties, typ, key)
	return s
}

// setFluxSets completes fields, derived from the struct type typ found at path,
// with their fixed sets at every depth. They are set here because a derived node is
// one withNestedEnums leaves as it is. A field with a set directly below an
// action object is no GoValue node: helmrelease published it that way before the
// fields were derived, and a pointer a program puts there stays refused.
func setFluxSets(fields map[string]oam.PropertySchema, typ reflect.Type, path string) {
	eachJSONField(typ, func(owner reflect.Type, name string, f reflect.StructField) {
		field, at := fields[name], path+"."+name
		ft := baseType(f.Type)
		if ft.Kind() == reflect.Slice {
			ft = baseType(ft.Elem())
			item := *field.Items
			if item.Properties != nil {
				setFluxSets(item.Properties, ft, at)
			}
			item.Enum = fieldSet(owner, name, ft)
			field.Items = &item
		} else {
			if field.Properties != nil {
				setFluxSets(field.Properties, ft, at)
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
