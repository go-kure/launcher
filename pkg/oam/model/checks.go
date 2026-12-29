package model

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam"
)

// This file runs spec.checks and words their refusal (go-kure/launcher#2072).

// checkError is the refusal of one or more checks of one build, one line each. It names the
// document and the component by itself, so a model's rule returns it without its own prefix.
// A package's names the package alone: no component asked for it.
type checkError struct {
	doc       string // "model <key>", "trait <key>" or "package <name>"
	component string // the component the application wrote; in a direct call, the scope's self.name
	part      string // the inner component whose checks failed, "" when it is component
	lines     []string
	causes    []error
}

func (e *checkError) Error() string {
	where := e.doc
	if e.component != "" {
		where += fmt.Sprintf(": component %q", e.component)
	}
	if e.part != "" {
		where += fmt.Sprintf(" (part %q)", e.part)
	}
	out := make([]string, len(e.lines))
	for i, l := range e.lines {
		out[i] = where + ": " + strings.Join(strings.Fields(l), " ")
	}
	return strings.Join(out, "\n")
}

// Unwrap gives the errors of the expressions that failed, so errors.Is still finds them.
func (e *checkError) Unwrap() []error { return e.causes }

// add appends the line of err itself, and keeps err as a cause.
func (e *checkError) add(err error) {
	e.lines = append(e.lines, strings.TrimPrefix(err.Error(), "model: "))
	e.causes = append(e.causes, pathless(err))
}

// pathless is err without the path atPath put on it. A report of several
// failures stands on no one line, and errors.As walks into its causes.
func pathless(err error) error {
	if fe, ok := err.(*FieldError); ok { //nolint:errorlint // only the outermost is atPath's
		return fe.Err
	}
	return err
}

// isBuildLimit reports whether err is a limit of the build, which ends the run.
func isBuildLimit(err error) bool {
	return errors.Is(err, ErrCostLimit) || errors.Is(err, ErrLimit)
}

// documentName is how a refusal names m.
func documentName(m *Model) string {
	if m.Kind == TraitKind {
		return "trait " + m.Key()
	}
	return "model " + m.Key()
}

// runChecks runs the checks in document order. It gives a checkError of those that are not
// true, or nil when it found none. localErr is the failure of the local the run stopped at, nil
// without one: a check that then errors may only read what is missing and is left out, and
// localErr follows the lines of the checks. A check that hits a build limit stops the run: the
// limit's error is then the last line, or is returned alone when nothing failed before it.
func (c *Compiled) runChecks(sc Scope, localErr error) error {
	refused := &checkError{doc: c.doc, component: sc.Self.Name}
	if c.pkg != nil {
		refused.component = ""
	}
	// broken tells whether the report holds an expression that failed to evaluate,
	// and at is the path of the last check's that did.
	broken, at := localErr != nil, ""
	for i, check := range c.checks {
		path := "spec.checks[" + strconv.Itoa(i) + "]"
		val, _, err := c.Eval(path+".expr", sc)
		// A limit of the build is no answer of the check: it ends the run, after what already failed.
		if isBuildLimit(err) {
			if len(refused.lines) == 0 && localErr == nil {
				return err
			}
			if localErr != nil {
				refused.add(localErr)
			}
			refused.add(err)
			return c.atPath("", refused)
		}
		if err != nil && localErr != nil {
			continue
		}
		line := check.Message + " (" + path + ")"
		if err != nil {
			broken, at = true, path+".expr"
			line += ": " + strings.TrimPrefix(err.Error(), "model: ")
			refused.causes = append(refused.causes, pathless(err))
		} else if ok, _ := val.(bool); ok {
			if sc.decided != nil {
				sc.decided.Checks = append(sc.decided.Checks, PassedCheck{Path: path, Message: check.Message})
			}
			continue
		}
		refused.lines = append(refused.lines, line)
	}
	if len(refused.lines) == 0 {
		return nil
	}
	if localErr != nil {
		refused.add(localErr)
	}
	// Checks that do not hold refuse the values, and stand in no file. A failed
	// expression does: on its own site, or in the file alone among other lines.
	if !broken {
		return refused
	}
	if len(refused.lines) > 1 {
		at = ""
	}
	return c.atPath(at, refused)
}

// failedCheck is the checkError in err, naming the component the application wrote, or nil
// when err holds none. name is what the model built the element under. Every model on the way
// up from the failing one renames it, so the outermost answers.
func failedCheck(err error, name string, lctx oam.LoweringContext) *checkError {
	var e *checkError
	if !errors.As(err, &e) {
		return nil
	}
	authored := lctx.Origin.Component
	if authored == "" && lctx.Component != nil {
		if o, ok := lctx.Component.Origin(); ok {
			authored = o.Component
		}
	}
	if authored == "" {
		authored = name
	}
	if e.component != authored {
		if e.part == "" {
			e.part = e.component
		}
		e.component = authored
	}
	return e
}
