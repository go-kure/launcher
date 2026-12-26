package kurel

import (
	"strings"
	"testing"

	"github.com/go-kure/kure/pkg/stack"

	"github.com/go-kure/launcher/pkg/oam"
)

// These tests pin where an ordered build puts the ExternalSecret a `secret`
// trait writes (go-kure/launcher#2079).

// bundleApplications transforms app as an ordered build and returns, by bundle
// name, the names of each bundle's applications, the root bundle under "".
func bundleApplications(t *testing.T, app *oam.Application, classes []oam.ClusterClass) map[string][]string {
	t.Helper()
	cluster, err := NewBuiltinTransformer().Transform(app, oam.TransformContext{Classes: classes})
	if err != nil {
		t.Fatalf("Transform: %v", err)
	}
	root := cluster.Node.Bundle
	if len(root.Children) == 0 {
		t.Fatal("the build is not ordered")
	}
	out := map[string][]string{}
	var walk func(name string, b *stack.Bundle)
	walk = func(name string, b *stack.Bundle) {
		for _, a := range b.Applications {
			out[name] = append(out[name], a.Name)
		}
		for _, child := range b.Children {
			walk(child.Name, child)
		}
	}
	walk("", root)
	return out
}

// wantInRootOnly checks that name is an application of the root bundle and of no
// group.
func wantInRootOnly(t *testing.T, bundles map[string][]string, name string) {
	t.Helper()
	count := 0
	for bundle, apps := range bundles {
		for _, a := range apps {
			if a != name {
				continue
			}
			count++
			if bundle != "" {
				t.Errorf("%s is in bundle %q, want the root bundle: %v", name, bundle, bundles)
			}
		}
	}
	if count != 1 {
		t.Errorf("%s is in %d bundles, want 1: %v", name, count, bundles)
	}
}

// A component reads the Secret that another one's trait asks the store for, and
// the second depends on the first: an ExternalSecret in the second's group would
// be applied only after the first is ready, which it never becomes.
func TestOrderedBuild_ExternalSecretGoesAheadOfEveryGroup(t *testing.T) {
	const trait = "      traits:\n        - type: secret\n          properties: {name: login, keys: [{key: password, env: PGPASSWORD}]}\n"
	component := func(name, more string) string {
		return "    - name: " + name + "\n      type: webservice\n      properties:\n        image: ghcr.io/example/api:v1.0.0\n        port: 8080\n" + more
	}
	for _, tc := range []struct {
		name, components, rules string
	}{
		{
			name: "the reader is depended on",
			components: component("migrate", "        env:\n          - name: PGPASSWORD\n            valueFrom: {secretKeyRef: {name: shop-login, key: password}}\n") +
				component("api", trait),
			rules: "          - {component: api, dependsOn: [migrate]}\n",
		},
		{
			name:       "two groups declare it",
			components: component("api", trait) + component("worker", trait),
			rules:      "          - {component: worker, dependsOn: [api]}\n",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc := packageApp("  components:\n" + tc.components +
				"  policies:\n    - name: order\n      type: dependency\n      properties:\n        rules:\n" + tc.rules)
			tr := NewBuiltinTransformer()
			app, err := oam.ParseWithExtraTypes([]byte(doc), nil, tr.LowerableTypes())
			if err != nil {
				t.Fatalf("parse: %v", err)
			}
			profile := secretProfile(t, secretTraitProfile).Profile
			wantInRootOnly(t, bundleApplications(t, app, profile.Spec.Classes), "shop-secret-login")
		})
	}
}

// An optional secret the values do not name generates nothing, so nothing of it
// goes ahead of the groups; named, it goes there as any other does.
func TestOrderedBuild_OptionalSecretOfAPackage(t *testing.T) {
	doc := secretPkgHead +
		"    - id: db\n      type: postgresql@v1\n      properties: {version: \"17\"}\n" +
		secretPkgComponent("api", "${ components.db.rw_service.name }",
			"name: smtp, description: Mail login, optional: true, keys: [{key: password, env: SMTP_PASSWORD}]")
	for _, tc := range []struct {
		name, values string
		named        bool
	}{
		{name: "not named"},
		{name: "named", values: "secrets: {smtp: {}}\n", named: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			values := Values{}
			if tc.values != "" {
				values.Files = files(tc.values)
			}
			got, err := expandSecrets(t, doc, secretTraitProfile, values)
			if err != nil {
				t.Fatalf("Expand: %v", err)
			}
			bundles := bundleApplications(t, got.Application, secretProfile(t, secretTraitProfile).Profile.Spec.Classes)
			if tc.named {
				wantInRootOnly(t, bundles, "shop-secret-smtp")
				return
			}
			for bundle, apps := range bundles {
				for _, a := range apps {
					if strings.Contains(a, "secret-") {
						t.Errorf("bundle %q holds %s, want no ExternalSecret", bundle, a)
					}
				}
			}
		})
	}
}
