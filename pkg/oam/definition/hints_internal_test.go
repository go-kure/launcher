package definition

import (
	"slices"
	"strings"
	"testing"

	structural "k8s.io/apiextensions-apiserver/pkg/apiserver/schema"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin/components"
)

// The hints of go-kure/launcher#1833: warnings at load for a node of the CRD that the definition does
// not cover, where a pod spec path or a marker may be wanted. They are a pure function of the schema,
// the recognition and what the definition lists, and they change no check.

// hintPaths is the sorted paths of the hints hintsOf returns for the schema below the spec, with no
// pod spec and no marker listed, and every class stated.
func hintPaths(t *testing.T, children map[string]structural.Structural, stated ...components.MarkerClass) []string {
	t.Helper()
	root := below(children)
	markers := &components.FieldMarkers{Stated: stated}
	var paths []string
	for _, h := range hintsOf(root, recognize(root), nil, markers) {
		paths = append(paths, h.Path)
	}
	return paths
}

// Rule v2 of go-kure/launcher#1828 without the URL rule: a string, an integer or a size-like field that no
// marker covers, whose name and type suggest a class.
func TestHints_FieldRules(t *testing.T) {
	str, integer := scalar("string"), scalar("integer")
	quantity := ofKind("int-or-string")
	fires := map[string]structural.Structural{
		"password":    str,
		"dbPassword":  str,
		"apiKey":      str,
		"api_key":     str,
		"access-key":  str,
		"authToken":   str,
		"credentials": str,
		"image":       str,
		"replicas":    integer,
		"size":        str,
		"storageSize": quantity,
		"sizeLimit":   str,
		"storage":     quantity,
	}
	silent := map[string]structural.Structural{
		"passwordFile":  str,     // a path to a file, not the secret
		"secretName":    str,     // names a Secret
		"tokenRef":      str,     // a reference
		"secrets":       str,     // the plural names a list of references
		"cachePolicy":   str,     // a policy
		"minReplicas":   integer, // an autoscaler bound, not the count
		"maxReplicas":   integer, // likewise
		"replicasLabel": str,     // not an integer named replicas
		"replicaCount":  integer, // another name
		"imagePullType": str,     // not a field named image
		"password2":     integer, // not a string
		"url":           str,     // no URL rule
		"endpoint":      str,     // no URL rule
		"hostPath":      open(),  // no hostPath hint
		"flag":          scalar("boolean"),
		// A credential word that does not end the name qualifies something else: noise in the pinned CRDs.
		"secretKey":             str,                                                    // a key name in a Secret (External Secrets)
		"orgSecretVisibility":   str,                                                    // a setting
		"gmsaCredentialSpec":    str,                                                    // a spec
		"externalTokenEndpoint": str,                                                    // an address
		"credentialBundlePath":  str,                                                    // a path
		"tokenFilePath":         str,                                                    // a path
		"oidcTokenFile":         str,                                                    // a file
		"rbd":                   object(map[string]structural.Structural{"image": str}), // rbd.image names a block device
	}
	if got := hintPaths(t, fires); !slices.Equal(got, sortedKeys("spec.", fires)) {
		t.Errorf("hints = %v, want one per field of %v", got, sortedKeys("spec.", fires))
	}
	if got := hintPaths(t, silent); len(got) != 0 {
		t.Errorf("hints on fields that suggest no class = %v", got)
	}
}

func sortedKeys(prefix string, m map[string]structural.Structural) []string {
	var out []string
	for k := range m {
		out = append(out, prefix+k)
	}
	slices.Sort(out)
	return out
}

// A field a marker covers, a field below a listed pod spec and one under status draw no hint.
func TestHints_FieldsAlreadyCoveredDrawNone(t *testing.T) {
	str := scalar("string")
	root := below(map[string]structural.Structural{
		"password": str,
		"image":    str,
		"pod":      podSpec(t, everything, 0),
	})
	markers := &components.FieldMarkers{
		Stated: components.MarkerClasses(),
		Fields: []components.FieldMarker{{Path: "spec.password", Class: components.MarkerSecret}},
	}
	got := hintsOf(root, recognize(root), []string{"spec.pod"}, markers)
	var paths []string
	for _, h := range got {
		paths = append(paths, h.Path)
	}
	if want := []string{"spec.image"}; !slices.Equal(paths, want) {
		t.Errorf("hints = %v, want %v (spec.password is marked; nothing below spec.pod is read)", paths, want)
	}
	// status is no spec: the walk starts below the spec.
	withStatus := object(map[string]structural.Structural{
		"spec":   object(map[string]structural.Structural{"count": scalar("integer")}),
		"status": object(map[string]structural.Structural{"replicas": scalar("integer")}),
	})
	if got := hintsOf(&withStatus, recognize(&withStatus), nil, &components.FieldMarkers{}); len(got) != 0 {
		t.Errorf("hints = %v, want none: status.replicas is no field of the spec", got)
	}
}

