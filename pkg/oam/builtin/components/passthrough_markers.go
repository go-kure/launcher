package components

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin"
)

// The fields a passthrough object holds inside a custom kind that the environment policy
// reads by class (go-kure/launcher#1818). The policy reads a custom resource only where a
// component definition says where: PodSpecPaths for the pods (go-kure/launcher#1705), and
// the markers here for a secret, an image, a fetch URL, a replica count, a storage size and a
// volume array. Each node a marker names is held to the check launcher already applies to
// that class, and the paths are the paths of PodSpecPaths (ParsePodSpecPath).

// MarkerClass names what the node of a field marker holds, and so which check it meets.
type MarkerClass string

const (
	// MarkerSecret: a string that is secret material when it is not empty. Refused under a
	// policy that forbids explicit secrets.
	MarkerSecret MarkerClass = "secret"
	// MarkerImage: an image reference. Held to the allowed registries and the image
	// reference level.
	MarkerImage MarkerClass = "image"
	// MarkerURL: a URL the build's output fetches a source from. Held to the allowed
	// registries, as the url of a Flux source is.
	MarkerURL MarkerClass = "url"
	// MarkerReplicas: a replica count. Held to the policy's replica maximum.
	MarkerReplicas MarkerClass = "replicas"
	// MarkerStorage: a storage size, a quantity written as a string or a number. Held to
	// the policy's storage maximum.
	MarkerStorage MarkerClass = "storage"
	// MarkerHostPath: an array of volumes, read as []corev1.Volume. A hostPath volume is
	// refused unless the policy allows it.
	MarkerHostPath MarkerClass = "hostPath"
	// MarkerResources: an object read as a corev1.ResourceRequirements. Held to the policy's cpu
	// and memory maxima, as the resources of a container are.
	MarkerResources MarkerClass = "resources"
	// MarkerClaimSpec: an object read as a corev1.PersistentVolumeClaimSpec. Its storage request is
	// held to the policy's storage maximum.
	MarkerClaimSpec MarkerClass = "claimSpec"
)

// MarkerClasses returns the classes in the order a refusal reads them. The slice is the caller's.
func MarkerClasses() []MarkerClass {
	return []MarkerClass{MarkerSecret, MarkerImage, MarkerURL, MarkerReplicas, MarkerStorage, MarkerHostPath, MarkerResources, MarkerClaimSpec}
}

// ParseMarkerClass reads the class name a definition document writes.
func ParseMarkerClass(name string) (MarkerClass, error) {
	c := MarkerClass(name)
	if !slices.Contains(MarkerClasses(), c) {
		return "", errors.Errorf("%q is not a marker class (secret, image, url, replicas, storage, hostPath, resources or claimSpec)", name)
	}
	return c, nil
}

// MarkerBounds are the classes of the refusals a node of class c can cause, which a
// definition publishes on the property that holds the node (oam.PropertySchema.BoundedBy).
// An image also meets the image reference level, whose refusal carries no class.
func MarkerBounds(c MarkerClass) []oam.RefusalClass {
	switch c {
	case MarkerSecret:
		return []oam.RefusalClass{oam.RefusalExplicitSecret}
	case MarkerImage, MarkerURL:
		return []oam.RefusalClass{oam.RefusalRegistry}
	case MarkerReplicas:
		return []oam.RefusalClass{oam.RefusalReplicaMaximum}
	case MarkerStorage:
		return []oam.RefusalClass{oam.RefusalStorageMaximum}
	case MarkerHostPath:
		return []oam.RefusalClass{oam.RefusalHostPath, oam.RefusalUnreadableObject}
	case MarkerResources:
		return []oam.RefusalClass{oam.RefusalResourceMaximum, oam.RefusalUnreadableObject}
	case MarkerClaimSpec:
		return []oam.RefusalClass{oam.RefusalStorageMaximum, oam.RefusalUnreadableObject}
	}
	return nil
}

// boundedBy reports whether policy p refuses some value of the class: the one test of
// "a policy that bounds a class", written once. A policy bounds the image class unless it
// holds the level any and lists no registry, and the hostPath class unless it allows
// hostPath volumes, so NoopPolicy bounds those two.
func (c MarkerClass) boundedBy(p oam.EnvironmentPolicy) bool {
	switch c {
	case MarkerSecret:
		return !oam.ExplicitSecretsAllowed(p)
	case MarkerImage:
		return len(p.AllowedRegistries()) > 0 || oam.ImageReferenceLevelOf(p) != oam.ImageLevelAny
	case MarkerURL:
		return len(p.AllowedRegistries()) > 0
	case MarkerReplicas:
		return p.MaxReplicas() != nil
	case MarkerStorage:
		return p.MaxStorageSize() != ""
	case MarkerHostPath:
		return !p.AllowHostPathVolumes()
	case MarkerResources:
		return p.MaxCPU() != "" || p.MaxMemory() != ""
	case MarkerClaimSpec:
		return p.MaxStorageSize() != ""
	}
	return false
}

