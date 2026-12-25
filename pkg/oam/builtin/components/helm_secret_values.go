package components

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"maps"
	"slices"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam"
)

// This file is secretValues, the sensitive part of a Helm values tree
// (go-kure/launcher#786): what the helm rule emits for it under delivery: flux,
// and what both deliveries share: the refusal of a nested global key, the
// shared-path refusal and the merge the helmtemplate renders with.
//
// No error raised here carries a value of secretValues, or the text of an
// encoding error that could repeat one: a path is named by its keys.

// helmSecretValuesTrait implements secretValues under delivery: flux. values is
// the component's authored values, still on the release, and secretValues the
// decoded property. With non-empty secretValues it returns the secret trait
// that emits a Secret named by name (helmValuesNamer), for the helmrelease to
// carry, and the valuesFrom entry naming it; absent or empty secretValues
// return a nil trait and no entry.
//
// The trait is the secret trait in the form no document can write
// (oam.Trait.SetLiteralSecretData), so the Secret follows the HelmRelease to a Flux namespace (it reads the Secret through
// valuesFrom), is the helmrelease component's object for pruning and
// replacement, and is refused by a policy that forbids explicit secrets with a
// violation naming the component.
//
// The values are serialized once, as the values ConfigMap's are
// (helmValuesConfigMap). Those exact bytes are stored in the Secret and hashed
// into its default name, so that name changes whenever the content does: the
// HelmRelease's spec changes with it, which makes Flux reconcile an edit of
// secretValues alone at once. The default name therefore carries ten hex digits
// of the content's digest, and so does the HelmRelease that names it; whoever
// can read either can test a guess of the whole secretValues tree against it.
// A name from the author or the Naming hook carries no hash: nobody can test a
// guess against it, and an edit of secretValues alone reaches the release as an
// edit of a values ConfigMap under such a name does (helmValuesConfigMap).
//
// A path set in both values and secretValues is refused (refuseSharedValuePath).
// Without that, which one wins would depend on the values mode: Flux merges
// valuesFrom in order and applies inline values last, so inline values would
// win where a values ConfigMap would lose.
func helmSecretValuesTrait(values any, secretValues map[string]any, name func(digest string) (string, error)) (*oam.Trait, map[string]any, error) {
	if len(secretValues) == 0 {
		return nil, nil, nil
	}
	secret, err := jsonObject(secretValues)
	if err != nil {
		return nil, nil, errors.Errorf("%s: %s is not representable as JSON", helmType, helmSecretValuesKey)
	}
	if len(secret) == 0 {
		return nil, nil, nil
	}
	// Values that do not encode as a JSON object are the helmrelease's to
	// refuse, with its own message; there is then nothing to compare.
	if plain, err := jsonObject(values); err == nil {
		if err := refuseSharedValuePath(helmType, plain, secret); err != nil {
			return nil, nil, err
		}
	}
	data, err := helmValuesYAML(secret)
	if err != nil {
		return nil, nil, errors.Errorf("%s: %s is not representable as YAML", helmType, helmSecretValuesKey)
	}
	sum := sha256.Sum256(data)
	// The resolver's messages name a name and a role, never a value.
	secretName, err := name(hex.EncodeToString(sum[:]))
	if err != nil {
		return nil, nil, errors.Wrapf(err, "%s: naming the values Secret", helmType)
	}

	entry := map[string]any{"kind": "Secret", "name": secretName, "valuesKey": helmValuesKey}
	// The values are not a property: a document cannot write them, and nothing
	// prints them. `keys` is empty because the trait declares none.
	trait := &oam.Trait{
		Type:       "secret",
		Properties: map[string]any{"name": secretName, "keys": []any{}},
	}
	trait.SetLiteralSecretData(map[string]any{helmValuesKey: string(data)})
	// The valuesFrom entry reads the Secret by this name, so it is the whole name.
	trait.SetObjectName(secretName)
	return trait, entry, nil
}

// jsonObject encodes v as JSON and decodes it into a map, numbers kept exact
// (json.Number). A nil v is a nil map. It fails when v does not encode, or
// encodes as anything but one JSON object; the error says only that, since an
// encoding error can repeat a value.
func jsonObject(v any) (map[string]any, error) {
	if v == nil {
		return nil, nil
	}
	encoded, err := json.Marshal(v)
	if err != nil {
		return nil, errors.New("not representable as JSON")
	}
	dec := json.NewDecoder(bytes.NewReader(encoded))
	dec.UseNumber()
	var m map[string]any
	if err := dec.Decode(&m); err != nil {
		return nil, errors.New("not a JSON object")
	}
	return m, nil
}

// helmGlobalKey is the values key Helm shares with every dependency of a chart
// (its common.GlobalKey).
const helmGlobalKey = "global"

