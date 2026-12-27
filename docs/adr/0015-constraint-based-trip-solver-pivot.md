# [ADR-0015] Pivot to Constraint-Based Trip Solver & Personal Travel OS: Unified Solve-to-Manage Architecture and Feature Sunset

## Metadata
- **Status**: Accepted
- **Date**: 2026-12-27
- **Deciders**: Ogechukwu Flagg-Igbo
- **Related**: [ADR-0006](./0006-flightaware-and-opentraveldata-flight-lookup.md) (FlightAware live lookup & OpenTravelData), [ADR-0010](./0010-normalized-time-trip-grouping-and-timeline.md) (UTC+IANA time normalization & itinerary timeline), [ADR-0012](./0012-internal-llm-gateway.md) (internal LLM gateway), [ADR-0013](./0013-short-term-caches-and-search-budgets.md) (short-term Valkey caches & FlightClaw call budgets), [ADR-0014](./0014-core-flight-search-v1-pipeline.md) (Core Flight Search v1 pipeline & deterministic ranking)

---

## Context & Problem Statement

Leading **Travel App** (`trip.sarl`) with generic single-query natural-language flight search (`POST /api/llm/flights/search`), preview-only `Stays` / `Cars` search tabs, and a stubbed conversational Route Finder (`src/routes/route-finder/+page.svelte`) overlaps directly with commodity Claude searches paired with Kayak or Google Flights.

At the same time, the repository already contains three genuinely differentiated engines that standard AI chat + OTA search cannot reliably replicate:

1. **Neuro-symbolic multi-date scenario parsing & deterministic expansion** (`internal/llm/scenarios.go`, `internal/api/scenarios.go`) — converts messy, loop-style, event-anchored prompts into structured `ScenarioTemplate` specs, validates metro hubs and IANA timezones against OpenTravelData, expands bounded candidate trips, and deduplicates flight legs (`UniqueFlightLegs`).
2. **Deterministic loyalty- & card-aware effective-cost ranking** (`internal/llm/ranker.go`, `internal/traveldata/benefits.go`, `internal/traveldata/rewards.go`) — computes `effectivePrice = baseFare + netBagFee - bestCardRewardsUSD` across saved alliance statuses, bag-fee waivers, and travel credit cards without delegating arithmetic to an LLM.
3. **Timezone-normalized multi-modal trip timelines & PDF ingestion** (`internal/trips/grouping.go`, `internal/trips/timeline.go`, `internal/llm/confirmation_pdf.go`) — ingests confirmation PDFs via Gemini/Ollama, normalizes legs to UTC+IANA, and detects overlapping transit, tight same-hub (`<45m`) or cross-airport metro transfers (`<2h`), checkout conflicts, and uncovered nights.

Rather than choosing *only* pre-booking solving or *only* post-booking management, the strongest product is the **unified solve-to-manage loop**: solve complex, event-anchored trips upfront, save the winning scenario into a persistent Travel OS timeline, and continuously verify/protect that itinerary through departure.

## Decision Drivers

- **Clear differentiation beyond AI-wrapped OTA search**: Pair combinatorial multi-date solving (which Kayak cannot express) with persistent wallet- and schedule-aware trip management (which stateless chat cannot maintain).
- **Strict neuro-symbolic separation**: Use LLMs for fuzzy extraction, ambiguity detection, grounded trade-off narration, and cited policy retrieval. Keep calendar/timezone math, feasibility checks, concurrency, budgets, and effective-cost scoring deterministic in Go.
- **Hard upstream budget compliance**: Stay strictly inside [ADR-0013](./0013-short-term-caches-and-search-budgets.md)—5-minute Valkey caches, per-prompt FlightClaw call budgets, and fail-closed `503` handling when Valkey is unavailable.
- **Zero dead weight**: Sunset stubbed and preview-only UI surfaces immediately so every route contributes to the solve-to-manage loop.
- **High-leverage engineering growth**: Practice Go bounded concurrency (`errgroup`, `singleflight`), progressive SSE state machines, idempotent webhooks, grounded RAG with mandatory citations, and automated LLM evals.

## Considered Options

