package kurel

import (
	"maps"
	"strings"
	"testing"
)

// TestVolsyncRestore_DocumentRefusals: a document that authors the volsync
// trait's `restore` is refused, before anything is built, for a key the trait
// does not have (naming the keys it has) and for a restore with no capacity.
func TestVolsyncRestore_DocumentRefusals(t *testing.T) {
	trait := traitLabelFixtures["volsync"]
	for name, tc := range map[string]struct {
		restore map[string]any
		want    string
	}{
		"mistyped key":             {map[string]any{"capacity": "10Gi", "restoreAsof": "2026-12-01T03:00:00Z"}, `properties.restore: unsupported field "restoreAsof" (allowed: accessModes, capacity, name, previous, restoreAsOf, storageClassName, trigger, volumeSnapshotClassName)`},
		"no capacity":              {map[string]any{}, `properties.restore: "capacity" is required`},
		"no copy method to choose": {map[string]any{"capacity": "10Gi", "copyMethod": "Direct"}, `properties.restore: unsupported field "copyMethod"`},
		"the reason for it":        {map[string]any{"capacity": "10Gi", "copyMethod": "Direct"}, "; restore is always a Snapshot because VolSync's volume populator fills a claim only from a VolumeSnapshot; write a replicationdestination component for any other copy method"},
		"the reason for a null":    {map[string]any{"capacity": "10Gi", "copyMethod": nil}, "; restore is always a Snapshot because VolSync's volume populator fills a claim only from a VolumeSnapshot"},
	} {
		t.Run(name, func(t *testing.T) {
			props := maps.Clone(trait.props)
			props["restore"] = tc.restore
			_, err := renderLabelInvariantErr(t, labelInvariantApp("web", trait.host, trait.hostProps, "volsync", props))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want one containing %q", err, tc.want)
			}
		})
	}
}
