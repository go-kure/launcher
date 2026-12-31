package kurel

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin/registry"
	"github.com/go-kure/launcher/pkg/oam/model"
)

// The secrets of a package are declared by its `secret` traits and nowhere else
// (docs/kurel/design.md §7). The trait says which keys a component reads; the
// values key `secrets` says where one application's secret lives.

// secretKindName is the qualified name of the trait Kind that declares a secret.
const secretKindName = "secret." + registry.LauncherDomain

// secretSettings are the fields of a secret that the values give and a package
// does not write.
var secretSettings = []string{"properties", "remoteKey", "secretName", "store"}

// secretDecl is one secret of a package.
type secretDecl struct {
	// optional is true where every trait of the name says so.
	optional bool
	// keys are the keys the traits of the name write as plain text, those of a
	// component or trait that a `when` switches off included.
	keys map[string]bool
	// computed is true where one of the traits writes its keys otherwise, so only
	// a build knows them all.
	computed bool
}

// secretKeys adds to into the keys that the properties of a secret trait write
// as plain text, and tells whether that is all of them.
func secretKeys(properties map[string]any, into map[string]bool) bool {
	entries, ok := properties["keys"].([]any)
	plain := ok && len(entries) > 0
	for _, entry := range entries {
		fields, _ := entry.(map[string]any)
		key, ok := fields["key"].(string)
		if !ok || strings.Contains(key, "${") {
			plain = false
			continue
		}
		into[key] = true
	}
	return plain
}

// unknownKey refuses a property of a key that the secret does not declare.
func unknownKey(m *merged, secret, key string, declared map[string]bool) error {
	keys := []string{secretsKey, secret, "properties", key}
	return errors.Errorf("%s: %s: the secret has no key %q: it has %s",
		m.at(keys), strings.Join(keys, "."), key, strings.Join(slices.Sorted(maps.Keys(declared)), ", "))
}

// secretValue is what the values say of one secret.
type secretValue struct {
	store, secretName, remoteKey string
	properties                   map[string]string
}

// isSecretTrait tells whether ref, a trait type as written, is the secret trait.
func isSecretTrait(t *oam.Transformer, ref string) bool {
	id, err := t.ResolveTraitType(ref)
	if err != nil {
		// A Transformer that declares no identity dispatches on the registered
		// name; an ambiguous name, and any other reference, is refused where the
		// application is built.
		return ref == "secret" && errors.Is(err, oam.ErrTypeReferenceUnknown)
	}
	return id.Name == secretKindName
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
				return pkg.placed(&model.FieldError{Path: at + field,
					Err: errors.Errorf("package %s: %s%s: %s", pkg.Metadata.Name, at, field, text)})
			}
			name, ok := trait.Properties["name"].(string)
			if !ok || name == "" || strings.Contains(name, "${") {
				return nil, refuse("name", "the name of a secret is plain text, not an expression")
			}
			optional := false
			if written, has := trait.Properties["optional"]; has {
				if optional, ok = written.(bool); !ok {
					return nil, refuse("optional", "is true or false as written, not an expression")
				}
			}
			for _, field := range secretSettings {
				if _, has := trait.Properties[field]; has {
					return nil, refuse(field, "where a secret lives is not written in a package: leave it out, and give secrets."+name+"."+field+" in the values")
				}
			}
			decl, seen := decls[name]
			if !seen {
				decl = secretDecl{optional: true, keys: map[string]bool{}}
			}
			decl.optional = decl.optional && optional
			if !secretKeys(trait.Properties, decl.keys) {
				decl.computed = true
			}
			decls[name] = decl
		}
	}
	return decls, nil
}

// ambiguousSecretTrait is the refusal of the first trait of pkg whose type is
// the name `secret` claimed by two trait Kinds, and nil where there is none.
// packageSecrets reads no declaration from such a trait.
func ambiguousSecretTrait(t *oam.Transformer, pkg *Package) error {
	for i, c := range pkg.Spec.Components {
		for j, trait := range c.Traits {
			if short, _, _ := strings.Cut(trait.Type, "@"); short != "secret" {
				continue
			}
			if _, err := t.ResolveTraitType(trait.Type); errors.Is(err, oam.ErrTypeReferenceAmbiguous) {
				at := indexed(indexed("spec.components", i)+".traits", j) + ".type"
				return pkg.placed(&model.FieldError{Path: at,
					Err: errors.Errorf("package %s: %s: %w", pkg.Metadata.Name, at, err)})
			}
		}
	}
	return nil
}

