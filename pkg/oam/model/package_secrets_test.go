package model_test

import (
	"context"
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/model"
)

// An expression reads the name of a Secret as secrets.<name>.name
// (go-kure/launcher#2078). The read of an optional secret is held to what the
// read of an optional input is held to.

// expandData expands a package of one entry, whose value is expr, and returns
// what the value came to.
func expandData(t *testing.T, d model.PackageDocument, expr string, secrets map[string]string) (any, error) {
	t.Helper()
	d.Components = []model.Component{configMapEntry("cfg", "", expr)}
	p, err := compilePackage(t, d)
	if err != nil {
		return nil, err
	}
	comps, _, err := p.Expand(context.Background(), expandTransformer(t), model.PackageBuild{Name: "shop", Namespace: "apps", Secrets: secrets}, nil)
	if err != nil {
		return nil, err
	}
	data, _ := comps[0].Properties["data"].(map[string]any)
	return data["k"], nil
}

func secretDoc() model.PackageDocument {
	return model.PackageDocument{
		Secrets: map[string]bool{"db": false, "smtp": true, "oidc-client": false},
		Inputs:  map[string]oam.PropertySchema{"nick": {Type: oam.PropertyTypeString}},
	}
}

func TestCompilePackage_SecretReads(t *testing.T) {
	named := map[string]string{"db": "shop-db", "oidc-client": "sso"}
	for expr, want := range map[string]any{
		"${ secrets.db.name }":            "shop-db",
		"${ secrets.`oidc-client`.name }": "sso",
		"host-${ secrets.db.name }":       "host-shop-db",
		// An optional secret with no name is null, as an input nobody wrote is.
		"${ secrets.smtp.name == null ? 'none' : secrets.smtp.name }": "none",
		"${ inputs.nick == null ? 'none' : inputs.nick }":             "none",
		"${ secrets.smtp.name != null }":                              false,
		"${ inputs.nick != null }":                                    false,
		// A variable of a loop or bind hides the secrets.
		"${ ['a'].map(secrets, secrets)[0] }": "a",
	} {
		t.Run(expr, func(t *testing.T) {
			got, err := expandData(t, secretDoc(), expr, named)
			if err != nil || got != want {
				t.Errorf("got %v, %v, want %v", got, err, want)
			}
		})
	}

	// What a null fails on, the read of an input and of a secret alike.
	for _, expr := range []string{"a-${ inputs.nick }", "a-${ secrets.smtp.name }", "${ inputs.nick + 'a' }", "${ secrets.smtp.name + 'a' }"} {
		t.Run(expr, func(t *testing.T) {
			if got, err := expandData(t, secretDoc(), expr, named); err == nil {
				t.Errorf("got %v, want a refusal", got)
			}
		})
	}

	const reads = "secrets is read only as the name of a secret the package declares: secrets.db.name, secrets.`oidc-client`.name, secrets.smtp.name"
	for expr, want := range map[string]string{
		"${ secrets.oidc-client.name }":    reads,
		"${ secrets['oidc-client'].name }": reads,
		"${ secrets.cache.name }":          reads,
		"${ secrets.db }":                  reads,
		"${ secrets.db.namespace }":        reads,
		"${ string(size(secrets)) }":       reads,
		"${ secrets.db.name != null }":     "no matching overload",
		"${ has(secrets.db.name) }":        "has() is not available",
	} {
		t.Run(expr, func(t *testing.T) {
			_, err := expandData(t, secretDoc(), expr, named)
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("refusal = %v\nwant it to hold: %s", err, want)
			}
		})
	}

	t.Run("no secret at all", func(t *testing.T) {
		_, err := expandData(t, model.PackageDocument{}, "${ secrets.db.name }", nil)
		if err == nil || !strings.Contains(err.Error(), "the package has no secret") {
			t.Errorf("refusal = %v", err)
		}
	})

	// A local holds the null, and a when that tests a secret guards a reader of
	// that entry as a test of an input does.
	t.Run("through a local and a when", func(t *testing.T) {
		d := secretDoc()
		d.Locals = []model.Local{{Name: "mail", Expr: "${ secrets.smtp.name }"}}
		first := configMapEntry("mail", "", "${ locals.mail }")
		first.When = "${ secrets.smtp.name != null }"
		second := configMapEntry("copy", "", "${ secrets.smtp.name != null ? components.mail.name : 'none' }")
		d.Components = []model.Component{first, second}
		p, err := compilePackage(t, d)
		if err != nil {
			t.Fatalf("CompilePackage: %v", err)
		}
		comps, _, err := p.Expand(context.Background(), expandTransformer(t), model.PackageBuild{Name: "shop", Namespace: "apps"}, nil)
		if err != nil || len(comps) != 1 {
			t.Fatalf("components = %v, %v, want the one entry without a when", comps, err)
		}
	})

	t.Run("a loop variable of that name", func(t *testing.T) {
		d := secretDoc()
		entry := configMapEntry("cfg", "${ secrets }", "x")
		entry.ForEach = &model.ForEach{In: "${ ['a'] }", As: "secrets"}
		d.Components = []model.Component{entry}
		if _, err := compilePackage(t, d); err == nil || !strings.Contains(err.Error(), "forEach.as") {
			t.Errorf("refusal = %v", err)
		}
	})
}
