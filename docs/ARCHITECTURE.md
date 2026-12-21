# Architecture

AIOSources ships as a single Go application with an embedded React client and a PostgreSQL database. The commands in `cmd/` assemble the application. The same Go module contains the services, protocol adapters and build tools.

## Backend

- `internal/httpapi` registers routes by domain. Handlers enforce authentication, CSRF, request limits and validation, then map service results to the existing HTTP contracts. Use typed responses and preserve which fields public, trusted and administrator clients can see. New clients use `/api/aiosources`. Both versions of the route share the same authentication and CSRF checks.
- `internal/aiosources` coordinates startup, cancellation, automation and maintenance. Workers own metadata imports, identification, installations, availability, playback, catalog queries, tracker observations and alerts. They share job admission and cancellation through `serviceRuntime`. Call workers through named fields such as `Service.Catalog` and `Service.Player`. Declare dependencies on other workers explicitly. Register catalog jobs with `startJob` so maintenance can drain them.
- The status endpoints and automation use the same scheduling decisions. A change to a retry deadline or an eligibility rule belongs in the shared decision or its persisted query.
- `internal/model` holds shared data and validation. Protocol and media packages own provider-specific behavior. Use `internal/outbound` for common transport rules and `internal/diagnostics` for safe failure codes.

## Storage

`internal/store` owns the connection pools, collection leases, migrations, restore coordination and transactions spanning multiple repositories. Its private packages borrow pools. Access each repository through its named field, for example `Store.Runs` or `Store.Metadata.Books`. Consumers with a small set of operations can define their own interfaces as in `health` and `vault`. When a caller already owns a transaction, pass that transaction to the participating helpers.

| Private package | Responsibility |
| --- | --- |
| `catalog` | Search, history, published records and stream lookups |
| `runs` | Queueing, schedules, recovery, coverage and events |
| `metadata` | Import checkpoints, work publication and reconciliation |
| `sharing` | Grants, authorized snapshots and incremental feeds |
| `retention` | Retention settings and bounded cleanup |
| `statistics` | Storage estimates, file counts and Stremio reports |
| `settings`, `availability`, `operations`, `auditlog` | Configuration, cached observations, job history and audit records |
| `postgres` | Transaction helpers, lock ordering, snapshots and database errors |

Keep private repositories independent of the parent package. Add schema changes as new numbered migrations. Existing migration bytes are verified on startup.

## Web client

`web/src/app` composes pages and owns session handling, routing and navigation. Features can use `app/navigation`, shared components and libraries. Keep feature imports acyclic. Shared components can depend on `lib` and other components. Libraries stay independent of components, features and the shell. The [architecture tests](../web/tests/architecture.test.ts) enforce these boundaries.

Define query roots and live invalidation in [query-keys.ts](../web/src/lib/query-keys.ts). Use shared query hooks for common reads. Keep visitor scopes in catalog keys and preserve permission checks and polling intervals at call sites. In browser tests, use `saveSettings` for compatible forms so the test observes the server acknowledgement.

The Go generators live in `cmd/gencontracts` and `cmd/gennotices`. Run `make generate` to refresh shared Go/TypeScript definitions, build the application and regenerate third-party notices. Review the generated files before committing.