- **Option A (Rejected): Keep generic NL flight search, `Stays`/`Cars` preview tabs, and stubbed `/route-finder`.**
  - *Cons*: Direct parity fight with Claude + Kayak; preview-only tabs and static Q&A dilute product trust.
- **Option B (Rejected as standalone): Standalone "True-Cost" flight & points optimizer.**
  - *Cons*: Dominated by brittle fare-class and airline earning-chart maintenance. Kept embedded as the shared scoring/protection module (`internal/llm/ranker.go`, `internal/traveldata/benefits.go`, `internal/traveldata/rewards.go`).
- **Option C (Chosen): Unified Pivot 2 (flagship Constraint-Based Trip Solver) + Pivot 1 (Personal Travel OS second half), sunsetting everything outside that loop.**
  - *Pros*: Connects existing `scenarios.go`, `ranker.go`, `confirmation_pdf.go`, `flightaware.go`, and `trips/` into a cohesive end-to-end lifecycle (*solve → save → monitor → recover*).

## Decision Outcome

Chosen Option: **Option C — Constraint-Based Trip Solver & Personal Travel OS**.

### Core Architecture

#### 1. Flagship Front Door — Constraint-Based Trip Solver (Pivot 2)
- **Constraint Extraction (LLM, 60s Valkey cache)**: Parse messy, multi-date, event-anchored prompts into a schema-enforced `ScenarioTemplate` with explicit `ScenarioAmbiguity` entries.
- **Deterministic Validation & Expansion (Go)**: Validate hubs/IANA timezones via `internal/traveldata`, expand calendar dates within `DefaultMaxScenarios`/`HardMaxScenarios`, resolve `AnchorEvent` timestamps in destination local time, and deduplicate queries into `UniqueFlightLegs`.
- **Bounded-Parallel Leg Execution & Progressive SSE (Go)**: Execute `UniqueFlightLegs` via `errgroup` + semaphore + `singleflight` backed by the 5-minute Valkey leg cache and per-prompt FlightClaw budgets ([ADR-0013](./0013-short-term-caches-and-search-budgets.md)), streaming per-leg progress and partial failures over SSE.
- **Door-to-Door Feasibility & Effective-Cost Matrix (Go)**: Evaluate each candidate against `AnchorEvent` windows across timezones, add lodging nights, and score flights via `RankFlights` (loyalty waivers + best saved credit card rewards).
- **Cache-Backed Ambiguity Delta Re-Scoring**: Surface clickable assumption chips so users can refine return-carrier rules, nightly lodging rates, or buffers and re-rank cached legs with zero additional FlightClaw calls.

#### 2. Second Half — Personal Travel OS & Post-Booking Co-Pilot (Pivot 1)
- **Save Winning Scenario → Trip Timeline**: One-click handoff persists winning scenario legs into Trips/Bookings ([ADR-0010](./0010-normalized-time-trip-grouping-and-timeline.md)) with UTC+IANA normalization, conflict/transfer/uncovered-night detection, seat maps, and card protections.
- **High-Trust Confirmation Ingestion**: Expand Gemini/Ollama PDF parsing (`internal/llm/confirmation_pdf.go`) and add an idempotent inbound email webhook with field-level confidence scores and deterministic FlightAware/OpenTravelData cross-validation.
- **Background Disruption Monitor**: Poll FlightAware (`internal/traveldata/flightaware.go`) respecting the 5-minute Valkey cache to persist live schedule/delay alerts against active bookings.
- **Cited Policy-RAG Recovery Co-Pilot**: Index real credit-card Guide-to-Benefits and airline delay rules with mandatory clause citations, then run a tool-calling recovery agent that pairs coverage checklists with contextual FlightClaw replacement searches ranked via `RankFlights`.

#### 3. Sunset Scope (Executed Immediately)
- **Deleted `/route-finder`** (`src/routes/route-finder/+page.svelte`) along with all navigation, footer, mobile bottom-tab, E2E test, and screenshot script references.
- **Removed preview-only `Stays` and `Cars` search tabs** from `src/routes/+page.svelte` (multi-modal hotel, Airbnb, and homestay reservations remain supported inside `/bookings`).
- **Repositioned `POST /api/llm/flights/search`** as an internal single-leg and gap/disruption recovery primitive rather than the app's headline "AI Kayak" identity.
- **Kept loyalty/card math embedded** (`benefits.go`, `rewards.go`, `ranker.go`) as shared infrastructure across both solver scoring and post-booking protection audits.

