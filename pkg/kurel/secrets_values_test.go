package kurel

import (
	"context"
	"os"
	"reflect"
	"strings"
	"testing"

	"sigs.k8s.io/yaml"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin/traits"
)

// The secrets of a package (go-kure/launcher#2078): the values key `secrets`, the
// read `secrets.<name>.name`, and an optional secret. The worked example is the
// one of docs/kurel/design.md §7.3.

const secretPkgHead = `apiVersion: launcher.gokure.dev/v1alpha1
kind: Package
metadata: {name: shop.example.org, version: v1.0.0}
spec:
  components:
`

// secretPkgComponent is one webservice of a package with env and traits.
func secretPkgComponent(id, env string, traits ...string) string {
	c := "    - id: " + id + "\n      type: webservice@v1\n      properties:\n        image: ghcr.io/example/api:v1.0.0\n        port: 8080\n"
	if env != "" {
		c += "        env:\n          - {name: SECRET_NAME, value: \"" + env + "\"}\n"
	}
	if len(traits) > 0 {
		c += "      traits:\n"
		for _, t := range traits {
			c += "        - {type: secret@v1, properties: {" + t + "}}\n"
		}
	}
	return c
}

const dbTrait = "name: db, description: Login for the database, keys: [{key: password, env: PGPASSWORD}, {key: ca.crt, file: /etc/db/ca.crt, required: false}]"

func secretProfile(t *testing.T, text string) ProfileSource {
	t.Helper()
	profile, err := oam.ParseClusterProfile([]byte(text))
	if err != nil {
		t.Fatalf("profile: %v", err)
	}
	return ProfileSource{Name: "cluster.yaml", Profile: profile}
}

// expandSecrets expands doc for application shop in namespace prod.
func expandSecrets(t *testing.T, doc, profile string, values Values) (*Expansion, error) {
	t.Helper()
	return Expand(context.Background(), NewBuiltinTransformer(), valuesPkg(t, doc), "shop", "prod", values, secretProfile(t, profile))
}

// renderSecrets expands doc and builds what it gives.
func renderSecrets(t *testing.T, doc, profile string, values Values) ([]map[string]any, error) {
	t.Helper()
	got, err := expandSecrets(t, doc, profile, values)
	if err != nil {
		return nil, err
	}
	res, err := Render(NewBuiltinTransformer(), RenderInput{
		Application: got.Application,
		Profile:     secretProfile(t, profile).Profile,
		ClusterID:   "local",
	})
	if err != nil {
		return nil, err
	}
	var docs []map[string]any
	for raw := range strings.SplitSeq(string(res.YAML), "\n---\n") {
		if strings.TrimSpace(raw) == "" {
			continue
		}
		var obj map[string]any
		if err := yaml.Unmarshal([]byte(raw), &obj); err != nil {
			t.Fatalf("decoding output document: %v\n%s", err, raw)
		}
		docs = append(docs, obj)
	}
	return docs, nil
}

func mustRenderSecrets(t *testing.T, doc, profile string, values ...string) []map[string]any {
	t.Helper()
	docs, err := renderSecrets(t, doc, profile, Values{Files: files(values...)})
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	return docs
}

// wantExternalSecret checks the one ExternalSecret of docs.
func wantExternalSecret(t *testing.T, docs []map[string]any, store, target, key, password string) {
	t.Helper()
	es := kindDocs(docs, "ExternalSecret")
	if len(es) != 1 {
		t.Fatalf("ExternalSecrets = %d, want 1", len(es))
	}
	wantYAML(t, "ExternalSecret spec", es[0]["spec"], `
refreshInterval: 1h0m0s
secretStoreRef: {name: `+store+`, kind: ClusterSecretStore}
target: {name: `+target+`}
data:
- {secretKey: ca.crt, remoteRef: {key: `+key+`, property: ca.crt}}
- {secretKey: password, remoteRef: {key: `+key+`, property: `+password+`}}
`)
}

func TestExpand_SecretValues(t *testing.T) {
	doc := secretPkgHead + secretPkgComponent("api", "", dbTrait)
	docs := mustRenderSecrets(t, doc, secretTraitProfile,
		"secrets:\n  db:\n    store: vault-team-a\n    remoteKey: teams/web/postgres\n    properties: {password: pg_pass}\n")
	wantExternalSecret(t, docs, "vault-team-a", "shop-db", "teams/web/postgres", "pg_pass")
	wantSecretDelivery(t, docs, "shop-api")
}

