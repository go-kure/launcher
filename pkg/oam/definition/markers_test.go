package definition_test

import (
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/definition"
)

// The tests in this file hold the field markers of a component definition
// (go-kure/launcher#1818): a definition lists the nodes of its kind that hold a
// secret, an image, a fetch URL, a replica count, a storage size or a volume
// array, and the build holds each node to the check launcher already has for that
// class. They run over a synthetic kind (BatchJob of the example, with the spec
// below) so that every class has a node of its own.

// markerProps is the spec of the synthetic kind, written without indentation.
const markerProps = `password: {type: string}
image: {type: string}
endpoint: {type: string}
count: {type: integer}
size:
  x-kubernetes-int-or-string: true
  anyOf: [{type: integer}, {type: string}]
flag: {type: boolean}
tags:
  type: array
  items:
    x-kubernetes-int-or-string: true
    anyOf: [{type: integer}, {type: string}]
volumes:
  type: array
  items:
    type: object
    properties:
      name: {type: string}
      hostPath:
        type: object
        properties:
          path: {type: string}
workers:
  type: array
  items:
    type: object
    properties:
      image: {type: string}
groups:
  type: object
  additionalProperties:
    type: object
    properties:
      image: {type: string}
pod:
  type: object
  properties:
    token: {type: string}
    hostNetwork: {type: boolean}
    containers:
      type: array
      items:
        type: object
        properties:
          name: {type: string}
`

// allClasses is the markerClasses line of a definition that has read its CRD for every class.
const allClasses = "[secret, image, url, replicas, storage, hostPath, resources, claimSpec]"

// marker is one entry of a definition's markers list.
type marker struct{ path, class string }

// markerDef writes a definition of the synthetic kind whose CRD spec holds props, with the
// markerClasses line classes ("" leaves it out) and the markers, and returns its path.
func markerDef(t *testing.T, props, classes string, markers ...marker) string {
	t.Helper()
	def := copyExample(t)
	writeCRD(t, def, crdWithSchema(defaultsVersion("", props)))
	// The example's own markerClasses go too: the case states its own.
	cutFrom(t, def, "  # The classes of field this definition")
	var b strings.Builder
	if classes != "" {
		b.WriteString("  markerClasses: " + classes + "\n")
	}
	if len(markers) > 0 {
		b.WriteString("  markers:\n")
		for _, m := range markers {
			b.WriteString("    - path: " + m.path + "\n      class: " + m.class + "\n")
		}
	}
	data, err := os.ReadFile(def)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(def, append(data, b.String()...), 0o644); err != nil {
		t.Fatal(err)
	}
	return def
}

func loadMarkers(t *testing.T, classes string, markers ...marker) *definition.Handler {
	t.Helper()
	h, err := definition.Load(markerDef(t, markerProps, classes, markers...))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	return h
}

// markerPolicy is NoopPolicy with the constraints the classes read, each off until a case sets it.
type markerPolicy struct {
	*oam.NoopPolicy
	noSecrets     bool
	registries    []string
	maxReplicas   *int32
	maxStorage    string
	allowHostPath bool
	level         oam.ImageReferenceLevel
}

// ImageReferenceLevel makes the policy an oam.ImageReferencePolicy: unset, the default level.
func (p *markerPolicy) ImageReferenceLevel() oam.ImageReferenceLevel { return p.level }

func newMarkerPolicy(set func(*markerPolicy)) oam.EnvironmentPolicy {
	p := &markerPolicy{NoopPolicy: &oam.NoopPolicy{}}
	if set != nil {
		set(p)
	}
	return p
}

func (p *markerPolicy) AllowExplicitSecrets() bool  { return !p.noSecrets }
func (p *markerPolicy) AllowedRegistries() []string { return p.registries }
func (p *markerPolicy) MaxReplicas() *int32         { return p.maxReplicas }
func (p *markerPolicy) MaxStorageSize() string      { return p.maxStorage }
func (p *markerPolicy) AllowHostPathVolumes() bool  { return p.allowHostPath }