---

## Implementation Roadmap (3 Milestones, 9 Clean Shippable PRs)

### Milestone 1 — Fan-Out Scenario Execution & Streaming Solver Workspace (Pivot 2 Core)
- **PR 1.1** — `feat(scenarios): bounded-parallel leg executor with singleflight, Valkey leg cache, and per-prompt FlightClaw budget`
  - Add `internal/llm/scenario_executor.go` (`errgroup`, bounded semaphore, `singleflight`, partial-failure preservation).
  - Reuse shared leg caching and call budgeting in `internal/api/flightclaw.go`; wire into `internal/api/scenarios.go`.
- **PR 1.2** — `feat(scenarios): progressive SSE streaming for leg progress, partial failures, and scenario matrix assembly`
  - Extend `streamScenarioSearchExpansion` in `internal/api/scenarios.go` with typed events (`stage`, `leg_progress`, `leg_result`, `leg_error`, `matrix`, `done`) preserving real HTTP error codes (`422`/`429`/`502`/`503`) before streaming.
  - Add `src/lib/scenarioSearchStream.ts` (`fetch()` + `ReadableStream`) and contract tests.
- **PR 1.3** — `feat(scenarios): deterministic AnchorEvent feasibility, lodging costing, cache-backed ambiguity delta re-scoring, & solver UI on /`
  - Add `internal/llm/scenario_feasibility.go` (cross-timezone buffer checks + flight+lodging total cost).
  - Add `POST /api/llm/scenarios/refine` for zero-FlightClaw-call delta re-scoring against cached legs.
  - Promote the streaming scenario matrix and assumption chips to `src/routes/+page.svelte` with Playwright E2E coverage.
  - Keep the existing bookable flight cards as the expandable detail view inside each scenario matrix cell (Save to Trip and FlightClaw checkout still start from a real offer; prices are never retold in LLM prose).
  - Remove results-view controls that don't fit the solver:
    - Delete filters with no data behind them: the amenities checkboxes (`Free Wi-Fi`, `Carry-on included`, `Free Cancellation`) and the `trackPricesEnabled` toggle.
    - Remove the standalone sidebar filters (stops, max price, airline, departure window). Users state these in the prompt instead (e.g. "nonstop only, under $600, Delta"), which patches the `ScenarioTemplate` and triggers a cache-backed ambiguity re-score via `POST /api/llm/scenarios/refine`.
    - Replace the single-list `best / price / duration` sort with scenario-level ranking by effective cost after loyalty and card perks (plus lodging), shown alongside feasibility.

### Milestone 2 — Save-to-Trip Handoff, High-Trust Ingestion & Policy-RAG Co-Pilot (Pivot 1 Second Half)
- **PR 2.1** — `feat(trips): grounded LLM matrix trade-off narrator & one-click save winning scenario to Trip Timeline`
  - Add `internal/llm/scenario_explain.go` (schema-enforced gateway call grounded strictly in computed metrics with graceful fallback).
  - Bridge winning scenario legs into `internal/api/trips.go` and Bookings.
- **PR 2.2** — `feat(ingestion): confirmation PDF confidence scores, FlightAware cross-validation, & inbound email webhook with idempotency`
  - Extend `internal/llm/confirmation_pdf.go` with field confidence scores and FlightAware/OpenTravelData cross-checks.
  - Add `POST /api/webhooks/inbound-email` with signature verification and idempotency on message ID + `(user_id, confirmation_code, departure_utc)`.
  - Add a review-diff UI for low-confidence fields.
- **PR 2.3** — `feat(rag): credit-card Guide-to-Benefits & airline policy chunk store with mandatory clause citations`
  - Add `internal/rag/` backed by SQLite/Turso FTS5 + embeddings for Chase/Amex/Capital One benefit guides and airline delay rules with mandatory section/page citations.
- **PR 2.4** — `feat(copilot): background FlightAware disruption watcher & cited recovery agent with contextual FlightClaw rebooking`
  - Add `internal/trips/monitor.go` respecting the 5-minute Valkey cache and persisting live disruption alerts.
  - Add `POST /api/trips/:id/copilot/recover` combining Policy RAG citations with `RankFlights` + FlightClaw replacement searches, surfaced in a recovery drawer UI.

