.PHONY: help build test test-ci test-ci-race test-ci-parallel lint lint-debug-cold lint-openapi lint-yaml lint-js lint-docs lint-shell vulncheck ci ci-fast fmt clean run dev serve serve-stop install-tools install-pyshacl test-contracts validate-shapes sqlc sqlc-generate sqlc-check migrate-up migrate-down migrate-river coverage-check docker-up docker-db docker-down docker-logs docker-rebuild docker-clean docker-compose-lint test-clean db-setup db-init db-check setup deploy-package test-local test-staging test-staging-smoke test-production-smoke test-remote agent-clean e2e e2e-pytest webfiles webfiles-bootstrap release release-check release-dry-run deploy-staging deploy-production rollback-staging rollback-production scrape-staging scrape-staging-t0 staging-reset-scrape remote-staging remote-production

.PHONY: test-unit test-unit-coverage test-tooling test-skill-briefs

# Shared local/CI/release unit package contract. CLI regressions belong in every gate.
UNIT_TEST_ROOTS := ./internal/... ./cmd/... ./tests/fixtures/
UNIT_TEST_FLAGS ?=

# Agent-aware command runner
# Set AGENT=1 to capture verbose output to .agent-output/ and show only summaries.
# Supports parallel sessions via AGENT_SESSION=<id>.
# Usage: AGENT=1 make test
#        AGENT=1 AGENT_SESSION=session1 make ci
#
# NOTE for AI agents: always prefer `scripts/agent-run.sh make <target>` over
# bare `make <target>` or `AGENT=1 make <target>`.
# rtk (the shell proxy) rewrites bare `make ...` to `rtk make ...`, which gives
# token-compressed output but NO persistent .agent-output/ log and NO Go-specific
# failure extraction with L:NNN line references. scripts/agent-run.sh is
# recognised as a passthrough by rtk, so both benefits are preserved.
ifdef AGENT
RUN := scripts/agent-run.sh
else
RUN :=
endif

MIGRATIONS_DIR := internal/storage/postgres/migrations
DOCKER_COMPOSE_DIR := deploy/docker
DOCKER_COMPOSE_FILE := $(DOCKER_COMPOSE_DIR)/docker-compose.yml
DB_NAME ?= togather
DB_USER ?= $(USER)
DB_PORT ?= 5432

# Default target
help:
	@echo "Togather Server - Build Commands"
	@echo ""
	@echo "Getting Started:"
	@echo "  make setup         - 🚀 Interactive first-time setup (RECOMMENDED)"
	@echo ""
	@echo "Available targets:"
	@echo "  make build         - Build the server binary"
	@echo "  make webfiles      - Generate web/robots.txt and sitemap.xml"
	@echo "  make test          - Run all tests"
	@echo "  make test-ci       - Run all test suites (fast, no race detector)"
	@echo "  make test-tooling  - Run hermetic operational safeguard regressions (no DB)"
	@echo "  make test-skill-briefs - Test discovery and review briefs (Python 3 with PyYAML)"
	@echo "  make test-ci-race  - Run tests exactly as CI does (with race detector, ~10min)"
	@echo "  make lint          - Run golangci-lint"
	@echo "  make lint-debug-cold - Debug GH Actions lint failures (cold cache, slow)"
	@echo "  make lint-openapi  - Validate OpenAPI specification"
	@echo "  make lint-yaml     - Validate YAML files (GitHub workflows, configs)"
	@echo "  make lint-js       - Validate JavaScript syntax (web/admin/static/js)"
	@echo "  make lint-docs     - Check docs and skill links and documented API query parameters"
	@echo "  make lint-shell    - Lint shell scripts with shellcheck"
	@echo "  make vulncheck     - Run govulncheck vulnerability scan"
	@echo "  make ci            - Run full CI pipeline (warm lint by default; use COLD=1 for GH Actions parity)"
	@echo "  make ci-fast       - Run fast CI pipeline for agents (~90s, warm lint, parallel tests)"
	@echo "  make test-v        - Run tests with verbose output"
	@echo "  make test-race     - Run tests with race detector"
	@echo "  make coverage      - Run tests with coverage report (enforces 35% min threshold)"
	@echo "  make coverage-check - Check if coverage meets 35% min threshold"
	@echo "  make fmt           - Format all Go files"
	@echo "  make clean         - Remove build artifacts"
	@echo "  make run           - Build and run the server (kills existing first), log to temp/server.log"
	@echo "  make serve         - Build and run the server in the background (PID file + log); for agents/scripts"
	@echo "  make serve-stop    - Stop the background server started by 'make serve'"
	@echo "  make dev           - Run in development mode with live reload (requires air from install-tools)"
	@echo "  make stop          - Stop running server processes"
	@echo "  make restart       - Restart the server (stop + run, full rebuild)"
	@echo "  make restart-quick - Quick restart without rebuild (local only)"
	@echo "  make restart-staging - Restart staging server via SSH"
	@echo "  make restart-production - Restart production server via SSH"
	@echo "  make restart-slot SLOT=blue|green ENV=local|staging|production - Restart specific slot"
	@echo "  make deploy-package - Build deployment package (binary + configs, no source)"
	@echo "  make install-tools - Install development tools (Go tools)"
	@echo "  make install-pyshacl - Install pyshacl for SHACL validation"
	@echo "  make test-contracts - Run contract tests (requires pyshacl)"
	@echo "  make validate-shapes - Validate SHACL shapes against sample data"
	@echo "  make sqlc          - Generate SQLc code (alias for sqlc-generate)"
	@echo "  make sqlc-generate - Generate SQLc code from SQL queries"
	@echo "  make migrate-up    - Run database migrations"
	@echo "  make migrate-down  - Roll back one migration"
	@echo "  make migrate-river - Run River job queue migrations"
	@echo "  make docker-compose-lint - Validate docker-compose YAML files"
	@echo ""
	@echo "Remote Testing:"
	@echo "  make test-local           - Run all tests on local server"
	@echo "  make test-staging         - Run all tests on staging server"
	@echo "  make test-staging-smoke   - Run smoke tests on staging server"
	@echo "  make test-production-smoke - Run smoke tests on production (read-only)"
	@echo "  make test-remote ENV=<env> TYPE=<type> - Run custom remote tests"
	@echo ""
	@echo "Release:"
	@echo "  make release-check        - Validate readiness for release (dry run)"
	@echo "  make release VERSION=x.y.z - Full release: validate, tag, push (triggers GitHub Actions)"
	@echo "  make deploy-staging VERSION=vX.Y.Z   - Deploy tagged version to staging"
	@echo "  make deploy-production VERSION=vX.Y.Z - Deploy tagged version to production"
	@echo "  make rollback-staging     - Rollback staging to previous deployment"
	@echo "  make rollback-production  - Rollback production to previous deployment"
	@echo "  (Or use /release command in OpenCode for agent-assisted changelog generation)"
	@echo ""
	@echo "Remote Server Commands (run CLI commands on staging/production):"
	@echo "  make remote-staging CMD=\"token-exchange\""              # Exchange admin API key for JWT
	@echo "  make remote-staging CMD=\"api-key create my-agent --role admin\""   # Create admin API key
	@echo "  make remote-staging CMD=\"scrape failures\""
	@echo "  make remote-production CMD=\"events\""
	@echo ""
	@echo "Staging Scrape Workflow:"
	@echo "  make scrape-staging       - Scrape all enabled sources to staging"
	@echo "  make scrape-staging-t0    - Scrape only T0 (JSON-LD) sources to staging"
	@echo "  make staging-reset-scrape - Reset staging DB and scrape T0 sources"
	@echo ""
	@echo "E2E / Playwright Tests (requires running server + uvx):"
	@echo "  make e2e               - Run all Python E2E tests (pytest + standalone)"
	@echo "  make e2e-pytest        - Run only pytest-based E2E tests"
	@echo ""
	@echo "Docker Development:"
	@echo "  make docker-up     - Start database and server in Docker (port 5433)"
	@echo "  make docker-db     - Start only database in Docker (port 5433)"
	@echo "  make docker-down   - Stop all Docker containers"
	@echo "  make docker-logs   - View Docker container logs"
	@echo "  make docker-rebuild - Rebuild and restart containers"
	@echo "  make docker-clean  - Stop containers and remove volumes"
	@echo "  make test-clean    - Remove reusable test containers (free disk space)"
	@echo ""
	@echo "Local PostgreSQL Setup:"
	@echo "  make db-check      - Check if local PostgreSQL has required extensions"
	@echo "  make db-setup      - Create local database with extensions"
	@echo "  make db-init       - Create .env for local PostgreSQL development"

# Build variables
# Override via env: VERSION=foo GIT_COMMIT=bar BUILD_DATE=baz make build
LDFLAGS_VERSION := $(shell bash scripts/ldflags.sh)
LDFLAGS := $(LDFLAGS_VERSION)

# Build the server
build:
	@echo "Building server..."
	@mkdir -p bin
	@$(MAKE) webfiles-bootstrap
	@$(RUN) go build -ldflags "$(LDFLAGS)" -o bin/togather-server ./cmd/server
	@ln -sf bin/togather-server server

# Bootstrap web files from templates for fresh clones (no server required)
webfiles-bootstrap:
	@if [ ! -f web/robots.txt ]; then \
		echo "Bootstrapping web/robots.txt from template..."; \
		sed 's|https://togather\.foundation|https://localhost:8080|g' web/robots.txt.template > web/robots.txt; \
	fi
	@if [ ! -f web/sitemap.xml ]; then \
		echo "Bootstrapping web/sitemap.xml from template..."; \
		sed 's|https://togather\.foundation|https://localhost:8080|g' web/sitemap.xml.template > web/sitemap.xml; \
	fi

