package traits_test

import (
	"reflect"
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin/traits"
)

// The env and envFrom traits through the engine (go-kure/launcher#102, work item 3). The
// webservice is the real component type; the "chart" cases use a manifests source that yields
// the typed objects a chart would render, as the target tests do.

// generateEnv transforms comp and generates it, and returns the containers of every
// Deployment as "<Deployment>:<container>".
func generateEnv(t *testing.T, comp oam.Component) (map[string]corev1.Container, error) {
	t.Helper()
	app := &oam.Application{
		APIVersion: oam.SupportedAPIVersion,
		Kind:       "Application",
		Metadata:   oam.Metadata{Name: "pkg", Namespace: "default"},
		Spec:       oam.ApplicationSpec{Components: []oam.Component{comp}},
	}
	cluster, err := disruptionTransformer().Transform(app, oam.TransformContext{Namespace: "default"})
	if err != nil {
		return nil, err
	}
	generated, err := oam.GenerateApplications(cluster)
	if err != nil {
		return nil, err
	}
	found := map[string]corev1.Container{}
	for _, g := range generated {
		for _, o := range g.Objects {
			dep, ok := (*o).(*appsv1.Deployment)
			if !ok {
				continue
			}
			for _, c := range dep.Spec.Template.Spec.Containers {
				found[dep.Name+":"+c.Name] = c
			}
		}
	}
	return found, nil
}

func envTrait(typ string, props map[string]any) oam.Trait {
	return oam.Trait{Type: typ, Properties: props}
}

func webComponent(props map[string]any, trs ...oam.Trait) oam.Component {
	p := map[string]any{"image": "ghcr.io/org/web:v1", "port": 8080}
	for k, v := range props {
		p[k] = v
	}
	return oam.Component{Name: "web", Type: "webservice", Properties: p, Traits: trs}
}

func secretKeyEnv(name, secret, key string) map[string]any {
	return map[string]any{"name": name, "valueFrom": map[string]any{"secretKeyRef": map[string]any{"name": secret, "key": key}}}
}

func envNames(c corev1.Container) []string {
	var names []string
	for _, e := range c.Env {
		names = append(names, e.Name)
	}
	return names
}

func TestEnvTrait_WritesASecretKeyAndAConfigMapKey(t *testing.T) {
	got, err := generateEnv(t, webComponent(nil,
		envTrait("env", secretKeyEnv("DB_PASSWORD", "db", "password")),
		envTrait("env", map[string]any{"name": "LOG_LEVEL", "valueFrom": map[string]any{"configMapKeyRef": map[string]any{"name": "app", "key": "level"}}}),
		envTrait("env", map[string]any{"name": "MODE", "value": "fast"}),
	))
	if err != nil {
		t.Fatalf("transform: %v", err)
	}
	web := got["web:web"]
	want := []corev1.EnvVar{
		{Name: "DB_PASSWORD", ValueFrom: &corev1.EnvVarSource{SecretKeyRef: &corev1.SecretKeySelector{LocalObjectReference: corev1.LocalObjectReference{Name: "db"}, Key: "password"}}},
		{Name: "LOG_LEVEL", ValueFrom: &corev1.EnvVarSource{ConfigMapKeyRef: &corev1.ConfigMapKeySelector{LocalObjectReference: corev1.LocalObjectReference{Name: "app"}, Key: "level"}}},
		{Name: "MODE", Value: "fast"},
	}
	if !reflect.DeepEqual(web.Env, want) {
		t.Fatalf("env = %+v, want %+v", web.Env, want)
	}
}

func TestEnvTrait_KeepsTheComponentsOwnVariablesFirst(t *testing.T) {
	got, err := generateEnv(t, webComponent(
		map[string]any{"env": []any{map[string]any{"name": "OWN", "value": "1"}}},
		envTrait("env", map[string]any{"name": "ADDED", "value": "2"}),
	))
	if err != nil {
		t.Fatalf("transform: %v", err)
	}
	if want := []string{"OWN", "ADDED"}; !reflect.DeepEqual(envNames(got["web:web"]), want) {
		t.Fatalf("env names = %v, want %v", envNames(got["web:web"]), want)
	}
}

func TestEnvFromTrait_WritesAConfigMapAndASecret(t *testing.T) {
	got, err := generateEnv(t, webComponent(nil,
		envTrait("env-from", map[string]any{"prefix": "APP_", "configMapRef": map[string]any{"name": "app"}}),
		envTrait("env-from", map[string]any{"secretRef": map[string]any{"name": "creds", "optional": true}}),
	))
	if err != nil {
		t.Fatalf("transform: %v", err)
	}
	optional := true
	want := []corev1.EnvFromSource{
		{Prefix: "APP_", ConfigMapRef: &corev1.ConfigMapEnvSource{LocalObjectReference: corev1.LocalObjectReference{Name: "app"}}},
		{SecretRef: &corev1.SecretEnvSource{LocalObjectReference: corev1.LocalObjectReference{Name: "creds"}, Optional: &optional}},
	}
	if web := got["web:web"]; !reflect.DeepEqual(web.EnvFrom, want) {
		t.Fatalf("envFrom = %+v, want %+v", web.EnvFrom, want)
	}
}

