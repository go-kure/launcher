package patch

import (
	"reflect"
	"strings"
	"testing"

	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/strategicpatch"
)

// mergeTypedAndFallback applies patch to a copy of obj twice: on its registered
// kind, and with no lookup, which is the JSON merge patch (RFC 7386) an unknown kind
// gets. It returns both results. The fallback result is the oracle for a subtree
// below a free-form field.
func mergeTypedAndFallback(t *testing.T, obj, patch map[string]any) (typed, fallback map[string]any) {
	t.Helper()
	lookup, err := DefaultKindLookup()
	if err != nil {
		t.Fatalf("DefaultKindLookup: %v", err)
	}
	typedRes := &unstructured.Unstructured{Object: runtime.DeepCopyJSON(obj)}
	if err := ApplyStrategicMergePatch(typedRes, runtime.DeepCopyJSON(patch), lookup); err != nil {
		t.Fatalf("ApplyStrategicMergePatch on the registered kind: %v", err)
	}
	fallbackRes := &unstructured.Unstructured{Object: runtime.DeepCopyJSON(obj)}
	if err := ApplyStrategicMergePatch(fallbackRes, runtime.DeepCopyJSON(patch), nil); err != nil {
		t.Fatalf("ApplyStrategicMergePatch with no lookup: %v", err)
	}
	return typedRes.Object, fallbackRes.Object
}

// subtree returns the value at the dotted path of keys in obj.
func subtree(t *testing.T, obj map[string]any, path string) any {
	t.Helper()
	var cur any = obj
	for _, k := range strings.Split(path, ".") {
		m, ok := cur.(map[string]any)
		if !ok {
			t.Fatalf("%s: %q is not reached through a map", path, k)
		}
		cur, ok = m[k]
		if !ok {
			t.Fatalf("%s: %q is absent", path, k)
		}
	}
	return cur
}

// assertSubtreeMatchesFallback checks that the free-form subtree at path merges to
// what JSON merge patch gives for it.
func assertSubtreeMatchesFallback(t *testing.T, obj, patch map[string]any, path string) map[string]any {
	t.Helper()
	typed, fallback := mergeTypedAndFallback(t, obj, patch)
	got, want := subtree(t, typed, path), subtree(t, fallback, path)
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%s = %#v, want the JSON merge patch result %#v", path, got, want)
	}
	return typed
}

func helmRelease(values map[string]any) map[string]any {
	return map[string]any{
		"apiVersion": "helm.toolkit.fluxcd.io/v2",
		"kind":       "HelmRelease",
		"metadata":   map[string]any{"name": "app", "namespace": "default"},
		"spec": map[string]any{
			"interval": "10m",
			"chart": map[string]any{"spec": map[string]any{
				"chart":     "app",
				"sourceRef": map[string]any{"kind": "HelmRepository", "name": "repo"},
			}},
			"values": values,
		},
	}
}

// TestApplyStrategicMergePatch_FreeFormHelmReleaseValues checks the first case of
// go-kure/launcher#1872: a patch below a HelmRelease's spec.values merges as JSON
// merge patch, and the fields beside spec.values still merge strategically.
func TestApplyStrategicMergePatch_FreeFormHelmReleaseValues(t *testing.T) {
	obj := helmRelease(map[string]any{
		"image":        map[string]any{"repository": "app", "tag": "1"},
		"replicaCount": int64(1),
		"list":         []any{int64(1), int64(2)},
	})
	patch := map[string]any{"spec": map[string]any{
		"interval": "5m",
		"values": map[string]any{
			"image": map[string]any{"tag": "2"},
			"extra": map[string]any{"x": true},
		},
	}}
	typed := assertSubtreeMatchesFallback(t, obj, patch, "spec.values")
	if got := subtree(t, typed, "spec.interval"); got != "5m" {
		t.Errorf("spec.interval = %#v, want 5m", got)
	}
	if got := subtree(t, typed, "spec.chart.spec.chart"); got != "app" {
		t.Errorf("spec.chart.spec.chart = %#v, want app kept", got)
	}
}

