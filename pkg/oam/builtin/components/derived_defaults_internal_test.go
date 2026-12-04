package components

import (
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
)

// mustPanic runs f and returns what it panicked with, failing when it did not.
func mustPanic(t *testing.T, f func()) string {
	t.Helper()
	var got any
	func() {
		defer func() { got = recover() }()
		f()
	}()
	if got == nil {
		t.Fatal("expected a panic")
	}
	return got.(string)
}

// A row that does not read, that addresses an array, or that names a field the kind
// does not publish is a defect of the table: it stops at registration, never at a
// document.
func TestDerivedDefaults_ARowThatDoesNotReadPanics(t *testing.T) {
	base := derivedTypes[0] // tls-certificate
	cases := []struct{ name, path, want string }{
		{"no spec prefix", "secretName", "spec."},
		{"array step", "spec.dnsNames[]", "addresses an array"},
		{"map values step", "spec.subject{}", "addresses an array or a map of values"},
		{"unpublished field", "spec.noSuchField", "does not publish"},
		{"only spec", "spec", "spec."},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			typ := base
			typ.rows = []defaultRow{{path: tc.path, from: fromName, suffix: "-x"}}
			if got := mustPanic(t, func() { newDerivedDefaultsRule(typ) }); !strings.Contains(got, tc.want) {
				t.Errorf("panic %q does not say %q", got, tc.want)
			}
		})
	}
}

func TestDerivedDefaults_TheTableRowsAllRead(t *testing.T) {
	if got := len(DerivedDefaultsRules()); got != len(derivedTypes) {
		t.Fatalf("%d rules for %d types", got, len(derivedTypes))
	}
	for _, typ := range derivedTypes {
		if typ.role == typ.kind {
			t.Errorf("%s: a role name that is the kind's name is the kind", typ.role)
		}
	}
}

func TestSetLeftOut(t *testing.T) {
	row := defaultRow{from: fromConstant, value: false, unless: guardServiceAccount}
	keys := []string{"template", "spec", "automountServiceAccountToken"}
	pod := func(extra map[string]any) map[string]any {
		spec := map[string]any{"containers": []any{}}
		for k, v := range extra {
			spec[k] = v
		}
		return map[string]any{"template": map[string]any{"spec": spec}}
	}
	cases := []struct {
		name  string
		props map[string]any
		write bool
	}{
		{"absent", pod(nil), true},
		{"null", pod(map[string]any{"automountServiceAccountToken": nil}), true},
		{"authored", pod(map[string]any{"automountServiceAccountToken": true}), false},
		{"named account", pod(map[string]any{"serviceAccountName": "a"}), false},
		{"alias", pod(map[string]any{"serviceAccount": "a"}), false},
		{"empty name", pod(map[string]any{"serviceAccountName": ""}), true},
		{"null name", pod(map[string]any{"serviceAccountName": nil}), true},
		{"name of another type", pod(map[string]any{"serviceAccountName": 3}), false},
		{"no template", map[string]any{}, false},
		{"template not a map", map[string]any{"template": "x"}, false},
		{"no spec", map[string]any{"template": map[string]any{}}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			before := reflect.ValueOf(tc.props).Pointer()
			got, _, wrote := setLeftOut(tc.props, keys, row, false)
			if wrote != tc.write {
				t.Fatalf("wrote = %v, want %v", wrote, tc.write)
			}
			if !wrote {
				if reflect.ValueOf(got).Pointer() != before {
					t.Error("a refused row returned another map")
				}
				return
			}
			if v := got["template"].(map[string]any)["spec"].(map[string]any)["automountServiceAccountToken"]; v != false {
				t.Errorf("value = %v, want false", v)
			}
			// The authored map is never written to.
			if v, ok := tc.props["template"].(map[string]any)["spec"].(map[string]any)["automountServiceAccountToken"]; ok && v != nil {
				t.Errorf("the authored properties were changed: %v", v)
			}
		})
	}
}

