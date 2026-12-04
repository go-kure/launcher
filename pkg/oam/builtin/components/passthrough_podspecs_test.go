package components_test

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin/components"
)

func TestParsePodSpecPath(t *testing.T) {
	valid := map[string][]components.PodSpecStep{
		"spec.template.spec":             {{Key: "spec"}, {Key: "template"}, {Key: "spec"}},
		"spec.workers[].template.spec":   {{Key: "spec"}, {Key: "workers", Items: true}, {Key: "template"}, {Key: "spec"}},
		"spec.groups{}.template.spec":    {{Key: "spec"}, {Key: "groups", Values: true}, {Key: "template"}, {Key: "spec"}},
		"spec.a[].b{}":                   {{Key: "spec"}, {Key: "a", Items: true}, {Key: "b", Values: true}},
		"spec.driver.template":           {{Key: "spec"}, {Key: "driver"}, {Key: "template"}},
		"spec.template.spec.initPods[]x": nil,
	}
	for path, want := range valid {
		steps, err := components.ParsePodSpecPath(path)
		if want == nil {
			if err == nil {
				t.Errorf("%q: parsed as %v, want a refusal", path, steps)
			}
			continue
		}
		if err != nil {
			t.Errorf("%q: %v", path, err)
		} else if !reflect.DeepEqual(steps, want) {
			t.Errorf("%q: %v, want %v", path, steps, want)
		}
	}
	for _, path := range []string{"", "spec", "template.spec", "spec..x", "spec.a[b].c", "spec[].x", "spec{}.x", "spec.[].x", "spec.a.", "Spec.a"} {
		if steps, err := components.ParsePodSpecPath(path); err == nil {
			t.Errorf("%q: parsed as %v, want a refusal", path, steps)
		}
	}
}

// podSpecObject is an object of a kind outside kure's scheme, so the pod check
// reads nothing of it unless PodSpecPaths says where its pods sit.
func podSpecObject(spec map[string]any) map[string]any {
	return map[string]any{"apiVersion": "example.io/v1", "kind": "Fleet", "metadata": map[string]any{"name": "fleet"}, "spec": spec}
}

func podSpecConfig(t *testing.T, object map[string]any, paths ...string) *components.PassthroughConfig {
	t.Helper()
	cfg, err := (&components.PassthroughHandler{}).ToApplicationConfig(&oam.Component{Name: "fleet", Type: "passthrough", Properties: map[string]any{"object": object}}, "demo")
	if err != nil {
		t.Fatal(err)
	}
	c := cfg.(*components.PassthroughConfig)
	c.PodSpecPaths = paths
	return c
}

func badPod() map[string]any {
	return map[string]any{"containers": []any{map[string]any{
		"name": "app", "image": "registry.example/app:1",
		"securityContext": map[string]any{"privileged": true},
	}}}
}

func cleanPodSpec() map[string]any {
	return map[string]any{"containers": []any{map[string]any{"name": "app", "image": "registry.example/app:1"}}}
}

func TestPassthroughPodSpecPaths(t *testing.T) {
	workers := func(specs ...map[string]any) map[string]any {
		var items []any
		for _, s := range specs {
			items = append(items, map[string]any{"template": map[string]any{"spec": s}})
		}
		return map[string]any{"workers": items}
	}
	groups := func(m map[string]map[string]any) map[string]any {
		out := map[string]any{}
		for k, s := range m {
			out[k] = map[string]any{"template": map[string]any{"spec": s}}
		}
		return map[string]any{"groups": out}
	}
	cases := []struct {
		name   string
		object map[string]any
		paths  []string
		want   string // "" is accepted; else the text of the refusal
		class  oam.RefusalClass
	}{
		{"no paths reads no pod", podSpecObject(workers(badPod())), nil, "", ""},
		{"a clean item", podSpecObject(workers(cleanPodSpec())), []string{"spec.workers[].template.spec"}, "", ""},
		{"the second item", podSpecObject(workers(cleanPodSpec(), badPod())), []string{"spec.workers[].template.spec"}, "spec.workers[1].template.spec", oam.RefusalPrivileged},
		{"a map value", podSpecObject(groups(map[string]map[string]any{"a": cleanPodSpec(), "gpu": badPod()})), []string{"spec.groups{}.template.spec"}, `spec.groups["gpu"].template.spec`, oam.RefusalPrivileged},
		{"a key the object lacks", podSpecObject(map[string]any{}), []string{"spec.workers[].template.spec"}, "", ""},
		{"an empty array", podSpecObject(map[string]any{"workers": []any{}}), []string{"spec.workers[].template.spec"}, "", ""},
		{"a node that is no object", podSpecObject(map[string]any{"template": map[string]any{"spec": "pod"}}), []string{"spec.template.spec"}, "spec.template.spec is not an object", oam.RefusalUnreadableObject},
		{"an array that is no array", podSpecObject(map[string]any{"workers": "many"}), []string{"spec.workers[].template.spec"}, "spec.workers is not a list", oam.RefusalUnreadableObject},
		{"a map that is no map", podSpecObject(map[string]any{"groups": []any{}}), []string{"spec.groups{}.template.spec"}, "spec.groups is not a map", oam.RefusalUnreadableObject},
		{"a Go value", podSpecObject(map[string]any{"workers": []map[string]any{{"template": map[string]any{"spec": badPod()}}}}), []string{"spec.workers[].template.spec"}, "spec.workers[0].template.spec", oam.RefusalPrivileged},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := podSpecConfig(t, c.object, c.paths...).ApplyPolicy(ptStrictPolicy())
			switch {
			case c.want == "" && err != nil:
				t.Fatalf("refused: %v", err)
			case c.want == "":
				return
			case err == nil:
				t.Fatal("accepted")
			case !strings.Contains(err.Error(), c.want):
				t.Errorf("error %q does not hold %q", err, c.want)
			}
			var refusal *oam.PolicyRefusal
			if !errors.As(err, &refusal) || refusal.Class != c.class {
				t.Errorf("refusal %v, want class %q", refusal, c.class)
			}
		})
	}
}

