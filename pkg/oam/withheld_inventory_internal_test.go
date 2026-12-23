package oam

import (
	"maps"
	"reflect"
	"slices"
	"testing"

	helmv2 "github.com/fluxcd/helm-controller/api/v2"
	"github.com/go-kure/kure/pkg/stack"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/go-kure/launcher/pkg/errors"
)

// What reads a component's objects after the ownership wrapper stamped them,
// under a value that is sensitive (go-kure/launcher#1784): a trait's refusal,
// the in-document collision check and the forced-volume warnings.

// sensitiveList is a component config whose objects are built from a value:
// Generate from the sensitive one, RenderWithoutSensitiveValues from plain.
type sensitiveList struct {
	build     func(token string) []client.Object
	plain     string
	sensitive bool
	// fails says Generate fails, and the render without the values yields nothing.
	fails error
	// renders counts the renders without the values.
	renders int
}

func (c *sensitiveList) Generate(*stack.Application) ([]*client.Object, error) {
	if c.fails != nil {
		return nil, c.fails
	}
	var out []*client.Object
	for _, obj := range c.build(wrToken) {
		out = append(out, collisionObject(obj))
	}
	return out, nil
}

func (c *sensitiveList) RenderWithoutSensitiveValues() ([]client.Object, bool) {
	if !c.sensitive {
		return nil, false
	}
	c.renders++
	if c.plain == "" {
		return nil, true
	}
	return c.build(c.plain), true
}

// refusingTrait is a trait decorator, as a consumer's own may be, that refuses
// what its inner config generates.
type refusingTrait struct {
	inner   stack.ApplicationConfig
	refusal error
}

func (c refusingTrait) Generate(app *stack.Application) ([]*client.Object, error) {
	if _, err := c.inner.Generate(app); err != nil {
		return nil, err
	}
	return nil, c.refusal
}

func TestOwnedConfig_WithholdsSensitiveTraitRefusal(t *testing.T) {
	const withheld = `component "web": a trait refuses the manifests rendered with secretValues; the cause is withheld because it can quote a rendered object, which can repeat a sensitive value; render with placeholder values in values to read it`
	trait := errors.New(`object "` + wrToken + `" is refused`)
	own := errors.New("render templates failed")
	build := func(v string) []client.Object { return []client.Object{wrConfigMap(v, nil)} }
	for _, tc := range []struct {
		name string
		cfg  *sensitiveList
		// want is the text, and asItCame the error expected unchanged.
		want     string
		asItCame error
	}{
		{name: "withheld", cfg: &sensitiveList{build: build, plain: "plain", sensitive: true}, want: withheld},
		{name: "the render without the values yields nothing", cfg: &sensitiveList{build: build, sensitive: true}, want: withheld},
		{name: "the component's own refusal", cfg: &sensitiveList{build: build, sensitive: true, fails: own}, asItCame: own},
		{name: "no sensitive value", cfg: &sensitiveList{build: build}, asItCame: trait},
	} {
		t.Run(tc.name, func(t *testing.T) {
			wrapped := wrapOwnedEntryConfigSensitive(refusingTrait{inner: tc.cfg, refusal: trait}, "web", "web", ownershipScope, nil, nil, nil, nil, tc.cfg)
			objects, err := wrapped.Generate(nil)
			if err == nil || objects != nil {
				t.Fatalf("Generate = %v, %v, want a refusal and no object", objects, err)
			}
			if tc.asItCame != nil {
				if !errors.Is(err, tc.asItCame) || err.Error() != tc.asItCame.Error() {
					t.Errorf("err = %q, want it as it came: %q", err, tc.asItCame)
				}
				return
			}
			if err.Error() != tc.want {
				t.Errorf("err = %q, want %q", err, tc.want)
			}
			if found := carries(reflect.ValueOf(err), "err"); found != nil {
				t.Errorf("fields carry the value: %v", found)
			}
		})
	}

	// A source the document as a whole owns is named by its entry.
	t.Run("a document-owned source", func(t *testing.T) {
		cfg := &sensitiveList{build: build, sensitive: true}
		wrapped := wrapOwnedEntryConfigSensitive(refusingTrait{inner: cfg, refusal: trait}, "", "src", ownershipScope, nil, nil, nil, nil, cfg)
		_, err := wrapped.Generate(nil)
		want := `component "src": ` + withheld[len(`component "web": `):]
		if err == nil || err.Error() != want {
			t.Errorf("err = %v, want %q", err, want)
		}
	})
}