func TestExpand_SecretWithoutValues(t *testing.T) {
	doc := secretPkgHead + secretPkgComponent("api", "", dbTrait)

	docs := mustRenderSecrets(t, doc, secretTraitProfile)
	wantExternalSecret(t, docs, "vault", "shop-db", "apps/prod/shop/db", "password")
	wantSecretDelivery(t, docs, "shop-api")

	docs = mustRenderSecrets(t, doc, classlessProfile)
	if got := append(kindDocs(docs, "ExternalSecret"), kindDocs(docs, "Secret")...); len(got) != 0 {
		t.Errorf("objects = %v, want none for the secret", got)
	}
	wantSecretDelivery(t, docs, "shop-api")
}

func TestExpand_SecretNameRead(t *testing.T) {
	const hyphenated = "name: oidc-client, keys: [{key: id, env: OIDC_ID}]"
	doc := secretPkgHead +
		secretPkgComponent("api", "", dbTrait, hyphenated) +
		secretPkgComponent("worker", "${ secrets.db.name }") +
		secretPkgComponent("job", "${ secrets.`oidc-client`.name }")

	for _, tc := range []struct{ values, db, oidc string }{
		{"", "shop-db", "shop-oidc-client"},
		{"secrets: {db: {secretName: legacy}, oidc-client: {secretName: sso}}\n", "legacy", "sso"},
	} {
		docs := mustRenderSecrets(t, doc, classlessProfile, tc.values)
		for component, want := range map[string]string{"shop-worker": tc.db, "shop-job": tc.oidc} {
			env := podSpecOf(t, docs, component)["containers"].([]any)[0].(map[string]any)["env"]
			wantYAML(t, component+" env", env, "[{name: SECRET_NAME, value: "+want+"}]")
		}
	}
}

