package definition

import (
	"bytes"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
	apiext "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions"
	apiextv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	structural "k8s.io/apiextensions-apiserver/pkg/apiserver/schema"
	sigsyaml "sigs.k8s.io/yaml"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin/components"
)

// The tests of recognize (go-kure/launcher#1833): a pure function from the structural schema of a
// CRD to the nodes that hold a Kubernetes structure. A node is a pod spec when it holds the anchor
// properties of a core/v1 PodSpec with the same JSON kinds and few foreign properties, whatever its
// key is called. A synthetic node is built from the reference shape, so the tests move with k8s.io/api.

func scalar(kind string) structural.Structural {
	return structural.Structural{Generic: structural.Generic{Type: kind}}
}

func object(props map[string]structural.Structural) structural.Structural {
	return structural.Structural{Generic: structural.Generic{Type: "object"}, Properties: props}
}

func arrayOf(items structural.Structural) structural.Structural {
	return structural.Structural{Generic: structural.Generic{Type: "array"}, Items: &items}
}

func mapOf(values structural.Structural) structural.Structural {
	n := structural.Structural{Generic: structural.Generic{Type: "object"}}
	n.AdditionalProperties = &structural.StructuralOrBool{Structural: &values}
	return n
}

// open is a node the CRD leaves open: an object with no properties that keeps unknown fields.
func open() structural.Structural {
	n := structural.Structural{Generic: structural.Generic{Type: "object"}}
	n.XPreserveUnknownFields = true
	return n
}

// ofKind is a node of the JSON kind a reference property has.
func ofKind(kind string) structural.Structural {
	switch kind {
	case "int-or-string":
		n := structural.Structural{}
		n.XIntOrString = true
		return n
	case "array":
		return arrayOf(open())
	case "object":
		return open()
	case "any":
		return structural.Structural{}
	}
	return scalar(kind)
}

// shapeNode is a node of the reference shape that keeps the properties keep accepts, and foreign
// properties the shape does not have.
func shapeNode(t *testing.T, shape string, keep func(name string) bool, foreign int) structural.Structural {
	t.Helper()
	ref := reference(shape)
	if len(ref) == 0 {
		t.Fatalf("no reference shape %q", shape)
	}
	props := map[string]structural.Structural{}
	for name, kind := range ref {
		if keep(name) {
			props[name] = ofKind(kind)
		}
	}
	for i := range foreign {
		props["foreign"+string(rune('A'+i))] = scalar("string")
	}
	return object(props)
}

func everything(string) bool { return true }

// container is a container node recognition reads: its anchor and a few more properties.
func container(t *testing.T) structural.Structural {
	return shapeNode(t, "container", func(n string) bool {
		return slices.Contains([]string{"name", "image", "command", "args", "env", "resources", "ports"}, n)
	}, 0)
}

// podSpec is a pod spec node that keeps the properties keep accepts, with foreign properties.
func podSpec(t *testing.T, keep func(string) bool, foreign int) structural.Structural {
	t.Helper()
	n := shapeNode(t, "podSpec", func(name string) bool { return name == "containers" || keep(name) }, foreign)
	n.Properties["containers"] = arrayOf(container(t))
	return n
}

// below is the root of a CRD schema whose spec holds the nodes.
func below(children map[string]structural.Structural) *structural.Structural {
	root := object(map[string]structural.Structural{"spec": object(children)})
	return &root
}

