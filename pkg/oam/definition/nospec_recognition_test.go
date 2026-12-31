package definition_test

import (
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin/components"
	"github.com/go-kure/launcher/pkg/oam/definition"
)

// The tests in this file hold recognition over a kind with no spec: the fields of the object's top
// level are read for pod specs and marked fields as the fields below a spec are. A pod spec, or a
// node of a stated class, refuses the definition, since a definition of such a kind can list no
// path; every other finding is a hint that does not advise to add one.

const (
	schemaString    = "{type: string}"
	schemaContainer = "{type: object, properties: {name: {type: string}, image: {type: string}}}"
	schemaQuantity  = "{type: object, additionalProperties: {x-kubernetes-int-or-string: true}}"
	schemaResources = "{type: object, properties: {limits: " + schemaQuantity + ", requests: " + schemaQuantity + "}}"
	schemaClaimSpec = "{type: object, properties: {accessModes: {type: array, items: {type: string}}, resources: " + schemaResources + "}}"
	schemaVolumes   = "{type: array, items: {type: object, properties: {name: {type: string}, hostPath: {type: object, properties: {path: {type: string}}}}}}"
	schemaObject    = "{type: object, x-kubernetes-preserve-unknown-fields: true}"
	schemaList      = "{type: array, items: {type: object, x-kubernetes-preserve-unknown-fields: true}}"
)

// schemaPodSpec is a pod spec that declares enough of core/v1's properties to be read as the whole
// type; extra adds properties, each "name: schema".
func schemaPodSpec(extra ...string) string {
	props := []string{
		"containers: {type: array, items: " + schemaContainer + "}",
		"initContainers: " + schemaList,
		"ephemeralContainers: " + schemaList,
		"volumes: " + schemaList,
		"tolerations: " + schemaList,
		"imagePullSecrets: " + schemaList,
		"nodeSelector: " + schemaObject,
		"affinity: " + schemaObject,
		"securityContext: " + schemaObject,
	}
	for _, name := range []string{"restartPolicy", "dnsPolicy", "serviceAccountName", "serviceAccount", "nodeName", "hostname", "subdomain", "schedulerName", "priorityClassName", "runtimeClassName"} {
		props = append(props, name+": {type: string}")
	}
	for _, name := range []string{"terminationGracePeriodSeconds", "activeDeadlineSeconds", "priority"} {
		props = append(props, name+": {type: integer}")
	}
	for _, name := range []string{"automountServiceAccountToken", "hostNetwork", "hostPID", "hostIPC", "shareProcessNamespace", "enableServiceLinks"} {
		props = append(props, name+": {type: boolean}")
	}
	return "{type: object, properties: {" + strings.Join(append(props, extra...), ", ") + "}}"
}

const schemaTrimmedPodSpec = "{type: object, properties: {containers: {type: array, items: " + schemaContainer + "}, hostNetwork: {type: boolean}}}"

// gadgetWith writes the Gadget definition over a CRD that declares the fields, each "name: schema",
// beside its own, with the classes stated.
func gadgetWith(t *testing.T, classes string, fields ...string) string {
	t.Helper()
	var lines strings.Builder
	for _, f := range fields {
		lines.WriteString("          " + f + "\n")
	}
	const status = "          status: {type: object, properties: {ready: {type: boolean}}}\n"
	crd := strings.Replace(noSpecCRD("Cluster", ""), status, lines.String()+status, 1)
	return withClasses(t, noSpecDefinition(t, crd, ""), classes)
}