func TestExpand_SecretRefusals(t *testing.T) {
	doc := secretPkgHead + secretPkgComponent("api", "", dbTrait)
	const pkg = "package shop.example.org: "
	for name, tc := range map[string]struct{ values, want string }{
		"no mapping":     {"secrets: x\n", "a.yaml: secrets: is a mapping of secret names to their settings"},
		"unknown name":   {"secrets: {smtp: {}}\n", "a.yaml: secrets.smtp: is no secret of the package: it has db"},
		"no entry":       {"secrets: {db: x}\n", "a.yaml: secrets.db: is a mapping of properties, remoteKey, secretName, store"},
		"unknown field":  {"secrets: {db: {name: x}}\n", "a.yaml: secrets.db.name: is not one of properties, remoteKey, secretName, store"},
		"not a text":     {"secrets: {db: {secretName: 3}}\n", "a.yaml: secrets.db.secretName: is a non-empty string"},
		"empty text":     {"secrets: {db: {store: ''}}\n", "a.yaml: secrets.db.store: is a non-empty string"},
		"properties":     {"secrets: {db: {properties: x}}\n", "a.yaml: secrets.db.properties: is a mapping of keys to property names"},
		"property value": {"secrets: {db: {properties: {password: 1}}}\n", "a.yaml: secrets.db.properties.password: is a non-empty string"},
		"unknown key":    {"secrets: {db: {properties: {user: u}}}\n", `a.yaml: secrets.db.properties.user: the secret has no key "user": it has ca.crt, password`},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := expandSecrets(t, doc, secretTraitProfile, Values{Files: files(tc.values)})
			if err == nil || err.Error() != tc.want {
				t.Errorf("refusal = %v\nwant: %s", err, tc.want)
			}
		})
	}

	// A key of the values may hold a dot: the writer is the one of the keys, not
	// of the path that names them.
	t.Run("the writer of a dotted key's neighbour", func(t *testing.T) {
		_, err := expandSecrets(t, doc, secretTraitProfile, Values{Files: files("secrets: {db: {typo: x}}\n", "secrets: {db.typo: {}}\n")})
		const want = "a.yaml: secrets.db.typo: is not one of properties, remoteKey, secretName, store"
		if err == nil || err.Error() != want {
			t.Errorf("refusal = %v\nwant: %s", err, want)
		}
	})

	t.Run("a --set that splits a key", func(t *testing.T) {
		_, err := expandSecrets(t, doc, secretTraitProfile, Values{Set: []string{"secrets.db.properties.ca.crt=x"}})
		const want = "--set secrets.db.properties.ca.crt: secrets.db.properties.ca: is a non-empty string (--set secrets.db.properties.ca.crt splits at every dot; for a key that holds a dot, use a values file)"
		if err == nil || err.Error() != want {
			t.Errorf("refusal = %v\nwant: %s", err, want)
		}
	})

	for name, tc := range map[string]struct{ trait, want string }{
		"a name that is an expression": {
			`name: "${ inputs.n }"`,
			"spec.components[0].traits[0].properties.name: the name of a secret is plain text, not an expression",
		},
		"an optional that is an expression": {
			`name: db, optional: "${ true }"`,
			"spec.components[0].traits[0].properties.optional: is true or false as written, not an expression",
		},
		"an optional that is null": {
			"name: db, optional: null",
			"spec.components[0].traits[0].properties.optional: is true or false as written, not an expression",
		},
		"a store written null": {
			"name: db, store: null",
			"spec.components[0].traits[0].properties.store: where a secret lives is not written in a package: leave it out, and give secrets.db.store in the values",
		},
		"a written store": {
			"name: db, store: vault",
			"spec.components[0].traits[0].properties.store: where a secret lives is not written in a package: leave it out, and give secrets.db.store in the values",
		},
		"a written secretName": {
			"name: db, secretName: x",
			"spec.components[0].traits[0].properties.secretName: where a secret lives is not written in a package: leave it out, and give secrets.db.secretName in the values",
		},
		"a written remoteKey": {
			"name: db, remoteKey: x",
			"spec.components[0].traits[0].properties.remoteKey: where a secret lives is not written in a package: leave it out, and give secrets.db.remoteKey in the values",
		},
		"written properties": {
			"name: db, properties: {password: p}",
			"spec.components[0].traits[0].properties.properties: where a secret lives is not written in a package: leave it out, and give secrets.db.properties in the values",
		},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := expandSecrets(t, secretPkgHead+secretPkgComponent("api", "", tc.trait), secretTraitProfile, Values{})
			want := "package.yaml: line 12: " + pkg + tc.want
			if err == nil || err.Error() != want {
				t.Errorf("refusal = %v\nwant: %s", err, want)
			}
		})
	}

	// What only a store reads, given in the values for a profile with none. The
	// trait refuses it and names the secret; a written store is looked up among
	// the classes first, and that refusal names the store.
	const trait = `transforming application: component "shop-api" trait "secret": `
	noStore := func(field string) string {
		return trait + `secret "db": ` + field + " is set (by the trait, or by a package's values), but the Cluster Profile has no secret store (no class of type external-secrets.io/v1/ClusterSecretStore), so nothing reads it: leave it out, or add a store to the profile"
	}
	two := secretPkgHead + secretPkgComponent("api", "", dbTrait) + secretPkgComponent("worker", "", dbTrait+", optional: true")
	for name, tc := range map[string]struct{ doc, profile, values, want string }{
		"store without a store": {
			doc, classlessProfile, "secrets: {db: {store: vault}}\n",
			trait + `properties.store: the Cluster Profile lists no ClusterSecretStore class "vault"; it lists none`,
		},
		"remoteKey without a store": {doc, classlessProfile, "secrets: {db: {remoteKey: a/b}}\n", noStore("remoteKey")},
		"properties without a store": {
			doc, classlessProfile, "secrets: {db: {properties: {password: p}}}\n", noStore("properties"),
		},
		"empty properties without a store": {
			doc, classlessProfile, "secrets: {db: {properties: {}}}\n", noStore("properties"),
		},
		"an unknown store": {
			doc, secretTraitProfile, "secrets: {db: {store: nowhere}}\n",
			trait + `properties.store: the Cluster Profile lists no ClusterSecretStore class "nowhere"; it lists vault, vault-team-a`,
		},
		// Two declarations of one secret, one of them optional: it is not
		// optional, and the build refuses the difference.
		"declared optional once": {
			two, classlessProfile, "",
			`transforming application: component "shop-worker" trait "secret": secret "db": component "shop-api" and component "shop-worker" declare it with a different optional; every declaration of a secret is equal in name, description, optional, keys and their required, store, secretName, remoteKey and properties, and only env and file differ`,
		},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := renderSecrets(t, tc.doc, tc.profile, Values{Files: files(tc.values)})
			if err == nil || err.Error() != tc.want {
				t.Errorf("refusal = %v\nwant: %s", err, tc.want)
			}
		})
	}
}

