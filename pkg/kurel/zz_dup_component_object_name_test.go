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

// noObjectNameTypes are the registered component types that take no
// `objectName`, each with the reason: the type generates no single object named
// after the component. Every other registered type is a kind component and
// declares its object (oam.ComponentObjectProvider).
var noObjectNameTypes = map[string]string{
	"helmtemplate": "renders a chart's objects under the names the chart gives them",
	"manifests":    "emits the authored objects under the names they carry",
	"crd":          "emits the authored CustomResourceDefinitions under the names they carry",
	"passthrough":  "emits one authored object of any kind, which the handler cannot declare",
}
