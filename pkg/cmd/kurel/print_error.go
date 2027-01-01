package kurel

import (
	stderrors "errors"
	"slices"
	"strconv"
	"strings"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam"
)

// errorReport words errs for stderr. A refusal that says where it is, or has
// help, is written in short lines: where, what is wrong, how to repair it and
// the list that goes with it. Any other error is written whole.
func errorReport(errs []error) string {
	// Several refusals of one check come joined, one line each.
	more := ""
	if len(errs) == 1 {
		more = moreMayShow(errs[0])
		errs = joined(errs[0])
	}
	if len(errs) == 1 {
		r := readRefusal(errs[0])
		switch {
		case !r.shaped():
			return sprintf("Error: %v\n", errs[0]) + more
		case !r.located():
			first, rest, _ := strings.Cut(r.message, "\n")
			return "Error: " + first + "\n" + indented("  ", rest) + r.after("  ") + more
		}
	}
	out := "Error: the package does not build\n"
	for _, err := range errs {
		out += "\n" + readRefusal(err).block()
	}
	return out + more
}

// moreMayShow is the last line of the report of err where the build left a check
// out because of what it refused, and "" for any other error.
func moreMayShow(err error) string {
	if list, ok := err.(interface{ MoreMayShow() bool }); ok && list.MoreMayShow() { //nolint:errorlint // the list itself, at the top
		return "\n  More may show up after you repair these.\n"
	}
	return ""
}

// failedReport words err, the failure of what label names, for a command that
// goes on after it.
func failedReport(label string, err error) string {
	errs := joined(err)
	if len(errs) == 1 && !readRefusal(errs[0]).shaped() {
		return sprintf("%s: failed: %v\n", label, err) + moreMayShow(err)
	}
	out := label + ": failed\n"
	for _, member := range errs {
		out += "\n" + readRefusal(member).block()
	}
	return out + moreMayShow(err)
}

// joined returns the errors that errors.Join made err of, and err alone where it
// is no such join.
func joined(err error) []error {
	join, ok := err.(interface{ Unwrap() []error }) //nolint:errorlint // only a join at the top is split
	if !ok {
		return []error{err}
	}
	members := join.Unwrap()
	texts := make([]string, len(members))
	for i, member := range members {
		texts[i] = member.Error()
	}
	if len(members) == 0 || err.Error() != strings.Join(texts, "\n") {
		return []error{err}
	}
	return members
}

// placed is an error that says which line of a file it is about.
type placed interface {
	Place() (file string, line int, message string)
}

// refusal is what a person is told of one error.
type refusal struct {
	// Where it is. line is 0 where it is not known.
	where, file                string
	line                       int
	component, trait, property string
	// madeBy says what made the refused element, where no document writes it.
	madeBy string

	message, repair, label, note string
	items                        []string
	helped                       bool
}

func (r refusal) located() bool { return r.where != "" || r.file != "" || r.component != "" }

func (r refusal) shaped() bool { return r.helped || r.located() }

// readRefusal reads from the types of the chain of err what its text says in one
// line. Nothing is read out of a text.
func readRefusal(err error) refusal {
	r := refusal{message: err.Error()}
	var lowering *oam.LoweringError
	var property *oam.PropertyError
	// The last link that says where, whose cause is what is wrong.
	var at error
	for e := err; e != nil; e = unwrapped(e) {
		switch v := e.(type) { //nolint:errorlint // each link of the chain is read
		case placed:
			if file, line, message := v.Place(); file != "" {
				r.file, r.line, r.message, at = file, line, message, e
			}
		case *oam.LoweringError:
			lowering, at = v, v
			r.component, r.trait, r.message = v.Origin.Component, v.Origin.TraitType, v.Cause.Error()
		case *oam.ViolationError:
			at = v
			r.component, r.message = v.Component, v.Cause.Error()
		case *oam.TransformError:
			if v.Component != "" {
				at = v
				r.component, r.trait, r.message = v.Component, v.Trait, v.Cause.Error()
			}
		}
	}
	// A refused property can be one of two causes of a link, off the chain above.
	if stderrors.As(err, &property) && property.Position != "" {
		r.component, r.trait = property.Component, property.Trait
	}
	// A written trait is named as the file writes it, with the type a rule built
	// beside it.
	var transform *oam.TransformError
	var written interface{ BuiltAs() string }
	if stderrors.As(err, &transform) && stderrors.As(err, &written) {
		r.trait = transform.Trait
		if built := written.BuiltAs(); built != "" {
			r.trait += " (built as " + built + ")"
		}
	}
	if at != nil {
		r.message += addedAfter(err, at, lowering)
	}
	if property != nil && property.Position != "" {
		// What stands before the refusal is where it is, which the lines above
		// say; a handler's hint stands after it.
		if _, hint, ok := strings.Cut(r.message, property.Error()); ok {
			r.message = property.Short() + hint
		}
	}

	if helped, help := errors.HelpOf(err); help != nil {
		r.helped = true
		r.message = strings.Replace(helped.Error(), help.Inline, "", 1)
		if help.Message != "" {
			r.message = help.Message
		}
		r.message += strings.Replace(addedAfter(err, helped, lowering), help.Appended, "", 1)
		r.note = help.Note
		r.where, r.property = help.Where, help.Property
		if help.Component != "" {
			r.component, r.trait = help.Component, help.Trait
		}
		r.repair, r.label, r.items = help.Repair, help.ListLabel, help.Items
	}
	if property != nil {
		r.repairProperty(property)
	}
	if lowering != nil && (r.component != lowering.Origin.Component || r.trait != lowering.Origin.TraitType) {
		r.madeBy = madeBy(lowering.Origin)
	}
	return r
}

