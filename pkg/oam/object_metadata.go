package oam

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	apivalidation "k8s.io/apimachinery/pkg/api/validation"
	"k8s.io/apimachinery/pkg/util/validation"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/go-kure/launcher/pkg/errors"
)

// Object metadata on kind components (go-kure/launcher#790). A kind component
// is one object, and its properties are the fields of that object's spec, so
// the object's labels and annotations have two properties of their own on every
// kind: ObjectLabelsProperty and ObjectAnnotationsProperty. The engine reads
// them, as it reads ObjectNameProperty: they are no property of any handler's
// own schema, and a handler never sees them. It finds them on the component
// (Component.ObjectMetadata) and puts them on its object (ObjectMetadata.ApplyTo).
//
// They go on the object's own metadata and nowhere else: a pod template the
// object holds keeps the labels its kind gives it. The metadata of that pod
// template is a handler's own property where it takes one (`podMetadata`, on
// webservice and worker, whose role-deployment member takes it;
// go-kure/launcher#1216). The raw deployment, daemonset, statefulset, job and
// cronjob take the whole pod template, so the metadata of it is
// `template.metadata`, and on a cronjob `jobTemplate.spec.template.metadata`
// (go-kure/launcher#1629).

const (
	// ObjectLabelsProperty is the property an author sets the labels of a kind
	// component's object with.
	ObjectLabelsProperty = "labels"
	// ObjectAnnotationsProperty is the property an author sets the annotations
	// of a kind component's object with.
	ObjectAnnotationsProperty = "annotations"
)

// ObjectMetadata is the labels and annotations an author gave the object of a
// kind component. The zero value is none.
type ObjectMetadata struct {
	Labels      map[string]string
	Annotations map[string]string
}

// ObjectMetadata returns the labels and annotations authored for the object a
// kind component generates, as the engine read and checked them off the
// component's properties. The maps are the caller's own. A handler that
// declares its object (ComponentObjectProvider) carries them in its config and
// puts them on the object in Generate (ObjectMetadata.ApplyTo): the engine has
// removed the two properties by then, so nothing else brings them to the
// object.
func (c Component) ObjectMetadata() ObjectMetadata {
	return ObjectMetadata{
		Labels:      maps.Clone(c.objectMetadata.Labels),
		Annotations: maps.Clone(c.objectMetadata.Annotations),
	}
}

// ApplyTo puts the authored labels and annotations on obj, beside the ones its
// config set. A key the config set to another value is refused: the config's
// own labels are the ones selectors are built from. The maps obj held are left
// as they are and obj gets maps of its own, since a config may use one label
// map for an object, its selector and its pod template. The authored
// annotations were held to the API server's size limit on their own; with the
// ones the config set they are held to it again. A refusal leaves obj as it
// was: both maps are checked before either is set.
//
// ApplyTo does not check that a key or value of m is a valid one: the engine
// did, for what Component.ObjectMetadata returns, which is where a handler's
// config takes its metadata from. Metadata a caller builds itself, in a config
// built directly, is the caller's to check.
func (m ObjectMetadata) ApplyTo(obj client.Object) error {
	labels, err := MergeAuthoredMetadata(obj, obj.GetLabels(), m.Labels, ObjectLabelsProperty, false)
	if err != nil {
		return err
	}
	annotations, err := MergeAuthoredMetadata(obj, obj.GetAnnotations(), m.Annotations, ObjectAnnotationsProperty, false)
	if err != nil {
		return err
	}
	if len(m.Annotations) > 0 {
		if size := annotationsSize(annotations); size > apivalidation.TotalAnnotationSizeLimitB {
			return errors.Errorf("%s: with the annotations the component sets on its object, the keys and values hold %d bytes, over the %d-byte limit of an object's annotations", ObjectAnnotationsProperty, size, apivalidation.TotalAnnotationSizeLimitB)
		}
	}
	if len(m.Labels) > 0 {
		obj.SetLabels(labels)
	}
	if len(m.Annotations) > 0 {
		obj.SetAnnotations(annotations)
	}
	return nil
}

