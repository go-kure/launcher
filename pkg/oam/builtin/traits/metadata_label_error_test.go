package traits_test

import (
	"encoding/json"
	stderrors "errors"
	"slices"
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
)

// Another value under the component, application or part label is refused where
// the trait or the kind merges it onto what the component set. That refusal is a
// *oam.ComponentLabelError, as the ownership check's own is
// (go-kure/launcher#2134).

const (
	mdObjectRefusal = "is not the value the component sets on its object"
	mdPodRefusal    = "is not the value the component sets on its pod template"
)

type mdLabelKey struct {
	name, key, own string
}

func mdLabelKeys(domain string) []mdLabelKey {
	return []mdLabelKey{
		{name: "component", key: oam.ComponentLabelKeyForDomain(domain), own: "web"},
		{name: "application", key: oam.ApplicationLabelKeyForDomain(domain), own: "pkg"},
		{name: "part", key: oam.PartLabelKeyForDomain(domain), own: "web"},
	}
}

type mdLabelPath struct {
	name string
	// comp is the component with value authored under key, on this path.
	comp func(key, value string) oam.Component
	// object is what the refusal names, path where in it the label stands.
	object, path string
	// text is what the merge says; a key of byCheck is one the merge lets
	// through on this path, and the ownership check refuses in its own words.
	text    string
	byCheck []string
}

func mdLabelPaths() []mdLabelPath {
	one := func(key, value string) map[string]any { return map[string]any{key: value} }
	objectTrait := func(key, value string) oam.Trait {
		return metadataTrait(map[string]any{"labels": one(key, value)})
	}
	podTrait := func(key, value string) oam.Trait {
		return metadataTrait(map[string]any{"podMetadata": map[string]any{"labels": one(key, value)}})
	}
	podProperty := func(typ string, props map[string]any) func(key, value string) oam.Component {
		return func(key, value string) oam.Component {
			p := map[string]any{"image": mdImage, "podMetadata": map[string]any{"labels": one(key, value)}}
			for k, v := range props {
				p[k] = v
			}
			return oam.Component{Name: "web", Type: typ, Properties: p}
		}
	}
	configmap := func(key, value string) oam.Component {
		return oam.Component{Name: "web", Type: "configmap", Properties: map[string]any{"data": map[string]any{"a": "b"}}, Traits: []oam.Trait{objectTrait(key, value)}}
	}
	cronjob := func(key, value string) oam.Component {
		return oam.Component{Name: "web", Type: "cronjob", Properties: rawCronjobProps(mdImage, nil), Traits: []oam.Trait{podTrait(key, value)}}
	}
	const (
		deployment  = `Deployment "web"`
		objectPath  = "metadata.labels"
		podPath     = "spec.template.metadata.labels"
		cronJobPath = "spec.jobTemplate.spec.template.metadata.labels"
	)
	return []mdLabelPath{
		{name: "trait labels, webservice", comp: func(k, v string) oam.Component { return mdWebservice(objectTrait(k, v)) }, object: deployment, path: objectPath, text: mdObjectRefusal},
		{name: "trait labels, deployment", comp: func(k, v string) oam.Component { return mdDeployment(objectTrait(k, v)) }, object: deployment, path: objectPath, text: mdObjectRefusal, byCheck: []string{"component", "application", "part"}},
		{name: "trait labels, configmap", comp: configmap, object: `ConfigMap "web"`, path: objectPath, text: mdObjectRefusal, byCheck: []string{"part"}},
		{name: "trait podMetadata, deployment", comp: func(k, v string) oam.Component { return mdDeployment(podTrait(k, v)) }, object: deployment, path: podPath, text: mdPodRefusal},
		{name: "trait podMetadata, webservice", comp: func(k, v string) oam.Component { return mdWebservice(podTrait(k, v)) }, object: deployment, path: podPath, text: mdPodRefusal},
		{name: "trait podMetadata, cronjob", comp: cronjob, object: `CronJob "web"`, path: cronJobPath, text: mdPodRefusal},
		{name: "podMetadata property, webservice", comp: podProperty("webservice", map[string]any{"port": 8080}), object: deployment, path: podPath, text: mdPodRefusal},
		{name: "podMetadata property, worker", comp: podProperty("worker", nil), object: deployment, path: podPath, text: mdPodRefusal},
	}
}

