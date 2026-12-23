# AIOSources Agent Guidelines

AIOSources is a self-hosted, offline-first local indexer built with a Go 1.27 + PostgreSQL 19 backend (`cmd/`, `internal/`) and an embedded React 19 / TypeScript / Tailwind CSS v4 frontend (`web/`). See `.github/CONTRIBUTING.md` for architecture notes and the release workflow.

## Core Principles

- **Coherence first (code and UI):** Consistency with the existing codebase and interface takes priority over introducing new patterns. Before writing code, inspect neighboring modules, components, and tests, and match their structure, naming, error handling, and interaction flows.
- **User-friendly, uncluttered, consistent interface:** Treat UX as a first-class requirement. Keep visual hierarchy, terminology, labels, spacing, forms, dialogs, filters, loading/error states, and accessibility consistent across the application. Use `InfoTip` (the `i` help icon) for contextual explanations whenever appropriate, and avoid cluttering the UI with persistent explanatory paragraphs, subtitles, or redundant subtext. Preserve mobile ergonomics down to 320 px width (no horizontal overflow, comfortable touch targets, readable long names/titles without clipping).
- **Clean, maintainable, future-proof code:** Keep changes focused, explicit, and organized within existing package and feature boundaries. Prefer simple, durable designs over unnecessary abstraction.
- **Avoid duplication:** Reuse existing helpers, shared UI primitives, hooks, and generated contracts instead of copying logic across features or layers.
- **Delete dead code:** When replacing or refactoring behavior, immediately remove unused functions, types, exports, files, flags, compatibility shims, and obsolete tests.
- **Avoid redundant defensive bloat:** Validate untrusted input at system boundaries (HTTP API, external sources, imported configs/files, database constraints). Do not repeat identical checks across internal layers when callers, types, or project conventions already guarantee the invariant.
- **Fix real bugs, not hypothetical ones:** Confirm that a suspected bug is actually reachable and reproducible under real behavior before writing a fix. Fix root causes cleanly rather than adding speculative guards or fallback code for theoretical edge cases that add maintenance burden without real value.
- **Context-appropriate documentation:** Match depth and granularity to the document's audience and scope. Keep high-level guides (`README.md`, `docs/QUICK_START.md`, overviews) concise and conceptual instead of bogging them down with low-level details. Put granular specifics in targeted guides, contextual UI help (`InfoTip`), or brief code comments that explain *why* (not *what*).

## Project Conventions

### General & Security
- **Legal compliance & conventions:** Strictly respect applicable laws, third-party licenses/terms/attributions, and repository conventions across all code, UI copy, documentation, tests, and commits. Keep the repository strictly within its authorized-use scope (`docs/LEGAL.md`): never include or promote unauthorized or infringing content, real content-site directories, media files, or redistributed third-party artwork, and preserve copyright and license notices.
- **Language & commits:** Write all code, comments, UI copy, documentation, and commit messages in English. Use conventional commit prefixes (`feat(scope):`, `fix(scope):`, `refactor(scope):`, `ui(scope):`, `docs:`, `test:`, `ci:`).
- **Synthetic data only:** Never commit real source definitions, private announce URLs, credentials, tokens, production captures, or database dumps. Examples and tests must use synthetic data and fictitious domains (e.g., `.example`).
- **Safe diagnostics:** Never expose raw upstream error strings or secrets in logs, diagnostics, or API responses. Use fixed failure codes and connector-owned reason codes in `internal/diagnostics`.