// diagnosedError is a consumer decorator's error that reads as the one it wraps
// and holds more than it prints.
type diagnosedError struct {
	cause error
	held  string
}

func (e *diagnosedError) Error() string { return e.cause.Error() }

// diagnosingTrait wraps its inner config's error in a diagnosedError.
type diagnosingTrait struct{ inner stack.ApplicationConfig }

func (c diagnosingTrait) Generate(app *stack.Application) ([]*client.Object, error) {
	objects, err := c.inner.Generate(app)
	if err != nil {
		return nil, &diagnosedError{cause: err, held: wrToken}
	}
	return objects, nil
}

// A decorator's error that reads as the component's own is not returned: the
// component's is, which holds nothing of the decorator's. With no sensitive
// value the decorator's error stays as it came.
func TestOwnedConfig_ReturnsTheComponentsOwnError(t *testing.T) {
	own := errors.New("render templates failed")
	for _, sensitive := range []bool{true, false} {
		cfg := &sensitiveList{sensitive: sensitive, fails: own}
		wrapped := wrapOwnedEntryConfigSensitive(diagnosingTrait{inner: cfg}, "web", "web", ownershipScope, nil, nil, nil, nil, cfg)
		_, err := wrapped.Generate(nil)
		if err == nil || err.Error() != own.Error() {
			t.Fatalf("sensitive %t: err = %v, want %q", sensitive, err, own)
		}
		var diagnosed *diagnosedError
		if got := errors.As(err, &diagnosed); got == sensitive {
			t.Errorf("sensitive %t: errors.As finds the decorator's error = %t", sensitive, got)
		}
		if got := errors.Is(err, own); got != sensitive {
			t.Errorf("sensitive %t: err is the component's own error = %t", sensitive, got)
		}
	}
}

// declaredWrapper is a caller's own wrapper that says what it wraps.
type declaredWrapper struct{ inner stack.ApplicationConfig }

func (w declaredWrapper) Generate(app *stack.Application) ([]*client.Object, error) {
	return w.inner.Generate(app)
}

func (w declaredWrapper) WrappedApplicationConfig() stack.ApplicationConfig { return w.inner }

// The inventory carries the wrapper's answer, through a caller's declared
// wrapper too, and none for an application whose wrapper holds none.
func TestGenerateApplications_CarriesTheSensitiveRenderer(t *testing.T) {
	cfg := &sensitiveList{build: func(v string) []client.Object { return []client.Object{wrConfigMap(v, nil)} }}
	owned := wrapOwnedEntryConfigSensitive(cfg, "web", "web", ownershipScope, nil, nil, nil, nil, cfg)
	cluster := &stack.Cluster{Node: &stack.Node{Bundle: &stack.Bundle{Applications: []*stack.Application{
		stack.NewApplication("web", "ns", owned),
		stack.NewApplication("wrapped", "ns", declaredWrapper{declaredWrapper{owned}}),
		stack.NewApplication("sub", "ns", wrapOwnedConfig(&ownershipObjectsConfig{}, "web", ownershipScope)),
		stack.NewApplication("bare", "ns", &ownershipObjectsConfig{}),
	}}}}
	apps, err := GenerateApplications(cluster)
	if err != nil {
		t.Fatalf("GenerateApplications: %v", err)
	}
	var got []bool
	for _, a := range apps {
		got = append(got, a.sensitive == SensitiveRenderer(cfg))
		if a.sensitive != nil && a.sensitive != SensitiveRenderer(cfg) {
			t.Errorf("%s: sensitive = %v", a.Name, a.sensitive)
		}
	}
	if want := []bool{true, true, false, false}; !slices.Equal(got, want) {
		t.Errorf("sensitive = %v, want %v", got, want)
	}
}

