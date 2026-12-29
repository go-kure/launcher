package model

import (
	"context"
	"testing"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam"
)

// A refusal that takes the schema check's words still matches what the output
// query's own error matched.
func TestRefusedPropertyKeepsBothErrors(t *testing.T) {
	err := error(&refusedProperty{
		checked: &oam.PropertyError{Field: "port"},
		asked:   errors.Errorf("asking: %w", context.Canceled),
	})
	var pe *oam.PropertyError
	if !errors.As(err, &pe) || pe.Field != "port" {
		t.Errorf("the error holds no *oam.PropertyError of port: %v", pe)
	}
	if !errors.Is(err, context.Canceled) {
		t.Error("the error does not match the query's own error")
	}
}
