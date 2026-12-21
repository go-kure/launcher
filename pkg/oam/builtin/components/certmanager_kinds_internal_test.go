package components

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	certv1 "github.com/cert-manager/cert-manager/pkg/apis/certmanager/v1"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	"sigs.k8s.io/yaml"
)

// certManagerModulePath is the module whose CRDs the tests below read:
// cert-manager's API types publish no field descriptions, and the module ships
// the CRDs its chart installs.
const certManagerModulePath = "github.com/cert-manager/cert-manager"

// certManagerKinds lists the kind components of that API with the CRD of the
// object each emits and the spec type it decodes into.
var certManagerKinds = []struct {
	component string
	crd       string
	typ       reflect.Type
}{
	{"issuer", "cert-manager.io_issuers.yaml", reflect.TypeFor[certv1.IssuerSpec]()},
	{"clusterissuer", "cert-manager.io_clusterissuers.yaml", reflect.TypeFor[certv1.IssuerSpec]()},
	{"certificate", "cert-manager.io_certificates.yaml", reflect.TypeFor[certv1.CertificateSpec]()},
}

// certManagerCRD is the path of one CRD of the linked module.
func certManagerCRD(t *testing.T, file string) string {
	t.Helper()
	return filepath.Join(linkedModuleDir(t, certManagerModulePath), "deploy", "crds", file)
}

// crdSpecProperties reads a CRD file that serves the one version named and
// returns the schema of every property under spec, keyed by json path with []
// for a list element and {} for a map value, and the paths the schema of their
// parent requires.
func crdSpecProperties(t *testing.T, file, version string) (map[string]apiextensionsv1.JSONSchemaProps, map[string]bool) {
	t.Helper()
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatalf("read the CRD: %v", err)
	}
	var crd apiextensionsv1.CustomResourceDefinition
	if err := yaml.Unmarshal(data, &crd); err != nil {
		t.Fatalf("decode the CRD %s: %v", file, err)
	}
	if len(crd.Spec.Versions) != 1 || crd.Spec.Versions[0].Name != version || crd.Spec.Versions[0].Schema == nil {
		t.Fatalf("%s does not serve exactly one schema-bearing %s version; update this test", file, version)
	}
	spec, ok := crd.Spec.Versions[0].Schema.OpenAPIV3Schema.Properties["spec"]
	if !ok {
		t.Fatalf("%s has no spec property", file)
	}
	return schemaProperties(spec)
}

// schemaProperties returns the schema of every property under spec, the
// schema of a CRD's spec, and the paths the schema of their parent requires,
// keyed as crdSpecProperties says.
func schemaProperties(spec apiextensionsv1.JSONSchemaProps) (map[string]apiextensionsv1.JSONSchemaProps, map[string]bool) {
	props, required := map[string]apiextensionsv1.JSONSchemaProps{}, map[string]bool{}
	var walk func(s apiextensionsv1.JSONSchemaProps, path string)
	walk = func(s apiextensionsv1.JSONSchemaProps, path string) {
		for name, prop := range s.Properties {
			child := name
			if path != "" {
				child = path + "." + name
			}
			props[child] = prop
			if slices.Contains(s.Required, name) {
				required[child] = true
			}
			walk(prop, child)
		}
		if s.Items != nil && s.Items.Schema != nil {
			walk(*s.Items.Schema, path+"[]")
		}
		if s.AdditionalProperties != nil && s.AdditionalProperties.Schema != nil {
			walk(*s.AdditionalProperties.Schema, path+"{}")
		}
	}
	walk(spec, "")
	return props, required
}

// crdRefusesZero says why the schema of one property refuses the zero value of
// the Go field that is written into it, "" when it does not: an empty string
// against an enumeration, a minimum length or a pattern, a 0 against a minimum
// or an enumeration. A struct's zero holds only what its own fields write, and
// a pointer's is a null the API server drops.
func crdRefusesZero(s apiextensionsv1.JSONSchemaProps, typ reflect.Type) string {
	var zero string
	switch typ.Kind() {
	case reflect.String:
		zero = `""`
		if s.MinLength != nil && *s.MinLength > 0 {
			return fmt.Sprintf("its minimum length is %d", *s.MinLength)
		}
		if s.Pattern != "" && !regexp.MustCompile(s.Pattern).MatchString("") {
			return "its pattern " + s.Pattern + " does not match the empty string"
		}
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64,
		reflect.Float32, reflect.Float64:
		zero = "0"
		if s.Minimum != nil && (*s.Minimum > 0 || *s.Minimum == 0 && s.ExclusiveMinimum) {
			return fmt.Sprintf("its minimum is %v", *s.Minimum)
		}
	default:
		return ""
	}
	if len(s.Enum) == 0 {
		return ""
	}
	for _, value := range s.Enum {
		if strings.TrimSpace(string(value.Raw)) == zero {
			return ""
		}
	}
	return "its enumeration does not hold " + zero
}