func TestRecognize_PodSpec(t *testing.T) {
	first := func(n int) func(string) bool {
		names := slices.Sorted(func(yield func(string) bool) {
			for name := range reference("podSpec") {
				if !yield(name) {
					return
				}
			}
		})
		kept := slices.Clone(names[:n])
		return func(name string) bool { return slices.Contains(kept, name) }
	}
	template := func(spec structural.Structural) structural.Structural {
		return object(map[string]structural.Structural{"metadata": open(), "spec": spec})
	}
	noContainersPod := object(map[string]structural.Structural{"hostNetwork": scalar("boolean"), "nodeSelector": mapOf(scalar("string"))})
	containersObject := podSpec(t, everything, 0)
	containersObject.Properties["containers"] = open()
	noImage := podSpec(t, everything, 0)
	noImage.Properties["containers"] = arrayOf(object(map[string]structural.Structural{"name": scalar("string")}))

	hostsPod := podSpec(t, everything, 0)
	hostsPod.Properties["sidecar"] = podSpec(t, everything, 0)
	// A CRD default can put a pod spec below a field the pod spec has, after the authored object was
	// checked, so the walk goes on below a listed pod spec.
	belowACoreField := podSpec(t, everything, 0)
	belowACoreField.Properties["securityContext"] = podSpec(t, everything, 0)
	// restartPolicy is a string in core/v1; here the CRD declares an object, which the pod decode refuses.
	wrongKind := podSpec(t, everything, 0)
	wrongKind.Properties["restartPolicy"] = open()
	// A field the CRD leaves untyped declares no kind to contradict (the volumes of the Rollout).
	untyped := podSpec(t, everything, 0)
	untyped.Properties["volumes"] = structural.Structural{}
	foreignContainer := podSpec(t, everything, 0)
	foreignContainer.Properties["containers"] = arrayOf(shapeNode(t, "container", func(n string) bool { return n == "name" || n == "image" }, 1))

	// A node that is no pod spec, or a trimmed one, is read below, so a whole pod spec in it is found.
	wrapper := podSpec(t, first(1), 0)
	wrapper.Properties["template"] = template(podSpec(t, everything, 0))

	cases := []struct {
		name         string
		children     map[string]structural.Structural
		podSpecs     []string
		podTemplates []string
		trimmed      []string
		dropped      int
	}{
		{"a full pod spec, under any key", map[string]structural.Structural{"foo": podSpec(t, everything, 0)}, []string{"spec.foo"}, nil, nil, 0},
		{"one foreign property", map[string]structural.Structural{"foo": podSpec(t, everything, 1)}, nil, nil, nil, 0},
		{"three foreign properties", map[string]structural.Structural{"foo": podSpec(t, everything, 3)}, nil, nil, nil, 0},
		// The pod checks read a listed node as a native Pod, so a node with a property of the CRD's
		// own is not listed, and a pod spec in that property is still found.
		{"a pod spec in the foreign property of another", map[string]structural.Structural{"foo": hostsPod}, []string{"spec.foo.sidecar"}, nil, nil, 0},
		{"a pod spec below a field of another", map[string]structural.Structural{"foo": belowACoreField}, []string{"spec.foo", "spec.foo.securityContext"}, nil, nil, 0},
		{"a container with a foreign property", map[string]structural.Structural{"foo": foreignContainer}, nil, nil, nil, 0},
		{"a field core/v1 declares, with another kind", map[string]structural.Structural{"foo": wrongKind}, nil, nil, nil, 0},
		{"a field core/v1 declares, left untyped", map[string]structural.Structural{"foo": untyped}, []string{"spec.foo"}, nil, nil, 0},
		{"anchored, with fewer than half the properties", map[string]structural.Structural{"foo": podSpec(t, first(8), 0)}, nil, nil, []string{"spec.foo"}, 0},
		{"the key podSpec on a node that is none", map[string]structural.Structural{"podSpec": noContainersPod}, nil, nil, nil, 0},
		{"containers that are not containers", map[string]structural.Structural{"foo": noImage}, nil, nil, nil, 0},
		{"containers declared as an open object", map[string]structural.Structural{"foo": containersObject}, nil, nil, nil, 0},
		{"an open node", map[string]structural.Structural{"foo": open()}, nil, nil, nil, 0},
		{"an array of pod specs", map[string]structural.Structural{"workers": arrayOf(podSpec(t, everything, 0))}, []string{"spec.workers[]"}, nil, nil, 0},
		{"a map of pod specs", map[string]structural.Structural{"groups": mapOf(podSpec(t, everything, 0))}, []string{"spec.groups{}"}, nil, nil, 0},
		{"a pod template", map[string]structural.Structural{"template": template(podSpec(t, everything, 0))}, []string{"spec.template.spec"}, []string{"spec.template"}, nil, 0},
		{"a whole pod spec below a node with a property of its own", map[string]structural.Structural{"foo": wrapper}, []string{"spec.foo.template.spec"}, []string{"spec.foo.template"}, nil, 0},
		// Two nodes drop: the pod spec, and the image of its container, a marker at a path below it.
		{"a key the path grammar cannot write", map[string]structural.Structural{"a.b": podSpec(t, everything, 0)}, nil, nil, nil, 2},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := recognize(below(c.children))
			if !slices.Equal(got.PodSpecs, c.podSpecs) {
				t.Errorf("PodSpecs = %v, want %v", got.PodSpecs, c.podSpecs)
			}
			if !slices.Equal(got.PodTemplates, c.podTemplates) {
				t.Errorf("PodTemplates = %v, want %v", got.PodTemplates, c.podTemplates)
			}
			if !slices.Equal(got.Trimmed, c.trimmed) {
				t.Errorf("Trimmed = %v, want %v", got.Trimmed, c.trimmed)
			}
			if len(got.Dropped) != c.dropped {
				t.Errorf("Dropped = %v, want %d", got.Dropped, c.dropped)
			}
			for _, d := range got.Dropped {
				if d.Path == "" || d.Reason == "" {
					t.Errorf("a dropped node names no path or no reason: %+v", d)
				}
			}
		})
	}
}