// FieldMarker is one node of the object and the class of what it holds.
type FieldMarker struct {
	// Path is a path as ParsePodSpecPath reads one.
	Path  string
	Class MarkerClass
}

// FieldMarkers is what a component definition says about the fields of its kind: the
// classes it was checked for, and the nodes of those classes. A PassthroughConfig with none
// (the authored passthrough type) has no marker to check and states no class.
type FieldMarkers struct {
	// Stated are the classes the definition's author read the CRD for. An empty list says
	// that none apply. A class the policy bounds and the definition does not state is
	// refused, so a policy added later shows as a refusal and never as a silent pass.
	Stated []MarkerClass
	// Fields are the nodes, each of a stated class.
	Fields []FieldMarker
}

// parse reads the paths of the markers as ParsePodSpecPath does and reads each
// class. A marker the config holds that does not read is a defect of whoever set the
// field, so it is refused whether or not a policy is applied.
func (m *FieldMarkers) parse() ([][]PodSpecStep, error) {
	parsed := make([][]PodSpecStep, 0, len(m.Fields))
	for _, f := range m.Fields {
		if _, err := ParseMarkerClass(string(f.Class)); err != nil {
			return nil, errors.Wrapf(err, "field marker %q", f.Path)
		}
		steps, err := ParsePodSpecPath(f.Path)
		if err != nil {
			return nil, errors.Wrapf(err, "field marker path %q", f.Path)
		}
		parsed = append(parsed, steps)
	}
	return parsed, nil
}

// enforceFieldMarkers holds the nodes the markers name to the environment policy. First the
// definition has to have been checked for every class the policy bounds; then each node of
// a bounded class meets the check of its class. A node the object does not reach (an
// optional field left out, an empty array) has nothing to check, and a value of the wrong
// kind is refused as an unreadable object. A class the policy leaves free is not read.
func enforceFieldMarkers(u *unstructured.Unstructured, markers *FieldMarkers, p oam.EnvironmentPolicy, view func(map[string]any)) error {
	if markers == nil {
		return nil
	}
	parsed, err := markers.parse()
	if err != nil {
		return err
	}
	for _, class := range MarkerClasses() {
		if class.boundedBy(p) && !slices.Contains(markers.Stated, class) {
			return oam.NewPolicyRefusal(oam.RefusalMarkerClassUnstated, fmt.Sprintf(
				"the definition of %s states no marker class `%s`, which the environment policy bounds: list `%s` in markerClasses once its CRD is read for fields of that class",
				u.GetKind(), class, class))
		}
	}
	// The object is read once, at the first marker that needs it, and each marker walks that tree.
	var object map[string]any
	var unreadable unreadableFunc
	for i, field := range markers.Fields {
		if !field.Class.boundedBy(p) {
			continue
		}
		if object == nil {
			if object, unreadable, err = readableObject(u, "field", view); err != nil {
				return err
			}
		}
		err := walkObject(object, [][]PodSpecStep{parsed[i]}, func(path string, value any, unreadable unreadableFunc) error {
			return enforceMarkedValue(field.Class, path, value, u.GetKind(), p, unreadable)
		}, unreadable)
		if err != nil {
			return err
		}
	}
	return nil
}

