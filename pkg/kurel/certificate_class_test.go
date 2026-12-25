package kurel

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
)

// These tests pin how the `certificate` trait takes its issuer from the Cluster
// Profile's ClusterIssuer classes (go-kure/launcher#2074).

// issuerProfile serves both aliases and has a default issuer.
const issuerProfile = classProfileHead + `  classes:
    - {name: office-ca, type: cert-manager.io/v1/ClusterIssuer, default: true, serves: [internal]}
    - {name: letsencrypt, type: cert-manager.io/v1/ClusterIssuer, serves: [public]}
`

// defaultIssuerProfile has a default issuer that serves no alias.
const defaultIssuerProfile = classProfileHead + `  classes:
    - {name: office-ca, type: cert-manager.io/v1/ClusterIssuer, default: true}
`

// noDefaultIssuerProfile has an issuer that serves public, and no default.
const noDefaultIssuerProfile = classProfileHead + `  classes:
    - {name: letsencrypt, type: cert-manager.io/v1/ClusterIssuer, serves: [public]}
`

// A build of a document keeps the type of the refusal for a class the profile
// does not give (go-kure/launcher#2139).
func TestClass_BuildRefusalForAMissingClass(t *testing.T) {
	_, _, err := buildPVCDocsWithProfile(t, certificateApp(", class: public"), defaultIssuerProfile)
	var missing *oam.MissingClassError
	if !errors.Is(err, oam.ErrMissingClass) || !errors.As(err, &missing) || missing.Name != "public" {
		t.Errorf("err = %v, want an *oam.MissingClassError for %q", err, "public")
	}
}

// prodIssuerClasses is one default issuer, letsencrypt-prod, which serves
// public, for the tests of other subjects whose documents hold a certificate or
// an expose trait.
func prodIssuerClasses() []oam.ClusterClass {
	return []oam.ClusterClass{{Name: "letsencrypt-prod", Type: "cert-manager.io/v1/ClusterIssuer", Default: true, Serves: []string{"public"}}}
}

func certificateApp(props string) string {
	return classApp("        - type: certificate\n          properties: {name: tls, dnsNames: [app.example.com]" + props + "}\n")
}

// certificateSpec builds app and returns the spec of its one Certificate, with
// the warnings the build wrote.
func certificateSpec(t *testing.T, app, profile string) (map[string]any, string) {
	t.Helper()
	docs, warnings, err := buildPVCDocsWithProfile(t, app, profile)
	if err != nil {
		t.Fatalf("build: %v\n%s", err, warnings)
	}
	for _, d := range docs {
		if d["kind"] == "Certificate" {
			return d["spec"].(map[string]any), warnings
		}
	}
	t.Fatalf("no Certificate among %d documents", len(docs))
	return nil, ""
}

func TestClass_CertificateTraitResolution(t *testing.T) {
	cases := []struct {
		name    string
		props   string
		profile string
		issuer  string
		warn    string
	}{
		{name: "public served", props: ", class: public", profile: issuerProfile, issuer: "letsencrypt"},
		{name: "internal served", props: ", class: internal", profile: issuerProfile, issuer: "office-ca"},
		{name: "internal not served", props: ", class: internal", profile: defaultIssuerProfile, issuer: "office-ca", warn: `"internal"`},
		{name: "unwritten", profile: issuerProfile, issuer: "office-ca"},
		{name: "null", props: ", class: null", profile: issuerProfile, issuer: "office-ca"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			spec, warnings := certificateSpec(t, certificateApp(tc.props), tc.profile)
			ref, _ := spec["issuerRef"].(map[string]any)
			if ref["name"] != tc.issuer || ref["kind"] != "ClusterIssuer" {
				t.Errorf("issuerRef = %v, want the ClusterIssuer %q", ref, tc.issuer)
			}
			switch {
			case tc.warn == "" && warnings != "":
				t.Errorf("unexpected warning: %s", warnings)
			case tc.warn != "" && !strings.Contains(warnings, tc.warn):
				t.Errorf("warnings %q do not name %s", warnings, tc.warn)
			}
		})
	}
}