// TestCertManagerKinds_WrittenEmptyAccepted holds, on the CRDs of the linked
// module, the fields of cert-manager's own types that reach the API server
// empty with nobody having authored them. The kinds' required lists are
// generated from the same CRDs (TestKindComponents_RequiredIsGenerated), and
// follow what was authored: a required field under a struct the author left
// out is not asked for. Where the type writes that struct anyway, the field
// reaches the API server as its zero value, and so does every field the type
// writes that the API does not require. The test holds each of those to its
// schema: none may be refused empty, or the kind would emit an object the API
// server refuses for a field the author never wrote.
// TestKindComponents_GeneratedRequiredBothWays shows, for each required field
// under such a struct, the API server accepting the object without it.
func TestCertManagerKinds_WrittenEmptyAccepted(t *testing.T) {
	for _, kind := range certManagerKinds {
		t.Run(kind.component, func(t *testing.T) {
			props, required := crdSpecProperties(t, certManagerCRD(t, kind.crd), "v1")
			var empty []string
			fields := 0
			walkKindFields(kind.typ, func(f kindField) bool { return required[f.path] }, func(f kindField) {
				if !strings.HasPrefix(f.owner.PkgPath(), certManagerModulePath+"/") {
					return
				}
				fields++
				prop, ok := props[f.path]
				if !ok {
					t.Errorf("%s (%s.%s) is no property of the CRD; the paths are keyed wrongly", f.path, f.owner, f.field.Name)
					return
				}
				if !f.writtenUnauthored() || required[f.path] && !f.forced {
					return
				}
				empty = append(empty, f.path)
				if why := crdRefusesZero(prop, f.field.Type); why != "" {
					t.Errorf("%s is written empty where the author wrote nothing, and the API refuses that: %s; the kind must refuse the omission or fill the field", f.path, why)
				}
			})
			if fields == 0 {
				t.Fatalf("the walk found no field of %s", kind.typ)
			}
			if len(empty) == 0 {
				t.Fatalf("the walk found no field of %s written empty unauthored", kind.typ)
			}
			slices.Sort(empty)
			t.Logf("walked %d fields of cert-manager's types; written empty unauthored: %v", fields, empty)
		})
	}
}

// TestCrdRefusesZero: the zero of a string or a number is refused by a minimum
// length, a pattern, a minimum or an enumeration that excludes it, and by
// nothing else.
func TestCrdRefusesZero(t *testing.T) {
	one, oneF, zeroF := int64(1), float64(1), float64(0)
	str, num := reflect.TypeFor[string](), reflect.TypeFor[int32]()
	raw := func(values ...string) []apiextensionsv1.JSON {
		out := make([]apiextensionsv1.JSON, 0, len(values))
		for _, v := range values {
			out = append(out, apiextensionsv1.JSON{Raw: []byte(v)})
		}
		return out
	}
	for name, tc := range map[string]struct {
		schema  apiextensionsv1.JSONSchemaProps
		typ     reflect.Type
		refused bool
	}{
		"a free string":              {apiextensionsv1.JSONSchemaProps{}, str, false},
		"a minimum length":           {apiextensionsv1.JSONSchemaProps{MinLength: &one}, str, true},
		"a pattern that excludes it": {apiextensionsv1.JSONSchemaProps{Pattern: "^[a-z]+$"}, str, true},
		"a pattern that holds it":    {apiextensionsv1.JSONSchemaProps{Pattern: "^$|^[a-z]+$"}, str, false},
		"an enumeration without it":  {apiextensionsv1.JSONSchemaProps{Enum: raw(`"DER"`, `"CombinedPEM"`)}, str, true},
		"an enumeration with it":     {apiextensionsv1.JSONSchemaProps{Enum: raw(`"A"`, `""`)}, str, false},
		"a free number":              {apiextensionsv1.JSONSchemaProps{}, num, false},
		"a minimum above it":         {apiextensionsv1.JSONSchemaProps{Minimum: &oneF}, num, true},
		"a minimum at it":            {apiextensionsv1.JSONSchemaProps{Minimum: &zeroF}, num, false},
		"an exclusive minimum at it": {apiextensionsv1.JSONSchemaProps{Minimum: &zeroF, ExclusiveMinimum: true}, num, true},
		"a number's enumeration":     {apiextensionsv1.JSONSchemaProps{Enum: raw("1", "2")}, num, true},
		"a struct":                   {apiextensionsv1.JSONSchemaProps{MinLength: &one}, reflect.TypeFor[struct{}](), false},
	} {
		t.Run(name, func(t *testing.T) {
			if why := crdRefusesZero(tc.schema, tc.typ); (why != "") != tc.refused {
				t.Errorf("crdRefusesZero = %q, want refused = %v", why, tc.refused)
			}
		})
	}
}