// mdWantLabelError fails unless err is the foreign value "other" under label,
// typed. A webservice is a sibling group, so its members share the component's
// name: the refusal names "web" as the component and, for the part label, as the
// part.
func mdWantLabelError(t *testing.T, err error, label mdLabelKey, object, path string) {
	t.Helper()
	var cl *oam.ComponentLabelError
	if !stderrors.As(err, &cl) {
		t.Fatalf("err = %v, want *ComponentLabelError", err)
	}
	if !stderrors.Is(err, oam.ErrComponentLabelValue) {
		t.Errorf("err = %v, want ErrComponentLabelValue", err)
	}
	application, part := "", ""
	switch label.name {
	case "application":
		application = "pkg"
	case "part":
		part = "web"
	}
	if cl.Refused != oam.ComponentLabelForeignValue || cl.Component != "web" || cl.Application != application || cl.Part != part {
		t.Errorf("refused %q, component %q, application %q, part %q", cl.Refused, cl.Component, cl.Application, cl.Part)
	}
	if cl.Object != object || cl.Name != "web" || cl.Kind.Kind == "" || cl.Path != path {
		t.Errorf("object %s, name %q, kind %v, path %q, want object %s and path %q", cl.Object, cl.Name, cl.Kind, cl.Path, object, path)
	}
	if cl.Key != label.key || cl.Value != "other" || cl.Want != label.own {
		t.Errorf("key %q, value %q, want %q, expected key %q and want %q", cl.Key, cl.Value, cl.Want, label.key, label.own)
	}
}

func TestMetadata_ForeignSelectorLabelIsTyped(t *testing.T) {
	ctx := oam.TransformContext{Domain: "example.com"}
	for _, p := range mdLabelPaths() {
		for _, label := range mdLabelKeys("example.com") {
			t.Run(p.name+"/"+label.name, func(t *testing.T) {
				_, err := mdGenerate(t, ctx, p.comp(label.key, "other"))
				mdWantLabelError(t, err, label, p.object, p.path)
				if !slices.Contains(p.byCheck, label.name) && !strings.Contains(err.Error(), p.text) {
					t.Errorf("err = %v, want the merge's own words %q", err, p.text)
				}
				if _, err := mdGenerate(t, ctx, p.comp(label.key, label.own)); err != nil {
					t.Errorf("the value launcher writes: %v", err)
				}
			})
		}
	}
}

// TestMetadata_ForeignSelectorLabelText: typing the refusal changes no word of it.
func TestMetadata_ForeignSelectorLabelText(t *testing.T) {
	ctx := oam.TransformContext{Domain: "example.com"}
	paths := map[string]string{
		"trait labels, webservice":         `metadata: Deployment "web": labels["example.com/component"]: "other" is not the value the component sets on its object ("web"); remove the key, or write that value`,
		"trait podMetadata, webservice":    `metadata: Deployment "web": podMetadata.labels["example.com/component"]: "other" is not the value the component sets on its pod template ("web"); remove the key, or write that value`,
		"podMetadata property, webservice": `podMetadata.labels["example.com/component"]: "other" is not the value the component sets on its pod template ("web"); remove the key, or write that value`,
	}
	for _, p := range mdLabelPaths() {
		want, ok := paths[p.name]
		if !ok {
			continue
		}
		delete(paths, p.name)
		_, err := mdGenerate(t, ctx, p.comp("example.com/component", "other"))
		if err == nil || !strings.HasSuffix(err.Error(), want) {
			t.Errorf("%s: err = %v, want it to end in %s", p.name, err, want)
		}
	}
	if len(paths) != 0 {
		t.Errorf("no such path: %v", paths)
	}
}

