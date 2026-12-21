package kurel

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"slices"
	"testing"

	"github.com/go-kure/kure/pkg/stack"
)

// ociObjectsOf returns the objects the applications of bundle generate, each as
// "<kind>/<name>", in order.
func ociObjectsOf(t *testing.T, bundle *stack.Bundle) []string {
	t.Helper()
	var out []string
	for _, a := range bundle.Applications {
		objs, err := a.Config.Generate(a)
		if err != nil {
			t.Fatalf("Generate %s: %v", a.Name, err)
		}
		for _, o := range objs {
			out = append(out, (*o).GetObjectKind().GroupVersionKind().Kind+"/"+(*o).GetName())
		}
	}
	return out
}

// ociSharedSourceName is the name of the source two oci components share, for
// the given effective interval as time.Duration prints it.
func ociSharedSourceName(interval string) string {
	identity := `oci-artifact:{"url":"oci://registry.example.com/org/platform","version":"1.4.0","interval":"` + interval + `"}`
	sum := sha256.Sum256([]byte(identity))
	return "shop-source-" + hex.EncodeToString(sum[:])[:10]
}

// ociSourcesAndRefs returns the interval of every OCIRepository in docs, keyed
// by name, and every Kustomization's source reference as
// "Kustomization/<name>-><kind>/<name>", sorted.
func ociSourcesAndRefs(docs []map[string]any) (map[string]string, []string) {
	sources := map[string]string{}
	var refs []string
	for _, d := range docs {
		md, _ := d["metadata"].(map[string]any)
		spec, _ := d["spec"].(map[string]any)
		switch d["kind"] {
		case "OCIRepository":
			sources[fmt.Sprint(md["name"])] = fmt.Sprint(spec["interval"])
		case "Kustomization":
			ref, _ := spec["sourceRef"].(map[string]any)
			refs = append(refs, fmt.Sprintf("Kustomization/%v->%v/%v", md["name"], ref["kind"], ref["name"]))
		}
	}
	slices.Sort(refs)
	return sources, refs
}