// enforceMarkedValue is the check of one class on the value at path. The value is the JSON
// the object is emitted as, so a number is an int64 or a float64.
func enforceMarkedValue(class MarkerClass, path string, value any, kind string, p oam.EnvironmentPolicy, unreadable unreadableFunc) error {
	switch class {
	case MarkerSecret:
		s, ok := value.(string)
		if !ok {
			return unreadable("%s is not a string", path)
		}
		// An empty value is none. The message quotes nothing of the value.
		if s != "" {
			return oam.NewPolicyRefusal(oam.RefusalExplicitSecret, fmt.Sprintf(
				"%s: holds a credential in the object, and the environment policy forbids explicit secrets; name a Secret created out of band instead", path))
		}
	case MarkerImage:
		s, ok := value.(string)
		if !ok {
			return unreadable("%s is not a string", path)
		}
		if s == "" {
			return nil
		}
		if err := enforceAllowedRegistries(s, p.AllowedRegistries()); err != nil {
			return errors.Wrap(err, path)
		}
		return errors.Wrap(ValidateImageRefAt(s, oam.ImageReferenceLevelOf(p)), path)
	case MarkerURL:
		s, ok := value.(string)
		if !ok {
			return unreadable("%s is not a string", path)
		}
		switch {
		case s == "":
			return nil
		case strings.HasPrefix(s, "oci://"):
			return enforceFluxSourceOCIHost(kind, path, s, false, p)
		default:
			return enforceFluxSourceHost(kind, path, s, p)
		}
	case MarkerReplicas:
		f, ok := numberValue(value)
		if !ok || f != math.Trunc(f) {
			return unreadable("%s is not an integer", path)
		}
		// The maximum is an int32, as the API's replica count is, so a count beyond int32 is over
		// every maximum. It is compared before it is narrowed: a clamp would make 2147483648
		// equal to a maximum of 2147483647.
		if f > math.MaxInt32 {
			if limit := p.MaxReplicas(); limit != nil {
				return errors.Wrap(oam.NewPolicyRefusal(oam.RefusalReplicaMaximum,
					fmt.Sprintf("replicas %s exceeds enforced maximum %d", strconv.FormatFloat(f, 'f', -1, 64), *limit)), path)
			}
			return nil
		}
		return errors.Wrap(enforceMaxReplicas(int32(max(f, math.MinInt32)), p.MaxReplicas()), path)
	case MarkerStorage:
		var quantity string
		switch v := value.(type) {
		case string:
			quantity = v
		case int64:
			quantity = strconv.FormatInt(v, 10)
		case float64:
			f, ok := numberValue(v)
			if !ok {
				return unreadable("%s is not a quantity", path)
			}
			// A quantity may be a decimal, and a number past int64 is a quantity too.
			quantity = strconv.FormatFloat(f, 'f', -1, 64)
		default:
			return unreadable("%s is not a quantity", path)
		}
		// A string that is no quantity is refused here where a maximum is set:
		// the comparison's own refusal quotes it (go-kure/launcher#1862).
		if p.MaxStorageSize() != "" && quantity != "" {
			if err := builtin.CheckQuantityText(quantity); err != nil {
				return errors.Errorf("%s: %w", path, err)
			}
			if _, err := resource.ParseQuantity(quantity); err != nil {
				return errors.Errorf("%s: the value is no quantity", path)
			}
		}
		return errors.Wrap(enforceMaxStorageAt(quantity, p.MaxStorageSize(), path), path)
	case MarkerHostPath:
		// encoding/json matches a key to a field without case, and by Unicode folding (hostPath,
		// hostpath and hoſtPath are one field), and keeps the later of two: a null spelling after
		// hostPath would clear the hostPath the object still emits. So the keys of a volume are held
		// to the exact names a Volume declares, and a spelling that is none of them is refused
		// whatever it folds to. The decode then refuses a key nested below.
		if key, undeclared := undeclaredVolumeKey(value); undeclared {
			return unreadable("%s holds the key %q in a volume, which is no field of a volume by that exact name", path, key)
		}
		raw, err := json.Marshal(value)
		if err != nil {
			return unreadable("%s does not serialize (%v)", path, err)
		}
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.DisallowUnknownFields()
		var volumes []corev1.Volume
		if err := dec.Decode(&volumes); err != nil {
			return unreadable("%s is not a list of volumes this build can read (%v)", path, scrubDecodeError(err))
		}
		return errors.Wrap(enforceHostPathVolumes(volumes, p.AllowHostPathVolumes()), path)
	case MarkerResources:
		var res corev1.ResourceRequirements
		if err := decodeMarked(value, &res, path, unreadable); err != nil {
			return err
		}
		return errors.Wrap(enforceMaxContainerResources(res, p), path)
	case MarkerClaimSpec:
		var spec corev1.PersistentVolumeClaimSpec
		if err := decodeMarked(value, &spec, path, unreadable); err != nil {
			return err
		}
		request, ok := spec.Resources.Requests[corev1.ResourceStorage]
		if !ok {
			return nil
		}
		return errors.Wrap(enforceMaxStorageAt(request.String(), p.MaxStorageSize(), path+".resources.requests.storage"), path)
	}
	return nil
}