// TestApplyStrategicMergePatch_FreeFormVMAgentVPA checks the second case of
// go-kure/launcher#1872: a patch below a VMAgent's spec.vpa.
func TestApplyStrategicMergePatch_FreeFormVMAgentVPA(t *testing.T) {
	obj := map[string]any{
		"apiVersion": "operator.victoriametrics.com/v1beta1",
		"kind":       "VMAgent",
		"metadata":   map[string]any{"name": "agent"},
		"spec": map[string]any{"vpa": map[string]any{
			"updatePolicy": map[string]any{"updateMode": "Off", "minReplicas": int64(1)},
			"resourcePolicy": map[string]any{"containerPolicies": []any{
				map[string]any{"containerName": "*", "controlledValues": "RequestsOnly"},
			}},
		}},
	}
	patch := map[string]any{"spec": map[string]any{"vpa": map[string]any{
		"updatePolicy": map[string]any{"updateMode": "Auto"},
	}}}
	assertSubtreeMatchesFallback(t, obj, patch, "spec.vpa")
}

// TestApplyStrategicMergePatch_FreeFormNullDeletes checks that a null below a
// free-form field deletes the field, as JSON merge patch does.
func TestApplyStrategicMergePatch_FreeFormNullDeletes(t *testing.T) {
	obj := helmRelease(map[string]any{"image": map[string]any{"repository": "app", "tag": "1"}})
	patch := map[string]any{"spec": map[string]any{"values": map[string]any{
		"image": map[string]any{"tag": nil},
	}}}
	typed := assertSubtreeMatchesFallback(t, obj, patch, "spec.values")
	if image := subtree(t, typed, "spec.values.image").(map[string]any); len(image) != 1 || image["repository"] != "app" {
		t.Errorf("spec.values.image = %#v, want only repository left", image)
	}
}

// TestApplyStrategicMergePatch_FreeFormListReplaced checks that a list below a
// free-form field is replaced by the patch's list, as JSON merge patch does, and
// that a list of free-form values (a VMAlertmanagerConfig's spec.route.routes) is
// replaced as before.
func TestApplyStrategicMergePatch_FreeFormListReplaced(t *testing.T) {
	obj := helmRelease(map[string]any{"tolerations": []any{
		map[string]any{"key": "a", "operator": "Exists"},
		map[string]any{"key": "b", "operator": "Exists"},
	}})
	patch := map[string]any{"spec": map[string]any{"values": map[string]any{
		"tolerations": []any{map[string]any{"key": "c", "operator": "Equal", "value": "x"}},
	}}}
	assertSubtreeMatchesFallback(t, obj, patch, "spec.values")

	routes := map[string]any{
		"apiVersion": "operator.victoriametrics.com/v1beta1",
		"kind":       "VMAlertmanagerConfig",
		"metadata":   map[string]any{"name": "amc"},
		"spec": map[string]any{"route": map[string]any{
			"receiver": "default",
			"routes":   []any{map[string]any{"receiver": "a", "matchers": []any{"x=1"}}},
		}},
	}
	routesPatch := map[string]any{"spec": map[string]any{"route": map[string]any{
		"routes": []any{map[string]any{"receiver": "b", "matchers": []any{"y=2"}}},
	}}}
	assertSubtreeMatchesFallback(t, routes, routesPatch, "spec.route.routes")
}

