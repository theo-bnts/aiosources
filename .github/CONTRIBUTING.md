# Contributing

Bug reports, usability feedback, documentation improvements and reviewed fixes are welcome.

- Explain what you expected, what happened and which version you used. Include minimal reproduction steps and screenshots when useful.
- Remove personal data, passwords, API keys, installation links and private announce URLs from every report.
- Do not submit real source definitions, content-site directories, production captures or database dumps. Examples and tests must use synthetic data and fictitious addresses.
- Keep changes focused, consistent with the existing interface and covered by appropriate checks. Describe the user-visible behavior and how it was verified in your pull request.
- Preserve copyright, attribution and third-party license notices when reusing code or assets.

Report vulnerabilities through the [private security process](SECURITY.md), not public issues. Community help on [Discord](https://discord.gg/BeWXEDsuQK) is in French only.

## Project layout

The [architecture guide](../docs/ARCHITECTURE.md) describes the service lifecycle, storage repositories and frontend dependency rules.

- **Backend** — `cmd/` contains the Go commands. Packages in `internal/` handle application logic, integrations, the HTTP API and storage.
- **Frontend** — Under `web/src/`, `app/` handles navigation and layout, `features/` groups code by feature, and `components/` and `lib/` contain shared code.
- **Tests** — Go tests sit alongside the code they cover. Web unit tests live in `web/tests/` and browser tests in `web/e2e/`.

## Checking changes

Run `make check` from the repository root. To include integration tests, set `TEST_DATABASE_URL` to the `postgres` database on a disposable local instance using a role that can create databases. Backup and restore tests are skipped unless `pg_dump` and `pg_restore` match the server version. `REQUIRE_POSTGRES_TOOLS=1` turns that skip into a failure, as in CI.

For browser tests, install Playwright Chromium and run `make build` followed by `make e2e` with the same database settings. [Performance checks](../tools/performance/README.md) are optional.

## Before committing

- **Database schema** — Add a numbered SQL file to `internal/store/migrations/`. Leave existing migrations unchanged.
- **Shared definitions** — If you change Go values used in the [generated TypeScript](../web/src/lib/contracts.generated.ts), run `go generate ./cmd/gencontracts` and commit the updated file.
- **Dependencies** — After changing production dependencies or the Go builder, run `make generate` and review the updated contracts and notices. This includes `make build` followed by `go run ./cmd/gennotices`.

## Publishing a stable release

1. Set `Release` in `internal/buildinfo/version.go` to the new version and push it to `main`. Promotion fails when the tag does not match it.
2. Wait for CI to pass on `main`. Test `ghcr.io/theo-bnts/aiosources:<full-commit-sha>` and keep that commit SHA. The `:preview` tag can move while you test.
3. In GitHub Releases, create a tag such as `2.8.0` on that exact commit, add the release notes and publish the release as stable. Leave **Set as a pre-release** unchecked.
4. Check **Promote stable image** in Actions. It verifies the source repository and commit on both Linux architectures, then promotes that image by digest to `:2.8.0`, `:stable` and `:latest` without rebuilding it.

Builds on `main` publish Docker images only. GitHub releases and Git tags are reserved for stable versions.
