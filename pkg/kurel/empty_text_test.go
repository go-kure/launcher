package kurel_test

import (
	"context"
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/kurel"
)

// TestLoadRefusesEmptyText holds that an optional text a Package writes as "" is refused, not
// read as not written (go-kure/launcher#2131).
func TestLoadRefusesEmptyText(t *testing.T) {
	const id = "    - id: web\n"
	cases := map[string]struct{ body, want string }{
		"component name": {
			strings.Replace(packageBody, id, id+"      name: \"\"\n", 1),
			"spec.components[0].name: is empty",
		},
		"component when": {
			strings.Replace(packageBody, id, id+"      when: \"\"\n", 1),
			"spec.components[0].when: is empty",
		},
		"trait when": {
			packageBody + "      traits:\n        - {type: configmap@v1, when: \"\"}\n",
			"spec.components[0].traits[0].when: is empty",
		},
		"example name": {
			packageBody + "  examples:\n    e: {profile: c.yaml, name: \"\"}\n",
			"spec.examples.e.name: is empty",
		},
	}
	profile := "apiVersion: launcher.gokure.dev/v1alpha1\nkind: ClusterProfile\nmetadata: {name: kind}\n"
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			files := map[string]string{"p.yaml": packageHead + c.body}
			// a package holds a profile only where an example names it
			if strings.Contains(c.body, "c.yaml") {
				files["c.yaml"] = profile
			}
			_, err := kurel.Load(context.Background(), mapFS(files))
			want := c.want + ": give it a value or leave the key out"
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("Load: err = %v, want one that holds %q", err, want)
			}
		})
	}
}