// A path the config holds that does not read is refused whether or not a policy is
// applied, since the field is set by code and a wrong one checks nothing.
func TestPassthroughPodSpecPaths_AMalformedPathIsRefused(t *testing.T) {
	cfg := podSpecConfig(t, podSpecObject(map[string]any{}), "template.spec")
	if _, err := cfg.Generate(nil); err == nil || !strings.Contains(err.Error(), `pod spec path "template.spec"`) {
		t.Errorf("Generate with a malformed path: %v", err)
	}
	if err := cfg.ApplyPolicy(ptStrictPolicy()); err == nil {
		t.Error("ApplyPolicy accepted a malformed path")
	}
}

// One path that cannot be read must not switch off the refusals every other node
// meets whatever the policy: a direct Generate with no policy applied still refuses
// the duplicate container name in the readable node.
func TestPassthroughPodSpecPaths_AnUnreadablePathLeavesTheOtherNodesChecked(t *testing.T) {
	duplicate := map[string]any{"containers": []any{
		map[string]any{"name": "app", "image": "registry.example/a:1"},
		map[string]any{"name": "app", "image": "registry.example/b:1"},
	}}
	object := podSpecObject(map[string]any{"good": duplicate, "bad": "not a pod", "items": []any{duplicate, "not a pod"}})
	for _, paths := range [][]string{
		{"spec.good", "spec.bad"},
		{"spec.bad", "spec.good"},
		{"spec.items[]"},
	} {
		cfg := podSpecConfig(t, object, paths...)
		if _, err := cfg.Generate(nil); err == nil || !strings.Contains(err.Error(), "app") {
			t.Errorf("paths %v: Generate with no policy = %v, want the duplicate container name refused", paths, err)
		}
	}
	// And under a policy the unreadable node is still refused as such.
	err := podSpecConfig(t, podSpecObject(map[string]any{"good": cleanPodSpec(), "bad": "not a pod"}), "spec.good", "spec.bad").ApplyPolicy(ptStrictPolicy())
	var refusal *oam.PolicyRefusal
	if !errors.As(err, &refusal) || refusal.Class != oam.RefusalUnreadableObject {
		t.Errorf("ApplyPolicy = %v, want an unreadable-object refusal", err)
	}
}

func TestPodSpecBounds(t *testing.T) {
	want := []oam.RefusalClass{
		oam.RefusalHostNamespace, oam.RefusalPrivileged, oam.RefusalHostPath, oam.RefusalContainerCapability,
		oam.RefusalRegistry, oam.RefusalResourceMaximum, oam.RefusalStorageMaximum,
		// A credential header in a probe or lifecycle hook (go-kure/launcher#1860).
		oam.RefusalExplicitSecret, oam.RefusalUnreadableObject,
	}
	got := oam.DeclareBounds(map[string]oam.PropertySchema{"x": {}}, map[string][]oam.RefusalClass{"x": components.PodSpecBounds()})["x"].BoundedBy
	if !reflect.DeepEqual(got, want) {
		t.Errorf("PodSpecBounds publishes %v, want %v", got, want)
	}
}
