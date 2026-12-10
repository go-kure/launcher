package kurel

import (
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
)

// go-kure/launcher#1958: what a refusal shows, and what a decode drops or caps.

// edgeApp is an application of one component named name, of type typ, with
// properties, an indented block.
func edgeApp(name, typ, properties string) string {
	return `apiVersion: launcher.gokure.dev/v1alpha1
kind: Application
metadata: {name: shop, namespace: default}
spec:
  components:
    - name: ` + name + `
      type: ` + typ + `
      properties:
` + properties
}

// edgeBuildErr runs appYAML through kurel's builtin transformer and its
// generation, and returns the first refusal.
func edgeBuildErr(t *testing.T, appYAML string) error {
	t.Helper()
	transformer := newBuiltinTransformer()
	app, err := oam.ParseWithExtraTypes([]byte(appYAML), nil, transformer.LowerableTypes())
	if err != nil {
		return err
	}
	validated, err := transformer.ValidateAuthoredProperties(app)
	if err != nil {
		return err
	}
	cluster, err := transformer.Transform(validated, oam.TransformContext{Domain: kurelDomain})
	if err != nil {
		return err
	}
	_, err = oam.GenerateApplications(cluster)
	return err
}

// TestRefusalEdges_EnumShowsNoUnreadableValue: a value outside a fixed set is
// written into the refusal only where it is readable.
func TestRefusalEdges_EnumShowsNoUnreadableValue(t *testing.T) {
	app := func(value string) string {
		return edgeApp("app-role", "cnpg-databaserole", `        cluster: {name: db}
        name: app
        ensure: `+value+"\n")
	}
	err := edgeBuildErr(t, app(`"https://user:EXAMPLE@example.test/"`))
	if err == nil || !strings.Contains(err.Error(), "properties.ensure: value [a value that could not be shown] not in allowed set [present absent]") {
		t.Fatalf("got %v, want the enum refusal without the value", err)
	}
	if strings.Contains(err.Error(), "EXAMPLE") {
		t.Errorf("the refusal carries the value: %v", err)
	}
	err = edgeBuildErr(t, app("maybe"))
	if err == nil || !strings.Contains(err.Error(), "properties.ensure: value maybe not in allowed set [present absent]") {
		t.Fatalf("got %v, want the readable value named", err)
	}
}

// TestRefusalEdges_QuantityBeyondInt64: a quantity above the signed 64-bit
// range is refused with its property named, and not capped or passed on.
func TestRefusalEdges_QuantityBeyondInt64(t *testing.T) {
	claim := func(size string) string {
		return edgeApp("data", "persistentvolumeclaim", "        size: "+size+"\n")
	}
	web := func(extra string) string {
		return edgeApp("web", "webservice", "        image: ghcr.io/example/web:v1.0.0\n        port: 8080\n"+extra)
	}
	for _, tc := range []struct{ name, app, want string }{
		{"claim, binary suffix", claim("16Ei"), "size"},
		{"claim, decimal suffix", claim("10E"), "size"},
		{"claim, plain number", claim(`"9223372036854775808"`), "size"},
		{"container resources", web("        resources: {limits: {memory: 16Ei}}\n"), "memory"},
		{"emptyDir sizeLimit", web("        volumes: [{name: tmp, type: emptyDir, mountPath: /tmp, sizeLimit: 16Ei}]\n"), "sizeLimit"},
		{"claim volume", web("        volumes: [{name: data, type: pvc, mountPath: /data, size: 16Ei}]\n"), "PVC"},
		{"cnpg-cluster storage", edgeApp("pg", "cnpg-cluster", "        instances: 1\n        storage: {size: 16Ei}\n"), "storage.size"},
		{"postgresql storageSize", edgeApp("pg", "postgresql", "        storageSize: 16Ei\n"), "storageSize"},
		{"downward API divisor", web("        env: [{name: MEM, valueFrom: {resourceFieldRef: {resource: limits.memory, divisor: 16Ei}}}]\n"), "divisor"},
		{"a kind's own quantity field", edgeApp("web", "garage-bucket", "        clusterRef: {name: garage}\n        quotas: {maxSize: 16Ei}\n"), "quotas.maxSize"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := edgeBuildErr(t, tc.app)
			if err == nil || !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), "outside the signed 64-bit range") {
				t.Fatalf("got %v, want the range refusal naming %q", err, tc.want)
			}
		})
	}
	// A page size the parser keeps passed the whole-byte check: its integer
	// forms overflow.
	huge := "hugepages-18446744073709551617"
	err := edgeBuildErr(t, web("        resources: {requests: {memory: 1Gi, "+huge+": 1}, limits: {"+huge+": 1}}\n"))
	if err == nil || !strings.Contains(err.Error(), huge+": invalid hugepage resource name") {
		t.Errorf("got %v, want the page size refused", err)
	}
	if err := edgeBuildErr(t, claim(`"9223372036854775807"`)); err != nil {
		t.Errorf("the largest quantity is refused: %v", err)
	}
}

