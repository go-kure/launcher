package kurel

import (
	"strings"
	"testing"
)

// A trait's mount at the directory of another mount, spelled otherwise, is
// refused, whether a trait or the component's author made the other one
// (go-kure/launcher#2131).
func TestTraitMount_OneDirectorySpelledTwoWays(t *testing.T) {
	volume := func(name, mount string) string {
		return "        - type: volume\n          properties: {name: " + name +
			", type: configMap, configMapName: settings, mountPath: " + mount + "}\n"
	}
	authored := strings.Replace(nothingBelowApp, "      traits:\n",
		"        volumes:\n          - {name: own, type: emptyDir, mountPath: /etc/app/}\n      traits:\n", 1)
	for name, app := range map[string]string{
		"two traits":             nothingBelowApp + volume("a", "/etc/app/") + volume("b", "/etc/app"),
		"the author and a trait": authored + volume("a", "/etc/app"),
		// A sidecar's own list is taken as written; a trait mounting into its
		// container afterwards is still held to it.
		"a sidecar and a trait": nothingBelowApp +
			"        - type: sidecar\n          properties: {name: side, image: ghcr.io/example/side:v1.0.0, volumeMounts: [{name: a, mountPath: /etc/app/}]}\n" +
			volume("a", "/data") + volume("b", "/etc/app, container: side"),
	} {
		t.Run(name, func(t *testing.T) {
			_, _, err := buildPVCDocsWithProfile(t, app, classlessProfile)
			for _, want := range []string{`mountPath "/etc/app" is already used`, `which mounts it as "/etc/app/"`} {
				if err == nil || !strings.Contains(err.Error(), want) {
					t.Errorf("err = %v, want it to contain %q", err, want)
				}
			}
		})
	}
}