// refuseNestedGlobal refuses a secretValues tree with a key named global below
// its top level (go-kure/launcher#794, item 9). Helm reads such a key as the
// globals of a dependency, and where their shape conflicts with the chart's
// own globals at a key, a table on one side and a plain value on the other, it
// drops the dependency's entry and prints it in a warning on the process's
// standard log: the build's under delivery: template, the Flux controller's
// under delivery: flux. The warning cannot be intercepted, and launcher does
// not read the chart, so it cannot tell a dependency from an ordinary key: the
// key is refused wherever it is, under either delivery. A top-level global is
// not printed and stays allowed.
//
// The tree is read as JSON, which is what a HelmRelease reads from the values
// Secret, so one rule holds for both deliveries; one that does not encode is
// refused as such. Only objects are searched: a dependency's values are an
// object, never a list element. The first such key in sorted key order is
// named by its path, the keys joined with dots and an empty key written "",
// never by a value. owner is the component type that prefixes the message.
func refuseNestedGlobal(owner string, secretValues map[string]any) error {
	tree, err := jsonObject(secretValues)
	if err != nil {
		return errors.Errorf("%s: %s is not representable as JSON", owner, helmSecretValuesKey)
	}
	if path, found := nestedGlobalPath(tree, true); found {
		return errors.Errorf("%s: %s: %s: a key named %s is allowed only at the top level, since Helm can print the value of one below it in a warning; set a sensitive global under the top-level %s, or set this key in values", owner, helmSecretValuesKey, path, helmGlobalKey, helmGlobalKey)
	}
	return nil
}

// nestedGlobalPath returns the path of the first key named global, in sorted
// key order, in an object below the top of tree (see refuseNestedGlobal), and
// whether there is one. top says tree is the top level, whose own global key is
// not one, though it is searched like any other object.
func nestedGlobalPath(tree map[string]any, top bool) (string, bool) {
	for _, k := range slices.Sorted(maps.Keys(tree)) {
		name := k
		if name == "" {
			name = `""`
		}
		if k == helmGlobalKey && !top {
			return name, true
		}
		sub, ok := tree[k].(map[string]any)
		if !ok {
			continue
		}
		if path, found := nestedGlobalPath(sub, false); found {
			return name + "." + path, true
		}
	}
	return "", false
}

// refuseSharedValuePath refuses a path set in both values and secretValues.
// Two objects at the same key are not a shared path: they are compared key by
// key, since a merge keeps both. Anything else at a key both trees have is: a
// scalar, a list or a null on either side would replace, or be replaced by,
// what the other side set. Only a map[string]any is read as an object, and a
// nil one is a null, as it is in the JSON a HelmRelease reads.
//
// The first shared path in sorted key order is named, by its keys joined with
// dots and never by a value; an empty key is written "". owner is the component
// type that prefixes the message.
func refuseSharedValuePath(owner string, values, secretValues map[string]any) error {
	if path, shared := sharedValuePath(values, secretValues); shared {
		return errors.Errorf("%s: %s is set in both values and %s; a path may be set in only one of them", owner, path, helmSecretValuesKey)
	}
	return nil
}

// sharedValuePath returns the first path, in sorted key order, that a and b
// both set (see refuseSharedValuePath), and whether there is one. The path
// alone cannot say so: a shared empty key is a path too.
func sharedValuePath(a, b map[string]any) (string, bool) {
	for _, k := range slices.Sorted(maps.Keys(b)) {
		av, ok := a[k]
		if !ok {
			continue
		}
		name := k
		if name == "" {
			name = `""`
		}
		am, aok := av.(map[string]any)
		bm, bok := b[k].(map[string]any)
		if !aok || !bok || am == nil || bm == nil {
			return name, true
		}
		if sub, shared := sharedValuePath(am, bm); shared {
			return name + "." + sub, true
		}
	}
	return "", false
}

// mergeSecretValues returns values with secretValues merged over it: the tree a
// chart is rendered with under delivery: template. Objects are merged key by
// key into new maps, so neither input is changed; every other value is carried
// over as it is, with its authored type. The two trees share no path
// (refuseSharedValuePath), so nothing is overwritten. With no secretValues it
// returns values itself.
func mergeSecretValues(values, secretValues map[string]any) map[string]any {
	if len(secretValues) == 0 {
		return values
	}
	merged := make(map[string]any, len(values)+len(secretValues))
	maps.Copy(merged, values)
	for k, sv := range secretValues {
		vm, vok := merged[k].(map[string]any)
		sm, sok := sv.(map[string]any)
		if vok && sok {
			merged[k] = mergeSecretValues(vm, sm)
			continue
		}
		merged[k] = sv
	}
	return merged
}