// MergeAuthoredMetadata returns a copy of own, the labels or annotations a
// config set on obj, with the authored ones added. A key own holds with another
// value is refused. property is the authored property, as the refusal names it,
// and ends in "labels" where the maps are labels; podTemplate says that they are
// those of obj's pod template and not of obj itself. Keys are read in sorted
// order, so the one refused is the same on every build.
//
// Under a transform, the refusal of a label under the component, application or
// part label's key is also a *ComponentLabelError (typeLabelConflict), except
// where the refusing config renders a sensitive value (textAlone).
func MergeAuthoredMetadata(obj client.Object, own, authored map[string]string, property string, podTemplate bool) (map[string]string, error) {
	merged := make(map[string]string, len(own)+len(authored))
	maps.Copy(merged, own)
	for _, key := range slices.Sorted(maps.Keys(authored)) {
		if set, has := own[key]; has && set != authored[key] {
			return nil, &metadataConflict{obj: obj, property: property, podTemplate: podTemplate, key: key, authored: authored[key], set: set}
		}
		merged[key] = authored[key]
	}
	return merged, nil
}

// metadataConflict is the refusal of MergeAuthoredMetadata: key is set to set,
// and authored with another value.
type metadataConflict struct {
	obj                client.Object
	property           string
	podTemplate        bool
	key, authored, set string
}

func (c *metadataConflict) Error() string {
	holder := "object"
	if c.podTemplate {
		holder = "pod template"
	}
	return fmt.Sprintf("%s[%q]: %q is not the value the component sets on its %s (%q); remove the key, or write that value", c.property, c.key, c.authored, holder, c.set)
}

// annotationsSize is the size the API server holds an object's annotations to:
// the bytes of every key and value (ValidateAnnotations,
// k8s.io/apimachinery/pkg/api/validation).
func annotationsSize(annotations map[string]string) int {
	var size int
	for key, value := range annotations {
		size += len(key) + len(value)
	}
	return size
}

// objectLabelsSchema and objectAnnotationsSchema are the declarations the
// engine adds to the schema of every type that takes the two properties.
var (
	objectLabelsSchema = PropertySchema{
		Type: PropertyTypeObject, AdditionalProperties: true,
		Description: "Labels for the object this component generates, as a map of strings. They go on the object's own metadata only: a pod template the object holds is not labelled by them (a kind that takes `podMetadata` labels its pod template with that). Refused: a key or value that is no valid label, the application or component label key with another value than the one launcher writes. A label that names another object is written as authored and does not follow a rename of that object.",
	}
	objectAnnotationsSchema = PropertySchema{
		Type: PropertyTypeObject, AdditionalProperties: true,
		Description: "Annotations for the object this component generates, as a map of strings. They go on the object's own metadata only. Refused: a key that is no valid annotation key, and annotations over the size the API server accepts.",
	}
)

// withObjectProperties returns schema plus the properties the engine reads off
// a kind component (ObjectNameProperty, ObjectLabelsProperty,
// ObjectAnnotationsProperty) when handler takes them (ComponentObjectProvider).
// schema is never mutated.
func withObjectProperties(handler any, schema map[string]PropertySchema) map[string]PropertySchema {
	if _, takes := handler.(ComponentObjectProvider); !takes {
		return schema
	}
	out := make(map[string]PropertySchema, len(schema)+3)
	maps.Copy(out, schema)
	out[ObjectNameProperty] = objectNameSchema
	out[ObjectLabelsProperty] = objectLabelsSchema
	out[ObjectAnnotationsProperty] = objectAnnotationsSchema
	return out
}