### Milestone 3 — Unified Travel Analytics & Production LLM Eval Harness
- **PR 3.1** — `feat(analytics): YTD loyalty status progress & card-protection audit across booked trips`
  - Add `internal/api/analytics.go` and profile/bookings widgets tracking YTD Tier Points/Qualifying Points and flagging bookings paid with cards lacking trip-delay coverage.
- **PR 3.2** — `test(evals): golden eval harness for scenario parsing, PDF extraction, and Policy-RAG citations across Gemini and Ollama`
  - Add `internal/llm/evals/` covering adversarial scenario prompts, messy confirmation PDFs/emails, and policy Q&As measuring schema validity, hub/date accuracy, field-extraction F1, citation precision, hallucination rate, p95 latency, and token cost in CI with Axiom reporting.

---

## Consequences

### Positive Impacts
- Cohesive, defensible end-to-end story (*solve complex trips → save → manage & monitor → recover*) that neither Kayak nor stateless Claude chat provides.
- Reuses all existing high-value backend systems (`scenarios.go`, `ranker.go`, `gateway.go`, `confirmation_pdf.go`, `flightaware.go`, Valkey caches/budgets, and `trips/` timelines).
- Immediately eliminates stubbed `/route-finder` and preview-only `Stays`/`Cars` UI clutter.
- Builds high-signal senior engineering skills across Go concurrency, SSE streaming, idempotent ingestion, grounded RAG, and automated LLM evals.

### Negative Impacts / Trade-offs
- Maintaining both pre-booking solving and post-booking monitoring increases scope; strict milestone phasing keeps Milestone 1 shippable independently before Milestone 2 begins.
- Multi-leg fan-out and periodic FlightAware monitoring demand disciplined Valkey caching and call-budget enforcement.
- Policy RAG requires curating and versioning real credit-card Guide-to-Benefits and airline policy PDFs.

### Neutral / Operational
- Navigation simplifies to three top-level destinations: `/` (Trip Solver & Flights), `/bookings` (Trips & Timelines), and `/profile` (Loyalty & Cards).
- `POST /api/llm/flights/search` stays active as a fast single-leg and disruption-recovery primitive.

## Validation & Benchmarks
- **Immediate sunset checks**: `npm run check`, `npm run build`, `go test ./...`, and zero remaining `route-finder` references in `src/`, `e2e/`, `tests/`, and `scripts/`.
- **Milestone 1**: Deduplication/coalescing tests (`singleflight`), budget pruning tests, cross-timezone `AnchorEvent` feasibility tests, zero-FlightClaw-call delta re-scoring tests, and Playwright E2E coverage.
- **Milestone 2**: Webhook idempotency tests, PDF cross-validation accuracy checks, and mandatory Policy-RAG citation assertions.
- **Milestone 3**: Golden eval metrics (schema validity, hub/date match, extraction F1, citation precision, p95 latency, token cost) tracked across Gemini and Ollama in CI/Axiom.

## References & Related Artifacts
- [ADR-0006](./0006-flightaware-and-opentraveldata-flight-lookup.md) — FlightAware live lookup & OpenTravelData
- [ADR-0010](./0010-normalized-time-trip-grouping-and-timeline.md) — UTC+IANA trip grouping and itinerary timeline
- [ADR-0012](./0012-internal-llm-gateway.md) — Internal LLM Gateway
- [ADR-0013](./0013-short-term-caches-and-search-budgets.md) — Short-term Valkey caches and FlightClaw call budgets
- [ADR-0014](./0014-core-flight-search-v1-pipeline.md) — Core Flight Search v1 pipeline & deterministic ranking
- `internal/llm/scenarios.go`, `internal/api/scenarios.go`, `internal/llm/ranker.go`
- `internal/llm/confirmation_pdf.go`, `internal/traveldata/flightaware.go`
- `internal/trips/grouping.go`, `internal/trips/timeline.go`
- `src/routes/+page.svelte`, `src/routes/+layout.svelte`, `src/routes/bookings/+page.svelte`
