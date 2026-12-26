# Launcher Makefile - OAM-native package manager for Kubernetes
# Provides standardized commands for building, testing, linting, and development workflows

# Go configuration
GO := go
GOROOT ?= $(shell go env GOROOT)
GOPATH ?= $(shell go env GOPATH)
GOOS ?= $(shell go env GOOS)
GOARCH ?= $(shell go env GOARCH)

# Ignore parent workspace files — Makefile targets test this module in isolation
export GOWORK ?= off

# Project configuration
MODULE := $(shell head -1 go.mod | awk '{print $$2}')
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo "dev")
BUILD_TIME := $(shell date -u '+%Y-%m-%d_%H:%M:%S')
GIT_COMMIT := $(shell git rev-parse --short HEAD 2>/dev/null || echo "unknown")

# Build configuration
BUILD_DIR := bin
COVERAGE_DIR := coverage

# Executables
KUREL_BIN := $(BUILD_DIR)/kurel
RENDERAPP_BIN := $(BUILD_DIR)/renderapp

# Test configuration
# Per-test-binary budget; matches the -timeout 60m of CI's test parts (ci.yml). It is a hang guard:
# under -race there pkg/kurel passed in 651 s to 1820 s and in other runs was still running at
# 2100 s, and the job's timeout-minutes bounds the run.
TEST_TIMEOUT := 60m
TEST_PACKAGES := ./...

# Linting configuration
GOLANGCI_LINT_VERSION := v2.16.0

