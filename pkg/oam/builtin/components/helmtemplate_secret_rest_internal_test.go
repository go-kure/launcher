package components

import (
	"slices"
	"strings"
	"testing"

	"github.com/go-kure/kure/pkg/manifest"
	"github.com/go-kure/kure/pkg/stack"
	"github.com/go-kure/kure/pkg/stack/helm"
	"github.com/go-kure/kure/pkg/stack/layout"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam"
)

// The refusals of a rendered object under secretValues beside the render's and
// the policy's checks (go-kure/launcher#1784): a contradicted scope override, a
// hook-group name, and what the transform's ownership wrapper refuses.

// TestHelmTemplate_RenderRefusalWithheldForOneDifference: the whole text is
// compared, so a refusal that differs from the one without secretValues in the
// object's name alone, or in the cause alone, is withheld.
func TestHelmTemplate_RenderRefusalWithheldForOneDifference(t *testing.T) {
	for _, tc := range []struct{ name, raw string }{
		{"only the object name differs", srDeployment + strings.ReplaceAll(srBadMount, "TOKEN", "abs")},
		{"only the cause differs", strings.ReplaceAll(srDeployment, "TOKEN", "web") + srBadMount},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := secretTemplateFixture(t, nil, map[string]any{"token": sensitiveValue}, tokenRender(tc.raw))
			_, err := cfg.Generate(nil)
			assertWithholdsSensitive(t, err)
			if want := srWithheld(`helmtemplate "myapp"`, "Deployment", "volume mount"); err.Error() != want {
				t.Errorf("err = %q, want %q", err, want)
			}
		})
	}
}

func TestHelmTemplate_ScopeOverrideRefusalWithholdsSecretValues(t *testing.T) {
	// A Widget the chart's own CRD makes namespaced, which the document calls
	// cluster-scoped.
	raw := func(name string) string {
		return nsRender(
			nsFixtureCRD("Widget", "widgets", "Namespaced", ""),
			nsDoc("fixtures.example.com/v1", "Widget", name, "", ""),
		)
	}
	overrides := map[schema.GroupVersionKind]manifest.ScopeResult{
		{Group: "fixtures.example.com", Version: "v1", Kind: "Widget"}: manifest.ScopeCluster,
	}
	refusalOf := func(name string) string {
		return `helmtemplate "myapp": object Widget "` + name + `": scopeOverrides says Cluster but the CustomResourceDefinition for Widget.fixtures.example.com the chart renders declares Namespaced; that CRD defines the scope the cluster will serve, so drop the override`
	}
	const withheld = `helmtemplate "myapp": a scopeOverrides entry is contradicted by a CustomResourceDefinition the chart renders with secretValues, and not the same way without them; the object's name and the cause are withheld because they can repeat a sensitive value`
	secret := map[string]any{"token": sensitiveValue}
	failsWithout := func(url, version string, values map[string]any, opts ...helm.RenderOption) ([]byte, error) {
		if _, ok := values["token"]; !ok {
			return nil, errors.New("render templates: token is required")
		}
		return tokenRender(raw("TOKEN"))(url, version, values, opts...)
	}
	for _, tc := range []struct {
		name   string
		secret map[string]any
		render renderChartFunc
		want   string
	}{
		{"withheld", secret, tokenRender(raw("TOKEN")), withheld},
		{"the render without them fails", secret, failsWithout, withheld},
		{"the same refusal without them", secret, tokenRender(raw("w")), refusalOf("w")},
		{"no secretValues", nil, tokenRender(raw("TOKEN")), refusalOf("plain")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := secretTemplateFixture(t, nil, tc.secret, tc.render)
			cfg.ScopeOverrides = overrides
			_, err := cfg.Generate(nil)
			assertWithholdsSensitive(t, err)
			if err.Error() != tc.want {
				t.Errorf("err = %q, want %q", err, tc.want)
			}
			if cfg.rendered || cfg.hookGroups != nil {
				t.Error("a refused render was kept")
			}
		})
	}
}

