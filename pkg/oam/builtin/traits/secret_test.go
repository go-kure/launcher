package traits_test

import (
	"maps"
	"strings"
	"testing"

	"github.com/go-kure/kure/pkg/stack"
	corev1 "k8s.io/api/core/v1"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin/traits"
)

// The secret trait given literal values (go-kure/launcher#786): the Secret of a
// helm component's secretValues, emitted under data, owned by the component,
// refusable by policy, and never quoted in an error. The trait a document writes
// is tested in pkg/kurel/secret_trait_test.go.

// secretSentinel is the value no error may carry.
const secretSentinel = "s3cr3t-sentinel-value"

// noExplicitSecrets is NoopPolicy forbidding explicit secrets.
type noExplicitSecrets struct{ *oam.NoopPolicy }

func (noExplicitSecrets) AllowExplicitSecrets() bool { return false }

// literalSecret is the secret trait as a lowering rule builds it with the values
// of the Secret to write.
func literalSecret(name string, data map[string]any) oam.Trait {
	trait := oam.Trait{Type: "secret", Properties: map[string]any{"name": name, "keys": []any{}}}
	trait.SetLiteralSecretData(data)
	return trait
}

// applySecret applies a secret trait named "creds" with the literal values data
// to component "api" and returns the sub-application it appended.
func applySecret(t *testing.T, data map[string]any) (*stack.Application, error) {
	t.Helper()
	trait := literalSecret("creds", data)
	bundle := newBundle()
	err := (&traits.SecretHandler{}).Apply(&trait, newApp("api", "shop"), bundle)
	if err != nil {
		if len(bundle.Applications) != 0 {
			t.Errorf("refused trait still added %d bundle app(s)", len(bundle.Applications))
		}
		return nil, err
	}
	if len(bundle.Applications) != 1 {
		t.Fatalf("expected 1 bundle app, got %d", len(bundle.Applications))
	}
	return bundle.Applications[0], nil
}