// addedAfter is what a wrapper around at writes after its text, such as the
// field of a platform file that allows what is refused. The chain of rules that
// a LoweringError ends with is not of that kind.
func addedAfter(err, at error, lowering *oam.LoweringError) string {
	_, added, _ := strings.Cut(err.Error(), at.Error())
	if lowering != nil {
		if _, chain, ok := strings.Cut(lowering.Error(), lowering.Cause.Error()); ok && chain != "" {
			added = strings.Replace(added, chain, "", 1)
		}
	}
	return added
}

// unwrapped is the next link of the chain of err; a join of one error is a link
// too.
func unwrapped(err error) error {
	if join, ok := err.(interface{ Unwrap() []error }); ok && len(join.Unwrap()) == 1 { //nolint:errorlint // each link of the chain is read
		return join.Unwrap()[0]
	}
	return stderrors.Unwrap(err)
}

// repairProperty adds what a refusal of a property lists and how to repair it,
// where the refusal does not say that itself.
func (r *refusal) repairProperty(property *oam.PropertyError) {
	at := ""
	if r.file != "" && r.line > 0 {
		at = " in " + r.file + ", line " + strconv.Itoa(r.line)
	}
	switch property.Kind {
	case oam.PropertyErrorUnsupportedField:
		inline, keys := property.Allowed()
		if inline == "" {
			return
		}
		r.message = strings.Replace(r.message, inline, "", 1)
		repair := "remove it" + at + "."
		if len(keys) > 0 {
			r.label, r.items = "allowed", slices.Clone(keys)
			repair = "remove it" + at + ", or use an allowed name."
		}
		if r.repair == "" {
			r.repair = repair
		}
	case oam.PropertyErrorType, oam.PropertyErrorEnum, oam.PropertyErrorRange:
		if r.repair == "" && at != "" {
			r.repair = "change the value" + at + "."
		}
	default:
		// The other refusals list nothing, and their help says the repair.
	}
}

// madeBy says which written element made what is refused.
func madeBy(origin oam.Origin) string {
	if origin.TraitType != "" {
		return "made by the trait " + origin.TraitType + " of component " + origin.Component
	}
	return "made by component " + origin.Component
}

// block is r with where it is above what is wrong.
func (r refusal) block() string {
	var where []string
	if r.where != "" {
		where = append(where, r.where)
	}
	if r.file != "" {
		file := r.file
		if r.line > 0 {
			file += ", line " + strconv.Itoa(r.line)
		}
		where = append(where, file)
	}
	if r.component != "" {
		element := "component " + r.component
		if r.trait != "" {
			element += ", trait " + r.trait
		}
		if r.property != "" {
			element += ", property " + r.property
		}
		where = append(where, element)
	}
	if r.madeBy != "" {
		where = append(where, r.madeBy)
	}
	if len(where) == 0 {
		return indented("  ", r.message) + r.after("  ")
	}
	return indented("  ", strings.Join(where, "\n")) + indented("    ", r.message) + r.after("    ")
}

// after is what follows the message of r: the repair, the list and the note.
func (r refusal) after(indent string) string {
	var out string
	if r.repair != "" {
		out = indented(indent, "repair: "+r.repair)
	}
	if len(r.items) > 0 {
		out += indented(indent, r.label+":") + indented(indent+"  ", strings.Join(r.items, "\n"))
	}
	return out + indented(indent, r.note)
}

// indented is text with indent before each line, each line ended.
func indented(indent, text string) string {
	if text == "" {
		return ""
	}
	var out strings.Builder
	for line := range strings.SplitSeq(strings.TrimSuffix(text, "\n"), "\n") {
		out.WriteString(indent + line + "\n")
	}
	return out.String()
}