func replicasMax(n int32) *int32 { return &n }

// Each class refuses what the check launcher has for it refuses, where the policy bounds the class, with the
// class of that check and the path of the node in the error. The same value passes where the
// policy leaves the class free, and what the policy accepts passes under it.
func TestMarkers_EachClassIsHeldToItsCheck(t *testing.T) {
	cases := []struct {
		name   string
		class  string
		path   string
		policy func(*markerPolicy)
		off    func(*markerPolicy)
		bad    map[string]any
		good   map[string]any
		want   oam.RefusalClass
	}{
		{
			name: "secret", class: "secret", path: "spec.password",
			policy: func(p *markerPolicy) { p.noSecrets = true },
			bad:    map[string]any{"password": "hunter2"},
			good:   map[string]any{"password": ""},
			want:   oam.RefusalExplicitSecret,
		},
		{
			name: "image", class: "image", path: "spec.image",
			policy: func(p *markerPolicy) { p.registries = []string{"registry.example"} },
			bad:    map[string]any{"image": "registry.other/team/app:1.2.3"},
			good:   map[string]any{"image": "registry.example/team/app:1.2.3"},
			want:   oam.RefusalRegistry,
		},
		{
			name: "url", class: "url", path: "spec.endpoint",
			policy: func(p *markerPolicy) { p.registries = []string{"registry.example"} },
			bad:    map[string]any{"endpoint": "https://evil.example/charts"},
			good:   map[string]any{"endpoint": "https://registry.example/charts"},
			want:   oam.RefusalRegistry,
		},
		{
			name: "oci url that names no registry", class: "url", path: "spec.endpoint",
			policy: func(p *markerPolicy) { p.registries = []string{"registry.example"} },
			bad:    map[string]any{"endpoint": "oci://app"},
			good:   map[string]any{"endpoint": "oci://registry.example/team/app"},
			want:   oam.RefusalRegistry,
		},
		{
			name: "replicas", class: "replicas", path: "spec.count",
			policy: func(p *markerPolicy) { p.maxReplicas = replicasMax(3) },
			bad:    map[string]any{"count": 5},
			good:   map[string]any{"count": 3},
			want:   oam.RefusalReplicaMaximum,
		},
		{
			name: "storage as a string", class: "storage", path: "spec.size",
			policy: func(p *markerPolicy) { p.maxStorage = "10Gi" },
			bad:    map[string]any{"size": "20Gi"},
			good:   map[string]any{"size": "5Gi"},
			want:   oam.RefusalStorageMaximum,
		},
		{
			name: "storage as a number of bytes", class: "storage", path: "spec.size",
			policy: func(p *markerPolicy) { p.maxStorage = "10Gi" },
			bad:    map[string]any{"size": 21474836480},
			good:   map[string]any{"size": 1024},
			want:   oam.RefusalStorageMaximum,
		},
		{
			name: "hostPath", class: "hostPath", path: "spec.volumes",
			off:  func(p *markerPolicy) { p.allowHostPath = true },
			bad:  map[string]any{"volumes": []any{map[string]any{"name": "v", "hostPath": map[string]any{"path": "/etc"}}}},
			good: map[string]any{"volumes": []any{map[string]any{"name": "v"}}},
			want: oam.RefusalHostPath,
		},
		{
			name: "image in an array item", class: "image", path: "spec.workers[].image",
			policy: func(p *markerPolicy) { p.registries = []string{"registry.example"} },
			bad: map[string]any{"workers": []any{
				map[string]any{"image": "registry.example/team/a:1.0.0"},
				map[string]any{"image": "registry.other/team/b:1.0.0"},
			}},
			good: map[string]any{"workers": []any{map[string]any{"image": "registry.example/team/a:1.0.0"}}},
			want: oam.RefusalRegistry,
		},
		{
			name: "image in a map value", class: "image", path: "spec.groups{}.image",
			policy: func(p *markerPolicy) { p.registries = []string{"registry.example"} },
			bad:    map[string]any{"groups": map[string]any{"gpu": map[string]any{"image": "registry.other/team/b:1.0.0"}}},
			good:   map[string]any{"groups": map[string]any{"gpu": map[string]any{"image": "registry.example/team/b:1.0.0"}}},
			want:   oam.RefusalRegistry,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			h := loadMarkers(t, allClasses, marker{c.path, c.class})
			bounded := newMarkerPolicy(c.policy)
			if err := buildComponent(h, bounded, c.bad); err == nil {
				t.Fatal("a value the policy bounds was built")
			} else {
				if got, ok := classOf(err); !ok || got != c.want {
					t.Errorf("class = %q (violation %v), want %q: %v", got, ok, c.want, err)
				}
				// The error names the node, with the index or key of every array item and map value.
				want := c.path
				switch c.name {
				case "image in an array item":
					want = "spec.workers[1].image"
				case "image in a map value":
					want = `spec.groups["gpu"].image`
				}
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error %q does not name the node %q", err, want)
				}
			}
			if err := buildComponent(h, bounded, c.good); err != nil {
				t.Errorf("a value the policy accepts was refused: %v", err)
			}
			if err := buildComponent(h, bounded, map[string]any{}); err != nil {
				t.Errorf("an unset node was refused: %v", err)
			}
			free := newMarkerPolicy(c.off)
			if err := buildComponent(h, free, c.bad); err != nil {
				t.Errorf("a value was refused under a policy that leaves the class free: %v", err)
			}
		})
	}
}