# Colors for output
COLOR_RESET := \033[0m
COLOR_BOLD := \033[1m
COLOR_GREEN := \033[32m
COLOR_YELLOW := \033[33m
COLOR_BLUE := \033[34m
COLOR_RED := \033[31m

.PHONY: help
help: ## Display this help message
	@echo "$(COLOR_BOLD)Launcher Makefile Commands$(COLOR_RESET)"
	@echo "$(COLOR_BLUE)OAM-native package manager for Kubernetes$(COLOR_RESET)"
	@echo ""
	@awk 'BEGIN {FS = ":.*?## "} /^[a-zA-Z_-]+:.*?## / {printf "$(COLOR_GREEN)%-20s$(COLOR_RESET) %s\n", $$1, $$2}' $(MAKEFILE_LIST)

.PHONY: info
info: ## Display project information
	@echo "$(COLOR_BOLD)Project Information$(COLOR_RESET)"
	@echo "Module:      $(MODULE)"
	@echo "Version:     $(VERSION)"
	@echo "Git Commit:  $(GIT_COMMIT)"
	@echo "Build Time:  $(BUILD_TIME)"
	@echo "Go Version:  $(shell $(GO) version)"
	@echo "GOOS:        $(GOOS)"
	@echo "GOARCH:      $(GOARCH)"

# =============================================================================
# Dependencies
# =============================================================================

.PHONY: deps
deps: ## Download and tidy Go modules
	@echo "$(COLOR_YELLOW)Downloading dependencies...$(COLOR_RESET)"
	$(GO) mod download
	$(GO) mod tidy
	@echo "$(COLOR_GREEN)Dependencies updated$(COLOR_RESET)"

.PHONY: outdated
outdated: ## List outdated Go dependencies
	@echo "$(COLOR_YELLOW)Checking for outdated dependencies...$(COLOR_RESET)"
	$(GO) list -m -u -json all 2>/dev/null | \
		python3 -c "import sys,json; [print(f\"{m['Path']}: {m['Version']} -> {m['Update']['Version']}\") for line in sys.stdin.read().split('}\n{') for m in [json.loads('{' + line.strip().strip('{}').strip() + '}')] if 'Update' in m]" 2>/dev/null || \
		$(GO) list -m -u all 2>/dev/null | grep '\[' || echo "All dependencies are up to date"
	@echo "$(COLOR_GREEN)Dependency check completed$(COLOR_RESET)"

.PHONY: deps-upgrade
deps-upgrade: ## Upgrade all dependencies to latest versions
	@echo "$(COLOR_YELLOW)Upgrading dependencies...$(COLOR_RESET)"
	$(GO) get -u ./...
	$(GO) mod tidy
	@echo "$(COLOR_GREEN)Dependencies upgraded$(COLOR_RESET)"

# =============================================================================
# Building
# =============================================================================

.PHONY: build
build: build-kurel ## Build all executables

# Build ldflags - must match .goreleaser.yml for consistent version info
LDFLAGS := -s -w \
	-X $(MODULE)/pkg/cmd/shared.Version=$(VERSION) \
	-X $(MODULE)/pkg/cmd/shared.GitCommit=$(GIT_COMMIT) \
	-X $(MODULE)/pkg/cmd/shared.BuildDate=$(BUILD_TIME)

# Build flags for reproducible builds
BUILD_FLAGS := -trimpath

.PHONY: build-kurel
build-kurel: $(BUILD_DIR) ## Build the kurel executable
	@echo "$(COLOR_YELLOW)Building kurel...$(COLOR_RESET)"
	$(GO) build $(BUILD_FLAGS) -ldflags="$(LDFLAGS)" -o $(KUREL_BIN) ./cmd/kurel
	@echo "$(COLOR_GREEN)Built $(KUREL_BIN)$(COLOR_RESET)"

.PHONY: build-renderapp
build-renderapp: $(BUILD_DIR) ## Build the renderer of Application documents the example and fence checks use
	$(GO) build -o $(RENDERAPP_BIN) ./internal/tools/renderapp

$(BUILD_DIR):
	@mkdir -p $(BUILD_DIR)

.PHONY: validate-manifests
validate-manifests: build-kurel build-renderapp ## Build example manifests and validate against flux-schema
	@bash site/scripts/validate-manifests.sh

# Self-test first: a gate that cannot fail a broken fence proves nothing when it
# passes the real tree (go-kure/launcher#442).
.PHONY: check-doc-fences
check-doc-fences: build-kurel build-renderapp ## Check the documentation's marked YAML fences (self-test, then the tree)
	@bash site/scripts/check-doc-fences-test.sh
	@bash site/scripts/check-doc-fences.sh

# Self-test first, for the same reason (go-kure/launcher#1336). The tree is a built site:
# run the Hugo build with site/versions.toml first (CI's docs-build job does).
.PHONY: check-revision-shown
check-revision-shown: ## Check the built site shows its source commit (self-test, then site/public)
	@bash site/scripts/check-revision-shown-test.sh
	@bash site/scripts/check-revision-shown.sh

# Self-test first, for the same reason (go-kure/launcher#1335). The tree is the built site,
# as for check-revision-shown.
.PHONY: check-api-anchors
check-api-anchors: ## Check the built site keeps its pinned API-reference anchors and has no broken fragment link, and lists every hand-written part in the docs map (self-test, then site/public)
	@bash site/scripts/check-api-anchors-test.sh
	@bash site/scripts/check-api-anchors.sh

# Self-test first, for the same reason (go-kure/launcher#400).
# Commit messages in $(ISSUE_REFS_BASE)..HEAD are checked too (go-kure/launcher#732).
ISSUE_REFS_BASE ?= origin/main

.PHONY: check-issue-refs
check-issue-refs: ## Reject bare #N and ownerless repo#N references (self-test, the tree, then commit messages since ISSUE_REFS_BASE)
	@bash scripts/check-issue-refs-test.sh
	@bash scripts/check-issue-refs.sh
	@bash scripts/check-issue-refs.sh --commits $(ISSUE_REFS_BASE)

# A commit that changes what app.yaml accepts needs the (format) scope, or a
# Format-Scope trailer saying why not (go-kure/launcher#1279). Self-test first, then
# the commits in $(ISSUE_REFS_BASE)..HEAD.
.PHONY: check-format-scope
check-format-scope: ## Require the (format) scope on commits that change what app.yaml accepts (self-test, then commits since ISSUE_REFS_BASE)
	@bash scripts/check-format-scope-test.sh
	@bash scripts/check-format-scope.sh --commits $(ISSUE_REFS_BASE)

# =============================================================================
# Testing
# =============================================================================

.PHONY: test
test: ## Run all tests
	@echo "$(COLOR_YELLOW)Running tests...$(COLOR_RESET)"
	$(GO) test -timeout $(TEST_TIMEOUT) $(TEST_PACKAGES)
	@echo "$(COLOR_GREEN)All tests passed$(COLOR_RESET)"

.PHONY: test-short
test-short: ## Run short tests only (quick feedback)
	@echo "$(COLOR_YELLOW)Running short tests...$(COLOR_RESET)"
	$(GO) test -short -timeout $(TEST_TIMEOUT) $(TEST_PACKAGES)
	@echo "$(COLOR_GREEN)Short tests passed$(COLOR_RESET)"

.PHONY: test-race
test-race: ## Run tests with race detection
	@echo "$(COLOR_YELLOW)Running tests with race detection...$(COLOR_RESET)"
	$(GO) test -race -timeout $(TEST_TIMEOUT) $(TEST_PACKAGES)
	@echo "$(COLOR_GREEN)All race tests passed$(COLOR_RESET)"

.PHONY: test-coverage
test-coverage: $(COVERAGE_DIR) ## Run tests with coverage report
	@echo "$(COLOR_YELLOW)Running tests with coverage...$(COLOR_RESET)"
	$(GO) test -coverprofile=$(COVERAGE_DIR)/coverage.out -covermode=atomic $(TEST_PACKAGES)
	$(GO) tool cover -html=$(COVERAGE_DIR)/coverage.out -o $(COVERAGE_DIR)/coverage.html
	$(GO) tool cover -func=$(COVERAGE_DIR)/coverage.out | tail -1
	@echo "$(COLOR_GREEN)Coverage report generated: $(COVERAGE_DIR)/coverage.html$(COLOR_RESET)"

# Runs the suite itself, over a literal ./... and not TEST_PACKAGES, so the profile
# it checks is never a stale or partial one an earlier run left behind.
.PHONY: check-coverage
check-coverage: $(COVERAGE_DIR) ## Run all tests with coverage and check it against CI's threshold
	$(GO) test -coverprofile=$(COVERAGE_DIR)/coverage.out -covermode=atomic -timeout $(TEST_TIMEOUT) ./...
	bash scripts/check-coverage-test.sh
	bash scripts/check-coverage.sh $(COVERAGE_DIR)/coverage.out

.PHONY: test-benchmark
test-benchmark: ## Run benchmark tests
	@echo "$(COLOR_YELLOW)Running benchmarks...$(COLOR_RESET)"
	$(GO) test -bench=. -benchmem -run=^$$ -timeout 5m $(TEST_PACKAGES)
	@echo "$(COLOR_GREEN)Benchmarks completed$(COLOR_RESET)"

.PHONY: test-integration
test-integration: ## Run integration tests
	@echo "$(COLOR_YELLOW)Running integration tests...$(COLOR_RESET)"
	$(GO) test -tags=integration -timeout 5m $(TEST_PACKAGES)

$(COVERAGE_DIR):
	@mkdir -p $(COVERAGE_DIR)

# =============================================================================
# Code Quality
# =============================================================================

.PHONY: lint
lint: ## Run linters with golangci-lint
	@echo "$(COLOR_YELLOW)Running linting...$(COLOR_RESET)"
	@installed="$$(PATH="$$(go env GOPATH)/bin:$$PATH" golangci-lint --version 2>/dev/null | sed -n 's/.*version \([0-9.]*\).*/\1/p')"; \
	pinned="$(GOLANGCI_LINT_VERSION:v%=%)"; \
	if [ "$$installed" != "$$pinned" ]; then \
		echo "$(COLOR_RED)golangci-lint missing or version mismatch (found: $${installed:-none}, want: $$pinned). Installing $(GOLANGCI_LINT_VERSION)...$(COLOR_RESET)"; \
		tmp="$$(mktemp)"; \
		curl -sSfL https://golangci-lint.run/install.sh -o "$$tmp" && sh "$$tmp" -b $$(go env GOPATH)/bin $(GOLANGCI_LINT_VERSION); rc=$$?; rm -f "$$tmp"; \
		[ $$rc -eq 0 ] || { echo "$(COLOR_RED)golangci-lint install failed$(COLOR_RESET)"; exit 1; }; \
	fi
	@PATH="$$(go env GOPATH)/bin:$$PATH" golangci-lint --version
	@PATH="$$(go env GOPATH)/bin:$$PATH" golangci-lint run --timeout=25m $(LINT_FLAGS) ./...
	@echo "$(COLOR_GREEN)Linting passed$(COLOR_RESET)"

.PHONY: lint-fast
lint-fast: ## Run fast linters only (no type analysis)
	@echo "$(COLOR_YELLOW)Running fast linting...$(COLOR_RESET)"
	@PATH="$$PATH:$$(go env GOPATH)/bin" golangci-lint run --fast-only $(LINT_FLAGS) ./...
	@echo "$(COLOR_GREEN)Fast linting passed$(COLOR_RESET)"

# Finds the Go files goimports formats: every regular .go file outside
# testdata and outside directories whose names begin with "." or "_", the
# directories go fmt ./... skips too (".?*" keeps "." itself). testdata holds
# vendored upstream source that the tests hold byte for byte to its upstream
# blob ids, and .claude/worktrees other checkouts. Unlike go fmt ./..., it
# also takes the separate module under site/scripts/kuredepsync, as before.
GOIMPORTS_FIND = find . \( -name testdata -o -name '.?*' -o -name '_*' \) -prune -o -type f -name '*.go'

.PHONY: fmt
fmt: ## Format Go code
	@echo "$(COLOR_YELLOW)Formatting Go code...$(COLOR_RESET)"
	$(GO) fmt ./...
	@if command -v goimports >/dev/null 2>&1; then \
		$(GOIMPORTS_FIND) -exec goimports -w {} +; \
	else \
		PATH="$$(go env GOPATH)/bin:$$PATH" $(GOIMPORTS_FIND) -exec goimports -w {} + || echo "$(COLOR_RED)goimports not found, run 'make tools' to install$(COLOR_RESET)"; \
	fi
	@echo "$(COLOR_GREEN)Code formatted$(COLOR_RESET)"

.PHONY: vet
vet: ## Run go vet
	@echo "$(COLOR_YELLOW)Running go vet...$(COLOR_RESET)"
	$(GO) vet ./...
	@echo "$(COLOR_GREEN)Go vet completed$(COLOR_RESET)"

.PHONY: tidy
tidy: ## Tidy up go modules
	@echo "$(COLOR_YELLOW)Tidying modules...$(COLOR_RESET)"
	$(GO) mod tidy
	@echo "$(COLOR_GREEN)Modules tidied$(COLOR_RESET)"

.PHONY: vuln
vuln: ## Run vulnerability check with govulncheck
	@echo "$(COLOR_YELLOW)Running vulnerability check...$(COLOR_RESET)"
	@if ! command -v govulncheck >/dev/null 2>&1; then \
		echo "$(COLOR_YELLOW)Installing govulncheck...$(COLOR_RESET)"; \
		$(GO) install golang.org/x/vuln/cmd/govulncheck@latest; \
	fi
	@PATH="$$(go env GOPATH)/bin:$$PATH" govulncheck ./...
	@echo "$(COLOR_GREEN)Vulnerability check completed$(COLOR_RESET)"

# =============================================================================
# Development Utilities
# =============================================================================

.PHONY: tools
tools: ## Install development tools
	@echo "$(COLOR_YELLOW)Installing development tools...$(COLOR_RESET)"
	@if ! command -v golangci-lint >/dev/null 2>&1; then \
		tmp="$$(mktemp)"; \
		curl -sSfL https://golangci-lint.run/install.sh -o "$$tmp" && sh "$$tmp" -b $$(go env GOPATH)/bin $(GOLANGCI_LINT_VERSION); rc=$$?; rm -f "$$tmp"; \
		[ $$rc -eq 0 ] || { echo "golangci-lint install failed"; exit 1; }; \
		echo "Installed golangci-lint $(GOLANGCI_LINT_VERSION)"; \
	fi
	@if ! command -v goimports >/dev/null 2>&1; then \
		$(GO) install golang.org/x/tools/cmd/goimports@latest; \
		echo "Installed goimports"; \
	fi
	@if ! command -v goreleaser >/dev/null 2>&1; then \
		$(GO) install github.com/goreleaser/goreleaser/v2@latest; \
		echo "Installed goreleaser v2"; \
	fi
	@if ! command -v govulncheck >/dev/null 2>&1; then \
		$(GO) install golang.org/x/vuln/cmd/govulncheck@latest; \
		echo "Installed govulncheck"; \
	fi
	@echo "$(COLOR_GREEN)Development tools installed$(COLOR_RESET)"

.PHONY: sync-go-version
sync-go-version: ## Sync Go version from mise.toml to all files
	sh scripts/sync-go-version.sh
	./scripts/sync-versions.sh generate

.PHONY: check-go-version
check-go-version: ## Verify Go version consistency across all files
	@echo "$(COLOR_YELLOW)Checking Go version consistency...$(COLOR_RESET)"
	@if [ ! -f mise.toml ]; then \
		echo "$(COLOR_RED)Error: mise.toml not found$(COLOR_RESET)"; \
		exit 1; \
	fi
	@GO_VER=$$(grep '^go = ' mise.toml | cut -d'"' -f2); \
	if [ -z "$$GO_VER" ]; then \
		echo "$(COLOR_RED)Error: Could not extract Go version from mise.toml$(COLOR_RESET)"; \
		exit 1; \
	fi; \
	echo "Expected Go version: $$GO_VER"; \
	ERRORS=0; \
	for file in .github/workflows/*.yml .github/workflows/*.yaml; do \
		if [ -f "$$file" ]; then \
			if grep -qE '^\s*GO_VERSION:' "$$file"; then \
				FILE_VER=$$(grep -E '^\s*GO_VERSION:' "$$file" | head -1 | cut -d"'" -f2); \
				if [ "$$FILE_VER" != "$$GO_VER" ]; then \
					echo "$(COLOR_RED)✗ $$file has GO_VERSION: $$FILE_VER (expected $$GO_VER)$(COLOR_RESET)"; \
					ERRORS=$$((ERRORS + 1)); \
				else \
					echo "$(COLOR_GREEN)✓ $$file$(COLOR_RESET)"; \
				fi; \
			fi; \
			if grep -q "go-version:" "$$file"; then \
				FILE_VER=$$(grep "go-version:" "$$file" | grep -v "{{" | head -1 | sed "s/.*go-version: '\([^']*\)'.*/\1/"); \
				if [ -n "$$FILE_VER" ] && [ "$$FILE_VER" != "$$GO_VER" ]; then \
					echo "$(COLOR_RED)✗ $$file has go-version: $$FILE_VER (expected $$GO_VER)$(COLOR_RESET)"; \
					ERRORS=$$((ERRORS + 1)); \
				fi; \
			fi; \
		fi; \
	done; \
	for gomod in go.mod site/go.mod site/scripts/kuredepsync/go.mod; do \
		if [ ! -f "$$gomod" ]; then \
			echo "$(COLOR_RED)✗ $$gomod not found$(COLOR_RESET)"; \
			ERRORS=$$((ERRORS + 1)); \
			continue; \
		fi; \
		GOMOD_VER=$$(grep -E '^go ' "$$gomod" | head -1 | awk '{print $$2}'); \
		if [ "$$GOMOD_VER" != "$$GO_VER" ]; then \
			echo "$(COLOR_RED)✗ $$gomod has go $$GOMOD_VER (expected $$GO_VER)$(COLOR_RESET)"; \
			ERRORS=$$((ERRORS + 1)); \
		else \
			echo "$(COLOR_GREEN)✓ $$gomod$(COLOR_RESET)"; \
		fi; \
	done; \
	if [ ! -f AGENTS.md ]; then \
		echo "$(COLOR_RED)✗ AGENTS.md not found$(COLOR_RESET)"; \
		ERRORS=$$((ERRORS + 1)); \
	else \
		AGENTS_VER=$$(grep -E '^- \*\*Language\*\*: Go [0-9]+\.[0-9]+(\.[0-9]+)?$$' AGENTS.md | sed -E 's/^- \*\*Language\*\*: Go //'); \
		if [ -z "$$AGENTS_VER" ]; then \
			echo "$(COLOR_RED)✗ AGENTS.md has no matching '- **Language**: Go X.Y.Z' line$(COLOR_RESET)"; \
			ERRORS=$$((ERRORS + 1)); \
		elif [ "$$AGENTS_VER" != "$$GO_VER" ]; then \
			echo "$(COLOR_RED)✗ AGENTS.md has Go $$AGENTS_VER (expected $$GO_VER)$(COLOR_RESET)"; \
			ERRORS=$$((ERRORS + 1)); \
		else \
			echo "$(COLOR_GREEN)✓ AGENTS.md$(COLOR_RESET)"; \
		fi; \
	fi; \
	if [ $$ERRORS -eq 0 ]; then \
		echo "$(COLOR_GREEN)All files have consistent Go version $$GO_VER$(COLOR_RESET)"; \
	else \
		echo "$(COLOR_RED)Found $$ERRORS version mismatches. Run 'make sync-go-version' to fix.$(COLOR_RESET)"; \
		exit 1; \
	fi

# =============================================================================
# Development Environment
# =============================================================================

.PHONY: dev
dev: tools ## Set up development environment (mise, deps, git hooks)
	@echo "$(COLOR_YELLOW)Setting up mise...$(COLOR_RESET)"
	@if ! command -v mise >/dev/null 2>&1; then \
		echo "$(COLOR_RED)Warning: mise is not installed$(COLOR_RESET)"; \
		echo "Install mise from: https://mise.jdx.dev/getting-started.html"; \
	else \
		mise trust 2>/dev/null || true; \
		mise install; \
		echo "$(COLOR_GREEN)mise configured$(COLOR_RESET)"; \
	fi
	@$(MAKE) check-go-version
	@$(MAKE) deps
	@echo "$(COLOR_YELLOW)Installing pre-commit hook...$(COLOR_COMMIT)"
	@echo '#!/bin/bash' > .git/hooks/pre-commit
	@echo 'if command -v mise >/dev/null 2>&1; then' >> .git/hooks/pre-commit
	@echo '  mise exec -- make precommit' >> .git/hooks/pre-commit
	@echo 'else' >> .git/hooks/pre-commit
	@echo '  make precommit' >> .git/hooks/pre-commit
	@echo 'fi' >> .git/hooks/pre-commit
	@chmod +x .git/hooks/pre-commit
	@echo "$(COLOR_GREEN)Development environment ready$(COLOR_RESET)"

# =============================================================================
# CI/CD
# =============================================================================

.PHONY: check-kure-dep-sync
check-kure-dep-sync: ## Guard: launcher must not newly lead imported kure on shared direct deps
	cd site/scripts/kuredepsync && GOWORK=off go mod tidy && git diff --exit-code go.mod go.sum && GOWORK=off go vet ./... && GOWORK=off go test ./...
	bash site/scripts/check-kure-dep-sync.sh --base origin/main

.PHONY: check-tool-versions
check-tool-versions: ## Verify golangci-lint pin parity (Makefile/ci.yml/docs) against mise.toml
	sh scripts/check-tool-versions.sh

.PHONY: sync-tool-versions
sync-tool-versions: ## Sync golangci-lint pins (Makefile/ci.yml/docs) from mise.toml
	sh scripts/sync-tool-versions.sh

.PHONY: check-govulncheck-docs
check-govulncheck-docs: ## Verify govulncheck version parity (docs/github-workflows.md) against ci.yml
	sh scripts/check-govulncheck-docs.sh

.PHONY: sync-govulncheck-docs
sync-govulncheck-docs: ## Sync govulncheck doc mentions (docs/github-workflows.md) from ci.yml
	sh scripts/sync-govulncheck-docs.sh

.PHONY: gen-functions
gen-functions: ## Write docs/functions-surfaces.txt from the registered types and commands
	$(GO) test ./pkg/cmd/kurel -count=1 -run '^TestFunctionSurfacesAreCurrent$$' -update-surfaces

.PHONY: gen-vocabulary
gen-vocabulary: ## Write docs/oam/vocabulary.md from the vocabulary table
	$(GO) test ./pkg/oam -count=1 -run '^TestVocabularyPageIsCurrent$$' -update-vocabulary

.PHONY: verify-merge
verify-merge: ## Build and test a PR's merge ref (refs/pull/PR/merge), the tree its CI builds (PR=<n>)
	@test -n "$(PR)" || { echo "usage: make verify-merge PR=<pr-number>" >&2; exit 64; }
	bash scripts/verify-merge.sh '$(PR)'

.PHONY: test-verify-merge
test-verify-merge: ## Self-test scripts/verify-merge.sh against a throwaway fixture repository
	bash scripts/test/verify-merge-test.sh

.PHONY: test-pin-impact
test-pin-impact: ## Run scripts/check-pin-impact.sh's hermetic cases (stub curl, throwaway git repositories, no network)
	bash scripts/test/run-tests.sh

.PHONY: test-forbidden-terms
test-forbidden-terms: ## Self-test the vendor scripts' guard matcher and cliff.toml's changelog scrub against the forbidden-terms guard (throwaway repositories, no network; needs git-cliff on PATH)
	bash scripts/test/forbidden-terms-test.sh

.PHONY: check
check: lint vet test-short check-kure-dep-sync check-tool-versions check-govulncheck-docs test-verify-merge test-pin-impact test-forbidden-terms check-issue-refs check-format-scope ## Quick code quality check (lint, vet, short tests, kure dep sync, tool pins, verify-merge self-test, pin-impact cases, forbidden-terms self-test, issue refs)

.PHONY: precommit
precommit: fmt tidy lint test check-kure-dep-sync check-tool-versions check-govulncheck-docs test-verify-merge test-pin-impact test-forbidden-terms check-issue-refs check-format-scope ## Run fast pre-commit checks (fmt, tidy, lint, test, kure dep sync, tool pins, verify-merge self-test, pin-impact cases, forbidden-terms self-test, issue refs)

.PHONY: ci
ci: deps fmt tidy lint vet test test-race test-coverage test-integration build vuln check-kure-dep-sync check-tool-versions check-govulncheck-docs test-verify-merge test-pin-impact check-issue-refs check-format-scope ## Run comprehensive CI pipeline

# =============================================================================
# Cleanup
# =============================================================================

.PHONY: clean
clean: ## Clean build artifacts and caches
	@echo "$(COLOR_YELLOW)Cleaning build artifacts...$(COLOR_RESET)"
	rm -rf $(BUILD_DIR) $(COVERAGE_DIR)
	$(GO) clean -cache -testcache -modcache
	@echo "$(COLOR_GREEN)Cleanup completed$(COLOR_RESET)"

# =============================================================================
# Changelog
# =============================================================================

# No target writes CHANGELOG.md: the shared Release workflow's release script
# prepends each release's section and published sections are never
# regenerated (go-kure/launcher#561). Releasing: docs/releasing.md.
.PHONY: changelog-preview
changelog-preview: ## Preview unreleased changelog entries
	@echo "$(COLOR_YELLOW)Previewing unreleased changes...$(COLOR_RESET)"
	git cliff --unreleased

# =============================================================================
# GoReleaser snapshot (releases run through the Release workflow)
# =============================================================================

.PHONY: release-snapshot
release-snapshot: ## Test GoReleaser locally (no tag, no publish)
	@echo "$(COLOR_YELLOW)Running GoReleaser snapshot...$(COLOR_RESET)"
	@if ! command -v goreleaser >/dev/null 2>&1; then \
		echo "$(COLOR_RED)goreleaser not found. Run 'make tools' to install.$(COLOR_RESET)"; \
		exit 1; \
	fi
	goreleaser release --snapshot --clean
	@echo "$(COLOR_GREEN)Snapshot build completed. Artifacts in dist/$(COLOR_RESET)"

# =============================================================================
# Default target
# =============================================================================

.DEFAULT_GOAL := help