// sensitiveApp is the inventory entry of the component name, built by cfg.
func sensitiveApp(t *testing.T, name string, cfg *sensitiveList) GeneratedApplication {
	t.Helper()
	objects, err := cfg.Generate(nil)
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	app := generatedApp(name, name, objects...)
	app.sensitive = cfg
	return app
}

func wiConfigMaps(names ...func(token string) string) func(string) []client.Object {
	return func(v string) []client.Object {
		var out []client.Object
		for _, name := range names {
			out = append(out, wrConfigMap(name(v), nil))
		}
		return out
	}
}

func wiWithheldLine(components string) string {
	return "a generated object is generated more than once; its name and producers are withheld because they can repeat a sensitive value of " +
		components + " (render with placeholder values in values to read them)"
}

func TestCheckInDocumentCollisions_WithholdsSensitiveNames(t *testing.T) {
	token := func(v string) string { return "cm-" + v }
	fixed := func(string) string { return "shared" }
	other := func(name string) GeneratedApplication {
		return generatedApp(name, name, collisionObject(wrConfigMap("cm-"+wrToken, nil)), collisionObject(wrConfigMap("shared", nil)), collisionObject(wrConfigMap("plain-other", nil)))
	}
	single := "generated-object collision: " + wiWithheldLine(`component "web"`) + "; rename one so that each object has one producer"

	for _, tc := range []struct {
		name string
		cfg  *sensitiveList
		// apps follow the sensitive one.
		apps []GeneratedApplication
		want string
	}{
		{
			name: "a name built from the value",
			cfg:  &sensitiveList{build: wiConfigMaps(token), plain: "plain", sensitive: true},
			apps: []GeneratedApplication{other("api")},
			want: single,
		},
		{
			name: "the same collision without the value",
			cfg:  &sensitiveList{build: wiConfigMaps(fixed), plain: "plain", sensitive: true},
			apps: []GeneratedApplication{other("api")},
			want: `generated-object collision: ConfigMap "shared" is generated by both component "web" and component "api"; rename one so that each object has one producer`,
		},
		{
			name: "one beside the other",
			cfg:  &sensitiveList{build: wiConfigMaps(token, fixed), plain: "plain", sensitive: true},
			apps: []GeneratedApplication{other("api")},
			want: "generated-object collision: 2 generated objects are each produced by more than one application; rename one producer of each:\n  " +
				wiWithheldLine(`component "web"`) + "\n  " + `ConfigMap "shared" is generated by both component "web" and component "api"`,
		},
		{
			name: "the render without the values yields nothing",
			cfg:  &sensitiveList{build: wiConfigMaps(fixed), sensitive: true},
			apps: []GeneratedApplication{other("api")},
			want: single,
		},
		{
			name: "no sensitive value",
			cfg:  &sensitiveList{build: wiConfigMaps(token)},
			apps: []GeneratedApplication{other("api")},
			want: `generated-object collision: ConfigMap "cm-` + wrToken + `" is generated by both component "web" and component "api"; rename one so that each object has one producer`,
		},
		{
			// The claim names the chart's HelmRelease in the producers.
			name: "a controller's claim",
			cfg: &sensitiveList{sensitive: true, plain: "plain", build: func(v string) []client.Object {
				return []client.Object{&helmv2.HelmRelease{
					TypeMeta:   metav1.TypeMeta{APIVersion: helmv2.GroupVersion.String(), Kind: helmv2.HelmReleaseKind},
					ObjectMeta: metav1.ObjectMeta{Namespace: "ns", Name: v},
					Spec: helmv2.HelmReleaseSpec{Chart: &helmv2.HelmChartTemplate{Spec: helmv2.HelmChartTemplateSpec{
						Chart: "c", SourceRef: &helmv2.CrossNamespaceObjectReference{Kind: "HelmRepository", Name: "r"},
					}}},
				}}
			}},
			// The HelmChart helm-controller generates for that HelmRelease.
			apps: []GeneratedApplication{generatedApp("api", "api", collisionObject(&unstructured.Unstructured{Object: map[string]any{
				"apiVersion": "source.toolkit.fluxcd.io/v1", "kind": "HelmChart",
				"metadata": map[string]any{"namespace": "ns", "name": "ns-" + wrToken},
			}}))},
			want: single,
		},
		{
			name: "an object with no kind",
			cfg: &sensitiveList{sensitive: true, plain: "plain", build: func(v string) []client.Object {
				return []client.Object{&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: v}}}
			}},
			want: `generated-object collision check: a generated object is refused, and not the same way without sensitive values; the cause is withheld because it can repeat a sensitive value of component "web" (render with placeholder values in values to read it)`,
		},
		{
			name: "an object with no kind, the same without the value",
			cfg: &sensitiveList{sensitive: true, plain: "plain", build: func(string) []client.Object {
				return []client.Object{&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "fixed"}}}
			}},
			want: `generated-object collision check: component "web": object "fixed" has no kind; set its apiVersion and kind so it can be compared`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			apps := append([]GeneratedApplication{sensitiveApp(t, "web", tc.cfg)}, tc.apps...)
			err := CheckInDocumentCollisions(apps)
			if err == nil || err.Error() != tc.want {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
			var refusal *GeneratedObjectCollisionError
			if errors.As(err, &refusal) != errors.Is(err, ErrGeneratedObjectCollision) {
				t.Errorf("errors.As and errors.Is disagree: %T", err)
			}
			if tc.cfg.sensitive && refusal != nil {
				for _, c := range refusal.Collisions {
					if c.Name == "" && (c.Kind != "" || c.Group != "" || c.Namespace != "" || c.Producers != nil || c.Description != "") {
						t.Errorf("withheld collision = %+v, want nothing of the object", c)
					}
				}
			}
		})
	}

	t.Run("a clean inventory renders nothing", func(t *testing.T) {
		cfg := &sensitiveList{build: wiConfigMaps(token), plain: "plain", sensitive: true}
		if err := CheckInDocumentCollisions([]GeneratedApplication{sensitiveApp(t, "web", cfg)}); err != nil || cfg.renders != 0 {
			t.Errorf("err = %v after %d render(s), want neither", err, cfg.renders)
		}
	})
}

