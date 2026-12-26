package kurel

import (
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/yaml"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin/traits"
)

// The `secret` trait (go-kure/launcher#2078). The worked example is the one of
// docs/kurel/design.md §7.3.

const secretTraitProfile = classProfileHead + `  classes:
    - {name: vault, type: external-secrets.io/v1/ClusterSecretStore, default: true, keyPattern: "apps/{namespace}/{name}/{secret}"}
    - {name: vault-team-a, type: external-secrets.io/v1/ClusterSecretStore}
`

const secretTraitKeys = "keys: [{key: password, env: PGPASSWORD}, {key: ca.crt, file: /etc/db/ca.crt, required: false}]"

// secretTraitApp is application shop in namespace prod with one webservice per
// property set, named api, worker, job in that order, each with one secret trait.
func secretTraitApp(props ...string) string {
	app := `apiVersion: launcher.gokure.dev/v1alpha1
kind: Application
metadata:
  name: shop
  namespace: prod
spec:
  components:
`
	for i, p := range props {
		app += "    - name: " + []string{"api", "worker", "job"}[i] + `
      type: webservice
      properties:
        image: ghcr.io/example/api:v1.0.0
        port: 8080
      traits:
        - type: secret
          properties: {` + p + "}\n"
	}
	return app
}

func kindDocs(docs []map[string]any, kind string) []map[string]any {
	var out []map[string]any
	for _, d := range docs {
		if d["kind"] == kind {
			out = append(out, d)
		}
	}
	return out
}

func podSpecOf(t *testing.T, docs []map[string]any, name string) map[string]any {
	t.Helper()
	for _, d := range kindDocs(docs, "Deployment") {
		if d["metadata"].(map[string]any)["name"] == name {
			return d["spec"].(map[string]any)["template"].(map[string]any)["spec"].(map[string]any)
		}
	}
	t.Fatalf("no Deployment %q", name)
	return nil
}

func wantYAML(t *testing.T, what string, got any, want string) {
	t.Helper()
	var w any
	if err := yaml.Unmarshal([]byte(want), &w); err != nil {
		t.Fatalf("%s: decoding the wanted YAML: %v", what, err)
	}
	if !reflect.DeepEqual(got, w) {
		out, _ := yaml.Marshal(got)
		t.Errorf("%s:\n%s\nwant:\n%s", what, out, want)
	}
}

// wantSecretDelivery checks what the trait of the worked example writes into
// the pod of component name.
func wantSecretDelivery(t *testing.T, docs []map[string]any, name string) {
	t.Helper()
	pod := podSpecOf(t, docs, name)
	container := pod["containers"].([]any)[0].(map[string]any)
	wantYAML(t, "env", container["env"], `
- name: PGPASSWORD
  valueFrom: {secretKeyRef: {name: shop-db, key: password}}
`)
	wantYAML(t, "volumeMounts", container["volumeMounts"], `
- {name: secret-db, mountPath: /etc/db/ca.crt, subPath: ca.crt}
`)
	wantYAML(t, "volumes", pod["volumes"], `
- name: secret-db
  secret: {secretName: shop-db, optional: true, items: [{key: ca.crt, path: ca.crt}]}
`)
}

func buildSecretTrait(t *testing.T, app, profile string) []map[string]any {
	t.Helper()
	docs, warnings, err := buildPVCDocsWithProfile(t, app, profile)
	if err != nil {
		t.Fatalf("build: %v\n%s", err, warnings)
	}
	if warnings != "" {
		t.Errorf("unexpected warning: %s", warnings)
	}
	return docs
}

func TestSecretTrait_WithStore(t *testing.T) {
	docs := buildSecretTrait(t, secretTraitApp("name: db, description: Login for the database, "+secretTraitKeys), secretTraitProfile)
	wantSecretDelivery(t, docs, "api")
	es := kindDocs(docs, "ExternalSecret")
	if len(es) != 1 {
		t.Fatalf("ExternalSecrets = %d, want 1", len(es))
	}
	wantYAML(t, "ExternalSecret spec", es[0]["spec"], `
refreshInterval: 1h0m0s
secretStoreRef: {name: vault, kind: ClusterSecretStore}
target: {name: shop-db}
data:
- {secretKey: ca.crt, remoteRef: {key: apps/prod/shop/db, property: ca.crt}}
- {secretKey: password, remoteRef: {key: apps/prod/shop/db, property: password}}
`)
	md := es[0]["metadata"].(map[string]any)
	if md["name"] != "shop-db" || md["namespace"] != "prod" {
		t.Errorf("metadata = %v", md)
	}
	// The application's labels, and no component's.
	labels, _ := md["labels"].(map[string]any)
	if want := map[string]any{"launcher.gokure.dev/application": "shop"}; !reflect.DeepEqual(labels, want) {
		t.Errorf("labels = %v, want %v", labels, want)
	}
	if secrets := kindDocs(docs, "Secret"); len(secrets) != 0 {
		t.Errorf("Secrets = %v, want none", secrets)
	}
}

