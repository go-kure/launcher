package components

import (
	"strings"
	"testing"

	"github.com/go-kure/kure/pkg/stack/helm"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam"
)

// A refusal of a rendered object under secretValues (go-kure/launcher#1784):
// the checks of the render and the policy check quote what they refuse, so with
// secretValues set a refusal is reported only when the render without them is
// refused in the same words.

// srDeployment is a rendered Deployment named TOKEN, up to its pod spec.
const srDeployment = "apiVersion: apps/v1\nkind: Deployment\nmetadata:\n  name: TOKEN\nspec:\n  selector:\n    matchLabels:\n      app: web\n  template:\n    metadata:\n      labels:\n        app: web\n    spec:\n"

const (
	srImage = "          image: registry.example/team/app:1.2.3\n"
	// Each pod spec below is refused by one check, in words that quote TOKEN.
	srSameNames = "      containers:\n        - name: TOKEN\n" + srImage + "        - name: TOKEN\n" + srImage
	srBadMount  = "      containers:\n        - name: app\n" + srImage +
		"          volumeMounts:\n            - name: data\n              mountPath: /data\n              subPath: /TOKEN\n" +
		"      volumes:\n        - name: data\n          emptyDir: {}\n"
	srInitProbe = "      initContainers:\n        - name: TOKEN\n" + srImage + "          livenessProbe:\n            exec:\n              command: [\"true\"]\n" +
		"      containers:\n        - name: app\n" + srImage
	srTokenImage = "      containers:\n        - name: app\n          image: TOKEN.example/team/app:1.2.3\n"
	srFixedImage = "      containers:\n        - name: app\n          image: other.example/team/app:1.2.3\n"
	srSound      = "      containers:\n        - name: app\n" + srImage
)

// tokenRender renders raw with TOKEN replaced by values.token, or by "plain"
// when the render has none.
func tokenRender(raw string) renderChartFunc {
	return func(_, _ string, values map[string]any, _ ...helm.RenderOption) ([]byte, error) {
		token, ok := values["token"].(string)
		if !ok {
			token = "plain"
		}
		return []byte(strings.ReplaceAll(raw, "TOKEN", token)), nil
	}
}

// srWithheld is the whole text of a withheld refusal.
func srWithheld(prefix, kind, check string) string {
	return prefix + ": rendered " + kind + " is refused by the " + check + " check with secretValues, and not the same way without them; " +
		"the object's name and the cause are withheld because they can repeat a sensitive value"
}

// srRegistries allows the chart's host and the registry the sound image is on.
func srRegistries() oam.EnvironmentPolicy {
	return fakePolicy{EnvironmentPolicy: &oam.NoopPolicy{}, allowed: []string{"charts.example.com", "registry.example"}}
}

func TestHelmTemplate_RenderRefusalWithholdsSecretValues(t *testing.T) {
	passesWithout := func(_, _ string, values map[string]any, opts ...helm.RenderOption) ([]byte, error) {
		raw := srDeployment + srSound
		if _, ok := values["token"]; ok {
			raw = srDeployment + srBadMount
		}
		return tokenRender(raw)("", "", values, opts...)
	}
	failsWithout := func(_, _ string, values map[string]any, opts ...helm.RenderOption) ([]byte, error) {
		if _, ok := values["token"]; !ok {
			return nil, errors.New("render templates: token is required")
		}
		return tokenRender(srDeployment+srBadMount)("", "", values, opts...)
	}
	for _, tc := range []struct {
		name   string
		render renderChartFunc
		check  string
	}{
		{"container names", tokenRender(srDeployment + srSameNames), "container name"},
		{"mounts", tokenRender(srDeployment + srBadMount), "volume mount"},
		{"pod rules", tokenRender(srDeployment + srInitProbe), "pod rules"},
		{"the render without them passes", passesWithout, "volume mount"},
		{"the render without them fails", failsWithout, "volume mount"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := secretTemplateFixture(t, nil, map[string]any{"token": sensitiveValue}, tc.render)
			_, err := cfg.Generate(nil)
			assertWithholdsSensitive(t, err)
			if want := srWithheld(`helmtemplate "myapp"`, "Deployment", tc.check); err.Error() != want {
				t.Errorf("err = %q, want %q", err, want)
			}
			if cfg.rendered || cfg.hookGroups != nil {
				t.Error("a refused render was kept")
			}
		})
	}
}