func TestClass_CertificateTraitRefusals(t *testing.T) {
	const noIssuer = "no ClusterIssuer to sign the certificate"
	cases := []struct {
		name    string
		props   string
		profile string
		want    []string
	}{
		{name: "public not served", props: ", class: public", profile: defaultIssuerProfile, want: []string{`"public"`, "ClusterIssuer", "private CA"}},
		{name: "internal falls back with no default", props: ", class: internal", profile: noDefaultIssuerProfile, want: []string{noIssuer, "spec.classes", "`class`"}},
		{name: "unwritten with no default", profile: noDefaultIssuerProfile, want: []string{noIssuer, "spec.classes", "`class`"}},
		{name: "unwritten with no classes", profile: classlessProfile, want: []string{noIssuer}},
		{name: "unknown alias", props: ", class: fast", want: []string{`"fast"`, "public", "internal"}},
		{name: "wrong case", props: ", class: Public", want: []string{`"Public"`, `"public"`}},
		{name: "a real issuer name", props: ", class: letsencrypt", want: []string{`"letsencrypt"`, "public"}},
		{name: "issuerRef", props: ", issuerRef: {name: letsencrypt}", want: []string{"issuerRef", "`class`", "`certificate` component"}},
		{name: "scope", props: ", scope: internal", want: []string{"scope", "`class`"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			profile := tc.profile
			if profile == "" {
				profile = issuerProfile
			}
			_, _, err := buildPVCDocsWithProfile(t, certificateApp(tc.props), profile)
			if err == nil {
				t.Fatal("build succeeded, want a refusal")
			}
			for _, want := range tc.want {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error %q does not name %s", err, want)
				}
			}
		})
	}
}

func issuerClasses() []oam.ClusterClass {
	const kind = "cert-manager.io/v1/ClusterIssuer"
	return []oam.ClusterClass{
		{Name: "office-ca", Type: kind, Default: true},
		{Name: "letsencrypt", Type: kind, Serves: []string{"public"}},
	}
}

func TestClass_CertificateTransformContextBuiltInGo(t *testing.T) {
	t.Run("a certificate binding is refused and says what to write", func(t *testing.T) {
		for _, key := range []string{"certificate", "certificate.internal"} {
			_, err := transformClass(t, certificateApp(""), oam.TransformContext{
				Classes:      issuerClasses(),
				Capabilities: map[string]oam.CapabilityBinding{key: {Rendering: map[string]any{"issuerRef": map[string]any{"name": "x"}}}},
			})
			want := `ClusterProfile capability "` + key + `" is not read: state the cluster's ClusterIssuers under spec.classes, as entries of type cert-manager.io/v1/ClusterIssuer`
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("%s: err = %v, want %q", key, err, want)
			}
		}
	})
	t.Run("issuerRef and scope are refused without the document check", func(t *testing.T) {
		for _, props := range []string{", issuerRef: {name: x}", ", scope: internal"} {
			_, err := transformClass(t, certificateApp(props), oam.TransformContext{Classes: issuerClasses()})
			if err == nil || !strings.Contains(err.Error(), "names no issuer") {
				t.Errorf("%s: err = %v, want a refusal", props, err)
			}
		}
	})
	t.Run("the result lists each resolution", func(t *testing.T) {
		const kind = "cert-manager.io/v1/ClusterIssuer"
		for _, tc := range []struct {
			props string
			want  oam.ClassResolution
		}{
			{", class: public", oam.ClassResolution{Component: "owner", Trait: "certificate", Path: "class", Alias: "public", Kind: kind, Class: "letsencrypt", How: oam.ClassServes}},
			{", class: internal", oam.ClassResolution{Component: "owner", Trait: "certificate", Path: "class", Alias: "internal", Kind: kind, Class: "office-ca", How: oam.ClassFellBack}},
			{"", oam.ClassResolution{Component: "owner", Trait: "certificate", Path: "class", Kind: kind, Class: "office-ca", How: oam.ClassDefaulted}},
		} {
			result, err := transformClass(t, certificateApp(tc.props), oam.TransformContext{Classes: issuerClasses()})
			if err != nil {
				t.Fatalf("%q: %v", tc.props, err)
			}
			if want := []oam.ClassResolution{tc.want}; !slices.Equal(result.Classes, want) {
				t.Errorf("%q: Classes = %+v, want %+v", tc.props, result.Classes, want)
			}
		}
	})
	t.Run("the source record names the class and no issuerRef.kind", func(t *testing.T) {
		tr := NewBuiltinTransformer()
		app, err := oam.ParseWithExtraTypes([]byte(certificateApp(", class: public")), nil, tr.LowerableTypes())
		if err != nil {
			t.Fatalf("parse: %v", err)
		}
		_, _, prov, err := tr.TransformWithProvenance(app, oam.TransformContext{Classes: issuerClasses()})
		if err != nil {
			t.Fatalf("transform: %v", err)
		}
		got := map[string]oam.Source{}
		for _, e := range prov.Entries {
			if e.Trait == "certificate" {
				got[e.Path] = e.Source
			}
		}
		if want := (oam.Source{Kind: oam.SourceClass, Ref: "public", Detail: string(oam.ClassServes)}); got["class"] != want {
			t.Errorf("class = %+v, want %+v", got["class"], want)
		}
		if source, ok := got["issuerRef.kind"]; ok {
			t.Errorf("issuerRef.kind = %+v, want no entry", source)
		}
		for _, path := range []string{"duration", "renewBefore"} {
			if got[path].Kind != oam.SourceBuiltin {
				t.Errorf("%s = %+v, want the builtin fill", path, got[path])
			}
		}
	})
}
