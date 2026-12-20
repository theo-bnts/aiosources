# Contributing

Bug reports, usability feedback, documentation improvements and reviewed fixes are welcome.

- Explain what you expected, what happened and which version you used. Include minimal reproduction steps and screenshots when useful.
- Remove personal data, passwords, API keys, installation links and private announce URLs from every report.
- Do not submit real source definitions, content-site directories, production captures or database dumps. Examples and tests must use synthetic data and fictitious addresses.
- Keep changes focused, consistent with the existing interface and covered by appropriate checks. Describe the user-visible behavior and how it was verified in your pull request.
- Preserve copyright, attribution and third-party license notices when reusing code or assets.

Report vulnerabilities through the [private security process](SECURITY.md), not public issues. Community help on [Discord](https://discord.gg/BeWXEDsuQK) is in French only.

## Finding the right place for a change

- The root Go module includes the Torznab client and its example. `internal/connectors` adapts source protocols to collection jobs. The shared failure codes and safe event fields live in `internal/diagnostics`.
- `internal/aiosource` coordinates imports, matching, cache refreshes and playback. `internal/release` parses titles and selects files. `internal/matching` evaluates candidates supplied by the caller. Protocol code lives in `internal/trackers`, `internal/debrid`, `internal/stremio` and `internal/torznab`.
- The application creates background services with `New`, calls `Start` after configuration and waits for shutdown through `Close` or `Done`. Register catalog work with `startJob` so maintenance can cancel it and wait for its last checkpoint.
- `internal/store` owns the database pools and transactions that span repositories. Its private packages handle activity, availability, operations, connection settings and common PostgreSQL operations. Append schema changes as `NNNN_description.sql` files in `internal/store/migrations`. Existing installations verify the exact bytes of earlier migrations.
- Under `web/src`, `app` owns the session, shell, routes and navigation. Each directory in `features` groups related pages, components and supporting logic. Shared controls and utilities live in `components` and `lib`.

After changing runtime limits, defaults or the debrid service catalog in `internal/model`, run `go generate ./tools/gencontracts` from the repository root. Commit the generated TypeScript with the model changes. Labels, help text and field order stay in the frontend.

## Checking changes

Run `make check` to build the web application and run formatting checks, web tests, Go tests with race detection and `go vet`. Set `TEST_DATABASE_URL` to a disposable PostgreSQL 19 instance with database creation privileges to include database integration tests. See [local performance checks](tools/performance/README.md) for the optional snapshot suite.

After changing production dependencies or the Go builder, run `make build` and then `go run ./cmd/gennotices` from the repository root. Review the generated notices and any upstream license snapshots before committing them. The Docker workflows use `cmd/release` to resolve and verify image metadata.

## Publishing a stable release

1. Wait for CI to pass on `main`. Test `ghcr.io/theo-bnts/aiosources:<full-commit-sha>` and keep that commit SHA. The `:preview` tag can move while you test.
2. In GitHub Releases, create a tag such as `v2.8.0` on that exact commit, add the release notes and publish the release as stable. Leave **Set as a pre-release** unchecked.
3. Check **Promote stable image** in Actions. It verifies the source repository and commit on both Linux architectures, then promotes that image by digest to `:2.8.0`, `:stable` and `:latest` without rebuilding it.

Builds on `main` publish Docker images only. GitHub releases and Git tags are reserved for stable versions.
