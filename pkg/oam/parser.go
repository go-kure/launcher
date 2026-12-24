package oam

import (
	"bytes"
	stderrors "errors"
	"fmt"
	"io"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/go-kure/launcher/pkg/errors"
)

// Parse parses an Application YAML document in strict mode.
// Unknown fields are rejected; the document is semantically validated before returning.
func Parse(data []byte) (*Application, error) {
	var app Application

	if err := checkApplicationKeys(data); err != nil {
		return nil, err
	}

	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)

	if err := dec.Decode(&app); err != nil {
		return nil, yamlParseError(err)
	}

	if err := validate(&app); err != nil {
		return nil, err
	}

	return &app, nil
}

// ParseMulti parses a multi-document YAML stream. Each document is validated
// independently. Returns an error if no documents are found or any document fails.
func ParseMulti(data []byte) ([]*Application, error) {
	if err := checkApplicationKeys(data); err != nil {
		return nil, err
	}

	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)

	var apps []*Application
	for {
		var app Application
		if err := dec.Decode(&app); err != nil {
			if stderrors.Is(err, io.EOF) {
				break
			}
			return nil, yamlParseError(err)
		}
		if err := validate(&app); err != nil {
			return nil, err
		}
		apps = append(apps, &app)
	}

	if len(apps) == 0 {
		return nil, errors.NewParseError("Application", "", 0, 0,
			fmt.Errorf("no documents found"))
	}
	return apps, nil
}

// ParseWithExtraTraitTypes is like Parse but also accepts custom Trait Kind names
// from CapabilityDefinition files so they pass validation.
func ParseWithExtraTraitTypes(data []byte, extraTraitTypes []string) (*Application, error) {
	var app Application

	if err := checkApplicationKeys(data); err != nil {
		return nil, err
	}

	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)

	if err := dec.Decode(&app); err != nil {
		return nil, yamlParseError(err)
	}

	custom := make(map[string]bool, len(extraTraitTypes))
	for _, t := range extraTraitTypes {
		custom[t] = true
	}

	if err := validateWithCustomTraits(&app, custom); err != nil {
		return nil, err
	}

	return &app, nil
}

// ParseWithExtraTypes is like ParseWithExtraTraitTypes but also accepts a
// LowerableTypes set (lowering.go): a document kind, Component Kind, or Trait Kind
// claimed by a registered lowering rule passes validation even though it is not a
// dispatchable Kind, because the lowering fixpoint removes it before dispatch ever
// sees it. Pass Transformer.LowerableTypes() from the transformer that will lower the
// parsed document.
//
// The set also carries the Component Kinds that transformer was given with
// RegisterAuthoredComponent. Such a Kind is dispatchable, so the check of which
// Component Kinds a trait supports applies to it here.
//
// The channel is strictly additive and per position: with an empty LowerableTypes this
// is ParseWithExtraTraitTypes exactly, and a name claimed for one position never
// widens another. Decoding is unchanged — still strict, KnownFields(true) — so a kind
// whose authored fields do not fit ApplicationSpec cannot be admitted here at all; it
// belongs to the raw entry point instead (RawDocumentLoweringRule, lowering_raw.go).
func ParseWithExtraTypes(data []byte, extraTraitTypes []string, lowerable LowerableTypes) (*Application, error) {
	var app Application

	if err := checkApplicationKeys(data); err != nil {
		return nil, err
	}

	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)

	if err := dec.Decode(&app); err != nil {
		return nil, yamlParseError(err)
	}

	custom := make(map[string]bool, len(extraTraitTypes))
	for _, t := range extraTraitTypes {
		custom[t] = true
	}

	if err := validateWithExtraTypes(&app, custom, toTypeSet(lowerable.authoredHandlerTypes), toTypeSet(lowerable.policyHandlerTypes), lowerable); err != nil {
		return nil, err
	}

	return &app, nil
}

// MustParse parses an Application YAML document and panics on error.
// Use only in tests or initialization code where errors are truly unexpected.
func MustParse(data []byte) *Application {
	app, err := Parse(data)
	if err != nil {
		panic(err)
	}
	return app
}

// ParsePackage parses a kurel.yaml Package document in strict mode.
// Unknown fields are rejected; the document is semantically validated before returning.
// YAML decode failures return *errors.ParseError; semantic failures return *errors.ValidationError.
func ParsePackage(data []byte) (*Package, error) {
	var pkg Package

	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)

	if err := dec.Decode(&pkg); err != nil {
		return nil, packageParseError(err)
	}

	if err := validatePackage(&pkg); err != nil {
		return nil, err
	}

	return &pkg, nil
}

// checkApplicationKeys is CheckMapKeys with the refusal of an Application document.
func checkApplicationKeys(data []byte) error {
	if line, err := CheckMapKeys(data); err != nil {
		return errors.NewParseError("Application", "", line, 0, err)
	}
	return nil
}

// packageParseError converts a yaml decode error into a ParseError for Package documents.
// Parallel to yamlParseError but uses "Package" as the document kind.
func packageParseError(err error) *errors.ParseError {
	var typeErr *yaml.TypeError
	if stderrors.As(err, &typeErr) && len(typeErr.Errors) > 0 {
		line := extractYAMLLine(typeErr.Errors[0])
		return errors.NewParseError("Package", "", line, 0, err)
	}
	return errors.NewParseError("Package", "", 0, 0, err)
}

// yamlParseError converts a yaml decode error into a ParseError,
// extracting line information from yaml.TypeError when available.
func yamlParseError(err error) *errors.ParseError {
	var typeErr *yaml.TypeError
	if stderrors.As(err, &typeErr) && len(typeErr.Errors) > 0 {
		line := extractYAMLLine(typeErr.Errors[0])
		return errors.NewParseError("Application", "", line, 0, err)
	}
	return errors.NewParseError("Application", "", 0, 0, err)
}

// extractYAMLLine parses the line number from a yaml.TypeError error string.
// yaml.TypeError strings have the form "line N: <message>".
func extractYAMLLine(s string) int {
	rest, ok := strings.CutPrefix(s, "line ")
	if !ok {
		return 0
	}
	numStr, _, ok := strings.Cut(rest, ":")
	if !ok {
		return 0
	}
	n, err := strconv.Atoi(strings.TrimSpace(numStr))
	if err != nil {
		return 0
	}
	return n
}