// An image marker is held to the image reference level whatever else the policy sets: the level
// of a policy that names none is tagged, so an untagged image and :latest are refused.
func TestMarkers_ImageIsHeldToTheReferenceLevelUnderEveryPolicy(t *testing.T) {
	h := loadMarkers(t, allClasses, marker{"spec.image", "image"})
	for _, image := range []string{"registry.example/team/app", "registry.example/team/app:latest"} {
		err := buildComponent(h, newMarkerPolicy(nil), map[string]any{"image": image})
		if err == nil || !strings.Contains(err.Error(), "spec.image") {
			t.Errorf("image %q: err = %v, want a refusal naming spec.image", image, err)
		}
	}
}

// A node left out, null or empty has nothing to check, as a pod spec the object does not reach.
func TestMarkers_AnUnsetNodeHasNothingToCheck(t *testing.T) {
	h := loadMarkers(t, allClasses, marker{"spec.password", "secret"}, marker{"spec.workers[].image", "image"})
	strict := newMarkerPolicy(func(p *markerPolicy) { p.noSecrets = true; p.registries = []string{"registry.example"} })
	for name, props := range map[string]map[string]any{
		"no properties":          {},
		"empty password":         {"password": ""},
		"no workers":             {"workers": []any{}},
		"a worker with no image": {"workers": []any{map[string]any{}}},
	} {
		if err := buildComponent(h, strict, props); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// A definition states the classes it was checked for. One that leaves a class out is refused
// under a policy that bounds it, with a class of its own, and never passed: a policy added
// later shows as a refusal. NoopPolicy bounds two classes, image (its reference level is the
// default, tagged) and hostPath (denied unless the policy allows it), so a definition that
// states none is refused under it, and so by a build that passes no policy.
func TestMarkers_ADefinitionThatLeavesAClassOutIsRefusedWhereTheClassIsBounded(t *testing.T) {
	cases := []struct {
		name    string
		classes string
		policy  func(*markerPolicy)
		want    string // "" builds; else the class named in the refusal
	}{
		{"no markerClasses under NoopPolicy", "", nil, "image"},
		{"an empty list under NoopPolicy", "[]", nil, "image"},
		{"image only under NoopPolicy", "[image]", nil, "hostPath"},
		{"the two always-bound classes under NoopPolicy", "[image, hostPath]", nil, ""},
		{"image under the level any and no registry list", "[hostPath]", func(p *markerPolicy) { p.level = oam.ImageLevelAny }, ""},
		{"image under the level any and a registry list", "[hostPath]", func(p *markerPolicy) {
			p.level, p.registries = oam.ImageLevelAny, []string{"registry.example"}
		}, "image"},
		{"hostPath under a policy that allows it", "[image]", func(p *markerPolicy) { p.allowHostPath = true }, ""},
		{"a replica maximum the definition does not state", "[image, hostPath]", func(p *markerPolicy) { p.maxReplicas = replicasMax(3) }, "replicas"},
		{"a replica maximum it states", "[image, hostPath, replicas]", func(p *markerPolicy) { p.maxReplicas = replicasMax(3) }, ""},
		{"a storage maximum it does not state", "[image, hostPath]", func(p *markerPolicy) { p.maxStorage = "1Gi" }, "storage"},
		{"an allowlist it does not state", "[image, hostPath]", func(p *markerPolicy) { p.registries = []string{"registry.example"} }, "url"},
		{"a secret ban it does not state", "[image, hostPath]", func(p *markerPolicy) { p.noSecrets = true }, "secret"},
		{"every class", allClasses, func(p *markerPolicy) {
			p.noSecrets, p.registries, p.maxReplicas, p.maxStorage = true, []string{"registry.example"}, replicasMax(3), "1Gi"
		}, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			h := loadMarkers(t, c.classes)
			err := buildComponent(h, newMarkerPolicy(c.policy), map[string]any{})
			if c.want == "" {
				if err != nil {
					t.Fatalf("refused: %v", err)
				}
				return
			}
			if err == nil {
				t.Fatal("built")
			}
			if got, ok := classOf(err); !ok || got != oam.RefusalMarkerClassUnstated {
				t.Errorf("class = %q (violation %v), want %q: %v", got, ok, oam.RefusalMarkerClassUnstated, err)
			}
			if !strings.Contains(err.Error(), "`"+c.want+"`") {
				t.Errorf("error %q does not name the class %s", err, c.want)
			}
		})
	}
}

// What Load refuses: a marker that names no node of the CRD, a node whose declared type cannot
// hold the class, and a class or a path that is wrong.
func TestMarkers_LoadRefusals(t *testing.T) {
	cases := []struct {
		name    string
		props   string
		classes string
		markers []marker
		want    string
	}{
		{"a path that does not start with spec.", markerProps, allClasses, []marker{{"status.password", "secret"}}, "must start with spec."},
		{"a path that is only spec", markerProps, allClasses, []marker{{"spec", "secret"}}, "must start with spec."},
		{"a node the CRD does not declare", markerProps, allClasses, []marker{{"spec.nothing", "secret"}}, "the CRD declares no spec.nothing"},
		{"an unknown class", markerProps, allClasses, []marker{{"spec.password", "quantum"}}, `"quantum"`},
		{"a class that is not stated", markerProps, "[image]", []marker{{"spec.password", "secret"}}, "markerClasses"},
		{"no markerClasses at all", markerProps, "", []marker{{"spec.password", "secret"}}, "markerClasses"},
		{"the same path twice", markerProps, allClasses, []marker{{"spec.password", "secret"}, {"spec.password", "secret"}}, "listed twice"},
		{"the same path as two classes", markerProps, allClasses, []marker{{"spec.password", "secret"}, {"spec.password", "image"}}, "listed twice"},
		{"a class listed twice", markerProps, "[secret, secret]", nil, "listed twice"},
		{"an unknown class listed", markerProps, "[quantum]", nil, `"quantum"`},
		{"secret on an integer", markerProps, allClasses, []marker{{"spec.count", "secret"}}, "spec.count"},
		{"image on a boolean", markerProps, allClasses, []marker{{"spec.flag", "image"}}, "spec.flag"},
		{"url on an int-or-string", markerProps, allClasses, []marker{{"spec.size", "url"}}, "spec.size"},
		{"replicas on a string", markerProps, allClasses, []marker{{"spec.password", "replicas"}}, "spec.password"},
		{"storage on a boolean", markerProps, allClasses, []marker{{"spec.flag", "storage"}}, "spec.flag"},
		{"hostPath on a string", markerProps, allClasses, []marker{{"spec.password", "hostPath"}}, "spec.password"},
		{"hostPath on an object", markerProps, allClasses, []marker{{"spec.groups", "hostPath"}}, "spec.groups"},
		{"hostPath on an array of int-or-string items", markerProps, allClasses, []marker{{"spec.tags", "hostPath"}}, "spec.tags"},
		{"hostPath on an array of strings", markerProps, allClasses, []marker{{"spec.workers[].image", "hostPath"}}, "spec.workers[].image"},
		{"a [] on a property that is no array", markerProps, allClasses, []marker{{"spec.password[].x", "secret"}}, "spec.password"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := definition.Load(markerDef(t, c.props, c.classes, c.markers...))
			if err == nil {
				t.Fatal("loaded")
			}
			if !strings.Contains(err.Error(), c.want) {
				t.Errorf("error %q does not hold %q", err, c.want)
			}
		})
	}
}

