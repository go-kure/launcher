package model

import (
	"encoding/base64"
	"unicode/utf8"

	"cel.dev/cel-go/cel"
	celast "cel.dev/cel-go/common/ast"
	"cel.dev/cel-go/common/operators"
	"cel.dev/cel-go/common/types"

	"github.com/go-kure/launcher/pkg/errors"
)

// The data files of a package, as its expressions read them
// (docs/kurel/design.md §3.7). A model has none: it gets the text as a property.

// filesVar and base64Var are the two maps a package reads its data files from.
const (
	filesVar  = "files"
	base64Var = "filesBase64"
)

// fileRead is one read of a data file: files['<path>'] or filesBase64['<path>'].
type fileRead struct {
	base64 bool
	path   string
}

// name is the map the read is of.
func (r fileRead) name() string {
	if r.base64 {
		return base64Var
	}
	return filesVar
}

// fileValues is what the two maps hold in one expansion: the files that are read,
// each converted once.
type fileValues struct{ text, base64 map[string]string }

// readFiles gives the values of reads over the content of the data files.
func readFiles(reads []fileRead, content map[string][]byte) (*fileValues, error) {
	v := &fileValues{text: map[string]string{}, base64: map[string]string{}}
	for _, r := range reads {
		data, ok := content[r.path]
		if !ok {
			return nil, errors.Errorf("model: the data file %q is not given", r.path)
		}
		if r.base64 {
			if _, done := v.base64[r.path]; !done {
				v.base64[r.path] = base64.StdEncoding.EncodeToString(data)
			}
		} else if _, done := v.text[r.path]; !done {
			// the compile was told it is text, and a build gives the content anew
			if !utf8.Valid(data) {
				return nil, errors.Errorf("model: the data file %q is not UTF-8, and is read as text", r.path)
			}
			v.text[r.path] = string(data)
		}
	}
	return v, nil
}

// value is what r reads.
func (v *fileValues) value(r fileRead) string {
	if r.base64 {
		return v.base64[r.path]
	}
	return v.text[r.path]
}

// fileMap tells whether name is one of the two maps.
func fileMap(name string) bool { return name == filesVar || name == base64Var }

// fileReadOf answers the read that e is, when e is one with a literal path.
func fileReadOf(e celast.Expr, global globalName) (fileRead, bool) {
	if e.Kind() != celast.CallKind || e.AsCall().FunctionName() != operators.Index {
		return fileRead{}, false
	}
	args := e.AsCall().Args()
	name, ok := global(args[0])
	if !ok || !fileMap(name) || args[1].Kind() != celast.LiteralKind {
		return fileRead{}, false
	}
	p, ok := args[1].AsLiteral().(types.String)
	return fileRead{base64: name == base64Var, path: string(p)}, ok
}

// fileReadsOf returns the reads of data files of the expression at path. files
// names every data file and says whether it is text. Any other use of the two maps
// is refused, so what is read is known when the package is compiled.
func fileReadsOf(path string, ast *cel.Ast, files map[string]bool) ([]fileRead, error) {
	var reads []fileRead
	var refused error
	walkScope(ast.NativeRep().Expr(), func(e celast.Expr, global globalName) bool {
		if refused != nil {
			return false
		}
		if r, ok := fileReadOf(e, global); ok {
			text, known := files[r.path]
			switch {
			case !known:
				refused = invalid(path, "%s[%q]: the package has no data file %q", r.name(), r.path, r.path)
			case !text && !r.base64:
				refused = invalid(path, "files[%q]: binary file, use filesBase64", r.path)
			default:
				reads = append(reads, r)
			}
			return false
		}
		if e.Kind() == celast.CallKind && e.AsCall().FunctionName() == operators.Index {
			if name, ok := global(e.AsCall().Args()[0]); ok && fileMap(name) {
				refused = invalid(path, "a data file is read by a literal path: %s['conf/app.conf']", name)
				return false
			}
		}
		if name, ok := global(e); ok && fileMap(name) {
			refused = invalid(path, "%s is read only as %s['<path>']", name, name)
		}
		return true
	})
	return reads, refused
}