// A Go caller can hand over a typed nil where a document holds a null: a nil map, a nil
// pointer. Each reads as the null it is (the kind's decode reads it so): a nil parent is
// not authored and is left for the kind to refuse, never written into; a nil name names
// no account; a nil field is left out.
func TestSetLeftOut_TypedNilsAreNulls(t *testing.T) {
	row := defaultRow{from: fromConstant, value: false, unless: guardServiceAccount}
	keys := []string{"template", "spec", "automountServiceAccountToken"}
	var nilString *string
	var nilBool *bool
	cases := []struct {
		name  string
		props map[string]any
		write bool
	}{
		{"nil parent map", map[string]any{"template": map[string]any{"spec": map[string]any(nil)}}, false},
		{"nil template map", map[string]any{"template": map[string]any(nil)}, false},
		{"nil account name", map[string]any{"template": map[string]any{"spec": map[string]any{"serviceAccountName": nilString}}}, true},
		{"nil alias", map[string]any{"template": map[string]any{"spec": map[string]any{"serviceAccount": nilString}}}, true},
		{"nil field", map[string]any{"template": map[string]any{"spec": map[string]any{"automountServiceAccountToken": nilBool}}}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, _, wrote := setLeftOut(tc.props, keys, row, false)
			if wrote != tc.write {
				t.Errorf("wrote = %v, want %v", wrote, tc.write)
			}
		})
	}
	// A required field left as a typed nil is filled, as an untyped null is.
	rule := newDerivedDefaultsRule(derivedTypes[0])
	props, filled := rule.fill(&oam.Component{Name: "web", Properties: map[string]any{"secretName": nilString}})
	if props["secretName"] != "web-tls" || len(filled) != 1 {
		t.Errorf("a typed-nil secretName: props %v, filled %v, want web-tls filled", props["secretName"], filled)
	}
}

// A Go caller can build a parent with a named map type and a name with a named string
// type. The kind reads both as the JSON they serialize to (decodeKindSpec), so the row
// walk and the guard read them so too (go-kure/launcher#1827): a named map is walked, and
// a named or pointed-to "" names no account, where a bare assertion skipped the first and
// read the second as a name.
func TestSetLeftOut_ReadsNamedTypesAsJSON(t *testing.T) {
	type namedMap map[string]any
	type namedString string
	row := defaultRow{from: fromConstant, value: false, unless: guardServiceAccount}
	keys := []string{"template", "spec", "automountServiceAccountToken"}
	empty, runner := "", "runner"
	cases := []struct {
		name  string
		props map[string]any
		write bool
	}{
		{"named template", map[string]any{"template": namedMap{"spec": map[string]any{}}}, true},
		{"named spec", map[string]any{"template": map[string]any{"spec": namedMap{}}}, true},
		{"both named", map[string]any{"template": namedMap{"spec": namedMap{}}}, true},
		{"nil named spec", map[string]any{"template": map[string]any{"spec": namedMap(nil)}}, false},
		{"named empty name", map[string]any{"template": map[string]any{"spec": map[string]any{"serviceAccountName": namedString("")}}}, true},
		{"named name", map[string]any{"template": map[string]any{"spec": map[string]any{"serviceAccountName": namedString("a")}}}, false},
		{"named empty alias", map[string]any{"template": map[string]any{"spec": map[string]any{"serviceAccount": namedString("")}}}, true},
		{"pointer to empty name", map[string]any{"template": map[string]any{"spec": map[string]any{"serviceAccountName": &empty}}}, true},
		{"pointer to name", map[string]any{"template": map[string]any{"spec": map[string]any{"serviceAccountName": &runner}}}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, path, wrote := setLeftOut(tc.props, keys, row, false)
			if wrote != tc.write {
				t.Fatalf("wrote = %v, want %v", wrote, tc.write)
			}
			if wrote && path != "template.spec.automountServiceAccountToken" {
				t.Errorf("path = %q", path)
			}
			if wrote {
				spec := got["template"].(map[string]any)["spec"].(map[string]any)
				if spec["automountServiceAccountToken"] != false {
					t.Errorf("the walk did not write the field: %v", spec)
				}
			}
		})
	}
}