func TestSecretTrait_NoStore(t *testing.T) {
	docs := buildSecretTrait(t, secretTraitApp("name: db, "+secretTraitKeys), classlessProfile)
	wantSecretDelivery(t, docs, "api")
	if got := append(kindDocs(docs, "ExternalSecret"), kindDocs(docs, "Secret")...); len(got) != 0 {
		t.Errorf("objects = %v, want none for the secret", got)
	}
}

func TestSecretTrait_SharedByTwoComponents(t *testing.T) {
	docs := buildSecretTrait(t, secretTraitApp("name: db, "+secretTraitKeys, "name: db, "+secretTraitKeys), secretTraitProfile)
	wantSecretDelivery(t, docs, "api")
	wantSecretDelivery(t, docs, "worker")
	if es := kindDocs(docs, "ExternalSecret"); len(es) != 1 {
		t.Errorf("ExternalSecrets = %d, want 1", len(es))
	}

	// How each component reads the secret is its own choice.
	docs = buildSecretTrait(t, secretTraitApp("name: db, "+secretTraitKeys, "name: db, keys: [{key: ca.crt, required: false}, {key: password}]"), secretTraitProfile)
	if _, ok := podSpecOf(t, docs, "worker")["volumes"]; ok {
		t.Error("worker reads no key and must get no volume")
	}
}

func TestSecretTrait_RequiredAndOptionalFiles(t *testing.T) {
	docs := buildSecretTrait(t, secretTraitApp("name: db, keys: [{key: tls.crt, file: /tls/crt}, {key: ca.crt, file: /tls/ca, required: false}, {key: token, env: TOKEN, required: false}]"), classlessProfile)
	pod := podSpecOf(t, docs, "api")
	wantYAML(t, "volumes", pod["volumes"], `
- name: secret-db
  secret: {secretName: shop-db, items: [{key: tls.crt, path: tls.crt}]}
- name: secret-db-optional
  secret: {secretName: shop-db, optional: true, items: [{key: ca.crt, path: ca.crt}]}
`)
	wantYAML(t, "env", pod["containers"].([]any)[0].(map[string]any)["env"], `
- name: TOKEN
  valueFrom: {secretKeyRef: {name: shop-db, key: token, optional: true}}
`)
}

func TestSecretTrait_StoreOverrides(t *testing.T) {
	for _, tc := range []struct{ name, props, profile, store, key, property, secret string }{
		{"keyPattern", "", secretTraitProfile, "vault", "apps/prod/shop/db", "password", "shop-db"},
		{"a store with no pattern", ", store: vault-team-a", secretTraitProfile, "vault-team-a", "shop/db", "password", "shop-db"},
		{"a null property is left out", ", properties: {password: null}", secretTraitProfile, "vault", "apps/prod/shop/db", "password", "shop-db"},
		{"remoteKey over the pattern", ", remoteKey: teams/web/pg, properties: {password: pg_pass}, secretName: legacy", secretTraitProfile, "vault", "teams/web/pg", "pg_pass", "legacy"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			docs := buildSecretTrait(t, secretTraitApp("name: db, keys: [{key: password, env: P}]"+tc.props), tc.profile)
			es := kindDocs(docs, "ExternalSecret")
			if len(es) != 1 {
				t.Fatalf("ExternalSecrets = %d", len(es))
			}
			spec := es[0]["spec"].(map[string]any)
			wantYAML(t, "secretStoreRef", spec["secretStoreRef"], "{name: "+tc.store+", kind: ClusterSecretStore}")
			wantYAML(t, "target", spec["target"], "{name: "+tc.secret+"}")
			wantYAML(t, "data", spec["data"], "[{secretKey: password, remoteRef: {key: "+tc.key+", property: "+tc.property+"}}]")
		})
	}
}

