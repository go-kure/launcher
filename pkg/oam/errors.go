package oam

import (
	"errors"
	"fmt"
	"slices"
)

// ErrPlatformReserved is returned when an authored component/trait property sets a
// key the target handler's schema marks PropertySchema.PlatformReserved (D3) — such
// a value is the platform's to supply.
var ErrPlatformReserved = errors.New("oam: property is platform-reserved")

// ErrReservedMetadataKey is returned when an object an application generates
// carries a label or annotation key TransformContext.ReservedMetadataKeys
// reserves. It comes from generation, not from the transform: the objects of a
// rendered chart and of a trait exist only then. The error that answers to it is
// a *ReservedMetadataKeyError, which errors.As finds and which says the owner,
// the object, the key and the entry that reserves it. A withheld one, of an
// object that can repeat a sensitive value (SensitiveRenderer), is that type too
// and says the owner and the entry, not the object or the key.
var ErrReservedMetadataKey = errors.New("oam: metadata key is reserved")

// ErrComponentLabelValue is returned when what a component generates holds the
// application or the component label's key with a value that is not the one
// launcher writes, or could not carry that one. Generation returns it for a
// value on an object and for a workload selector that requires another value or
// rules the label out; the transform returns it for a kind component's `labels`
// property that holds such a value. The error that answers to it is a
// *ComponentLabelError, which errors.As finds and which says which of the four
// it is, the component, the
// object, the path, the key and the value. A
// withheld one, of an object that can repeat a sensitive value
// (SensitiveRenderer), is that type too and says which it is, the component and
// the key, not the object, the path or the value.
var ErrComponentLabelValue = errors.New("oam: label value is not the component's")

// ErrMissingClass is matched by a refusal for a class the ClusterProfile does not
// give. The error that answers to it is a *MissingClassError, which errors.As
// finds and which says what was asked for.
var ErrMissingClass = errors.New("oam: class not given by the ClusterProfile")

// MissingClassError marks a refusal for a class the ClusterProfile does not give:
// no class of the types asked for serves the alias or has the name, none is
// listed or marked as the default where one is needed, or none signs a
// certificate that is asked for. A class that is there and lacks a setting is not
// that, and neither is an alias or a value that is wrong in itself.
type MissingClassError struct {
	// Kinds are the class types asked for, each as group/version/Kind.
	Kinds []string
	// Name is the alias or class name the refusal is about, "" where it names
	// none. Where an exposure looks for its ClusterIssuer and no class is
	// written, the alias is the one the exposure's class serves, where it serves
	// exactly one.
	Name string
	// Err is the refusal; Error returns its text unchanged.
	Err error
}

func (e *MissingClassError) Error() string { return e.Err.Error() }

func (e *MissingClassError) Unwrap() error { return e.Err }

// Is reports whether target is ErrMissingClass.
func (e *MissingClassError) Is(target error) bool { return target == ErrMissingClass }

// NewMissingClassError marks refusal as one for a class of kinds that the
// ClusterProfile does not give, under name, the alias or class name it is about.
// A lowering rule or trait handler outside this package uses it for a class it
// does not get from LoweringContext or from the trait. A nil refusal stays nil.
func NewMissingClassError(kinds []string, name string, refusal error) error {
	if refusal == nil {
		return nil
	}
	return &MissingClassError{Kinds: slices.Clone(kinds), Name: name, Err: refusal}
}

// TransformError represents a failure in the OAM-to-kure transformation pipeline.
type TransformError struct {
	Message string
	Cause   error
	// Component and Trait name what Message is about, for a caller that shows
	// Cause under it. Both are empty where Message names no component. Trait is
	// the type the author wrote, where a rule lowered a written trait.
	Component, Trait string
}

func (e *TransformError) Error() string {
	if e.Cause != nil {
		return fmt.Sprintf("%s: %s", e.Message, e.Cause)
	}
	return e.Message
}

func (e *TransformError) Unwrap() error { return e.Cause }
