package kurel

import (
	"strings"
	"testing"
)

// A value outside the fixed set of a kind's property is refused by the build,
// with the property named (go-kure/launcher#1945).
func TestBuildCommand_ValueOutsideAKindsFixedSetNamesTheProperty(t *testing.T) {
	app := func(strategy string) string {
		return `apiVersion: launcher.gokure.dev/v1alpha1
kind: Application
metadata:
  name: shop
  namespace: default
spec:
  components:
    - name: api
      type: deployment
      properties:
        selector:
          matchLabels:
            app: api
        strategy:
          type: ` + strategy + `
        template:
          metadata:
            labels:
              app: api
          spec:
            containers:
              - name: api
                image: ghcr.io/example/api:v1.0.0
`
	}
	if _, out, err := buildDocs(t, app("Recreate")); err != nil {
		t.Fatalf("a listed value must build: %v\n%s", err, out)
	}
	_, out, err := buildDocs(t, app("BlueGreen"))
	if err == nil {
		t.Fatalf("build succeeded, want an error\noutput:\n%s", out)
	}
	if want := `properties.strategy.type: value BlueGreen not in allowed set`; !strings.Contains(err.Error(), want) {
		t.Errorf("error = %q, want to contain %q", err, want)
	}
}

// The same holds for a fixed set one level inside an open object
// (go-kure/launcher#1948), and the object's other keys still build.
func TestBuildCommand_ValueOutsideANestedFixedSetNamesTheProperty(t *testing.T) {
	app := func(algorithm string) string {
		return `apiVersion: launcher.gokure.dev/v1alpha1
kind: Application
metadata:
  name: shop
  namespace: default
spec:
  components:
    - name: api-tls
      type: certificate
      properties:
        secretName: api-tls
        dnsNames: [api.example.com]
        issuerRef:
          name: ca
        privateKey:
          algorithm: ` + algorithm + `
          size: 4096
`
	}
	if _, out, err := buildDocs(t, app("RSA")); err != nil {
		t.Fatalf("a listed value must build: %v\n%s", err, out)
	}
	_, out, err := buildDocs(t, app("DSA"))
	if err == nil {
		t.Fatalf("build succeeded, want an error\noutput:\n%s", out)
	}
	if want := `properties.privateKey.algorithm: value DSA not in allowed set`; !strings.Contains(err.Error(), want) {
		t.Errorf("error = %q, want to contain %q", err, want)
	}
}