// TestRefusalEdges_QuantityBeforeDecode: the upstream decoder rounds a quantity
// as it reads it, which a very negative exponent stalls, so the range walk runs
// before it (go-kure/launcher#1967).
func TestRefusalEdges_QuantityBeforeDecode(t *testing.T) {
	err := edgeBuildErr(t, edgeApp("web", "garage-bucket",
		"        clusterRef: {name: garage}\n        quotas: {maxSize: \"1e-2147483647\"}\n"))
	if err == nil || !strings.Contains(err.Error(), "quotas.maxSize: quantity has a decimal exponent beyond 1000") {
		t.Fatalf("got %v, want the exponent refused at quotas.maxSize", err)
	}
}

// TestRefusalEdges_HugePageSize: a hugepages name whose page size is not a
// positive whole number of bytes within int64 is refused where a typed resource
// block or a resourceFieldRef names it, as in a container's resources
// (go-kure/launcher#1967).
func TestRefusalEdges_HugePageSize(t *testing.T) {
	cluster := func(name string) string {
		return edgeApp("pg", "cnpg-cluster", `        instances: 1
        storage: {size: 1Gi}
        resources:
          requests: {memory: 1Gi, `+name+`: "1"}
          limits: {`+name+`: "1"}
`)
	}
	web := func(resource string) string {
		return edgeApp("web", "webservice", `        image: ghcr.io/example/web:v1.0.0
        port: 8080
        env:
          - name: PAGES
            valueFrom: {resourceFieldRef: {resource: `+resource+`}}
`)
	}
	for _, name := range []string{"hugepages-16Ei", "hugepages-0", "hugepages-foo"} {
		err := edgeBuildErr(t, cluster(name))
		if err == nil || !strings.Contains(err.Error(), "resources.requests."+name+": invalid hugepage resource name") {
			t.Errorf("cnpg-cluster %s: got %v, want the page size refused", name, err)
		}
		for _, side := range []string{"requests.", "limits."} {
			err = edgeBuildErr(t, web(side+name))
			if err == nil || !strings.Contains(err.Error(), "resourceFieldRef.resource: "+name+": invalid hugepage resource name") {
				t.Errorf("resourceFieldRef %s%s: got %v, want the page size refused", side, name, err)
			}
		}
	}
	if err := edgeBuildErr(t, web("limits.hugepages-2Mi")); err != nil {
		t.Errorf("a valid page size is refused: %v", err)
	}
}

// TestRefusalEdges_EmptyKeyInSelfDecodedType: an empty key inside a type that
// decodes itself is an unknown field like any other.
func TestRefusalEdges_EmptyKeyInSelfDecodedType(t *testing.T) {
	err := edgeBuildErr(t, edgeApp("app-key", "garage-key", `        clusterRef: {name: garage}
        bucketPermissions:
          - bucketRef: {name: app, "": dropped}
            read: true
`))
	if err == nil || !strings.Contains(err.Error(), `unknown field bucketPermissions[0].bucketRef.""`) {
		t.Fatalf("got %v, want the empty key refused by its path", err)
	}
}