// A marker is held to the value the API server will store: a default the CRD declares on the
// node, on an ancestor, or for an array that holds a volume is read as if the author had written
// it (go-kure/launcher#1833), and Load takes the CRD, as it refused to before the policy read defaults
// (go-kure/launcher#1811).
func TestMarkers_ReadTheDefaultsTheAPIServerApplies(t *testing.T) {
	cases := []struct {
		name   string
		props  string
		marker marker
		policy func(*markerPolicy)
		want   oam.RefusalClass // "" is accepted
	}{
		{"a secret by default", "password: {type: string, default: changeme}\n", marker{"spec.password", "secret"},
			func(p *markerPolicy) { p.noSecrets = true }, oam.RefusalExplicitSecret},
		{"a replica count by default", "count: {type: integer, default: 5}\n", marker{"spec.count", "replicas"},
			func(p *markerPolicy) { p.maxReplicas = replicasMax(3) }, oam.RefusalReplicaMaximum},
		{"a secret under an ancestor default", `pod:
  type: object
  default: {token: x}
  properties:
    token: {type: string}
`, marker{"spec.pod.token", "secret"}, func(p *markerPolicy) { p.noSecrets = true }, oam.RefusalExplicitSecret},
		{"a hostPath volume by default", `volumes:
  type: array
  default: [{name: data, hostPath: {path: /var/lib}}]
  items:
    type: object
    properties:
      name: {type: string}
      hostPath:
        type: object
        properties:
          path: {type: string}
`, marker{"spec.volumes", "hostPath"}, nil, oam.RefusalHostPath},
		{"a replica count by default within the maximum", "count: {type: integer, default: 2}\n", marker{"spec.count", "replicas"},
			func(p *markerPolicy) { p.maxReplicas = replicasMax(3) }, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			h, err := definition.Load(markerDef(t, c.props, allClasses, c.marker))
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			err = buildComponent(h, newMarkerPolicy(c.policy), map[string]any{})
			if c.want == "" {
				if err != nil {
					t.Fatalf("refused: %v", err)
				}
				return
			}
			if got, ok := classOf(err); !ok || got != c.want {
				t.Errorf("class = %q (violation %v), want %q: %v", got, ok, c.want, err)
			}
			if err != nil && !strings.Contains(err.Error(), c.marker.path) {
				t.Errorf("error %q does not name %s", err, c.marker.path)
			}
		})
	}
}

