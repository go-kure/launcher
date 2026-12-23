package kurel

import (
	"reflect"
	"testing"
)

// DocumentNames lists the package documents of pkg as "<kind> <name>".
func DocumentNames(pkg *Package) []string {
	var names []string
	for _, d := range pkg.documents {
		names = append(names, d.kind+" "+d.name)
	}
	return names
}

// RequireSamePackage fails when two loaded packages differ in anything but the
// places their documents were read from.
func RequireSamePackage(t *testing.T, want, got *Package) {
	t.Helper()
	exported := func(p *Package) Package {
		out := *p
		out.documents = nil
		return out
	}
	if w, g := exported(want), exported(got); !reflect.DeepEqual(w, g) {
		t.Errorf("package = %+v, want %+v", g, w)
	}
	if w, g := DocumentNames(want), DocumentNames(got); !reflect.DeepEqual(w, g) {
		t.Errorf("documents = %q, want %q", g, w)
	}
	if w, g := documentContents(t, want), documentContents(t, got); !reflect.DeepEqual(w, g) {
		t.Errorf("document contents = %v, want %v", g, w)
	}
}

// documentContents decodes the kept documents of pkg, the Package excepted: its
// exported fields hold it, and its spec.files differ by layout.
func documentContents(t *testing.T, pkg *Package) []any {
	t.Helper()
	var out []any
	for _, d := range pkg.documents {
		if d.kind == PackageKind {
			continue
		}
		var content any
		if err := d.node.Decode(&content); err != nil {
			t.Fatalf("decoding %s %s: %v", d.kind, d.name, err)
		}
		out = append(out, content)
	}
	return out
}