// TestCertManagerKinds_NoDefaultedZeros is TestPolicyFreeKinds_NoDefaultedZeros
// for the kinds of cert-manager's API, whose types publish no field
// description to read a default from: no field these kinds decode may be a
// number, a boolean or a string that is omitted when zero and that the CRD defaults to
// something else, unless the kind lists it with that default in its
// defaulted-zero list (policyFreeKind.defaultedZeros): the two issuer kinds list
// issuerDefaultedZeros, the certificate kind sets none.
//
// This test checks the CRD's defaults only. A default the controller applies
// when it reads the object (a key size, a rotation policy) is outside it: the
// controller reads the same Go type, in which an authored 0 and none are one
// value, so an authored 0 there takes the controller's default whatever
// launcher writes.
//
// At v1.22.0 the Certificate CRD holds no default and the two issuer CRDs five,
// all strings.
func TestCertManagerKinds_NoDefaultedZeros(t *testing.T) {
	for _, kind := range certManagerKinds {
		t.Run(kind.component, func(t *testing.T) {
			file := certManagerCRD(t, kind.crd)
			// Vacuity guards: both walks reach depth.
			props, _ := crdSpecProperties(t, file, "v1")
			omitted := omitemptyScalarPaths(kind.typ)
			deep := map[string]string{
				"issuer":        "acme.solvers[].http01.ingress.podTemplate.spec.securityContext.runAsNonRoot",
				"clusterissuer": "acme.solvers[].http01.ingress.podTemplate.spec.securityContext.runAsNonRoot",
				"certificate":   "privateKey.size",
			}[kind.component]
			if _, ok := props[deep]; !ok {
				t.Fatalf("the CRD walk did not reach %s; it found %d properties", deep, len(props))
			}
			reached := map[string]string{
				"issuer":        "acme.skipTLSVerify",
				"clusterissuer": "acme.skipTLSVerify",
				"certificate":   "privateKey.size",
			}[kind.component]
			if !omitted[reached] {
				t.Fatalf("the reflection walk did not reach %s; it found %v", reached, slices.Sorted(maps.Keys(omitted)))
			}
			if kind.component != "certificate" {
				const group = "acme.solvers[].http01.gatewayHTTPRoute.parentRefs[].group"
				if def := crdSpecScalarDefaults(t, file, "string")[group]; def != `"gateway.networking.k8s.io"` {
					t.Fatalf("%s has the default %s, want \"gateway.networking.k8s.io\"; the CRD's defaults are not being read", group, def)
				}
			}
			listed := map[string]string{}
			if kind.component != "certificate" {
				listed = issuerDefaultedZeros.fields
			}
			for path, def := range crdSpecScalarDefaults(t, file, "integer", "number", "boolean", "string") {
				if omitted[path] && !crdDefaultIsZero(def) && listed[path] != def {
					t.Errorf("%s is omitted when zero and defaults to %s: an authored zero would be replaced; the kind needs the field in its defaulted-zero list (policyFreeKind.defaultedZeros) with that default", path, def)
				}
			}
			for path := range listed {
				if _, ok := crdSpecScalarDefaults(t, file, "string")[path]; !ok {
					t.Errorf("%s is in the defaulted-zero list, and the CRD gives it no default", path)
				}
			}
		})
	}
}
