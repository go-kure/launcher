package kurel

import (
	"slices"
	"strings"
)

// docsOfKind returns the names of the emitted objects of kind.
func docsOfKind(docs []map[string]any, kind string, group string) []string {
	var names []string
	for _, doc := range docs {
		apiVersion, _ := doc["apiVersion"].(string)
		docGroup := ""
		if g, _, versioned := strings.Cut(apiVersion, "/"); versioned {
			docGroup = g
		}
		if doc["kind"] != kind || docGroup != group {
			continue
		}
		meta, _ := doc["metadata"].(map[string]any)
		name, _ := meta["name"].(string)
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}