func TestEnvFromTrait_NeedsExactlyOneRef(t *testing.T) {
	for name, props := range map[string]map[string]any{
		"none": {"prefix": "APP_"},
		"both": {"configMapRef": map[string]any{"name": "a"}, "secretRef": map[string]any{"name": "b"}},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := generateEnv(t, webComponent(nil, envTrait("env-from", props))); err == nil {
				t.Fatal("accepted, want a refusal")
			}
		})
	}
}

func TestEnvTrait_RefusesFileKeyRef(t *testing.T) {
	_, err := generateEnv(t, webComponent(nil, envTrait("env", map[string]any{
		"name":      "CFG",
		"valueFrom": map[string]any{"fileKeyRef": map[string]any{"volumeName": "v", "path": "env", "key": "K"}},
	})))
	if err == nil || !strings.Contains(err.Error(), "fileKeyRef is not supported in a trait") {
		t.Fatalf("error = %v, want the fileKeyRef refusal", err)
	}
}

// namedString is a string type of its own, as a Go caller of the engine may put in a
// profile rendering.
type namedString string

// generateEnvRendered transforms comp with a profile rendering bound to the trait type
// capability, and generates it, as generateEnv does. The rendering is merged into the trait
// after the document check, so it is the way a value reaches a trait that the check never saw.
func generateEnvRendered(t *testing.T, comp oam.Component, capability string, rendering map[string]any) (map[string]corev1.Container, error) {
	t.Helper()
	app := &oam.Application{
		APIVersion: oam.SupportedAPIVersion,
		Kind:       "Application",
		Metadata:   oam.Metadata{Name: "pkg", Namespace: "default"},
		Spec:       oam.ApplicationSpec{Components: []oam.Component{comp}},
	}
	ctx := oam.TransformContext{Namespace: "default", Capabilities: map[string]oam.CapabilityBinding{
		capability: {Rendering: rendering},
	}}
	cluster, err := disruptionTransformer().Transform(app, ctx)
	if err != nil {
		return nil, err
	}
	generated, err := oam.GenerateApplications(cluster)
	if err != nil {
		return nil, err
	}
	found := map[string]corev1.Container{}
	for _, g := range generated {
		for _, o := range g.Objects {
			if dep, ok := (*o).(*appsv1.Deployment); ok {
				for _, c := range dep.Spec.Template.Spec.Containers {
					found[dep.Name+":"+c.Name] = c
				}
			}
		}
	}
	return found, nil
}

// The merged properties of an entry trait are held to the trait's published schema, as the
// document is: a key beside a `valueFrom` selector that the schema does not declare is
// refused by name, never dropped while the variable is built without it (go-kure/launcher#102).
func TestEntryTraits_RefuseAStrayKeyFromARendering(t *testing.T) {
	for name, tc := range map[string]struct {
		typ       string
		authored  map[string]any
		rendering map[string]any
		want      string
	}{
		"env beside the selector": {
			typ: "env", authored: map[string]any{"name": "MODE"},
			rendering: map[string]any{"valueFrom": map[string]any{"secretKeyRef": map[string]any{"name": "s", "key": "k"}, "optional": true}},
			want:      "optional",
		},
		"env inside the selector": {
			typ: "env", authored: map[string]any{"name": "MODE"},
			rendering: map[string]any{"valueFrom": map[string]any{"secretKeyRef": map[string]any{"name": "s", "key": "k", "stray": true}}},
			want:      "stray",
		},
		"env-from inside the ref": {
			typ: "env-from", authored: map[string]any{},
			rendering: map[string]any{"secretRef": map[string]any{"name": "s", "stray": true}},
			want:      "stray",
		},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := generateEnvRendered(t, webComponent(nil, envTrait(tc.typ, tc.authored)), tc.typ, tc.rendering)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want a refusal naming %q", err, tc.want)
			}
		})
	}
}

// A string type of its own in a rendering is normalised to a string by the schema check, as
// it is in a document, and not refused for its Go type (go-kure/launcher#102).
func TestEnvTrait_NormalisesANamedStringTypeFromARendering(t *testing.T) {
	got, err := generateEnvRendered(t, webComponent(nil, envTrait("env", map[string]any{"name": "MODE"})), "env",
		map[string]any{"value": namedString("fast")})
	if err != nil {
		t.Fatalf("transform: %v", err)
	}
	if want := []corev1.EnvVar{{Name: "MODE", Value: "fast"}}; !reflect.DeepEqual(got["web:web"].Env, want) {
		t.Fatalf("env = %+v, want %+v", got["web:web"].Env, want)
	}
}

