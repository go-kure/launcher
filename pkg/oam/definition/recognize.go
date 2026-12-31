package definition

import (
	"maps"
	"reflect"
	"slices"
	"strings"
	"sync"

	corev1 "k8s.io/api/core/v1"
	structural "k8s.io/apiextensions-apiserver/pkg/apiserver/schema"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"

	"github.com/go-kure/launcher/pkg/oam/builtin/components"
)

// Recognition reads the structural schema of a CRD for the Kubernetes structures it embeds
// (go-kure/launcher#1833), so that a definition does not have to list by hand where its pod specs
// sit. It is a pure function of the schema, and it never reads the name of a key: a node is a
// structure when it holds the anchor properties of the core/v1 type, with the same JSON kinds, and
// no property that type does not have.

const (
	// maxForeign is the most properties a node may hold that the core/v1 type does not, and still be
	// read as that type: none. The pod checks read a listed node as a native Pod, which refuses a key
	// the pod spec does not declare, and read nothing of a property the pod spec does not have, so a
	// pod spec in one would escape them. The Argo Rollouts pod template and a JobSet hold none; the
	// flat spec of a Prometheus operator kind, which mixes pod fields with at least eight of its own,
	// is not a pod spec. A definition lists a node with foreign properties by hand.
	maxForeign = 0
	// fullCoverage is the share of the type's properties a node declares to be read as the whole
	// type. A node that meets the anchor with less is trimmed: its declared fields are core/v1's, but
	// it is not listed as the whole.
	fullCoverage = 0.5
)

// recognition is what recognize found in the schema of a CRD.
type recognition struct {
	// PodSpecs are the paths of the pod spec nodes, in the grammar of spec.podSpecs, sorted.
	PodSpecs []string
	// PodTemplates are the paths of the pod template nodes, sorted.
	PodTemplates []string
	// Trimmed are the paths of nodes that meet the anchor of a pod spec but declare fewer than half of
	// its properties: not read as a pod spec, and never listed.
	Trimmed []string
	// NearMisses are the paths of nodes that meet the anchor of a pod spec and hold a property core/v1
	// does not have, or declare one of its properties with a kind it cannot hold: not read as a pod
	// spec, and never listed. A definition lists such a node by hand.
	NearMisses []string
	// Markers are the nodes outside a pod spec that hold what a marker class reads: resource
	// requirements, a claim spec, the image of a container and an array of volumes, each with its
	// class, sorted by path. A definition adds those of the classes it states, and none below a pod spec.
	Markers []recognizedMarker
	// Dropped are nodes recognition found and could not list, each with the reason.
	Dropped []dropped
	// noSpec says the schema read is that of a kind with no spec (asSpec): a hint of it names a path
	// from the object's top level and advises no path to list.
	noSpec bool
}

// recognizedMarker is a node recognition reads as a field marker of a class.
type recognizedMarker struct {
	Path  string
	Class components.MarkerClass
}

// dropped is a recognized node that is not listed.
type dropped struct{ Path, Reason string }

var (
	quantityType = reflect.TypeFor[resource.Quantity]()
	intOrStrType = reflect.TypeFor[intstr.IntOrString]()
	timeType     = reflect.TypeFor[metav1.Time]()
	microType    = reflect.TypeFor[metav1.MicroTime]()
)

// jsonKind is the JSON kind the API writes a value of type t as, in the vocabulary of a schema:
// "string", "integer", "number", "boolean", "array", "object", "int-or-string", or "any".
func jsonKind(t reflect.Type) string {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	switch t {
	case quantityType, intOrStrType:
		return "int-or-string"
	case timeType, microType:
		return "string"
	}
	switch t.Kind() {
	case reflect.String:
		return "string"
	case reflect.Bool:
		return "boolean"
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return "integer"
	case reflect.Float32, reflect.Float64:
		return "number"
	case reflect.Slice:
		if t.Elem().Kind() == reflect.Uint8 {
			return "string"
		}
		return "array"
	case reflect.Map, reflect.Struct:
		return "object"
	default:
		return "any"
	}
}

