# Errors

[![Go Reference](https://pkg.go.dev/badge/github.com/go-kure/launcher/pkg/errors.svg)](https://pkg.go.dev/github.com/go-kure/launcher/pkg/errors)

The `errors` package provides structured error types and thin wrapping helpers used
across launcher. Application code is meant to use these helpers instead of calling `fmt.Errorf`
directly, so that error wrapping is consistent and machine-inspectable.

## Structured error types

`ValidationError` is returned when a semantic constraint is violated. It serves three
shapes:

- **Enum errors** (unknown value): populate `Value` + `ValidValues` via
  `NewValidationError(field, value, component, validValues)`.
- **Custom-message errors** (missing field, bad format): populate `Message`.
- **Wrapping errors**: `Cause` holds the error being reported and `Unwrap` returns it, so
  `errors.Is` and `errors.As` see through the `ValidationError`. An unresolved type
  reference, for example, matches `oam.ErrTypeReferenceUnknown`.

`ParseError` is returned when a document fails YAML parsing; it carries `Kind`,
`File`, `Line`, `Column`, and the wrapped cause (`NewParseError(...)`), and supports
`errors.Unwrap`.

`PatchError` is returned when a patch operation (`pkg/patch`) fails to apply. It carries
`Operation`, `Path`, `ResourceName`, `Reason`, and the wrapped `Cause`
(`NewPatchError(operation, path, resourceName, reason, cause)`), and supports `errors.Unwrap`.

```go
import "github.com/go-kure/launcher/pkg/errors"

return errors.NewValidationError("type", "frobnicate", "webservice",
    []string{"webservice", "worker", "cronjob"})

var ve *errors.ValidationError
if errors.As(err, &ve) {
    // inspect ve.Field, ve.ValidValues, …
}
```

## Wrapping helpers

```go
return errors.Wrap(err, "reading application file")
return errors.Wrapf(err, "accessing %q", path)
return errors.New("description of error")
return errors.Errorf("invalid value: %s", val)
```

`Wrap`/`Wrapf` return `nil` when the input error is `nil`, so they are safe to use
unconditionally.

## Help beside an error

`WithHelp` keeps beside an error what a person can be told about it: where it is, how to repair it
and a list to choose from. The error's text and `errors.Is`/`errors.As` are unchanged, so only a
caller that asks with `HelpOf` sees it.

```go
return errors.WithHelp(err, errors.Help{Repair: "give the directory of one package."})

helped, help := errors.HelpOf(err) // the innermost help, or nil, nil
```

`Help.Inline` is the part of the text that `Repair` and `Items` say again; a printer leaves it out of
the message. `Help.Message`, where set, is printed instead of the text, and `Help.Note` after the
repair and the list. `Help.ItemsArePaths` says that the items are paths below the directory the
caller named. `Help.Appended` is what a wrapper writes after the text that a printer leaves out, and
`Help.Missing` names the input that has no value.

## API overview

| Symbol | Purpose |
|--------|---------|
| `ValidationError`, `NewValidationError` | Semantic constraint violations (enum, custom, or wrapping a cause). |
| `ParseError`, `NewParseError` | YAML parse failures with location. |
| `PatchError`, `NewPatchError` | Patch operations (`pkg/patch`) that fail to apply. |
| `New`, `Errorf` | Create plain/formatted errors. |
| `Wrap`, `Wrapf` | Wrap an error with context (nil-safe). |
| `Is`, `As` | `errors.Is`/`errors.As` passthroughs for inspection. |
| `Help`, `WithHelp`, `HelpOf` | What a person is told beside an error. |

The package comment in `doc.go` gives the same summary on pkg.go.dev.
