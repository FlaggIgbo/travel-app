# [ADR-0013] Short-Term Valkey Caches and Per-Prompt FlightClaw Call Budgets

## Metadata
- **Status**: Accepted
- **Date**: 2026-12-25
- **Deciders**: Ogechukwu Flagg-Igbo
- **Related**: [ADR-0011](./0011-atomic-valkey-rate-limiting.md) (fixed-window Valkey counters), [ADR-0012](./0012-internal-llm-gateway.md) (internal LLM gateway the prompt reading cache fronts), [ADR-0009](./0009-aiven-valkey-sessions.md) (Valkey as sole session store), [ADR-0006](./0006-flightaware-and-opentraveldata-flight-lookup.md) (FlightAware live lookup), PR #41

---

## Context & Problem Statement

[ADR-0011](./0011-atomic-valkey-rate-limiting.md) made `POST /api/llm/flights/search`, `GET /api/flights/lookup`, `POST /api/telemetry`, and `POST /api/bookings/parse-confirmation` return `429` with `Retry-After` once a fixed window is exhausted. That solved the "unbounded request rate" half of the problem but left three gaps:

1. **Every allowed request still paid full upstream cost.** `GET /api/flights/lookup` scraped FlightAware's HTML on every call, and repeated identical prompts re-ran LLM prompt parsing plus the provider search. Even inside a rate limit, that is slow and risks being blocked.
2. **Request-scoped limiting is the wrong identity for signed-in traffic.** Search was bucketed purely by client IP, so a signed-in user on a shared/NAT address competed with strangers, and a signed-in user could reset their budget by changing networks.
3. **A single prompt could still fan out without bound.** When FlightClaw rejects a metro code (e.g. `CHI` → `NYC`), the searcher fans out across constituent airports. A v2 multi-date scenario search (4 date pairs × 2 Chicago airports × 3 NYC airports × 2 directions) could naively spend dozens of FlightClaw calls in one click against a 100 searches/day provider cap.

Oge's direction for this iteration: keep the fixed window from ADR-0011, key search by visitor/session, return `503` (not `200`/`500`) when Valkey is unavailable, cache flight status for **5 minutes**, cache repeated search-text readings for **60 seconds**, and **never cache uploaded confirmation PDFs**.

## Decision Drivers

- **Protect paid and rate-capped upstreams**: FlightClaw (100 searches/day), FlightAware scrape budget, LLM inference.
- **Reuse Valkey**: no new infrastructure; `session.KVStore` already provides `GetValue`/`SetValue`/`DeleteValue` with TTL.
- **Predictability**: a bounded, explainable number of upstream calls per user-visible action.
- **Failure honesty**: when the cache/counter store is down, say so instead of silently degrading or double-spending upstream quota.
- **Privacy**: never cache uploaded documents; keep cache keys hashed and free of raw prompts where they are not needed for debugging.

## Considered Options

- **Option 1: Per-response TTL caches in Valkey + per-prompt fan-out budget (chosen)** — Cache at three explicit layers (prompt reading, flight leg, resolved flight status), plus a call-budget/time-cap object threaded through the FlightClaw fan-out.
- **Option 2: In-process LRU caches** — Cheapest latency, but diverges per instance, is lost on deploy, and cannot dedupe across concurrent replicas.
- **Option 3: HTTP `Cache-Control` only** — Lets intermediaries/browsers skip repeats, but does nothing for the server-side provider calls that a script can still trigger directly.
- **Option 4: Parallel constituent fan-out with a post-hoc cost report** — Fastest wall-clock convergence, but the provider bill is already spent by the time the budget is checked.

## Decision Outcome

Chosen Option: **Option 1**.

### 1. Search is keyed by session identity, visitors get a stricter budget

- `rateLimitScope` gained `rateLimitByUserOrIP`. `POST /api/llm/flights/search` resolves the authenticated user first and falls back to the normalized client IP for anonymous visitors.
- `rateLimitRule` gained `AnonymousLimit` + `limitFor(isUser)`: signed-in users keep **10 requests / minute** (unchanged from ADR-0011), anonymous visitors are capped at **6 requests / minute** so the paid endpoint is not openly scriptable.
- The PDF upload (`POST /api/bookings/parse-confirmation`) remains **user-scoped, 5 requests / 15 minutes** — it requires auth, so there is no anonymous bucket.

### 2. Three Valkey TTL caches with different lifetimes

| Layer | Key | TTL | Notes |
|---|---|---|---|
| Prompt reading | `search_reading:<sha256(prompt)>` | **60s** | Stores the parsed `FlightSearchIntent` so repeated identical search text skips LLM/heuristic parsing. |
| Flight leg | `flightclaw_leg:<hash(orig,dest,dep,ret,cabin,adults,direct)>` | **5m** | Shared across scenarios and prompts: the same `ORD→JFK` leg inside two different scenario searches costs one FlightClaw call. |
| Whole result set | `flightclaw_search:<hash(intent)>` | **5m** | Pre-existing; still short-circuits a fully identical search. |
| Flight status | `flight_status:<CODE>:<DATE>` | **5m** | `GET /api/flights/lookup` serves the cached `FlightLookupResult` instead of re-scraping FlightAware. |
| Confirmation PDFs | — | **never** | Uploads are parsed fresh every time; there is no cache write path for them. |

Cache keys are derived from a SHA-256 of normalized, uppercased inputs, so no raw prompt text or user identity is stored in the key name.

### 3. Fail loudly when Valkey is unavailable