// decodeMarked reads the value at path into out, a pointer to a structure of the API, as strictly
// as the hostPath class reads a volume: every object key is the exact name of a field the structure
// declares (encoding/json would match a key to a field without case and keep the later of two, so a
// null spelling after the field would clear what the object still emits), and no field is unknown.
func decodeMarked(value any, out any, path string, unreadable unreadableFunc) error {
	if key, undeclared := undeclaredKey(reflect.TypeOf(out).Elem(), value); undeclared {
		return unreadable("%s holds the key %q, which is no field of that structure by that exact name", path, key)
	}
	raw, err := json.Marshal(value)
	if err != nil {
		return unreadable("%s does not serialize (%v)", path, err)
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(out); err != nil {
		return unreadable("%s is not a structure this build can read (%v)", path, scrubDecodeError(err))
	}
	return nil
}

var unmarshalerType = reflect.TypeFor[json.Unmarshaler]()

// jsonFields returns the exact names of the fields of the structure t as encoding/json reads them,
// with the fields of an embedded structure as its own, each with its type.
func jsonFields(t reflect.Type) map[string]reflect.Type {
	names := map[string]reflect.Type{}
	for i := range t.NumField() {
		field := t.Field(i)
		name, options, _ := strings.Cut(field.Tag.Get("json"), ",")
		switch {
		case field.Anonymous && name == "" || options == "inline":
			ft := field.Type
			for ft.Kind() == reflect.Pointer {
				ft = ft.Elem()
			}
			maps.Copy(names, jsonFields(ft))
		case name != "" && name != "-":
			names[name] = field.Type
		}
	}
	return names
}

// undeclaredKey returns the first key, in key order, of an object in value that is not the exact name
// of a field of the Go type t at that place, and so decides which spelling decodes. A type that reads
// itself (a Quantity) is a leaf.
func undeclaredKey(t reflect.Type, value any) (string, bool) {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if reflect.PointerTo(t).Implements(unmarshalerType) {
		return "", false
	}
	switch t.Kind() {
	case reflect.Struct:
		fields := jsonFields(t)
		object, _ := value.(map[string]any)
		for _, key := range slices.Sorted(maps.Keys(object)) {
			ft, known := fields[key]
			if !known {
				return key, true
			}
			if bad, undeclared := undeclaredKey(ft, object[key]); undeclared {
				return bad, true
			}
		}
	case reflect.Slice:
		items, _ := value.([]any)
		for _, item := range items {
			if bad, undeclared := undeclaredKey(t.Elem(), item); undeclared {
				return bad, true
			}
		}
	case reflect.Map:
		object, _ := value.(map[string]any)
		for _, key := range slices.Sorted(maps.Keys(object)) {
			if bad, undeclared := undeclaredKey(t.Elem(), object[key]); undeclared {
				return bad, true
			}
		}
	default:
		// A scalar holds no key.
	}
	return "", false
}

// volumeFieldNames are the keys of a corev1.Volume as the API reads them, by exact name: its
// name and the field of each volume source, which the type embeds without a name, so that
// encoding/json reads its fields as its own.
var volumeFieldNames = sync.OnceValue(func() map[string]bool {
	names := map[string]bool{}
	var add func(t reflect.Type)
	add = func(t reflect.Type) {
		for i := range t.NumField() {
			field := t.Field(i)
			name, options, _ := strings.Cut(field.Tag.Get("json"), ",")
			switch {
			case field.Anonymous && name == "" || options == "inline":
				add(field.Type)
			case name != "" && name != "-":
				names[name] = true
			}
		}
	}
	add(reflect.TypeFor[corev1.Volume]())
	return names
})

// undeclaredVolumeKey returns the first key, in key order, of an item of the array value that is
// not the exact name of a field of a volume.
func undeclaredVolumeKey(value any) (string, bool) {
	items, _ := value.([]any)
	for _, item := range items {
		fields, _ := item.(map[string]any)
		for _, key := range slices.Sorted(maps.Keys(fields)) {
			if !volumeFieldNames()[key] {
				return key, true
			}
		}
	}
	return "", false
}

// numberValue reads a JSON number, as a float64 where it is one and as the nearest float64
// where it is an int64: a comparison with a maximum that is an int32 or a quantity loses
// nothing by that, since a count or a size that large is over any maximum either way.
func numberValue(v any) (float64, bool) {
	switch n := v.(type) {
	case int64:
		return float64(n), true
	case float64:
		if !math.IsInf(n, 0) && !math.IsNaN(n) {
			return n, true
		}
	}
	return 0, false
}