func TestWarnForcedVolumes_WithholdsSensitiveNames(t *testing.T) {
	claims := func(name func(token string) string) func(string) []client.Object {
		return func(v string) []client.Object {
			return []client.Object{*claimObject("shop", name(v), forceAnnotated("enabled"))}
		}
	}
	token := func(v string) string { return "data-" + v }
	fixed := func(string) string { return "data" }
	const withheld = `a PersistentVolumeClaim of component "web" is force-applied or to be: an update to an immutable field can delete and recreate it and lose its data; its name is withheld because it can repeat a sensitive value`
	asItCame := func(name string) string {
		return (&forcedVolume{kind: "PersistentVolumeClaim", name: "shop/" + name, producer: `component "web"`, annotated: true}).warning()
	}
	for _, tc := range []struct {
		name string
		cfg  *sensitiveList
		want string
	}{
		{"a name built from the value", &sensitiveList{build: claims(token), plain: "plain", sensitive: true}, withheld},
		{"the same warning without the value", &sensitiveList{build: claims(fixed), plain: "plain", sensitive: true}, asItCame("data")},
		{"the render without the values yields nothing", &sensitiveList{build: claims(fixed), sensitive: true}, withheld},
		{"no sensitive value", &sensitiveList{build: claims(token)}, asItCame("data-" + wrToken)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var got []string
			tr := NewTransformer(nil, nil)
			tr.SetWarningHandler(func(w string) { got = append(got, w) })
			tr.WarnForcedVolumes([]GeneratedApplication{sensitiveApp(t, "web", tc.cfg)})
			if !slices.Equal(got, []string{tc.want}) {
				t.Errorf("warnings = %q, want %q", got, tc.want)
			}
		})
	}

	t.Run("nothing to warn of renders nothing", func(t *testing.T) {
		cfg := &sensitiveList{build: wiConfigMaps(token), plain: "plain", sensitive: true}
		tr := NewTransformer(nil, nil)
		tr.SetWarningHandler(func(w string) { t.Errorf("warning: %s", w) })
		tr.WarnForcedVolumes([]GeneratedApplication{sensitiveApp(t, "web", cfg)})
		if cfg.renders != 0 {
			t.Errorf("%d render(s), want none", cfg.renders)
		}
	})
}

