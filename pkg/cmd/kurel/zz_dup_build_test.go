package kurel

import (
	"sort"

	"github.com/go-kure/launcher/pkg/oam"
)

func sortedSchemaKeys(m map[string]oam.PropertySchema) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
