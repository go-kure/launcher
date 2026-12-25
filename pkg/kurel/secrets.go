package kurel

import (
	"maps"
	"slices"
	"strings"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin/registry"
)

// The secrets of a package are declared by its `secret` traits and nowhere else
// (docs/kurel/design.md §7). The trait says which keys a component reads; the
// values key `secrets` says where one application's secret lives.

// secretKindName is the qualified name of the trait Kind that declares a secret.
const secretKindName = "secret." + registry.LauncherDomain

// secretSettings are the fields of a secret that the values give and a package
// does not write.
var secretSettings = []string{"store", "secretName", "remoteKey", "properties"}

// secretDecl is one secret of a package.
type secretDecl struct {
	// optional is true where every trait of the name says so.
	optional bool
}

// secretValue is what the values say of one secret.
type secretValue struct {
	store, secretName, remoteKey string
	properties                   map[string]string
}

// isSecretTrait tells whether ref, a trait type as written, is the secret trait.
func isSecretTrait(t *oam.Transformer, ref string) bool {
	// A type that does not resolve is refused where the application is built.
	id, err := t.ResolveTraitType(ref)
	return err == nil && id.Name == secretKindName
}

// packageSecrets reads the secrets that the traits of pkg declare. A name and
// `optional` are written as they are, never as an expression, and where a secret
// lives is not written at all.
func packageSecrets(t *oam.Transformer, pkg *Package) (map[string]secretDecl, error) {
	decls := map[string]secretDecl{}
	for i, c := range pkg.Spec.Components {
		for j, trait := range c.Traits {
			if !isSecretTrait(t, trait.Type) {
				continue
			}
			at := indexed(indexed("spec.components", i)+".traits", j) + ".properties."
			refuse := func(field, text string) error {
				return errors.Errorf("package %s: %s%s: %s", pkg.Metadata.Name, at, field, text)
			}
			name, ok := trait.Properties["name"].(string)
			if !ok || name == "" || strings.Contains(name, "${") {
				return nil, refuse("name", "the name of a secret is plain text, not an expression")
			}
			optional := false
			if written := trait.Properties["optional"]; written != nil {
				if optional, ok = written.(bool); !ok {
					return nil, refuse("optional", "is true or false as written, not an expression")
				}
			}
			for _, field := range secretSettings {
				if trait.Properties[field] != nil {
					return nil, refuse(field, "where a secret lives is not written in a package: leave it out, and give secrets."+name+"."+field+" in the values")
				}
			}
			if was, seen := decls[name]; seen {
				optional = optional && was.optional
			}
			decls[name] = secretDecl{optional: optional}
		}
	}
	return decls, nil
}

// resolveSecrets holds the values key `secrets` to the secrets of the package.
// A name is in the result where the values name it.
func resolveSecrets(m *merged, decls map[string]secretDecl) (map[string]secretValue, error) {
	written, ok := m.tree[secretsKey]
	if !ok {
		return nil, nil
	}
	refuse := func(path, text string) error {
		source := m.writer(path)
		// A --set that writes below the refused path made a map of it.
		if set, ok := strings.CutPrefix(source, setPrefix); ok && strings.HasPrefix(set, path+".") {
			text += " (" + source + " splits at every dot; for a key that holds a dot, use a values file)"
		}
		return errors.Errorf("%s: %s: %s", source, path, text)
	}
	tree, ok := written.(map[string]any)
	if !ok {
		return nil, refuse(secretsKey, "is a mapping of secret names to their settings")
	}
	out := map[string]secretValue{}
	for _, name := range slices.Sorted(maps.Keys(tree)) {
		path := secretsKey + "." + name
		if _, ok := decls[name]; !ok {
			known := "it has none"
			if len(decls) > 0 {
				known = "it has " + strings.Join(slices.Sorted(maps.Keys(decls)), ", ")
			}
			return nil, refuse(path, "is no secret of the package: "+known)
		}
		fields, ok := tree[name].(map[string]any)
		if !ok {
			return nil, refuse(path, "is a mapping of "+strings.Join(secretSettings, ", "))
		}
		var value secretValue
		for _, field := range slices.Sorted(maps.Keys(fields)) {
			at := path + "." + field
			var into *string
			switch field {
			case "store":
				into = &value.store
			case "secretName":
				into = &value.secretName
			case "remoteKey":
				into = &value.remoteKey
			case "properties":
				properties, ok := fields[field].(map[string]any)
				if !ok {
					return nil, refuse(at, "is a mapping of keys to property names")
				}
				value.properties = map[string]string{}
				for _, key := range slices.Sorted(maps.Keys(properties)) {
					property, ok := properties[key].(string)
					if !ok || property == "" {
						return nil, refuse(at+"."+key, "is a non-empty string")
					}
					value.properties[key] = property
				}
				continue
			default:
				return nil, refuse(at, "is not one of "+strings.Join(secretSettings, ", "))
			}
			text, ok := fields[field].(string)
			if !ok || text == "" {
				return nil, refuse(at, "is a non-empty string")
			}
			*into = text
		}
		out[name] = value
	}
	return out, nil
}

// secretNames is the name of the Secret of every secret of application that has
// one: all but an optional secret that the values do not name.
func secretNames(application string, r *resolved) (map[string]string, error) {
	names := map[string]string{}
	for _, secret := range slices.Sorted(maps.Keys(r.decls)) {
		value, named := r.secrets[secret]
		switch {
		case value.secretName != "":
			names[secret] = value.secretName
		case named || !r.decls[secret].optional:
			name, err := oam.GeneratedName(application, secret)
			if err != nil {
				return nil, errors.Errorf("%s.%s: %w", secretsKey, secret, err)
			}
			names[secret] = name
		}
	}
	return names, nil
}

// fillSecrets gives every secret trait of components what the values say of its
// name, and drops the traits of an optional secret that the values do not name.
func fillSecrets(t *oam.Transformer, components []oam.Component, decls map[string]secretDecl, values map[string]secretValue, m *merged) error {
	// The keys that the traits built under a name declare.
	keys := map[string]map[string]bool{}
	for i := range components {
		var kept []oam.Trait
		for _, trait := range components[i].Traits {
			if !isSecretTrait(t, trait.Type) {
				kept = append(kept, trait)
				continue
			}
			name, _ := trait.Properties["name"].(string)
			value, named := values[name]
			if decls[name].optional && !named {
				continue
			}
			if keys[name] == nil {
				keys[name] = map[string]bool{}
			}
			declared, _ := trait.Properties["keys"].([]any)
			for _, entry := range declared {
				fields, _ := entry.(map[string]any)
				if key, ok := fields["key"].(string); ok {
					keys[name][key] = true
				}
			}
			for field, text := range map[string]string{"store": value.store, "secretName": value.secretName, "remoteKey": value.remoteKey} {
				if text != "" {
					trait.Properties[field] = text
				}
			}
			if len(value.properties) > 0 {
				properties := map[string]any{}
				for key, property := range value.properties {
					properties[key] = property
				}
				trait.Properties["properties"] = properties
			}
			kept = append(kept, trait)
		}
		components[i].Traits = kept
	}
	for _, name := range slices.Sorted(maps.Keys(values)) {
		declared, built := keys[name]
		if !built {
			continue
		}
		for _, key := range slices.Sorted(maps.Keys(values[name].properties)) {
			if !declared[key] {
				path := secretsKey + "." + name + ".properties." + key
				return errors.Errorf("%s: %s: the secret has no key %q: it has %s",
					m.writer(path), path, key, strings.Join(slices.Sorted(maps.Keys(declared)), ", "))
			}
		}
	}
	return nil
}