- Rate limiting remains **fail-closed** for search, lookup, and PDF upload (`503` + `Retry-After: 5`), fail-open for telemetry (unchanged).
- Search and flight-status **cache reads** now surface store errors instead of ignoring them: `GET /api/flights/lookup` returns `503` with `Retry-After: 5`, and `LLMFlightSearch` maps `llm.ErrCacheUnavailable` to the same `503` contract. If the cache that backs the budget cannot be read, we stop rather than silently spending provider quota.
- Flight-status **cache writes** stay best-effort: a failed `SetValue` is logged as `valkey.flight_status_set_failed` and the freshly resolved result is still returned, because failing a completed upstream lookup would punish the user for a caching problem.
- Frontend helpers (`src/lib/rateLimit.ts`) gained `temporarilyUnavailableMessage()` so `503` renders "Search is temporarily unavailable. Try again in N seconds" instead of a raw error string.

### 4. Per-prompt FlightClaw call budget and time cap

`flightSearchBudget` is created once per prompt and threaded through every leg call:

- **Hard call budget**: `FLIGHTCLAW_PROMPT_BUDGET` (default **4**) calls per prompt, encompassing the metro-code search plus any constituent fan-out.
- **Time cap**: `FLIGHTCLAW_TIME_CAP_SECS` (default **35s**) for the whole prompt; each individual leg gets at most `FLIGHTCLAW_PER_LEG_TIMEOUT_SECS` (default **25s**, or the full prompt cap when there is no constituent fan-out) and never more than the remaining prompt time.
- **Ordered pruning**: metro/primary code (`CHI`→`NYC`) is always attempted first — one call, no fan-out when it succeeds. Only on rejection/empty results does fan-out sort constituent pairs by `traveldata.AirportPairHubScore(orig, dst, intent.PreferredAirlines)`, which weights **+10** for each endpoint that is a hub of a preferred carrier (e.g. `ORD`/`JFK` for `AA`) and **+2** for generic hub membership, then spends remaining calls in that order until the call or time budget is exhausted.
- **Cache-aware**: a cached leg is served without consuming budget, and cached pairs are skipped during pruning, so a repeated scenario costs zero provider calls.
- Exhausted budget and pruning decisions emit `flightclaw.budget_exhausted_pruning` / `flightclaw.time_cap_pruning` telemetry with the call count so tuning is observable.

### 5. Supporting registry helpers

`internal/traveldata` now exposes `GetAirline`, `IsAirportHubForCarrier`, `AirportHubScore`, and `AirportPairHubScore` so fan-out ordering is deterministic, testable, and data-driven from the existing `airlines` hub table rather than hardcoded airport lists.

## Consequences

### Positive Impacts
- Repeated identical searches and repeated flight-status lookups no longer touch FlightClaw/FlightAware within the TTL window (5m status, 60s prompt reading, 5m legs).
- Worst-case upstream spend per user action is bounded and tunable via two env vars instead of being emergent from fan-out geometry.
- Signed-in users get their own search budget; anonymous traffic is capped separately, so the paid endpoint is no longer openly scriptable.
- Cache failures are visible as `503` + telemetry instead of being masked as successful-but-slow responses.

### Negative Impacts / Trade-offs
- Cached flight status can be up to 5 minutes stale (acceptable: the schedule itself is stable at that resolution; prices are still pulled live per search).
- A 60s prompt-reading cache means an intent correction within the same minute for byte-identical text reuses the earlier reading — acceptable because the raw prompt is part of the key.
- Sequential (not parallel) constituent fan-out trades some latency for a hard budget guarantee.
- The 4-call default can return fewer offers than a full 6-pair fan-out for exotic metro pairs; operators can raise `FLIGHTCLAW_PROMPT_BUDGET` if the provider cap allows.

### Neutral / Operational
- `API` gained an explicit `KV session.KVStore` field (wired to the Valkey store in `internal/server/server.go`); the previous type-assertion fallback is retained for tests.
- Budgets and TTLs are operational knobs; adjusting them requires no schema or API-contract change.
- Multi-date scenario endpoints are not implemented in this repository yet; the leg cache and per-prompt budget are the primitives scenario searches will reuse, so each scenario gets its own budget while shared legs stay free.

## Validation & Benchmarks

- `internal/api/flight_lookup_cache_test.go` — 5-minute status cache hit (mutated cached payload is returned), and `503` + `Retry-After: 5` when the store errors.
- `internal/api/flightclaw_v2_budget_test.go` — shared leg cache across different scenarios/prompts (zero extra provider calls), metro-first search (1 call, no fan-out), AA-hub-ordered pruning inside the 4-call budget, and search `503` when Valkey is down.
- `internal/api/ratelimit_scope_test.go` — visitor (`:ip:`) vs signed-in (`:user:`) search keys, visitor budget stricter than signed-in budget, and confirmation-PDF uploads writing no cache entries.
- `internal/llm/flights_test.go` — prompt-reading cache TTL is 60s and cache read/write failures surface as errors.
- `internal/traveldata/hubs_test.go` — carrier hub membership and `ORD→JFK` outranking `MDW→LGA` for AA.
- `tests/rateLimit.test.mjs` — `503` messaging helper (`npm run test:frontend`).

## References & Related Artifacts

- [ADR-0011](./0011-atomic-valkey-rate-limiting.md) — atomic fixed-window Valkey counters
- `internal/api/flightclaw.go` (`flightSearchBudget`, `searchLeg`, `searchConstituentAirports`)
- `internal/api/traveldata.go` (`flightStatusCacheKey`, `LookupFlight`)
- `internal/llm/flights.go` (`WithKVStore`, `ParseNaturalLanguagePrompt` reading cache around `parsePromptWithGateway`)
- `internal/traveldata/traveldata.go` (`AirportPairHubScore`)
- `src/lib/rateLimit.ts`, `tests/rateLimit.test.mjs`
