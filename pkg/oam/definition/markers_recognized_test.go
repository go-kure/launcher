package definition_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/definition"
)

// Markers recognition finds (go-kure/launcher#1833): a node below the spec that holds resource
// requirements or a claim spec is held to its class's check with no marker written, once the
// definition states the class. Recognition states no class.

// recognizedProps is the spec of a synthetic kind with a node of resource requirements and a node
// that is a claim spec, written without indentation, and no marker in the document.
const recognizedProps = `sidecar:
  type: object
  properties:
    limits:
      type: object
      additionalProperties: {x-kubernetes-int-or-string: true, anyOf: [{type: integer}, {type: string}]}
    requests:
      type: object
      additionalProperties: {x-kubernetes-int-or-string: true, anyOf: [{type: integer}, {type: string}]}
data:
  type: object
  properties:
    accessModes: {type: array, items: {type: string}}
    resources:
      type: object
      properties:
        requests:
          type: object
          additionalProperties: {x-kubernetes-int-or-string: true, anyOf: [{type: integer}, {type: string}]}
`

func loadRecognizedMarkers(t *testing.T, classes string) *definition.Handler {
	t.Helper()
	h, err := definition.Load(markerDef(t, recognizedProps, classes))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	return h
}

// A recognized resources node and claim spec are refused as a hand-written marker is refused, with
// the class of the check and the path of the node, and the same value passes under the maxima.
func TestRecognizedMarkers_AreHeldToTheirChecks(t *testing.T) {
	h := loadRecognizedMarkers(t, allClasses)
	cases := []struct {
		name string
		spec map[string]any
		want oam.RefusalClass // "" accepts
		node string
	}{
		{"cpu over the maximum", map[string]any{"sidecar": map[string]any{"limits": map[string]any{"cpu": "4"}}}, oam.RefusalResourceMaximum, "spec.sidecar"},
		{"memory over the maximum", map[string]any{"sidecar": map[string]any{"requests": map[string]any{"memory": "4Gi"}}}, oam.RefusalResourceMaximum, "spec.sidecar"},
		{"resources under the maxima", map[string]any{"sidecar": map[string]any{"limits": map[string]any{"cpu": "1"}}}, "", ""},
		{"storage over the maximum", map[string]any{"data": map[string]any{"resources": map[string]any{"requests": map[string]any{"storage": "20Gi"}}}}, oam.RefusalStorageMaximum, "spec.data"},
		{"storage under the maximum", map[string]any{"data": map[string]any{"resources": map[string]any{"requests": map[string]any{"storage": "5Gi"}}}}, "", ""},
		// What a claim spec requests below resources is storage, not the cpu of a container: the node is
		// no resources marker, so a cpu request there is not read against the cpu maximum.
		{"a cpu request below the resources of a claim spec", map[string]any{"data": map[string]any{"resources": map[string]any{"requests": map[string]any{"cpu": "8"}}}}, "", ""},
		{"neither node authored", map[string]any{}, "", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := buildComponent(h, strictPolicy(), c.spec)
			if c.want == "" {
				if err != nil {
					t.Fatalf("refused: %v", err)
				}
				return
			}
			if got, ok := classOf(err); !ok || got != c.want {
				t.Fatalf("class = %q (violation %v), want %q: %v", got, ok, c.want, err)
			}
			if !strings.Contains(err.Error(), c.node) {
				t.Errorf("error %q does not name the node %s", err, c.node)
			}
		})
	}
}

// Recognition states no class: a definition that leaves a class out is refused where the policy
// bounds it, whatever nodes recognition finds, and the properties publish the classes of the nodes.
func TestRecognizedMarkers_AClassTheDefinitionLeavesOutStaysRefused(t *testing.T) {
	h := loadRecognizedMarkers(t, "[secret, image, url, replicas, storage, hostPath]")
	err := buildComponent(h, strictPolicy(), map[string]any{})
	if got, ok := classOf(err); !ok || got != oam.RefusalMarkerClassUnstated {
		t.Fatalf("class = %q (violation %v), want %q: %v", got, ok, oam.RefusalMarkerClassUnstated, err)
	}
}

func TestRecognizedMarkers_PublishTheClassesOfTheirProperty(t *testing.T) {
	h := loadRecognizedMarkers(t, allClasses)
	for property, want := range map[string]oam.RefusalClass{"sidecar": oam.RefusalResourceMaximum, "data": oam.RefusalStorageMaximum} {
		if got := h.PropertySchema()[property].BoundedBy; !slices.Contains(got, want) || !slices.Contains(got, oam.RefusalUnreadableObject) {
			t.Errorf("property %s publishes %v, want %q and %q", property, got, want, oam.RefusalUnreadableObject)
		}
	}
	// With the class left out the node is not added, so the property publishes nothing for it.
	h = loadRecognizedMarkers(t, "[secret]")
	if got := h.PropertySchema()["sidecar"].BoundedBy; len(got) != 0 {
		t.Errorf("a class that is not stated: property sidecar publishes %v, want none", got)
	}
}
