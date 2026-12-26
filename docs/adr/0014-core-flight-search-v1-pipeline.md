# [ADR-0014] Core Flight Search v1 Pipeline: Structured Parsing, Deterministic Validation & Ranking, and SSE Streaming

## Metadata
- **Status**: Proposed
- **Date**: 2026-12-25
- **Deciders**: Ogechukwu Flagg-Igbo
- **Related**: [ADR-0012](./0012-internal-llm-gateway.md) (internal LLM gateway), [ADR-0013](./0013-short-term-caches-and-search-budgets.md) (short-term Valkey caches & FlightClaw call budgets), [ADR-0006](./0006-flightaware-and-opentraveldata-flight-lookup.md) (embedded OpenTravelData airport index)

---

## Context & Problem Statement

`ParseNaturalLanguagePrompt` and `ExecuteLLMFlightSearchWithSearcher` in `internal/llm/flights.go` still carry early prototype shortcuts that break real-world search quality and hide failures:

1. **Hardcoded keyword fallback & silent defaults**: `parseNaturalLanguagePromptFallback` checks only ~25 city/airport strings. When nothing matches, it silently defaults to `JFK → LHR` (and `ExecuteLLMFlightSearchWithSearcher` defaults empty inputs to `NYC → SFO`). Missing dates silently default to one month out, returning 7 days later.
2. **Relative dates and budgets are not reliably honored**: `flightSearchSystemPrompt` does not inject the current date or user timezone, so phrases like *"next Friday"* or *"this weekend"* cannot be resolved reliably. Meanwhile, `searchReadingCacheKey` hashes only the raw prompt, which risks serving stale dates across midnight or timezones. `maxPrice` is parsed but never used to score or annotate results.
3. **No dedicated validation boundary**: LLM outputs are unmarshaled directly into `FlightSearchIntent` without verifying IATA/metro codes against the embedded airport index (`internal/traveldata/airports_index.go`), checking for past dates, or distinguishing incomplete user input from upstream LLM failures.
4. **Fixed-text explanations and leftover synthetic flight code**: `RankAndExplainWithLLM` returns templated strings and fixed follow-up questions rather than dynamic trade-off explanations grounded in the user's loyalty status and credit cards. `SearchAirlineAggregators` and `generateRealisticMockFlights` remain in `internal/llm/flights.go`.
5. **Blocking request/response UX**: Multi-stage searches (LLM parse → FlightClaw fetch → ranking → LLM explanation) block until the entire pipeline finishes, with no progressive stage updates.

## Decision Drivers

- **Honest failure semantics**: Never fabricate routes, dates, or flights. Distinguish incomplete/invalid user input (`422`), malformed upstream LLM output (`502`), and unavailable LLM/cache dependencies (`503`).
- **Separation of concerns**: Validation (Stage 2, pre-fetch on intent) and Scoring/Ranking (Stage 4, post-fetch on offers) have different inputs, invariants, and failure modes and must not be merged.
- **Deterministic math, LLM narrative**: Effective fare math (base fare + bag fees − loyalty waivers − credit card rewards) must be deterministic, reproducible, and unit-testable in Go; the LLM narrates trade-offs grounded strictly in those computed facts.
- **Reuse existing data assets**: Validate airports/cities against the already-embedded `internal/traveldata/data/airports.json.gz` (~5,500 airports, ~4,000 metro groups) and compute perks via `traveldata.ResolveFlightBenefits` and `traveldata.ResolveBookingRewards`.
- **v2 schema extensibility**: Keep the parsed `FlightSearchIntent` schema clean and additive so v2 multi-date scenario templates can embed or generalize it without breaking v1 clients.
- **Practical SSE streaming**: Support progressive updates over `POST /api/llm/flights/search` without sacrificing JSON bodies, auth/CSRF headers, or real HTTP status codes.

## Considered Options