func TestHelmTemplate_HookGroupNameRefusalWithholdsSecretValues(t *testing.T) {
	// One ordinary object and one hook whose phase, and so whose group's name,
	// the chart writes.
	raw := func(hook string) string {
		return nsRender(
			nsDoc("v1", "ConfigMap", "main", "", ""),
			nsDoc("v1", "ConfigMap", "hooked", "", hook),
		)
	}
	// Two hooks and nothing else, the chart's own sorted ahead of the other: an
	// invalid prefix is refused for the first name, which is then the chart's.
	hooksOnly := func(hook string) string {
		return nsRender(
			nsDoc("v1", "ConfigMap", "hooked", "", hook),
			nsDoc("v1", "ConfigMap", "last", "", "zz-custom"),
		)
	}
	// 60 characters: every child name is over 63.
	long := strings.Repeat("p", 60)
	const withheld = `helmtemplate: component "myapp": a hook-group name of the chart rendered with secretValues is refused, and not the same way without them; the name and the cause are withheld because they can repeat a sensitive value`
	secret := map[string]any{"token": sensitiveValue}

	// callers are the two places that return the refusal.
	callers := map[string]func(t *testing.T, cfg *HelmTemplateConfig) error{
		"CheckHookGroupNames": func(t *testing.T, cfg *HelmTemplateConfig) error {
			t.Helper()
			if err := cfg.ApplyPolicy(&oam.NoopPolicy{}); err != nil {
				t.Fatalf("ApplyPolicy: %v", err)
			}
			return cfg.CheckHookGroupNames()
		},
		"AugmentLayout": func(_ *testing.T, cfg *HelmTemplateConfig) error {
			return cfg.AugmentLayout(&layout.ManifestLayout{Name: "myapp", Namespace: "apps"})
		},
	}
	for caller, refusalFrom := range callers {
		t.Run(caller, func(t *testing.T) {
			refusedOf := func(t *testing.T, secretValues map[string]any, prefix, rendered string) error {
				t.Helper()
				cfg := secretTemplateFixture(t, nil, secretValues, tokenRender(rendered))
				cfg.HookGroupNamePrefix = prefix
				err := refusalFrom(t, cfg)
				assertWithholdsSensitive(t, err)
				return err
			}
			refused := func(t *testing.T, secretValues map[string]any, prefix, hook string) error {
				t.Helper()
				return refusedOf(t, secretValues, prefix, raw(hook))
			}

			t.Run("too long, withheld", func(t *testing.T) {
				err := refused(t, secret, long, "TOKEN")
				if err.Error() != withheld {
					t.Errorf("err = %q, want %q", err, withheld)
				}
				var refusal *oam.HookGroupNameError
				if !errors.As(err, &refusal) || !errors.Is(err, oam.ErrHookGroupNameTooLong) {
					t.Fatalf("err = %T, want a *oam.HookGroupNameError that answers to ErrHookGroupNameTooLong", err)
				}
				if refusal.Component != "myapp" || refusal.Prefix != long || refusal.Name != "" || refusal.Length != 0 {
					t.Errorf("refusal = %+v, want the component and prefix kept, the name and length cleared", *refusal)
				}
			})

			t.Run("no subdomain, withheld", func(t *testing.T) {
				err := refusedOf(t, secret, "Bad_Prefix", hooksOnly("TOKEN"))
				if err.Error() != withheld {
					t.Errorf("err = %q, want %q", err, withheld)
				}
				if errors.Is(err, oam.ErrHookGroupNameTooLong) {
					t.Error("the refusal of a name that is no subdomain answers to oam.ErrHookGroupNameTooLong")
				}
			})

			t.Run("no subdomain, a name that holds none of them", func(t *testing.T) {
				// The first name checked is the main group's, the same either way.
				err := refused(t, secret, "Bad_Prefix", "TOKEN")
				if !strings.Contains(err.Error(), `"Bad_Prefix-00-main"`) || strings.Contains(err.Error(), "withheld") {
					t.Errorf("err = %v, want it reported as it came", err)
				}
			})

			t.Run("the same refusal without them", func(t *testing.T) {
				err := refused(t, secret, long, "pre-install")
				var refusal *oam.HookGroupNameError
				if !errors.As(err, &refusal) || refusal.Name != long+"-00-pre-install" {
					t.Errorf("err = %v, want it reported as it came", err)
				}
			})

			t.Run("no secretValues", func(t *testing.T) {
				err := refused(t, nil, long, "TOKEN")
				var refusal *oam.HookGroupNameError
				if !errors.As(err, &refusal) || !strings.HasSuffix(refusal.Name, "-plain") || !strings.Contains(err.Error(), refusal.Name) {
					t.Errorf("err = %v, want it reported as it came", err)
				}
			})
		})
	}
}

