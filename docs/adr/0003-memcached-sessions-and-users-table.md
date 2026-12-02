# [ADR-0003] Memcached Session Management, Users Table, and Bookings-Only Authentication

## Metadata
- **Status**: Accepted
- **Date**: 2026-12-02
- **Deciders**: Travel App Maintainers
- **Consulted**: —
- **Informed**: Engineering Team

---

## Context & Problem Statement
Travel App previously had no real authentication system (only a stubbed Sign In button in the top navigation bar) and exposed `/bookings` and `/api/bookings*` without session checks. We need to:
1. Keep **Flight Search** (`/`, `POST /api/llm/flights/search`) and **Route Finder** (`/route-finder`) usable without logging in.
2. Require authentication exclusively for **Manage Bookings** (`/bookings` and `/api/bookings*`).
3. Persist user identities in SQLite (`users` table) while managing ephemeral login sessions in **Memcached** rather than a relational database table.

## Decision Drivers
- **Low-latency, TTL-native session storage**: Sessions should expire automatically without periodic SQL cleanup jobs.
- **Keep relational DB focused on durable entities**: Store `users` and `bookings` in SQLite, not short-lived session tokens.
- **Simple local/containerized setup**: Spin up Memcached alongside the Go + SvelteKit server via Docker Compose (`MEMCACHED_ADDR`).
- **Incremental auth complexity**: Omit a `password_hash` column in `users` for now; authentication uses email/name identity lookup + `HttpOnly` session cookies (`travel_session`) until password or OAuth/SSO is introduced.

## Considered Options
- **Option 1: SQLite `sessions` table** — Stores session rows in SQLite alongside `bookings` and `users`. Simple, but mixes ephemeral session state with relational storage and requires manual expiry cleanup.
- **Option 2: Stateless JWT cookies** — No server-side store needed, but revoking individual sessions on sign-out requires a denylist anyway.
- **Option 3: SQLite `users` table + Memcached session store** — Durable user records in `users` (`id`, `email`, `name`, `created_at` without `password_hash` for now) paired with `github.com/bradfitz/gomemcache/memcache` storing `travel_session:<token> -> userID` with a 7-day TTL.

## Decision Outcome
Chosen Option: **Option 3 (SQLite `users` table + Memcached session store)**, because:
It cleanly separates durable user profiles from ephemeral session tokens, leverages Memcached's built-in TTL expiration and fast key-value lookups, supports immediate server-side session revocation on `POST /api/auth/logout`, and runs cleanly in `docker-compose.yml` with `memcached:1.6-alpine`.

## Consequences
### Positive Impacts
- Flight Search and Route Finder remain frictionless for anonymous visitors.
- `/bookings` and all `/api/bookings*` endpoints enforce `RequireAuth()` via `travel_session` `HttpOnly` cookies.
- Memcached handles session expiration automatically via TTL.
- `users` table stays minimal (`id`, `email`, `name`, `created_at`) without premature password-hashing complexity.

### Negative Impacts / Trade-offs
- Running the full app locally or in production requires a reachable Memcached instance (`MEMCACHED_ADDR`, defaulting to `127.0.0.1:11211`).
- Restarting a single Memcached instance clears active sessions, requiring users to sign in again.
- Without `password_hash` or OAuth verification yet, signing in by email is intended for prototype/demo use only and must be hardened before public production launch.

### Neutral / Operational
- Added `docker-compose.yml` and updated `Dockerfile` to run `memcached` and `travel-app` together.
- Added `internal/session.Store` interface with `MemcachedStore` for runtime and `MemoryStore` for isolated unit tests.

## Validation & Benchmarks
- `go test -v ./internal/api ./internal/db` verifies unauthenticated `401` on `/api/bookings`, public `200` on `/api/llm/flights/search`, and auth lifecycle (`/api/auth/register`, `/api/auth/login`, `/api/auth/me`, `/api/auth/logout`).
- `go test -v ./internal/session` verifies `MemcachedStore` `set`/`gets`/`delete` over TCP.

## References & Related Artifacts
- [`db/schema.sql`](../../db/schema.sql)
- [`internal/session/memcached.go`](../../internal/session/memcached.go)
- [`internal/api/auth.go`](../../internal/api/auth.go)
- [`internal/server/server.go`](../../internal/server/server.go)
- [`docker-compose.yml`](../../docker-compose.yml)
