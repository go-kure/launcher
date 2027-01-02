# Launcher Agent Instructions

This document provides comprehensive guidance for AI agents working on the Launcher codebase.

## Project Overview

Launcher is an OAM-native package manager for Kubernetes that ships as the `kurel` CLI. It provides a two-config-set model: a package config (what the application needs) and a site config (how the cluster is configured), resolving them at build time to produce ready-to-apply Kubernetes manifests.

See `docs/design.md` for the full vision and architecture.

### Technology Stack

- **Language**: Go 1.27.5
- **CLI Tool**: kurel (OAM-native package manager)
- **Build System**: Makefile + mise for cross-repo consistency
- **CI/CD**: GitHub Actions (autops-kube-kure runner)
- **Release**: GoReleaser with cosign signing and SBOM generation

### Architecture

- **Two-config-set model**: Package config (app requirements) + site config (the cluster's APIs, facts and classes)
- **Resolution**: Merge configs at build time → produce Kubernetes manifests
- **Patch library**: standalone JSONPath-based patching (`pkg/patch`), not part of the build pipeline — explicit, user-invoked resource customization
- **OAM alignment**: Follows Open Application Model semantics

## Repository Structure

The package map (every directory under `pkg/` and `cmd/`, what it owns and what it must not do) is in
[ARCHITECTURE.md](ARCHITECTURE.md), together with how data moves through a build, the rules the code
keeps and where each is enforced. A test fails when a package has no row there, so add a row in the same
change that adds a package.

Outside the code:

- `docs/`: design notes, OAM specs, workflow references
- `examples/`: example packages for `kurel` and cluster profiles
- `site/`: the Hugo documentation site (`docs-map.yaml`, `scripts/`, `content/`)
- `.github/workflows/`: CI, deploy-docs, release, pr-review
- `renovate.json`, `mise.toml`, `Makefile`: dependency, tool and build configuration
- `AGENTS.md` (this file), `.claude/`, `DEVELOPMENT.md`: contributor and agent guidance

## Development Workflow

### Setup

```bash
# Install tools via mise
mise install

# Build all executables
mise run build
# or: make build

# Run tests
mise run test
# or: make test
```

### Testing

```bash
# Run all tests
make test

# Run with verbose output
go test -v ./...

# Run tests with coverage
make test-coverage

# Run race detection tests
make test-race

# Quick test (short tests only)
make test-short

# Run integration tests
make test-integration
```

**Coverage gate:** CI's `Coverage Check` job fails below 80% total coverage
(`scripts/check-coverage.sh`). `mise run check-coverage` runs the same script locally, on a profile
of every package's tests, and is part of `mise run verify`. The local profile is taken without
`-race`, which CI's has.

### Code Quality

```bash
# Run linting
make lint

# Format code
make fmt

# Run static analysis
make vet

# Run all quality checks
make precommit
```

### Building

```bash
# Build kurel
make build
# or: make build-kurel
```

### Pre-commit Workflow

Before committing changes:

```bash
# Quick check
make check

# Or comprehensive pre-commit
make precommit
```

Both build the branch. A PR's CI builds `refs/pull/<n>/merge` — the branch merged into its
base — and stamps the check with the branch head's SHA, so a red PR can accompany a green
branch build. To rebuild the tree CI built, after pushing run `mise run verify-merge <n>`
(or `bash scripts/verify-merge.sh <n>`); exit `1` means the merge ref fails, `2` means not
computable (no merge ref, one generated for a different head, no usable Go toolchain, or its
modules cannot be fetched), never a pass.
`make verify-merge PR=<n>` runs the same check, but make reports every failure as its own
exit `2`, so use it only for pass/fail. See `docs/github-workflows.md` § Which tree a PR run builds.

## Git Workflow

- **`main` is protected** — never commit directly to `main`
- Always create a feature branch from `main` before making changes:
  ```bash
  git checkout -b <type>/<description> main
  ```
- **Branch prefixes**: `feat/`, `fix/`, `docs/`, `chore/`
- **Required CI checks** that must pass: `lint`, `test`, `build`, `pr-review / AI Code Review`
- **Merge queue**: merging goes through a GitHub merge queue (rebase method) that rebases and tests the merged result before landing — no manual rebasing needed
- **Linear history** enforced — rebase only, no merge commits
- **All conversations** must be resolved before merge
- Use `gh pr create` to open pull requests
- PR template: `.github/PULL_REQUEST_TEMPLATE.md`
- **Document-format changes**: a commit that changes the shape or meaning of a
  `launcher.gokure.dev/v1alpha1` document (a package's documents, `cluster.yaml`,
  `app.yaml`) uses the `format` scope (`feat(format):`, `fix(format):`,
  `docs(format):`) so it lands under the
  changelog's Document Format heading, and its commit subject (the only part rendered there)
  names which documents change. A breaking one (`!` after the type, or a BREAKING CHANGE
  footer) is marked `**Breaking:**` on its line, in the same heading.
  Until launcher's first stable GA release there is no format stability promise: a fix, a
  feature or a removal may change the output of, or newly reject, a `v1alpha1` document
  without a version-string move or a deprecation period, and the PR description discloses
  any output change. From that release on, `docs/oam/design-gvk.md` § Document-Format
  Lifecycle applies: the additive/breaking test, and a breaking change moves the version
  string.
  CI enforces the scope (the `issue-refs` job, `make check-format-scope`,
  `scripts/check-format-scope.sh`, go-kure/launcher#1279): a commit that changes a non-test
  file of `pkg/oam/validate.go`, `types.go`, `parser.go`, `authored.go`,
  `vocabulary.go`, `profile.go`, `profile_classes.go`, `profile_questions.go`, `class.go`, `property_validate.go`, `property_validate_authored.go`, `lowering.go`,
  `featuregate_check.go`, `in_document_collisions.go`, `controller_claims.go`,
  `reserved_metadata.go`, `rendered_reserved.go`, `object_kind_policy.go`,
  `component_ownership.go`, `component_label_check.go`, `component_label_mariadb.go`,
  `component_label_vm.go`, `transform.go`,
  `typeid.go`, `typeid_transformer.go`, `naming.go`, `naming_lowering.go`,
  `netpol_synthesis.go`, `netpol_metrics.go`, `object_metadata.go`, `object_name.go`, `part_selector.go`,
  `featuregates.go`, `service_name_gate.go`, `ordering.go`, `flux_namespace_inputs.go`, `flux_namespace_components.go`,
  `classify.go`, `sibling_group.go`, `bundle_application_names.go`,
  `cross_document_collisions.go`, `shared_routes.go`, `component_label.go`, `component_peers.go`, `force_warnings.go`,
  `handler.go`, `certificates.go`, `route_claims.go`, `path_patterns.go`,
  `contained_path.go`, `image_reference.go`, `image_reference_level.go`, `naming_engine.go`, `pipeline.go`, `pod_check.go`, `policy.go`, `scaler_targets.go`, `schema.go`,
  `shorten_name.go` (go-kure/launcher#1377: each holds a helper that a refusal elsewhere
  calls), `driver.go` (which snapshot class fits the driver of a claim), `package_build.go` or
  `package_restart.go` (what a package build refuses), or any non-test
  `.go` file under `pkg/oam/builtin/`, `pkg/oam/internal/`, `pkg/oam/model/`,
  `pkg/oam/definition/` or `pkg/internal/hostname/` other than
  `contract.go`, `doc.go` and files under `testdata/`, must
  use `feat(format)`, `fix(format)`,
  `refactor(format)` or `docs(format)`
  followed by `: ` or `!: ` (the pattern `cliff.toml` groups by; a self-test fails if the two
  differ, and `cliff.toml` drops a header without the colon). When such a
  change leaves the accepted format as it was (a comment, an error message, a refactor), the
  commit body carries `Format-Scope: none (<reason>)` and the reason must not be empty. The
  guard reads the branch's own commits, never a pull request's merge commit: CI runs it on
  `pull_request.base.sha..pull_request.head.sha` and `make check-format-scope` on
  `ISSUE_REFS_BASE..HEAD` (default `origin/main..HEAD`), and the script skips merge commits. A
  reviewer judges the scope from the pull request's own commit list too, not from one combined
  commit. A
  commit whose body carries `Format-Scope: none (<reason>)` with a non-empty reason satisfies it
  (go-kure/launcher#1728). The guard does not see a semantic change inside a counted file that the path rule cannot tell
  apart (some counted files hold Go-API refusals beside the refusals of an authored document,
  and an edit that touches only the Go-API ones takes the trailer), nor acceptance code outside
  the set (such as a file in a subdirectory of `pkg/oam/` other than `builtin/`, `internal/`,
  `model/` and `definition/`); review is the backstop for both. go-kure/launcher#1362 and
  go-kure/launcher#1367 audited every file directly under `pkg/oam/`. The files left out on
  purpose are the `LEFT_OUT_PATHS` array in `scripts/check-format-scope.sh`, with the reason
  beside each group. Every non-test `.go` file directly under `pkg/oam/` is in exactly one of
  that array and `ACCEPT_PATHS`, and the self-test fails with the file name when one is in
  neither (go-kure/launcher#1373). `cross_document_collisions.go` is in the set: its check function
  `CheckCrossDocumentCollisions` has no caller yet, but the helper `keyedObjects` beside it is
  live.

## Code Conventions

### Function Naming

- **Constructors**: `Create<Type>()`
- **Adders**: `Add<Type><Field>()`
- **Setters**: `Set<Type><Field>()`
- **Helpers**: Descriptive names for utilities

### Error Handling

Always use `github.com/go-kure/launcher/pkg/errors` in application code — never call `fmt.Errorf` directly outside of `pkg/errors` itself. The `pkg/errors` package wraps `fmt.Errorf` internally; this is correct and expected.

```go
import "github.com/go-kure/launcher/pkg/errors"

// Preferred: use the errors package
return errors.Wrap(err, "context about what failed")
return errors.Wrapf(err, "failed to process %s", name)
return errors.New("description of error")
return errors.Errorf("invalid value: %s", val)

// Discouraged: raw fmt.Errorf in application code
// return fmt.Errorf("context: %w", err)   // use errors.Wrap instead
```

### Logging

Launcher has no logging package of its own (only `pkg/patch` uses kure's `pkg/logger`). Library code under `pkg/oam` writes nothing to stdout or stderr: it
reports a non-fatal warning through the callback set with `Transformer.SetWarningHandler`, and the CLI
decides where the message goes (`pkg/cmd/kurel/build.go` prints it to `cmd.ErrOrStderr()`). The `build`
and `validate` commands write through `cmd.OutOrStdout()` and `cmd.ErrOrStderr()`, so a test can capture
their output; use the same in new commands. `version` and `completion` still write to the process streams.

### Testing Patterns

```go
func TestCreate<Type>(t *testing.T) {
    obj := Create<Type>("test")
    if obj == nil {
        t.Fatal("expected non-nil object")
    }
    // Validate required fields...
}
```

Table-driven tests for multiple inputs:

```go
func TestResolve(t *testing.T) {
    tests := []struct {
        name    string
        input   string
        want    string
        wantErr bool
    }{
        {"valid", "input", "expected", false},
        {"invalid", "bad", "", true},
    }
    for _, tt := range tests {
        t.Run(tt.name, func(t *testing.T) {
            // ...
        })
    }
}
```

A test that walks every kind and field states, in its pull request, the time it adds to
`go test -race`: CI runs the whole suite that way, and such a walk grows with every kind.
A slow test of that sort calls `t.Parallel`, so that a package's slow walks share the
runner's CPUs. A parallel test changes no process-wide state, itself or through a helper: no
package variable, and neither `t.Setenv` nor `t.Chdir`. Filling a concurrency-safe cache is
no change when the value does not depend on which test fills it.

### Documentation

- Add package documentation in `doc.go` files
- Use GoDoc conventions for function comments
- Include examples in function documentation

### Documentation sync (mandatory)

**Code and documentation changes must be in the same PR.** When you change a
package, update its `README.md` and any affected guides/site docs in the same PR;
removing or renaming a package or symbol must repoint every reference. This is the
go-kure organization documentation-sync standard (`go-kure/.github` →
`docs/standards.md`), which is CI-enforced.

`site/docs-map.yaml` is the single source of the code→docs mapping. The site mounts,
the reverse-mapping table below, and the api-reference nav are generated from or
validated against it — never hand-edit them. To change what's published, edit
`docs-map.yaml` and run `bash site/scripts/gen-docs-tables.sh`. Enforcement runs the
canonical scripts from `go-kure/.github` via composite actions (launcher no longer
vendors copies): `check-doc-sync` (structure, blocking), `check-links` (rendered
internal links, blocking), and the `doc-gate` job (a mapped package's source change
must touch its docs; bypass only via the maintainer-restricted `docs-skip` label —
adding it starts no run: re-run the failed jobs once the run has ended).

### No downstream references (mandatory)

Launcher is an open-source go-kure project and must not name downstream, closed-source
platform consumers in tracked source, docs, comments, tests, or identifiers. Reword any
such reference to a generic role (e.g. "a downstream consumer" / "the downstream runtime");
never introduce a new one. This is the go-kure organization "No Downstream References"
standard (`go-kure/.github` → `docs/standards.md`), CI-enforced here via the shared
`go-kure/.github` `check-forbidden-terms` action, which scans `--full-tree` on **every** event
(pull request and merge queue alike) so the two never diverge; the shared Release workflow's
release script runs a byte-identical vendored copy (`site/scripts/check-forbidden-terms.sh`) as a
release preflight. A legitimately unavoidable term takes an adjacent `allow-term:<word>` pragma.
The remediation runbook is `go-kure/.github` → `docs/no-downstream-references.md`.

### Issue references (mandatory)

Write every issue or PR reference with its repository: `go-kure/launcher#N` for this repository,
`owner/repo#N` for any other. A bare `#N` resolves against whichever repository the reader is in,
and `go doc`, pkg.go.dev and test output have no repository at all; an ownerless `launcher#N` or
`kure#N` names a repository but GitHub does not link it. A reference to a downstream repository is not
qualified: reword it and drop the number (see the section above).

CI-enforced by the always-on `issue-refs` job (`make check-issue-refs`, also in `make check`,
`make precommit` and `mise run verify`), which scans the whole tracked tree
(`scripts/check-issue-refs.sh`, go-kure/launcher#400). It rejects a bare `#N` of two to five digits
and an ownerless `name#N` of two to five digits (`launcher#N`, `kure#N`, also `pre-launcher#N`),
in tracked `*.go`, `*.md`, `*.sh`, `*.yml`, `*.yaml`, `*.toml` and `*.json` files. Exempt:
`CHANGELOG.md` (generated from commit subjects) and anything under a `testdata/` directory.
Ignored within a line: a Markdown link target `](...)` without whitespace or quotes (so `](#12-foo)`
and `](design.md#12-foo)` pass), a URL (`https://example.com/#12-foo`), a printf verb with the `#`
flag (`%+#12.6g`, `%#12[1]x`) and a shell prefix trim (`${port#80}`). A line that is genuinely not a reference (a quoted error
message, a fixture string, an all-digit colour such as `#123`) takes an `allow-ref` pragma
anywhere on that line.

Commit messages are covered too, so write `Closes go-kure/launcher#N`, not `Closes #N`
(go-kure/launcher#732). The same matcher scans each non-merge commit message, against the
pull request's base in CI and `ISSUE_REFS_BASE` (default `origin/main`) in
`make check-issue-refs`. It skips Renovate's commits, and a stale local `origin/main` needs a
`git fetch origin` first. In a shallow clone it exits 2 when a boundary commit lies inside the
range, the commit directly above the base included, because history cut there would read as
clean (go-kure/launcher#1303); run `git fetch --unshallow`. A boundary at the base or outside the
range is scanned.

Known gaps — the guard does not catch these, so a reviewer must:

- a single-digit `#N` or `name#N`, left alone because prose such as "step #1" or a message such
  as "resolve#2" would trip it;
- an ownerless reference to an all-numeric repository name (`123#456`), left alone because
  digits on both sides of `#` also occur in ordinary text;
- any `owner/repo#N` passes, so a reference qualified with the wrong owner or repository is not
  caught.

### Shared dependencies with kure (mandatory)

Launcher imports `github.com/go-kure/kure` and shares several third-party dependencies with
it (cert-manager, fluxcd controller APIs, cloudnative-pg, external-secrets/apis, gateway-api,
…) that launcher's own code also imports directly.

**Why it matters.** Go's Minimum Version Selection makes launcher's effective version of a
shared dep `max(launcher require, kure require)`. Launcher can therefore never fall *below*
the kure it imports (MVS pulls it up), so the only manageable direction is launcher racing
*ahead* — compiling kure's own code against a dependency version kure never released against.

**The rule.** Launcher must not *newly* lead the kure release it imports on a shared **direct**
dependency. Only deps that are direct requires of **both** go.mods are in scope; deps unique
to either repo, and indirect deps (MVS-governed — they float to the max across launcher's whole
graph), are unconstrained. Existing drift is grandfathered.

**How it's enforced.** `site/scripts/check-kure-dep-sync.sh` (Go helper in
`site/scripts/kuredepsync/`) runs in CI's `validate` job: diff-scoped and blocking on PRs /
merge-queue (fails only when a change introduces or increases the lead; the job runs there when
the change touches a Go-relevant path), `--report`-only on
push/schedule. Also wired into `make check` / `make precommit` and `mise run verify`. In
`--base` mode it fetches the base ref itself, depth-limited only when the checkout is already
shallow (CI), so a local run never turns a full clone — and with it every linked worktree —
shallow; `site/scripts/kuredepsync/wrapper_test.go` asserts a full clone stays full and a
shallow one stays shallow across a run. Renovate never proposes
these deps in the first place: `renovate.json` carries an `enabled: false` rule listing the
shared-direct set — keep that list in step with go.mod changes that add or drop a shared
direct dep (a missing entry is still caught by the CI guard, just as a red PR).

**Exception path.** Never lead unilaterally. To adopt a newer shared dep: land the matching
kure bump → cut a kure release → bump launcher's `go-kure/kure` require to it and take the
shared-dep bump together (yields no lead → guard passes).

**Replace directives.** Go applies `replace` only in the main module, so a pin in kure's
`go.mod` does not reach launcher. Launcher's `go.mod` carries the same
`sigs.k8s.io/kustomize/api` and `kyaml` `replace` lines as the kure release it imports, and a
kure bump adds, moves or drops them as that release's `go.mod` does. Kure's `k8s.io/*` block is
not copied: launcher requires those modules at the same versions itself. Launcher also carries
one line of its own, for `k8s.io/kube-openapi`, holding the version that release requires: kure
has no such line, and a kure bump that moves the require moves this one. Without them launcher
builds against a different kube-openapi (which does not compile) or kustomize than kure and
Flux. The dep-sync guard does not read `replace` lines; check them by hand on the bump.
Any `replace` also makes Go refuse `go install github.com/go-kure/launcher/cmd/kurel@<version>`,
and a module that imports launcher must carry the same lines itself. The install guide
(`site/content/getting-started/install.md`) says both: release binaries first, then a build from a
checkout, and the lines a library consumer copies.

**Commit pins.** While kure and launcher are being worked on together, `go.mod` requires a
commit of kure's `main` as a pseudo-version. At the end kure is released, `go.mod` pins that
release, and launcher is released.

### Reverse Mapping: Code to Docs

This table is generated from `site/docs-map.yaml`. Do not edit it by hand — edit the
map and run `bash site/scripts/gen-docs-tables.sh`.

<!-- BEGIN GENERATED: reverse-mapping (source: site/docs-map.yaml) -->
| Package Changed | Auto-Synced (README) | Guides to Review |
|-----------------|---------------------|------------------|
| `pkg/cmd/kurel/` | `api-reference/kurel-cli` | `api-reference/kurel-cli/what-a-build-does` |
| `pkg/errors/` | `api-reference/errors` | — |
| `pkg/patch/` | `api-reference/patch` | — |
| `pkg/discover/` | `api-reference/discover` | — |
| `pkg/discover/cluster/` | `api-reference/discover-cluster` | — |
| `pkg/oam/` | `api-reference/oam` | `api-reference/oam/pipeline`, `api-reference/oam/labels-and-ownership`, `api-reference/oam/names-and-overrides`, `api-reference/oam/parsing-and-types`, `api-reference/oam/transform-and-lowering`, `api-reference/oam/schemas-and-contract`, `api-reference/oam/policy-and-capability`, `api-reference/oam/fill-report`, `api-reference/oam/trait-documents`, `api-reference/oam/workload-traits` |
| `pkg/oam/model/` | `api-reference/oam-models` | — |
| `pkg/oam/definition/` | `api-reference/oam-definitions` | — |
| `pkg/oam/shipped/` | `api-reference/oam-shipped` | — |
| `pkg/oam/jsonschema/` | `api-reference/oam-jsonschema` | — |
| `pkg/oam/builtin/components/` | `api-reference/oam-components` | `api-reference/oam-components/common-config`, `api-reference/oam-components/policy-and-endpoints`, `api-reference/oam-components/kinds-core-workloads`, `api-reference/oam-components/kinds-networking`, `api-reference/oam-components/kinds-access-and-admission`, `api-reference/oam-components/kinds-flux`, `api-reference/oam-components/kinds-helm`, `api-reference/oam-components/kinds-monitoring`, `api-reference/oam-components/kinds-metallb`, `api-reference/oam-components/kinds-postgres`, `api-reference/oam-components/kinds-secrets-certs-backup`, `api-reference/oam-components/adding-a-kind`, `api-reference/oam-components/upstream-fields-not-read`, `api-reference/oam-components/extending`, `api-reference/oam-components/null-and-spellings`, `api-reference/oam-components/conventions` |
| `pkg/oam/builtin/traits/` | `api-reference/oam-traits` | — |
| `pkg/oam/builtin/policies/` | `api-reference/oam-policies` | — |
| `pkg/oam/builtin/registry/` | `api-reference/oam-registry` | — |
| `pkg/oam/builtin/probe/` | `api-reference/oam-probe` | — |
| `.github/workflows/` | — | `contributing/github-workflows`, `contributing/shared-workflows`, `contributing/releasing` |
<!-- END GENERATED: reverse-mapping -->

## Security Considerations

### Secret Management

- **Never hardcode secrets** in builders
- Always reference secrets through Kubernetes Secret objects
- Use `SecretKeySelector` and `LocalObjectReference` patterns

### CLI Safety

- Validate all user-provided paths before use
- Paths the operator names (`--values`, `--profile`, `-f`) and the package directory are trusted, like a
  shell redirect. A path a document names must stay inside the package, and a package holds no symlink.
  The code's `gosec` exclusions state this where it applies
- Use `gosec` exclusions only where explicitly safe (see `.golangci.yml`)

## Troubleshooting

### Common Issues

1. **Import Errors**: Check `go.mod` for correct versions
2. **Test Failures**: Ensure all required fields are set in constructors
3. **golangci-lint version mismatch**: If lint fails with "Go language version used to build golangci-lint is lower than the targeted Go version", bump the version in `mise.toml` and run `scripts/sync-tool-versions.sh` to propagate it to `Makefile`, `.github/workflows/ci.yml`, `docs/github-workflows.md` and `DEVELOPMENT.md` — `scripts/check-tool-versions.sh` (run during `precommit`) requires all five to match. When bumping Go, always check that golangci-lint is built with a compatible Go version.
4. **Stale GOPATH binaries shadowing mise**: The `lint` target prepends `GOPATH/bin` to PATH so the golangci-lint version it just verified or reinstalled against `GOLANGCI_LINT_VERSION` is always the one that runs, even when a differently-versioned binary (e.g. mise-managed) is earlier on `PATH`. If you see unexpected tool versions elsewhere, check `which <tool>` vs `mise which <tool>`.

### Debugging Tips

- Check test output for validation errors
- Verify Kubernetes API versions in dependencies

## Implementation Workflow

When implementing a GitHub issue, follow this checklist in order:

1. **Branch** — create a feature branch from latest `main` before writing any code.
2. **Validate the issue** — compare the issue description against project standards (naming conventions, error handling, package placement). Question anything that conflicts before implementing.
3. **Implement with tests** — write or update tests next to every new or changed function.
4. **Run all checks** — execute `make precommit` and fix any failures. When all checks pass, stop and ask for a user review.
5. **Iterate on review feedback** — address every comment, then return to step 4.
6. **Verify the diff** — before committing, review the full working-tree diff. If there are more changes than expected, ask the user what should be committed.
7. **Commit, push, PR** — commit with a conventional-commit message, push, and open a PR with `gh pr create`.

## Agent gates (A1–A7)

Process rules for AI agents (Claude Code, Codex, and any other). They constrain *how* work is
done and are independent of any particular tool, harness or machine — everything below is
checkable from a clone of this repository.

| Gate | Rule | Relation to the workflow above |
|---|---|---|
| **A1** | Every factual claim in a plan or review carries a `file:line` actually read this session; anything uncitable goes in an explicit `ASSUMPTIONS` list. Recompute every number from source. Never cite your own uncommitted change as evidence of existing convention — check the base branch. | Sharpens step 2 — validate the issue against real code, not against its own description |
| **A2** | Destructive operations require a *proven* dry-run, not an asserted one: print the exact command, then show the dry-run ran and what it output. A tool *accepting* `--dry-run` is not proof it honoured it. If it cannot be proven, say so and stop. | Rarely applies here (no live cluster in this repo's own scope), but binds any tooling change that touches one |
| **A3** | "Stop" / "wait" means make no further edits and no further tool calls. One-line acknowledgement only. | Step 4 already stops for review — honour it literally |
| **A4** | No merge-ready claim without per-item evidence. For launcher: `mise run verify` (tidy, lint, test, coverage, kure dep sync) or `make precommit` (no coverage check), plus code-and-docs in the same PR per `docs/standards.md`. | Step 4, with output quoted rather than asserted |
| **A5** | Re-read your own diff for the recurring defect classes: `t.Cleanup` LIFO ordering, `$?` misuse around `if ! cmd`, partial `sed` block removals, cross-test contamination from undisposed resources, and `check-kure-dep-sync` drift (this repo must not newly lead its imported kure dependency on shared direct deps). | Step 6, with a named checklist instead of a general look |
| **A6** | Any time you touch a changeset with an open PR, check for new comments or reviews since you last looked, before calling a round done. Enumerate every review thread, not just the top-level review list — a forge can carry several independent reviews over time, and an inline thread carries separate resolved/unresolved state from the review it belongs to. Per comment: push a fix commit, or state why not — silence is not a response. Mark the thread resolved once addressed. | Sharpens step 5 — "iterate on review feedback" means every thread, checked again immediately before declaring the round done, not just what was open the first time you looked |
| **A7** | No bare internal identifier (gate ID, plan step, finding, round, run ID) in a plan, review, or comment without a short subject on first use. Every issue/PR reference is the full project path plus its sigil (`owner/repo#123`), never a bare number — except inside a comment posted on that same forge project, where the surrounding page already supplies the repo. **In this repo**, per the No Downstream References standard (`docs/standards.md`), a reference to any of the forbidden downstream repo names is never qualified even to resolve ambiguity — the qualified form is still a forbidden term. Reword to a generic functional reason and drop the number instead. | Applies wherever the workflow above cites an issue or PR — step 2's issue review through step 5's feedback thread |

## Organization Resources

The go-kure org governance, design documents, and community files are maintained in
[go-kure/.github](https://github.com/go-kure/.github).

- **Design documents** (`docs/design/`):
  - [OAM Runtime](https://github.com/go-kure/.github/blob/main/docs/design/oam-runtime.md) — kurel design and architecture
  - [Package Structure](https://github.com/go-kure/.github/blob/main/docs/design/package-structure.md) — kure + launcher organization
  - [API Stability Contract](https://github.com/go-kure/.github/blob/main/docs/design/api-stability.md) — versioning, deprecation policy
  - [OCI Artifact Layout](https://github.com/go-kure/.github/blob/main/docs/design/oci-layout.md) — layout tree conventions
- **Standards**: [docs/standards.md](https://github.com/go-kure/.github/blob/main/docs/standards.md)
- **Contributing**: [CONTRIBUTING.md](https://github.com/go-kure/.github/blob/main/CONTRIBUTING.md)
- **Reusable workflows**: release (`release.yml`, `release-publish.yml`, `release-state.yml`), pr-review, claude — all
  hosted in go-kure/.github. Releasing: `docs/releasing.md`, vendored from go-kure/.github's
  `standards/release-process.md` by `scripts/vendor-guard.sh` — edit it there, never here. Shared
  workflow behaviour: `docs/shared-workflows.md`, vendored from go-kure/.github's
  `standards/github-workflows.md` by the same script — edit it there, never here
- **Reusable workflow reference**: [go-kure/.github AGENTS.md](https://github.com/go-kure/.github/blob/main/AGENTS.md)

## Questions?

Refer to:
1. `ARCHITECTURE.md` - Package map, data flows, the rules the code keeps
2. `DEVELOPMENT.md` - Detailed development workflow
3. `docs/design.md` - Full design document and vision
4. `docs/github-workflows.md` - GitHub Actions workflow reference
