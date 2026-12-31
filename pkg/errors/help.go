package errors

import stderrors "errors"

// Help is what a refusal says to the person who reads it, beside its text. A
// command prints it; Error() of the refusal is not changed by it.
type Help struct {
	// Component, Trait and Property say where the refusal is, where no error type
	// of the chain says it. Where says who wrote a value, such as a flag.
	Component, Trait, Property, Where string
	// Message, where set, is what a person is told is wrong, in place of the
	// text of the refusal.
	Message string
	// Inline is the part of the refusal's text that ListLabel and Items, or
	// Repair, say again, so that it is left out where they are printed.
	Inline string
	// Appended is what a wrapper writes after the refusal's text and the help
	// says in another place, so that it is not printed twice. Any other text a
	// wrapper writes after the refusal is printed.
	Appended string
	// Missing is the input that has no value, where that is the refusal, for a
	// command that takes values another way.
	Missing string
	// ListLabel names Items.
	ListLabel string
	Items     []string
	// ItemsArePaths says that Items are paths below the directory the caller
	// named, for the caller to join to it.
	ItemsArePaths bool
	// Repair says what to change. It holds no value an author wrote unless the
	// text of the refusal holds it too.
	Repair string
	// Note is printed after the repair and the list.
	Note string
}

type helpedError struct {
	err  error
	help Help
}

func (e *helpedError) Error() string { return e.err.Error() }

func (e *helpedError) Unwrap() error { return e.err }

// WithHelp returns err with help. Its text, and what errors.Is and errors.As
// find in it, are those of err. A nil err gives nil.
func WithHelp(err error, help Help) error {
	if err == nil {
		return nil
	}
	return &helpedError{err: err, help: help}
}

// HelpOf returns the help nearest the cause of err, and the error it was added
// to. help is nil where no error of the chain has help. A caller that learns
// more about the refusal on its way up may add to what help points at.
func HelpOf(err error) (helped error, help *Help) {
	for err != nil {
		if h, ok := err.(*helpedError); ok { //nolint:errorlint // each link of the chain is read
			helped, help = h.err, &h.help
		}
		// A join of one error is a link of the chain too.
		if join, ok := err.(interface{ Unwrap() []error }); ok && len(join.Unwrap()) == 1 { //nolint:errorlint // as above
			err = join.Unwrap()[0]
			continue
		}
		err = stderrors.Unwrap(err)
	}
	return helped, help
}