// The spec itself, and a node outside it, are never listed: a path names a node below spec.
func TestRecognize_ReadsBelowTheSpecOnly(t *testing.T) {
	root := object(map[string]structural.Structural{
		"spec":   podSpec(t, everything, 0),
		"status": object(map[string]structural.Structural{"pod": podSpec(t, everything, 0)}),
	})
	got := recognize(&root)
	if len(got.PodSpecs) != 0 {
		t.Errorf("PodSpecs = %v, want none", got.PodSpecs)
	}
}

// crdSchemas reads the CRD documents of the file at path: the structural schema of every version
// that has one, by "<kind>/<version>".
func crdSchemas(t *testing.T, path string) map[string]*structural.Structural {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]*structural.Structural{}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	for {
		var node yaml.Node
		if err := dec.Decode(&node); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		raw, err := yaml.Marshal(&node)
		if err != nil {
			t.Fatal(err)
		}
		var crd apiextv1.CustomResourceDefinition
		if err := sigsyaml.Unmarshal(raw, &crd); err != nil || crd.Kind != "CustomResourceDefinition" {
			continue
		}
		for _, v := range crd.Spec.Versions {
			if v.Schema == nil || v.Schema.OpenAPIV3Schema == nil {
				continue
			}
			internal := &apiext.JSONSchemaProps{}
			if err := apiextv1.Convert_v1_JSONSchemaProps_To_apiextensions_JSONSchemaProps(v.Schema.OpenAPIV3Schema, internal, nil); err != nil {
				t.Fatalf("%s: %v", path, err)
			}
			s, err := structural.NewStructural(internal)
			if err != nil {
				continue
			}
			out[crd.Spec.Names.Kind+"/"+v.Name] = s
		}
	}
	return out
}