// TestHelmTemplate_ContainerNameRefusalTheSameWithoutSecretValues: a refusal
// the render without secretValues gets word for word holds none of them, so it
// is reported as it came. The mount and pod rule cases are
// TestHelmTemplate_MountRefusalWithSecretValues and
// TestHelmTemplate_PodRuleRefusalWithSecretValues.
func TestHelmTemplate_ContainerNameRefusalTheSameWithoutSecretValues(t *testing.T) {
	raw := strings.ReplaceAll(srDeployment+srSameNames, "TOKEN", "web")
	cfg := secretTemplateFixture(t, nil, map[string]any{"token": sensitiveValue}, tokenRender(raw))
	_, err := cfg.Generate(nil)
	assertWithholdsSensitive(t, err, `helmtemplate "myapp": rendered Deployment "default/web": spec.template.spec.containers[1] "web"`)
	if strings.Contains(err.Error(), "withheld") {
		t.Errorf("err = %v, want it reported as it came", err)
	}
}

// TestHelmTemplate_RenderRefusalWithoutSecretValues: with no secretValues the
// refusal is word for word what the check says, from one render.
func TestHelmTemplate_RenderRefusalWithoutSecretValues(t *testing.T) {
	calls := 0
	cfg := helmTemplateFixture(t, func(string, string, map[string]any, ...helm.RenderOption) ([]byte, error) {
		calls++
		return []byte(mcBadDeployment), nil
	})
	_, err := cfg.Generate(nil)
	want := `helmtemplate "myapp": rendered Deployment "default/web": spec.template.spec.containers[0] "app": volumeMounts[0].subPath: must be a relative path, got "/abs-token"`
	if err == nil || err.Error() != want {
		t.Errorf("err = %v, want %q", err, want)
	}
	if calls != 1 {
		t.Errorf("the chart was rendered %d times, want once", calls)
	}
}

func TestHelmTemplate_PolicyRefusalWithholdsSecretValues(t *testing.T) {
	secret := map[string]any{"token": sensitiveValue}

	t.Run("a refused image keeps its class", func(t *testing.T) {
		cfg := secretTemplateFixture(t, nil, secret, tokenRender(srDeployment+srTokenImage))
		err := cfg.ApplyPolicy(srRegistries())
		assertWithholdsSensitive(t, err)
		if want := srWithheld("helmtemplate", "Deployment", "policy"); err.Error() != want {
			t.Errorf("err = %q, want %q", err, want)
		}
		var refusal *oam.PolicyRefusal
		if !errors.As(err, &refusal) || refusal.Class != oam.RefusalRegistry {
			t.Errorf("err = %v, want a policy refusal of class %q", err, oam.RefusalRegistry)
		}
	})

	t.Run("a refused source address is withheld", func(t *testing.T) {
		raw := "apiVersion: source.toolkit.fluxcd.io/v1\nkind: HelmRepository\nmetadata:\n  name: web\nspec:\n  url: https://TOKEN.example/charts\n"
		cfg := secretTemplateFixture(t, nil, secret, tokenRender(raw))
		err := cfg.ApplyPolicy(srRegistries())
		assertWithholdsSensitive(t, err)
		if want := srWithheld("helmtemplate", "HelmRepository", "policy"); err.Error() != want {
			t.Errorf("err = %q, want %q", err, want)
		}
	})

	t.Run("an untyped object's kind is not shown", func(t *testing.T) {
		raw := "apiVersion: apps/TOKEN\nkind: Deployment\nmetadata:\n  name: TOKEN\n"
		cfg := secretTemplateFixture(t, nil, secret, tokenRender(raw))
		err := cfg.ApplyPolicy(srRegistries())
		assertWithholdsSensitive(t, err)
		if want := srWithheld("helmtemplate", "object", "policy"); err.Error() != want {
			t.Errorf("err = %q, want %q", err, want)
		}
	})

	t.Run("a refusal with no policy class stays without one", func(t *testing.T) {
		raw := srDeployment + "      containers:\n        - name: app\n          image: registry.example/TOKEN\n"
		cfg := secretTemplateFixture(t, nil, secret, tokenRender(raw))
		err := cfg.ApplyPolicy(srRegistries())
		assertWithholdsSensitive(t, err)
		if want := srWithheld("helmtemplate", "Deployment", "policy"); err.Error() != want {
			t.Errorf("err = %q, want %q", err, want)
		}
		var refusal *oam.PolicyRefusal
		if errors.As(err, &refusal) {
			t.Errorf("err carries policy class %q, want none", refusal.Class)
		}
	})

	t.Run("the same refusal without them is reported", func(t *testing.T) {
		raw := strings.ReplaceAll(srDeployment+srFixedImage, "TOKEN", "web")
		cfg := secretTemplateFixture(t, nil, secret, tokenRender(raw))
		err := cfg.ApplyPolicy(srRegistries())
		assertWithholdsSensitive(t, err, `helmtemplate: rendered Deployment "default/web"`, "other.example/team/app:1.2.3")
	})
}