# Generate web files for embedding (robots.txt, sitemap.xml)
webfiles:
	@echo "Generating web files..."
	@./server webfiles --domain localhost:8080 --output web/

# Run all tests
test:
	@echo "Running tests..."
	@go test ./...

# Run all unit/CLI tests, including packages without coverage instrumentation.
test-unit:
	@$(RUN) go test -v $(UNIT_TEST_FLAGS) $(UNIT_TEST_ROOTS)

# Only instrument packages that contain tests. No-test operator entrypoints can
# trigger "go: no such tool covdata" on Go 1.25+; new tests opt in automatically.
test-unit-coverage:
	@set -e; PKGS=$$(go list -f '{{if or .TestGoFiles .XTestGoFiles}}{{.ImportPath}}{{end}}' $(UNIT_TEST_ROOTS)); \
	$(RUN) go test -v $(UNIT_TEST_FLAGS) -coverprofile=coverage.out -covermode=atomic $$PKGS

# Hermetic operational regression checks: fake Docker/HTTP/load clients, no live DB.
test-tooling:
	@$(RUN) bash scripts/testing/doc-checks-test.sh
	@$(RUN) bash deploy/testing/deploy-verification-behavior-test.sh
	@$(RUN) bash deploy/testing/deploy-rollback-behavior-test.sh
	@$(RUN) bash deploy/testing/deploy-preflight-behavior-test.sh
	@$(RUN) bash deploy/testing/deploy-snapshot-behavior-test.sh
	@$(RUN) bash deploy/testing/deploy-sync-behavior-test.sh
	@$(RUN) bash deploy/testing/smoke-readonly-behavior-test.sh
	@$(RUN) bash deploy/testing/performance-probe-behavior-test.sh

SKILL_PYTHON ?= python3

test-skill-briefs:
	@$(RUN) $(SKILL_PYTHON) -B -m unittest discover -s skills/discover-sources/scripts -v
	@$(RUN) $(SKILL_PYTHON) -B -m unittest discover -s skills/togather-review/scripts -v

# Run all test suites (fast, no race detector — use for local pre-push checks)
test-ci:
	@echo "Running all test suites..."
	@echo ""
	@echo "==> Running unit tests..."
	@$(MAKE) test-unit-coverage
	@echo ""
	@$(MAKE) test-ci-parallel
	@echo ""
	@echo "✓ All tests passed!"

# Run integration test suites in parallel
test-ci-parallel:
	@echo "==> Running test suites in parallel..."
	@if ! command -v pyshacl > /dev/null 2>&1; then \
		echo "WARNING: pyshacl not found. SHACL validation will be skipped."; \
		echo "Install with: make install-pyshacl"; \
		echo ""; \
	fi
	@mkdir -p .ci-logs
	@FAIL=0; \
	go test -v ./tests/contracts/...        > .ci-logs/contracts.log 2>&1 & PID_CONTRACTS=$$!; \
	go test -v ./tests/integration/...      > .ci-logs/integration.log 2>&1 & PID_INTEGRATION=$$!; \
	go test -v ./tests/integration_batch/...> .ci-logs/integration_batch.log 2>&1 & PID_BATCH=$$!; \
	go test -v ./tests/e2e/...              > .ci-logs/e2e.log 2>&1 & PID_E2E=$$!; \
	echo ""; \
	CONTRACTS_RC=0; INTEGRATION_RC=0; BATCH_RC=0; E2E_RC=0; \
	wait $$PID_CONTRACTS || CONTRACTS_RC=$$?; \
	wait $$PID_INTEGRATION || INTEGRATION_RC=$$?; \
	wait $$PID_BATCH || BATCH_RC=$$?; \
	wait $$PID_E2E || E2E_RC=$$?; \
	echo "==> Test Suite Results:"; \
	echo ""; \
	if [ $$CONTRACTS_RC -eq 0 ]; then \
		echo "  ✓ contracts"; \
	else \
		echo "  ✗ contracts (exit $$CONTRACTS_RC)"; \
		echo "    Last 20 lines:"; \
		tail -20 .ci-logs/contracts.log | sed 's/^/    /'; \
		echo "    Full log: .ci-logs/contracts.log"; \
		FAIL=1; \
	fi; \
	if [ $$INTEGRATION_RC -eq 0 ]; then \
		echo "  ✓ integration"; \
	else \
		echo "  ✗ integration (exit $$INTEGRATION_RC)"; \
		echo "    Last 20 lines:"; \
		tail -20 .ci-logs/integration.log | sed 's/^/    /'; \
		echo "    Full log: .ci-logs/integration.log"; \
		FAIL=1; \
	fi; \
	if [ $$BATCH_RC -eq 0 ]; then \
		echo "  ✓ integration_batch"; \
	else \
		echo "  ✗ integration_batch (exit $$BATCH_RC)"; \
		echo "    Last 20 lines:"; \
		tail -20 .ci-logs/integration_batch.log | sed 's/^/    /'; \
		echo "    Full log: .ci-logs/integration_batch.log"; \
		FAIL=1; \
	fi; \
	if [ $$E2E_RC -eq 0 ]; then \
		echo "  ✓ e2e"; \
	else \
		echo "  ✗ e2e (exit $$E2E_RC)"; \
		echo "    Last 20 lines:"; \
		tail -20 .ci-logs/e2e.log | sed 's/^/    /'; \
		echo "    Full log: .ci-logs/e2e.log"; \
		FAIL=1; \
	fi; \
	echo ""; \
	exit $$FAIL

# Run tests exactly as CI does (with race detector — slow, ~10min)
test-ci-race:
	@echo "Running tests exactly as CI does (with race detector)..."
	@echo ""
	@echo "==> Running unit tests..."
	@$(MAKE) test-unit-coverage UNIT_TEST_FLAGS="$(UNIT_TEST_FLAGS) -race"
	@echo ""
	@echo "==> Running contract tests..."
	@if ! command -v pyshacl > /dev/null 2>&1; then \
		echo "WARNING: pyshacl not found. SHACL validation will be skipped."; \
		echo "Install with: make install-pyshacl"; \
		echo ""; \
	fi
	@$(RUN) go test -v -race ./tests/contracts/...
	@echo ""
	@echo "==> Running integration tests..."
	@$(RUN) go test -v -race ./tests/integration/...
	@echo ""
	@echo "==> Running batch integration tests (with River workers)..."
	@$(RUN) go test -v -race ./tests/integration_batch/...
	@echo ""
	@echo "==> Running E2E tests..."
	@$(RUN) go test -v -race ./tests/e2e/...
	@echo ""
	@echo "✓ All tests passed!"

# Run tests with verbose output
test-v:
	@echo "Running tests (verbose)..."
	@$(RUN) go test -v ./...

# Run tests with race detector
test-race:
	@echo "Running tests with race detector..."
	@$(RUN) go test -race ./...

# Generate coverage report
coverage:
	@echo "Generating coverage report..."
	@$(RUN) go test -coverprofile=coverage.out ./...
	@go tool cover -html=coverage.out -o coverage.html
	@echo "Coverage report generated: coverage.html"
	@$(MAKE) coverage-check

# Check coverage threshold 35% minimum)
coverage-check:
	@echo ""
	@echo "Checking coverage threshold (35% minimum)..."
	@COVERAGE=$$(go tool cover -func=coverage.out | awk '$$1 == "total:" {gsub(/%/, "", $$3); print $$3}'); \
	THRESHOLD=35; \
	if [ -z "$$COVERAGE" ]; then \
		echo "ERROR: Could not parse coverage percentage"; \
		exit 1; \
	fi; \
	echo "Current coverage: $$COVERAGE%"; \
	if [ $$(echo "$$COVERAGE >= $$THRESHOLD" | bc) -eq 1 ]; then \
		echo "✓ Coverage meets threshold ($$COVERAGE% >= $$THRESHOLD%)"; \
	else \
		echo "✗ Coverage below threshold ($$COVERAGE% < $$THRESHOLD%)"; \
		echo ""; \
		echo "To improve coverage:"; \
		echo "  1. Run 'make coverage' to generate HTML report"; \
		echo "  2. Open coverage.html to see uncovered lines"; \
		echo "  3. Add tests for uncovered code paths"; \
		exit 1; \
	fi

# ============================================================================
# Remote Testing
# ============================================================================

# Test local server (all tests)
test-local:
	@echo "Running all tests on local server..."
	@./deploy/scripts/test-remote.sh local all

# Test staging server (all tests)
test-staging:
	@echo "Running all tests on staging server..."
	@./deploy/scripts/test-remote.sh staging all

# Test staging server (smoke tests only)
test-staging-smoke:
	@echo "Running smoke tests on staging server..."
	@./deploy/scripts/test-remote.sh staging smoke

# Test production server (smoke tests only, read-only)
test-production-smoke:
	@echo "Running smoke tests on production server (read-only)..."
	@./deploy/scripts/test-remote.sh production smoke

# Generic remote test target (use ENV and TYPE variables)
# Example: make test-remote ENV=staging TYPE=smoke
test-remote:
	@if [ -z "$(ENV)" ]; then \
		echo "ERROR: ENV variable is required"; \
		echo "Usage: make test-remote ENV=<local|staging|production> TYPE=<smoke|perf|all>"; \
		exit 1; \
	fi
	@TYPE=$${TYPE:-smoke}; \
	echo "Running $$TYPE tests on $(ENV) server..."; \
	./deploy/scripts/test-remote.sh $(ENV) $$TYPE

