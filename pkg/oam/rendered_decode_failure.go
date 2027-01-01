package oam

// RenderedDecodeFailure is the failure of a chart's rendered output to parse or
// decode, which errors.As finds (go-kure/launcher#2330): text that is no YAML or
// JSON, a document or a list item that cannot be read, a value a field's type
// does not take, and whatever else the manifest parser refuses, as an item of
// another kind in a typed list. A list item that is read and then refused by
// launcher's checks is a RenderedObjectRefusal, and no error is of both types.
// The text is that of the error it wraps. A chart that cannot be fetched or
// rendered is not of this type.
type RenderedDecodeFailure struct{ cause error }

// NewRenderedDecodeFailure returns cause as the failure to decode a chart's
// rendered output, and nil for a nil cause.
func NewRenderedDecodeFailure(cause error) error {
	if cause == nil {
		return nil
	}
	return &RenderedDecodeFailure{cause: cause}
}

// Error returns the text of the wrapped failure.
func (e *RenderedDecodeFailure) Error() string { return e.cause.Error() }

// Unwrap returns the wrapped failure.
func (e *RenderedDecodeFailure) Unwrap() error { return e.cause }