// A refusal for a secret store the profile does not have is a missing class
// (go-kure/launcher#2139): the engine's for a written store, and the trait's own
// for what only a store reads.
func TestSecretTrait_MissingStore(t *testing.T) {
	for _, prop := range []string{"store: vault", "remoteKey: a/b", "properties: {password: p}"} {
		t.Run(prop, func(t *testing.T) {
			_, _, err := buildPVCDocsWithProfile(t, secretTraitApp("name: db, keys: [{key: password, env: P}], "+prop), classlessProfile)
			var missing *oam.MissingClassError
			if !errors.Is(err, oam.ErrMissingClass) || !errors.As(err, &missing) {
				t.Fatalf("error = %v, want an oam.ErrMissingClass", err)
			}
			if want := []string{"external-secrets.io/v1/ClusterSecretStore"}; !slices.Equal(missing.Kinds, want) {
				t.Errorf("kinds = %v, want %v", missing.Kinds, want)
			}
		})
	}
}

func TestSecretTrait_PastedPropertiesKeyNotWritten(t *testing.T) {
	app := secretTraitApp(`name: db, keys: [{key: password, env: P}], properties: {"wJalrXUtnFEMI/K7MDENG": remote}`)
	_, _, err := buildPVCDocsWithProfile(t, app, secretTraitProfile)
	if err == nil || !strings.Contains(err.Error(), "properties: invalid key [a key that could not be read]") {
		t.Fatalf("err = %v, want the key named as unreadable", err)
	}
	if strings.Contains(err.Error(), "K7MDENG") {
		t.Errorf("the refusal carries the key: %v", err)
	}
}

func TestSecretTrait_Refusals(t *testing.T) {
	one := func(p string) string { return secretTraitApp(p) }
	two := func(a, b string) string { return secretTraitApp(a, b) }
	const base = "name: db, keys: [{key: password, env: P}]"
	for _, tc := range []struct {
		name, app, profile string
		want               []string
	}{
		{"a differing key", two(base, "name: db, keys: [{key: other, env: P}]"), secretTraitProfile, []string{`"api"`, `"worker"`, "list of keys"}},
		{"a differing required", two(base, "name: db, keys: [{key: password, required: false}]"), secretTraitProfile, []string{`"api"`, `"worker"`, "required"}},
		{"a differing description", two(base, base+", description: x"), secretTraitProfile, []string{"description"}},
		{"a differing store", two(base, base+", store: vault-team-a"), secretTraitProfile, []string{"store"}},
		{"two names, one Secret", two(base, "name: other, secretName: shop-db, keys: [{key: password}]"), classlessProfile, []string{`"db"`, `"other"`, `"shop-db"`}},
		{"stringData", one("name: db, stringData: {a: b}"), secretTraitProfile, []string{"stringData", "component of type secret"}},
		{"data", one("name: db, data: {a: Yg==}"), secretTraitProfile, []string{"data", "component of type secret"}},
		{"store without a store", one(base + ", store: vault"), classlessProfile, []string{"vault"}},
		{"remoteKey without a store", one(base + ", remoteKey: a/b"), classlessProfile, []string{"remoteKey", "no secret store"}},
		{"properties without a store", one(base + ", properties: {password: p}"), classlessProfile, []string{"properties", "no secret store"}},
		{"no keys", one("name: db, keys: []"), secretTraitProfile, []string{"keys is empty"}},
		{"a key twice", one("name: db, keys: [{key: a}, {key: a}]"), secretTraitProfile, []string{"twice"}},
		{"env and file", one("name: db, keys: [{key: a, env: A, file: /a}]"), secretTraitProfile, []string{"mutually exclusive"}},
		{"a relative file", one("name: db, keys: [{key: a, file: etc/a}]"), secretTraitProfile, []string{"absolute path"}},
		{"one file twice", one("name: db, keys: [{key: a, file: /a}, {key: b, file: /a}]"), secretTraitProfile, []string{"two keys"}},
		{"one env twice", one("name: db, keys: [{key: a, env: A}, {key: b, env: A}]"), secretTraitProfile, []string{"two keys"}},
		{"a property of no key", one(base + ", properties: {nope: p}"), secretTraitProfile, []string{"nope"}},
		{"a long name", one("name: " + strings.Repeat("a", 48) + ", keys: [{key: a}]"), secretTraitProfile, []string{"47"}},
		{"an idle target", one("name: db, keys: [{key: a}], container: app"), secretTraitProfile, []string{"container", "env or file"}},
		{"a variable the component sets", secretTraitApp("name: db, keys: [{key: a, env: A}]}\n        - type: env\n          properties: {name: A, value: x"), secretTraitProfile, []string{"variable A", "an earlier secret trait"}},
		{"a variable two secret traits set", secretTraitApp(base + "}\n        - type: secret\n          properties: {name: other, keys: [{key: a, env: P}]"), secretTraitProfile, []string{"variable P", "an earlier secret trait"}},
		{"a file below another", one("name: db, keys: [{key: a, file: /tls}, {key: b, file: /tls/ca}]"), secretTraitProfile, []string{`"/tls/ca"`, "below"}},
		{"a file above another", one("name: db, keys: [{key: a, file: /tls/ca}, {key: b, file: /tls}]"), secretTraitProfile, []string{`"/tls/ca"`, "below"}},
		{"a file below another secret's", secretTraitApp("name: db, keys: [{key: a, file: /tls}]}\n        - type: secret\n          properties: {name: other, keys: [{key: a, file: /tls/ca}]"), secretTraitProfile, []string{`"/tls/ca"`, "below"}},
		{"a file above another secret's", secretTraitApp("name: db, keys: [{key: a, file: /tls/ca}]}\n        - type: secret\n          properties: {name: other, keys: [{key: a, file: /tls}]"), secretTraitProfile, []string{`"/tls/ca"`, "below"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, _, err := buildPVCDocsWithProfile(t, tc.app, tc.profile)
			if err == nil {
				t.Fatal("build accepted it")
			}
			for _, want := range tc.want {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("err = %v, want it to contain %q", err, want)
				}
			}
		})
	}
}

