package components

import (
	"encoding/json"
	"strings"

	vmv1alpha1 "github.com/go-kure/kure/pkg/kubernetes/victoriametrics/api/v1alpha1"

	"github.com/go-kure/launcher/pkg/errors"
)

// vmDistributedMerge is the settings of one zone as the VictoriaMetrics operator
// builds them: the common settings with %ZONE% replaced by the zone's name, then
// the zone's own merged over them (operator v0.76.0 internal/podutil
// MergeSpecs, which calls build.MergeDeep). The replacement is made on the JSON
// text of the common settings, as the operator makes it, so a zone name that
// holds JSON is read as the operator reads it (the build refuses such a name
// before it gets here, refuseUnreadableRendering); the zone's own settings are
// never rendered. The merge keeps an object key by key and replaces every other value
// whole. The merged JSON is then decoded into the struct the common settings were
// rendered into, so a list merges element by element: element i of a zone's list
// keeps each field it leaves out from element i of the common list, and the common
// elements past the end of a non-empty zone list are dropped. The zone's settings
// are marshalled before the merge, so a field the zone leaves unset or empty (a
// list included) is absent, and keeps the common value, only where its type has
// omitempty; a field without it is written as null, empty or zero and replaces the
// common value. A nil common or zone is an empty one.
//
// The result is the spec the operator builds the zone's object from, so it is
// the one the policy holds for what the document leaves unset.
func vmDistributedMerge[T any](common, zone *T, name string) (*T, error) {
	merged := new(T)
	if common != nil {
		text, err := json.Marshal(common)
		if err != nil {
			return nil, errors.Wrap(err, "the common settings")
		}
		rendered := strings.ReplaceAll(string(text), vmv1alpha1.ZonePlaceholder, name)
		if err := json.Unmarshal([]byte(rendered), merged); err != nil {
			return nil, errors.New("the zone name cannot be written into the common settings in place of " + vmv1alpha1.ZonePlaceholder + ": the operator cannot build the zone")
		}
	}
	if zone == nil {
		return merged, nil
	}
	var base, override map[string]any
	if err := vmDistributedMap(merged, &base); err != nil {
		return nil, err
	}
	if err := vmDistributedMap(zone, &override); err != nil {
		return nil, err
	}
	vmMergeMaps(base, override)
	raw, err := json.Marshal(base)
	if err != nil {
		return nil, errors.Wrap(err, "the merged settings")
	}
	// Into the struct the common settings were rendered into, as the operator
	// does (build/build.go:383): encoding/json decodes a list element into the
	// element already there, so a key the zone's element leaves out keeps the value
	// the common element had.
	if err := json.Unmarshal(raw, merged); err != nil {
		return nil, errors.Wrap(err, "the merged settings")
	}
	return merged, nil
}

// vmDistributedMap decodes the JSON a value marshals to into a map.
func vmDistributedMap(v any, into *map[string]any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return errors.Wrap(err, "the settings")
	}
	return errors.Wrap(json.Unmarshal(raw, into), "the settings")
}

// vmMergeMaps merges override into base as the operator does
// (build.mergeMapsRecursive): where both hold an object under a key, the
// objects are merged; any other value of override replaces the one of base.
func vmMergeMaps(base, override map[string]any) {
	for key, value := range override {
		if baseNested, ok := base[key].(map[string]any); ok {
			if overrideNested, ok := value.(map[string]any); ok {
				vmMergeMaps(baseNested, overrideNested)
				continue
			}
		}
		base[key] = value
	}
}