func TestExpand_OptionalSecret(t *testing.T) {
	doc := secretPkgHead + secretPkgComponent("api", "", "name: smtp, optional: true, keys: [{key: password, env: SMTP_PASSWORD}]")
	for _, tc := range []struct {
		values  string
		present bool
	}{
		{"", false},
		{"secrets: {smtp: null}\n", false},
		{"secrets: {smtp: {}}\n", true},
		{"secrets: {smtp: {secretName: mail}}\n", true},
	} {
		t.Run(tc.values, func(t *testing.T) {
			docs := mustRenderSecrets(t, doc, secretTraitProfile, tc.values)
			if got := len(kindDocs(docs, "ExternalSecret")) == 1; got != tc.present {
				t.Errorf("ExternalSecret = %v, want %v", got, tc.present)
			}
			_, got := podSpecOf(t, docs, "shop-api")["containers"].([]any)[0].(map[string]any)["env"]
			if got != tc.present {
				t.Errorf("env = %v, want %v", got, tc.present)
			}
		})
	}
}

// A property names a key some trait of the secret declares, whether or not the
// component of that trait is built. Where every key is plain text the values
// check refuses another; where one is computed only the build can.
func TestExpand_SecretKeys(t *testing.T) {
	const off = "    - id: job\n      type: webservice@v1\n      when: \"${ false }\"\n      properties: {image: \"ghcr.io/example/api:v1.0.0\", port: 8080}\n" +
		"      traits:\n        - {type: secret@v1, properties: {name: db, keys: [{key: admin, env: ADMIN}]}}\n"
	const computed = "name: db, keys: [{key: \"${ 'pass' + 'word' }\", env: PGPASSWORD}]"
	const profile = secretTraitProfile
	property := func(key string) Values {
		return Values{Files: files("secrets: {db: {properties: {" + key + ": p}}}\n")}
	}
	refusal := func(key, has string) string {
		return "a.yaml: secrets.db.properties." + key + `: the secret has no key "` + key + `": it has ` + has
	}
	holds := func(t *testing.T, err error, want string) {
		t.Helper()
		got := ""
		if err != nil {
			got = err.Error()
		}
		if got != want {
			t.Errorf("refusal = %q, want %q", got, want)
		}
	}
	for name, tc := range map[string]struct {
		doc, key    string
		check, full string
	}{
		"a key of a component left out": {
			secretPkgHead + secretPkgComponent("api", "", "name: db, keys: [{key: password, env: PGPASSWORD}]") + off,
			"admin", "", "",
		},
		"a key of none": {
			secretPkgHead + secretPkgComponent("api", "", "name: db, keys: [{key: password, env: PGPASSWORD}]") + off,
			"user", refusal("user", "admin, password"), refusal("user", "admin, password"),
		},
		"a key of none, one computed": {
			secretPkgHead + secretPkgComponent("api", "", computed),
			"user", "", refusal("user", "password"),
		},
		"the computed key": {secretPkgHead + secretPkgComponent("api", "", computed), "password", "", ""},
	} {
		t.Run(name, func(t *testing.T) {
			holds(t, CheckValues(context.Background(), valuesPkg(t, tc.doc), property(tc.key), secretProfile(t, profile)), tc.check)
			// The build too: a key only a component left out declares reaches no trait.
			_, err := renderSecrets(t, tc.doc, profile, property(tc.key))
			holds(t, err, tc.full)
		})
	}
}