// Nothing is mounted below a file a secret trait mounts, in the containers it
// writes to, whatever mounts there and whichever trait runs first. What another
// mount makes a file is not judged.
func TestSecretTrait_NothingBelowAFile(t *testing.T) {
	const cm = "type: configMap, configMapName: settings"
	secretTrait := func(name, keys, more string) string {
		return "        - type: secret\n          properties: {name: " + name + ", keys: [" + keys + "]" + more + "}\n"
	}
	volumeTrait := func(name, mount string) string {
		return "        - type: volume\n          properties: {name: " + name + ", " + cm + ", " + mount + "}\n"
	}
	// refusal is the two paths of the message, "" where the build is accepted.
	refusal := func(lower, upper string) string {
		return `mountPath "` + lower + `" is below "` + upper + `", a file this trait mounts`
	}
	tls := secretTrait("db", "{key: a, file: /tls}", "")
	// The path of the file itself, spelled so that the check of a path already
	// in use, which compares the text, does not see it.
	sameFile := func(mount string) string {
		return `mountPath "` + mount + `" names "/tls", a file this trait mounts`
	}
	for _, tc := range []struct {
		name          string
		first, second string
		want          string
	}{
		{"the file path written relative", tls, volumeTrait("cfg", "mountPath: tls"), sameFile("tls")},
		{"the file path with a trailing slash", tls, volumeTrait("cfg", "mountPath: /tls/"), sameFile("/tls/")},
		{"the file path with a doubled slash", tls, volumeTrait("cfg", "mountPath: //tls"), sameFile("//tls")},
		{"below the file", tls, volumeTrait("cfg", "mountPath: /tls/ca, subPath: ca"), refusal("/tls/ca", "/tls")},
		{"a directory below the file", tls, volumeTrait("cfg", "mountPath: /tls/ca"), refusal("/tls/ca", "/tls")},
		{"a relative mount path", tls, volumeTrait("cfg", "mountPath: tls/ca"), refusal("tls/ca", "/tls")},
		{"an unclean mount path", tls, volumeTrait("cfg", "mountPath: /tls/./ca"), refusal("/tls/./ca", "/tls")},
		{
			"in an init container",
			secretTrait("db", "{key: a, file: /tls}", ", container: setup"),
			volumeTrait("cfg", "mountPath: /tls/ca, container: setup"),
			refusal("/tls/ca", "/tls"),
		},
		{"the file of another secret", tls, secretTrait("other", "{key: a, file: /tls/client}", ""), refusal("/tls/client", "/tls")},
		{"a path that only shares a prefix", tls, volumeTrait("cfg", "mountPath: /tls2"), ""},
		{"in a container the trait does not write to", tls, volumeTrait("cfg", "mountPath: /tls/ca, container: setup"), ""},
		{
			"below a file another mount puts there",
			secretTrait("db", "{key: a, file: /tls/client}", ""),
			volumeTrait("cfg", "mountPath: /tls, subPath: ca"),
			"",
		},
	} {
		for _, order := range []struct{ name, traits string }{
			{"as written", tc.first + tc.second},
			{"reversed", tc.second + tc.first},
		} {
			t.Run(tc.name+", "+order.name, func(t *testing.T) {
				_, _, err := buildPVCDocsWithProfile(t, nothingBelowApp+order.traits, classlessProfile)
				switch {
				case tc.want == "" && err != nil:
					t.Fatalf("build: %v", err)
				case tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)):
					t.Errorf("err = %v, want it to contain %q", err, tc.want)
				}
			})
		}
	}

	t.Run("two keys of one trait", func(t *testing.T) {
		app := nothingBelowApp + secretTrait("db", "{key: a, file: /tls}, {key: b, file: /tls/client}", "")
		want := refusal("/tls/client", "/tls")
		if _, _, err := buildPVCDocsWithProfile(t, app, classlessProfile); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("err = %v, want it to contain %q", err, want)
		}
	})

	t.Run("two mounts of the author's beside the trait", func(t *testing.T) {
		app := nothingBelowApp + secretTrait("db", "{key: a, file: /etc/db/a}", "") +
			volumeTrait("cfg", "mountPath: /tls, subPath: ca") + volumeTrait("more", "mountPath: /tls/more")
		if _, _, err := buildPVCDocsWithProfile(t, app, classlessProfile); err != nil {
			t.Fatalf("build: %v", err)
		}
	})

	// A second workload of the source has mounts that look like the trait's own:
	// it was not written to, so it is left as it is.
	t.Run("a workload the trait was not applied to", func(t *testing.T) {
		const deployment = `apiVersion: apps/v1
kind: Deployment
metadata:
  name: %s
spec:
  selector: {matchLabels: {app: %[1]s}}
  template:
    metadata: {labels: {app: %[1]s}}
    spec:
      containers:
        - name: app
          image: ghcr.io/example/app:v1.0.0
`
		const lookAlike = `          volumeMounts:
            - {name: secret-db, mountPath: /tls, subPath: a}
            - {name: other, mountPath: /tls/client}
      volumes:
        - {name: secret-db, configMap: {name: settings}}
        - {name: other, configMap: {name: settings}}
`
		app := `apiVersion: launcher.gokure.dev/v1alpha1
kind: Application
metadata:
  name: shop
  namespace: prod
spec:
  components:
` + manifestsInline("raw", fmt.Sprintf(deployment, "one")+"---\n"+fmt.Sprintf(deployment, "two")+lookAlike) +
			"      traits:\n" + secretTrait("db", "{key: a, file: /tls}", ", workload: Deployment/one, container: app")
		if _, _, err := buildPVCDocsWithProfile(t, app, classlessProfile); err != nil {
			t.Fatalf("build: %v", err)
		}
	})
}