// A profile rendering is merged into the trait after the document check, so a value of
// the wrong type reaches the parser: it is refused, never built as an empty variable.
func TestEnvTrait_RefusesAWronglyTypedValueFromARendering(t *testing.T) {
	for key, want := range map[string]string{"value": "properties.value: expected string", "valueFrom": "properties.valueFrom: expected object"} {
		app := &oam.Application{
			APIVersion: oam.SupportedAPIVersion,
			Kind:       "Application",
			Metadata:   oam.Metadata{Name: "pkg", Namespace: "default"},
			Spec: oam.ApplicationSpec{Components: []oam.Component{
				webComponent(nil, envTrait("env", map[string]any{"name": "MODE"})),
			}},
		}
		ctx := oam.TransformContext{Namespace: "default", Capabilities: map[string]oam.CapabilityBinding{
			"env": {Rendering: map[string]any{key: 42}},
		}}
		_, err := disruptionTransformer().Transform(app, ctx)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("%s: error = %v, want %q", key, err, want)
		}
	}
}

func TestEnvTrait_RefusesAVariableTheComponentSets(t *testing.T) {
	_, err := generateEnv(t, webComponent(
		map[string]any{"env": []any{map[string]any{"name": "TOKEN", "value": "s3cret-component"}}},
		envTrait("env", map[string]any{"name": "TOKEN", "value": "s3cret-trait"}),
	))
	if err == nil {
		t.Fatal("accepted, want a refusal")
	}
	for _, want := range []string{"variable TOKEN", "the component", "this env trait", `container "web"`, "Deployment/web"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error = %v, want it to contain %q", err, want)
		}
	}
	for _, value := range []string{"s3cret-component", "s3cret-trait"} {
		if strings.Contains(err.Error(), value) {
			t.Errorf("error %v quotes the value %q", err, value)
		}
	}
}

func TestEnvTrait_RefusesTheSameVariableFromTwoTraits(t *testing.T) {
	// Two traits that differ only in value are refused whichever comes first.
	for name, order := range map[string][]string{"a then b": {"1", "2"}, "b then a": {"2", "1"}} {
		t.Run(name, func(t *testing.T) {
			_, err := generateEnv(t, webComponent(nil,
				envTrait("env", map[string]any{"name": "MODE", "value": order[0]}),
				envTrait("env", map[string]any{"name": "MODE", "value": order[1]}),
			))
			if err == nil {
				t.Fatal("accepted, want a refusal")
			}
			for _, want := range []string{"variable MODE", "an earlier env trait", "this env trait"} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error = %v, want it to contain %q", err, want)
				}
			}
			if strings.Contains(err.Error(), "the component") {
				t.Errorf("error = %v blames the component for a variable a trait wrote", err)
			}
		})
	}
}

func TestEnvTrait_NamesTheComponentWhenALaterTraitIsNotTheFirstWriter(t *testing.T) {
	// The component sets TOKEN, a trait writes ADDED, and a third trait asks for TOKEN: the first
	// writer is the component, not the trait that wrote a different variable.
	_, err := generateEnv(t, webComponent(
		map[string]any{"env": []any{map[string]any{"name": "TOKEN", "value": "x"}}},
		envTrait("env", map[string]any{"name": "ADDED", "value": "1"}),
		envTrait("env", map[string]any{"name": "TOKEN", "value": "2"}),
	))
	if err == nil || !strings.Contains(err.Error(), "set by the component") {
		t.Fatalf("error = %v, want the component named as the first writer", err)
	}
}

func TestEnvTrait_SameVariableOnDifferentContainersIsFine(t *testing.T) {
	got, err := generateEnv(t, chartComponent("shop", twoContainerDeployment,
		envTrait("env", map[string]any{"name": "MODE", "value": "a", "container": "app"}),
		envTrait("env", map[string]any{"name": "MODE", "value": "b", "container": "proxy"}),
	))
	if err != nil {
		t.Fatalf("transform: %v", err)
	}
	if got["shop:app"].Env[0].Value != "a" || got["shop:proxy"].Env[0].Value != "b" {
		t.Fatalf("env = %+v / %+v, want a on app and b on proxy", got["shop:app"].Env, got["shop:proxy"].Env)
	}
}