// withClasses rewrites the markerClasses of the definition at path.
func withClasses(t *testing.T, path, classes string) string {
	t.Helper()
	def, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	const preset = "markerClasses: [secret, image, url, replicas, storage, hostPath]"
	if !strings.Contains(string(def), preset) {
		t.Fatalf("the definition holds no %q", preset)
	}
	out := strings.Replace(string(def), preset, "markerClasses: ["+classes+"]", 1)
	if err := os.WriteFile(path, []byte(out), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// hintLines loads the definition at path and returns its hints, each with ": " before it, so that
// a wanted part can pin where the hint's path starts.
func hintLines(t *testing.T, path string) []string {
	t.Helper()
	h, err := definition.Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	var out []string
	for _, hint := range h.Hints() {
		out = append(out, ": "+hint)
	}
	return out
}

// wantHints holds that there is one hint for each of wants, each holding every part of its entry,
// and that none advises a path that a definition of a kind with no spec cannot list.
func wantHints(t *testing.T, got []string, wants ...[]string) {
	t.Helper()
	if len(got) != len(wants) {
		t.Fatalf("got %d hints, want %d:\n%s", len(got), len(wants), strings.Join(got, "\n"))
	}
	for _, want := range wants {
		if !slices.ContainsFunc(got, func(hint string) bool {
			return !slices.ContainsFunc(want, func(part string) bool { return !strings.Contains(hint, part) })
		}) {
			t.Errorf("no hint holds %q:\n%s", want, strings.Join(got, "\n"))
		}
	}
	for _, hint := range got {
		for _, advice := range []string{"add a marker", "in podSpecs", "by hand", "state it once", "spec."} {
			if strings.Contains(hint, advice) {
				t.Errorf("hint advises %q, which such a kind cannot follow: %s", advice, hint)
			}
		}
	}
}

func TestNoSpecRecognition_RefusesAPodSpec(t *testing.T) {
	cases := []struct{ name, field, want string }{
		{"the field itself", "workload: " + schemaPodSpec(), "workload is a pod spec"},
		{"a pod template", "template: {type: object, properties: {metadata: {type: object}, spec: " + schemaPodSpec() + "}}", "template.spec is a pod spec"},
		{"in an array", "workers: {type: array, items: " + schemaPodSpec() + "}", "workers[] is a pod spec"},
		{"in a map", "groups: {type: object, additionalProperties: " + schemaPodSpec() + "}", "groups{} is a pod spec"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := loadRefusal(t, gadgetWith(t, "secret, image, hostPath", c.field))
			for _, want := range []string{c.want, "declares no spec", "cannot be checked"} {
				if !strings.Contains(got, want) {
					t.Errorf("error %q does not hold %q", got, want)
				}
			}
		})
	}
}

func TestNoSpecRecognition_MarkerNodes(t *testing.T) {
	cases := []struct{ name, class, field, path string }{
		{"resource requirements", "resources", "limitsAndRequests: " + schemaResources, "limitsAndRequests"},
		{"a claim spec", "claimSpec", "claim: " + schemaClaimSpec, "claim"},
		{"a container's image", "image", "sidecar: " + schemaContainer, "sidecar.image"},
		{"an array of volumes", "hostPath", "mounts: " + schemaVolumes, "mounts"},
		{"in an array", "image", "sidecars: {type: array, items: " + schemaContainer + "}", "sidecars[].image"},
		{"in a map", "resources", "tiers: {type: object, additionalProperties: " + schemaResources + "}", "tiers{}"},
	}
	for _, c := range cases {
		t.Run(c.name+", stated", func(t *testing.T) {
			got := loadRefusal(t, gadgetWith(t, c.class, c.field))
			for _, want := range []string{c.path + " holds what a " + c.class + " marker reads", "no spec", "leave " + c.class + " out of spec.markerClasses"} {
				if !strings.Contains(got, want) {
					t.Errorf("error %q does not hold %q", got, want)
				}
			}
		})
		t.Run(c.name+", not stated", func(t *testing.T) {
			wantHints(t, hintLines(t, gadgetWith(t, "url", c.field)),
				[]string{": " + c.path + ": holds what a " + c.class + " marker reads", "no check reads it", "a policy that bounds it refuses the type at build"})
		})
	}
}

// Leaving the class out is the way out the refusal names: the type then loads, and a policy that
// bounds the class refuses it at build.
func TestNoSpecRecognition_AClassLeftOutIsRefusedAtBuildByAPolicyThatBoundsIt(t *testing.T) {
	h, err := definition.Load(gadgetWith(t, "url", "sidecar: "+schemaContainer))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	err = buildComponent(h, &oam.NoopPolicy{}, goodGadget())
	if err == nil || !strings.Contains(err.Error(), "states no marker class `image`") {
		t.Errorf("build: err = %v, want the unstated class image refused", err)
	}
}

// The resources of a claim spec are what it requests of storage: they are no resources node, as
// below a spec.
func TestNoSpecRecognition_AClaimSpecsResourcesAreNoResourcesNode(t *testing.T) {
	wantHints(t, hintLines(t, gadgetWith(t, "resources", "claim: "+schemaClaimSpec)),
		[]string{": claim: holds what a claimSpec marker reads"})
}

func TestNoSpecRecognition_TrimmedAndNearMiss(t *testing.T) {
	t.Run("a trimmed pod spec", func(t *testing.T) {
		wantHints(t, hintLines(t, gadgetWith(t, "url", "workload: "+schemaTrimmedPodSpec)),
			[]string{": workload: meets the anchor of a pod spec with fewer than half", "lists no podSpecs path", "author no pod in it"},
			[]string{": workload.containers[].image: holds what a image marker reads"})
	})
	t.Run("a near miss", func(t *testing.T) {
		wantHints(t, hintLines(t, gadgetWith(t, "url", "workload: "+schemaPodSpec("extra: "+schemaString))),
			[]string{": workload: meets the anchor of a pod spec and holds a property of its own", "lists no podSpecs path", "author no pod in it"},
			[]string{": workload.containers[].image: holds what a image marker reads"})
	})
}

func TestNoSpecRecognition_AKeyThePathCannotWriteIsAHint(t *testing.T) {
	// The pod spec and the image of its container both drop, although image is stated.
	t.Run("a pod spec", func(t *testing.T) {
		wantHints(t, hintLines(t, gadgetWith(t, "image", `"a.b": `+schemaPodSpec())),
			[]string{": a.b: recognition found a node here that it cannot list"},
			[]string{": a.b.containers[].image: recognition found a node here that it cannot list"})
	})
	t.Run("a node of a stated class", func(t *testing.T) {
		wantHints(t, hintLines(t, gadgetWith(t, "resources", `"a.b": `+schemaResources)),
			[]string{": a.b: recognition found a node here that it cannot list"})
	})
}

func TestNoSpecRecognition_FieldHints(t *testing.T) {
	got := hintLines(t, gadgetWith(t, "url",
		"password: "+schemaString,
		"image: "+schemaString,
		"replicas: {type: integer}",
		"size: {x-kubernetes-int-or-string: true}",
		"rbd: {type: object, properties: {image: "+schemaString+"}}",
	))
	var wants [][]string
	for path, class := range map[string]string{"password": "secret", "image": "image", "replicas": "replicas", "size": "storage"} {
		wants = append(wants, []string{": " + path + ": looks like a field of the " + class + " class", "no check reads it", "with " + class + " left out of markerClasses"})
	}
	wantHints(t, got, wants...)
}

// A top-level containers list is not read with its neighbours as one pod spec; its images and its
// resources are recognized one by one.
func TestNoSpecRecognition_ATopLevelContainersList(t *testing.T) {
	list := "containers: {type: array, items: {type: object, properties: {name: {type: string}, image: {type: string}, resources: " + schemaResources + "}}}"
	for _, c := range []struct{ class, path string }{{"image", "containers[].image"}, {"resources", "containers[].resources"}} {
		t.Run(c.class+" stated", func(t *testing.T) {
			got := loadRefusal(t, gadgetWith(t, c.class, list, "hostNetwork: {type: boolean}"))
			if want := c.path + " holds what a " + c.class + " marker reads"; !strings.Contains(got, want) {
				t.Errorf("error %q does not hold %q", got, want)
			}
		})
	}
	t.Run("not stated", func(t *testing.T) {
		wantHints(t, hintLines(t, gadgetWith(t, "url", list, "hostNetwork: {type: boolean}")),
			[]string{": containers[].image: holds what a image marker reads"},
			[]string{": containers[].resources: holds what a resources marker reads"})
	})
}

// A CRD with a spec gives the paths, markers and hints it gave before kinds with no spec were read.
func TestNoSpecRecognition_AKindWithASpecIsReadAsBefore(t *testing.T) {
	spec := "spec: {type: object, properties: {workload: " + schemaPodSpec() + ", sidecar: " + schemaContainer +
		", claim: " + schemaClaimSpec + ", password: " + schemaString + "}}"
	// The fixture's own required fields sit beside the spec, where a component cannot author them.
	crd := strings.NewReplacer(
		"        required: [deletionPolicy, driver]\n", "",
		"          status: {type: object", "          "+spec+"\n          status: {type: object",
	).Replace(noSpecCRD("Cluster", ""))
	h, err := definition.Load(withClasses(t, noSpecDefinition(t, crd, ""), "image, resources"))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	cfg, err := h.ToApplicationConfig(&oam.Component{Name: "web", Properties: map[string]any{}}, "demo")
	if err != nil {
		t.Fatal(err)
	}
	pc := cfg.(*components.PassthroughConfig)
	if want := []string{"spec.workload"}; !slices.Equal(pc.PodSpecPaths, want) {
		t.Errorf("PodSpecPaths = %v, want %v", pc.PodSpecPaths, want)
	}
	if want := []components.FieldMarker{{Path: "spec.sidecar.image", Class: components.MarkerImage}}; !slices.Equal(pc.Markers.Fields, want) {
		t.Errorf("Markers = %+v, want %+v", pc.Markers.Fields, want)
	}
	if got, want := h.Hints(), []string{
		"spec.claim: holds what a claimSpec marker reads, and markerClasses does not state claimSpec: state it once the CRD is read for fields of that class, and the node is held to its check",
		"spec.password: looks like a field of the secret class and no marker covers it: if it holds one, add a marker with this path and class secret (and secret to markerClasses once the CRD is read for it)",
	}; !slices.Equal(got, want) {
		t.Errorf("Hints:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// status is the cluster's: a component cannot author it, so what it holds is not read. A structural
// schema lets metadata declare only name and generateName.
func TestNoSpecRecognition_DoesNotReadAReservedNameInAnyCase(t *testing.T) {
	// No component can author a property of a reserved name in any case, so none is read.
	path := gadgetWith(t, "secret, image, hostPath",
		"Status: {type: object, properties: {workload: "+schemaPodSpec()+", password: {type: string}, sidecar: "+schemaContainer+"}}",
		"Kind: "+schemaPodSpec())
	wantHints(t, hintLines(t, path))
}

func TestNoSpecRecognition_DoesNotReadStatusOrMetadata(t *testing.T) {
	crd := strings.NewReplacer(
		"status: {type: object, properties: {ready: {type: boolean}}}",
		"status: {type: object, properties: {template: "+schemaPodSpec()+", password: {type: string}, sidecar: "+schemaContainer+"}}",
		"metadata: {type: object}", "metadata: {type: object, properties: {generateName: {type: string}}}",
	).Replace(noSpecCRD("Cluster", ""))
	wantHints(t, hintLines(t, noSpecDefinition(t, crd, "")))
}
