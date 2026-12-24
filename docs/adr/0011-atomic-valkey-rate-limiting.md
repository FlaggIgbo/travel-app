# [ADR-0011] Atomic Fixed-Window Rate Limiting via Valkey Lua Counters

## Metadata
- **Status**: Accepted
- **Date**: 2026-12-23
- **Deciders**: Ogechukwu Flagg-Igbo
- **Related**: [ADR-0009](./0009-aiven-valkey-sessions.md) (Aiven for Valkey as Sole Session Store), PR #35

---

## Context & Problem Statement

Several endpoints trigger external API calls, LLM inference, object storage writes, or telemetry ingestion:

- `POST /api/llm/flights/search` (FlightClaw live search)
- `GET /api/flights/lookup` (FlightAware live schedule lookup)
- `POST /api/telemetry` (Axiom browser error ingestion)
- `POST /api/bookings/parse-confirmation` (R2/MinIO PDF upload + Gemini/OpenAI/Ollama parsing)

Without server-side rate limiting, abusive or accidental burst traffic can exhaust upstream quotas and degrade service availability. At the same time, an in-memory rate limiter does not share state across multiple instances or restarts, and non-atomic multi-command Redis/Valkey sequences (`INCR` followed by `EXPIRE`) risk race conditions or orphaned keys without TTLs.

## Decision Drivers

- **Atomicity & concurrency safety**: Exact request budgets must hold under concurrent traffic without extending the window on retries.
- **Zero new infrastructure**: Reuse the existing Valkey instance introduced in [ADR-0009](./0009-aiven-valkey-sessions.md).
- **Privacy-preserving keys**: Avoid storing raw client IP addresses or raw user IDs in Valkey key names.
- **Endpoint-appropriate failure modes**: Costly endpoints should fail closed when the counter store is unreachable, while client telemetry should fail open so monitoring never breaks user flows.

## Considered Options

- **Option 1: Atomic Valkey Lua fixed-window counter (`EVAL`)** — Execute `INCR`, conditional `PEXPIRE` (only on `count == 1`), and `PTTL` atomically in one Valkey round-trip via a `session.CounterStore` interface.
- **Option 2: In-process token bucket / Go `rate.Limiter`** — Zero network hop, but state is lost on restart and not shared across instances.
- **Option 3: Separate `INCR` + `EXPIRE` Valkey calls** — Simpler scriptless code, but non-atomic (risks permanent keys on crash between calls) and requires extra round-trips to read `PTTL`.

## Decision Outcome

Chosen Option: **Option 1 — Atomic Valkey Lua fixed-window counter**.

### Architecture & Implementation

1. **`session.CounterStore` & Valkey Lua script (`internal/session/valkey.go`)**:
   - `ValkeyStore.IncrementWindow(key, window)` runs an atomic Lua script (`INCR` → `PEXPIRE` only when `count == 1` → `PTTL`), returning `{count, retryAfter}` in a single round-trip so retries cannot extend the fixed window.
2. **Centralized route rules (`internal/api/ratelimit.go`, wired in `internal/server/server.go`)**:
   - `POST /api/llm/flights/search`: **10 requests / 1 minute**, scoped by client IP, **fail-closed**.
   - `GET /api/flights/lookup`: **20 requests / 1 minute**, scoped by client IP, **fail-closed**.
   - `POST /api/telemetry`: **60 requests / 1 minute**, scoped by client IP, **fail-open**.
   - `POST /api/bookings/parse-confirmation`: **5 requests / 15 minutes**, scoped by authenticated user ID, **fail-closed**.
3. **Hashed keys & IPv6 grouping**:
   - IPv6 addresses are masked to `/64` prefixes (`normalizeRateLimitIP`).
   - Identities (normalized IP or user ID) are SHA-256 hashed and truncated to 8 bytes (16 hex characters) in keys formatted as `rate_limit:<endpoint>:<scope>:<hash>`.
4. **HTTP responses, telemetry & frontend UX**:
   - Exceeded limits return `429 Too Many Requests` with a `Retry-After` header and `{ "error": "Too many requests", "retryAfter": <seconds> }`, and emit `ratelimit.exceeded` to Axiom.
   - Store errors emit `ratelimit.unavailable` to Axiom; fail-closed routes return `503 Service Unavailable` with `Retry-After: 5`, while fail-open routes allow the request through.
   - Frontend helpers (`src/lib/rateLimit.ts`) parse `retryAfter` / `Retry-After` to display user-friendly wait messages on Flight Search and Manage Bookings; browser telemetry (`src/lib/telemetry.ts`) remains fire-and-forget and never retries `429`.

## Consequences

### Positive Impacts
- Exact fixed-window enforcement across concurrent requests and multiple app instances using existing Valkey infrastructure.
- Protects costly external integrations (FlightClaw, FlightAware, LLM PDF parsing, Axiom) from burst abuse.
- No raw IP addresses are stored in Valkey rate-limit keys.

### Negative Impacts / Trade-offs
- Fixed windows can permit up to 2× the nominal burst across a window boundary compared to sliding windows (acceptable trade-off for simplicity and single-key memory footprint).
- Fail-closed routes depend on Valkey availability (already required for sessions per ADR-0009).

### Neutral / Operational
- Budgets in `rateLimitRules` are operational tuning knobs and can be adjusted without schema or API contract changes.
- In-process `internal/session/testvalkey` supports `EVAL` for `IncrementWindow` so unit and API concurrency tests run without an external Valkey server.

## Validation & Benchmarks

- Valkey Lua counter & TTL tests in `internal/session/valkey_test.go`.
- Middleware rule, fail-open/fail-closed, IPv6 `/64` grouping, and concurrent exact-budget tests in `internal/api/ratelimit_test.go`.
- Frontend `Retry-After` parsing tests in `tests/rateLimit.test.mjs` (`npm run test:frontend`).
- Playwright E2E rate-limit flow tests in `e2e/rate-limit.spec.ts`.

## References & Related Artifacts

- PR #35: [Add atomic Valkey rate limits](https://github.com/FlaggIgbo/travel-app/pull/35)
- `internal/session/valkey.go`, `internal/api/ratelimit.go`, `src/lib/rateLimit.ts`