// namesSecret says that name with more of below, the dotted keys a --set wrote
// under it, is a secret of decls.
func namesSecret(decls map[string]secretDecl, name, below string) bool {
	for part := range strings.SplitSeq(strings.TrimPrefix(below, "."), ".") {
		name += "." + part
		if _, ok := decls[name]; ok {
			return true
		}
	}
	return false
}

// resolveSecrets holds the values key `secrets` to the secrets of the package.
// A name is in the result where the values name it.
func resolveSecrets(m *merged, decls map[string]secretDecl) (map[string]secretValue, error) {
	written, ok := m.tree[secretsKey]
	if !ok {
		return nil, nil
	}
	// A key of the values may hold a dot, so who wrote a value is found by its
	// keys, and not by the path that names it.
	refuseWith := func(keys []string, text string, help errors.Help) error {
		path, source := strings.Join(keys, "."), m.at(keys)
		// A --set that writes below the refused path made a map of it.
		if set, ok := strings.CutPrefix(source, setPrefix); ok && strings.HasPrefix(set, path+".") {
			note := " (" + source + " splits at every dot; for a key that holds a dot, use a values file)"
			text += note
			// Of an unknown name, the note helps only where a longer part of the
			// key is a name of the package.
			if help.Message != "" && namesSecret(decls, keys[1], set[len(path):]) {
				help.Message += note
			}
		}
		help.Where = valueFrom + source
		return errors.Errorf("%s: %w", source, errors.WithHelp(errors.Errorf("%s: %s", path, text), help))
	}
	refuse := func(keys []string, text string) error { return refuseWith(keys, text, errors.Help{}) }
	tree, ok := written.(map[string]any)
	if !ok {
		return nil, refuse([]string{secretsKey}, "is a mapping of secret names to their settings")
	}
	out := map[string]secretValue{}
	for _, name := range slices.Sorted(maps.Keys(tree)) {
		path := []string{secretsKey, name}
		decl, ok := decls[name]
		if !ok {
			known := "it has none"
			help := errors.Help{Repair: "remove it: the package has no secret."}
			if len(decls) > 0 {
				help = errors.Help{Repair: "use one of these names.", ListLabel: "secrets of the package", Items: slices.Sorted(maps.Keys(decls))}
				known = "it has " + strings.Join(help.Items, ", ")
			}
			help.Message = fmt.Sprintf("%q is no secret of the package", name)
			return nil, refuseWith(path, "is no secret of the package: "+known, help)
		}
		fields, ok := tree[name].(map[string]any)
		if !ok {
			return nil, refuse(path, "is a mapping of "+strings.Join(secretSettings, ", "))
		}
		var value secretValue
		for _, field := range slices.Sorted(maps.Keys(fields)) {
			at := []string{secretsKey, name, field}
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
						return nil, refuse(append(at, key), "is a non-empty string")
					}
					if !decl.computed && !decl.keys[key] {
						return nil, unknownKey(m, name, key, decl.keys)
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
			own := map[string]bool{}
			secretKeys(trait.Properties, own)
			if keys[name] == nil {
				keys[name] = maps.Clone(decls[name].keys)
			}
			maps.Copy(keys[name], own)
			for field, text := range map[string]string{"store": value.store, "secretName": value.secretName, "remoteKey": value.remoteKey} {
				if text != "" {
					trait.Properties[field] = text
				}
			}
			// An empty mapping is written too: only a store reads it.
			if value.properties != nil {
				properties := map[string]any{}
				for key, property := range value.properties {
					// A key that only a trait left out declares says nothing here;
					// one that no trait declares is refused below.
					if own[key] {
						properties[key] = property
					}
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
				return unknownKey(m, name, key, declared)
			}
		}
	}
	return nil
}