// TestDetectSMPConflicts_FreeForm checks that conflict detection reads below a
// free-form field instead of failing: two patches that set one key there to
// different values conflict, two that set different keys do not, and the
// elements of a list of free-form values are compared. A list below such a field
// is an error, as it was before, because upstream cannot compare it truly.
func TestDetectSMPConflicts_FreeForm(t *testing.T) {
	lookup, err := DefaultKindLookup()
	if err != nil {
		t.Fatalf("DefaultKindLookup: %v", err)
	}
	hr := schema.GroupVersionKind{Group: "helm.toolkit.fluxcd.io", Version: "v2", Kind: "HelmRelease"}
	values := func(image map[string]any) map[string]any {
		return map[string]any{"spec": map[string]any{"values": map[string]any{"image": image}}}
	}
	amc := schema.GroupVersionKind{Group: "operator.victoriametrics.com", Version: "v1beta1", Kind: "VMAlertmanagerConfig"}
	route := func(receiver string) map[string]any {
		return map[string]any{"spec": map[string]any{"route": map[string]any{"routes": []any{
			map[string]any{"receiver": receiver, "match": map[string]any{"x": "1"}},
		}}}}
	}
	routeMatching := func(match map[string]any) map[string]any {
		return map[string]any{"spec": map[string]any{"route": map[string]any{"routes": []any{
			map[string]any{"receiver": "alerts", "match": match},
		}}}}
	}
	list := func(items ...any) map[string]any {
		return map[string]any{"spec": map[string]any{"values": map[string]any{"tolerations": items}}}
	}
	for _, tc := range []struct {
		name    string
		gvk     schema.GroupVersionKind
		patches []map[string]any
		want    int
		wantErr string
	}{
		{"same key below values", hr, []map[string]any{
			values(map[string]any{"tag": "1"}), values(map[string]any{"tag": "2"}),
		}, 1, ""},
		{"different keys below values", hr, []map[string]any{
			values(map[string]any{"tag": "1"}), values(map[string]any{"repository": "app"}),
		}, 0, ""},
		// Each patch replaces the whole list of free-form values, so the order of
		// application decides which survives. Upstream compares such elements by the
		// keys they share, and would see no conflict between these disjoint ones.
		{"disjoint free-form list elements", amc, []map[string]any{
			routeMatching(map[string]any{"team": "platform"}), routeMatching(map[string]any{"severity": "critical"}),
		}, 0, "spec.route.routes"},
		{"equal free-form list elements", amc, []map[string]any{route("a"), route("a")}, 0, "spec.route.routes"},
		{"different free-form list elements", amc, []map[string]any{route("a"), route("b")}, 0, "spec.route.routes"},
		// Each of these lists replaces the other when applied, and upstream compares
		// them as sorted scalars, by shared keys, or not at all (a null element panics).
		{"list below values, one side only", hr, []map[string]any{
			list(map[string]any{"key": "a"}), values(map[string]any{"tag": "1"}),
		}, 0, ""},
		{"list below values in both", hr, []map[string]any{
			list(map[string]any{"key": "a"}), list(map[string]any{"other": "b"}),
		}, 0, "spec.values.tolerations"},
		{"null element in a list below values", hr, []map[string]any{list(nil), list(nil)}, 0, "spec.values.tolerations"},
		// Upstream panics on a null first element of a list it compares; the list is
		// refused before it gets there.
		{"null element in a list of free-form values", amc, []map[string]any{
			{"spec": map[string]any{"route": map[string]any{"routes": []any{nil}}}},
			{"spec": map[string]any{"route": map[string]any{"routes": []any{nil}}}},
		}, 0, "spec.route.routes"},
		{"empty lists below values", hr, []map[string]any{list(), list()}, 0, "spec.values.tolerations"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			report, err := DetectSMPConflicts(tc.patches, lookup, tc.gvk)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("DetectSMPConflicts error = %v, want one that names %s", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("DetectSMPConflicts: %v", err)
			}
			if len(report.Conflicts) != tc.want {
				t.Errorf("conflicts = %d, want %d: %#v", len(report.Conflicts), tc.want, report.Conflicts)
			}
		})
	}
}

// TestDetectSMPConflicts_FreeFormFieldHoldsList checks that a free-form field that
// itself holds a list in both patches is an error naming the field, not a
// comparison upstream cannot make: ControllerRevision.data is a non-pointer
// runtime.RawExtension.
func TestDetectSMPConflicts_FreeFormFieldHoldsList(t *testing.T) {
	lookup, err := DefaultKindLookup()
	if err != nil {
		t.Fatalf("DefaultKindLookup: %v", err)
	}
	gvk := schema.GroupVersionKind{Group: "apps", Version: "v1", Kind: "ControllerRevision"}
	data := func(items ...any) map[string]any { return map[string]any{"data": items} }
	_, err = DetectSMPConflicts([]map[string]any{data("a"), data("b")}, lookup, gvk)
	if err == nil || !strings.Contains(err.Error(), "data") {
		t.Fatalf("DetectSMPConflicts error = %v, want one that names data", err)
	}
}