### Backend (Go & PostgreSQL)
- **Package layout:** Keep code in its existing domain: `cmd/aiosources` (CLI & wiring), `internal/httpapi` (HTTP handlers, auth, CSRF, request validation), `internal/store` (PostgreSQL pools, transactions, queries, and private subpackages under `internal/store/internal/`), `internal/aiosources` (imports, matching, cache, playback orchestration), `internal/connectors`, `internal/matching`, `internal/release`, `internal/diagnostics`, `internal/model`, and protocol packages (`internal/trackers`, `internal/debrid`, `internal/stremio`, `internal/torznab`).
- **Service lifecycle:** Background services follow `New` -> `Start` -> `Close` / `Done`. Register catalog work with `startJob` so maintenance can cancel it and wait for checkpoints cleanly.
- **Append-only migrations:** Add database schema changes as `NNNN_description.sql` in `internal/store/migrations`. Never edit existing migration files — existing deployments verify the exact bytes/checksums of applied migrations.
- **Generated Go -> TS contracts:** After changing runtime limits, defaults, or the debrid service catalog in `internal/model`, run `go generate ./cmd/gencontracts` from the repository root and commit `web/src/lib/contracts.generated.ts` alongside the Go change. Labels, help text, and field order live in the frontend.

### Frontend (React & TypeScript)
- **Feature structure:** Keep routing, shell, session, and navigation in `web/src/app`; feature pages, components, and domain logic in `web/src/features/<domain>`; shared controls and Radix/Tailwind primitives in `web/src/components` and `web/src/components/ui`; shared API/hooks/helpers in `web/src/lib`.
- **UI & state reuse:** Follow existing design tokens (`web/src/index.css`), Phosphor icons (`@phosphor-icons/react`), and shared patterns (`PageHeader`, `InfoTip`, `Disclosure`, `Dialog`/`AlertDialog`, `RevisionFormFooter`, `useRevisionSave`, `useUnsavedChanges`, shared list filters with 50-row pagination, `popupLayer` for floating menus in headers/dialogs). Prefer `InfoTip` (including the `help` prop on `PageHeader` and `Disclosure`) over persistent inline descriptions or subtext whenever explanation is needed. Keep copy and status summaries aligned with `web/tests/ui-parity.test.ts` and the UI coherence E2E specs.
- **Strict TypeScript & Prettier:** Respect strict mode (`noUnusedLocals`, `noUnusedParameters`) and Prettier formatting (`singleQuote: true`, `semi: false`, `printWidth: 100`).

### Dependencies & Notices
- After changing production Go/npm dependencies or the Go builder version, run `make build && go run ./cmd/gennotices` from the repository root and review updates to `web/public/THIRD-PARTY-NOTICES.txt` and `licenses/`.

## Verification

- **No unapproved tool installations:** Never install host tools, CLIs, system packages, or browser binaries without explicit user approval; if a required tool is missing, stop and ask first.
- **Local runtime & PostgreSQL via Docker Compose:** Never run the app server or PostgreSQL outside Docker for local testing (no `make dev`, `go run ... serve`, host PostgreSQL, ad-hoc `docker run`, or separate test Compose file). Use the production stack with an isolated project name and clean up afterwards: `POSTGRES_PASSWORD=test POSTGRES_PORT=55432 PORT=17000 docker compose -p aiosources-test --env-file /dev/null -f compose.yaml -f compose.build.yaml up -d --build` (or `up -d aiosources_postgres` for DB-only tests), then `down -v` with the same env and flags. Never point tests at a real database.
- **Formatting, vet & typecheck:** `gofmt -w cmd internal tools web/*.go`, `go vet ./...`, `npm --prefix web run format:check` (or `format`), and `npm --prefix web run typecheck`
- **Correctness & dead code:** `make lint` (staticcheck, deadcode, and oxlint with the React hooks and accessibility rules). A deliberate exception needs an ignore comment stating why.
- **Unit & full local checks:** `go test -race ./internal/<pkg>`, `npm --prefix web test`, or `make check` (builds web, runs formatting/unit/Go tests, `go vet`, `make lint`, and local performance checks when configured)
- **Database & E2E tests:** Point `TEST_DATABASE_URL="postgresql://aiosources:test@127.0.0.1:55432/postgres"` at the isolated Compose `aiosources_postgres` service to run database-backed Go tests or Playwright E2E (`make build` then `make e2e` or `npx --prefix web playwright test <spec>`).
- **Compose changes:** `make compose-check`