const nothingBelowApp = `apiVersion: launcher.gokure.dev/v1alpha1
kind: Application
metadata:
  name: shop
  namespace: prod
spec:
  components:
    - name: api
      type: webservice
      properties:
        image: ghcr.io/example/api:v1.0.0
        port: 8080
        initContainers:
          - name: setup
            image: ghcr.io/example/setup:v1.0.0
      traits:
`

// A build reports the operator only where a trait writes an ExternalSecret
// (oam.TraitPlatformNeeds).
func TestSecretTrait_PlatformNeedFollowsTheOutput(t *testing.T) {
	stores := []oam.ClusterClass{{Name: "vault", Type: storeKind, Default: true}}
	declared := oam.Trait{Type: "secret", Properties: map[string]any{
		"name": "db", "keys": []any{map[string]any{"key": "password"}},
	}}
	web := oam.Component{Name: "api", Type: "webservice", Traits: []oam.Trait{declared},
		Properties: map[string]any{"image": "ghcr.io/example/api:v1.0.0", "port": 8080}}
	helm := helmSecretComponent(secretSentinel, nil)
	for _, tc := range []struct {
		name       string
		components []oam.Component
		classes    []oam.ClusterClass
		want       []string
	}{
		{"a secret with a store", []oam.Component{web}, stores, []string{"external-secrets.io"}},
		{"a secret without a store", []oam.Component{web}, nil, nil},
		{"helm secretValues without a store", []oam.Component{helm}, nil, nil},
		{"helm secretValues with a store it does not use", []oam.Component{helm}, stores, nil},
		{"helm secretValues beside a secret with a store", []oam.Component{helm, web}, stores, []string{"external-secrets.io"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := &oam.Application{
				APIVersion: oam.SupportedAPIVersion, Kind: "Application",
				Metadata: oam.Metadata{Name: "shop", Namespace: "prod"},
				Spec:     oam.ApplicationSpec{Components: tc.components},
			}
			_, result, err := NewBuiltinTransformer().TransformWithPolicy(app, oam.TransformContext{Domain: kurelDomain, Classes: tc.classes})
			if err != nil {
				t.Fatalf("transform: %v", err)
			}
			if !slices.Equal(result.PlatformNeeds, tc.want) {
				t.Errorf("PlatformNeeds = %#v, want %#v", result.PlatformNeeds, tc.want)
			}
		})
	}
}