// TestApplyStrategicMergePatch_NoSchemaRefusedWithPath checks that a field with no
// schema that is not free-form still refuses the patch, names the field's path,
// and leaves the resource as it was.
func TestApplyStrategicMergePatch_NoSchemaRefusedWithPath(t *testing.T) {
	lookup, err := DefaultKindLookup()
	if err != nil {
		t.Fatalf("DefaultKindLookup: %v", err)
	}
	obj := map[string]any{
		"apiVersion": "apps/v1",
		"kind":       "Deployment",
		"metadata":   map[string]any{"name": "app"},
		"spec":       map[string]any{"bogus": map[string]any{"a": int64(1)}},
	}
	resource := &unstructured.Unstructured{Object: runtime.DeepCopyJSON(obj)}
	patch := map[string]any{"spec": map[string]any{"bogus": map[string]any{"b": int64(2)}}}
	err = ApplyStrategicMergePatch(resource, patch, lookup)
	if err == nil {
		t.Fatal("ApplyStrategicMergePatch: want an error for a field with no schema")
	}
	if !strings.Contains(err.Error(), "spec.bogus") {
		t.Errorf("error = %q, want it to name spec.bogus", err)
	}
	if !reflect.DeepEqual(resource.Object, obj) {
		t.Errorf("resource = %#v, want it unchanged", resource.Object)
	}
}

// TestApplyStrategicMergePatch_FreeFormStatedDifferences pins the two places where
// a merge below a free-form field differs from the JSON merge patch an unknown kind
// gets, as pkg/patch/README.md states them: a strategic directive keeps its meaning,
// and a null inside a list item follows strategic merge. Each case checks both
// results, so the README's claim that they differ is itself tested.
func TestApplyStrategicMergePatch_FreeFormStatedDifferences(t *testing.T) {
	check := func(t *testing.T, obj, patch map[string]any, path string, wantTyped, wantFallback any) {
		t.Helper()
		typed, fallback := mergeTypedAndFallback(t, obj, patch)
		if got := subtree(t, typed, path); !reflect.DeepEqual(got, wantTyped) {
			t.Errorf("strategic merge: %s = %#v, want %#v", path, got, wantTyped)
		}
		if got := subtree(t, fallback, path); !reflect.DeepEqual(got, wantFallback) {
			t.Errorf("JSON merge fallback: %s = %#v, want %#v", path, got, wantFallback)
		}
	}
	nullItem := []any{map[string]any{"k": nil, "m": int64(1)}}
	prunedItem := []any{map[string]any{"m": int64(1)}}
	patchOf := func(v any) map[string]any {
		return map[string]any{"spec": map[string]any{"values": map[string]any{"x": v}}}
	}
	t.Run("directive keeps its meaning", func(t *testing.T) {
		check(t, helmRelease(map[string]any{"b": int64(2)}),
			map[string]any{"spec": map[string]any{"values": map[string]any{"$patch": "replace", "a": int64(1)}}},
			"spec.values",
			map[string]any{"a": int64(1)},
			map[string]any{"$patch": "replace", "a": int64(1), "b": int64(2)})
	})
	t.Run("null in a list item, list replaces list", func(t *testing.T) {
		check(t, helmRelease(map[string]any{"x": []any{map[string]any{"k": "v"}}}),
			patchOf(nullItem), "spec.values.x", nullItem, prunedItem)
	})
	t.Run("null in a list item, list replaces map", func(t *testing.T) {
		check(t, helmRelease(map[string]any{"x": map[string]any{}}),
			patchOf(nullItem), "spec.values.x", prunedItem, nullItem)
	})
	t.Run("null in a list item, key is new", func(t *testing.T) {
		check(t, helmRelease(map[string]any{}), patchOf(nullItem), "spec.values.x", prunedItem, prunedItem)
	})
}

