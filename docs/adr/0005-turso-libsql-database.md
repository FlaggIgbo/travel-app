# [ADR-0005] Turso (libSQL) as Required Cloud-Hosted SQLite Database

## Metadata
- **Status**: Accepted
- **Date**: 2026-12-08
- **Deciders**: Travel App Maintainers
- **Consulted**: —
- **Informed**: Engineering Team

---

## Context & Problem Statement
Travel App previously used an embedded local SQLite file (`modernc.org/sqlite` at `db/data.sqlite3`) with optional libSQL support. On ephemeral container hosts (such as Render Web Services), local container disk is wiped on every deploy or restart, losing user accounts (`users`, `oauth_accounts`) and `bookings`. Maintaining two SQL drivers (`modernc.org/sqlite` and `libsql-client-go`) also introduced divergent behavior around connection setup, `PRAGMA foreign_keys`, and test environments.

We needed a cloud-hosted, free-tier SQLite-compatible database for deployed environments while keeping simple local containerized development.

## Decision Drivers
- **Persistence across deploys**: User and booking data must survive container restarts and deployments.
- **Free-tier & SQLite compatibility**: Retain existing SQLite schema (`db/schema.sql`), SQL queries, and low operational overhead without migrating to Postgres.
- **Single database driver**: Avoid maintaining dual `sqlite` + `libsql` code paths and dependencies in `go.mod`.
- **Local dev parity**: Developers should be able to run the exact same libSQL protocol locally via Docker Compose.

## Considered Options
- **Option 1: Keep `modernc.org/sqlite` local file + persistent disk mount** — Ties the app to single-instance stateful disks, complicates PR previews, and adds hosting cost.
- **Option 2: Dual driver (`modernc.org/sqlite` fallback + `libsql-client-go`)** — Keeps local zero-dependency runs, but forces two SQL drivers, divergent `PRAGMA` handling, and heavier `go.mod` dependencies.
- **Option 3: Require Turso (`libsql-client-go`) everywhere** — Connects to Turso Cloud (`libsql://<db>-<org>.turso.io`) in production/previews and local `ghcr.io/tursodatabase/libsql-server:latest` (`sqld`) in Docker Compose.

## Decision Outcome
Chosen Option: **Option 3 (Require Turso / libSQL everywhere)**, because:
It gives us a cloud-hosted free-tier SQLite database in deployed environments with zero schema rewrite, removes `modernc.org/sqlite` and its transitive CGo-free compiler dependencies from `go.mod`, and provides identical libSQL behavior locally via `docker-compose.yml`.

Key implementation details:
- `internal/db/db.go` (`DB.New`) requires `TURSO_DATABASE_URL` (or `LIBSQL_URL`) and appends `TURSO_AUTH_TOKEN` when present, opening `sql.Open("libsql", dsn)`.
- `docker-compose.yml` runs `ghcr.io/tursodatabase/libsql-server:latest` on port `8081` (persisted to `./db/libsql-data`).
- `scripts/start-e2e-server.sh` and `scripts/update_screenshots.sh` default `TURSO_DATABASE_URL` to `http://127.0.0.1:8081`.
- `internal/db/db_test.go` and `internal/api/api_test.go` skip Turso-backed DB tests when `TURSO_DATABASE_URL` / `LIBSQL_URL` is unset in plain unit-test environments.

## Consequences
### Positive Impacts
- Durable, free-tier cloud persistence on Turso Cloud across Render deploys and restarts.
- Smaller, cleaner `go.mod` / `go.sum` without `modernc.org/sqlite` and its transitive dependencies.
- Single `libsql` driver code path in `internal/db/db.go`.

### Negative Impacts / Trade-offs
- Running the server or DB integration tests locally requires a running `libsql-server` (e.g. `docker compose up -d turso`) or a Turso Cloud URL.
- `go test ./...` without `TURSO_DATABASE_URL` skips DB-dependent tests rather than running them against an in-process SQLite file.

### Neutral / Operational
- `.env.example` and `render.yaml` document `TURSO_DATABASE_URL` and `TURSO_AUTH_TOKEN`.

## Validation & Benchmarks
- `docker compose up -d turso && TURSO_DATABASE_URL=http://127.0.0.1:8081 go test -v ./internal/db ./internal/api` verifies schema creation, legacy migration, and CRUD against `libsql-server`.

## References & Related Artifacts
- [`internal/db/db.go`](../../internal/db/db.go)
- [`internal/db/db_test.go`](../../internal/db/db_test.go)
- [`docker-compose.yml`](../../docker-compose.yml)
- [`.env.example`](../../.env.example)
- [`go.mod`](../../go.mod)