// addFields adds to props the json properties of struct type t, with the fields of an embedded
// struct (an inline one) as t's own, as encoding/json reads them.
func addFields(props map[string]string, t reflect.Type) {
	for i := range t.NumField() {
		f := t.Field(i)
		name, opts, _ := strings.Cut(f.Tag.Get("json"), ",")
		if f.Anonymous && name == "" || opts == "inline" {
			ft := f.Type
			for ft.Kind() == reflect.Pointer {
				ft = ft.Elem()
			}
			addFields(props, ft)
			continue
		}
		if name == "" || name == "-" {
			continue
		}
		props[name] = jsonKind(f.Type)
	}
}

// referenceShapes are the core/v1 types recognition compares a node with, by shape name, each as
// its json properties and their kinds, from the k8s.io/api the module links.
var referenceShapes = sync.OnceValue(func() map[string]map[string]string {
	out := map[string]map[string]string{}
	for name, t := range map[string]reflect.Type{
		"container":   reflect.TypeFor[corev1.Container](),
		"podSpec":     reflect.TypeFor[corev1.PodSpec](),
		"podTemplate": reflect.TypeFor[corev1.PodTemplateSpec](),
		"resources":   reflect.TypeFor[corev1.ResourceRequirements](),
		"claimSpec":   reflect.TypeFor[corev1.PersistentVolumeClaimSpec](),
		"volume":      reflect.TypeFor[corev1.Volume](),
	} {
		props := map[string]string{}
		addFields(props, t)
		out[name] = props
	}
	return out
})

// reference is the properties of a core/v1 shape ("container", "podSpec", "podTemplate", "resources",
// "claimSpec" or "volume") and the
// JSON kind of each. The map is the caller's.
func reference(shape string) map[string]string { return maps.Clone(referenceShapes()[shape]) }

// kindOf is the JSON kind a schema node declares, in the vocabulary of jsonKind.
func kindOf(n *structural.Structural) string {
	switch {
	case n.XIntOrString:
		return "int-or-string"
	case n.Type != "":
		return n.Type
	case len(n.Properties) > 0 || n.AdditionalProperties != nil:
		return "object"
	}
	return "any"
}

// compatible reports whether a node of the kind a schema declares can hold what the reference
// property of kind ref holds.
func compatible(ref, declared string) bool {
	switch {
	case ref == declared || ref == "any":
		return true
	case ref == "int-or-string":
		return declared == "string" || declared == "integer" || declared == "number"
	case ref == "integer":
		return declared == "number" || declared == "int-or-string"
	case ref == "string":
		return declared == "int-or-string"
	}
	return false
}

// hasProp reports whether n declares property name with a kind that can hold what the reference
// property of kind ref holds.
func hasProp(n *structural.Structural, name, ref string) bool {
	p, ok := n.Properties[name]
	return ok && compatible(ref, kindOf(&p))
}

// profile is how a node stands to a reference shape.
type profile struct {
	// anchored: the node holds the properties that identify the shape.
	anchored bool
	// foreign is the number of properties the node holds that the shape does not, or that it has
	// with a kind the shape cannot hold.
	foreign int
	// coverage is the share of the shape's properties the node declares with a compatible kind.
	coverage float64
}

// recognized reports whether the node is read as the shape, whole or trimmed.
func (p profile) recognized() bool { return p.anchored && p.foreign <= maxForeign }

// whole reports whether the node is read as the whole shape.
func (p profile) whole() bool { return p.recognized() && p.coverage >= fullCoverage }

// measure fills the foreign count (properties the shape lacks, or has with another kind) and the
// coverage of n against the reference shape.
func measure(n *structural.Structural, shape string) profile {
	ref := reference(shape)
	var p profile
	present := 0
	for name, kind := range ref {
		if hasProp(n, name, kind) {
			present++
		}
	}
	// A property the shape has and the node declares with a kind the shape cannot hold counts as
	// foreign too: authoring it would fail the pod decode, as a property of the CRD's own does. A
	// property the CRD leaves open ("any") declares no kind to contradict, as the volumes of the
	// Argo Rollouts pod spec.
	for name, prop := range n.Properties {
		kind, ok := ref[name]
		if declared := kindOf(&prop); !ok || (declared != "any" && !compatible(kind, declared)) {
			p.foreign++
		}
	}
	if len(ref) > 0 {
		p.coverage = float64(present) / float64(len(ref))
	}
	return p
}