// A bundle's labels and annotations are added to its applications' objects where
// missing (generateBundle), and to the render without the sensitive values by the
// same merge (go-kure/launcher#2038), so a check compares the same objects.

// bundleInventory generates the one application "web", an application of its own
// that renders sensitive values through cfg, in a bundle that carries labels and
// annotations.
func bundleInventory(t *testing.T, labels, annotations map[string]string, cfg *sensitiveObjects) []GeneratedApplication {
	t.Helper()
	owned := wrapOwnedEntryConfigSensitive(cfg, "web", "web", ownershipScope, nil, nil, nil, nil, cfg)
	cluster := &stack.Cluster{Node: &stack.Node{Bundle: &stack.Bundle{
		Labels: labels, Annotations: annotations,
		Applications: []*stack.Application{stack.NewApplication("web", "shop", owned)},
	}}}
	apps, err := GenerateApplications(cluster)
	if err != nil {
		t.Fatalf("GenerateApplications: %v", err)
	}
	return apps
}

func TestWarnForcedVolumes_BundleMetadataIsInTheRenderWithoutSensitiveValues(t *testing.T) {
	forceKey := map[string]string{fluxForceAnnotation: "enabled"}
	claim := func(name func(string) string, own string) func(string) client.Object {
		return func(v string) client.Object {
			var annotations map[string]string
			if own != "" {
				annotations = forceAnnotated(own)
			}
			return *claimObject("shop", name(v), annotations)
		}
	}
	token := func(v string) string { return "data-" + v }
	fixed := func(string) string { return "data" }
	const withheld = `a PersistentVolumeClaim of component "web" is force-applied or to be: an update to an immutable field can delete and recreate it and lose its data; its name is withheld because it can repeat a sensitive value`
	asItCame := (&forcedVolume{kind: "PersistentVolumeClaim", name: "shop/data", producer: `component "web"`, annotated: true}).warning()
	for _, tc := range []struct {
		name                string
		labels, annotations map[string]string
		build               func(string) client.Object
		want                []string
	}{
		{"a bundle's force annotation", nil, forceKey, claim(fixed, ""), []string{asItCame}},
		{"a bundle's force label", forceKey, nil, claim(fixed, ""), []string{asItCame}},
		{"a name built from the value stays withheld", nil, forceKey, claim(token, ""), []string{withheld}},
		{"the object's own value wins over the bundle's", nil, forceKey, claim(fixed, "disabled"), nil},
		{"a bundle with neither adds nothing", nil, nil, claim(fixed, "enabled"), []string{asItCame}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := &sensitiveObjects{build: tc.build, token: wrToken, plain: "plain", sensitive: true}
			var got []string
			tr := NewTransformer(nil, nil)
			tr.SetWarningHandler(func(w string) { got = append(got, w) })
			tr.WarnForcedVolumes(bundleInventory(t, tc.labels, tc.annotations, cfg))
			if !slices.Equal(got, tc.want) {
				t.Errorf("warnings = %q, want %q", got, tc.want)
			}
		})
	}
}

