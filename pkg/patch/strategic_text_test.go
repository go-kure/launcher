package patch

import (
	"fmt"
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/errors"
)

// The tests below pin go-kure/launcher#2131: a strategic merge patch goes through JSON,
// which replaces each byte that is not UTF-8 with U+FFFD and says nothing, so a resource
// or a patch that holds such a text is refused with the path of the field, on both routes.

func notTextWant(where, holds, path string) string {
	return fmt.Sprintf("%s holds %s that is not UTF-8 at %s, and a strategic merge patch goes through JSON, which would replace its bytes", where, holds, path)
}

var notTextPlacements = []struct {
	name  string
	spec  func() map[string]any
	holds string
	path  string
}{
	{"value", func() map[string]any { return map[string]any{"value": "\xff"} }, "a text", "spec.value"},
	{"list item", func() map[string]any {
		return map[string]any{"extra": []any{map[string]any{"name": "a", "value": "a\xff"}}}
	}, "a text", "spec.extra[0].value"},
	{"key", func() map[string]any { return map[string]any{"\xff": "a"} }, "a key", `spec."\xff"`},
	{"under an empty key", func() map[string]any { return map[string]any{"": map[string]any{"k": "\xff"}} }, "a text", `spec."".k`},
}

// The structure check does not enter a map[any]any, so the walk for text is the one that
// meets such a depth. It must not pass what it does not read.
func TestStrategicMergePatch_RefusesTextItCannotReachThroughAMapOfAnyKeys(t *testing.T) {
	deep := any("\xff")
	for range maxDepth + 1 {
		deep = []any{deep}
	}
	for _, apiVersion := range []string{"example.dev/v1", "v1"} {
		kind := "Widget"
		var lookup KindLookup
		if apiVersion == "v1" {
			var err error
			if lookup, err = DefaultKindLookup(); err != nil {
				t.Fatal(err)
			}
			kind = "ConfigMap"
		}
		resource := nonFiniteResource(apiVersion, kind, map[string]any{})
		err := ApplyStrategicMergePatch(resource, map[string]any{"data": map[any]any{"k": deep}}, lookup)
		if !errors.Is(err, errTooDeep) {
			t.Errorf("%s: error %v is not errTooDeep", kind, err)
		}
	}
}

// yaml.v3 gives a mapping with a !!binary key the type map[any]any, which only a patch
// holds: the loader of resources gives every mapping string keys.
func TestStrategicMergePatch_NamesABinaryKeyOfAPatchFile(t *testing.T) {
	specs, err := LoadPatchFile(strings.NewReader("- target: x\n  type: strategic\n  patch:\n    data:\n      !!binary /w==: x\n"))
	if err != nil {
		t.Fatal(err)
	}
	resource := nonFiniteResource("example.dev/v1", "Widget", map[string]any{})
	err = ApplyStrategicMergePatch(resource, specs[0].Strategic.Patch, nil)
	if want := notTextWant("the patch", "a key", `data."\xff"`); err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("error %v lacks %q", err, want)
	}
}

func TestStrategicMergePatch_RefusesTextThatIsNotUTF8(t *testing.T) {
	lookup, err := DefaultKindLookup()
	if err != nil {
		t.Fatalf("DefaultKindLookup: %v", err)
	}
	for _, k := range nonFiniteKinds {
		for _, p := range notTextPlacements {
			for _, side := range []string{"resource", "patch"} {
				t.Run(k.name+"/"+side+"/"+p.name, func(t *testing.T) {
					resourceSpec, patchSpec := map[string]any{}, map[string]any{"replicas": int64(2)}
					if side == "resource" {
						resourceSpec = p.spec()
					} else {
						patchSpec = p.spec()
					}
					resource := nonFiniteResource(k.apiVersion, k.kind, resourceSpec)
					before := fmt.Sprintf("%#v", resource.Object)
					err := ApplyStrategicMergePatch(resource, map[string]any{"spec": patchSpec}, lookup)
					if err == nil {
						t.Fatalf("want the %s refused, got none", side)
					}
					if want := notTextWant("the "+side, p.holds, p.path); !strings.Contains(err.Error(), want) {
						t.Errorf("error %q lacks %q", err, want)
					}
					if after := fmt.Sprintf("%#v", resource.Object); after != before {
						t.Errorf("the resource changed on a refusal:\nbefore %s\nafter  %s", before, after)
					}
				})
			}
		}
	}
}

// The control of the rows above: text outside ASCII still patches on both routes.
func TestStrategicMergePatch_KeepsUTF8Text(t *testing.T) {
	lookup, err := DefaultKindLookup()
	if err != nil {
		t.Fatalf("DefaultKindLookup: %v", err)
	}
	for _, k := range nonFiniteKinds {
		t.Run(k.name, func(t *testing.T) {
			resource := nonFiniteResource(k.apiVersion, k.kind, map[string]any{})
			patch := map[string]any{"metadata": map[string]any{"annotations": map[string]any{"é": "ÿ \ufffd"}}}
			if err := ApplyStrategicMergePatch(resource, patch, lookup); err != nil {
				t.Fatal(err)
			}
			if got := resource.GetAnnotations()["é"]; got != "ÿ \ufffd" {
				t.Errorf("annotation = %q, want the patched text", got)
			}
		})
	}
}