// A short name that two declared identities claim is refused as ambiguous where
// the application is built: it is not read as the secret trait before that.
func TestIsSecretTrait_AmbiguousName(t *testing.T) {
	tr := oam.NewTransformer(nil, map[string]oam.TraitHandler{"secret": &traits.SecretHandler{}, "configmap": &traits.ConfigMapHandler{}})
	if err := tr.DeclareTraitTypes(map[string]oam.TypeID{
		"secret":    {Name: "secret.a.example", Version: "v1"},
		"configmap": {Name: "secret.b.example", Version: "v1"},
	}); err != nil {
		t.Fatal(err)
	}
	if isSecretTrait(tr, "secret") {
		t.Error("an ambiguous name is read as the secret trait")
	}

	// Values that name the secret are not refused as naming none: the trait's
	// type is what is wrong.
	_, err := Expand(context.Background(), tr, valuesPkg(t, secretPkgHead+secretPkgComponent("api", "", dbTrait)), "shop", "prod",
		Values{Files: files("secrets: {db: {secretName: mine}}\n")}, secretProfile(t, secretTraitProfile))
	requireRefusal(t, err, "spec.components[0].traits[0].type", "ambiguous")

	// A trait that a `when` switches off, with no values for its secret, is
	// dropped before anything needs its type.
	doc := secretPkgHead + "    - id: api\n      type: webservice@v1\n      traits:\n" +
		"        - {type: secret@v1, when: \"${ false }\", properties: {" + dbTrait + "}}\n"
	if _, err := Expand(context.Background(), tr, valuesPkg(t, doc), "shop", "prod", Values{}, secretProfile(t, secretTraitProfile)); err != nil {
		t.Errorf("a switched-off trait of an ambiguous name: %v", err)
	}
}

// The read of a secret's name in the trait that declares it needs a `when` on
// the trait while the secret is optional, as the read of an optional input does.
func TestExpand_OptionalSecretReadsItself(t *testing.T) {
	doc := secretPkgHead + "    - id: api\n      type: webservice@v1\n      properties: {image: \"ghcr.io/example/api:v1.0.0\", port: 8080}\n" +
		"      traits:\n        - type: secret@v1\n          when: \"${ secrets.smtp.name != null }\"\n" +
		"          properties: {name: smtp, optional: true, description: \"Mail, in ${ secrets.smtp.name }\", keys: [{key: password, env: SMTP_PASSWORD}]}\n"
	for values, want := range map[string]int{"": 0, "secrets: {smtp: {}}\n": 1} {
		docs := mustRenderSecrets(t, doc, secretTraitProfile, values)
		if got := len(kindDocs(docs, "ExternalSecret")); got != want {
			t.Errorf("values %q: %d ExternalSecrets, want %d", values, got, want)
		}
	}
}

// A Transformer that declares no type identity dispatches on the registered
// name, and its secret traits are a package's secrets all the same.
func TestPackageSecrets_UndeclaredTransformer(t *testing.T) {
	doc := secretPkgHead + "    - id: api\n      type: webservice@v1\n      traits:\n        - {type: secret, properties: {name: db, store: vault}}\n"
	_, err := packageSecrets(oam.NewTransformer(nil, nil), valuesPkg(t, doc))
	requireRefusal(t, err, "where a secret lives is not written in a package", "secrets.db.store")
}

// requiredSecrets expands doc, transforms what it gives, and returns the secrets
// somebody has to provide.
func requiredSecrets(t *testing.T, doc, profile, values string) []oam.RequiredSecret {
	t.Helper()
	var written Values
	if values != "" {
		written.Files = files(values)
	}
	got, err := expandSecrets(t, doc, profile, written)
	if err != nil {
		t.Fatalf("Expand: %v", err)
	}
	spec := secretProfile(t, profile).Profile.Spec
	_, result, err := NewBuiltinTransformer().TransformWithPolicy(got.Application, oam.TransformContext{
		ClusterID: "local", Namespace: "prod", Domain: kurelDomain,
		Classes: spec.Classes,
	})
	if err != nil {
		t.Fatalf("TransformWithPolicy: %v", err)
	}
	return result.Secrets
}