// A node the CRD leaves open says nothing about the keys below it, so a marker path through it
// loads, as a podSpecs path does, and the build judges the value found there: a secret is
// refused, and a value of the wrong kind is refused as an unreadable object.
func TestMarkers_ThroughAnOpenNode(t *testing.T) {
	const open = `template:
  type: object
  x-kubernetes-preserve-unknown-fields: true
`
	def := markerDef(t, open, allClasses, marker{"spec.template.token", "secret"})
	h, err := definition.Load(def)
	if err != nil {
		t.Fatal(err)
	}
	strict := newMarkerPolicy(func(p *markerPolicy) { p.noSecrets = true })
	err = buildComponent(h, strict, map[string]any{"template": map[string]any{"token": "hunter2"}})
	if got, ok := classOf(err); !ok || got != oam.RefusalExplicitSecret {
		t.Errorf("a secret below the open node: class = %q (violation %v), want %q: %v", got, ok, oam.RefusalExplicitSecret, err)
	}
	err = buildComponent(h, strict, map[string]any{"template": map[string]any{"token": 5}})
	if got, ok := classOf(err); !ok || got != oam.RefusalUnreadableObject {
		t.Errorf("a number where the secret goes: class = %q (violation %v), want %q: %v", got, ok, oam.RefusalUnreadableObject, err)
	}
	if err := buildComponent(h, strict, map[string]any{"template": map[string]any{"other": 5}}); err != nil {
		t.Errorf("the open node without the marked key was refused: %v", err)
	}
}

