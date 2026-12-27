package components

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/go-kure/kure/pkg/manifest"
	"github.com/go-kure/kure/pkg/stack/layout"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/go-kure/launcher/pkg/oam"
)

// HelmTemplateConfig.HookPhases (go-kure/launcher#2231): the hook events whose
// objects a render keeps. What it leaves out is gone before the first check.

const (
	// hpSound is an image srRegistries allows, hpForbidden one it refuses.
	hpSound     = "registry.example/team/app:1.2.3"
	hpForbidden = "other.example/team/app:1.2.3"
)

// hpMain is an ordinary object.
const hpMain = "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: main\n"

// hpJob is a Job running image, with hook as its helm.sh/hook annotation; "-"
// writes no annotation.
func hpJob(name, hook, image string) string {
	annotations := ""
	if hook != "-" {
		annotations = "  annotations:\n    helm.sh/hook: \"" + hook + "\"\n"
	}
	return "apiVersion: batch/v1\nkind: Job\nmetadata:\n  name: " + name + "\n" + annotations +
		"spec:\n  template:\n    spec:\n      restartPolicy: Never\n      containers:\n        - name: c\n          image: " + image + "\n" +
		"          resources:\n            requests: {cpu: 10m, memory: 16Mi}\n            limits: {cpu: 10m, memory: 16Mi}\n"
}

func hpChart(docs ...string) string { return strings.Join(docs, "---\n") }

// hpFixture is a config rendering raw with HookPhases set to phases, with
// secretValues when secret is true.
func hpFixture(t *testing.T, raw string, secret bool, phases []string) *HelmTemplateConfig {
	t.Helper()
	var cfg *HelmTemplateConfig
	if secret {
		cfg = secretTemplateFixture(t, nil, map[string]any{"password": sensitiveValue}, stubRender(raw))
	} else {
		cfg = helmTemplateFixture(t, stubRender(raw))
	}
	cfg.HookPhases = phases
	return cfg
}

// hpNames applies srRegistries and returns the names Generate emits, after
// checking that RenderedObjects emits the same ones.
func hpNames(t *testing.T, cfg *HelmTemplateConfig) []string {
	t.Helper()
	if err := cfg.ApplyPolicy(srRegistries()); err != nil {
		t.Fatalf("ApplyPolicy: %v", err)
	}
	names := renderedNames(t, cfg)
	rendered, ok, err := cfg.RenderedObjects()
	if err != nil || !ok {
		t.Fatalf("RenderedObjects: %v, %v", ok, err)
	}
	if got := generatedNames(rendered.Objects); !slices.Equal(got, names) {
		t.Errorf("RenderedObjects = %v, Generate = %v", got, names)
	}
	return names
}

// hpFlat is a layout holding cfg's Generate output.
func hpFlat(t *testing.T, cfg *HelmTemplateConfig) *layout.ManifestLayout {
	t.Helper()
	objects, err := cfg.Generate(nil)
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	ml := &layout.ManifestLayout{Name: "myapp"}
	for _, o := range objects {
		ml.Resources = append(ml.Resources, *o)
	}
	return ml
}

// hpLayout hands cfg's Generate output to AugmentLayout.
func hpLayout(t *testing.T, cfg *HelmTemplateConfig) (*layout.ManifestLayout, error) {
	t.Helper()
	ml := hpFlat(t, cfg)
	return ml, cfg.AugmentLayout(ml)
}

func hpPhaseNames(cfg *HelmTemplateConfig) []string {
	phases := make([]string, len(cfg.hookGroups))
	for i, g := range cfg.hookGroups {
		phases[i] = g.Phase
	}
	return phases
}

