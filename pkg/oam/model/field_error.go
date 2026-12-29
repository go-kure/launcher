package model

import (
	stderrors "errors"
	"strings"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam"
)

// FieldError is a refusal of one field of a document that a loader or a compile read.
// Its text is that of Err. errors.As gives the field to a caller that holds the document.
type FieldError struct {
	// Path is the field as the text spells it, such as "spec.inputs.image.default" or
	// "spec.components[0].properties.image".
	Path string
	// Line is the line the text itself names, of the bytes that were read, and 0 where
	// it names none.
	Line int
	Err  error
}

func (e *FieldError) Error() string { return e.Err.Error() }

// Unwrap gives Err, so errors.Is matches what it matches.
func (e *FieldError) Unwrap() error { return e.Err }

// invalidAt is invalid for a refusal that names line, of the bytes that were read.
func invalidAt(path string, line int, msg string, args ...any) error {
	return &FieldError{Path: path, Line: line,
		Err: errors.Errorf("%w: %s: line %d: %s", ErrInvalid, path, line, errors.Errorf(msg, args...))}
}

// refused is a refusal of pkg/oam, made at path or below it.
func refused(path string, err error) error {
	var pe *oam.PropertyError
	if stderrors.As(err, &pe) && strings.HasPrefix(pe.At(), path) {
		path = pe.At()
	}
	return &FieldError{Path: path, Err: errors.Errorf("%w: %s", ErrInvalid, err.Error())}
}
