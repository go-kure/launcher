package oam

import (
	"regexp"
	"strings"
	"testing"
)

// The grammar of a type name and version, written as the expressions the byte
// checks in typeid.go are held to.
var (
	oracleFirstLabel = regexp.MustCompile(`^[a-z]([a-z0-9-]*[a-z0-9])?$`)
	oracleLaterLabel = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?$`)
	oracleSemver     = regexp.MustCompile(`^v(0|[1-9][0-9]*)(?:\.(0|[1-9][0-9]*))?(?:\.(0|[1-9][0-9]*))?$`)
	oracleAPIVersion = regexp.MustCompile(`^v[1-9][0-9]*(alpha|beta)[1-9][0-9]*$`)
)

// TestTypeGrammarMatchesExpressions compares the byte checks with the
// expressions over every short concatenation of the pieces the grammar turns on,
// among them a trailing newline and a character of more than one byte.
func TestTypeGrammarMatchesExpressions(t *testing.T) {
	t.Parallel()
	pieces := []string{"v", "0", "1", "a", "z", "A", "-", ".", "_", "\n", "alpha", "beta", "é"}
	compared := 0
	check := func(s string) {
		compared++
		if got, want := isLabel(s, true), oracleFirstLabel.MatchString(s); got != want {
			t.Fatalf("isLabel(%q, first) = %v, want %v", s, got, want)
		}
		if got, want := isLabel(s, false), oracleLaterLabel.MatchString(s); got != want {
			t.Fatalf("isLabel(%q, later) = %v, want %v", s, got, want)
		}
		if got, want := isAPIVersion(s), oracleAPIVersion.MatchString(s); got != want {
			t.Fatalf("isAPIVersion(%q) = %v, want %v", s, got, want)
		}
		want := ""
		if m := oracleSemver.FindStringSubmatch(s); m != nil {
			parts := []string{m[1], m[2], m[3]}
			for i := range parts {
				if parts[i] == "" {
					parts[i] = "0"
				}
			}
			want = "v" + strings.Join(parts, ".")
		} else if oracleAPIVersion.MatchString(s) {
			want = s
		}
		got, err := normalizeTypeVersion(s)
		if got != want || (err == nil) != (want != "") {
			t.Fatalf("normalizeTypeVersion(%q) = %q, %v, want %q", s, got, err, want)
		}
	}
	var walk func(prefix string, depth int)
	walk = func(prefix string, depth int) {
		check(prefix)
		if depth == 0 {
			return
		}
		for _, p := range pieces {
			walk(prefix+p, depth-1)
		}
	}
	walk("", 4)
	walk("v1", 4) // reaches v1.1.1 and v1alpha1
	// The far end of the digit range, which the pieces above leave out.
	for _, s := range []string{"9", "a9", "9a", "v9", "v9.9.9", "v9alpha9", "v1beta9"} {
		check(s)
	}
	if compared < 60000 {
		t.Fatalf("compared %d strings, want the whole set", compared)
	}
}

// TestTypeRegistryCloneIsUnchangedByRegister registers on a copy under a name and
// a short name the original already holds: neither may reach the original.
func TestTypeRegistryCloneIsUnchangedByRegister(t *testing.T) {
	r := NewTypeRegistry()
	first := TypeID{Name: "widget.example.dev", Version: "v1"}
	if err := r.Register(first); err != nil {
		t.Fatal(err)
	}
	c := r.clone()
	for _, id := range []TypeID{
		{Name: "widget.example.dev", Version: "v2"}, // the same name
		{Name: "widget.other.dev", Version: "v1"},   // the same short name
	} {
		if err := c.Register(id); err != nil {
			t.Fatal(err)
		}
	}
	if got := r.versions[first.Name]; len(got) != 1 || got["v1.0.0"] != first {
		t.Errorf("original versions of %s = %v, want only %s", first.Name, got, first)
	}
	if got := r.shorts["widget"]; len(got) != 1 || !got[first.Name] {
		t.Errorf("original names of the short name = %v, want only %s", got, first.Name)
	}
	if got := c.versions[first.Name]; len(got) != 2 {
		t.Errorf("copy versions of %s = %v, want v1 and v2", first.Name, got)
	}
	if got := c.shorts["widget"]; len(got) != 2 {
		t.Errorf("copy names of the short name = %v, want two", got)
	}
}

// TestCheckObjectGroupsNestedAmongLeaves finds a malformed node under array items
// beside properties that hold nothing to check, and reports the first of two in
// key order.
func TestCheckObjectGroupsNestedAmongLeaves(t *testing.T) {
	str := PropertySchema{Type: PropertyTypeString}
	bad := PropertySchema{Type: PropertyTypeArray, Items: &PropertySchema{Type: PropertyTypeString, RequiredWhen: &RequiredWhen{Key: "a"}}}
	schema := map[string]PropertySchema{"a": str, "m": bad, "n": bad, "z": str}
	wantError(t, checkObjectGroups(schema, keyGroups{}, "properties"),
		`properties.m[]: schema declares requiredWhen on a node that is not a property of an object; a rule names a sibling key`)
}