func TestHelmTemplateHookPhases(t *testing.T) {
	for _, secret := range []bool{false, true} {
		name := "plain"
		if secret {
			name = "secretValues"
		}
		t.Run(name, func(t *testing.T) {
			t.Run("a violation in an unlisted hook does not refuse", func(t *testing.T) {
				raw := hpChart(hpMain, hpJob("migrate", "pre-install", hpForbidden))
				for _, phases := range [][]string{{}, {"post-install"}} {
					cfg := hpFixture(t, raw, secret, phases)
					if got := hpNames(t, cfg); !slices.Equal(got, []string{"main"}) {
						t.Errorf("phases %v: generated %v, want [main]", phases, got)
					}
					if !secret {
						continue
					}
					plain, _ := cfg.RenderWithoutSensitiveValues()
					if got := resourceNames(plain); !slices.Equal(got, []string{"main"}) {
						t.Errorf("phases %v: rendered without secretValues %v, want [main]", phases, got)
					}
				}
			})

			t.Run("a violation in a listed hook refuses", func(t *testing.T) {
				// The unlisted hook sorts first: a second render that kept it
				// would refuse in other words, and the refusal would be withheld.
				for _, phase := range []string{"post-install", "test"} {
					raw := hpChart(hpMain, hpJob("unlisted", "pre-install", hpForbidden), hpJob("migrate", phase, hpForbidden))
					err := hpFixture(t, raw, secret, []string{phase}).ApplyPolicy(srRegistries())
					if err == nil {
						t.Fatalf("phase %s: ApplyPolicy passed", phase)
					}
					assertWithholdsSensitive(t, err, `helmtemplate: rendered Job "default/migrate"`, hpForbidden)
				}
			})

			t.Run("an ordinary object is refused with an empty list", func(t *testing.T) {
				raw := hpChart(hpJob("worker", "-", hpForbidden))
				err := hpFixture(t, raw, secret, []string{}).ApplyPolicy(srRegistries())
				if err == nil {
					t.Fatal("ApplyPolicy passed")
				}
				assertWithholdsSensitive(t, err, `helmtemplate: rendered Job "default/worker"`)
			})
		})
	}

	t.Run("annotation and list are read as Helm reads an event", func(t *testing.T) {
		for _, tc := range []struct{ hook, listed string }{
			{"test", "test"},
			{"test-success", "test"},
			{"test", "test-success"},
			{" Pre-Delete , TEST ", "test"},
			{"pre-delete", " PRE-DELETE "},
			{"post-rollback,pre-rollback", "post-rollback"},
		} {
			cfg := hpFixture(t, hpChart(hpMain, hpJob("hook", tc.hook, hpSound)), false, []string{tc.listed})
			if got := hpNames(t, cfg); !slices.Equal(got, []string{"main", "hook"}) {
				t.Errorf("hook %q listed %q: generated %v, want [main hook]", tc.hook, tc.listed, got)
			}
		}
	})

	t.Run("an empty or unknown event leaves the object out", func(t *testing.T) {
		for _, hook := range []string{"", "crd-install", "pre-install,", "pre-install,crd-install"} {
			cfg := hpFixture(t, hpChart(hpMain, hpJob("hook", hook, hpForbidden)), false, []string{"pre-install"})
			if got := hpNames(t, cfg); !slices.Equal(got, []string{"main"}) {
				t.Errorf("hook %q: generated %v, want [main]", hook, got)
			}
		}
	})

	t.Run("nil keeps today's render and refusals", func(t *testing.T) {
		raw := hpChart(hpMain, hpJob("custom", "crd-install", hpSound), hpJob("empty", "", hpSound),
			hpJob("smoke", "test", hpForbidden), hpJob("migrate", "pre-install", hpSound))
		if got, want := hpNames(t, hpFixture(t, raw, false, nil)), []string{"migrate", "main", "empty", "custom"}; !slices.Equal(got, want) {
			t.Errorf("generated %v, want %v", got, want)
		}
		err := hpFixture(t, hpJob("migrate", "pre-install", hpForbidden), false, nil).ApplyPolicy(srRegistries())
		if err == nil || !strings.HasPrefix(err.Error(), `helmtemplate: rendered Job "default/migrate": `) {
			t.Errorf("err = %v", err)
		}
	})

	t.Run("a left-out CustomResourceDefinition defines no scope", func(t *testing.T) {
		raw := hpChart(hpMain, nsFixtureCRD("Widget", "widgets", "Namespaced", "pre-install"),
			nsDoc("fixtures.example.com/v1", "Widget", "w", "", ""))
		cfg := hpFixture(t, raw, false, []string{})
		cfg.ScopeOverrides = map[schema.GroupVersionKind]manifest.ScopeResult{
			{Group: "fixtures.example.com", Version: "v1", Kind: "Widget"}: manifest.ScopeCluster,
		}
		if got := hpNames(t, cfg); !slices.Equal(got, []string{"main", "w"}) {
			t.Errorf("generated %v, want [main w]", got)
		}
	})

	t.Run("only the listed events decide the group", func(t *testing.T) {
		for _, tc := range []struct {
			hook         string
			listed       []string
			names, group []string
		}{
			{"pre-install,pre-delete", []string{"pre-install"}, []string{"hook", "main", "after"}, []string{"pre-install", "", "post-install"}},
			{"pre-install,pre-delete", []string{"pre-install", "pre-delete"}, []string{"hook", "main", "after"}, []string{"pre-install", "", "post-install"}},
			{"pre-install,pre-delete", []string{"pre-delete"}, []string{"main", "after", "hook"}, []string{"", "post-install", "pre-delete"}},
			{"pre-install,post-upgrade", []string{"post-upgrade"}, []string{"main", "after", "hook"}, []string{"", "post-install", "post-upgrade"}},
			{"test,post-delete", []string{"test", "post-delete"}, []string{"main", "after", "hook"}, []string{"", "post-install", "post-delete"}},
		} {
			raw := hpChart(hpMain, hpJob("after", "post-install", hpSound), hpJob("hook", tc.hook, hpSound))
			cfg := hpFixture(t, raw, false, append([]string{"post-install"}, tc.listed...))
			if got := hpNames(t, cfg); !slices.Equal(got, tc.names) {
				t.Errorf("hook %q listed %v: generated %v, want %v", tc.hook, tc.listed, got, tc.names)
			}
			if got := hpPhaseNames(cfg); !slices.Equal(got, tc.group) {
				t.Errorf("hook %q listed %v: groups %q, want %q", tc.hook, tc.listed, got, tc.group)
			}
		}
	})

	t.Run("AugmentLayout refuses a kept event with no delivery place", func(t *testing.T) {
		for _, phase := range []string{"test", "pre-delete", "post-delete", "pre-rollback", "post-rollback"} {
			for _, raw := range []string{
				hpJob("hook", phase, hpSound),
				hpChart(hpMain, hpJob("hook", "pre-install,"+phase, hpSound)),
			} {
				for _, secret := range []bool{false, true} {
					cfg := hpFixture(t, raw, secret, []string{phase})
					cfg.LayoutKustomizationName = "flux-name"
					ml := hpFlat(t, cfg)
					before := *ml
					before.Resources = slices.Clone(ml.Resources)
					err := cfg.AugmentLayout(ml)
					if err == nil {
						t.Fatalf("phase %s: AugmentLayout passed", phase)
					}
					assertWithholdsSensitive(t, err, `helmtemplate "myapp"`, "HookPhases")
					if named := strings.Contains(err.Error(), "a "+phase+" hook"); named == secret {
						t.Errorf("phase %s, secretValues %v: names the event: %v: %v", phase, secret, named, err)
					}
					if !reflect.DeepEqual(*ml, before) {
						t.Errorf("phase %s: the refused layout was changed: %+v", phase, *ml)
					}
				}
			}
		}
	})

	t.Run("the refusal reads the same whichever event secretValues selected", func(t *testing.T) {
		var messages []string
		for _, phase := range []string{"pre-delete", "post-delete"} {
			cfg := hpFixture(t, hpJob("hook", phase, hpSound), true, []string{"pre-delete", "post-delete"})
			_, err := hpLayout(t, cfg)
			if err == nil {
				t.Fatalf("phase %s: AugmentLayout passed", phase)
			}
			messages = append(messages, err.Error())
		}
		if messages[0] != messages[1] {
			t.Errorf("refusals differ:\n%s\n%s", messages[0], messages[1])
		}
	})

	t.Run("a kept late hook keeps its weight order and annotations", func(t *testing.T) {
		weighted := func(name, weight string) string {
			return strings.Replace(hpJob(name, "test", hpSound), "  annotations:\n",
				"  annotations:\n    helm.sh/hook-weight: \""+weight+"\"\n", 1)
		}
		cfg := hpFixture(t, hpChart(hpMain, weighted("heavy", "5"), weighted("light", "-1")), false, []string{"test"})
		objects, err := cfg.Generate(nil)
		if err != nil {
			t.Fatalf("Generate: %v", err)
		}
		if got, want := generatedNames(objects), []string{"main", "light", "heavy"}; !slices.Equal(got, want) {
			t.Fatalf("generated %v, want %v", got, want)
		}
		for i, weight := range []string{"-1", "5"} {
			annotations := (*objects[i+1]).GetAnnotations()
			if annotations["helm.sh/hook"] != "test" || annotations["helm.sh/hook-weight"] != weight {
				t.Errorf("annotations of %s = %v", (*objects[i+1]).GetName(), annotations)
			}
		}
	})

	t.Run("AugmentLayout builds the kept install hooks", func(t *testing.T) {
		raw := hpChart(hpMain, hpJob("hook", "pre-install,pre-delete", hpSound), hpJob("smoke", "test", hpSound))
		ml, err := hpLayout(t, hpFixture(t, raw, false, []string{"pre-install"}))
		if err != nil {
			t.Fatalf("AugmentLayout: %v", err)
		}
		var children []string
		for _, child := range ml.Children {
			children = append(children, child.Name)
		}
		if want := []string{"myapp-00-pre-install", "myapp-01-main"}; !slices.Equal(children, want) {
			t.Errorf("children = %v, want %v", children, want)
		}
	})

	t.Run("an entry that is no Helm event is refused", func(t *testing.T) {
		for _, entry := range []string{"tests", "", "crd-install"} {
			cfg := hpFixture(t, hpMain, false, []string{"test", entry})
			for _, err := range []error{cfg.ApplyPolicy(&oam.NoopPolicy{}), func() error { _, err := cfg.Generate(nil); return err }()} {
				if err == nil {
					t.Fatalf("entry %q: passed", entry)
				}
				assertErrorMentions(t, err, "helmtemplate", "HookPhases", `"`+entry+`"`)
			}
		}
	})
}