// TestApplyStrategicMergePatch_FreeFormListDirectivesRefused checks that a
// $setElementOrder or $deleteFromPrimitiveList directive below a free-form field
// is refused with the field named, and that the resource is left as it was. Both
// act on a list by a merge key or by hashing its items, and upstream panics on a
// list of maps.
func TestApplyStrategicMergePatch_FreeFormListDirectivesRefused(t *testing.T) {
	lookup, err := DefaultKindLookup()
	if err != nil {
		t.Fatalf("DefaultKindLookup: %v", err)
	}
	for _, directive := range []string{"$setElementOrder/items", "$deleteFromPrimitiveList/items"} {
		t.Run(directive, func(t *testing.T) {
			obj := helmRelease(map[string]any{"items": []any{map[string]any{"name": "a"}}})
			resource := &unstructured.Unstructured{Object: runtime.DeepCopyJSON(obj)}
			patch := map[string]any{"spec": map[string]any{"values": map[string]any{
				directive: []any{map[string]any{"name": "a"}},
			}}}
			err := ApplyStrategicMergePatch(resource, patch, lookup)
			if err == nil || !strings.Contains(err.Error(), directive) || !strings.Contains(err.Error(), "spec.values") {
				t.Fatalf("ApplyStrategicMergePatch error = %v, want one that names %s and spec.values", err, directive)
			}
			if !reflect.DeepEqual(resource.Object, obj) {
				t.Errorf("resource = %#v, want it unchanged", resource.Object)
			}
		})
	}
	t.Run("directive aimed at a free-form field", func(t *testing.T) {
		obj := map[string]any{
			"apiVersion": "apps/v1", "kind": "ControllerRevision",
			"metadata": map[string]any{"name": "rev"},
			"data":     []any{map[string]any{"name": "a"}},
			"revision": int64(1),
		}
		resource := &unstructured.Unstructured{Object: runtime.DeepCopyJSON(obj)}
		patch := map[string]any{"$setElementOrder/data": []any{map[string]any{"name": "a"}}}
		err := ApplyStrategicMergePatch(resource, patch, lookup)
		if err == nil || !strings.Contains(err.Error(), "$setElementOrder/data") || !strings.Contains(err.Error(), "data") {
			t.Fatalf("ApplyStrategicMergePatch error = %v, want one that names $setElementOrder/data", err)
		}
		if !reflect.DeepEqual(resource.Object, obj) {
			t.Errorf("resource = %#v, want it unchanged", resource.Object)
		}
	})
	t.Run("on a native list it still orders", func(t *testing.T) {
		resource := &unstructured.Unstructured{Object: map[string]any{
			"apiVersion": "apps/v1", "kind": "Deployment", "metadata": map[string]any{"name": "app"},
			"spec": map[string]any{"template": map[string]any{"spec": map[string]any{"containers": []any{
				map[string]any{"name": "a"}, map[string]any{"name": "b"},
			}}}},
		}}
		patch := map[string]any{"spec": map[string]any{"template": map[string]any{"spec": map[string]any{
			"$setElementOrder/containers": []any{map[string]any{"name": "b"}, map[string]any{"name": "a"}},
		}}}}
		if err := ApplyStrategicMergePatch(resource, patch, lookup); err != nil {
			t.Fatalf("ApplyStrategicMergePatch: %v", err)
		}
		got := subtree(t, resource.Object, "spec.template.spec.containers").([]any)
		if len(got) != 2 || got[0].(map[string]any)["name"] != "b" {
			t.Errorf("containers = %#v, want b first", got)
		}
	})
}

