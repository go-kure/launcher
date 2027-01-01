package oam

import (
	"context"

	"github.com/go-kure/launcher/pkg/errors"
)

// CancellationBound is an ApplicationConfig that does work a context can stop:
// a fetch, or a render that fetches (go-kure/launcher#1559). On a transform
// given a TransformContext.Cancellation, the transform hands that context to the
// config a component handler returns, right after ToApplicationConfig, and to
// the config a trait adds as an application of its own, before its policy runs.
// It hands each context.Background again before it returns, so that generating
// from the finished cluster does not fail because the caller has cancelled since.
// A config that a handler puts in place of another is not handed the context.
//
// Work the context stops returns an error that matches the context's error. A
// config that implements this belongs to one transform: two
// transforms that share one config would overwrite each other's context. A
// handler that returns a wrapper around such a config forwards the method.
type CancellationBound interface {
	SetCancellation(ctx context.Context)
}

// canceled returns the error of the caller's context once it is done, and nil
// before that or where the caller gave none.
func (ctx TransformContext) canceled() error {
	if ctx.Cancellation == nil {
		return nil
	}
	return ctx.Cancellation.Err()
}

// bindCancellation hands the caller's context to config for the length of this
// transform.
func (ctx TransformContext) bindCancellation(config any) {
	if ctx.bound == nil {
		return
	}
	if b, ok := config.(CancellationBound); ok {
		// Recorded first, so a setter that panics is unbound too.
		*ctx.bound = append(*ctx.bound, b)
		b.SetCancellation(ctx.Cancellation)
	}
}

// stoppedError is what a transform or a lowering returns once the caller's
// context is done. It wraps ctxErr alone, so no refusal of a step reads as one
// of the document. stepErr, what the step under way returned, stays as text
// where it says something else: an address a fetch refused is reported in place
// of a timeout, and a person still has to read it.
func stoppedError(what string, ctxErr, stepErr error) error {
	// By text, not errors.Is: a step that wraps ctxErr may say what it was doing.
	if stepErr == nil || stepErr.Error() == ctxErr.Error() {
		return errors.Wrapf(ctxErr, "%s stopped", what)
	}
	return errors.Errorf("%s stopped: %w (%s)", what, ctxErr, stepErr.Error())
}