// asContainer reads n as a core/v1 Container: an object whose anchor is a string name and a string
// image.
func asContainer(n *structural.Structural) profile {
	if kindOf(n) != "object" || len(n.Properties) == 0 {
		return profile{}
	}
	p := measure(n, "container")
	p.anchored = hasProp(n, "name", "string") && hasProp(n, "image", "string")
	return p
}

// asPodSpec reads n as a core/v1 PodSpec: an object whose anchor is a list of containers.
func asPodSpec(n *structural.Structural) profile {
	if kindOf(n) != "object" || len(n.Properties) == 0 {
		return profile{}
	}
	containers, ok := n.Properties["containers"]
	if !ok || kindOf(&containers) != "array" || containers.Items == nil {
		return profile{}
	}
	p := measure(n, "podSpec")
	p.anchored = asContainer(containers.Items).recognized()
	return p
}

// asPodTemplate reads n as a core/v1 PodTemplateSpec: an object that holds metadata and a pod spec.
func asPodTemplate(n *structural.Structural) profile {
	if kindOf(n) != "object" || len(n.Properties) == 0 {
		return profile{}
	}
	spec, ok := n.Properties["spec"]
	if !ok || !hasProp(n, "metadata", "object") {
		return profile{}
	}
	p := measure(n, "podTemplate")
	p.anchored = asPodSpec(&spec).recognized()
	return p
}

// isQuantityMap reports whether n declares a map whose values are quantities, as the limits and
// requests of a ResourceRequirements are.
func isQuantityMap(n *structural.Structural) bool {
	if kindOf(n) != "object" || n.AdditionalProperties == nil || n.AdditionalProperties.Structural == nil {
		return false
	}
	value := kindOf(n.AdditionalProperties.Structural)
	return value == "int-or-string" || value == "string"
}

// asResources reads n as a core/v1 ResourceRequirements: an object whose anchor is a map of
// quantities for both limits and requests.
func asResources(n *structural.Structural) profile {
	if kindOf(n) != "object" || len(n.Properties) == 0 {
		return profile{}
	}
	limits, hasLimits := n.Properties["limits"]
	requests, hasRequests := n.Properties["requests"]
	if !hasLimits || !hasRequests || !isQuantityMap(&limits) || !isQuantityMap(&requests) {
		return profile{}
	}
	p := measure(n, "resources")
	p.anchored = true
	return p
}

// asClaimSpec reads n as a core/v1 PersistentVolumeClaimSpec: an object whose anchor is a list of
// strings, accessModes, and a resources node that holds a map of quantities for its requests.
func asClaimSpec(n *structural.Structural) profile {
	if kindOf(n) != "object" || len(n.Properties) == 0 {
		return profile{}
	}
	modes, hasModes := n.Properties["accessModes"]
	resources, hasResources := n.Properties["resources"]
	if !hasModes || !hasResources || kindOf(&modes) != "array" || modes.Items == nil || kindOf(modes.Items) != "string" {
		return profile{}
	}
	requests, ok := resources.Properties["requests"]
	if kindOf(&resources) != "object" || !ok || !isQuantityMap(&requests) {
		return profile{}
	}
	p := measure(n, "claimSpec")
	p.anchored = true
	return p
}

// asVolumes reads n as an array of core/v1 Volumes: an array whose items are objects that hold a
// string name and a hostPath object, the volume source the policy refuses, and no property a Volume
// does not have.
func asVolumes(n *structural.Structural) profile {
	if kindOf(n) != "array" || n.Items == nil || kindOf(n.Items) != "object" || len(n.Items.Properties) == 0 {
		return profile{}
	}
	p := measure(n.Items, "volume")
	p.anchored = hasProp(n.Items, "name", "string") && hasProp(n.Items, "hostPath", "object")
	return p
}

// segment is one step of a path: a key and what to step into below it.
type segment struct{ key, step string }

// recognizer is one run of recognize.
type recognizer struct {
	root *structural.Structural
	out  recognition
}