// crdFiles lists the YAML files below dir.
func crdFiles(t *testing.T, dir string) []string {
	t.Helper()
	var files []string
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasSuffix(path, ".yaml") {
			files = append(files, path)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

// Over every CRD this repository pins, recognition finds one pod spec: the pod template of the Argo
// Rollouts Rollout. The Rollout is the control that makes the empty rest mean something: it is a CRD
// with a full pod template, and a recognizer that found nothing anywhere would fail on it.
func TestRecognize_OverThePinnedCRDs(t *testing.T) {
	roots := []string{
		"testdata/upstream/argo-rollouts",
		"../builtin/components/testdata/upstream",
		"../shipped/content/definitions/crds",
		"testdata/broadcastjob/crds",
	}
	found := map[string][]string{}
	seen := 0
	for _, root := range roots {
		for _, file := range crdFiles(t, root) {
			for key, s := range crdSchemas(t, file) {
				seen++
				if got := recognize(s); len(got.PodSpecs) > 0 {
					found[key] = got.PodSpecs
				}
			}
		}
	}
	if seen < 20 {
		t.Fatalf("read %d CRD schemas, want at least 20: the roots no longer reach the pinned CRDs", seen)
	}
	if len(found) != 1 || !slices.Equal(found["Rollout/v1alpha1"], []string{"spec.template.spec"}) {
		t.Errorf("recognized pod specs = %v over %d schemas, want only Rollout/v1alpha1: [spec.template.spec]", found, seen)
	}
}

// quantities is a map of quantities, as the limits and the requests of resource requirements are.
func quantities() structural.Structural { return mapOf(ofKind("int-or-string")) }

// resourcesNode is a node of resource requirements; extra adds properties to it.
func resourcesNode(extra map[string]structural.Structural) structural.Structural {
	props := map[string]structural.Structural{"limits": quantities(), "requests": quantities()}
	for k, v := range extra {
		props[k] = v
	}
	return object(props)
}

// claimNode is a claim spec: its access modes, and the requests of its resources.
func claimNode(extra map[string]structural.Structural) structural.Structural {
	props := map[string]structural.Structural{
		"accessModes": arrayOf(scalar("string")),
		"resources":   object(map[string]structural.Structural{"requests": quantities()}),
	}
	for k, v := range extra {
		props[k] = v
	}
	return object(props)
}

// The nodes outside a pod spec that a marker class reads: resource requirements, a claim spec, the
// image of a container and an array of volumes, each read by its shape and never by its key.
func TestRecognize_Markers(t *testing.T) {
	volumes := func(item map[string]structural.Structural) structural.Structural { return arrayOf(object(item)) }
	hostPathVolume := map[string]structural.Structural{"name": scalar("string"), "hostPath": open()}
	foreignContainer := shapeNode(t, "container", func(n string) bool { return n == "name" || n == "image" }, 1)
	cases := []struct {
		name     string
		children map[string]structural.Structural
		want     []recognizedMarker
	}{
		{"resource requirements", map[string]structural.Structural{"foo": resourcesNode(nil)}, []recognizedMarker{{"spec.foo", components.MarkerResources}}},
		{"resource requirements with claims", map[string]structural.Structural{"foo": resourcesNode(map[string]structural.Structural{"claims": arrayOf(open())})}, []recognizedMarker{{"spec.foo", components.MarkerResources}}},
		{"limits only", map[string]structural.Structural{"foo": object(map[string]structural.Structural{"limits": quantities()})}, nil},
		{"resource requirements with a property of their own", map[string]structural.Structural{"foo": resourcesNode(map[string]structural.Structural{"tier": scalar("string")})}, nil},
		{"limits and requests that are no quantities", map[string]structural.Structural{"foo": object(map[string]structural.Structural{"limits": mapOf(scalar("boolean")), "requests": mapOf(scalar("boolean"))})}, nil},
		{"a claim spec", map[string]structural.Structural{"foo": claimNode(map[string]structural.Structural{"storageClassName": scalar("string")})}, []recognizedMarker{{"spec.foo", components.MarkerClaimSpec}}},
		{"a claim spec with a property of its own", map[string]structural.Structural{"foo": claimNode(map[string]structural.Structural{"size": scalar("string")})}, nil},
		{"a claim with no access modes", map[string]structural.Structural{"foo": object(map[string]structural.Structural{"resources": object(map[string]structural.Structural{"requests": quantities()})})}, nil},
		{"a claim whose resources request nothing", map[string]structural.Structural{"foo": object(map[string]structural.Structural{"accessModes": arrayOf(scalar("string")), "resources": object(map[string]structural.Structural{"tier": scalar("string")})})}, nil},
		{"a container", map[string]structural.Structural{"foo": container(t)}, []recognizedMarker{{"spec.foo.image", components.MarkerImage}}},
		{"containers in an array", map[string]structural.Structural{"foo": arrayOf(container(t))}, []recognizedMarker{{"spec.foo[].image", components.MarkerImage}}},
		{"a container with a property of its own", map[string]structural.Structural{"foo": foreignContainer}, nil},
		{"an array of volumes", map[string]structural.Structural{"foo": volumes(hostPathVolume)}, []recognizedMarker{{"spec.foo", components.MarkerHostPath}}},
		{"volumes with no hostPath", map[string]structural.Structural{"foo": volumes(map[string]structural.Structural{"name": scalar("string"), "emptyDir": open()})}, nil},
		{"volumes with a property of their own", map[string]structural.Structural{"foo": volumes(map[string]structural.Structural{"name": scalar("string"), "hostPath": open(), "size": scalar("string")})}, nil},
		{"a name and an image that are no container", map[string]structural.Structural{"foo": object(map[string]structural.Structural{"name": scalar("string"), "image": scalar("string"), "replicas": scalar("integer")})}, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := recognize(below(c.children)).Markers; !slices.Equal(got, c.want) {
				t.Errorf("Markers = %v, want %v", got, c.want)
			}
		})
	}
}

// Over every CRD this repository pins, recognition finds markers in the Prometheus operator kinds,
// whose specs hold resource requirements, claim specs, container images and volumes outside any pod
// spec, and in the Rollout, whose containers sit below its pod spec (a definition leaves those out).
// The empty rest is the control: Flux, External Secrets and the VictoriaMetrics kinds hold none.
func TestRecognize_MarkersOverThePinnedCRDs(t *testing.T) {
	roots := []string{
		"testdata/upstream/argo-rollouts",
		"../builtin/components/testdata/upstream",
		"../shipped/content/definitions/crds",
		"testdata/broadcastjob/crds",
	}
	found := map[string][]recognizedMarker{}
	for _, root := range roots {
		for _, file := range crdFiles(t, root) {
			for key, s := range crdSchemas(t, file) {
				if got := recognize(s).Markers; len(got) > 0 {
					found[key] = got
				}
			}
		}
	}
	kinds := slices.Sorted(func(yield func(string) bool) {
		for k := range found {
			if !yield(k) {
				return
			}
		}
	})
	if want := []string{"Alertmanager/v1", "Prometheus/v1", "Rollout/v1alpha1", "ThanosRuler/v1"}; !slices.Equal(kinds, want) {
		t.Fatalf("kinds with markers = %v, want %v", kinds, want)
	}
	for _, want := range []recognizedMarker{
		{"spec.resources", components.MarkerResources},
		{"spec.containers[].image", components.MarkerImage},
		{"spec.storage.volumeClaimTemplate.spec", components.MarkerClaimSpec},
		{"spec.volumes", components.MarkerHostPath},
	} {
		if !slices.Contains(found["Prometheus/v1"], want) {
			t.Errorf("Prometheus/v1 markers %v lack %v", found["Prometheus/v1"], want)
		}
	}
}

// A definition adds the markers recognition found for the classes it states, and none below a pod
// spec, none whose path an author wrote already, and none for the resources of a claim spec.
func TestAddRecognizedMarkers(t *testing.T) {
	root := below(map[string]structural.Structural{
		"foo":   resourcesNode(nil),
		"bar":   claimNode(nil),
		"claim": claimNode(nil),
		"pod":   podSpec(t, everything, 0),
		// A claim spec the author marked whose schema omits accessModes, so recognition does not read it
		// as one: the resources below it are still its claim's, and no marker of their own.
		"adhoc": object(map[string]structural.Structural{"resources": resourcesNode(nil)}),
	})
	found := []recognizedMarker{
		{"spec.adhoc.resources", components.MarkerResources},
		{"spec.bar", components.MarkerClaimSpec},
		{"spec.claim", components.MarkerClaimSpec},
		{"spec.claim.resources", components.MarkerResources},
		{"spec.foo", components.MarkerResources},
		{"spec.foo.image", components.MarkerImage}, // a path the CRD does not show
		{"spec.pod.containers[].resources", components.MarkerResources},
		{"spec.pod.containers[].image", components.MarkerImage},
	}
	// The image class is stated, so spec.foo.image reaches the check of the schema, which shows no such node.
	markers := &components.FieldMarkers{
		Stated: []components.MarkerClass{components.MarkerResources, components.MarkerClaimSpec, components.MarkerImage},
		Fields: []components.FieldMarker{
			{Path: "spec.foo", Class: components.MarkerResources},
			{Path: "spec.adhoc", Class: components.MarkerClaimSpec},
		},
	}
	bounds := map[string][]oam.RefusalClass{}
	addRecognizedMarkers(root, markers, found, []string{"spec.pod"}, bounds)
	want := []components.FieldMarker{
		{Path: "spec.foo", Class: components.MarkerResources},
		{Path: "spec.adhoc", Class: components.MarkerClaimSpec},
		{Path: "spec.bar", Class: components.MarkerClaimSpec},
		{Path: "spec.claim", Class: components.MarkerClaimSpec},
	}
	if !slices.Equal(markers.Fields, want) {
		t.Errorf("Fields = %v, want %v", markers.Fields, want)
	}
	for _, holder := range []string{"bar", "claim"} {
		if !slices.Equal(bounds[holder], components.MarkerBounds(components.MarkerClaimSpec)) {
			t.Errorf("bounds[%s] = %v", holder, bounds[holder])
		}
	}
	if _, ok := bounds["foo"]; ok {
		t.Errorf("bounds[foo] = %v, want none: the marker was the author's", bounds["foo"])
	}
}