// A marker publishes the classes of its check on the top-level property that holds its path,
// beside the pod classes of a podSpecs path on the same property, and the classes join once each.
func TestMarkers_PublishTheirClassesOnTheTopLevelProperty(t *testing.T) {
	h := loadMarkers(t, allClasses,
		marker{"spec.password", "secret"},
		marker{"spec.workers[].image", "image"},
		marker{"spec.groups{}.image", "image"},
		marker{"spec.count", "replicas"},
		marker{"spec.size", "storage"},
		marker{"spec.endpoint", "url"},
		marker{"spec.volumes", "hostPath"},
		marker{"spec.pod.token", "secret"},
	)
	schema := h.PropertySchema()
	want := map[string][]oam.RefusalClass{
		"password": {oam.RefusalExplicitSecret},
		"workers":  {oam.RefusalRegistry},
		"groups":   {oam.RefusalRegistry},
		"count":    {oam.RefusalReplicaMaximum},
		"size":     {oam.RefusalStorageMaximum},
		"endpoint": {oam.RefusalRegistry},
		"volumes":  {oam.RefusalHostPath, oam.RefusalUnreadableObject},
		"pod":      {oam.RefusalExplicitSecret},
	}
	for name, classes := range want {
		if got := schema[name].BoundedBy; !slices.Equal(got, classes) {
			t.Errorf("%s: BoundedBy = %v, want %v", name, got, classes)
		}
	}
	if got := schema["flag"].BoundedBy; len(got) != 0 {
		t.Errorf("flag holds no marker, BoundedBy = %v", got)
	}
}

func TestMarkers_ShareAPropertyWithPodSpecs(t *testing.T) {
	def := markerDef(t, markerProps, allClasses, marker{"spec.pod.token", "secret"})
	data, err := os.ReadFile(def)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(def, append(data, "  podSpecs:\n    - spec.pod\n"...), 0o644); err != nil {
		t.Fatal(err)
	}
	h, err := definition.Load(def)
	if err != nil {
		t.Fatal(err)
	}
	got := h.PropertySchema()["pod"].BoundedBy
	for _, class := range []oam.RefusalClass{oam.RefusalExplicitSecret, oam.RefusalHostNamespace, oam.RefusalPrivileged, oam.RefusalHostPath, oam.RefusalUnreadableObject} {
		if !slices.Contains(got, class) {
			t.Errorf("pod BoundedBy = %v, want it to hold %q", got, class)
		}
	}
	seen := map[oam.RefusalClass]bool{}
	for _, c := range got {
		if seen[c] {
			t.Errorf("pod BoundedBy = %v lists %q twice", got, c)
		}
		seen[c] = true
	}
}