// A trait given literal values delivers no key, so a keys list that holds one is
// refused whatever Go type a rule gave it, and so is a value that is no list.
func TestSecretHandler_LiteralKeys(t *testing.T) {
	apply := func(props map[string]any) error {
		trait := oam.Trait{Type: "secret", Properties: props}
		trait.SetLiteralSecretData(map[string]any{"token": "v"})
		return (&traits.SecretHandler{}).Apply(&trait, newApp("api", "shop"), newBundle())
	}
	with := func(keys any) map[string]any { return map[string]any{"name": "creds", "keys": keys} }
	for name, props := range map[string]map[string]any{
		"absent":             {"name": "creds"},
		"null":               with(nil),
		"a null typed list":  with([]string(nil)),
		"an empty list":      with([]any{}),
		"an empty typed one": with([]map[string]any{}),
		"an empty array":     with([0]string{}),
	} {
		if err := apply(props); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	for name, keys := range map[string]any{
		"a list":       []any{map[string]any{"key": "a"}},
		"a typed list": []map[string]any{{"key": "a"}},
		"no list":      "a",
		"a map":        map[string]any{},
	} {
		if err := apply(with(keys)); err == nil || !strings.Contains(err.Error(), `takes no property "keys"`) {
			t.Errorf("%s: error = %v, want the refusal of keys", name, err)
		}
	}
}

func TestSecretHandler_CanHandle(t *testing.T) {
	h := &traits.SecretHandler{}
	if !h.CanHandle("secret") || h.CanHandle("configmap") || h.CanHandle("external-secret") {
		t.Error("CanHandle must be true for secret only")
	}
}

// TestSecretHandler_PropertySchema_HoldsNoValue: the trait declares no property
// a value could be written in, and points such a document at the component.
func TestSecretHandler_PropertySchema_HoldsNoValue(t *testing.T) {
	h := &traits.SecretHandler{}
	schema := h.PropertySchema()
	for _, key := range []string{"stringData", "data", "type", "immutable"} {
		if _, ok := schema[key]; ok {
			t.Errorf("the schema declares %q", key)
		}
		if hint := h.UnsupportedFieldHint(key); !strings.Contains(hint, "component of type secret") {
			t.Errorf("hint for %q = %q, want it to name the secret component", key, hint)
		}
	}
	for _, key := range []string{"name", "keys"} {
		if !schema[key].Required {
			t.Errorf("%q is not required", key)
		}
	}
}

// TestSecretHandler_Generate: the literal values land under data, with the
// component's label, the trait's name and the application's namespace.
func TestSecretHandler_Generate(t *testing.T) {
	app, err := applySecret(t, map[string]any{"password": secretSentinel})
	if err != nil {
		t.Fatalf("Apply: %v", err)
	}
	objects, err := app.Config.Generate(app)
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if len(objects) != 1 {
		t.Fatalf("Generate returned %d objects, want 1", len(objects))
	}
	secret, ok := (*objects[0]).(*corev1.Secret)
	if !ok {
		t.Fatalf("object = %T, want *corev1.Secret", *objects[0])
	}
	if secret.Name != "api-creds" || secret.Namespace != "shop" {
		t.Errorf("Secret %s/%s, want shop/api-creds", secret.Namespace, secret.Name)
	}
	if secret.Kind != "Secret" || secret.APIVersion != "v1" {
		t.Errorf("TypeMeta = %s %s, want v1 Secret", secret.APIVersion, secret.Kind)
	}
	if want := map[string]string{"gokure.dev/component": oam.ComponentLabelValue("api")}; !maps.Equal(secret.Labels, want) {
		t.Errorf("labels = %v, want %v", secret.Labels, want)
	}
	if len(secret.Data) != 1 || string(secret.Data["password"]) != secretSentinel || secret.StringData != nil {
		t.Errorf("data does not hold the one value, or stringData is set")
	}
	if secret.Type != "" || secret.Immutable != nil {
		t.Errorf("type %q immutable %v, want both unset", secret.Type, secret.Immutable)
	}
}

// TestSecretHandler_Apply_Refusals: every refusal names the key of what is
// wrong and never a value.
func TestSecretHandler_Apply_Refusals(t *testing.T) {
	limit := corev1.MaxSecretSize
	cases := []struct {
		name    string
		data    map[string]any
		wantErr string
	}{
		{"value not a string", map[string]any{"pin": 12345}, `secret trait "creds": stringData.pin: must be a string, got int; quote the value`},
		{"nested value", map[string]any{"auth": map[string]any{"password": secretSentinel}},
			`secret trait "creds": stringData.auth: must be a string, got map[string]interface {}`},
		{"invalid key", map[string]any{"bad key": secretSentinel},
			`secret trait "creds": stringData: invalid key [a key that could not be read]`},
		{"a byte over the limit", map[string]any{"a": strings.Repeat("a", limit/2), "b": strings.Repeat("b", limit/2+1)},
			`secret trait "creds": stringData and data hold 1048577 bytes, over the 1048576-byte limit`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := applySecret(t, tc.data)
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("Apply error = %v, want one containing %q", err, tc.wantErr)
			}
			if strings.Contains(err.Error(), secretSentinel) {
				t.Errorf("the refusal carries the value: %v", err)
			}
		})
	}
}

// TestSecretHandler_Apply_PastedKeyNotWritten: a declared key that does not
// read as a name is not written, as for the keys of a Secret component.
func TestSecretHandler_Apply_PastedKeyNotWritten(t *testing.T) {
	const pasted = "wJalrXUtnFEMI/K7MDENG"
	trait := oam.Trait{Type: "secret", Properties: map[string]any{
		"name": "creds", "keys": []any{map[string]any{"key": pasted, "env": "TOKEN"}},
	}}
	err := (&traits.SecretHandler{}).Apply(&trait, newApp("api", "shop"), newBundle())
	if err == nil || !strings.Contains(err.Error(), "keys: invalid key [a key that could not be read]") {
		t.Fatalf("Apply error = %v, want the key named as unreadable", err)
	}
	if strings.Contains(err.Error(), "K7MDENG") {
		t.Errorf("the refusal carries the key: %v", err)
	}
}

// TestSecretHandler_Apply_AtTheSizeLimit: exactly 1 MiB of decoded values is
// accepted.
func TestSecretHandler_Apply_AtTheSizeLimit(t *testing.T) {
	if _, err := applySecret(t, map[string]any{"k": strings.Repeat("a", corev1.MaxSecretSize)}); err != nil {
		t.Fatalf("Apply: %v", err)
	}
}