func TestEnvTrait_ChartContainers(t *testing.T) {
	t.Run("a list of containers", func(t *testing.T) {
		got, err := generateEnv(t, chartComponent("shop", twoContainerDeployment,
			envTrait("env", map[string]any{"name": "MODE", "value": "a", "container": []any{"app", "proxy"}}),
		))
		if err != nil {
			t.Fatalf("transform: %v", err)
		}
		for _, name := range []string{"shop:app", "shop:proxy"} {
			if env := got[name].Env; len(env) != 1 || env[0].Name != "MODE" {
				t.Errorf("%s env = %+v, want MODE", name, env)
			}
		}
	})
	t.Run("a container left out is refused with the real names", func(t *testing.T) {
		_, err := generateEnv(t, chartComponent("shop", twoContainerDeployment,
			envTrait("env", map[string]any{"name": "MODE", "value": "a"}),
		))
		if err == nil || !strings.Contains(err.Error(), "app") || !strings.Contains(err.Error(), "proxy") {
			t.Fatalf("error = %v, want a refusal that lists both containers", err)
		}
	})
	t.Run("a variable the chart sets is refused naming the component", func(t *testing.T) {
		_, err := generateEnv(t, chartComponent("shop", strings.Replace(twoContainerDeployment,
			"        image: ghcr.io/org/app:v1\n",
			"        image: ghcr.io/org/app:v1\n        env:\n        - name: MODE\n          value: chart\n", 1),
			envTrait("env", map[string]any{"name": "MODE", "value": "a", "container": "app"}),
		))
		if err == nil || !strings.Contains(err.Error(), "set by the component") || !strings.Contains(err.Error(), `container "app"`) {
			t.Fatalf("error = %v, want the chart's variable refused as the component's", err)
		}
	})
	t.Run("a workload that does not exist is refused", func(t *testing.T) {
		_, err := generateEnv(t, chartComponent("shop", twoContainerDeployment,
			envTrait("env-from", map[string]any{"configMapRef": map[string]any{"name": "a"}, "workload": "Deployment/other", "container": "app"}),
		))
		if err == nil || !strings.Contains(err.Error(), "Deployment/shop") {
			t.Fatalf("error = %v, want the real workload listed", err)
		}
	})
}

func TestEnvTrait_RefusesAComponentWithNoWorkload(t *testing.T) {
	_, err := generateEnv(t, chartComponent("cm", "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: cm\n",
		envTrait("env", map[string]any{"name": "MODE", "value": "a"}),
	))
	if err == nil || !strings.Contains(err.Error(), "generates no workload") {
		t.Fatalf("error = %v, want the no-workload refusal", err)
	}
}

func TestEnvTraits_RefuseAnUnknownProperty(t *testing.T) {
	for _, tc := range []struct {
		typ   string
		props map[string]any
	}{
		{"env", map[string]any{"name": "A", "valu": "typo"}},
		{"env-from", map[string]any{"configMapRef": map[string]any{"name": "a"}, "prefx": "typo"}},
	} {
		t.Run(tc.typ, func(t *testing.T) {
			if _, err := generateEnv(t, webComponent(nil, envTrait(tc.typ, tc.props))); err == nil {
				t.Fatal("accepted, want a refusal")
			}
		})
	}
}

// The traits declare no bound: the environment policy reads no value of an env entry, so
// there is no class to name and no row for registry/bounded_by_test.go. This pins the empty
// answer, so a class added later has to come with its row.
func TestEnvTraits_DeclareNoBound(t *testing.T) {
	for name, props := range map[string]map[string]oam.PropertySchema{
		"env":      (&traits.EnvHandler{}).PropertySchema(),
		"env-from": (&traits.EnvFromHandler{}).PropertySchema(),
	} {
		for key, schema := range props {
			if schema.BoundedBy != nil {
				t.Errorf("%s.%s declares a bound %v", name, key, schema.BoundedBy)
			}
		}
	}
}

func TestEnvTraits_PublishTheTargetFieldsAsNameOrList(t *testing.T) {
	for name, props := range map[string]map[string]oam.PropertySchema{
		"env":      (&traits.EnvHandler{}).PropertySchema(),
		"env-from": (&traits.EnvFromHandler{}).PropertySchema(),
	} {
		for _, field := range []string{"workload", "container"} {
			s, ok := props[field]
			if !ok {
				t.Errorf("%s has no %s property", name, field)
				continue
			}
			if want := []oam.PropertyType{oam.PropertyTypeString, oam.PropertyTypeArray}; !reflect.DeepEqual(s.Types, want) || s.Items == nil || s.Items.Type != oam.PropertyTypeString {
				t.Errorf("%s.%s = types %v items %v, want a name or a list of names", name, field, s.Types, s.Items)
			}
		}
	}
	if gate := (&traits.EnvHandler{}).PropertySchema()["valueFrom"].Properties["fileKeyRef"].Gate; gate != "" {
		t.Errorf("env publishes fileKeyRef behind the gate %q; the trait refuses it at every version", gate)
	}
}