// withObjectMetadata returns component with the labels and annotations authored
// for its object read, checked and recorded (Component.ObjectMetadata), and the
// two properties removed from its properties, which are copied first when they
// hold either. selectors is what the two labels the labels are held to are made
// of; its zero value holds them to neither.
//
// Only a type that declares its object takes the two properties, and takes them
// on every component of it: an authored one, and a member a lowering rule
// emitted, whose labels are the rule's to write. Nothing is claimed for a label.
// On a type that declares no object the properties are the handler's own
// business, as any other key is: one that declares a schema without them is
// told why they are refused; one that declares them, or no schema at all, reads
// them itself.
//
// Refused, by property and key:
//
//   - a value that is no string map; a null entry is an absent one;
//   - a key or value the API server refuses: a label key or value that is none,
//     an annotation key that is none, annotations over its size limit;
//   - the application or the component label with another value than the one
//     launcher gives the component: the ownership wrapper refuses that value on
//     every object (checkComponentLabel), and this names the property that holds
//     it. It is a *ComponentLabelError as the wrapper's is, and answers to
//     ErrComponentLabelValue.
func withObjectMetadata(component Component, handler ComponentHandler, selectors selectorScope) (Component, error) {
	rawLabels, hasLabels := component.Properties[ObjectLabelsProperty]
	rawAnnotations, hasAnnotations := component.Properties[ObjectAnnotationsProperty]
	if _, takes := handler.(ComponentObjectProvider); !takes {
		p, declares := handler.(PropertySchemaProvider)
		if !declares {
			return component, nil
		}
		for _, property := range []string{ObjectAnnotationsProperty, ObjectLabelsProperty} {
			if raw, has := component.Properties[property]; !has || isNullValue(raw) {
				continue
			}
			if _, own := p.PropertySchema()[property]; !own {
				return component, errors.Errorf("%s is not supported on Component Kind %q: it sets the %s of the one object of a kind component, and this Component Kind generates no single object named after the component",
					property, component.Type, property)
			}
		}
		return component, nil
	}
	if !hasLabels && !hasAnnotations {
		return component, nil
	}
	// The handler never sees the properties, an explicit null included.
	component.Properties = maps.Clone(component.Properties)
	delete(component.Properties, ObjectLabelsProperty)
	delete(component.Properties, ObjectAnnotationsProperty)

	labels, annotations, err := readObjectMaps(rawLabels, rawAnnotations)
	if err != nil {
		return component, err
	}
	if err := checkObjectLabels(labels); err != nil {
		return component, err
	}
	owner := authoredComponent(component)
	var want map[string]string
	if selectors != (selectorScope{}) {
		want = selectors.partLabels(owner, component.Name)
	}
	for _, key := range slices.Sorted(maps.Keys(want)) {
		if got, authored := labels[key]; authored && got != want[key] {
			refusal := &ComponentLabelError{
				Refused:   ComponentLabelInLabelsProperty,
				Component: owner,
				Path:      ObjectLabelsProperty,
				Key:       key,
				Value:     got,
				Want:      want[key],
			}
			if key == ApplicationLabelKeyForDomain(selectors.domain) {
				refusal.Application = selectors.application
			}
			if key == PartLabelKeyForDomain(selectors.domain) {
				refusal.Part = component.Name
			}
			return component, refusal
		}
	}
	if err := checkObjectAnnotations(annotations); err != nil {
		return component, err
	}
	component.objectMetadata = ObjectMetadata{Labels: labels, Annotations: annotations}
	return component, nil
}

// ParseObjectMetadata reads the labels and annotations an author wrote, rawLabels
// and rawAnnotations as a document holds them, and checks them as the API server
// does: each a map of strings (a null entry is an absent one), a label key and
// value that are valid, an annotation key that is valid, and annotations within
// the size limit. A null or absent value is none. It is the check a kind
// component's `labels` and `annotations` properties get (withObjectMetadata, which
// then holds the labels to the component's own), and the `metadata` trait reads
// its two properties through it, so a kind and the trait refuse the same input
// (go-kure/launcher#1912). The refusals name the properties `labels` and
// `annotations`. Keys are read in sorted order, so the one refused is the same on
// every build. A kind runs the same three steps in a different order, with the
// component's own label checks between them, which is why they are separate
// functions.
func ParseObjectMetadata(rawLabels, rawAnnotations any) (ObjectMetadata, error) {
	labels, annotations, err := readObjectMaps(rawLabels, rawAnnotations)
	if err != nil {
		return ObjectMetadata{}, err
	}
	if err := checkObjectLabels(labels); err != nil {
		return ObjectMetadata{}, err
	}
	if err := checkObjectAnnotations(annotations); err != nil {
		return ObjectMetadata{}, err
	}
	return ObjectMetadata{Labels: labels, Annotations: annotations}, nil
}