// Fields in arrays and maps are named in the grammar of the markers, so the hint names the path to write.
func TestHints_PathsAreInTheMarkerGrammar(t *testing.T) {
	str := scalar("string")
	got := hintPaths(t, map[string]structural.Structural{
		"workers": arrayOf(object(map[string]structural.Structural{"image": str})),
		"groups":  mapOf(object(map[string]structural.Structural{"password": str})),
	})
	if want := []string{"spec.groups{}.password", "spec.workers[].image"}; !slices.Equal(got, want) {
		t.Errorf("hints = %v, want %v", got, want)
	}
}

// What recognition found and the definition did not use: a trimmed pod spec, a node that is a pod spec
// but for a property of its own, a pod spec or marker whose path cannot be written, and a node of a marker
// class the document does not state.
func TestHints_StructuralHints(t *testing.T) {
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
	cases := []struct {
		name     string
		children map[string]structural.Structural
		stated   []components.MarkerClass
		want     map[string]string // path to a word the text holds
	}{
		{"a trimmed pod spec", map[string]structural.Structural{"foo": podSpec(t, first(8), 0)}, components.MarkerClasses(), map[string]string{"spec.foo": "podSpecs"}},
		{"a pod spec with a property of its own", map[string]structural.Structural{"foo": podSpec(t, everything, 1)}, components.MarkerClasses(), map[string]string{"spec.foo": "property of its own"}},
		{"a path that cannot be written", map[string]structural.Structural{"a.b": podSpec(t, everything, 0)}, components.MarkerClasses(), map[string]string{"spec.a.b": "cannot"}},
		{"a node of a class the document does not state", map[string]structural.Structural{"foo": resourcesNode(nil)}, nil, map[string]string{"spec.foo": "markerClasses"}},
		{"the same node when the class is stated", map[string]structural.Structural{"foo": resourcesNode(nil)}, components.MarkerClasses(), nil},
		{"a listed whole pod spec", map[string]structural.Structural{"foo": podSpec(t, everything, 0)}, components.MarkerClasses(), nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			root := below(c.children)
			got := map[string]string{}
			rec := recognize(root)
			podSpecs := rec.PodSpecs
			markers := &components.FieldMarkers{Stated: c.stated}
			addRecognizedMarkers(root, markers, rec.Markers, podSpecs, map[string][]oam.RefusalClass{})
			for _, h := range hintsOf(root, rec, podSpecs, markers) {
				if !strings.HasSuffix(h.Path, ".image") { // the image of a container below the node is a hint of its own
					got[h.Path] = h.Text
				}
			}
			if len(got) != len(c.want) {
				t.Fatalf("hints = %v, want paths %v", got, c.want)
			}
			for path, word := range c.want {
				if !strings.Contains(got[path], word) {
					t.Errorf("hint for %s = %q, want it to hold %q", path, got[path], word)
				}
			}
		})
	}
}

// The hints come in the order of their paths, whatever order the schema's map holds its properties in.
func TestHints_AreSortedByPath(t *testing.T) {
	str := scalar("string")
	children := map[string]structural.Structural{}
	for _, name := range []string{"zPassword", "aPassword", "mPassword", "bToken", "yToken", "image", "replicas"} {
		children[name] = str
	}
	children["replicas"] = scalar("integer")
	root := below(children)
	for range 20 {
		got := hintsOf(root, recognize(root), nil, &components.FieldMarkers{})
		paths := make([]string, len(got))
		for i, h := range got {
			paths[i] = h.Path
		}
		if !slices.IsSorted(paths) || len(paths) != 7 {
			t.Fatalf("hint paths = %v, want 7 in sorted order", paths)
		}
	}
}

// Over every CRD this repository pins, with no marker written and every class stated, the rule fires on
// the fields a marker belongs on (the Prometheus operator's replicas, image, bearer tokens and emptyDir size
// limit) and on none of the names the measurement showed to be noise. The positive controls make the empty
// rest mean something; the noise names are the credential words that qualify a key, a file, a spec or a path.
func TestHints_OverThePinnedCRDs(t *testing.T) {
	roots := []string{
		"testdata/upstream/argo-rollouts",
		"../builtin/components/testdata/upstream",
		"../shipped/content/definitions/crds",
		"testdata/broadcastjob/crds",
	}
	found := map[string][]string{}
	for _, root := range roots {
		for _, file := range crdFiles(t, root) {
			for key, s := range crdSchemas(t, file) {
				rec := recognize(s)
				markers := &components.FieldMarkers{Stated: components.MarkerClasses()}
				addRecognizedMarkers(s, markers, rec.Markers, rec.PodSpecs, map[string][]oam.RefusalClass{})
				for _, h := range hintsOf(s, rec, rec.PodSpecs, markers) {
					found[key] = append(found[key], h.Path)
				}
			}
		}
	}
	for _, want := range []string{"spec.replicas", "spec.image", "spec.remoteWrite[].bearerToken", "spec.storage.emptyDir.sizeLimit", "spec.thanos.image"} {
		if !slices.Contains(found["Prometheus/v1"], want) {
			t.Errorf("Prometheus/v1 hints %v lack %s", found["Prometheus/v1"], want)
		}
	}
	if !slices.Contains(found["Rollout/v1alpha1"], "spec.replicas") {
		t.Errorf("Rollout/v1alpha1 hints %v lack spec.replicas", found["Rollout/v1alpha1"])
	}
	for key, paths := range found {
		for _, path := range paths {
			for _, noise := range []string{"secretKey", "gmsaCredentialSpec", "credentialBundlePath", "externalTokenEndpoint", "orgSecretVisibility", "secretType", "oidcTokenFilePath"} {
				if strings.HasSuffix(path, "."+noise) {
					t.Errorf("%s: a hint on %s, a name the rule treats as noise", key, path)
				}
			}
		}
	}
	// None of the VictoriaMetrics, Flux or External Secrets definitions' fields that carry a marker
	// is a hint: the shipped definitions draw none (TestShippedDefinitionsDrawNoHints).
}

