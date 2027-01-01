# Development Guide

This guide covers development workflows and tooling for the Launcher project.

## Quick Start

```bash
# Get help with all available commands
make help

# Quick development cycle
make check
```

## Prerequisites

- [mise](https://mise.jdx.dev) — tool version manager
- Go 1.27.5 (managed by mise)
- golangci-lint 2.16.0 (managed by mise)

```bash
# Install mise, then:
mise install
```

## Contributing Workflow

The `main` branch is protected — all changes must go through pull requests.

### Branch Workflow

1. **Create a feature branch** from `main`:
   ```bash
   git checkout -b feat/my-feature main
   ```
   Use branch prefixes: `feat/`, `fix/`, `docs/`, `chore/`

   Changing the shape or meaning of a `launcher.gokure.dev/v1alpha1` document
   (a package's documents, `cluster.yaml`, `app.yaml`)?
   Use the `format` commit scope (`feat(format):`, `fix(format):`, `docs(format):`) — it
   groups under the changelog's
   Document Format heading. See `docs/oam/design-gvk.md` § Document-Format Lifecycle:
   until the first stable GA release, a `format` commit may change or newly reject existing
   documents if its subject (the changelog entry) names which ones and the PR description
   discloses the output change.

2. **Develop and test locally**:
   ```bash
   make check       # Quick validation
   make precommit   # Full pre-commit checks
   ```

3. **Push and create a pull request**:
   ```bash
   git push -u origin feat/my-feature
   gh pr create
   ```

   PR checks build `refs/pull/<n>/merge` (the branch merged into `main`), not the branch. If
   a check is red while `make precommit` is green on the branch, rebuild what CI built:
   `mise run verify-merge <n>` (exit `1` = merge ref fails, `2` = not computable, never a
   pass; `make verify-merge PR=<n>` gives pass/fail only, as make exits `2` on any failure). See
   `docs/github-workflows.md` § Which tree a PR run builds.

4. **Pass required CI checks**: `lint`, `test`, `build`, `pr-review / AI Code Review`

5. **Merge** via the merge queue (linear history required — rebase, no merge commits)

### Branch Protection Rules

Enforced via the `main-protection` repository ruleset:

- **Required status checks**: `lint`, `test`, `build`, `pr-review / AI Code Review`
- **Merge queue**: merging goes through a GitHub merge queue (rebase method) that rebases and tests the merged result before landing — no manual rebasing, no auto-rebase force-pushes
- **Pull requests required**: all changes must go through a PR
- **Conversation resolution**: all review threads must be resolved
- **Linear history**: enforced (rebase only, no merge commits)
- **Force pushes**: disabled
- **Branch deletion**: disabled
- **Bypass actors**: `kure-release-bot` (GitHub App) — allowed to push release commits directly

Release branches (`release/vX.Y`) have their own `release-protection` ruleset with the same rules,
required checks and bot bypass, but no merge queue: a pull request must be up to date with the
branch before it merges. See the Releasing page (`docs/releasing.md`).

## Development Workflow

### 1. Initial Setup

```bash
# Install dependencies
make deps

# Install development tools
make tools
```

### 2. Development Cycle

```bash
# Format code
make fmt

# Run quick checks (lint, vet, short tests, kure dep sync, tool pins)
make check

# Run all tests
make test

# Run tests with coverage
make test-coverage
```

### 3. Building

```bash
# Build kurel
make build
```

### Validating example manifests against flux-schema

```bash
# Build the example packages and the Application documents of
# pkg/kurel/testdata/applications and validate the output against fluxcd/flux-schema's
# default (embedded) catalog plus its ecosystem catalog (fetched from
# schemas.fluxoperator.dev — network access required). Requires the `flux` CLI
# (mise-managed, see mise.toml) — the script installs/upgrades the `schema` plugin itself.
make validate-manifests
```

This runs in CI as the non-required `validate-manifests` job (see
`docs/github-workflows.md`) — not yet in the required-checks list below while it
completes its first non-blocking cycle (go-kure/launcher#292).

### Checking documentation YAML fences

```bash
# Self-test the gate, then check every marked YAML fence in the tracked *.md files.
# Builds bin/kurel first; needs yq (mise-managed, see mise.toml).
make check-doc-fences
```

A YAML fence in the documentation is checked only when it is marked, with a `check`
attribute after the language in the fence's info string. Hugo renders the attribute as
an HTML attribute and GitHub ignores it, so the page looks the same either way:

````markdown
```yaml {check="build" profile="examples/cluster-profiles/minimal.yaml"}
```yaml {check="snippet"}
```yaml {check="template"}
````

| Mode | Use it for | The check |
|---|---|---|
| `build` | a complete `Application` or `Package` a reader can copy | the library must render an `Application` (`internal/tools/renderapp`), and `kurel build` must build a `Package`, against `profile`, a ClusterProfile path relative to the repository root (required) |
| `snippet` | a fragment: an envelope header, one stanza | well-formed YAML; not expected to be a whole document |
| `template` | a document with unresolved `${...}` placeholders | well-formed YAML; the placeholders need their values to resolve |

Unmarked fences are not checked. Mark a fence `build` whenever it is a whole
application or package: that is the only mode that runs the envelope and the handlers, and it is
what catches a defect like go-kure/launcher#417 (`traits: []` at spec level). Spaces
around `=` are allowed, as Hugo allows them. A marker that cannot be honoured fails
rather than being skipped: a `check` attribute whose value cannot be read (`{check}`,
`{check: "build"}`), an unknown mode, a marker on a non-YAML fence, a `build` fence with
no `profile` or a missing one, an unclosed fence.
Failures are reported as `<file>:<line of the opening fence>: <reason>`.

This runs in CI in the `docs-build` job (see `docs/github-workflows.md`), which runs on
documentation-only changes.

### 4. Testing

```bash
# Run all tests
make test

# Run tests with verbose output
go test -v ./...

# Run tests with race detection
make test-race

# Run only short tests (good for quick feedback)
make test-short

# Run tests with coverage report
make test-coverage

# Run benchmark tests
make test-benchmark

# Run integration tests (when available)
make test-integration
```

### 5. Code Quality

```bash
# Run all linting
make lint

# Format code
make fmt

# Run go vet
make vet

# Tidy modules
make tidy
```

## Pre-commit Workflow

Before committing changes, run:

```bash
make precommit
```

This will:
- Format code with `go fmt` and `goimports` (both leave testdata and hidden or underscore directories alone)
- Tidy modules
- Run linters
- Run all tests
- Check kure dependency sync
- Check tool-version pins (golangci-lint, govulncheck) stay consistent across Makefile, CI and docs
- Self-test `scripts/verify-merge.sh` against a throwaway fixture repository
- Run `scripts/check-pin-impact.sh`'s hermetic cases (`scripts/test/cases/`; stub `curl`, no network)

It builds the branch. A PR's CI builds the branch merged into `main`; to reproduce that tree
locally, run `mise run verify-merge <n>` after pushing.

## The list of functions

`docs/functions.yaml` says what a person can do with launcher, one function each. Every component,
trait and policy type that `kurel build` knows on its own, and every `kurel` command, belongs to one
function or stands under `internal`, with a comment above or behind the entry that says why.
`docs/functions-surfaces.txt` is the list of those types and commands. It is generated: after you add,
rename or remove one, run `mise run gen-functions`, edit `docs/functions.yaml` and commit both files.

`pkg/cmd/kurel/functions_doc_test.go` holds the two files to the code, and runs with the other tests
(`mise run verify`). The path filter in `.github/workflows/ci.yml` names the two files and the shipped
definitions, so a pull request that changes only those runs the test too. What to do when it fails:

| The message says | Do this |
|---|---|
| the list cannot be read, or holds a second YAML document | Correct the key or the value that the message names. Keep one document. |
| no function covers a type or a command | Add its path to the `surfaces` of a function, or under `internal` with the reason. |
| a prefix covers no type and no command | Remove it, or correct it. |
| two entries claim one prefix | Leave it with one of them. |
| `surfaces` are not sorted | Write them in order, one a line. |
| `does` has too many characters, or none | Write one sentence of at most 120 characters that says what a person can do. |
| `read` is wrong | Compare the sentence with the product, then write that day (YYYY-MM-DD). |
| `proof` does not name a test | Name a test that shows the function works, as `path/file_test.go:TestName`, not under `testdata` and with no part of the path starting with `_` or a dot. Build tags and nested modules are not checked: make sure `mise run verify` runs it. |
| `next` names no id | Use the id of a function or of a planned one. |
| an `id` or a `name` is missing, or an `id` is malformed or used twice | Give each entry a `name` and its own `id` (a-z, 0-9, dashes). A planned one also has an `issue`. |
| write a value in quotes | A number or a boolean stands where text is read. Quote it. |
| an `internal` entry has no reason | Say why in a comment above the entry or behind it. |
| an empty list item | Write the item, or remove the line. |
| `docs/functions-surfaces.txt` is stale | Run `mise run gen-functions` and commit the result. |

The test cannot tell that a sentence is wrong, or that a type stands under the wrong function. Read
the sentence against the product when you change what it describes.

## The vocabulary

`pkg/oam/vocabulary.go` holds every class alias and well-known cluster fact, and `docs/oam/vocabulary.md`
is written from it. After you change the table, run `mise run gen-vocabulary` and commit both files.
`pkg/oam/vocabulary_test.go` fails when the page is stale, and when an alias states no fallback or two
aliases have one meaning.

## CI/CD Pipeline

The project uses GitHub Actions workflows:

### Main CI Pipeline (`.github/workflows/ci.yml`)

- **Triggers**: Push to main/develop/`release/*`, PRs to any branch, merge_group (merge queue)
- **Jobs**: validate (lint), test (run in three parts, collected by the `test` check), security, coverage-check, build, cross-platform, analyze-changes
- **Runner**: `autops-kube-kure` (self-hosted)

### Release (`.github/workflows/release.yml`) and Release / Publish (`.github/workflows/release-publish.yml`)

Run **Release** from the Actions tab: pick the branch (`main`, or `release/vX.Y` for a patch), what
to do (`release` by default), and tick **Dry run** for a preview. It makes the release commits and
the tag, and **Release / Publish** then runs by itself on the tag. Nothing is tagged by hand. The
Releasing page (`docs/releasing.md`, shared by every go-kure repository) explains every option,
release branches, and what to do when a release fails. launcher's Publish produces the kurel
binaries for linux × amd64/arm64, checksums, an SBOM per archive and a cosign signature of the
checksums.

## Renovate Management

Dependency updates come from Renovate (`renovate.json`, extending the shared
`go-kure/.github` preset). The **Dependency Dashboard issue** is the control
surface:

- **Gated updates** (every major, all Go-toolchain updates) sit under
  *Pending Approval* — tick the checkbox to let Renovate open the PR.
  Nothing gated is ever proposed on its own.
- **Deferring an update**: leave its dashboard checkbox unticked; there is
  nothing to close. To reopen a closed/ignored update, tick its checkbox on
  the dashboard.
- **Rebasing a PR**: tick the "rebase/retry" checkbox in the PR body, or the
  per-PR entry on the dashboard. Renovate rebases on its own only when the PR
  conflicts with the base branch (`rebaseWhen: conflicted` in `renovate.json`).
  A PR that is only behind `main` stays as it is: the merge queue rebases it and
  tests the merged result. The shared preset rebases on every move of `main`;
  this repository overrides that because kure and launcher share one CI runner
  pool, and each such rebase started a full CI run.
- **Closing a PR**: closing it normally tells Renovate not to recreate that
  version; the dashboard lists it under *Closed/Ignored*.

Direct dependencies shared with the imported kure are never proposed here at
all — launcher must not lead the kure release it imports (see `AGENTS.md`
§ shared dependencies; CI enforces it via `site/scripts/check-kure-dep-sync.sh`).
The disable list lives in `renovate.json` and must be kept in step with that
guard's shared-direct set.

`k8s.io/kube-openapi` is not proposed either, by a rule of its own: it is not
shared-direct, but it has no releases, so a lone digest bump can run ahead of
`k8s.io/apimachinery` and break the build. Its build version is held by a
`replace` in `go.mod`, launcher's own, at the version kure requires (see
`AGENTS.md` § Replace directives), so its require line moves
by MVS without changing what builds. A vulnerability alert still proposes it: the
shared preset's `vulnerabilityAlerts` overrides the rule. If such a PR moves only
the require line, the `replace` still selects the build version and it fixes
nothing: check the `replace` target, and move it, in step with the version kure
requires, to take the fix.

**When `k8s.io/api` moves** (it arrives with a kure bump), re-read the feature gate
lifecycle table in `pkg/oam/featuregates.go` against the Kubernetes feature gates
reference (the Default column of each gate's version ranges): a gate that went stable
or changed its default, or a new gated field, is a row to fix or add in the same
change. The table's tests keep it and the schemas' `Gate` annotations in step with
each other, not with upstream.

## Makefile Targets Reference

### Development
- `help` - Display help message
- `info` - Display project information
- `clean` - Clean build artifacts and caches
- `gen-functions` - Write `docs/functions-surfaces.txt` (see "The list of functions")
- `gen-vocabulary` - Write `docs/oam/vocabulary.md` (see "The vocabulary")

### Dependencies
- `deps` - Download and tidy Go modules
- `deps-upgrade` - Upgrade all dependencies
- `tools` - Install development tools
- `outdated` - Check for outdated dependencies

### Building
- `build` / `build-kurel` - Build kurel executable
- `validate-manifests` - Build example manifests and validate against flux-schema
- `check-doc-fences` - Check the documentation's marked YAML fences (self-test, then the tree)
- `check-revision-shown` - Check the built site (`site/public`) shows its source commit (self-test, then the tree)
- `check-api-anchors` - Check the built site keeps the pinned API-reference anchors and has no broken fragment link, and lists every hand-written part in the docs map (self-test, then the tree)

### Testing
- `test` - Run all tests
- `test-race` - Run tests with race detection
- `test-short` - Run short tests only
- `test-coverage` - Run tests with coverage report
- `check-coverage` - Run the tests of every package with coverage (`TEST_PACKAGES` does not narrow
  it) and check the total against CI's threshold (`scripts/check-coverage.sh`, 80%; also part of
  `mise run verify`, not of `make precommit`)
- `test-benchmark` - Run benchmark tests
- `test-integration` - Run integration tests

### Code Quality
- `lint` - Run all linters
- `fmt` - Format Go code
- `vet` - Run go vet
- `tidy` - Tidy modules
- `vuln` - Run govulncheck

### CI/CD
- `check` - Quick code quality check
- `precommit` - Run all pre-commit checks
- `ci` - Run full CI pipeline
- `verify-merge PR=<n>` - Build and test the PR's merge ref (`refs/pull/<n>/merge`), the tree its CI builds
- `check-go-version` - Check that `go.mod`, `site/go.mod`, `site/scripts/kuredepsync/go.mod` and `AGENTS.md` carry the Go version of `mise.toml` (also part of `mise run verify`)
- `test-verify-merge` - Self-test `scripts/verify-merge.sh`
- `test-pin-impact` - Run `scripts/check-pin-impact.sh`'s hermetic cases and the `check-coverage` one (`bash scripts/test/run-tests.sh`)
- `test-forbidden-terms` - Self-test the guard matcher the CRD vendor scripts read (`scripts/forbidden-terms-lib.sh`) and `cliff.toml`'s changelog scrub against the forbidden-terms guard, plus its `**Breaking:**` mark on a breaking commit (`bash scripts/test/forbidden-terms-test.sh`; needs `git-cliff` on `PATH`, which mise installs)
- `test-api-anchors` - Self-test `site/scripts/check-api-anchors.sh` against throwaway built sites (`bash site/scripts/check-api-anchors-test.sh`)
- `check-issue-refs` - Reject bare `#N` and ownerless `name#N` references (self-test, the tree, then commit messages since `ISSUE_REFS_BASE`, default `origin/main`; `AGENTS.md` § "Issue references")
- `check-format-scope` - Require the `(format)` scope, or a `Format-Scope: none (<reason>)` body line, on commits that change the files deciding what `app.yaml` accepts (self-test, then commits since `ISSUE_REFS_BASE`; `AGENTS.md` "Document-format changes")

### Release
No target releases or previews a release: run the **Release** workflow, with **Dry run** ticked for
a preview (`docs/releasing.md`).
- `release-snapshot` - Test GoReleaser locally (no tag, no publish)
- `changelog-preview` - Preview unreleased entries (prints only; no target writes `CHANGELOG.md`)

## Active Linters

The `.golangci.yml` enables these linters (the full go-kure linter set):

| Linter | Category | Purpose |
|--------|----------|---------|
| `errcheck` | Default | Unchecked errors |
| `govet` | Default | Suspicious constructs |
| `ineffassign` | Default | Ineffectual assignments |
| `staticcheck` | Default | Comprehensive static analysis |
| `unused` | Default | Unused code |
| `bodyclose` | Required | HTTP response body closed |
| `durationcheck` | Required | time.Duration mistakes |
| `errorlint` | Required | Error wrapping issues |
| `exhaustive` | Required | Exhaustive enum switches |
| `misspell` | Required | Common misspellings |
| `nilerr` | Required | Nil error returns |
| `unconvert` | Required | Unnecessary conversions |
| `whitespace` | Required | Unnecessary whitespace |
| `gosec` | Optional | Security checks |

Formatters: `gofmt`, `goimports` (with `github.com/go-kure/launcher` as local prefix).

## Troubleshooting

### Build Issues

```bash
# Clean everything and rebuild
make clean
make build

# Check Go installation and environment
make info
```

### Test Failures

```bash
# Run tests with verbose output for more details
go test -v ./...

# Run specific test
go test -v ./pkg/specific/package -run TestSpecific
```

### Dependency Issues

```bash
# Update dependencies
make deps-upgrade

# Check for outdated or vulnerable dependencies
make outdated
make vuln
```
