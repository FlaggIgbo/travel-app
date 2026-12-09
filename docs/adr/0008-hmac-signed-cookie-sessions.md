# [ADR-0008] HMAC-SHA256 Signed Cookie Sessions Instead of Hosted Cache or In-Memory Store

## Metadata
- **Status**: Accepted
- **Date**: 2026-12-08
- **Deciders**: Travel App Maintainers
- **Supersedes**: Default Memcached requirement in [ADR-0003](./0003-memcached-sessions-and-users-table.md) (retains `session.Store` interface and optional `MEMCACHED_ADDR` support)

---

## Context & Problem Statement
[ADR-0003](./0003-memcached-sessions-and-users-table.md) introduced Memcached (`MEMCACHED_ADDR`) as the runtime session store, alongside an in-memory fallback (`internal/session/memory.go`) for local/test runs. In practice, this created two operational problems:
1. **Cloud hosting costs & infrastructure overhead**: Managed Redis or Memcached services incur recurring hosting fees and extra operational dependencies for a lightweight free-tier deployment on Render.
2. **In-memory sessions break across restarts**: Relying on an in-process memory map (`MemoryStore`) drops all active user sessions on every deploy or container restart and cannot survive across multiple instances.

We needed a zero-cost, stateless session mechanism that survives server restarts and deploys without requiring an external cache service.

## Decision Drivers
- **Zero external cache cost**: Eliminate mandatory Redis/Memcached hosting in production and PR previews.
- **Restart & deploy durability**: Valid user sessions should remain valid across container restarts when `SESSION_SECRET` is configured.
- **Minimal footprint**: Keep the existing `session.Store` interface (`Create`, `GetUserID`, `Delete`) so handlers and tests require no API changes.
- **Tamper resistance & logout support**: Prevent client-side forgery of `user_id` or expiry timestamps, and still support explicit logout invalidation.

## Considered Options
- **Option 1: Managed Redis / Memcached** — Supports immediate global revocation and arbitrary session payloads, but adds recurring cloud hosting cost and infrastructure complexity.
- **Option 2: In-process `MemoryStore`** — Zero cost, but loses all sessions on every deploy or restart.
- **Option 3: Stateless HMAC-SHA256 signed cookie store (`SignedCookieStore`)** — Encodes `uid`, `exp`, and a random nonce `n` in base64url JSON signed with HMAC-SHA256 (`SESSION_SECRET`) inside the `HttpOnly` cookie, removing `MemoryStore` while keeping `MemcachedStore` opt-in.

## Decision Outcome
Chosen Option: **Option 3 (`SignedCookieStore` as default)**, because:
It eliminates hosted cache costs and external session-store infrastructure while keeping sessions durable across server restarts and deployments.

Key implementation details:
- **`internal/session/cookie.go` (`SignedCookieStore`)**:
  - `Create(userID, ttl)` generates `<base64url(payload)>.<base64url(HMAC-SHA256)>` where `payload` contains `uid`, `exp`, and an 8-byte random nonce `n`.
  - `GetUserID(token)` verifies the HMAC signature with constant-time `hmac.Equal`, checks `exp`, and checks an in-process `revoked` map.
  - `Delete(token)` clears the HTTP cookie on logout and records the token in the in-process `revoked` map until expiry.
  - If `SESSION_SECRET` is empty, `NewSignedCookieStore` falls back to a random 32-byte ephemeral key (logging a warning).
- **Removed `internal/session/memory.go`**: `MemoryStore` was deleted; tests and local runs use `SignedCookieStore`.
- **Server configuration (`internal/server/server.go`)**: Defaults to `SESSION_STORE=cookie` (`SignedCookieStore`), while preserving `SESSION_STORE=memcached` (or explicit `MEMCACHED_ADDR`) if an operator chooses to run Memcached.
- **Deployment & scripts**: `render.yaml`, `.env.example`, `docker-compose.yml`, `scripts/start-e2e-server.sh`, and `scripts/update_screenshots.sh` configure `SESSION_STORE=cookie` and `SESSION_SECRET`.

## Consequences
### Positive Impacts
- Zero cloud hosting cost for session management (no Redis or Memcached service required in Render or Docker Compose).
- User sessions survive server restarts and redeployments as long as `SESSION_SECRET` is persisted.
- Eliminates `internal/session/memory.go` and reduces moving parts in `docker-compose.yml` and `render.yaml`.

### Negative Impacts / Trade-offs
- Explicit logout revocation (`revoked` map) is in-process only; if a logged-out cookie is replayed before `exp` after a server restart (or to a different replica), it would remain valid until expiry unless `SESSION_SECRET` is rotated or Memcached is enabled.
- Rotating `SESSION_SECRET` invalidates all existing user sessions immediately.

### Neutral / Operational
- `MemcachedStore` (`internal/session/memcached.go`) remains available via `SESSION_STORE=memcached` or `MEMCACHED_ADDR`.

## Validation & Benchmarks
- `go test -v ./internal/session ./internal/api` verifies token creation, HMAC tamper rejection, expiration, empty-secret ephemeral behavior, and `Delete` revocation in `internal/session/cookie_test.go`.

## References & Related Artifacts
- [`internal/session/cookie.go`](../../internal/session/cookie.go)
- [`internal/session/cookie_test.go`](../../internal/session/cookie_test.go)
- [`internal/server/server.go`](../../internal/server/server.go)
- [`render.yaml`](../../render.yaml)
- [`docker-compose.yml`](../../docker-compose.yml)