// A pod spec the author listed in podSpecs draws no hint to list it, trimmed or not: the advice would never
// clear.
func TestHints_AListedPodSpecDrawsNoHintToListIt(t *testing.T) {
	names := slices.Sorted(func(yield func(string) bool) {
		for name := range reference("podSpec") {
			if !yield(name) {
				return
			}
		}
	})
	kept := slices.Clone(names[:8])
	trimmed := podSpec(t, func(name string) bool { return slices.Contains(kept, name) }, 0)
	nearMiss := podSpec(t, everything, 1)
	root := below(map[string]structural.Structural{"trimmed": trimmed, "near": nearMiss})
	rec := recognize(root)
	markers := &components.FieldMarkers{Stated: components.MarkerClasses()}
	paths := func(podSpecs []string) []string {
		var out []string
		for _, h := range hintsOf(root, rec, podSpecs, markers) {
			if !strings.HasSuffix(h.Path, ".image") && !strings.Contains(h.Path, "containers[]") {
				out = append(out, h.Path)
			}
		}
		return out
	}
	if got, want := paths(nil), []string{"spec.near", "spec.trimmed"}; !slices.Equal(got, want) {
		t.Fatalf("hints with nothing listed = %v, want %v", got, want)
	}
	if got := paths([]string{"spec.trimmed", "spec.near"}); len(got) != 0 {
		t.Errorf("hints with both listed = %v, want none", got)
	}
}

// A field below a marker of a class that reads a structure (resource requirements, a claim spec, an array of
// volumes) is read by that marker's check, so no hint says that nothing covers it.
func TestHints_FieldsBelowAStructuredMarkerAreCovered(t *testing.T) {
	str := scalar("string")
	claim := object(map[string]structural.Structural{
		"resources": object(map[string]structural.Structural{
			"requests": object(map[string]structural.Structural{"storage": str}),
		}),
	})
	root := below(map[string]structural.Structural{"data": claim, "other": claim})
	markers := &components.FieldMarkers{
		Stated: components.MarkerClasses(),
		Fields: []components.FieldMarker{{Path: "spec.data", Class: components.MarkerClaimSpec}},
	}
	var paths []string
	for _, h := range hintsOf(root, recognize(root), nil, markers) {
		paths = append(paths, h.Path)
	}
	if want := []string{"spec.other.resources.requests.storage"}; !slices.Equal(paths, want) {
		t.Errorf("hints = %v, want %v: spec.data is a claimSpec marker, which checks its storage request", paths, want)
	}
}

// A marker covers what its check reads and no more: a hostPath marker reads whether a volume has a
// hostPath and never a size, so the size limit of an emptyDir below it still draws its hint, and so do the
// other fields of a claim spec that its check does not read.
func TestHints_AMarkerCoversOnlyWhatItsCheckReads(t *testing.T) {
	str := scalar("string")
	volumes := arrayOf(object(map[string]structural.Structural{
		"name":     str,
		"hostPath": open(),
		"emptyDir": object(map[string]structural.Structural{"sizeLimit": str}),
	}))
	claim := object(map[string]structural.Structural{
		"storageClassName": str,
		"resources":        object(map[string]structural.Structural{"requests": object(map[string]structural.Structural{"storage": str})}),
		"extra":            object(map[string]structural.Structural{"size": str}),
	})
	root := below(map[string]structural.Structural{"volumes": volumes, "data": claim})
	markers := &components.FieldMarkers{
		Stated: components.MarkerClasses(),
		Fields: []components.FieldMarker{
			{Path: "spec.volumes", Class: components.MarkerHostPath},
			{Path: "spec.data", Class: components.MarkerClaimSpec},
		},
	}
	var paths []string
	for _, h := range hintsOf(root, recognize(root), nil, markers) {
		paths = append(paths, h.Path)
	}
	want := []string{"spec.data.extra.size", "spec.volumes[].emptyDir.sizeLimit"}
	if !slices.Equal(paths, want) {
		t.Errorf("hints = %v, want %v (spec.data.resources.requests.storage is the claimSpec check's own field)", paths, want)
	}
}
