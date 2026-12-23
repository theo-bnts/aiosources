GO ?= go
NPM ?= npm
VERSION ?= dev
STATICCHECK_VERSION := 2026.2.2
DEADCODE_VERSION := v0.54.0
GOVULNCHECK_VERSION := v1.11.0
GITLEAKS_VERSION := v8.30.1
TRIVY_IMAGE := aquasec/trivy:0.77.0@sha256:6c905f47039ccead7e05e9c452b9a880e02d5a410d7eb6b70fa71fd9f7f54a36

.PHONY: build web generate dev check go-format-check lint go-lint e2e security vulncheck compose-check image-check image-security release-check performance-check performance-if-configured

web:
	$(NPM) --prefix web ci --no-audit --no-fund
	$(NPM) --prefix web run build

build: web
	$(GO) build -tags production -trimpath -ldflags "-X main.version=$(VERSION)" -o bin/aiosources ./cmd/aiosources
ifeq ($(GITHUB_ACTIONS),true)
	$(GO) run ./cmd/gennotices -check
endif

# Notices need the production dependency manifest from the web build.
generate:
	$(GO) generate ./cmd/gencontracts
	$(MAKE) build
	$(GO) run ./cmd/gennotices

dev: web
	$(GO) run ./cmd/aiosources serve

check: web go-format-check
	$(NPM) --prefix web run format:check
	$(NPM) --prefix web run typecheck
	$(NPM) --prefix web test
	$(GO) test -race -timeout 20m ./...
	$(GO) vet ./...
	$(MAKE) lint
	$(MAKE) performance-if-configured

go-format-check:
	@unformatted=$$(gofmt -l cmd internal tools web/*.go); \
	if [ -n "$$unformatted" ]; then \
		printf 'Run gofmt on these files\n%s\n' "$$unformatted"; \
		exit 1; \
	fi

# Correctness and dead code only: gofmt and Prettier own the style.
lint: go-lint
	$(NPM) --prefix web run lint

go-lint:
	$(GO) run honnef.co/go/tools/cmd/staticcheck@$(STATICCHECK_VERSION) -checks 'SA*,U1000' ./...
	@unreachable=$$($(GO) run golang.org/x/tools/cmd/deadcode@$(DEADCODE_VERSION) ./cmd/...) || exit 1; \
	if [ -n "$$unreachable" ]; then \
		printf 'No command reaches these functions\n%s\n' "$$unreachable"; \
		exit 1; \
	fi

# Private data and reports stay local. A configured baseline makes the normal
# local check include this gate; CI never imports or uploads an instance dump.
performance-if-configured:
	@if [ -z "$$CI" ] && [ -f .aiosources/performance/baseline.json ]; then \
		$(MAKE) performance-check; \
	fi

performance-check:
	$(NPM) --prefix web run build
	$(GO) build -tags production -ldflags "-X main.version=$(VERSION)" -o bin/aiosources-performance ./cmd/aiosources
	$(GO) run ./cmd/performance check --binary bin/aiosources-performance

# Uses a prebuilt production binary and a mandatory disposable PostgreSQL DSN.
# Keep browser execution separate from the existing database-optional checks.
e2e:
	$(NPM) --prefix web run e2e

# Full Git history must be available. Findings fail closed; no blanket allowlists.
security: vulncheck
	$(GO) run github.com/zricethezav/gitleaks/v8@$(GITLEAKS_VERSION) git --redact --log-opts="--all" .
	$(NPM) --prefix web audit

# The production build tag embeds the compiled frontend.
vulncheck: web
	$(GO) run golang.org/x/vuln/cmd/govulncheck@$(GOVULNCHECK_VERSION) -tags production ./...

# Explicit files and an empty env file never load a developer's private overrides.
compose-check:
	POSTGRES_PASSWORD=config-only docker compose --env-file /dev/null -f compose.yaml config --quiet
	POSTGRES_PASSWORD=config-only docker compose --env-file /dev/null -f compose.yaml -f compose.build.yaml config --quiet

# These images are local only; this target never pushes or retags a release.
image-check:
	docker buildx build --load --build-arg VERSION=$(VERSION) --tag aiosources-local:check .
	docker run --rm --network none aiosources-local:check version
	docker run --rm --network none aiosources-local:check help
	docker buildx build --platform linux/amd64,linux/arm64 --build-arg VERSION=$(VERSION) --tag aiosources-local:check --output type=cacheonly .
	$(MAKE) image-security

# Scan only the built image archive: never expose the Docker socket or private state.
image-security:
	@set -eu; \
	scan_dir=$$(mktemp -d); \
	trap 'rm -rf "$$scan_dir"' EXIT HUP INT TERM; \
	docker image save --output "$$scan_dir/image.tar" aiosources-local:check; \
	docker run --rm --mount type=bind,src="$$scan_dir",dst=/scan,readonly \
		$(TRIVY_IMAGE) image --input /scan/image.tar --scanners vuln \
		--severity HIGH,CRITICAL --exit-code 1 --no-progress

# Requires a disposable TEST_DATABASE_URL and installed Playwright Chromium.
# Runs the release gates locally without publishing or touching a Compose deployment.
release-check: check security build compose-check
	E2E_BINARY=../bin/aiosources $(MAKE) e2e
	$(MAKE) image-check
