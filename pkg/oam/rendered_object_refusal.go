package oam

// RenderedObjectRefusal is the refusal of an object a chart rendered, which
// errors.As finds (go-kure/launcher#2320): a hook on a list or on one of its
// items, an undeclared field of a workload or a claim, `items` on a kind that is
// no list, a document read as two kinds, a scope override the render
// contradicts, and every check of the rendered objects, the policy's included.
// A PolicyRefusal inside stays reachable, and the text is that of the error it
// wraps. Output that does not parse or decode, a field of a wrong type included,
// is a RenderedDecodeFailure and not of this type. Neither are the transform's
// later checks of the built objects, nor a chart that cannot be fetched or
// rendered.
type RenderedObjectRefusal struct{ cause error }

// NewRenderedObjectRefusal returns cause as the refusal of a rendered object,
// and nil for a nil cause.
func NewRenderedObjectRefusal(cause error) error {
	if cause == nil {
		return nil
	}
	return &RenderedObjectRefusal{cause: cause}
}

// Error returns the text of the wrapped refusal.
func (e *RenderedObjectRefusal) Error() string { return e.cause.Error() }

// Unwrap returns the wrapped refusal.
func (e *RenderedObjectRefusal) Unwrap() error { return e.cause }