func TestHelmTemplate_RenderWithoutSensitiveValues(t *testing.T) {
	raw := nsRender(nsDoc("v1", "ConfigMap", "TOKEN", "", ""))

	t.Run("no secretValues", func(t *testing.T) {
		renders := 0
		cfg := secretTemplateFixture(t, nil, nil, func(string, string, map[string]any, ...helm.RenderOption) ([]byte, error) {
			renders++
			return []byte(raw), nil
		})
		if objects, sensitive := cfg.RenderWithoutSensitiveValues(); objects != nil || sensitive || renders != 0 {
			t.Errorf("objects = %v, sensitive = %t after %d render(s), want none, false and none", objects, sensitive, renders)
		}
	})

	t.Run("the objects without them, namespaces stamped", func(t *testing.T) {
		cfg := secretTemplateFixture(t, nil, map[string]any{"token": sensitiveValue}, tokenRender(raw))
		objects, sensitive := cfg.RenderWithoutSensitiveValues()
		var got []string
		for _, o := range objects {
			got = append(got, o.GetNamespace()+"/"+o.GetName())
		}
		if !sensitive || !slices.Equal(got, []string{"default/plain"}) {
			t.Errorf("objects = %v, sensitive = %t, want default/plain and true", got, sensitive)
		}
		if cfg.rendered || cfg.hookGroups != nil {
			t.Error("the render without them was kept as the config's own")
		}
	})

	t.Run("a render that fails", func(t *testing.T) {
		cfg := secretTemplateFixture(t, nil, map[string]any{"token": sensitiveValue}, func(string, string, map[string]any, ...helm.RenderOption) ([]byte, error) {
			return nil, errors.New("boom")
		})
		if objects, sensitive := cfg.RenderWithoutSensitiveValues(); objects != nil || !sensitive {
			t.Errorf("objects = %v, sensitive = %t, want none and true", objects, sensitive)
		}
	})
}

// stubbedHelmTemplate is the helmtemplate handler with a stub renderer.
type stubbedHelmTemplate struct {
	HelmTemplateHandler
	render renderChartFunc
}

func (h *stubbedHelmTemplate) ToApplicationConfig(c *oam.Component, namespace string) (stack.ApplicationConfig, error) {
	cfg, err := h.HelmTemplateHandler.ToApplicationConfig(c, namespace)
	if err != nil {
		return nil, err
	}
	cfg.(*HelmTemplateConfig).renderChart = h.render
	return cfg, nil
}

// opaqueTrait wraps its component's config in a decorator that forwards nothing
// but Generate, as a consumer's own may.
type opaqueTrait struct{}

func (opaqueTrait) CanHandle(traitType string) bool { return traitType == "opaque" }

func (opaqueTrait) Apply(_ *oam.Trait, app *stack.Application, _ *stack.Bundle) error {
	app.SetConfig(opaqueConfig{inner: app.Config})
	return nil
}

type opaqueConfig struct{ inner stack.ApplicationConfig }

func (c opaqueConfig) Generate(app *stack.Application) ([]*client.Object, error) {
	return c.inner.Generate(app)
}

// noConfigMaps is NoopPolicy that keeps every ConfigMap out of the build.
type noConfigMaps struct{ *oam.NoopPolicy }

func (noConfigMaps) AllowedObjectKinds() []schema.GroupKind { return nil }
func (noConfigMaps) ForbiddenObjectKinds() []schema.GroupKind {
	return []schema.GroupKind{{Kind: "ConfigMap"}}
}
func (noConfigMaps) AllowClusterScopedObjects() bool { return true }

// The transform reads the config's render without secretValues before a trait
// wraps it, so a decorator cannot hide it from the ownership wrapper.
func TestHelmTemplate_TransformWithholdsSecretValues(t *testing.T) {
	handler := &stubbedHelmTemplate{render: tokenRender(nsRender(nsDoc("v1", "ConfigMap", "TOKEN", "", "")))}
	tr := oam.NewTransformer(
		map[string]oam.ComponentHandler{"helmtemplate": handler},
		map[string]oam.TraitHandler{"opaque": opaqueTrait{}},
	)
	cluster, err := tr.Transform(&oam.Application{
		APIVersion: "launcher.gokure.dev/v1alpha1",
		Kind:       "Application",
		Metadata:   oam.Metadata{Name: "shop"},
		Spec: oam.ApplicationSpec{Components: []oam.Component{{
			Name: "myapp",
			Type: "helmtemplate",
			Properties: map[string]any{
				"chart":        "myapp",
				"source":       map[string]any{"url": "https://charts.example.com"},
				"secretValues": map[string]any{"token": sensitiveValue},
			},
			Traits: []oam.Trait{{Type: "opaque"}},
		}}},
	}, oam.TransformContext{Policy: noConfigMaps{&oam.NoopPolicy{}}})
	if err != nil {
		t.Fatalf("Transform: %v", err)
	}
	_, err = oam.GenerateApplications(cluster)
	assertWithholdsSensitive(t, err)
	const want = `component "myapp": a rendered ConfigMap is refused by the object kind check with secretValues, and not the same way without them; the object's name and the cause are withheld because they can repeat a sensitive value`
	if err.Error() != want {
		t.Errorf("err = %q, want %q", err, want)
	}
}
