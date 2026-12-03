package components_test

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin/components"
)

// PolicyView is how a definition shows the policy what the API server will store
// (go-kure/launcher#1833): it runs on the copy of the object the pod spec and marker checks read, so
// those checks see the CRD's defaults, and nothing else sees them.

// setHostNetwork is a view that fills spec.template.spec.hostNetwork the way a CRD default would.
func setHostNetwork(object map[string]any) {
	spec, _ := object["spec"].(map[string]any)
	template, _ := spec["template"].(map[string]any)
	pod, _ := template["spec"].(map[string]any)
	if pod != nil {
		pod["hostNetwork"] = true
	}
}

func templatePod(pod map[string]any) map[string]any {
	return podSpecObject(map[string]any{"template": map[string]any{"spec": pod}})
}

// The policy reads the defaulted copy: a default the author never wrote is refused, with the path.
func TestPassthroughPolicyView_PolicyReadsTheDefaultedCopy(t *testing.T) {
	c := podSpecConfig(t, templatePod(cleanPodSpec()), "spec.template.spec")
	c.PolicyView = setHostNetwork
	err := c.ApplyPolicy(ptStrictPolicy())
	if err == nil {
		t.Fatal("accepted a pod the view makes a host-network pod")
	}
	var refusal *oam.PolicyRefusal
	if !errors.As(err, &refusal) || refusal.Class != oam.RefusalHostNamespace {
		t.Errorf("refusal %v, want class %q", refusal, oam.RefusalHostNamespace)
	}
	if !strings.Contains(err.Error(), "spec.template.spec") {
		t.Errorf("error %q does not name spec.template.spec", err)
	}
}

// What is emitted stays what was authored, and the authored object keeps its own refusals: the view
// adds a key the pod spec does not declare, which the pod rules refuse in an authored object, and
// that refusal is not raised for what the view added.
func TestPassthroughPolicyView_EmittedAndAuthoredObjectAreNotTheView(t *testing.T) {
	c := podSpecConfig(t, templatePod(cleanPodSpec()), "spec.template.spec")
	c.PolicyView = func(object map[string]any) {
		spec, _ := object["spec"].(map[string]any)
		template, _ := spec["template"].(map[string]any)
		pod, _ := template["spec"].(map[string]any)
		pod["notAPodField"] = "x"
	}
	if err := c.ApplyPolicy(ptStrictPolicy()); err != nil {
		t.Fatalf("a key only the view holds was refused: %v", err)
	}
	objs, err := c.Generate(nil)
	if err != nil {
		t.Fatal(err)
	}
	emitted, err := json.Marshal(objs)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(emitted), "notAPodField") {
		t.Errorf("the emitted object holds what only the view held: %s", emitted)
	}
}

// Two checks read the view, the pod spec nodes and the field markers, and each reads it once per
// policy run on its own copy: a change the view makes is not seen by the next run, nor by the
// other check, and the authored object is accepted once the view is gone.
func TestPassthroughPolicyView_EachCheckRunsTheViewOnItsOwnCopy(t *testing.T) {
	spec := map[string]any{"template": map[string]any{"spec": cleanPodSpec()}, "field": []any{}}
	c := podSpecConfig(t, podSpecObject(spec), "spec.template.spec")
	c.Markers = &components.FieldMarkers{
		Stated: components.MarkerClasses(),
		Fields: []components.FieldMarker{{Path: "spec.field", Class: components.MarkerHostPath}},
	}
	calls := 0
	c.PolicyView = func(object map[string]any) {
		calls++
		fields, _ := object["spec"].(map[string]any)
		if len(fields["field"].([]any)) != 0 {
			t.Errorf("the view met what an earlier view wrote: %v", fields["field"])
		}
		fields["field"] = []any{map[string]any{"name": "v", "hostPath": map[string]any{"path": "/etc"}}}
	}
	policy := func() *numberPolicy { return &numberPolicy{NoopPolicy: &oam.NoopPolicy{}} }
	for range 2 {
		err := c.ApplyPolicy(policy())
		var refusal *oam.PolicyRefusal
		if !errors.As(err, &refusal) || refusal.Class != oam.RefusalHostPath {
			t.Fatalf("err = %v, want a refusal of class %q from the marker the view filled", err, oam.RefusalHostPath)
		}
	}
	if calls != 4 {
		t.Errorf("the view ran %d times over two policy runs of two checks, want 4", calls)
	}
	c.PolicyView = nil
	if err := c.ApplyPolicy(policy()); err != nil {
		t.Errorf("with no view the authored object was refused: %v", err)
	}
}