### Failure & Validation Semantics
- **Option A (Rejected): Return `5xx` when city/airport or date matching fails.** Conflates user input gaps with server outages, pollutes error budgets/alerts, and prevents the UI from asking targeted clarification questions.
- **Option B (Chosen): Typed error contract (`422` / `502` / `503`) with a dedicated Go validator.** Incomplete/unknown user fields return `422 Unprocessable Entity` with `missingFields`, `invalidFields`, and a `clarificationQuestion`. Upstream LLM outages/timeouts return `503 Service Unavailable` (`Retry-After: 5`). Malformed/hallucinated LLM output after one bounded repair retry returns `502 Bad Gateway`.

### Ranking Architecture
- **Option A (Rejected): Score and rank inside the validation layer or delegate arithmetic to the LLM.** Violates single responsibility (validation runs pre-fetch; ranking runs post-fetch) and risks arithmetic hallucinations in bag-fee and points math.
- **Option B (Chosen): Dedicated deterministic Go ranker (`internal/llm/ranker.go`) + grounded LLM narrator.** Go computes effective prices, bag fee waivers, card rewards, budget deltas, and tags; the LLM explains trade-offs and generates contextual follow-ups from the top-N pre-scored results.

### Streaming Transport
- **Option A (Rejected): Browser-native `EventSource` directly against the search endpoint.** `EventSource` only supports `GET` (no JSON body, leaks prompts in query strings/logs), forbids custom headers, auto-reconnects on errors (risking duplicate paid LLM/FlightClaw calls), and hides HTTP status codes (`422`/`429`/`503`) behind an opaque `onerror` event.
- **Option B (Rejected for v1): Two-step async job (`POST /searches` → `GET /searches/:id/events` via `EventSource`).** Solves `EventSource` constraints but adds job-state lifecycle complexity unnecessary for v1.
- **Option C (Chosen): SSE (`text/event-stream`) over `POST /api/llm/flights/search`, consumed via `fetch()` + `ReadableStream` (`response.body.getReader()`).** Keeps `POST` JSON payloads, preserves real HTTP status codes before the stream starts, avoids accidental auto-reconnects, and remains backward-compatible with `Accept: application/json` clients.

## Decision Outcome

Adopt a five-stage Core Flight Search v1 pipeline:

### Stage 1 — Date-Aware Structured LLM Prompt Parsing
- Inject `Today is YYYY-MM-DD (Weekday) in <Timezone>` into `flightSearchSystemPrompt` so relative phrases (*"next Friday"*, *"this weekend"*) resolve accurately.
- Expand `FlightSearchIntent` and `flightSearchIntentSchema` with `carryOnBags`, `checkedBags`, `flexibleDates`, `dateMode`, `missingFields`, and optional `timezone` on `LLMSearchRequest`.
- Include the user's local calendar date (`YYYY-MM-DD`) in `searchReadingCacheKey` so relative-date parses are never served stale across midnight or timezones.
- Delete `parseNaturalLanguagePromptFallback` (the 25-string heuristic) and remove silent `JFK`/`LHR` and `+1 month / +7 days` defaults.
- Structured form requests that already specify valid `origin`, `destination`, and `departureDate` bypass LLM prompt parsing so an LLM outage does not break structured search.

### Stage 2 — Deterministic Go Validation Layer (`internal/llm/validator.go`)
- Runs before any FlightClaw or route-directory lookup.
- Validates `origin` and `destination` against `internal/traveldata` (`LookupAirportRecord`, `LookupCityGroup`, `ResolveSearchCode`), rejecting hallucinated or unknown codes.
- Enforces explicit user dates (`YYYY-MM-DD`, not in the past, `returnDate >= departureDate`) unless `flexibleDates` is explicitly requested (which v1 surfaces as a structured clarification rather than silently inventing dates).
- Validates numeric bounds (`maxPrice >= 0`, `passengers` 1–9, `carryOnBags` 0–5, `checkedBags` 0–5).
- Returns typed errors mapped in `internal/api/handlers.go`:
  - `ClarificationError` / `ValidationError` → `422 Unprocessable Entity`
  - `ErrLLMInvalidOutput` → `502 Bad Gateway`
  - `ErrLLMUnavailable` / `ErrCacheUnavailable` → `503 Service Unavailable` (`Retry-After: 5`)

