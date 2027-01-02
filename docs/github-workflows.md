# GitHub Workflows Documentation

This document provides an overview of all GitHub Actions workflows used in the launcher project.

**Last Updated:** 2026-09-30

---

## Workflow Summary

| Workflow | File | Triggers | Purpose |
|----------|------|----------|---------|
| [CI](#ci-workflow) | `ci.yml` | push, PR, merge_group, schedule, manual | Testing, linting, building, cross-platform binaries |
| [Deploy Docs](#deploy-docs-workflow) | `deploy-docs.yml` | push to main (docs paths), `workflow_dispatch` | Multi-version docs deployment |
| [Release](#releasing) | `release.yml` | manual | The one manual release workflow: release, promote, or start the next version |
| [Release / Publish](#releasing) (automatic on tag) | `release-publish.yml` | tag push, `workflow_dispatch` | GoReleaser (kurel binaries, checksums, SBOM, cosign signature), docs deploy, proxy refresh |
| [Release / State](#releasing) | `release-state.yml` | `workflow_dispatch` (tag) | Read-only report of what a tag's publish run did, in the job summary |
| [PR Review](#pr-review-workflow) | `pr-review.yml` | pull_request, merge_group | Two-pass AI code review via claude-max-proxy |
| [Claude](#claude-workflow) | `claude.yml` | issue and conversation-comment events mentioning `@claude` | @claude AI assistant |

The last five workflows are thin callers that delegate to reusable workflows in
[go-kure/.github](https://github.com/go-kure/.github). See
[go-kure/.github AGENTS.md](https://github.com/go-kure/.github/blob/main/AGENTS.md)
for their full documentation.

---

## CI Workflow

**File:** `.github/workflows/ci.yml`
**Name:** `CI`

### Triggers

- Push to: `main`, `develop`, `release/*`
- Pull requests to any branch — on `opened`, `synchronize`, `reopened` and `unlabeled`. There is no
  base-branch filter: a cherry-pick PR to a `release/vX.Y` branch needs the same required
  `lint`/`test`/`build` checks as a PR to `main`. Adding a label starts no run; see
  [Override labels](#override-labels).
- Merge group (merge queue's temporary branch — required checks must report here)
- Schedule: 4am UTC daily (catch external changes)
- Manual dispatch

### Override labels

**Adding a label starts no run** (go-kure/kure#1504). With `labeled` declared, a label added
seconds after a push started a second run for the same commit; [concurrency](#concurrency) cancelled
the first, and a run cancelled before a job started cannot be re-run, which left a green PR blocked.

So an override label (`pin-impact-ack`, `docs-skip`) takes effect when somebody evaluates the failed
gate again: add the label, wait for the run to end, then re-run its failed jobs
(`gh run rerun <run-id> --failed`, or "Re-run failed jobs" in the Actions UI). That runs the failed
gate and `build`, not the whole suite, and both gates read the labels live. The gate's own output says
the same. On a fork PR, `pin-impact-ack` is never honoured. `docs-skip` is: a maintainer adds it and re-runs the
failed jobs, as on any other pull request.

**Removing a label still starts a run** (`unlabeled`), so that removing an override turns a green
`build` red without anybody acting. It does so for every label, not only the two override ones. The
one exception is CI's own removal of a stale `pin-impact-ack`: it is made with the workflow token,
which starts no run.

Skipping jobs for ordinary labels instead would not be safe: a job skipped by its condition counts as
passed, and only the newest run of a workflow on a commit counts for a required check.

### Concurrency

Uses `github.ref` to cancel superseded runs on the same branch or PR:

```yaml
concurrency:
  group: ci-${{ github.ref }}
  cancel-in-progress: true
```

A push while a run is going supersedes it, and so does removing a label; labels added when a bot
opens a PR start nothing. The `build` gate does not start in
a run cancelled before it (`if: ${{ !cancelled() }}`), so a superseded run reports `build` as
cancelled and not failed; a `build` that already finished keeps its result. A failed job still runs
the gate and it still fails; a job skipped where the script allows it stays accepted, as before
(go-kure/.github#398).

### Job Dependency Graph

```
┌────────────────────┐
│   lint             │  ← Fast checks: go-version, fmt, tidy, vet, lint
└─────────┬──────────┘
          │
     ┌────┴────┐
     ▼         ▼
┌────────┐ ┌──────────┐
│  test  │ │ security │  ← Tests (three parts, then `test`) + govulncheck (parallel)
└───┬────┘ └──────────┘
    │
    ▼
┌──────────────────┐
│  coverage-check  │  ← 80% threshold enforcement
└──────┬───────────┘
       │
  ┌────┴────┐
  ▼         ▼
┌───────┐  ┌────────────────┐
│ build │  │ build-binaries │  ← kurel binary (linux/amd64)
└───────┘  └────────┬───────┘
                    │
                    ▼ (main / release/* only)
           ┌─────────────────┐
           │ cross-platform  │  ← linux amd64/arm64 matrix build
           └─────────────────┘

validate-manifests  ← kurel build and renderapp + flux-schema validate (non-blocking, not in `build`'s gate)

docs-build  ← Hugo build and docs checks; a PR runs it when a docs path changes, every merge-queue
              group, push and schedule run it; it is in `build`'s gate

PR-only job (non-blocking):
┌─────────────────┐
│ analyze-changes │
└─────────────────┘

PR and merge-queue job (no needs):
┌─────────────┐
│ pin-impact  │  ← still feeds `build`
└─────────────┘
```

On `merge_group` events (merge queue), `build` and, when the group changes a Go-relevant
path, `lint` and `test` run against the queue's temporary branch — the merged result — before the
PR is allowed to land. `detect-changes` runs the
same path filter as on a PR, diffed from the merge base of the group head with the branch the
group merges into, so it covers every entry of the group that is not on the branch yet. A group
that changes no Go-relevant path skips `lint`, the test parts, `test`, `Security`, `Build kurel` and
`validate-manifests`. `docs-build` still runs on every `merge_group`, because its full-tree
forbidden-terms guard is the queue's backstop for a pull request that skipped it. A job skipped
by its own `if:` reports success, so the required checks still report. `build` fails when `detect-changes`
fails, so a failed filter cannot pass as a skip. `pin-impact` is skipped
on a push; on a merge-queue run it checks only that the merged tree's `go-kure/.github` pins agree
(see the pin-impact gate below).

### Which tree a PR run builds

On `pull_request` events, `actions/checkout` checks out `refs/pull/<N>/merge`: the branch
merged into its base, not the branch. Yet every check run on the PR is stamped with the
**branch head's** SHA. A red PR check can therefore name a commit that builds green — a
textually clean merge can still fail to compile, for example when `main` grew a call site to
a helper the branch removed. Checking out the SHA on the check and rebuilding it does not
reproduce that failure; rebuilding the merge ref does:

```bash
mise run verify-merge <n>       # or: bash scripts/verify-merge.sh <n>
```

`scripts/verify-merge.sh` fetches `refs/pull/<n>/merge`, extracts it into a throwaway
directory, fetches its modules (`go mod download`) and runs `go build ./...` and
`go test ./...` there, leaving the working tree untouched. Run it from the PR's branch after
pushing. Exit `0` is green, `1` means the merge ref fails to build or test, and `2` means
**not computable** — the PR has no merge ref (it is closed or conflicts with its base), the
ref was generated for a different head than the local `HEAD` (GitHub regenerates it a few
seconds after each push), `go` is not on `PATH`, or `go mod download` fails in the merged
tree (the local toolchain cannot run its `go.mod`, e.g. under `GOTOOLCHAIN=local`; the module
proxy or network is unreachable; a requirement cannot be fetched at all). `2` never reads as
a pass. The download runs against a copy of `go.mod`/`go.sum`, so the build still sees the
`go.sum` the ref carries, as CI does.
`make verify-merge PR=<n>` runs the same script but is pass/fail only: make exits with its own
`2` on any recipe failure, so a failing merge ref and a not-computable one look alike there.
The merge ref reflects the base as of GitHub's last computation, which is what the PR run
built; the merge queue re-tests against the current `main` before anything lands, so this is
a local diagnostic, not a gate that protects `main`. The `lint` job runs its fixture
self-test (`make test-verify-merge`).

### Jobs Detail

| Job | Check Name | Timeout | Dependencies | Purpose |
|-----|------------|---------|--------------|---------|
| `changes` | `detect-changes` | 2 min | — | Path filter: the `go:` output controls downstream jobs on a PR and in the merge queue, the `docs:` output controls `docs-build` on a PR only (push, schedule and manual runs run them all) |
| `validate` | `lint` | 40 min | changes | go-version, fmt, tidy, vet, lint (`make lint` gives golangci-lint a 25-minute deadline; setup before it took up to about 12 minutes on a slow runner), tool-version parity (golangci-lint pin across Makefile/ci.yml/docs), govulncheck doc parity, verify-merge self-test, `check-pin-impact.sh` cases (`make test-pin-impact`); diff-based lint on PRs |
| `test-parts` | `test (components)`, `test (model-registry)`, `test (rest)` | 100 min each | changes | Unit tests with race detection and coverage (`-race`), CGO enabled, in [three parts](#the-three-test-parts) |
| `test` | `test` | 10 min | changes, test-parts | The required check: fails unless every part succeeded, and joins the parts' coverage profiles |
| `security` | `Security` | 25 min | changes | govulncheck (symbol scan, allowlist-gated), outdated deps check, sensitive file scan (the limit leaves room for a slow Go modules cache restore, go-kure/kure#1377) |
| `action-pins` | `action-pins` | 2 min | — | Fails if any third-party `uses:` ref is not pinned to a 40-char commit SHA (`go-kure/.github` composite action) |
| `issue-refs` | `issue-refs` | 2 min | — | Self-tests then runs `scripts/check-issue-refs.sh` over the whole tracked tree, and on a pull request over its commit messages: rejects a bare `#N` or an ownerless `name#N` reference (go-kure/launcher#400, go-kure/launcher#732; `make check-issue-refs`). Also self-tests `scripts/check-format-scope.sh` and, on a pull request, requires the `(format)` scope on commits that change what `app.yaml` accepts (go-kure/launcher#1279; `make check-format-scope`) |
| `coverage-check` | `Coverage Check` | 10 min | test | 80% threshold (`scripts/check-coverage.sh`, after its self-test; a missing artifact only warns), PR sticky comment (same-repository PRs only: a fork PR has a read-only token, so the comment step is skipped while the threshold check still applies) |
| `build-binaries` | `Build kurel` | 25 min | changes, test | Build `kurel` linux/amd64 binary; uploaded as artifact (the limit leaves room for a slow Go modules cache restore, go-kure/kure#1377) |
| `docs-build` | `docs-build` | 25 min | changes | Hugo site build for docs; go build (fence check) + Hugo caches; runs the shared No-Downstream-References guard (`check-forbidden-terms` action, `--full-tree`) + a vendored-copy drift check + the forbidden-terms self-test of the CRD vendor scripts' matcher and `cliff.toml`'s scrub, run with git-cliff installed at `mise.toml`'s pin by the release installer from the same go-kure/.github checkout (`make test-forbidden-terms`) + the canonical `check-doc-sync`/`check-links` actions (structure + rendered-link check) + the documentation YAML fence check (`make check-doc-fences`) + the source-revision check on the built site (`make check-revision-shown`) + the API-reference anchor and fragment-link check on the built site (`make check-api-anchors`) |
| `pin-impact` | `pin-impact` | 3 min | — | On a merge-queue run, only checks that every `go-kure/.github` reference in the merged tree pins the same commit. On a PR, renders and gates on the real impact of a `go-kure/.github` pin bump: resolves each referenced action's `$GITHUB_ACTION_PATH` script (and the siblings those `source` or run), intersects against the compare diff, fails if a consumed path changed and refuses any shape it cannot resolve (go-kure/launcher#358) |
| `build` | `build` | 1 min | changes, validate, test, build-binaries, docs-build, coverage-check, action-pins, security, pin-impact, issue-refs | Aggregation gate (`if: ${{ !cancelled() }}`, so it does not start in a run cancelled before it) |
| `cross-platform` | `Cross-Platform Build` | 25 min | build-binaries | Matrix: linux × amd64/arm64 (main + release/* only); the limit leaves room for a slow Go modules cache restore (go-kure/kure#1377) |
| `validate-manifests` | `validate-manifests` | 30 min | changes | `kurel build` of the example packages and `renderapp` of the `pkg/kurel/testdata/applications` documents, then `flux schema validate` against the `default` (embedded) and `ecosystem` (schemas.fluxoperator.dev) catalogs; `continue-on-error: true`, not in `build`'s gate (go-kure/launcher#292) |
| `analyze-changes` | `Analyze Changes` | 5 min | — | Changed files summary, breaking change warning for pkg/ (PR only) |

### The three test parts

The tests run in three jobs side by side. `components` is `./pkg/oam/builtin/components`, the
package that takes longest; `model-registry` is `./pkg/oam/model`,
`./pkg/oam/builtin/registry`, `./pkg/cmd/kurel` and `./pkg/oam/builtin/traits`; `rest` is every
other package of `go list ./...`, so a new package lands there by itself. `go test` gives the
packages listed first priority, so a part lists its longest packages first. Each part prints the
seconds its `go test` took and uploads its log as `test-log-<part>` (also after a failure); a
successful part uploads `coverage-<part>`. Both uploads are best effort.

The required check is still named `test`, and it fails when a part did not succeed. It does not
start in a run that is already cancelled. It is skipped when `detect-changes` did not succeed
(`build` fails then), or when a pull request or merge-queue run changes no Go-relevant path; a
push, scheduled or manual run tests whatever changed.

| Case | `test (…)` | `test` |
|---|---|---|
| All parts pass | success | success |
| A part fails or times out | failure or cancelled | failure |
| The run is cancelled | cancelled | cancelled, which satisfies no required check |
| A pull request or merge-queue run with no Go-relevant change | skipped | skipped |

It runs with `!cancelled()` because a job whose dependency failed is otherwise skipped, and a
required check accepts a skipped job. It joins the three coverage profiles into the `coverage`
artifact. Each package is in one part and no `-coverpkg` is set, so no block is counted twice.
When a part's profile is missing or a download fails, it uploads nothing, and `coverage-check`
warns.

### Cross-Platform Matrix

Runs on main and `release/*` branches only (not PRs):

| OS | amd64 | arm64 |
|----|-------|-------|
| linux | ✅ | ✅ |

### Configuration

- Go Version: read from `mise.toml` (single source of truth)
- yq / lychee / Flux CLI versions: read from `mise.toml` at run time, same pattern as Go — no
  hand-copied literal exists in any workflow to fall out of sync
- Golangci-lint Version: `v2.16.0`
- govulncheck Version: `v1.11.0` (pinned via the `GOVULNCHECK_VERSION` workflow env)
- Coverage Threshold: `80%` total, set in `scripts/check-coverage.sh`, which `mise run check-coverage`
  (part of `mise run verify`) runs on a local profile; `scripts/check-coverage-test.sh` pins its
  verdicts
- Test Timeout: `60m` per test binary (the test parts' `go test -timeout`); `TEST_TIMEOUT` in the
  `Makefile` is the local copy and matches it. It is a hang guard, not a speed budget: `pkg/kurel`
  has passed in 651 s to 1820 s under `-race` in CI and in other runs was still running at 2100 s,
  and the job's `timeout-minutes` bounds the whole run

### Features

- **No-Downstream-References guard** — `docs-build` runs the shared guard and byte-compares the
  three vendored copies (`site/scripts/check-forbidden-terms.sh`, `docs/releasing.md`,
  `docs/shared-workflows.md`), which `scripts/vendor-guard.sh` re-vendors at the guard's pin; the
  mechanism is on the Shared Workflows page (`docs/shared-workflows.md`, vendored from
  `go-kure/.github`)
- **Doc-sync checks** — `docs-build` and `doc-gate` run the shared `check-doc-sync`, `check-links`
  and `check-doc-gate` actions; see the Shared Workflows page
- **Documentation YAML fence check** — `docs-build` runs `make check-doc-fences`
  (`site/scripts/check-doc-fences.sh`, go-kure/launcher#442), which checks every YAML fence
  marked with a `check` attribute in its info string and reports a failing fence as
  `file:line`. `build` fences must build against their named `profile` (an `Application` through
  the library, a `Package` with `kurel build`); `snippet` and
  `template` fences must be well-formed YAML. Unmarked fences are not checked, so adding a page
  cannot break the build. It runs in `docs-build`, not `lint`, so a documentation-only change
  cannot skip it; `Makefile`, `go.mod` and `go.sum` are in the `docs:` path filter because the
  check builds `kurel` and `renderapp`. The target runs the gate's self-test
  (`site/scripts/check-doc-fences-test.sh`) first — broken-fence fixtures that must fail, plus the
  quickstart with `traits: []` re-introduced at spec level (go-kure/launcher#417) — so a gate that
  can no longer fail goes red as well. Marker syntax: `DEVELOPMENT.md` § "Checking documentation
  YAML fences"
- **Source-revision check** — `docs-build` runs `make check-revision-shown` right after the Hugo
  build (go-kure/launcher#1336). The built site shows the commit it came from: the sidebar footer
  of every page reads `Version <label>, built from commit <sha>` and links the commit. The commit
  is `git rev-parse --short HEAD`, which `scripts/gen-versions-toml.sh` writes into the overlay as
  `commitSha`. The gate (`site/scripts/check-revision-shown.sh`) reads the home page and one nested
  page of `site/public`. It fails on a missing line, on another commit or label, and on an overlay
  that carries a commit other than HEAD's, and it reports the overlay cause apart from a missing
  line. The target runs the gate's self-test (`site/scripts/check-revision-shown-test.sh`) first,
  so a gate that can no longer fail goes red as well.
- **API-reference anchor check** — `docs-build` runs `make check-api-anchors` after the source-revision
  check (go-kure/launcher#1335). The check reads the built site. First, each anchor in
  `site/api-reference-anchors.txt` must exist on its page. The list holds the heading ids of the
  two API-reference pages before they were split, so a link from outside that names an old section
  still lands on a page that has it. Second, every link with a `#fragment` on every built page must
  point at an id that exists on the target page. The shared link check does not read fragments.
  In the API reference, use repository-root Markdown links for package READMEs and hand-written
  pages, for example `/pkg/oam/model/README.md` or `/site/content/api-reference/oam/pipeline.md`.
  GitHub opens the file on the current ref. Hugo uses `site/docs-map.yaml` for mounted READMEs
  and renders the link under the current build's base URL, retaining its fragment. The API
  reference render hook rejects hard-coded launcher API URLs during the build, including those
  without a fragment. CI exercises that hook with development and release base URLs.
  The anchor checker counts links outside the build without fetching them. Third, every hand-written
  part of an API-reference page (`site/content/api-reference/<package>/<part>.md`) must be a `guides` entry of a package in
  `site/docs-map.yaml`. The doc gate counts a guide as the package docs and counts nothing else.
  The target runs the self-test (`site/scripts/check-api-anchors-test.sh`) first, so a check
  that can no longer fail goes red as well.
- **Issue-reference guard** — `issue-refs` runs `make check-issue-refs`'s first two steps
  (go-kure/launcher#400): the self-test (`scripts/check-issue-refs-test.sh`, fixtures that must
  fail and must pass, each in a throwaway git repository), then `scripts/check-issue-refs.sh` on
  the tracked `*.go`, `*.md`, `*.sh`, `*.yml`, `*.yaml`, `*.toml` and `*.json` files. It rejects a
  bare `#N` of two to five digits and an ownerless `name#N` such as `launcher#N` or `kure#N`,
  because neither is a reference that `go doc`, pkg.go.dev or GitHub can resolve or link. It
  scans the whole tree rather than the changed lines, and has no path filter, so a PR and the
  merge queue get the same result. Exempt: `CHANGELOG.md` (generated from commit subjects),
  anything under a `testdata/` directory, and any line carrying `allow-ref`; within a line,
  Markdown link targets `](...)`, URLs, printf verbs with the `#` flag and shell prefix trims
  `${name#...}` are ignored. On a pull request a third step scans the PR's own commit messages
  (`--commits <base.sha> --head <head.sha>`, go-kure/launcher#732) with the same matcher,
  skipping Renovate's commits; push and merge-queue runs skip it, because a rebase keeps each
  message and the PR run already checked it. `make check-issue-refs` runs the same scan locally
  against `ISSUE_REFS_BASE` (default `origin/main`). In a shallow clone, a boundary commit
  inside the scanned range makes the commit scan exit 2 (`git fetch --unshallow`), because
  `git rev-list` stops at the cut without an error and the scan would read the rest as clean
  (go-kure/launcher#1303). A shallow clone is scanned only when every boundary lies at the base
  or outside the range; a boundary on any commit in the range, the one directly above the base
  included, is refused. CI checks out with `fetch-depth: 0` and never meets it.
  Convention and known gaps: `AGENTS.md` § "Issue references"
- **Format-scope guard** — the same `issue-refs` job also runs `make check-format-scope`
  (go-kure/launcher#1279): the self-test (`scripts/check-format-scope-test.sh`, throwaway git
  repositories, a check that the scope pattern equals the one `cliff.toml` groups by, and a check
  that every non-test `.go` file directly under `pkg/oam/` is in exactly one of `ACCEPT_PATHS`
  and `LEFT_OUT_PATHS`, go-kure/launcher#1373), then,
  on a pull request only, `scripts/check-format-scope.sh --commits <base.sha> --head <head.sha>`.
  A commit fails when it changes a non-test file of `pkg/oam/validate.go`, `types.go`,
  `parser.go`, `profile.go`, `property_validate.go`,
  `property_validate_authored.go`, `lowering.go`, `featuregate_check.go`,
  `in_document_collisions.go`, `controller_claims.go`, `reserved_metadata.go`,
  `rendered_reserved.go`, `object_kind_policy.go`, `component_ownership.go`,
  `component_label_check.go`, `transform.go`, `typeid.go`,
  `typeid_transformer.go`, `naming.go`, `naming_lowering.go`, `netpol_synthesis.go`,
  `object_metadata.go`, `object_name.go`, `featuregates.go`,
  `service_name_gate.go`, `ordering.go`, `flux_namespace_inputs.go`,
  `flux_namespace_components.go`, `classify.go`,
  `sibling_group.go`, `bundle_application_names.go`, `cross_document_collisions.go` (its
  check function has no caller yet, but its helper `keyedObjects` is live), `component_label.go`,
  `force_warnings.go`, `handler.go`, `contained_path.go`, `image_reference.go`, `image_reference_level.go`,
  `naming_engine.go`, `pipeline.go`, `policy.go`,
  `scaler_targets.go`, `schema.go` or `shorten_name.go` (go-kure/launcher#1377: each holds a
  helper that a refusal elsewhere calls), or any non-test
  `.go` file under
  `pkg/oam/builtin/`, `pkg/oam/internal/`, `pkg/oam/model/` or `pkg/oam/definition/` other than
  `contract.go`, `doc.go` and files under `testdata/`, and its subject does not start with
  `feat(format)`, `fix(format)`, `refactor(format)` or `docs(format)`, followed by an optional `!`,
  a colon and a space (`cliff.toml` drops any other header from the changelog). A commit that
  leaves the accepted format as it was takes a body line `Format-Scope: none (<reason>)`, and the
  reason must not be empty. Renovate's and merge commits are skipped. In a shallow clone the guard
  exits 2 when the clone cuts history inside the range. `make check-format-scope` runs the same
  check locally against `ISSUE_REFS_BASE` (default `origin/main`). Convention: `AGENTS.md`
  "Document-format changes"
- **Manifest schema validation** — `validate-manifests` renders a representative subset of
  `pkg/kurel/testdata/applications` through the library (`renderapp`), builds the example packages with
  `kurel build`, and validates the output against
  [fluxcd/flux-schema](https://github.com/fluxcd/flux-schema)'s `default` (embedded) catalog plus
  its `ecosystem` catalog (fetched from schemas.fluxoperator.dev — network access required)
  (`make validate-manifests`, same command locally). `continue-on-error: true` for its first cycle
  and excluded from `build`'s aggregation gate and `DEVELOPMENT.md`'s required-checks list —
  promoting it to required is a deliberate follow-up (go-kure/launcher#292)
- **Pin-impact gate** — `pin-impact` renders, on a PR, a `go-kure/.github` pin bump's real effect
  (which `scripts/*.sh` a referenced action actually runs, whether the compare touches any of them)
  into the job summary and fails on a match, so a bump touching consumed code cannot merge
  unreviewed. The old pins are read from the first parent of the checked-out test merge, the base
  branch as the PR would merge onto it now, not from the event payload's `base.sha`, which can
  still name the base from when the PR was opened: a bump that landed on `main` since then would
  otherwise be reported as the PR's own. `scripts/check-pin-impact.sh` is a vendored copy of `go-kure/kure`'s, first ported
  (go-kure/kure#729) after go-kure/launcher#358 turned up the identical blind spot here, and since
  brought level with its hardened form (go-kure/kure#731). It follows three things, and nothing
  else:
  - **Pins.** It reads `uses: go-kure/.github/.github/actions/<subpath>@<sha>`, including nested
    or dotted subpaths. It also reads the `ref: <sha>` in the `with:` mapping of a block-style
    checkout whose same `with:` mapping holds `repository: go-kure/.github`, whatever the key
    order. The repository name is matched case-insensitively and with or without a trailing `.git`
    (`actions/checkout` clones `https://github.com/<repository>`, the same repository either way),
    and the SHA may be written in either case. Keys are read as YAML reads them: `"uses":`,
    `'ref':` and `repository :` are the plain keys, in a workflow and an `action.yml`.
  - **Action scripts.** It follows each `$GITHUB_ACTION_PATH/<rel>.sh` or
    `${GITHUB_ACTION_PATH}/<rel>.sh` in an action's single `run:` step, written as one whole word:
    the path, at most a closing quote, then whitespace, `;&|)<>` or the line end. The word must be
    the command run: at a line start or after a separator, optionally behind a shell keyword
    (`if`, `then`, `else`, `elif`, `do`, `while`, `until` or `!`) and `exec`, `bash`, `sh`,
    `source` or `.` with options. The path is resolved from the action's own directory, counting
    its `..` hops.
  - **Sibling scripts.** It follows, transitively, a whole line
    `source "$SCRIPT_DIR/<name>.sh"` or `[exec] [bash|sh] "$SCRIPT_DIR/<name>.sh" [args]`. It
    trusts only `SCRIPT_DIR` defined as exactly `$(dirname "$0")` or
    `$(cd "$(dirname "$0")" && pwd)`, optionally with `&>/dev/null`, `>/dev/null`,
    `>/dev/null 2>&1` or `2>/dev/null` before the `&&` and `pwd -P` for `pwd`, and either with
    `"${BASH_SOURCE[0]}"` for `"$0"`. The definition may sit behind `declare -r`, `readonly` or
    `export`; `cd --`, `dirname --`, `1>` for `>` and a space after `&>` or `>` are the same
    definition. The run-when-executed guard `if [[ "${BASH_SOURCE[0]}" == "$0" ]]`
    (also `!=`, `"${0}"` and `; then`), alone on its line, names no directory and is accepted.

  It refuses rather than guesses on:
  - **Pins.** Inconsistent pins. Any `go-kure/.github` reference in a `uses:` or `repository:`
    context that yields no 40-hex pin: `@main`, a flow-mapping checkout, a checkout with a branch,
    another expression or no `ref:`, and similar. Only two are exempt: a `ref:` that is exactly
    `${{ steps.<id>.outputs.<name> }}` (the `docs-build` job's vendored-guard checkout, whose ref
    the "Resolve pinned guard revision" step derives from the `check-forbidden-terms` pin), and a
    job-level reusable-workflow call at a non-SHA ref. A reusable-workflow call pinned to a SHA, or
    one inside a step, is refused. A `go-kure/.github` checkout step is also refused when it has a
    `ref:` other than a key at the column of the `with:` mapping's first child (under `env:` or
    another key, in a block scalar body, at the step's own level), a line that is no key the scan
    parses (`a b:`, `a/b:`, the rest of a multi-line value), a value that does not end on its line
    (an unterminated or escaped quote), more than one `ref:` in any letter case, or more than one
    `with:`. A `repository: go-kure/.github` anywhere else in a step (under `env:`, deeper under
    `with:`, at the step's own level) is refused too: it used to mark the step as that checkout,
    so another repository's `ref:` in the same step was read as a pin.
  - **Workflow YAML a line scan cannot read**, whatever it names. A `uses:` or `repository:`
    value that is not whole on its own line: empty, continued on the next line, a block scalar,
    an alias, anchor, tag or flow collection, or a quoted value with an escape (`\` in double
    quotes, `''` in single quotes) or no closing quote. A `repository:` given as an expression
    (`${{ github.repository_owner }}/.github`). A `uses` or `repository` key that does not start
    its line (a flow mapping, a tagged or anchored key) or is not in lower case. A quoted key
    with an escape sequence, and a `? ` complex key. A `uses:` expression is refused only when it
    names `go-kure/.github`: GitHub does not evaluate expressions in `uses:`. Both
    `.github/workflows/*.yml` and `*.yaml` are scanned.
  - **Actions.** An action that is not a composite action (JavaScript or Docker), a `using` in a
    flow mapping or not in lower case included. A nested `uses:`, quoted, in a flow mapping or in
    any letter case, or more than one `run:` step (flow-mapping, quoted and `RUN:` steps counted;
    the lines of a `run: |` body are text, not keys). A `github.action_path` expression. Any
    `GITHUB_ACTION_PATH` mention that is not one whole `$GITHUB_ACTION_PATH/<path>` or
    `${GITHUB_ACTION_PATH}/<path>` word (reassigned, cut down with `${GITHUB_ACTION_PATH%/*}`, a
    bare trailing `/`, or a suffix after the path), and the runner's `_actions` directory by path.
    In an action that mentions `GITHUB_ACTION_PATH`: `dirname`, `realpath`, `readlink`, a
    parameter trim (`${name%...}`, `${name#...}`, `${name/...}`, `${name:offset}`), and a
    `$GITHUB_ACTION_PATH/<path>` word other than as the command run (assigned, or passed as an
    argument). A quoted key with an escape sequence, or a `? ` complex key. A non-`.sh` or
    unaccounted-for script reference. Whether the runner reads `USES:`, `Using:` or `RUN:` as its
    key is not established here, so each is taken as that key.
  - **Paths.** A path that climbs above the repository root, or that has a `.`, `..` or empty
    (`//`) segment where it cannot be normalised.
  - **Scripts.** Any line using `$SCRIPT_DIR` in another shape, which includes `if !`, a wrapper
    command, `$( )`, a pipe and a non-`.sh` sibling. Any `SCRIPT_DIR=` assignment other than the
    trusted definitions. The word `SCRIPT_DIR` in any other form (`SCRIPT_DIR+=`,
    `SCRIPT_DIR[0]=`, `read SCRIPT_DIR`, `for SCRIPT_DIR in`, `n=SCRIPT_DIR`). Name indirection:
    `${!name}` (the array-keys form `${!name[@]}` is allowed), a `declare -n`, `local -n` or
    `typeset -n` nameref, `eval`, and a `declare`, `typeset`, `local`, `export` or `readonly`
    whose variable name holds a `$` or a backtick (`declare -g "$n+=/lib"`). Any other way of
    computing the script's own directory (`dirname "$0"`, `${0%/*}`, `BASH_SOURCE`, `BASH_ARGV`,
    a positional slice `${@:...}` or `${*:...}`, and `$_` or `${_}`, which holds the script's
    path right after an exempted `$0` message). Any `$0` outside a message to stderr
    (`echo "usage: $0 ..." >&2` or `1>&2`), a `sed -n '<lines>p' "$0"` read of the script itself
    or an awk record (`f($0`, `, $0`, ` = $0`, `$0 ~`, `$0 !~`): `x=$0`, `a=($0)`, `printf -v`,
    `read <<<"$0"`, a function argument or a message to another fd would carry the directory
    under another name. A line naming `$GITHUB_ACTION_PATH` or the runner's `_actions`
    directory. Any other `source` or script invocation at a command position, and a sibling that
    cannot be fetched.
  - **`$SCRIPT_DIR` that is not the script's own directory.** A file sourced from a script in
    another directory that names `SCRIPT_DIR` at all, since it shares its caller's. A script run
    as its own process that uses `$SCRIPT_DIR` before a trusted definition, since it reads an
    inherited one. A relative definition, `$(dirname "$0")`, in any walked script while any walked
    script changes the working directory (`cd`, `pushd` or `popd` outside a `$(cd` or `(cd`
    subshell).
  - **The compare.** A compare that is not `ahead` (a pin rollback or unrelated history), and a
    file count near GitHub's ~300-file pagination cap.

  It does not see the following. Its threat model is a trusted organisation's own files: it
  catches shapes written by accident that would hide consumed code, not a determined adversary,
  and a shape built to evade a line scan can still pass.
  - A sibling reached without naming `$SCRIPT_DIR`, `$0` or the checkout: a hard-coded absolute
    path, a name found on `PATH`, or a path assembled at run time (`/proc/self`, a variable filled
    from a file).
  - Job-level reusable-workflow calls at a non-SHA ref
    (`go-kure/.github/.github/workflows/<file>.yml@main` here). They run at their own ref, so no
    pin bump changes them.
  - The order in which a script runs: a trusted `SCRIPT_DIR` definition inside a function or a
    branch that never runs still counts as defining it for the lines below.
  - A `,$0` outside awk, which is taken for an awk record (`for p in {x,$0}`).
  - A `$0` message to stderr that is read back: the stderr exemption assumes stderr is not
    redirected into a file or a capture (`exec 2>f`, `$(f 2>&1)`) that the script then reads.
  - The script's path taken from the call stack with `caller`, which names no `$0`.
  - An assignment through a name built at run time other than by a declaration builtin:
    `printf -v "$n"`, `read "$n"`, `mapfile "$n"`. A consumed script assigns through
    `printf -v "$destination"`, so refusing it would abort real runs.
  - A declaration builtin not written as a plain word at a command position:
    `\declare -g "$n+=/lib"`, `d=declare; $d -g …`, or one continued onto the next line with `\`.
  - In an action's `run:` step, the action path carried past the command and cut to its directory
    by a tool other than `dirname`, `realpath`, `readlink` or a trim (`sed`, `awk`, `cut`, a
    Python one-liner). It can be carried by `$_` after the command, an array assignment
    `x=("$GITHUB_ACTION_PATH/…")`, or an argument on a `\` continuation line.
  - The action path read through a name built at run time
    (`n=GITHUB_ACTION; n+=_PATH; "${!n}/…"`).

  It also aborts, harmlessly but falsely, on:
  - another directory derived from the script's own, such as
    `ROOT=$(cd "$(dirname "$0")/.." && pwd)`. Following it would mean tracking an arbitrary
    variable through every script that sources or inherits it, and real scripts reuse such names
    for argument-derived paths;
  - `uses:` or `repository:` text anywhere in a single-line workflow value
    (`run: grep -n "repository:" ci.yml`, `with: { repository: foo/bar }`), and `ref:` text
    anywhere in a `go-kure/.github` checkout step, and a ` #` inside a quoted value there (read
    as a comment, which leaves the quote open);
  - a second `repository: go-kure/.github` outside the `with:` mapping of a checkout that already
    names it there, such as under `env:`;
  - `${!prefix@}`, and `export SCRIPT_DIR` or `readonly SCRIPT_DIR` on a line of its own;
  - `dirname`, `realpath`, `readlink` or a parameter trim anywhere in an action that mentions
    `GITHUB_ACTION_PATH`, and a `$GITHUB_ACTION_PATH/<path>` command behind a wrapper (`env`,
    `timeout`), an environment assignment (`VAR=1 "$GITHUB_ACTION_PATH/…"`), a shell option
    (`bash --noprofile`), a `{ …; }` group or a `case` arm.

  The refusal paths, plus the no-change, inert, affected and acknowledged outcomes and the
  merge-queue mode, are pinned by hermetic cases in `scripts/test/cases/` — the same cases, under the same file names, as
  `go-kure/kure`'s — which the `lint` job runs on every push, and on a PR or a
  merge-queue group whenever its `go` path filter matches (a workflow change, this script or
  anything under `scripts/test/` does) (`make test-pin-impact`, also part of `mise run verify` and
  `make precommit`; the same runner also runs the `strip-stale-ack.sh` cases and one case that is not
  about pins, `133-check-coverage-reads-every-package.sh`);
  `scripts/test/pin-impact-lib.sh` stubs `curl` and builds a throwaway git repository per case,
  so no case touches the network. A maintainer who has reviewed a real hit and judged it safe adds
  the `pin-impact-ack` label to merge anyway — same convention as `check-doc-gate`'s `docs-skip`
  label; there is no other override. The label starts no run: wait for the failed run to end, then
  re-run its failed jobs (see [Override labels](#override-labels)). **An ack does not outlive a push:**
  on `synchronize` and `reopened`, `scripts/strip-stale-ack.sh` removes the label unless it was applied
  after the run was created. A run's creation time is the same on every re-run, so the re-run that
  honours a new ack does not strip it, although it replays the same event. Equal times strip, as does
  a time the script cannot read, and a removal that fails leaves the ack ignored for that run.
  **Scoped to same-repo PRs:** the strip step's `if:` also requires the PR's head repo to equal this
  repo, so it never runs on a fork PR — but that is moot, since the gate separately forces
  `PIN_IMPACT_ACK=false` on forks; a fork PR has no acknowledgment path regardless of labels.
  **In the merge queue** the job runs
  `check-pin-impact.sh --consistency` instead. It checks only that every `go-kure/.github`
  reference in the merged tree pins the same commit. It reads no base, fetches nothing and has no
  label override. Two PRs that each passed on their own can combine into mixed pins: one adds a
  reference at the old pin while the other bumps the rest. On `main`, that tree is every later
  PR's base, and the gate refuses an inconsistent base before it reads the label, so it would
  refuse the repair PR too (go-kure/kure#951). The queue now ejects the PR instead; rebase it onto
  `main` and align its pins. The impact itself is still checked only on the PR (go-kure/kure#730)
- **Path filtering** — `dorny/paths-filter` skips jobs when unrelated files change, on a PR and
  in the merge queue
- **Diff-based lint** — on PRs, lint only checks new/changed lines (`--new-from-rev`)
- **CGO enabled** — each test part installs `build-essential` for cgo-dependent packages, guarded by
  `command -v gcc && command -v make` (both, see below). The guard is not an optimisation: the
  unguarded form added a hard dependency on outbound apt reachability, and when the mirror stalls
  the step produces no output until the job's `timeout-minutes` cancels it — indistinguishable, from
  the check list, from a genuinely slow test suite (go-kure/launcher#473). The guard must check
  **`make` as well as `gcc`**: `build-essential` pulls in `make`, and a test part runs
  `make deps` while carrying no `make` guard of its own, so this step is the only thing that
  guarantees `make` there — a `gcc`-only guard would skip the install on an image with gcc but no
  make and break `make deps`
- **Binary artifact** — `kurel` linux/amd64 binary uploaded by each run in which `build-binaries`
  runs (7-day retention)
- **Cross-platform artifacts** — 5 binaries uploaded per main push (30-day retention)
- **Runs on draft PRs** — no draft gate on any job (2026-08-19, GitLab `mr-review` parity — draft
  blocks merge only, via branch protection, not what CI runs)
- **make install guard** — every job that calls `make` installs it first (runner image lacks it)
- **govulncheck allowlist** — the `Security` job runs `govulncheck -scan symbol -format json` and
  gates the report through the shared `govulncheck-gate` action, with this repository's
  `allowlist` input (exit codes on the Shared Workflows page).
  - Currently allowlisted: `GO-2026-5377` (external-secrets controller privilege escalation). Launcher
    only imports `external-secrets/apis` to generate CRD manifests; reachable traces are generated
    deepcopy boilerplate and package init, never a reconciler. The apis module is untagged and the Go
    vuln DB records no fixed version (`Fixed in: N/A`), so no dependency bump can clear it.

---

## Deploy Docs Workflow

**File:** `.github/workflows/deploy-docs.yml`
**Name:** `Deploy Docs`

### Triggers

- **Push to main** (paths: `site/**`, `docs/**`, `examples/**`, `pkg/**/README.md`, `README.md`,
  `CHANGELOG.md`, `DEVELOPMENT.md`, `scripts/gen-versions-toml.sh`)
- **Manual dispatch** with inputs: `version_slot`, `version_label`, `set_latest`.
  `version_slot` must be `dev` or start with `v` (e.g. `v0.1`), as one path segment, because a
  root write replaces everything under `launcher/` except `dev/` and the `v*/` slots.
  `version_label` must be `dev` or a release tag (`v0.1.0`, `v0.1.0-alpha.1`); with
  `set_latest=true` it must be a release tag. `set_latest` must be `true` or `false`. The
  `Determine version parameters` step checks all three before anything is built and fails the
  run on any other value. The
  inputs reach the shell only through environment variables, never as `${{ }}` expressions in a
  `run:` script, so a value is never parsed as shell syntax.

### How It Works

1. Determines version parameters (dev for push to main, explicit slot for manual dispatch)
2. Reads Hugo, Go and yq versions from `mise.toml`
3. Runs `scripts/gen-versions-toml.sh` to generate versioned Hugo config overlay. The overlay
   carries the short commit of the checkout, and the sidebar footer of every page shows it as
   `built from commit <sha>`. The commit is the one the run checked out, which for a dispatch is
   the dispatched ref and not always the tag in the label
4. Builds the Hugo site targeting `https://www.gokure.dev/launcher/<slot>/`
5. If `set_latest=true`, also builds at `https://www.gokure.dev/launcher/`
6. Checks out `go-kure/go-kure.github.io` and deploys to `launcher/<slot>/` through the shared
   `deploy-docs-push` action; when and how it also writes the `launcher/` root is on the Shared
   Workflows page

**Credentials.** The launcher checkout sets `persist-credentials: false`: the repository is
public, so the action's tag fetch needs no token, and no later step can read the job token from
`.git/config`. The `go-kure.github.io` checkout keeps `DEPLOY_TOKEN` persisted, because the action
pushes with the checkout's own credential. That checkout runs after both Hugo builds, so the
deploy step is the only workflow step that follows it. This orders the steps; it does not isolate
the token, which stays on the runner for the rest of the job where a process left running by an
earlier step could still read it.

### Trigger Matrix

| Event | Deploys To | BaseURL |
|-------|-----------|---------|
| Push to `main` (docs paths) | `launcher/dev/` | `www.gokure.dev/launcher/dev/` |
| `workflow_dispatch` | `launcher/<slot>/` | `www.gokure.dev/launcher/<slot>/` |
| `workflow_dispatch` + `set_latest=true` | `launcher/<slot>/` + `launcher/` | both |

### Concurrency, Preservation, Authentication

Per-slot concurrency group `deploy-docs-<slot>`; `DEPLOY_TOKEN` secret (a PAT with write access to
`go-kure/go-kure.github.io`). Root re-check, retry and what a deploy keeps are on the Shared
Workflows page.

---

## Merge Queue

launcher merges through the merge queue. How it works, its settings and the required checks are on
the Shared Workflows page.

---

## Releasing

**Release** (`.github/workflows/release.yml`) is the one manual release workflow: pick the branch,
what to do, and whether it is a dry run. It calls `go-kure/.github`'s shared `release.yml`, whose
script makes the release commits, the tag and, when `main` moves to a new line, the release branch.
**Release / Publish** (`.github/workflows/release-publish.yml`) then runs by itself on the tag.
**Release / State** (`.github/workflows/release-state.yml`) is dispatched with a tag and reports
what that tag's publish run did; it calls the shared `release-state.yml` and sets the
`Release state <tag>` run title the guide relies on. How to release, what each option does, release branches and the recovery procedure for a failed
publish are on the Releasing page (`docs/releasing.md`), which is the same text in every go-kure
repository: it is vendored from `go-kure/.github`, and CI's `docs-build` job byte-compares it at
the pinned revision.

What is specific to launcher:

- **What Publish produces:** the `kurel` binaries for linux × amd64/arm64 as `tar.gz` archives,
  `checksums.txt`, an SBOM per archive, and a cosign signature bundle of the checksums
  (`.goreleaser.yml`). How many assets a complete release carries is decided by `.goreleaser.yml`
  at that tag.
- **`guard-tag-ref`:** the wrapper's own job refuses a `workflow_dispatch` on anything but a `v*`
  tag before the privileged publisher starts. The check that a tag has no release yet runs inside
  the shared publisher.

---

## PR Review Workflow

**File:** `.github/workflows/pr-review.yml`, calling `go-kure/.github`'s `pr-review.yml@main`.
What it does, its configuration and the incident switch are on the Shared Workflows page.

### Context Input

```yaml
with:
  pr_review_context: "OAM-native package manager for Kubernetes, shipped as the kurel CLI.
    Implements a two-config-set model: package config (app requirements) + site config (cluster
    capabilities), resolved at install time to produce Kubernetes manifests. An open-source
    go-kure project."
```

---

## Claude Workflow

**File:** `.github/workflows/claude.yml`, calling `go-kure/.github`'s `claude.yml@main`. The
requirements are on the Shared Workflows page.

### Triggers

This caller registers `issue_comment` (created) and `issues` (opened, assigned) only. The
Shared Workflows page describes the shared workflow's full trigger set, which also has
`pull_request_review_comment` and `pull_request_review`; this repository leaves those two out.
Copilot fires both on every push, GitHub holds a bot-triggered run for a human approval before
the job condition is read, and that left the pull request not clean. Neither event has ever run
the assistant to completion here. `@claude` in an inline diff thread or a review body therefore
does nothing: mention it in a pull-request conversation comment.

---

## Configuration Standards

### Go Version

All jobs read `go-version` from `mise.toml` dynamically:

```bash
GO_VER=$(grep '^go = ' mise.toml | sed 's/go = "\(.*\)"/\1/')
```

`mise.toml` is the single source of truth. CI jobs need no sync — they read it at run time. Four
other places carry their own copy and do need syncing: every module's `go.mod` (root, `site/`,
`site/scripts/kuredepsync/`), `versions.yaml`'s `go.current`, the README.md shields.io badge, and
DEVELOPMENT.md's "Go X.Y.Z (managed by mise)" prerequisite line. `scripts/sync-go-version.sh`
propagates a `mise.toml` change into all of them in one pass — `make sync-go-version` runs it
locally, and it also runs as a Renovate `postUpgradeTasks` command so a bot-proposed mise bump
lands with every copy already in sync. `make check-go-version` verifies every module's `go.mod` against `mise.toml`;
`./scripts/sync-versions.sh check` separately verifies the root `go.mod` against `versions.yaml`'s
`go.current` and the README badge against `go.mod`.

### yq, lychee and Flux CLI Versions

Same pattern as Go: a `Read <tool> version from mise.toml` step greps the value and hard-fails if
empty, every downstream step (cache key, install URL, or the flux2 action's `version:` input)
references `steps.<tool>-version.outputs.version`, and no hand-copied literal exists anywhere else
in the workflow files to fall out of sync. For example:

```bash
YQ_VER=$(grep '^yq = ' mise.toml | sed 's/yq = "\(.*\)"/\1/')
if [ -z "$YQ_VER" ]; then
  echo "::error::Failed to parse yq version from mise.toml"
  exit 1
fi
```

This replaced three hardcoded `yq-4.44.6` cache-key/install pairs (in `ci.yml`'s `validate`,
`docs-build` and `doc-gate` jobs) plus a fourth in `deploy-docs.yml`, a hardcoded `lychee-0.24.2`
pair in `docs-build`, and a hardcoded `version: 2.9.4` on the `validate-manifests` job's Flux CLI
install step. The flux-schema plugin (`flux plugin install schema@<version>`) is a separate pin,
tracked only in `site/scripts/validate-manifests.sh`'s `SCHEMA_PLUGIN_VERSION` — a Renovate
customManager in `renovate.json` proposes its bumps; nothing in `mise.toml` covers it, since it is
a Flux plugin, not the Flux CLI itself.

### Caching

`setup-go` runs with `cache: false`; caching is done with explicit `actions/cache` steps.
The runners are ephemeral ARC pods, so nothing on disk survives between jobs — everything
useful must round-trip through the cache server.

**Module cache** (dependency-only, split restore + save per Go job, like the build cache
below):

```yaml
- name: Restore Go modules cache
  id: gomod
  uses: actions/cache/restore@v6
  with:
    path: ~/go/pkg/mod
    key: ${{ runner.os }}-gomod-${{ hashFiles('**/go.sum') }}
    restore-keys: ${{ github.ref != 'refs/heads/main' && format('{0}-gomod-', runner.os) || '' }}
# ... end of job ...
- name: Save Go modules cache
  if: success() && steps.gomod.outputs.cache-hit != 'true' && github.ref == 'refs/heads/main'
  uses: actions/cache/save@v6
  with:
    path: ~/go/pkg/mod
    key: ${{ steps.gomod.outputs.cache-primary-key }}
```

On `main` there is no fallback: after a `go.sum` change the job downloads every module again, and the
entry it saves carries nothing over from the previous one. With a fallback, each new entry would also
carry the old module versions and grow. A pull request or merge-queue run keeps the fallback. A tool
that a job installs with `go install` (`goimports`, `govulncheck`) can need modules that `go.sum` does
not list. The entry holds those only when the job that saved it installed that tool; otherwise a job
that needs them downloads them again. In general, a job downloads any module version that the
restored entry does not hold. The `security` job restores this cache and never saves it,
because it does not download the test dependencies. Of the three test parts, only `rest` saves it.

**Go build cache** (`~/.cache/go-build`) uses split `actions/cache/restore` + `actions/cache/save`
so the log can show exact vs fallback restore (`cache-matched-key`). The key ends in a **UTC-day
bucket** and is **split by job purpose** so `validate` (non-race) and `test` (race+coverage) never
overwrite each other's entry. GitHub expressions have no date function, so a one-line step before
the restore computes the bucket:

```yaml
- name: Compute Go build cache day bucket
  id: cache-bucket
  run: echo "day=$(date -u +%Y-%m-%d)" >> "$GITHUB_OUTPUT"

- name: Restore Go build cache
  id: gocache
  uses: actions/cache/restore@v6
  with:
    path: ~/.cache/go-build
    key: ${{ runner.os }}-${{ runner.arch }}-go-<GOVER>-gocache-<purpose>-deps-<go.mod+go.sum hash>-day-${{ steps.cache-bucket.outputs.day }}
    restore-keys: |
      ${{ runner.os }}-${{ runner.arch }}-go-<GOVER>-gocache-<purpose>-deps-<go.mod+go.sum hash>-
      ${{ runner.os }}-${{ runner.arch }}-go-<GOVER>-gocache-<purpose>-
# ... compile / test ...
- name: Save Go build cache
  if: success() && steps.gocache.outputs.cache-hit != 'true' && github.ref == 'refs/heads/main'
  uses: actions/cache/save@v6
  with:
    path: ~/.cache/go-build
    key: ${{ steps.gocache.outputs.cache-primary-key }}
```

Purpose prefixes: `gocache-validate-`, `gocache-test-race-cover-<part>` (one entry per test part;
their last restore key also takes another part's entry), `gocache-security-`,
`gocache-build-` (the `cross-platform` job adds `<os>-<arch>` because cross-compiled artifacts
differ per target). The `deps-` hash covers `go.mod` and `go.sum`; the source tree is
deliberately not in the key. The save runs only on a non-exact (fallback/miss) restore, only
when the run succeeded (so a broken build never publishes a cache), and only on `main` (see
below), so `main` writes at most one entry per job per day, plus one after a `go.mod`/`go.sum`
change. A per-commit source hash used to sit in place of the day bucket: every Go change missed
the exact key, so each merge to `main` saved a fresh full build cache for every Go job (about
6 GB per merge across the measured cache variants, from the cache server, go-kure/launcher#777), although the restore-key fallback already gave every run a warm cache. The
deps-first restore key picks the newest entry for the same `go.mod`/`go.sum` from any day; Go's
build cache is content-addressed, so an entry from earlier in the day only costs recompiling the
packages changed since.

**`lint` and the test parts drop old build cache files before the save.** A restored entry holds files from
earlier days, and saving all of them again makes the entry grow. So the day-bucket step also writes a
mark file, and a step before the save runs `scripts/prune-go-cache.sh`:

```yaml
# in the day-bucket step
touch -d '61 minutes ago' "$RUNNER_TEMP/gocache-mark"
# before "Save Go build cache", under the same `if:`
sh scripts/prune-go-cache.sh "$RUNNER_TEMP/gocache-mark"
```

The script deletes the index entries that are not newer than the mark, then the outputs that no
remaining entry names. It cannot go by the age of an output: when Go is about to write an output that
is already there with the same content, it leaves the file's time alone, and a test log is often the
same from run to run. The mark is 61 minutes old because Go refreshes a used file's time at most once
an hour, so a shorter age could delete entries the run used. For the same reason a file that was
touched shortly before the job stays for one more save. Cached executables are left to Go's own trim.
A deleted file that is asked for again is a cache miss and is rebuilt. The script's last line counts
index entries and outputs before and after.

**Cross-ref scoping caveat.** GitHub caches are ref-scoped: a `pull_request` cache lives on
`refs/pull/N/merge` and is **not** visible to the `merge_group` (merge-queue) run — verified
empirically. The only scope both PR and queue runs can read is the default branch (`main`).
So these caches are warmed by push-to-main runs; a code-changing PR and its queue run restore
main's entry (an exact hit when `main` already saved that day's entry for the same
`go.mod`/`go.sum`, otherwise via **restore-key fallback**) and Go reuses unchanged package
entries internally. This lowers the absolute cost of both runs but does **not** deduplicate the
PR↔queue build — that duplication is inherent to the merge queue and cannot be removed with
GitHub-scoped caches.

**Saves are default-branch only.** Because nothing but the PR itself can read a PR-scoped entry,
and the `gh-readonly-queue/*` branch a queue run saves to is deleted right after the run, every
save step is gated on `github.ref == 'refs/heads/main'`. Saving from those refs never helps a
later run; it only fills the size-capped cache server, whose LRU eviction then pushes out the
`main` entries every run actually restores. The same rule applies to any new cache step: use
split restore/save with the save gated to `main`, never the combined `actions/cache` (which
saves on a miss from any ref). The `docs-build` Hugo modules cache follows the rule too, since it
also carries `~/go/pkg/mod`. So do the small tool-binary caches keyed on a pinned version (yq,
Hugo and lychee in `ci.yml`, yq in `deploy-docs.yml`): their key changes only on a version bump,
but on a bump the PR and merge-queue runs miss too, and the combined form saved an entry from each
of those refs. These entries cannot warm `main` or another PR: a PR-scoped entry can be restored
only by reruns of that PR, and a merge-queue entry stays scoped to its queue ref. Their save step runs right after the install
step, so the binary is cached once the install succeeded.
The `doc-gate` job runs only on `pull_request`, so its yq cache is restore-only; it reads the
entry the `lint` and `docs-build` jobs save on `main`.

Cache and artifact traffic routes through an in-cluster cache server. Setting
`ACTIONS_RESULTS_URL` in the workflow `env:` block ensures upload/download-artifact and
`actions/cache` see the correct in-cluster URL (the runner binary patch renames the env var
injected into step processes as a side effect).

### Self-Hosted Runner

Jobs run on the `autops-kube-kure` runner described on the Shared Workflows page. Its image lacks
`make`, so every job that calls `make` installs it first:

```yaml
- name: Install build tools
  run: command -v make &>/dev/null || (sudo apt-get update -qq && sudo apt-get install -y -qq --no-install-recommends make)
```

Each runner pod has a 6Gi memory limit, and an out-of-memory kill takes the runner process down
with the job, so the run reports "runner lost communication" instead of a Go error. The two
memory-heavy jobs therefore set `GOMEMLIMIT` at job level to keep Go's garbage collector under that
limit: `lint` at `4GiB` (uncapped, golangci-lint peaks at about 6GiB) and `Security` at `5GiB`
(govulncheck).

---

## Maintenance Notes

- **When adding/modifying workflows:** Update this document
- **Version updates:** Run `make sync-go-version` to update Go version across all files
- **Version check:** Run `make check-go-version` to verify consistency
- **New jobs using `make`:** Include the install guard step above
- **Shared workflows:** behaviour from `go-kure/.github` is on the Shared Workflows page; reusable
  workflows run at `@main`, composite actions at the pinned SHA

---

## See Also

- [Makefile](https://github.com/go-kure/launcher/blob/main/Makefile) — Local development commands
- [mise.toml](https://github.com/go-kure/launcher/blob/main/mise.toml) — Local tool versions
- [go-kure/.github AGENTS.md](https://github.com/go-kure/.github/blob/main/AGENTS.md) — Reusable workflow reference
- [scripts/gen-versions-toml.sh](https://github.com/go-kure/launcher/blob/main/scripts/gen-versions-toml.sh) — Versioned docs config generator