// The render without the values carries the bundle's keys the object lacks, and the
// object's own value wins, as it does for the objects as generated; a bundle with
// none leaves the object's maps as they were.
func TestWithoutSensitiveValues_AddsTheBundleMetadataWhereMissing(t *testing.T) {
	build := func(v string) client.Object {
		return wrConfigMap("cm-"+v, map[string]string{"a": "own"})
	}
	for _, tc := range []struct {
		name                string
		labels, annotations map[string]string
		wantLabels          map[string]string
		wantAnnotations     map[string]string
	}{
		{"a bundle's labels and annotations", map[string]string{"a": "bundle", "b": "bundle"}, map[string]string{"x": "bundle"}, map[string]string{"a": "own", "b": "bundle"}, map[string]string{"x": "bundle"}},
		{"a bundle with neither", nil, nil, map[string]string{"a": "own"}, nil},
		{"a bundle with empty maps", map[string]string{}, map[string]string{}, map[string]string{"a": "own"}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := &sensitiveObjects{build: build, token: wrToken, plain: "plain", sensitive: true}
			apps := bundleInventory(t, tc.labels, tc.annotations, cfg)
			plain, components := withoutSensitiveValues(apps)
			if want := []string{"web"}; !slices.Equal(components, want) || len(plain[0].Objects) != 1 {
				t.Fatalf("components = %v with %d object(s), want %v with one", components, len(plain[0].Objects), want)
			}
			obj := *plain[0].Objects[0]
			if got := obj.GetLabels(); !maps.Equal(got, tc.wantLabels) {
				t.Errorf("labels = %v, want %v", got, tc.wantLabels)
			}
			if got := obj.GetAnnotations(); !maps.Equal(got, tc.wantAnnotations) || (tc.wantAnnotations == nil && got != nil) {
				t.Errorf("annotations = %v, want %v", got, tc.wantAnnotations)
			}
			// The objects as generated carry the same keys.
			for k, v := range tc.wantLabels {
				if got := (*apps[0].Objects[0]).GetLabels()[k]; got != v {
					t.Errorf("generated label %s = %q, want %q", k, got, v)
				}
			}
		})
	}
}

// The collision check keys an object by its identity, which labels and annotations
// are no part of: its refusal reads the same in a bundle that carries them.
func TestCheckInDocumentCollisions_BundleMetadataLeavesTheWithheldTextAlone(t *testing.T) {
	const tail = "; rename one so that each object has one producer"
	token := func(v string) client.Object { return wrConfigMap("cm-"+v, nil) }
	fixed := func(string) client.Object { return wrConfigMap("shared", nil) }
	for _, tc := range []struct {
		name  string
		build func(string) client.Object
		other client.Object
		want  string
	}{
		{"a name built from the value", token, wrConfigMap("cm-"+wrToken, nil), "generated-object collision: " + wiWithheldLine(`component "web"`) + tail},
		{"the same collision without the value", fixed, wrConfigMap("shared", nil), `generated-object collision: ConfigMap "shared" is generated by both component "web" and component "api"` + tail},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, meta := range []map[string]string{nil, {"bundle": "set"}} {
				cfg := &sensitiveObjects{build: tc.build, token: wrToken, plain: "plain", sensitive: true}
				err := CheckInDocumentCollisions(append(bundleInventory(t, meta, meta, cfg), producerOf("api", tc.other)))
				if err == nil || err.Error() != tc.want {
					t.Errorf("bundle meta %v: err = %v, want %q", meta, err, tc.want)
				}
			}
		})
	}
}