### Stage 3 — Fare Fetch & Legacy Cleanup
- Fetch fares from Valkey cache / FlightClaw, falling back to `internal/traveldata` operating route directory + KAYAK deep links.
- Delete `SearchAirlineAggregators` and `generateRealisticMockFlights` so no synthetic flight offers can ever be produced.

### Stage 4 — Deterministic Loyalty- & Card-Aware Ranking (`internal/llm/ranker.go`)
- Load the signed-in user's loyalty statuses (`ListLoyaltyStatuses`) and payment cards (`ListPaymentCards`) into a `UserTravelProfile`.
- For each priced candidate, deterministically compute:
  - Bag fees for requested `checkedBags` and loyalty bag-fee waivers via `traveldata.ResolveFlightBenefits`.
  - Best payment card points/USD value via `traveldata.ResolveBookingRewards`.
  - `effectivePrice = price + netBagFee - cardRewardsValueUSD`.
  - Soft budget flags (`withinBudget`, `budgetDeltaUsd`) so near-budget flights are annotated rather than hidden behind an empty screen.
- Sort deterministically and assign grounded badges (`Best Value`, `Cheapest`, `Quickest`, `Loyalty Match`, `Under Budget` / `Over Budget`).

### Stage 5 — Grounded LLM Explanation & SSE Streaming
- Replace fixed-text `summary`, `reasoning`, and `suggestedFollowUps` in `RankAndExplainWithLLM` with a schema-enforced LLM Gateway call grounded strictly on the validated intent, top-N deterministically ranked flights, and user perks.
- **Graceful degradation**: If the Stage 5 explanation LLM call fails or times out *after* fares have already been fetched and ranked, return the ranked flights with a concise fallback note instead of failing the request with `503`.
- When the client sends `Accept: text/event-stream` on `POST /api/llm/flights/search`:
  - Run Stage 1 + Stage 2 synchronously *before* writing SSE headers so `400`/`422`/`429`/`502`/`503` return real HTTP status codes.
  - Stream typed SSE events (`stage`, `intent`, `results`, `explanation`, `done`, `error`) with `X-Accel-Buffering: no`.
  - Consume the stream in SvelteKit via `fetch()` + `response.body.getReader()` (`src/lib/flightSearchStream.ts`), rendering live stage progress and inline `422` clarification prompts.

## Consequences

### Positive Impacts
- Eliminates silent `JFK → LHR` / `+30d` mis-searches and leftover mock-flight code.
- Preserves accurate HTTP error budgets (`422` for user input, `502`/`503` for upstream failures).
- Makes loyalty/card/bag-fee ranking deterministic, transparent, and unit-testable.
- Keeps `POST /api/llm/flights/search` backward-compatible for `application/json` callers while enabling progressive SSE streaming in the UI.

### Negative Impacts / Trade-offs
- Two sequential LLM calls (Stage 1 parse + Stage 5 explain) add latency for free-text searches; SSE streaming mitigates perceived latency by delivering ranked results immediately when Stage 4 finishes.
- Strict date validation means prompts without dates now require a clarification round-trip instead of guessing a month out.

### Neutral / Operational
- Implemented as a stacked sequence of draft PRs (ADR + Parts 1–5) for incremental review.
- `FlightSearchIntent` remains additive and JSON-compatible with v2 scenario templates.

## References & Related Artifacts

- [ADR-0012](./0012-internal-llm-gateway.md) — Internal LLM Gateway
- [ADR-0013](./0013-short-term-caches-and-search-budgets.md) — Short-Term Valkey Caches and Per-Prompt FlightClaw Call Budgets
- `internal/llm/flights.go`, `internal/llm/validator.go`, `internal/llm/ranker.go`
- `internal/api/handlers.go`
- `internal/traveldata/airports_index.go`, `internal/traveldata/benefits.go`, `internal/traveldata/rewards.go`
- `src/lib/flightSearchStream.ts`, `src/routes/+page.svelte`
