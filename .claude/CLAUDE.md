# Claude Instructions for Launcher

## Primary Reference

**Read `AGENTS.md` first** - it contains comprehensive instructions for working with this codebase, including:
- Repository structure
- Development workflow
- Code conventions
- Testing patterns

## Claude-Specific Notes

### Context Files

When working on Launcher, load these files for context:
- `AGENTS.md` - Agent instructions and development guide
- `DEVELOPMENT.md` - Development workflow documentation
- `go.mod` - Dependencies and module path

### Code Generation Patterns

When generating CLI commands or package handlers:

```go
// pkg/cmd/kurel/<command>.go
package kurel

// New<Command>Command creates the <command> cobra command
func New<Command>Command() *cobra.Command {
    cmd := &cobra.Command{
        Use:   "<name>",
        Short: "<short description>",
    }
    return cmd
}
```

### Error Handling

Always use `github.com/go-kure/launcher/pkg/errors` in application code — never call `fmt.Errorf` directly outside of `pkg/errors` itself.

```go
import "github.com/go-kure/launcher/pkg/errors"

return errors.Wrap(err, "context about what failed")
return errors.Wrapf(err, "failed to process %s", name)
return errors.New("description of error")
return errors.Errorf("invalid value: %s", val)
```

### Documentation Sync

- Code and documentation changes must be in the same PR (mandatory; org standard in `go-kure/.github` → `docs/standards.md`, CI-enforced)
- When you change a package, update its `README.md` and any affected `site/` docs in the same PR; repoint every reference when removing/renaming
- `site/docs-map.yaml` is the single source of the code→docs mapping; the AGENTS reverse-map table + api-reference nav are generated from it (`bash site/scripts/gen-docs-tables.sh`) — never hand-edit them
- Enforced in CI via composite actions from `go-kure/.github` (launcher no longer vendors copies): check-doc-sync (structure), check-links (rendered links), and the `doc-gate` job (mapped-package source change must touch its docs; bypass only via the maintainer `docs-skip` label)

### No Downstream References

- This open-source repo must not name downstream, closed-source platform consumers in source, docs, comments, tests, or identifiers — reword to a generic role (e.g. "a downstream consumer")
- Org standard: `go-kure/.github` → `docs/standards.md` ("No Downstream References"); remediation runbook: `docs/no-downstream-references.md`
- CI-enforced via the shared `go-kure/.github` `check-forbidden-terms` action, which scans `--full-tree` on every event (PR and merge queue alike); the shared Release workflow's release script runs the byte-identical vendored copy (`site/scripts/check-forbidden-terms.sh`) as a release preflight. A legitimately unavoidable term needs an adjacent `allow-term:<word>` pragma

### Commits

Follow conventional commits:
- `feat:` - New features
- `fix:` - Bug fixes
- `chore:` - Maintenance
- `build:` - Build system changes
- `test:` - Test additions/changes
- `docs:` - Documentation

### Git Workflow

`main` is protected — always create a feature branch before making changes:

```bash
git checkout -b <type>/<description> main
# make changes, commit
git push -u origin <type>/<description>
gh pr create
```

Required checks: `lint`, `test`, `build`, `pr-review / AI Code Review`. Merging goes through a GitHub merge queue (rebase method), which rebases and tests the merged result before landing — no manual rebasing needed. See `AGENTS.md` § Git Workflow for full details.

## Quick Commands

```bash
# Build all executables
mise run build
# or: make build

# Test
mise run test
# or: make test

# Lint
mise run lint
# or: make lint

# Tidy dependencies
mise run tidy
# or: make tidy

# Quick pre-commit check
mise run check
# or: make check

# Run all checks (tidy, lint, test, coverage)
mise run verify
# or: make precommit (no coverage check)
```
