package kurel

import (
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// traited is shopPackage with one trait on its component.
func traited(trait, properties string) string {
	return strings.Replace(shopPackage, "        port: 8080\n",
		"        port: 8080\n      traits:\n        - type: "+trait+"@v1\n          properties: "+properties+"\n", 1)
}

func classes(entries ...string) string {
	if len(entries) == 0 {
		return profileWith("  networkPolicies: unenforced\n")
	}
	return profileWith("  networkPolicies: unenforced\n  classes:\n" + strings.Join(entries, ""))
}

// classEntry is one entry of spec.classes with what a text tells to state.
func classEntry(name, typ string, lines ...string) string {
	entry := "    - name: " + name + "\n      type: " + typ + "\n"
	for _, line := range lines {
		entry += "      " + line + "\n"
	}
	return entry
}

// Every text that tells the reader to add a class is followed as it is written,
// and the package then builds. A new text of that kind needs a row here.
func TestPrintedClassRepairs_Work(t *testing.T) {
	const (
		ingress = "networking.k8s.io/v1/IngressClass"
		issuer  = "cert-manager.io/v1/ClusterIssuer"
		store   = "external-secrets.io/v1/ClusterSecretStore"
		storage = "storage.k8s.io/v1/StorageClass"
	)
	zoned := classEntry("letsencrypt", issuer, "default: true", "serves: [internal]", "zones: [a.example.com]")
	nginx := func(lines ...string) string {
		return classEntry("nginx", ingress, append([]string{"controller: ingress-nginx", "default: true", "serves: [internal]"}, lines...)...)
	}

	for name, tc := range map[string]struct {
		// pkg is the package.yaml; empty is the hello-web example.
		pkg           string
		set           string
		says          string
		before, after string
	}{
		"no route class serves the alias": {
			set:    "exposure=public",
			says:   "add a Gateway or IngressClass class with serves: [public]",
			before: classes(),
			after:  classes(classEntry("traefik", ingress, "serves: [public]")),
		},
		"no storage class serves the alias": {
			pkg:    traited("pvc", "{name: data, size: 1Gi, mountPath: /data, class: shared}"),
			says:   "add a StorageClass class with serves: [shared]",
			before: classes(),
			after:  classes(classEntry("nfs", storage, "serves: [shared]")),
		},
		"no class to expose on": {
			pkg:    traited("expose", "{hostnames: [shop.example.com]}"),
			says:   "a default " + ingress,
			before: classes(),
			after:  classes(classEntry("traefik", ingress, "default: true")),
		},
		"no class for an ingress": {
			pkg:    traited("ingress", "{rules: [{host: shop.example.com, paths: [{path: /}]}]}"),
			says:   "a default " + ingress,
			before: classes(),
			after:  classes(classEntry("traefik", ingress, "default: true")),
		},
		"no issuer for a certificate": {
			pkg:    traited("certificate", "{name: tls, dnsNames: [shop.example.com]}"),
			says:   "a default " + issuer,
			before: classes(),
			after:  classes(classEntry("letsencrypt", issuer, "default: true")),
		},
		"no store for an external secret": {
			pkg:    traited("external-secret", "{secretName: db, data: [{secretKey: token, remoteRef: {key: db}}]}"),
			says:   "add a ClusterSecretStore class with `default: true`",
			before: classes(),
			after:  classes(classEntry("vault", store, "default: true")),
		},
		"no store for a secret with a remote key": {
			pkg:    traited("secret", "{name: db, keys: [{key: token, env: TOKEN}]}"),
			set:    "secrets.db.remoteKey=db/password",
			says:   "add a ClusterSecretStore class with `default: true`",
			before: classes(),
			after:  classes(classEntry("vault", store, "default: true")),
		},
		"a domain outside the issuer's zones": {
			says:   "name the new wildcard in its `preferred`",
			before: classes(nginx(`hostnames: ["*.outside.test", app.a.example.com]`), zoned),
			after: classes(nginx(`hostnames: ["*.outside.test", app.a.example.com, "*.a.example.com"]`,
				`preferred: "*.a.example.com"`), zoned),
		},
	} {
		t.Run(name, func(t *testing.T) {
			files := map[string]string{"before.yaml": tc.before, "after.yaml": tc.after}
			if tc.pkg != "" {
				files["pkg/package.yaml"] = tc.pkg
			}
			dir := writeFiles(t, files)
			args := func(profile string) []string {
				target := helloWeb
				if tc.pkg != "" {
					target = filepath.Join(dir, "pkg")
				}
				args := []string{"build", target, "--profile", filepath.Join(dir, profile)}
				if tc.set != "" {
					args = append(args, "--set", tc.set)
				}
				return args
			}
			if got := printed(t, args("before.yaml")...); !strings.Contains(got, tc.says) {
				t.Errorf("stderr lacks %q:\n%s", tc.says, got)
			}
			if _, stderr, err := run(t, args("after.yaml")...); err != nil {
				t.Errorf("the repaired build fails: %v\n%s", err, stderr)
			}
		})
	}
}

// The lines of the library that tell the reader to add a class, by file. A line
// more is a text the table above has to try.
func TestClassRepairTexts_AreTried(t *testing.T) {
	says := regexp.MustCompile(`list the cluster's|give the Cluster Profile|add a (%s|[A-Z][A-Za-z]+|Gateway or IngressClass) class|add a " \+ kind|add a store|classrepair\.AddDefault`)
	found := map[string]int{}
	err := fs.WalkDir(os.DirFS("../.."), ".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		content, err := os.ReadFile(filepath.Join("../..", path))
		if err != nil {
			return err
		}
		for line := range strings.Lines(string(content)) {
			if says.MatchString(line) && !strings.HasPrefix(strings.TrimSpace(line), "//") {
				found[path]++
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]int{
		"internal/classrepair/classrepair.go": 1,
		"oam/class.go":                        4,
		"oam/builtin/traits/certificate.go":   1,
		"oam/builtin/traits/expose_rule.go":   1,
		"oam/builtin/traits/secret.go":        3,
		// Not reached by a build: the class of its store is refused before.
		"oam/builtin/traits/external_secret.go": 1,
		// What describe prints, which already asks for a default class.
		"kurel/describe.go": 1,
	}
	if !maps.Equal(found, want) {
		t.Errorf("lines that tell to add a class = %v, want %v", found, want)
	}
}
