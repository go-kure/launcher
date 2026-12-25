package model

import (
	"maps"
	"slices"
	"strings"

	celast "cel.dev/cel-go/common/ast"
)

// An expression of a package reads the name of a Secret as secrets.<name>.name,
// for a secret the package declares. Each is one variable of its own, as an input
// is, so an optional secret that the values do not name is null as an optional
// input that nobody wrote is. A name with a hyphen is written in backticks.

// secretsName is the name expressions read secrets by.
const secretsName = "secrets"

// secretVar is the variable that holds the name of the Secret of secret name.
func secretVar(name string) string { return secretsName + "." + name + ".name" }

// secretRead is the form an author writes the read of name in.
func secretRead(name string) string {
	if strings.Contains(name, "-") {
		name = "`" + name + "`"
	}
	return secretsName + "." + name + ".name"
}

// isSecrets tells whether e is the name secrets, standing for the secrets of the
// package and not for a loop or bind variable.
func isSecrets(e celast.Expr, st scanState) bool {
	// A leading dot names the global even where a variable hides it.
	return e.Kind() == celast.IdentKind && (e.AsIdent() == "."+secretsName || !st.hidesSecrets && e.AsIdent() == secretsName)
}

// declaredSecretRead tells whether e reads the name of a declared secret.
func (f *formScope) declaredSecretRead(e celast.Expr, st scanState) bool {
	sel := e.AsSelect()
	if sel.FieldName() != "name" || sel.Operand().Kind() != celast.SelectKind {
		return false
	}
	of := sel.Operand().AsSelect()
	return !of.IsTestOnly() && isSecrets(of.Operand(), st) && f.secrets[of.FieldName()]
}

// refuseSecrets says how the secrets are read, for every other use of them.
func (f *formScope) refuseSecrets() string {
	if len(f.secrets) == 0 {
		return "the package has no secret, so there is nothing to read of " + secretsName
	}
	var reads []string
	for _, name := range slices.Sorted(maps.Keys(f.secrets)) {
		reads = append(reads, secretRead(name))
	}
	return secretsName + " is read only as the name of a secret the package declares: " + strings.Join(reads, ", ")
}
