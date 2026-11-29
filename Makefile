GO ?= go
NPM ?= npm
VERSION ?= 2.5.0
GOVULNCHECK_VERSION := v1.1.4
GITLEAKS_VERSION := v8.30.1
TRIVY_IMAGE := aquasec/trivy:0.74.0@sha256:62b1e65e8869bc4b4c6aa4fa2b21595256c7c2f6018a9d9ad61caf87187c1969

.PHONY: build web dev check e2e security compose-check image-check image-security release-check performance-check performance-if-configured

web:
	$(NPM) --prefix web ci --no-audit --no-fund
	$(NPM) --prefix web run build

build: web
	$(GO) build -tags production -trimpath -ldflags "-X main.version=$(VERSION)" -o bin/aiosources ./cmd/aiosources

dev: web
	$(GO) run ./cmd/aiosources serve

check: web
	$(NPM) --prefix web run format:check
	$(NPM) --prefix web test
	$(GO) test -race ./...
	$(GO) -C torznab test -race ./...
	$(GO) vet ./...
	$(GO) -C torznab vet ./...
	python3 -m unittest discover -s tools -p 'test_*.py'
	python3 -m unittest discover -s tools/performance -p 'test_*.py'
	$(MAKE) performance-if-configured

# Private data and reports stay local. A configured baseline makes the normal
# local check include this gate; CI never imports or uploads an instance dump.
performance-if-configured:
	@if [ -z "$$CI" ] && python3 tools/performance/run.py configured; then \
		$(MAKE) performance-check; \
	fi

performance-check:
	$(NPM) --prefix web run build
	$(GO) build -tags production -ldflags "-X main.version=$(VERSION)" -o bin/aiosources-performance ./cmd/aiosources
	python3 tools/performance/run.py check --binary bin/aiosources-performance

# Uses a prebuilt production binary and a mandatory disposable PostgreSQL DSN.
# Keep browser execution separate from the existing database-optional checks.
e2e:
	$(NPM) --prefix web run e2e

# Full Git history must be available. Findings fail closed; no blanket allowlists.
security: web
	$(GO) run github.com/zricethezav/gitleaks/v8@$(GITLEAKS_VERSION) git --redact --log-opts="--all" .
	$(GO) run golang.org/x/vuln/cmd/govulncheck@$(GOVULNCHECK_VERSION) -tags production ./...
	$(GO) -C torznab run golang.org/x/vuln/cmd/govulncheck@$(GOVULNCHECK_VERSION) ./...
	$(NPM) --prefix web audit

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