// recognize reads the schema of a CRD, whose root holds the spec, and lists the pod specs and pod
// templates below the spec, as paths in the grammar of spec.podSpecs. For a kind with no spec it is
// given the authored fields in the place of one (asSpec). It reads declared structure only: a node
// the CRD leaves open holds nothing it can see.
func recognize(root *structural.Structural) recognition {
	r := &recognizer{root: root}
	if spec, ok := root.Properties["spec"]; ok {
		r.walk(&spec, []segment{{key: "spec"}})
	}
	slices.Sort(r.out.PodSpecs)
	slices.Sort(r.out.PodTemplates)
	slices.Sort(r.out.Trimmed)
	slices.Sort(r.out.NearMisses)
	slices.SortFunc(r.out.Markers, func(a, b recognizedMarker) int { return strings.Compare(a.Path, b.Path) })
	return r.out
}

// walk reads n, which sits at segs, and the nodes below it, a listed pod spec's included: a CRD
// default can put a pod spec below a field of a pod spec, after the authored object was checked.
// A node that is trimmed is listed in Trimmed and never as a pod spec.
func (r *recognizer) walk(n *structural.Structural, segs []segment) {
	if len(segs) >= 2 {
		if spec := asPodSpec(n); spec.recognized() {
			if spec.whole() {
				r.list(&r.out.PodSpecs, segs, true)
			} else {
				r.list(&r.out.Trimmed, segs, false)
			}
		} else if spec.anchored {
			// A pod spec but for a property of its own, or a field of another kind: not listed.
			r.list(&r.out.NearMisses, segs, false)
		}
		if asPodTemplate(n).recognized() {
			r.list(&r.out.PodTemplates, segs, false)
		}
		if asResources(n).recognized() {
			r.mark(segs, components.MarkerResources)
		}
		if asClaimSpec(n).recognized() {
			r.mark(segs, components.MarkerClaimSpec)
		}
		if asContainer(n).recognized() {
			r.mark(append(slices.Clone(segs), segment{key: "image"}), components.MarkerImage)
		}
		if asVolumes(n).recognized() {
			r.mark(segs, components.MarkerHostPath)
		}
	}
	for _, key := range slices.Sorted(maps.Keys(n.Properties)) {
		child := n.Properties[key]
		r.walk(&child, append(slices.Clone(segs), segment{key: key}))
	}
	if n.Items != nil && len(segs) > 1 {
		r.walk(n.Items, stepped(segs, "[]"))
	}
	if ap := n.AdditionalProperties; ap != nil && ap.Structural != nil && len(segs) > 1 {
		r.walk(ap.Structural, stepped(segs, "{}"))
	}
}

// mark adds the node at segs to the markers with its class, or drops it with the reason when its
// path cannot be written.
func (r *recognizer) mark(segs []segment, class components.MarkerClass) {
	var paths []string
	r.list(&paths, segs, false)
	for _, path := range paths {
		r.out.Markers = append(r.out.Markers, recognizedMarker{Path: path, Class: class})
	}
}

// stepped is segs with the last key stepped into: its items, or its map values.
func stepped(segs []segment, step string) []segment {
	out := slices.Clone(segs)
	last := &out[len(out)-1]
	last.step += step
	return out
}

// list adds the path of segs to dst, or drops it with the reason when it cannot be listed: a key
// the path grammar cannot write, an array of arrays or a map of maps, or, for a pod spec, a path
// the declared schema does not show to name an object.
func (r *recognizer) list(dst *[]string, segs []segment, podSpec bool) {
	var b strings.Builder
	for i, s := range segs {
		if i > 0 {
			b.WriteByte('.')
		}
		b.WriteString(s.key + s.step)
	}
	path := b.String()
	for _, s := range segs {
		if s.key == "" || strings.ContainsAny(s.key, ".[]{}") {
			r.out.Dropped = append(r.out.Dropped, dropped{path, "a key of the path holds a character the path grammar cannot write"})
			return
		}
		if s.step != "" && s.step != "[]" && s.step != "{}" {
			r.out.Dropped = append(r.out.Dropped, dropped{path, "the path steps into an array of arrays or a map of maps, which the path grammar cannot write"})
			return
		}
	}
	if podSpec {
		steps, err := components.ParsePodSpecPath(path)
		if err == nil {
			err = podSpecInSchema(r.root, steps)
		}
		if err != nil {
			r.out.Dropped = append(r.out.Dropped, dropped{path, err.Error()})
			return
		}
	}
	*dst = append(*dst, path)
}