func TestMetadata_ForeignSelectorLabelIsTypedUnderTheDefaultDomain(t *testing.T) {
	label := mdLabelKeys("")[0]
	_, err := mdGenerate(t, oam.TransformContext{}, mdWebservice(metadataTrait(map[string]any{"labels": map[string]any{label.key: "other"}})))
	mdWantLabelError(t, err, label, `Deployment "web"`, "metadata.labels")
}

// Two traits that disagree, the second writing launcher's value: the value under
// the label that is not launcher's is the first one's.
func TestMetadata_ForeignSelectorLabelSetByAnEarlierTrait(t *testing.T) {
	ctx := oam.TransformContext{Domain: "example.com"}
	for _, label := range mdLabelKeys("example.com") {
		t.Run(label.name, func(t *testing.T) {
			_, err := mdGenerate(t, ctx, mdWebservice(
				metadataTrait(map[string]any{"labels": map[string]any{label.key: "other"}}),
				metadataTrait(map[string]any{"labels": map[string]any{label.key: label.own}}),
			))
			mdWantLabelError(t, err, label, `Deployment "web"`, "metadata.labels")
		})
	}
}

// A conflict under another key, or in the annotations, is no component label
// refusal, a label key used as an annotation key included.
func TestMetadata_OtherConflictsAreNoComponentLabelError(t *testing.T) {
	ctx := oam.TransformContext{Domain: "example.com"}
	labelKey := oam.ComponentLabelKeyForDomain("example.com")
	for name, props := range map[string]func(value string) map[string]any{
		"another label": func(v string) map[string]any {
			return map[string]any{"labels": map[string]any{"team": v}}
		},
		"another pod label": func(v string) map[string]any {
			return map[string]any{"podMetadata": map[string]any{"labels": map[string]any{"team": v}}}
		},
		"an annotation": func(v string) map[string]any {
			return map[string]any{"annotations": map[string]any{"example.com/owner": v}}
		},
		"an annotation under a label key": func(v string) map[string]any {
			return map[string]any{"annotations": map[string]any{labelKey: v}}
		},
		"a pod annotation under a label key": func(v string) map[string]any {
			return map[string]any{"podMetadata": map[string]any{"annotations": map[string]any{labelKey: v}}}
		},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := mdGenerate(t, ctx, mdWebservice(metadataTrait(props("a")), metadataTrait(props("b"))))
			if err == nil || !strings.Contains(err.Error(), "is not the value the component sets") {
				t.Fatalf("err = %v, want the conflict refused", err)
			}
			var cl *oam.ComponentLabelError
			if stderrors.As(err, &cl) || stderrors.Is(err, oam.ErrComponentLabelValue) {
				t.Errorf("err = %v is typed as a component label refusal: %+v", err, cl)
			}
		})
	}
}

// The value launcher writes, authored as is, builds the same objects.
func TestMetadata_OwnSelectorLabelBuildsTheSameObjects(t *testing.T) {
	ctx := oam.TransformContext{Domain: "example.com"}
	render := func(t *testing.T, comp oam.Component) string {
		t.Helper()
		objs, err := mdGenerate(t, ctx, comp)
		if err != nil {
			t.Fatal(err)
		}
		out, err := json.Marshal(objs)
		if err != nil {
			t.Fatal(err)
		}
		return string(out)
	}
	// The pod templates carry all three already; the part label is on no
	// Service, so it is left out of the object labels here.
	want := render(t, mdWebservice())
	for _, label := range mdLabelKeys("example.com") {
		pod := map[string]any{"podMetadata": map[string]any{"labels": map[string]any{label.key: label.own}}}
		if got := render(t, mdWebservice(metadataTrait(pod))); got != want {
			t.Errorf("%s as a pod label:\n got: %s\nwant: %s", label.name, got, want)
		}
		if label.name == "part" {
			continue
		}
		object := map[string]any{"labels": map[string]any{label.key: label.own}}
		if got := render(t, mdWebservice(metadataTrait(object))); got != want {
			t.Errorf("%s as an object label:\n got: %s\nwant: %s", label.name, got, want)
		}
	}
}