// TestApplyStrategicMergePatch_FreeFormArrayInField checks a free-form field that
// holds an array and is not a pointer (ControllerRevision.data is a
// runtime.RawExtension): upstream's slice lookup reads such a field as no list.
func TestApplyStrategicMergePatch_FreeFormArrayInField(t *testing.T) {
	obj := map[string]any{
		"apiVersion": "apps/v1", "kind": "ControllerRevision",
		"metadata": map[string]any{"name": "rev"},
		"data":     []any{map[string]any{"a": int64(1)}},
		"revision": int64(1),
	}
	patch := map[string]any{"data": []any{map[string]any{"b": int64(2)}}, "revision": int64(2)}
	typed := assertSubtreeMatchesFallback(t, obj, patch, "data")
	if got := subtree(t, typed, "revision"); got != int64(2) {
		t.Errorf("revision = %#v, want 2", got)
	}
}

// taggedFreeForm is a struct with free-form fields that carry merge tags, to check
// the schema keeps a field's own strategy while the schema below it is free-form.
type taggedFreeForm struct {
	Items []any          `json:"items,omitempty" patchStrategy:"merge" patchMergeKey:"name"`
	Data  map[string]any `json:"data,omitempty" patchStrategy:"replace"`
}

// TestNewConflictSchema_MergeTaggedFreeFormList checks that conflict detection
// still compares a list of free-form items by its merge key, where the list
// without one is refused: items with one name conflict when they differ, items
// with different names do not.
func TestNewConflictSchema_MergeTaggedFreeFormList(t *testing.T) {
	s, err := newConflictSchema(taggedFreeForm{})
	if err != nil {
		t.Fatalf("newConflictSchema: %v", err)
	}
	items := func(name string, x int64) map[string]any {
		return map[string]any{"items": []any{map[string]any{"name": name, "x": x}}}
	}
	for _, tc := range []struct {
		name string
		a, b map[string]any
		want bool
	}{
		{"same name, different value", items("a", 1), items("a", 2), true},
		{"same name, same value", items("a", 1), items("a", 1), false},
		{"different names", items("a", 1), items("b", 2), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := strategicpatch.MergingMapsHaveConflicts(tc.a, tc.b, s)
			if err != nil {
				t.Fatalf("MergingMapsHaveConflicts: %v", err)
			}
			if got != tc.want {
				t.Errorf("conflict = %v, want %v", got, tc.want)
			}
		})
	}
}

// TestNewSchema_FreeFormKeepsFieldTags checks that a free-form list field with a
// merge strategy still merges by its key, and a free-form map field with a replace
// strategy is still replaced whole.
func TestNewSchema_FreeFormKeepsFieldTags(t *testing.T) {
	s, err := newSchema(taggedFreeForm{})
	if err != nil {
		t.Fatalf("newSchema: %v", err)
	}
	original := map[string]any{
		"items": []any{map[string]any{"name": "a", "x": int64(1)}, map[string]any{"name": "b"}},
		"data":  map[string]any{"keep": "me", "n": map[string]any{"deep": "old"}},
	}
	patch := map[string]any{
		"items": []any{map[string]any{"name": "a", "y": int64(2)}},
		"data":  map[string]any{"n": map[string]any{"deep": "new"}},
	}
	merged, err := strategicpatch.StrategicMergeMapPatchUsingLookupPatchMeta(original, patch, s)
	if err != nil {
		t.Fatalf("StrategicMergeMapPatchUsingLookupPatchMeta: %v", err)
	}
	wantItems := []any{map[string]any{"name": "a", "x": int64(1), "y": int64(2)}, map[string]any{"name": "b"}}
	if got := merged["items"]; !reflect.DeepEqual(got, wantItems) {
		t.Errorf("items = %#v, want %#v merged by name", got, wantItems)
	}
	wantData := map[string]any{"n": map[string]any{"deep": "new"}}
	if got := merged["data"]; !reflect.DeepEqual(got, wantData) {
		t.Errorf("data = %#v, want %#v replaced whole", got, wantData)
	}
}