# ============================================================================
# E2E / Playwright Tests (Python)
# ============================================================================
# Requires: uvx, playwright browsers (uvx --from playwright playwright install chromium)
# Server must be running (make dev or make run)
# See tests/e2e/AGENTS.md for full documentation

# Run all Python e2e tests (pytest + standalone scripts)
e2e:
	@echo "Running all Python E2E tests..."
	@echo ""
	@echo "==> Running pytest-playwright tests (user management)..."
	@uvx --from pytest-playwright --with playwright --with pytest pytest tests/e2e/test_user_management.py -v
	@echo ""
	@echo "==> Running pytest tests (self-managed browser)..."
	@uvx --from playwright --with playwright --with pytest pytest tests/e2e/test_email_validation.py tests/e2e/test_password_strength.py tests/e2e/test_modal_cleanup.py -v
	@echo ""
	@echo "==> Running standalone test scripts..."
	@uvx --from playwright --with playwright python tests/e2e/test_review_queue.py
	@uvx --from playwright --with playwright python tests/e2e/test_keyboard_accessibility.py
	@uvx --from playwright --with playwright python tests/e2e/test_admin_ui_python.py
	@echo ""
	@echo "✓ All E2E tests passed!"

# Run only pytest-based e2e tests (faster, better output)
e2e-pytest:
	@echo "Running pytest-based E2E tests..."
	@uvx --from pytest-playwright --with playwright --with pytest pytest tests/e2e/test_user_management.py tests/e2e/test_review_queue.py -v
	@echo ""
	@uvx --from playwright --with playwright --with pytest pytest tests/e2e/test_email_validation.py tests/e2e/test_password_strength.py tests/e2e/test_modal_cleanup.py -v

# Use the same release as GitHub Actions.
GOLANGCI_LINT_VERSION := $(shell cat .golangci-lint-version)
GOLANGCI_LINT_DIR := $(HOME)/go/bin/golangci-lint-$(GOLANGCI_LINT_VERSION)
GOLANGCI_LINT := $(GOLANGCI_LINT_DIR)/golangci-lint

.PHONY: check-golangci-lint install-golangci-lint
check-golangci-lint:
	@test -x "$(GOLANGCI_LINT)" || { echo "Install golangci-lint $(GOLANGCI_LINT_VERSION) with 'make install-golangci-lint'"; exit 1; }

install-golangci-lint:
	curl -fsSL https://raw.githubusercontent.com/golangci/golangci-lint/$(GOLANGCI_LINT_VERSION)/install.sh | sh -s -- -b "$(GOLANGCI_LINT_DIR)" "$(GOLANGCI_LINT_VERSION)"
	@"$(GOLANGCI_LINT)" version

lint: check-golangci-lint
	@"$(GOLANGCI_LINT)" run --timeout=5m --allow-parallel-runners ./...

# Cold-cache lint for debugging GitHub Actions failures locally.
lint-debug-cold: check-golangci-lint
	@cache_dir=$$(mktemp -d) && \
	trap 'rm -rf "$$cache_dir"' EXIT && \
	GOLANGCI_LINT_CACHE="$$cache_dir" "$(GOLANGCI_LINT)" run --timeout=5m --allow-parallel-runners ./...

# Validate OpenAPI specification
lint-openapi:
	@echo "Validating OpenAPI specification..."
	@if command -v vacuum > /dev/null 2>&1; then \
		vacuum lint -r .vacuum.yaml -d -s docs/api/openapi.yaml; \
	elif [ -f $(HOME)/go/bin/vacuum ]; then \
		$(HOME)/go/bin/vacuum lint -r .vacuum.yaml -d -s docs/api/openapi.yaml; \
	elif [ -f $(GOPATH)/bin/vacuum ]; then \
		$(GOPATH)/bin/vacuum lint -r .vacuum.yaml -d -s docs/api/openapi.yaml; \
	else \
		echo "vacuum not found. Install with 'make install-tools'"; \
		exit 1; \
	fi

# Validate YAML files (GitHub workflows, configs)
# The workflow pass mirrors the CI "Validate YAML" job exactly (yamllint --strict over
# .github/workflows/ with .yamllint.yml), so a warning that fails CI also fails here.
lint-yaml:
	@echo "Validating YAML files..."
	@EXIT_CODE=0; \
	if command -v docker > /dev/null 2>&1; then \
		YAMLLINT="docker run --rm -v $(PWD):/data cytopia/yamllint:latest -c /data/.yamllint.yml -f parsable"; \
		BASE=/data/; \
	elif command -v yamllint > /dev/null 2>&1; then \
		YAMLLINT="yamllint -c .yamllint.yml -f parsable"; \
		BASE=; \
	elif command -v uvx > /dev/null 2>&1; then \
		YAMLLINT="uvx --quiet yamllint -c .yamllint.yml -f parsable"; \
		BASE=; \
	else \
		echo "WARNING: docker and yamllint not found. Skipping YAML validation."; \
		echo "Install docker, or yamllint (pipx install yamllint / uv tool install yamllint)."; \
		exit 0; \
	fi; \
	echo "  GitHub workflows (CI-equivalent, warnings fail)..."; \
	$$YAMLLINT --strict $${BASE}.github/workflows/ || EXIT_CODE=1; \
	echo "  Config and compose files..."; \
	$$YAMLLINT $${BASE}.yamllint.yml \
		$${BASE}deploy/docker/docker-compose.yml \
		$${BASE}deploy/docker/docker-compose.blue-green.yml || EXIT_CODE=1; \
	if [ $$EXIT_CODE -eq 0 ]; then \
		echo "✓ YAML validation passed"; \
	else \
		echo "✗ YAML validation found errors"; \
		exit 1; \
	fi

# Validate JavaScript syntax (requires esbuild)
lint-js:
	@echo "Validating JavaScript files..."
	@ESBUILD=""; \
	if command -v esbuild > /dev/null 2>&1; then \
		ESBUILD=esbuild; \
	elif [ -f $(HOME)/go/bin/esbuild ]; then \
		ESBUILD=$(HOME)/go/bin/esbuild; \
	elif [ -f $(GOPATH)/bin/esbuild ]; then \
		ESBUILD=$(GOPATH)/bin/esbuild; \
	else \
		echo "esbuild not found. Install with: go install github.com/evanw/esbuild/cmd/esbuild@latest"; \
		exit 1; \
	fi; \
	EXIT_CODE=0; \
	for file in $$(find web/admin/static/js -name "*.js" -not -name "*.min.js" -not -name "test-*.js"); do \
		echo "  Checking $$file..."; \
		if ! $$ESBUILD $$file --bundle --outfile=/dev/null --log-level=error 2>&1; then \
			EXIT_CODE=1; \
		fi; \
	done; \
	if [ $$EXIT_CODE -eq 0 ]; then \
		echo "✓ JavaScript validation passed"; \
	else \
		echo "✗ JavaScript validation found errors"; \
		exit 1; \
	fi

# Run vulnerability scan (requires govulncheck)

# Check repository Markdown links and documented REST parameter names
lint-docs:
	@echo "Checking Markdown file links..."
	@scripts/check-doc-links.sh
	@echo ""
	@echo "Checking documented API query parameters..."
	@scripts/check-doc-params.sh