// readObjectMaps reads the two raw properties as maps of strings (authoredStringMap).
func readObjectMaps(rawLabels, rawAnnotations any) (labels, annotations map[string]string, err error) {
	labels, err = authoredStringMap(rawLabels, ObjectLabelsProperty)
	if err != nil {
		return nil, nil, err
	}
	annotations, err = authoredStringMap(rawAnnotations, ObjectAnnotationsProperty)
	if err != nil {
		return nil, nil, err
	}
	return labels, annotations, nil
}

// checkObjectLabels refuses a label key or value the API server refuses.
func checkObjectLabels(labels map[string]string) error {
	for _, key := range slices.Sorted(maps.Keys(labels)) {
		if errs := validation.IsQualifiedName(key); len(errs) > 0 {
			return errors.Errorf("%s[%q]: not a valid label key: %s", ObjectLabelsProperty, key, strings.Join(errs, "; "))
		}
		if errs := validation.IsValidLabelValue(labels[key]); len(errs) > 0 {
			return errors.Errorf("%s[%q]: %q is not a valid label value: %s", ObjectLabelsProperty, key, labels[key], strings.Join(errs, "; "))
		}
	}
	return nil
}

// checkObjectAnnotations refuses an annotation key the API server refuses, and
// annotations over its size limit.
func checkObjectAnnotations(annotations map[string]string) error {
	for _, key := range slices.Sorted(maps.Keys(annotations)) {
		// The API server validates an annotation key in lower case
		// (ValidateAnnotations, k8s.io/apimachinery/pkg/api/validation).
		if errs := validation.IsQualifiedName(strings.ToLower(key)); len(errs) > 0 {
			return errors.Errorf("%s[%q]: not a valid annotation key: %s", ObjectAnnotationsProperty, key, strings.Join(errs, "; "))
		}
	}
	if size := annotationsSize(annotations); size > apivalidation.TotalAnnotationSizeLimitB {
		return errors.Errorf("%s: the keys and values hold %d bytes, over the %d-byte limit of an object's annotations", ObjectAnnotationsProperty, size, apivalidation.TotalAnnotationSizeLimitB)
	}
	return nil
}

// ReadObjectMetadata is the check the engine makes of the labels and annotations of
// a kind component before it asks the component's handler an endpoint or output
// question (withObjectMetadata, with no application to hold the labels to):
// component comes back with the two properties read, checked and removed, or the
// refusal the engine gives. A lowering rule that answers such a question for the kind
// it emits (DerivedDefaultsRule) calls it on the member it builds, so its answer
// refuses what the kind's refuses. handler is the kind's.
func ReadObjectMetadata(component Component, handler ComponentHandler) (Component, error) {
	return withObjectMetadata(component, handler, selectorScope{})
}

// authoredStringMap reads raw, the value of property, as a map of strings. An
// absent or null value is none, and so is a null entry, as at every other
// property. Keys are read in sorted order, so the one refused is the same on
// every build.
func authoredStringMap(raw any, property string) (map[string]string, error) {
	if isNullValue(raw) {
		return nil, nil
	}
	// Any string-keyed map, as the schema check reads an object (asObjectValue):
	// a component built in Go may hold a map[string]string.
	entries, ok := asObjectValue(raw)
	if !ok {
		return nil, errors.Errorf("%s: expected a map of strings, got %T", property, raw)
	}
	read := make(map[string]string, len(entries))
	for _, key := range slices.Sorted(maps.Keys(entries)) {
		if isNullValue(entries[key]) {
			continue
		}
		value, ok := entries[key].(string)
		if !ok {
			return nil, errors.Errorf("%s[%q]: must be a string, got %T (quote a number or a boolean)", property, key, entries[key])
		}
		read[key] = value
	}
	if len(read) == 0 {
		return nil, nil
	}
	return read, nil
}