// The build lists what a person must provide, one entry for each secret, sorted
// by name: with a store, where in it each key is read from, and without one the
// Secret to create. An optional secret the values do not name is not in it.
func TestTransform_RequiredSecrets(t *testing.T) {
	const apiKey = "name: api-key, keys: [{key: token, env: TOKEN}]"
	const smtp = "name: smtp, optional: true, keys: [{key: password, env: SMTP_PASSWORD}]"
	const unnamed = "name: extra, optional: true, keys: [{key: value, env: EXTRA}]"
	doc := secretPkgHead +
		secretPkgComponent("api", "", dbTrait, apiKey) +
		secretPkgComponent("worker", "", dbTrait, smtp, unnamed)

	want := []oam.RequiredSecret{
		{
			Name: "api-key", Namespace: "prod", SecretName: "shop-api-key",
			Store: "vault", RemoteKey: "apps/prod/shop/api-key",
			Keys:   []oam.RequiredSecretKey{{Key: "token", Property: "token", Required: true}},
			ReadBy: []string{"shop-api"},
		},
		{
			Name: "db", Description: "Login for the database", Namespace: "prod", SecretName: "shop-db",
			Store: "vault", RemoteKey: "apps/prod/shop/db",
			Keys:   []oam.RequiredSecretKey{{Key: "ca.crt", Property: "ca.crt"}, {Key: "password", Property: "password", Required: true}},
			ReadBy: []string{"shop-api", "shop-worker"},
		},
		{
			Name: "smtp", Optional: true, Namespace: "prod", SecretName: "mail",
			Store: "vault-team-a", RemoteKey: "shared/mail",
			Keys:   []oam.RequiredSecretKey{{Key: "password", Property: "pass", Required: true}},
			ReadBy: []string{"shop-worker"},
		},
	}
	got := requiredSecrets(t, doc, secretTraitProfile, "secrets: {smtp: {secretName: mail, store: vault-team-a, remoteKey: shared/mail, properties: {password: pass}}}\n")
	if !reflect.DeepEqual(got, want) {
		t.Errorf("with a store:\ngot  %#v\nwant %#v", got, want)
	}

	// Without a store there is nothing to read from: only the Secret is named.
	for i := range want {
		want[i].Store, want[i].RemoteKey = "", ""
		for j := range want[i].Keys {
			want[i].Keys[j].Property = ""
		}
	}
	want[2].SecretName = "shop-smtp"
	got = requiredSecrets(t, doc, classlessProfile, "secrets: {smtp: {}}\n")
	if !reflect.DeepEqual(got, want) {
		t.Errorf("without a store:\ngot  %#v\nwant %#v", got, want)
	}

	if got := requiredSecrets(t, secretPkgHead+secretPkgComponent("api", ""), secretTraitProfile, ""); got != nil {
		t.Errorf("a package with no secret: %#v, want nil", got)
	}
}

// The two reference packages expand on both reference profiles as they are
// written (go-kure/launcher#2071).
func TestExpand_ReferencePackages(t *testing.T) {
	const examples = "../../examples/"
	read := func(t *testing.T, path string) []byte {
		t.Helper()
		data, err := os.ReadFile(examples + path)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	for _, name := range []string{"hello-web", "notes"} {
		pkg, err := Load(context.Background(), os.DirFS(examples+name))
		if err != nil {
			t.Fatalf("%s: Load: %v", name, err)
		}
		for _, env := range []string{"dev", "prod"} {
			t.Run(name+" "+env, func(t *testing.T) {
				var values Values
				if env == "prod" {
					values.Files = []ValuesFile{{Name: "production.yaml", Data: read(t, name+"/examples/production.yaml")}}
				}
				profile := secretProfile(t, string(read(t, "cluster-profiles/"+env+".yaml")))
				got, err := Expand(context.Background(), NewBuiltinTransformer(), pkg, "shop", "apps", values, profile)
				if err != nil {
					t.Fatalf("Expand: %v", err)
				}
				if len(got.Application.Spec.Components) == 0 {
					t.Error("no component")
				}
			})
		}
		if name != "notes" {
			continue
		}
		t.Run("notes with two databases", func(t *testing.T) {
			two := Values{Files: files("externalDatabase: {enabled: true, host: db.example.org}\n")}
			_, err := Expand(context.Background(), NewBuiltinTransformer(), pkg, "shop", "apps", two, ProfileSource{})
			requireRefusal(t, err, `"database" and "externalDatabase" are mutually exclusive`)
		})
	}
}