func TestSecretHandler_Apply_MissingName(t *testing.T) {
	trait := literalSecret("", nil)
	err := (&traits.SecretHandler{}).Apply(&trait, newApp("api", "shop"), newBundle())
	if err == nil || !strings.Contains(err.Error(), "required property 'name'") {
		t.Fatalf("err = %v, want the missing-name refusal", err)
	}
}

// TestSecretHandler_Apply_Name: the name is the Secret's metadata.name, so it
// must be a DNS-1123 subdomain; a legal one of the longest length is accepted.
func TestSecretHandler_Apply_Name(t *testing.T) {
	apply := func(name string) error {
		bundle := newBundle()
		trait := literalSecret(name, map[string]any{"password": secretSentinel})
		return (&traits.SecretHandler{}).Apply(&trait, newApp("api", "shop"), bundle)
	}
	for _, name := range []string{"BAD_NAME", "-creds", "creds.", "a/b", strings.Repeat("a", 254)} {
		err := apply(name)
		if err == nil || !strings.Contains(err.Error(), "is not a valid DNS-1123 subdomain") {
			t.Errorf("name %q: err = %v, want the name refused", name, err)
			continue
		}
		if strings.Contains(err.Error(), secretSentinel) {
			t.Errorf("name %q: the refusal carries the value: %v", name, err)
		}
	}
	for _, name := range []string{"creds", "app.creds-1", strings.Repeat("a", 253)} {
		if err := apply(name); err != nil {
			t.Errorf("name %q: %v", name, err)
		}
	}
}

// TestSecretConfig_ApplyPolicy: a policy that forbids explicit secrets refuses
// the trait, naming the Secret and no value; one that does not implement the
// optional interface, and no policy at all, allow it.
func TestSecretConfig_ApplyPolicy(t *testing.T) {
	app, err := applySecret(t, map[string]any{"password": secretSentinel})
	if err != nil {
		t.Fatalf("Apply: %v", err)
	}
	enforceable, ok := app.Config.(oam.Enforceable)
	if !ok {
		t.Fatalf("%T does not implement oam.Enforceable", app.Config)
	}
	err = enforceable.ApplyPolicy(noExplicitSecrets{&oam.NoopPolicy{}})
	if err == nil || !strings.Contains(err.Error(), `secret "api-creds": the environment policy forbids explicit secrets`) {
		t.Fatalf("err = %v, want the explicit-secret refusal", err)
	}
	if strings.Contains(err.Error(), secretSentinel) {
		t.Errorf("the refusal carries the value: %v", err)
	}
	if err := enforceable.ApplyPolicy(&oam.NoopPolicy{}); err != nil {
		t.Errorf("a policy without the optional interface refused the trait: %v", err)
	}
	if err := enforceable.ApplyPolicy(nil); err != nil {
		t.Errorf("no policy refused the trait: %v", err)
	}
}

// TestSecretConfig_FluxNamespaceInput: the sub-application names its Secret, so
// it follows a Flux object of its component that reads it.
func TestSecretConfig_FluxNamespaceInput(t *testing.T) {
	app, err := applySecret(t, nil)
	if err != nil {
		t.Fatalf("Apply: %v", err)
	}
	input, ok := app.Config.(interface{ FluxNamespaceInput() (string, string) })
	if !ok {
		t.Fatalf("%T has no FluxNamespaceInput", app.Config)
	}
	if kind, name := input.FluxNamespaceInput(); kind != "Secret" || name != "api-creds" {
		t.Errorf("FluxNamespaceInput = %s/%s, want Secret/api-creds", kind, name)
	}
}