// The engine's check of authored properties, and so the published schema, refuse
// a key with both env and file.
func TestSecretTrait_EnvAndFileAreExclusiveInTheSchema(t *testing.T) {
	transformer := NewBuiltinTransformer()
	app, err := oam.ParseWithExtraTypes([]byte(secretTraitApp("name: db, keys: [{key: a, env: A, file: /a}]")), nil, transformer.LowerableTypes())
	if err != nil {
		t.Fatalf("parsing: %v", err)
	}
	if _, err := transformer.ValidateAuthoredProperties(app); err == nil {
		t.Error("the authored check accepted a key with env and file")
	}
}

// claimingRule claims a Secret's name for its component and has the secret trait
// read that Secret, which a store then writes a second time.
type claimingRule struct{}

func (claimingRule) ComponentType() string { return "claiming" }

func (claimingRule) LowerComponent(comp *oam.Component, lctx oam.LoweringContext) (oam.LoweringResult, error) {
	name, err := lctx.ResolveName(comp.Name, "creds", oam.NameSpec{Role: oam.NameRoleExternalSecret, Kind: schema.GroupKind{Kind: "Secret"}})
	if err != nil {
		return oam.LoweringResult{}, err
	}
	return oam.LoweringResult{Components: []oam.Component{{
		Name: comp.Name, Type: "configmap",
		Properties: map[string]any{"data": map[string]any{"k": "v"}},
		Traits: []oam.Trait{{Type: "secret", Properties: map[string]any{
			"name": "db", "secretName": name, "keys": []any{map[string]any{"key": "password"}},
		}}},
	}}}, nil
}

// The operator writes the Secret, so a rule's claim of its name is a second
// writer and not the trait's own object.
func TestSecretTrait_RuleClaimOfTheSecretIsACollision(t *testing.T) {
	transformer := NewBuiltinTransformer()
	transformer.RegisterComponentLowering(claimingRule{})
	app := &oam.Application{
		APIVersion: oam.SupportedAPIVersion, Kind: "Application",
		Metadata: oam.Metadata{Name: "shop", Namespace: "prod"},
		Spec:     oam.ApplicationSpec{Components: []oam.Component{{Name: "api", Type: "claiming"}}},
	}
	_, _, err := transformer.TransformWithPolicy(app, oam.TransformContext{
		Domain: kurelDomain, Classes: []oam.ClusterClass{{Name: "vault", Type: storeKind, Default: true}},
	})
	if err == nil || !strings.Contains(err.Error(), "api-creds") {
		t.Errorf("err = %v, want the second writer of Secret api-creds refused", err)
	}
}

// The ExternalSecret is a platform need of the trait only where there is a
// store, so CanFill does not ask for it.
func TestSecretTrait_NeedIsConditional(t *testing.T) {
	needs := (&traits.SecretHandler{}).ContractMetadata().PlatformNeeds
	if len(needs) != 1 || needs[0].When == "" {
		t.Fatalf("PlatformNeeds = %+v, want one with When", needs)
	}
	var _ oam.ContractDescriber = (*traits.SecretHandler)(nil)
}
