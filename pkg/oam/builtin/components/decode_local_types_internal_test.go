package components

import (
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/tools/go/packages"
)

// localTypesNotDecoded are types declared inside an UnmarshalJSON or
// UnmarshalYAML of a package a kind of the scheme reaches, that no error of a
// decode names as its struct: each with the reason. A type here is not admitted
// to a refusal (decoderLocalTypes is).
var localTypesNotDecoded = map[string]string{
	"plain": "helmGitRef's own UnmarshalJSON in this package, which a kind of the scheme reaches only because the tests register the Tripwire kind here (decoder_panic_internal_test.go); no kind's schema holds helmGitRef",
}

// decodeMethods are the methods whose body is where a decoder reads into a type
// of its own, and so where an UnmarshalTypeError can name one.
var decodeMethods = map[string]bool{"UnmarshalJSON": true, "UnmarshalYAML": true}

// addLocalDecodeTypes adds to found the name of each type declared inside the
// body of a decodeMethods method of file, with where it is declared (the
// package path of pkg and the method).
func addLocalDecodeTypes(found map[string][]string, file *ast.File, pkg string) {
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Body == nil || !decodeMethods[fn.Name.Name] {
			continue
		}
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			if spec, ok := n.(*ast.TypeSpec); ok {
				found[spec.Name.Name] = append(found[spec.Name.Name], pkg+"."+fn.Name.Name)
			}
			return true
		})
	}
}

// localDecodeTypes returns the types addLocalDecodeTypes finds in the non-test
// Go files of the packages with the import paths given.
func localDecodeTypes(t *testing.T, paths []string) map[string][]string {
	t.Helper()
	pkgs, err := packages.Load(&packages.Config{Mode: packages.NeedName | packages.NeedFiles}, paths...)
	if err != nil {
		t.Fatalf("packages.Load: %v", err)
	}
	if packages.PrintErrors(pkgs) > 0 {
		t.Fatal("packages.Load reported errors")
	}
	found := map[string][]string{}
	fset := token.NewFileSet()
	for _, p := range pkgs {
		for _, file := range p.GoFiles {
			parsed, err := parser.ParseFile(fset, file, nil, parser.SkipObjectResolution)
			if err != nil {
				t.Fatalf("parse %s: %v", file, err)
			}
			addLocalDecodeTypes(found, parsed, p.PkgPath)
		}
	}
	return found
}

// unlistedLocalTypes are the names of found that are in neither listed map,
// then the names of admitted that found does not hold, each sorted.
func unlistedLocalTypes(found map[string][]string, admitted map[string]bool, notDecoded map[string]string) (unlisted, stale []string) {
	for name := range found {
		if _, no := notDecoded[name]; !admitted[name] && !no {
			unlisted = append(unlisted, name)
		}
	}
	for name := range admitted {
		if _, ok := found[name]; !ok {
			stale = append(stale, name)
		}
	}
	slices.Sort(unlisted)
	slices.Sort(stale)
	return unlisted, stale
}

// TestDecoderLocalTypes_MatchPinnedSource: decoderLocalTypes is the set of types
// the pinned decoders declare inside their own UnmarshalJSON or UnmarshalYAML.
// Reflection cannot see them, so those bodies are read in every package that
// declares a type a kind of kure's scheme reaches. A bump of kure or of an API
// module that adds one fails here, naming it, and a listed type the source no
// longer has fails too (go-kure/launcher#1889). A local type in a helper those
// methods call, or in a package that declares no reached type, is not read.
func TestDecoderLocalTypes_MatchPinnedSource(t *testing.T) {
	t.Parallel()
	start := time.Now()
	paths := slices.Sorted(maps.Keys(schemeTypes().packages))
	found := localDecodeTypes(t, paths)
	unlisted, stale := unlistedLocalTypes(found, decoderLocalTypes, localTypesNotDecoded)
	for _, name := range unlisted {
		t.Errorf("a type %q is declared inside a decoding method (%s) and is in neither decoderLocalTypes nor localTypesNotDecoded: "+
			"add it to decoderLocalTypes if a decode error can name it as its struct, else to localTypesNotDecoded with the reason",
			name, strings.Join(found[name], ", "))
	}
	for _, name := range stale {
		t.Errorf("decoderLocalTypes names %q, which no decoding method of a reached package declares any more: remove it", name)
	}
	t.Logf("read %d packages, found %d local types, in %s", len(paths), len(found), time.Since(start).Round(time.Millisecond))
}

// TestDecoderLocalTypes_TheCheckCanFail: the source scan finds a type declared
// in a decoding method and none declared elsewhere, and the comparison reports a
// type the lists do not hold and a listed type the source lacks.
func TestDecoderLocalTypes_TheCheckCanFail(t *testing.T) {
	const source = `package p

type declaredAtTop int

func (x *T) UnmarshalJSON(b []byte) error {
	type fromJSON T
	return nil
}

func (x *T) UnmarshalYAML(b []byte) error {
	type fromYAML T
	return nil
}

func (x *T) String() string {
	type inString T
	return ""
}

func helper() {
	type inHelper int
}
`
	parsed, err := parser.ParseFile(token.NewFileSet(), "p.go", source, parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	found := map[string][]string{}
	addLocalDecodeTypes(found, parsed, "example.com/p")
	if got := slices.Sorted(maps.Keys(found)); !slices.Equal(got, []string{"fromJSON", "fromYAML"}) {
		t.Errorf("found %v, want [fromJSON fromYAML]", got)
	}
	if got := found["fromYAML"]; !slices.Equal(got, []string{"example.com/p.UnmarshalYAML"}) {
		t.Errorf("fromYAML declared in %v", got)
	}

	found = map[string][]string{"rcfg": {"p.UnmarshalJSON"}, "fresh": {"q.UnmarshalJSON"}, "plain": {"r.UnmarshalJSON"}}
	unlisted, stale := unlistedLocalTypes(found, map[string]bool{"rcfg": true, "gone": true}, map[string]string{"plain": "encodes only"})
	if !slices.Equal(unlisted, []string{"fresh"}) || !slices.Equal(stale, []string{"gone"}) {
		t.Errorf("unlisted %v, stale %v; want [fresh] and [gone]", unlisted, stale)
	}
}
