# [ADR-0009] Aiven for Valkey as Sole Session Store

- **Date**: 2026-12-16
- **Status**: Accepted
- **Supersedes**: Memcached session store in [ADR-0003](./0003-memcached-sessions-and-users-table.md) and signed cookie session store in [ADR-0008](./0008-hmac-signed-cookie-sessions.md)

## Context

Previously, the app carried both a legacy Memcached session store (`gomemcache`, `MEMCACHED_ADDR`) and a stateless HMAC-SHA256 signed cookie fallback (`SignedCookieStore`, `SESSION_STORE=cookie`, `SESSION_SECRET`). Maintaining two stores added configuration branching and meant production sessions could not be globally revoked across instances.

Aiven provides a free-tier managed Valkey service with TLS enabled.

## Decision

Remove Memcached (`gomemcache`, `MEMCACHED_ADDR`) and `SignedCookieStore` (`SESSION_STORE`, `SESSION_SECRET`) completely, and rely exclusively on `session.ValkeyStore` (`github.com/valkey-io/valkey-go`) configured via `VALKEY_URL`:

- **Production**: `VALKEY_URL=rediss://<user>:<password>@<host>:<port>`
- **Local Docker Compose**: `valkey/valkey:8-alpine` (`valkey://valkey:6379` / `valkey://127.0.0.1:6379`)
- **Unit & API tests**: In-process RESP test server (`internal/session/testvalkey`)

## Consequences

- Single session store path (`internal/session/valkey.go`) with opaque random session IDs, native TTL expiration (`SET ... EX`), and immediate server-side revocation (`DEL`) on logout.
- Running the server requires a reachable Valkey instance via `VALKEY_URL` (defaults to `valkey://127.0.0.1:6379`).