// TestIsFreeForm checks which Go types the schema treats as free-form JSON.
func TestIsFreeForm(t *testing.T) {
	for _, tc := range []struct {
		t    reflect.Type
		want bool
	}{
		{reflect.TypeFor[apiextensionsv1.JSON](), true},
		{reflect.TypeFor[*apiextensionsv1.JSON](), true},
		{reflect.TypeFor[runtime.RawExtension](), true},
		{reflect.TypeFor[any](), true},
		{reflect.TypeFor[map[string]any](), true},
		{reflect.TypeFor[map[string]apiextensionsv1.JSON](), true},
		{reflect.TypeFor[*map[string]*runtime.RawExtension](), true},
		// A list of free-form values is not free-form itself: its elements are.
		{reflect.TypeFor[[]apiextensionsv1.JSON](), false},
		{reflect.TypeFor[map[string]string](), false},
		{reflect.TypeFor[map[string]metav1.Time](), false},
		{reflect.TypeFor[metav1.Time](), false},
		{reflect.TypeFor[metav1.ObjectMeta](), false},
	} {
		if got := isFreeForm(tc.t); got != tc.want {
			t.Errorf("isFreeForm(%s) = %v, want %v", tc.t, got, tc.want)
		}
	}
}

// TestApplyStrategicMergePatch_RetainKeysMustListFieldNames checks that a
// $retainKeys directive that is not a list of field names is refused with its path
// named, where upstream would panic on a map element, and that a valid one still
// removes the fields it does not list.
func TestApplyStrategicMergePatch_RetainKeysMustListFieldNames(t *testing.T) {
	lookup, err := DefaultKindLookup()
	if err != nil {
		t.Fatalf("DefaultKindLookup: %v", err)
	}
	for _, tc := range []struct {
		name  string
		patch map[string]any
		path  string
	}{
		{"map element below values", map[string]any{"spec": map[string]any{"values": map[string]any{
			"x": map[string]any{"$retainKeys": []any{map[string]any{}}},
		}}}, "spec.values.x"},
		{"not a list", map[string]any{"spec": map[string]any{"values": map[string]any{
			"x": map[string]any{"$retainKeys": "a"},
		}}}, "spec.values.x"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			obj := helmRelease(map[string]any{"x": map[string]any{"a": int64(1)}})
			resource := &unstructured.Unstructured{Object: runtime.DeepCopyJSON(obj)}
			err := ApplyStrategicMergePatch(resource, tc.patch, lookup)
			if err == nil || !strings.Contains(err.Error(), tc.path) {
				t.Fatalf("ApplyStrategicMergePatch error = %v, want one that names %s", err, tc.path)
			}
			if !reflect.DeepEqual(resource.Object, obj) {
				t.Errorf("resource = %#v, want it unchanged", resource.Object)
			}
		})
	}
	t.Run("a valid directive still applies", func(t *testing.T) {
		resource := &unstructured.Unstructured{Object: map[string]any{
			"apiVersion": "apps/v1", "kind": "Deployment", "metadata": map[string]any{"name": "app"},
			"spec": map[string]any{"strategy": map[string]any{
				"type": "RollingUpdate", "rollingUpdate": map[string]any{"maxSurge": int64(1)},
			}},
		}}
		patch := map[string]any{"spec": map[string]any{"strategy": map[string]any{
			"$retainKeys": []any{"type"}, "type": "Recreate",
		}}}
		if err := ApplyStrategicMergePatch(resource, patch, lookup); err != nil {
			t.Fatalf("ApplyStrategicMergePatch: %v", err)
		}
		want := map[string]any{"type": "Recreate"}
		if got := subtree(t, resource.Object, "spec.strategy"); !reflect.DeepEqual(got, want) {
			t.Errorf("spec.strategy = %#v, want %#v", got, want)
		}
	})
}

// TestGuarded checks that a panic from the call it runs comes back as an error, and
// that an ordinary result passes through.
func TestGuarded(t *testing.T) {
	err := guarded(func() error {
		panic("hash of unhashable type")
	})
	if err == nil || !strings.Contains(err.Error(), "strategic merge failed on this patch: hash of unhashable type") {
		t.Errorf("guarded error = %v, want the panic as an error", err)
	}
	if err := guarded(func() error { return nil }); err != nil {
		t.Errorf("guarded error = %v, want nil", err)
	}
}