# Lint shell scripts with shellcheck (errors only in CI; use SHELLCHECK_SEVERITY=warning for full output)
lint-shell:
	@echo "Linting shell scripts..."
	@if command -v shellcheck > /dev/null 2>&1; then \
		SHELLCHECK=shellcheck; \
	elif [ -f $(HOME)/.local/bin/shellcheck ]; then \
		SHELLCHECK=$(HOME)/.local/bin/shellcheck; \
	else \
		echo "shellcheck not found. Install from https://github.com/koalaman/shellcheck#installing"; \
		exit 1; \
	fi; \
	SEVERITY=$${SHELLCHECK_SEVERITY:-error}; \
	$$SHELLCHECK --severity=$$SEVERITY scripts/*.sh deploy/scripts/*.sh && \
	echo "✓ Shell script lint passed"


vulncheck:
	@echo "Running govulncheck..."
	@if command -v govulncheck > /dev/null 2>&1; then \
		govulncheck ./...; \
	elif [ -f $(HOME)/go/bin/govulncheck ]; then \
		$(HOME)/go/bin/govulncheck ./...; \
	elif [ -f $(GOPATH)/bin/govulncheck ]; then \
		$(GOPATH)/bin/govulncheck ./...; \
	else \
		echo "govulncheck not found. Install with 'make install-tools'"; \
		exit 1; \
	fi

# Validate docker-compose files
docker-compose-lint:
	@echo "Validating docker-compose files..."
	@if ! command -v docker > /dev/null 2>&1; then \
		echo "✗ docker not found. Install Docker to validate compose files"; \
		exit 1; \
	fi
	@cd $(DOCKER_COMPOSE_DIR) && config=$$(docker compose -f docker-compose.yml config --format json) && \
		printf '%s' "$$config" | python3 -c 'import json, sys; sys.exit(0 if json.load(sys.stdin)["services"]["app"].get("init") is True else "app must enable init")'
	@echo "✓ docker-compose.yml is valid and app enables init"
	@cd $(DOCKER_COMPOSE_DIR) && config=$$(docker compose -f docker-compose.blue-green.yml config --format json) && \
		printf '%s' "$$config" | python3 -c 'import json, sys; services = json.load(sys.stdin)["services"]; sys.exit(0 if all(services[name].get("init") is True for name in ("togather-blue", "togather-green")) else "both deployment slots must enable init")'
	@echo "✓ docker-compose.blue-green.yml is valid and both slots enable init"

# Run full CI pipeline locally
ci: sqlc-generate vulncheck
	@# Use COLD=1 to replicate GitHub Actions cold-cache lint (slow, for debugging GH failures)
	@if [ "$(COLD)" = "1" ]; then \
		$(MAKE) lint-debug-cold; \
	else \
		$(MAKE) lint; \
	fi
	@echo ""
	@echo "=========================================="
	@echo "Starting CI pipeline at $$(date '+%H:%M:%S')"
	@echo "=========================================="
	@date +%s > .ci-start-time
	@echo ""
	@echo "==> Validating YAML files..."
	@$(MAKE) lint-yaml
	@echo ""
	@echo "==> Validating JavaScript files..."
	@$(MAKE) lint-js
	@echo ""
	@echo "==> Checking Markdown file links..."
	@$(MAKE) lint-docs
	@echo ""
	@echo "==> Linting shell scripts..."
	@$(MAKE) lint-shell
	@echo ""
	@echo "==> Testing operational tooling..."
	@$(MAKE) test-tooling
	@$(MAKE) test-skill-briefs
	@echo ""
	@echo "==> Checking code formatting..."
	@if [ "$$(gofmt -l . | wc -l)" -gt 0 ]; then \
		echo "✗ Code is not formatted. Run 'make fmt'"; \
		gofmt -l .; \
		exit 1; \
	else \
		echo "✓ Code is properly formatted"; \
	fi
	@echo ""
	@echo "==> Validating OpenAPI specification..."
	@$(MAKE) lint-openapi
	@echo ""
	@echo "==> Validating docker-compose files..."
	@$(MAKE) docker-compose-lint
	@echo ""
	@echo "==> Building server..."
	@$(MAKE) build
	@if [ ! -f bin/togather-server ]; then \
		echo "✗ Build failed: binary not found"; \
		exit 1; \
	fi
	@echo "✓ Build successful"
	@echo ""
	@echo "==> Generating web files..."
	@$(MAKE) webfiles
	@echo "✓ Web files generated"
	@echo ""
	@echo "==> Checking SQLc generation is up to date..."
	@$(MAKE) --no-print-directory sqlc-check
	@echo ""
	@$(MAKE) test-ci
	@echo ""
	@echo "=========================================="
	@echo "✓ All CI checks passed!"
	@if [ -f .ci-start-time ]; then \
		CI_START=$$(cat .ci-start-time); \
		CI_END=$$(date +%s); \
		CI_DURATION=$$((CI_END - CI_START)); \
		CI_MINUTES=$$((CI_DURATION / 60)); \
		CI_SECONDS=$$((CI_DURATION % 60)); \
		echo "Completed at $$(date '+%H:%M:%S') (took $${CI_MINUTES}m $${CI_SECONDS}s)"; \
		rm -f .ci-start-time; \
	fi
	@echo "=========================================="

# Fast CI gate for agent pre-commit use (~90s).
# Skips: vulncheck, webfiles, and docker-compose-lint.
# lint-yaml runs here too: it prefers docker, but falls back to a local yamllint
# (or `uvx yamllint`) so the workflow-YAML gate that fails CI is reproducible offline.
# The SQLc step regenerates and verifies drift, so stale committed output fails here.
ci-fast:
	@echo ""
	@echo "=========================================="
	@echo "Starting fast CI pipeline at $$(date '+%H:%M:%S')"
	@echo "=========================================="
	@date +%s > .ci-start-time
	@echo ""
	@$(MAKE) lint
	@echo ""
	@echo "==> Checking code formatting..."
	@if [ "$$(gofmt -l . | wc -l)" -gt 0 ]; then \
		echo "✗ Code is not formatted. Run 'make fmt'"; \
		gofmt -l .; \
		exit 1; \
	else \
		echo "✓ Code is properly formatted"; \
	fi
	@echo ""
	@echo "==> Validating OpenAPI specification..."
	@$(MAKE) lint-openapi
	@echo ""
	@echo "==> Validating JavaScript files..."
	@$(MAKE) lint-js
	@echo ""
	@echo "==> Checking Markdown file links..."
	@$(MAKE) lint-docs
	@echo ""
	@echo "==> Linting shell scripts..."
	@$(MAKE) lint-shell
	@echo ""
	@echo "==> Testing operational tooling..."
	@$(MAKE) test-tooling
	@$(MAKE) test-skill-briefs
	@echo ""
	@echo "==> Validating YAML files..."
	@$(MAKE) lint-yaml
	@echo ""
	@echo "==> Building server..."
	@$(MAKE) build
	@if [ ! -f bin/togather-server ]; then \
		echo "✗ Build failed: binary not found"; \
		exit 1; \
	fi
	@echo "✓ Build successful"
	@echo ""
	@echo "==> Checking SQLc generation is up to date..."
	@$(MAKE) --no-print-directory sqlc-check
	@echo ""
	@$(MAKE) test-ci
	@echo ""
	@echo "=========================================="
	@echo "✓ All fast CI checks passed!"
	@if [ -f .ci-start-time ]; then \
		CI_START=$$(cat .ci-start-time); \
		CI_END=$$(date +%s); \
		CI_DURATION=$$((CI_END - CI_START)); \
		CI_MINUTES=$$((CI_DURATION / 60)); \
		CI_SECONDS=$$((CI_DURATION % 60)); \
		echo "Completed at $$(date '+%H:%M:%S') (took $${CI_MINUTES}m $${CI_SECONDS}s)"; \
		rm -f .ci-start-time; \
	fi
	@echo "=========================================="

# Format all Go files
fmt:
	@echo "Formatting code..."
	@gofmt -w .
	@go mod tidy

# Clean build artifacts
clean:
	@echo "Cleaning build artifacts..."
	@rm -f server
	@rm -rf bin
	@rm -f coverage.out coverage.html
	@go clean

# Clean agent output files
agent-clean:
	@scripts/agent-cleanup.sh

# Stop running server processes
stop:
	@echo "Stopping server processes..."
	@# Kill by port first (most reliable)
	@if lsof -ti:8080 > /dev/null 2>&1; then \
		echo "Stopping process on port 8080..."; \
		lsof -ti:8080 | xargs -r kill 2>/dev/null || true; \
		sleep 1; \
	fi
	@# Force kill if still running
	@if lsof -ti:8080 > /dev/null 2>&1; then \
		echo "Force stopping process on port 8080..."; \
		lsof -ti:8080 | xargs -r kill -9 2>/dev/null || true; \
		sleep 1; \
	fi
	@# Also try killing by binary name as backup
	@-killall togather-server 2>/dev/null || true
	@echo "✓ Server stopped"

SERVE_PID_FILE := tmp/serve.pid
SERVE_LOG_FILE := tmp/serve.log

# Run the server in the background (for agents and scripts that need a live server).
# Writes PID to tmp/serve.pid and logs to tmp/serve.log.
# Use 'make serve-stop' to shut it down cleanly.
# Waits up to 10 s for the server to become ready before returning.
serve: build
	@mkdir -p tmp
	@# Stop any stale background server from a previous 'make serve'
	@if [ -f $(SERVE_PID_FILE) ]; then \
		OLD_PID=$$(cat $(SERVE_PID_FILE)); \
		if kill -0 "$$OLD_PID" 2>/dev/null; then \
			echo "Stopping stale background server (PID $$OLD_PID)..."; \
			kill "$$OLD_PID" 2>/dev/null || true; \
			sleep 1; \
			kill -9 "$$OLD_PID" 2>/dev/null || true; \
		fi; \
		rm -f $(SERVE_PID_FILE); \
	fi
	@# Also clear any process on port 8080
	@if lsof -ti:8080 > /dev/null 2>&1; then \
		echo "Found process on port 8080, stopping it..."; \
		lsof -ti:8080 | xargs -r kill 2>/dev/null || true; \
		sleep 1; \
		lsof -ti:8080 | xargs -r kill -9 2>/dev/null || true; \
		sleep 0.5; \
	fi
	@echo "Starting background server (log: $(SERVE_LOG_FILE))..."
	@nohup ./server serve > $(SERVE_LOG_FILE) 2>&1 & echo $$! > $(SERVE_PID_FILE)
	@# Wait until port 8080 is accepting connections (up to 10 s)
	@for i in $$(seq 1 20); do \
		if lsof -ti:8080 > /dev/null 2>&1; then \
			echo "✓ Server ready (PID $$(cat $(SERVE_PID_FILE))) — http://localhost:8080"; \
			exit 0; \
		fi; \
		sleep 0.5; \
	done; \
	echo "ERROR: server did not become ready within 10 s"; \
	cat $(SERVE_LOG_FILE) | tail -20; \
	exit 1

# Stop the background server started by 'make serve'.
serve-stop:
	@if [ -f $(SERVE_PID_FILE) ]; then \
		PID=$$(cat $(SERVE_PID_FILE)); \
		if kill -0 "$$PID" 2>/dev/null; then \
			echo "Stopping background server (PID $$PID)..."; \
			kill "$$PID" 2>/dev/null || true; \
			sleep 1; \
			if kill -0 "$$PID" 2>/dev/null; then \
				kill -9 "$$PID" 2>/dev/null || true; \
			fi; \
		else \
			echo "Background server (PID $$PID) is not running"; \
		fi; \
		rm -f $(SERVE_PID_FILE); \
	else \
		echo "No PID file found ($(SERVE_PID_FILE)) — nothing to stop"; \
	fi
	@echo "✓ Background server stopped"

# Build and run the server (kills existing processes first)
# Log to temp/server.log
run: build
	@echo "Checking for existing server processes..."
	@# Stop any existing server on port 8080
	@if lsof -ti:8080 > /dev/null 2>&1; then \
		echo "Found running server on port 8080, stopping it..."; \
		lsof -ti:8080 | xargs -r kill 2>/dev/null || true; \
		sleep 1; \
		if lsof -ti:8080 > /dev/null 2>&1; then \
			lsof -ti:8080 | xargs -r kill -9 2>/dev/null || true; \
			sleep 1; \
		fi; \
	fi
	@echo "Running server..."
	@./server 2>&1 | tee tmp/server.log

# Development mode with live reload (requires air - run 'make install-tools' first)
dev:
	@echo "Checking for existing server processes..."
	@# Stop any existing server on port 8080
	@if lsof -ti:8080 > /dev/null 2>&1; then \
		echo "Found running server on port 8080, stopping it..."; \
		lsof -ti:8080 | xargs -r kill 2>/dev/null || true; \
		sleep 1; \
		if lsof -ti:8080 > /dev/null 2>&1; then \
			lsof -ti:8080 | xargs -r kill -9 2>/dev/null || true; \
			sleep 1; \
		fi; \
	fi
	@# Check for air in PATH and in GOPATH/bin
	@export PATH="$$PATH:$$(go env GOPATH)/bin"; \
	if which air > /dev/null 2>&1; then \
		echo "Running with air (live reload)..."; \
		air; \
	else \
		echo "air not found, running without live reload..."; \
		echo "Install air with: make install-tools"; \
		go run ./cmd/server; \
	fi

# Restart server (stop + run)
restart: stop
	@sleep 1
	@$(MAKE) run

# Quick restart using deployment script (faster than full rebuild)
# Restarts the active slot without rebuilding or redeploying
restart-quick:
	@echo "Restarting local server (quick mode)..."
	@./deploy/scripts/restart.sh local

# Restart staging server (requires SSH access)
restart-staging:
	@echo "Restarting staging server..."
	@if [ -f .deploy.conf.staging ]; then \
		SSH_HOST=$$(grep '^SSH_HOST=' .deploy.conf.staging | cut -d= -f2); \
		SSH_USER=$$(grep '^SSH_USER=' .deploy.conf.staging | cut -d= -f2); \
		./deploy/scripts/restart.sh staging --remote $$SSH_USER@$$SSH_HOST; \
	else \
		echo "Error: .deploy.conf.staging not found"; \
		exit 1; \
	fi

# Restart production server (requires SSH access)
restart-production:
	@echo "Restarting production server..."
	@if [ -f .deploy.conf.production ]; then \
		SSH_HOST=$$(grep '^SSH_HOST=' .deploy.conf.production | cut -d= -f2); \
		SSH_USER=$$(grep '^SSH_USER=' .deploy.conf.production | cut -d= -f2); \
		./deploy/scripts/restart.sh production --remote $$SSH_USER@$$SSH_HOST; \
	else \
		echo "Error: .deploy.conf.production not found"; \
		exit 1; \
	fi

# Restart specific slot (blue or green)
# Usage: make restart-slot SLOT=blue ENV=staging
restart-slot:
	@if [ -z "$(SLOT)" ]; then echo "Error: SLOT not specified (use SLOT=blue or SLOT=green)"; exit 1; fi
	@if [ -z "$(ENV)" ]; then echo "Error: ENV not specified (use ENV=local|staging|production)"; exit 1; fi
	@echo "Restarting $(ENV) server (slot: $(SLOT))..."
	@if [ "$(ENV)" = "local" ]; then \
		./deploy/scripts/restart.sh $(ENV) --slot $(SLOT); \
	else \
		if [ -f .deploy.conf.$(ENV) ]; then \
			SSH_HOST=$$(grep '^SSH_HOST=' .deploy.conf.$(ENV) | cut -d= -f2); \
			SSH_USER=$$(grep '^SSH_USER=' .deploy.conf.$(ENV) | cut -d= -f2); \
			./deploy/scripts/restart.sh $(ENV) --slot $(SLOT) --remote $$SSH_USER@$$SSH_HOST; \
		else \
			echo "Error: .deploy.conf.$(ENV) not found"; \
			exit 1; \
		fi \
	fi

# Install development tools
install-tools: install-golangci-lint
	@echo "Installing development tools..."
	@echo ""
	@echo "==> Installing Go tools..."
	@echo "Installing air (live reload)..."
	@go install github.com/air-verse/air@latest
	@echo "Installing sqlc..."
	@go install github.com/sqlc-dev/sqlc/cmd/sqlc@latest
	@echo "Installing River CLI..."
	@go install github.com/riverqueue/river/cmd/river@latest
	@echo "Installing govulncheck..."
	@go install golang.org/x/vuln/cmd/govulncheck@latest
	@echo "Installing vacuum (OpenAPI linter)..."
	@go install github.com/daveshanley/vacuum@latest
	@echo "Installing esbuild (JavaScript bundler/linter)..."
	@go install github.com/evanw/esbuild/cmd/esbuild@latest
	@echo ""
	@echo "==> Installing golang-migrate (pre-built binary with database drivers)..."
	@if [ "$$(uname -m)" = "x86_64" ]; then \
		ARCH="amd64"; \
	elif [ "$$(uname -m)" = "aarch64" ] || [ "$$(uname -m)" = "arm64" ]; then \
		ARCH="arm64"; \
	else \
		echo "❌ Unsupported architecture: $$(uname -m)"; \
		exit 1; \
	fi; \
	MIGRATE_VERSION="v4.18.1"; \
	MIGRATE_URL="https://github.com/golang-migrate/migrate/releases/download/$$MIGRATE_VERSION/migrate.linux-$$ARCH.tar.gz"; \
	echo "Downloading golang-migrate $$MIGRATE_VERSION for linux-$$ARCH..."; \
	curl -L "$$MIGRATE_URL" 2>/dev/null | tar xzv -C /tmp migrate; \
	chmod +x /tmp/migrate; \
	mv /tmp/migrate $(HOME)/go/bin/migrate; \
	echo "✓ golang-migrate installed to $(HOME)/go/bin/migrate"
	@echo ""
	@echo "==> Verifying installations..."
	@$(HOME)/go/bin/migrate -version || echo "⚠️  migrate verification failed"
	@$(HOME)/go/bin/river version || echo "⚠️  river verification failed"
	@$(HOME)/go/bin/govulncheck -version || echo "⚠️  govulncheck verification failed"
	@echo ""
	@echo "✓ Go tools installed successfully!"
	@echo ""
	@echo "Make sure $(HOME)/go/bin is in your PATH:"
	@echo "  export PATH=\$$PATH:\$$(go env GOPATH)/bin"
	@echo ""
	@echo "Note: To enable SHACL validation, run 'make install-pyshacl'"

# Install pyshacl for SHACL validation
install-pyshacl:
	@echo "Installing pyshacl for SHACL validation..."
	@if command -v pyshacl > /dev/null 2>&1; then \
		echo "pyshacl is already installed:"; \
		pyshacl --version; \
	elif command -v uv > /dev/null 2>&1; then \
		echo "Using uv to install pyshacl..."; \
		uv tool install pyshacl; \
		echo ""; \
		echo "✓ pyshacl installed successfully!"; \
		echo "Note: Make sure ~/.local/bin is in your PATH"; \
	elif command -v uvx > /dev/null 2>&1; then \
		echo "Testing pyshacl with uvx (no installation needed)..."; \
		uvx pyshacl --version; \
		echo ""; \
		echo "✓ pyshacl works with uvx!"; \
		echo "Note: uvx will automatically run pyshacl when needed (no installation required)"; \
	elif command -v pipx > /dev/null 2>&1; then \
		echo "Using pipx to install pyshacl..."; \
		pipx install pyshacl; \
		echo "pyshacl installed successfully via pipx!"; \
	elif command -v pip3 > /dev/null 2>&1; then \
		echo "Attempting to install with pip3 --user..."; \
		pip3 install --user pyshacl || pip3 install --user --break-system-packages pyshacl; \
		echo "pyshacl installed successfully!"; \
		echo "Note: You may need to add ~/.local/bin to your PATH"; \
	else \
		echo "ERROR: No Python package manager found. Please install one of:"; \
		echo "  - uv (recommended): curl -LsSf https://astral.sh/uv/install.sh | sh"; \
		echo "  - pipx: sudo apt install pipx"; \
		echo "  - pip3: sudo apt install python3-pip"; \
		exit 1; \
	fi

# Run contract tests (requires pyshacl)
test-contracts:
	@echo "Running contract tests..."
	@if ! command -v pyshacl > /dev/null 2>&1; then \
		echo "WARNING: pyshacl not found. SHACL validation will be skipped."; \
		echo "Install with: make install-pyshacl"; \
		echo ""; \
	fi
	@$(RUN) go test -v ./tests/contracts/...

# Validate SHACL shapes against sample data
validate-shapes:
	@echo "Validating SHACL shapes..."
	@if ! command -v pyshacl > /dev/null 2>&1; then \
		echo "ERROR: pyshacl not found. Install with: make install-pyshacl"; \
		exit 1; \
	fi
	@echo "Running SHACL validation test..."
	@$(RUN) go test -v ./tests/contracts/... -run SHACL

# SQLc generate
.PHONY: sqlc-generate
sqlc-generate:
	@echo "Generating SQLc code..."
	@if command -v sqlc > /dev/null 2>&1; then \
		sqlc generate; \
	elif [ -f $(HOME)/go/bin/sqlc ]; then \
		$(HOME)/go/bin/sqlc generate; \
	elif [ -f $(GOPATH)/bin/sqlc ]; then \
		$(GOPATH)/bin/sqlc generate; \
	else \
		echo "sqlc not found. Install with 'make install-tools'"; \
		exit 1; \
	fi
	@echo "SQLc code generation complete!"

# Alias for sqlc-generate
.PHONY: sqlc
sqlc: sqlc-generate

# Verify committed SQLc output matches the .sql queries.
# Generation is required here: comparing git status without regenerating only
# detects uncommitted local edits, not stale committed output.
.PHONY: sqlc-check
sqlc-check:
	@$(MAKE) --no-print-directory sqlc-generate
	@if [ -n "$$(git status --porcelain -- 'internal/storage/postgres/*.sql.go' internal/storage/postgres/querier.go internal/storage/postgres/models.go)" ]; then \
		echo "✗ Generated SQLc code differs from committed version"; \
		echo "Run 'make sqlc-generate' and commit changes"; \
		git diff -- 'internal/storage/postgres/*.sql.go' internal/storage/postgres/querier.go internal/storage/postgres/models.go; \
		exit 1; \
	else \
		echo "✓ SQLc code is up to date"; \
	fi

# Database migrations
.PHONY: migrate-up
migrate-up:
	@echo "Running migrations..."
	@if [ -f ./migrate ]; then \
		DATABASE_URL=$${DATABASE_URL:?DATABASE_URL is required} ./migrate -path $(MIGRATIONS_DIR) -database "$$DATABASE_URL" up; \
	elif command -v migrate > /dev/null 2>&1; then \
		DATABASE_URL=$${DATABASE_URL:?DATABASE_URL is required} migrate -path $(MIGRATIONS_DIR) -database "$$DATABASE_URL" up; \
	elif [ -f $(HOME)/go/bin/migrate ]; then \
		DATABASE_URL=$${DATABASE_URL:?DATABASE_URL is required} $(HOME)/go/bin/migrate -path $(MIGRATIONS_DIR) -database "$$DATABASE_URL" up; \
	elif [ -f $(GOPATH)/bin/migrate ]; then \
		DATABASE_URL=$${DATABASE_URL:?DATABASE_URL is required} $(GOPATH)/bin/migrate -path $(MIGRATIONS_DIR) -database "$$DATABASE_URL" up; \
	else \
		echo "migrate not found. Install with 'make install-tools' or use bundled ./migrate"; \
		exit 1; \
	fi

.PHONY: migrate-down
migrate-down:
	@echo "Rolling back last migration..."
	@if [ -f ./migrate ]; then \
		DATABASE_URL=$${DATABASE_URL:?DATABASE_URL is required} ./migrate -path $(MIGRATIONS_DIR) -database "$$DATABASE_URL" down 1; \
	elif command -v migrate > /dev/null 2>&1; then \
		DATABASE_URL=$${DATABASE_URL:?DATABASE_URL is required} migrate -path $(MIGRATIONS_DIR) -database "$$DATABASE_URL" down 1; \
	elif [ -f $(HOME)/go/bin/migrate ]; then \
		DATABASE_URL=$${DATABASE_URL:?DATABASE_URL is required} $(HOME)/go/bin/migrate -path $(MIGRATIONS_DIR) -database "$$DATABASE_URL" down 1; \
	elif [ -f $(GOPATH)/bin/migrate ]; then \
		DATABASE_URL=$${DATABASE_URL:?DATABASE_URL is required} $(GOPATH)/bin/migrate -path $(MIGRATIONS_DIR) -database "$$DATABASE_URL" down 1; \
	else \
		echo "migrate not found. Install with 'make install-tools' or use bundled ./migrate"; \
		exit 1; \
	fi

# Run River job queue migrations
.PHONY: migrate-river
migrate-river:
	@echo "Running River job queue migrations..."
	@if [ -f ./river ]; then \
		./river migrate-up --database-url "$${DATABASE_URL:?DATABASE_URL is required}"; \
	elif command -v river > /dev/null 2>&1; then \
		river migrate-up --database-url "$${DATABASE_URL:?DATABASE_URL is required}"; \
	elif [ -f $(HOME)/go/bin/river ]; then \
		$(HOME)/go/bin/river migrate-up --database-url "$${DATABASE_URL:?DATABASE_URL is required}"; \
	elif [ -f $(GOPATH)/bin/river ]; then \
		$(GOPATH)/bin/river migrate-up --database-url "$${DATABASE_URL:?DATABASE_URL is required}"; \
	else \
		echo "river CLI not found. Install with 'make install-tools' or use bundled ./river"; \
		exit 1; \
	fi
	@echo "✓ River migrations complete"

# =============================================================================
# Docker Development Targets
# =============================================================================

# Start both database and server in Docker
.PHONY: docker-up
docker-up:
	@echo "Starting Docker containers (database + server)..."
	@if [ ! -f .env ]; then \
		echo ""; \
		echo "⚠️  No .env file found in project root"; \
		echo ""; \
		echo "Run 'server setup --docker' first to generate .env"; \
		echo "Or create .env manually based on .env.example"; \
		echo ""; \
		exit 1; \
	fi
	@cd $(DOCKER_COMPOSE_DIR) && docker compose --env-file ../../.env up -d
	@echo ""
	@echo "✓ Containers started!"
	@echo ""
	@echo "Server:   http://localhost:8080"
	@echo "Database: localhost:5433"
	@echo ""
	@echo "View logs:    make docker-logs"
	@echo "Stop:         make docker-down"
	@echo "Rebuild:      make docker-rebuild"

# Start only database in Docker (for running server natively)
.PHONY: docker-db
docker-db:
	@echo "Starting PostgreSQL database in Docker..."
	@if [ ! -f .env ]; then \
		echo ""; \
		echo "⚠️  No .env file found in project root"; \
		echo ""; \
		echo "Run 'server setup --docker' first to generate .env"; \
		echo "Or create .env manually based on .env.example"; \
		echo ""; \
		exit 1; \
	fi
	@cd $(DOCKER_COMPOSE_DIR) && docker compose --env-file ../../.env up -d togather-db
	@echo ""
	@echo "✓ Database started on localhost:5433"
	@echo ""
	@echo "Stop: make docker-down"

# Stop all Docker containers
.PHONY: docker-down
docker-down:
	@echo "Stopping Docker containers..."
	@cd $(DOCKER_COMPOSE_DIR) && docker compose --env-file ../../.env down
	@echo "✓ Containers stopped"

# View Docker container logs
.PHONY: docker-logs
docker-logs:
	@echo "Viewing Docker logs (Ctrl+C to exit)..."
	@cd $(DOCKER_COMPOSE_DIR) && docker compose --env-file ../../.env logs -f

# Rebuild and restart containers
.PHONY: docker-rebuild
docker-rebuild:
	@echo "Rebuilding and restarting containers..."
	@cd $(DOCKER_COMPOSE_DIR) && docker compose --env-file ../../.env up -d --build
	@echo ""
	@echo "✓ Containers rebuilt and restarted!"
	@echo ""
	@echo "Server:   http://localhost:8080"
	@echo "Database: localhost:5433"

# Stop containers and remove volumes (clean slate)
.PHONY: docker-clean
docker-clean:
	@echo "⚠️  This will remove all containers AND volumes (database data will be lost)"
	@read -p "Are you sure? [y/N] " -n 1 -r; \
	echo; \
	if [[ $$REPLY =~ ^[Yy]$$ ]]; then \
		echo "Stopping containers and removing volumes..."; \
		cd $(DOCKER_COMPOSE_DIR) && docker compose --env-file ../../.env down -v; \
		docker image prune -f; \
		echo "✓ Containers, volumes, and dangling images removed"; \
	else \
		echo "Cancelled"; \
	fi

# Remove reusable test containers created by testcontainers (WithReuseByName + Ryuk disabled).
# These are intentionally kept alive between runs for speed, but can accumulate disk space.
# Safe to run at any time — tests will recreate containers on the next run.
.PHONY: test-clean
test-clean:
	@echo "Removing reusable test containers..."
	@docker rm -f \
		togather-integration-db \
		togather-integration-batch-db \
		togather-contracts-db \
		togather-handlers-health-db \
		togather-storage-db \
		togather-users-db \
		2>/dev/null || true
	@docker image prune -f
	@echo "✓ Test containers and dangling images removed"

# =============================================================================
# Local PostgreSQL Setup Targets
# =============================================================================

# Check if local PostgreSQL has required extensions
.PHONY: db-check
db-check:
	@echo "Checking local PostgreSQL extensions..."
	@echo ""
	@echo "Available extensions:"
	@psql -d postgres -c "SELECT name, default_version, installed_version, comment FROM pg_available_extensions WHERE name IN ('postgis', 'vector', 'pg_trgm', 'pg_stat_statements') ORDER BY name;" 2>/dev/null || \
		(echo "❌ Could not connect to local PostgreSQL"; \
		echo ""; \
		echo "Make sure PostgreSQL is running:"; \
		echo "  sudo systemctl status postgresql"; \
		echo ""; \
		echo "Or use Docker PostgreSQL:"; \
		echo "  make docker-db"; \
		exit 1)
	@echo ""
	@echo "Checking required extensions..."
	@MISSING=""; \
	for ext in postgis vector pg_trgm; do \
		if ! psql -d postgres -tAc "SELECT 1 FROM pg_available_extensions WHERE name='$$ext'" 2>/dev/null | grep -q 1; then \
			MISSING="$$MISSING $$ext"; \
		fi; \
	done; \
	if [ -n "$$MISSING" ]; then \
		echo "❌ Missing required extensions:$$MISSING"; \
		echo ""; \
		echo "Install them:"; \
		echo "  sudo apt install postgresql-16-postgis-3 postgresql-16-pgvector"; \
		echo ""; \
		echo "Note: Package is 'postgresql-16-pgvector' but extension name is 'vector'"; \
		exit 1; \
	else \
		echo "✓ All required extensions available (postgis, vector, pg_trgm)"; \
	fi

# Create local database with required extensions
.PHONY: db-setup
db-setup:
	@echo "Setting up local PostgreSQL database..."
	@echo ""
	@if psql -lqt 2>/dev/null | cut -d \| -f 1 | grep -qw $(DB_NAME); then \
		echo "⚠️  Database '$(DB_NAME)' already exists"; \
		if [ -t 0 ]; then \
			printf "Drop and recreate? [y/N] "; \
			read REPLY; \
			case "$$REPLY" in \
				[Yy]*) \
					echo "Dropping database..."; \
					dropdb $(DB_NAME) 2>/dev/null || true; \
					echo "Creating database..."; \
					createdb $(DB_NAME); \
					;; \
				*) \
					echo "Using existing database"; \
					;; \
			esac; \
		else \
			echo "Using existing database (non-interactive mode)"; \
		fi; \
	else \
		echo "Creating database '$(DB_NAME)'..."; \
		createdb $(DB_NAME); \
	fi
	@echo ""
	@echo "Installing extensions..."
	@psql -d $(DB_NAME) -c "CREATE EXTENSION IF NOT EXISTS postgis;" || echo "⚠️  Could not install postgis"
	@psql -d $(DB_NAME) -c "CREATE EXTENSION IF NOT EXISTS vector;" || echo "⚠️  Could not install vector (pgvector package)"
	@psql -d $(DB_NAME) -c "CREATE EXTENSION IF NOT EXISTS pg_trgm;" || true
	@psql -d $(DB_NAME) -c "CREATE EXTENSION IF NOT EXISTS pg_stat_statements;" || true
	@echo ""
	@echo "✓ Database setup complete!"
	@echo ""
	@echo "Database: $(DB_NAME)"
	@echo "User:     $(DB_USER)"
	@echo "Port:     $(DB_PORT)"
	@echo ""
	@echo "Next steps:"
	@echo "  1. Create .env file:    make db-init"
	@echo "  2. Run migrations:      make migrate-up"
	@echo "  3. Run River migrations: make migrate-river"
	@echo "  4. Start server:        make run"

# Initialize .env file for local PostgreSQL
.PHONY: db-init
db-init:
	@echo "Creating .env for local PostgreSQL development..."
	@if [ -f .env ]; then \
		echo "⚠️  .env file already exists"; \
		read -p "Overwrite? [y/N] " -n 1 -r; \
		echo; \
		if [[ ! $$REPLY =~ ^[Yy]$$ ]]; then \
			echo "Cancelled"; \
			exit 0; \
		fi; \
	fi
	@JWT_SECRET=$$(openssl rand -base64 32 2>/dev/null || echo "dev_jwt_secret_change_me"); \
	echo "# Development Environment Configuration" > .env; \
	echo "# Generated by: make db-init" >> .env; \
	echo "" >> .env; \
	echo "# Database (local PostgreSQL)" >> .env; \
	echo "DATABASE_URL=postgresql://$(DB_USER)@localhost:$(DB_PORT)/$(DB_NAME)?sslmode=disable" >> .env; \
	echo "" >> .env; \
	echo "# Server" >> .env; \
	echo "SERVER_HOST=0.0.0.0" >> .env; \
	echo "SERVER_PORT=8080" >> .env; \
	echo "ENVIRONMENT=development" >> .env; \
	echo "LOG_LEVEL=debug" >> .env; \
	echo "" >> .env; \
	echo "# Security (auto-generated)" >> .env; \
	echo "JWT_SECRET=$$JWT_SECRET" >> .env; \
	echo "ADMIN_PASSWORD=admin123" >> .env; \
	echo "ADMIN_USERNAME=admin" >> .env; \
	echo "ADMIN_EMAIL=admin@togather.local" >> .env; \
	echo "" >> .env
	@echo "✓ Created .env file"
	@echo ""
	@echo "Database URL: postgresql://$(DB_USER)@localhost:$(DB_PORT)/$(DB_NAME)"
	@echo ""
	@echo "Next steps:"
	@echo "  1. Run migrations: make migrate-up"
	@echo "  2. Start server:   make run"

# Interactive Setup
# =================

setup:
	@echo "🚀 Starting interactive setup..."
	@echo ""
	@go build -o server ./cmd/server
	@./server setup
	@echo ""
	@echo "Setup complete! Server binary available at: ./server"

setup-docker:
	@echo "🚀 Starting Docker setup (non-interactive)..."
	@go build -o server ./cmd/server
	@./server setup --docker --non-interactive
	@echo ""
	@echo "Setup complete!"

setup-help:
	@go build -o server ./cmd/server
	@./server setup --help

# =================
# Deployment Package
# =================

deploy-package:
	@echo "Building deployment package..."
	@./deploy/scripts/build-deploy-package.sh

# =============================================================================
# Release Targets
# =============================================================================

# Validate readiness for a release without actually releasing.
# Usage: make release-check VERSION=0.1.0
release-check:
	@if [ -z "$(VERSION)" ]; then \
		echo "ERROR: VERSION is required"; \
		echo "Usage: make release-check VERSION=0.1.0"; \
		exit 1; \
	fi
	@VERSION="$(VERSION)"; \
	TAG="v$${VERSION#v}"; \
	VERSION_CLEAN="$${VERSION#v}"; \
	echo ""; \
	echo "Release readiness check for $${TAG}"; \
	echo "========================================"; \
	echo ""; \
	PASS=true; \
	echo "--> Checking branch..."; \
	BRANCH=$$(git branch --show-current); \
	if [ "$$BRANCH" != "main" ]; then \
		echo "  ✗ Must be on 'main' branch (currently: $$BRANCH)"; \
		PASS=false; \
	else \
		echo "  ✓ On main branch"; \
	fi; \
	echo "--> Checking working tree..."; \
	DIRTY=$$(git status --porcelain | grep -v "^.. CHANGELOG.md$$" || true); \
	if [ -n "$$DIRTY" ]; then \
		echo "  ✗ Working tree has uncommitted changes"; \
		echo "$$DIRTY" | sed 's/^/    /'; \
		PASS=false; \
	else \
		echo "  ✓ Working tree clean"; \
	fi; \
	echo "--> Checking sync with origin/main..."; \
	git fetch origin main --quiet 2>/dev/null || true; \
	LOCAL=$$(git rev-parse HEAD); \
	REMOTE=$$(git rev-parse origin/main); \
	if [ "$$LOCAL" != "$$REMOTE" ]; then \
		echo "  ✗ Not in sync with origin/main"; \
		echo "    Local:  $$(echo $$LOCAL | cut -c1-7)"; \
		echo "    Remote: $$(echo $$REMOTE | cut -c1-7)"; \
		PASS=false; \
	else \
		echo "  ✓ In sync with origin/main ($$(echo $$LOCAL | cut -c1-7))"; \
	fi; \
	echo "--> Checking tag availability..."; \
	if git tag -l | grep -q "^$$TAG$$"; then \
		echo "  ✗ Tag '$$TAG' already exists"; \
		PASS=false; \
	else \
		echo "  ✓ Tag '$$TAG' is available"; \
	fi; \
	echo "--> Checking CHANGELOG.md..."; \
	if grep -q "^## \[Unreleased\]" CHANGELOG.md; then \
		UNRELEASED_LINES=$$(awk '/^## \[Unreleased\]/{found=1; next} /^## \[/{if(found) exit} found && /^[^[:space:]]/{count++} END{print count+0}' CHANGELOG.md); \
		echo "  ✓ [Unreleased] section found ($${UNRELEASED_LINES} non-empty lines)"; \
	else \
		echo "  ⚠  No [Unreleased] section in CHANGELOG.md"; \
	fi; \
	echo "--> Checking GitHub Actions status..."; \
	if command -v gh > /dev/null 2>&1; then \
		CURRENT_SHA=$$(git rev-parse HEAD); \
		RUN_INFO=$$(gh run list --branch main --limit 5 --json status,conclusion,headSha,name 2>/dev/null || echo "[]"); \
		RESULT=$$(echo "$$RUN_INFO" | jq -r --arg sha "$$CURRENT_SHA" '.[] | select(.headSha == $$sha) | select(.status == "completed") | .conclusion' 2>/dev/null | head -1 || echo "unknown"); \
		if [ "$$RESULT" = "success" ]; then \
			echo "  ✓ GitHub Actions passed for HEAD"; \
		elif [ "$$RESULT" = "failure" ]; then \
			echo "  ✗ GitHub Actions FAILED for HEAD"; \
			PASS=false; \
		else \
			echo "  ⚠  No completed GitHub Actions run found for HEAD ($$(echo $$CURRENT_SHA | cut -c1-7))"; \
		fi; \
	else \
		echo "  ⚠  gh CLI not found — skipping GitHub Actions check"; \
	fi; \
	echo ""; \
	if [ "$$PASS" = "true" ]; then \
		echo "✓ All checks passed. Ready to release $${TAG}"; \
		echo "  Run: make release VERSION=$$VERSION_CLEAN"; \
	else \
		echo "✗ Some checks failed. Fix the issues above before releasing."; \
		exit 1; \
	fi

# Full release: validate, update changelog, tag, push.
# Triggers the GitHub Actions release workflow.
# Usage: make release VERSION=0.1.0
release:
	@if [ -z "$(VERSION)" ]; then \
		echo "ERROR: VERSION is required"; \
		echo "Usage: make release VERSION=0.1.0"; \
		echo ""; \
		echo "Tip: Use /release command in OpenCode for agent-assisted changelog generation."; \
		exit 1; \
	fi
	@VERSION_CLEAN="$(VERSION)"; \
	VERSION_CLEAN="$${VERSION_CLEAN#v}"; \
	echo ""; \
	echo "Starting release v$${VERSION_CLEAN}..."; \
	echo "(For agent-assisted changelog generation, use /release in OpenCode instead)"; \
	echo ""; \
	scripts/release.sh "$$VERSION_CLEAN"

# Dry-run release: validate preconditions and preview CHANGELOG.md diff,
# but make no permanent changes (no commit, no tag, no push).
# Usage: make release-dry-run VERSION=0.1.0
release-dry-run:
	@if [ -z "$(VERSION)" ]; then \
		echo "ERROR: VERSION is required"; \
		echo "Usage: make release-dry-run VERSION=0.1.0"; \
		exit 1; \
	fi
	@VERSION_CLEAN="$(VERSION)"; \
	VERSION_CLEAN="$${VERSION_CLEAN#v}"; \
	scripts/release.sh --dry-run "$$VERSION_CLEAN"

# Deploy a specific tagged version to staging.
# Usage: make deploy-staging VERSION=v0.1.0
deploy-staging:
	@if [ -z "$(VERSION)" ]; then \
		echo "ERROR: VERSION is required"; \
		echo "Usage: make deploy-staging VERSION=v0.1.0"; \
		exit 1; \
	fi
	@if [ ! -f .deploy.conf.staging ]; then \
		echo "ERROR: .deploy.conf.staging not found"; \
		exit 1; \
	fi
	@SSH_HOST=$$(grep '^SSH_HOST=' .deploy.conf.staging | cut -d= -f2); \
	SSH_USER=$$(grep '^SSH_USER=' .deploy.conf.staging | cut -d= -f2); \
	echo "Deploying $(VERSION) to staging ($${SSH_USER}@$${SSH_HOST})..."; \
	scripts/agent-run.sh ./deploy/scripts/deploy.sh staging \
		--remote "$${SSH_USER}@$${SSH_HOST}" \
		--version "$(VERSION)"

# Deploy a specific tagged version to production.
# Usage: make deploy-production VERSION=v0.1.0
deploy-production:
	@if [ -z "$(VERSION)" ]; then \
		echo "ERROR: VERSION is required"; \
		echo "Usage: make deploy-production VERSION=v0.1.0"; \
		exit 1; \
	fi
	@if [ ! -f .deploy.conf.production ]; then \
		echo "ERROR: .deploy.conf.production not found"; \
		echo "Copy .deploy.conf.example to .deploy.conf.production and fill in values."; \
		exit 1; \
	fi
	@SSH_HOST=$$(grep '^SSH_HOST=' .deploy.conf.production | cut -d= -f2); \
	SSH_USER=$$(grep '^SSH_USER=' .deploy.conf.production | cut -d= -f2); \
	NODE_DOMAIN=$$(grep '^NODE_DOMAIN=' .deploy.conf.production | cut -d= -f2); \
	echo ""; \
	echo "⚠️  Production deployment: $(VERSION) → $${NODE_DOMAIN}"; \
	echo ""; \
	read -p "Deploy $(VERSION) to PRODUCTION? [y/N] " -n 1 -r REPLY; echo ""; \
	if [ ! "$$REPLY" = "y" ] && [ ! "$$REPLY" = "Y" ]; then \
		echo "Aborted."; \
		exit 0; \
	fi; \
	echo "Deploying $(VERSION) to production ($${SSH_USER}@$${SSH_HOST})..."; \
	scripts/agent-run.sh ./deploy/scripts/deploy.sh production \
		--remote "$${SSH_USER}@$${SSH_HOST}" \
		--version "$(VERSION)"

# Rollback staging to the previous deployment.
rollback-staging:
	@if [ ! -f .deploy.conf.staging ]; then \
		echo "ERROR: .deploy.conf.staging not found"; \
		exit 1; \
	fi
	@SSH_HOST=$$(grep '^SSH_HOST=' .deploy.conf.staging | cut -d= -f2); \
	SSH_USER=$$(grep '^SSH_USER=' .deploy.conf.staging | cut -d= -f2); \
	echo "Rolling back staging ($${SSH_USER}@$${SSH_HOST})..."; \
	ssh "$${SSH_USER}@$${SSH_HOST}" "cd /opt/togather/src && ./deploy/scripts/deploy.sh rollback staging$(if $(EXTRA_ARGS), $(EXTRA_ARGS))"

# Rollback production to the previous deployment.
rollback-production:
	@if [ ! -f .deploy.conf.production ]; then \
		echo "ERROR: .deploy.conf.production not found"; \
		exit 1; \
	fi
	@SSH_HOST=$$(grep '^SSH_HOST=' .deploy.conf.production | cut -d= -f2); \
	SSH_USER=$$(grep '^SSH_USER=' .deploy.conf.production | cut -d= -f2); \
	NODE_DOMAIN=$$(grep '^NODE_DOMAIN=' .deploy.conf.production | cut -d= -f2); \
	echo ""; \
	echo "⚠️  Production rollback on $${NODE_DOMAIN}"; \
	echo ""; \
	printf '%s' 'Rollback PRODUCTION? [y/N] '; \
	IFS= read -r REPLY || REPLY=; \
	printf '\n'; \
	if [ "$$REPLY" != "y" ] && [ "$$REPLY" != "Y" ]; then \
		echo "Aborted."; \
		exit 0; \
	fi; \
	echo "Rolling back production ($${SSH_USER}@$${SSH_HOST})..."; \
	ssh "$${SSH_USER}@$${SSH_HOST}" "cd /opt/togather/src && ./deploy/scripts/deploy.sh rollback production$(if $(EXTRA_ARGS), $(EXTRA_ARGS))"

# Scrape all enabled sources to staging.
# Sources .deploy.conf.staging for NODE_DOMAIN and PERF_AGENT_API_KEY.
scrape-staging: ## Scrape all enabled sources to staging
	@if [ ! -f .deploy.conf.staging ]; then \
		echo "ERROR: .deploy.conf.staging not found"; \
		exit 1; \
	fi
	@NODE_DOMAIN=$$(grep '^NODE_DOMAIN=' .deploy.conf.staging | cut -d= -f2); \
	PERF_AGENT_API_KEY=$$(grep '^PERF_AGENT_API_KEY=' .deploy.conf.staging | cut -d= -f2); \
	echo "Scraping all sources to https://$$NODE_DOMAIN ..."; \
	scripts/agent-run.sh go run ./cmd/server \
		scrape all \
		--server "https://$$NODE_DOMAIN" \
		--key "$$PERF_AGENT_API_KEY"

# Scrape only T0 (JSON-LD) sources to staging.
# Sources .deploy.conf.staging for NODE_DOMAIN and PERF_AGENT_API_KEY.
scrape-staging-t0: ## Scrape only T0 sources to staging
	@if [ ! -f .deploy.conf.staging ]; then \
		echo "ERROR: .deploy.conf.staging not found"; \
		exit 1; \
	fi
	@NODE_DOMAIN=$$(grep '^NODE_DOMAIN=' .deploy.conf.staging | cut -d= -f2); \
	PERF_AGENT_API_KEY=$$(grep '^PERF_AGENT_API_KEY=' .deploy.conf.staging | cut -d= -f2); \
	echo "Scraping T0 sources to https://$$NODE_DOMAIN ..."; \
	scripts/agent-run.sh go run ./cmd/server \
		scrape all \
		--tier 0 \
		--server "https://$$NODE_DOMAIN" \
		--key "$$PERF_AGENT_API_KEY"

# Reset staging DB (preserves users/keys/sources), sync YAML configs to DB, then scrape T0 sources.
# Sources .deploy.conf.staging for NODE_DOMAIN and PERF_AGENT_API_KEY.
staging-reset-scrape: ## Reset staging DB, sync configs, and scrape T0 sources
	@if [ ! -f .deploy.conf.staging ]; then \
		echo "ERROR: .deploy.conf.staging not found"; \
		exit 1; \
	fi
	@echo "Resetting staging database..."; \
	scripts/staging-reset.sh --yes
	@echo "Syncing source configs to staging..."; \
	scripts/agent-run.sh go run ./cmd/server scrape sync
	@NODE_DOMAIN=$$(grep '^NODE_DOMAIN=' .deploy.conf.staging | cut -d= -f2); \
	PERF_AGENT_API_KEY=$$(grep '^PERF_AGENT_API_KEY=' .deploy.conf.staging | cut -d= -f2); \
	echo "Scraping T0 sources to https://$$NODE_DOMAIN ..."; \
	scripts/agent-run.sh go run ./cmd/server \
		scrape all \
		--tier 0 \
		--server "https://$$NODE_DOMAIN" \
		--key "$$PERF_AGENT_API_KEY"

# Remote server command execution via SSH + docker exec.
# Usage: make remote-staging CMD="admin-token --duration 8h"
remote-staging: ## Run a server command on staging
	@if [ -z "$(CMD)" ]; then echo "Error: CMD is required. Example: make remote-staging CMD=\"admin-token --duration 8h\""; exit 1; fi
	scripts/remote.sh staging $(CMD)

remote-production: ## Run a server command on production
	@if [ -z "$(CMD)" ]; then echo "Error: CMD is required. Example: make remote-production CMD=\"events\""; exit 1; fi
	scripts/remote.sh production $(CMD)