// The kind's strict decode matches a key without regard to case, so the row walk, the
// field and the guard do too: a field is never written under a second spelling, and a
// pod that names its account in another case is left alone.
func TestSetLeftOut_MatchesKeysWithoutRegardToCase(t *testing.T) {
	row := defaultRow{from: fromConstant, value: false, unless: guardServiceAccount}
	keys := []string{"template", "spec", "automountServiceAccountToken"}
	pod := func(parent, spec string, extra map[string]any) map[string]any {
		s := map[string]any{"containers": []any{}}
		for k, v := range extra {
			s[k] = v
		}
		return map[string]any{parent: map[string]any{spec: s}}
	}
	cases := []struct {
		name  string
		props map[string]any
		path  string // "" when nothing is written
	}{
		{"plain spelling", pod("template", "spec", nil), "template.spec.automountServiceAccountToken"},
		{"parents in another case", pod("Template", "Spec", nil), "Template.Spec.automountServiceAccountToken"},
		{"authored field in another case", pod("template", "spec", map[string]any{"AutomountServiceAccountToken": true}), ""},
		{"null field in another case is filled in place", pod("template", "spec", map[string]any{"AutomountServiceAccountToken": nil}), "template.spec.AutomountServiceAccountToken"},
		{"account in another case", pod("template", "spec", map[string]any{"ServiceAccountName": "runner"}), ""},
		{"alias in another case", pod("template", "spec", map[string]any{"SERVICEACCOUNT": "runner"}), ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, path, wrote := setLeftOut(tc.props, keys, row, false)
			if wrote != (tc.path != "") || path != tc.path {
				t.Fatalf("wrote = %v at %q, want path %q", wrote, path, tc.path)
			}
			if !wrote {
				return
			}
			// The field stands once, under one spelling.
			spellings := 0
			parent := got
			for _, k := range strings.Split(tc.path, ".")[:2] {
				parent = parent[k].(map[string]any)
			}
			for k := range parent {
				if strings.EqualFold(k, "automountServiceAccountToken") {
					spellings++
				}
			}
			if spellings != 1 {
				t.Errorf("the field stands under %d spellings in %v", spellings, parent)
			}
		})
	}
}

// The published schema is the kind's: the row's field optional, described, the kind's
// own entries and bounds as they were, and the kind's own schema untouched.
func TestDerivedDefaults_SchemaIsTheKindsWithTheRowFieldsOptional(t *testing.T) {
	rule := DerivedDefaultsRules()["tls-certificate"].(oam.PropertySchemaProvider)
	got := rule.PropertySchema()
	kind := (&CertificateHandler{}).PropertySchema()
	if !kind["secretName"].Required {
		t.Fatal("the certificate kind must keep secretName required")
	}
	if got["secretName"].Required {
		t.Error("tls-certificate still requires secretName")
	}
	if !strings.Contains(got["secretName"].Description, `"-tls"`) {
		t.Errorf("the description does not say how secretName is derived: %s", got["secretName"].Description)
	}
	if !reflect.DeepEqual(got["keystores"], kind["keystores"]) {
		t.Errorf("keystores differ from the kind's, bounds included:\n got %+v\nwant %+v", got["keystores"], kind["keystores"])
	}
	if len(got["keystores"].BoundedBy) == 0 {
		t.Error("the bound of keystores was lost")
	}
	if _, ok := got[oam.ObjectNameProperty]; !ok {
		t.Error("objectName is not published")
	}
	// The three properties the engine reads off a kind component are published as for the kind.
	for _, key := range []string{oam.ObjectNameProperty, oam.ObjectLabelsProperty, oam.ObjectAnnotationsProperty} {
		if _, ok := got[key]; !ok {
			t.Errorf("%s is not published", key)
		}
	}
	if len(got) != len(kind)+3 {
		t.Errorf("%d properties, want the kind's %d, objectName, labels and annotations", len(got), len(kind))
	}
}

// The README holds the table the rows generate, so a row cannot drift from its page.
func TestDerivedDefaults_ReadmeHoldsTheGeneratedTable(t *testing.T) {
	raw, err := os.ReadFile("README.md")
	if err != nil {
		t.Fatal(err)
	}
	const begin = "<!-- BEGIN GENERATED: derived-defaults (source: derivedTypes in derived_defaults.go) -->\n"
	const end = "<!-- END GENERATED: derived-defaults -->"
	text := string(raw)
	i, j := strings.Index(text, begin), strings.Index(text, end)
	if i < 0 || j < i {
		t.Fatalf("README.md has no generated region %q", begin)
	}
	if got, want := strings.TrimSpace(text[i+len(begin):j]), strings.TrimSpace(DerivedDefaultsTable()); got != want {
		t.Errorf("the generated region of README.md is stale; it must hold:\n%s\nit holds:\n%s", want, got)
	}
}

func TestDerivedDefaults_ARowDescribesItself(t *testing.T) {
	tbl := DerivedDefaultsTable()
	for _, want := range []string{
		"| `tls-certificate` | `certificate` | `spec.secretName` | the component name followed by \"-tls\" | derived |",
		"| `hardened-cronjob` | `cronjob` | `spec.jobTemplate.spec.template.spec.automountServiceAccountToken` | false, unless the pod names a service account (serviceAccountName or the alias serviceAccount) | constant |",
	} {
		if !strings.Contains(tbl, want) {
			t.Errorf("the table lacks %s\n%s", want, tbl)
		}
	}
}