// TestSecretConfig_Generate_Name: the Secret is named by the config's Name, the
// name FluxNamespaceInput gives, whatever its sub-application is called; a
// config built directly without one is named after its application.
func TestSecretConfig_Generate_Name(t *testing.T) {
	generate := func(cfg *traits.SecretConfig, appName string) string {
		t.Helper()
		app := stack.NewApplication(appName, "shop", cfg)
		objects, err := cfg.Generate(app)
		if err != nil {
			t.Fatalf("Generate: %v", err)
		}
		if len(objects) != 1 {
			t.Fatalf("Generate returned %d objects, want 1", len(objects))
		}
		return (*objects[0]).GetName()
	}
	cfg := &traits.SecretConfig{Name: "creds"}
	if got := generate(cfg, "renamed-creds"); got != "creds" {
		t.Errorf("Secret named %q under sub-application renamed-creds, want creds", got)
	}
	if _, name := cfg.FluxNamespaceInput(); name != "creds" {
		t.Errorf("FluxNamespaceInput names %q, want the generated Secret's name creds", name)
	}
	if got := generate(&traits.SecretConfig{}, "fallback"); got != "fallback" {
		t.Errorf("Secret of a config without a Name named %q, want its application's name", got)
	}
}

// TestSecretTrait_SubApplicationTakesDeliveryIntent: the Secret's
// sub-application takes the delivery intent of its component's prune-protection
// and force-replace traits, whichever side of the secret trait they are
// authored on (go-kure/launcher#782), and none without them.
func TestSecretTrait_SubApplicationTakesDeliveryIntent(t *testing.T) {
	secret := literalSecret("creds", map[string]any{"password": secretSentinel})
	cases := []struct {
		name   string
		traits []oam.Trait
		want   stack.DeliveryIntent
	}{
		{name: "no delivery trait", traits: []oam.Trait{secret}},
		{name: "prune-protection before, force-replace after",
			traits: []oam.Trait{{Type: "prune-protection"}, secret, {Type: "force-replace"}},
			want:   stack.DeliveryIntent{PruneProtection: true, ForceReplace: true}},
		{name: "force-replace only", traits: []oam.Trait{secret, {Type: "force-replace"}},
			want: stack.DeliveryIntent{ForceReplace: true}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tr := oam.NewTransformer(nil, nil)
			registerWebservice(tr)
			tr.RegisterBuiltinTrait("secret", &traits.SecretHandler{})
			tr.RegisterBuiltinTrait("prune-protection", &traits.PruneProtectionHandler{})
			tr.RegisterBuiltinTrait("force-replace", &traits.ForceReplaceHandler{})
			cluster, err := tr.Transform(&oam.Application{
				APIVersion: oam.SupportedAPIVersion,
				Kind:       "Application",
				Metadata:   oam.Metadata{Name: "myapp", Namespace: "default"},
				Spec: oam.ApplicationSpec{Components: []oam.Component{{
					Name:       "web",
					Type:       "webservice",
					Properties: map[string]any{"image": "nginx:1.25", "port": 8080},
					Traits:     tc.traits,
				}}},
			}, oam.TransformContext{Namespace: "default"})
			if err != nil {
				t.Fatalf("Transform: %v", err)
			}
			var subApps []*stack.Application
			for _, b := range bundlesWithApplications(cluster.Node) {
				for _, app := range b.Applications {
					if app.Name == "web-creds" {
						subApps = append(subApps, app)
					}
				}
			}
			if len(subApps) != 1 {
				t.Fatalf("the cluster holds %d applications named web-creds, want the one secret sub-application", len(subApps))
			}
			objects := generatedObjects(t, subApps[0])
			if len(objects) != 1 {
				t.Fatalf("sub-application web-creds generates %d objects, want the one Secret", len(objects))
			}
			if _, ok := objects[0].(*corev1.Secret); !ok {
				t.Fatalf("sub-application web-creds generates a %T, want a Secret", objects[0])
			}
			assertNoFluxObjectKeys(t, objects...)
			if got := subApps[0].Delivery; got != tc.want {
				t.Errorf("sub-application %q Delivery = %+v, want %+v", subApps[0].Name, got, tc.want)
			}
		})
	}
}

// TestExplicitSecretsAllowed pins the optional interface's default: only a
// policy that implements it and answers false forbids.
func TestExplicitSecretsAllowed(t *testing.T) {
	if !oam.ExplicitSecretsAllowed(nil) || !oam.ExplicitSecretsAllowed(&oam.NoopPolicy{}) {
		t.Error("no policy, or one without the optional interface, must allow explicit secrets")
	}
	if oam.ExplicitSecretsAllowed(noExplicitSecrets{&oam.NoopPolicy{}}) {
		t.Error("a policy answering false must forbid explicit secrets")
	}
}
