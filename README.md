# travel-app

A **Constraint-Based Trip Solver & Personal Travel OS** pairing a neuro-symbolic multi-date scenario solver (front door) with persistent, timezone-normalized multi-modal itinerary timelines (save winning scenario → manage & monitor).

**Live:** https://trip.sarl

## Overview

- **Constraint-Based Trip Solver (Flagship Front Door)**: Neuro-symbolic pipeline (`internal/llm/scenarios.go`, `POST /api/llm/scenarios/search`) that extracts multi-date, event-anchored trip constraints into a structured `ScenarioTemplate`, then deterministically resolves metro hubs/timezones, expands candidate date pairs, and deduplicates flight legs ([ADR-0015](./docs/adr/0015-constraint-based-trip-solver-pivot.md)).
- **Personal Travel OS & Trip Timelines (Second Half)**: Unified management for flights, trains, buses, hotels, and homestays with Gemini/Ollama confirmation PDF extraction, UTC+IANA normalization, conflict/tight-transfer/uncovered-night detection, FlightAware live lookups, and aircraft seat maps ([ADR-0010](./docs/adr/0010-normalized-time-trip-grouping-and-timeline.md), [ADR-0006](./docs/adr/0006-flightaware-and-opentraveldata-flight-lookup.md)).
- **Deterministic Loyalty & Card Effective-Cost Engine**: Shared scoring and protection layer (`internal/llm/ranker.go`, `internal/traveldata/`) computing `effectivePrice = baseFare + netBagFee - bestCardRewardsUSD`, alliance reciprocity, bag-fee waivers, and travel credit card protections ([ADR-0014](./docs/adr/0014-core-flight-search-v1-pipeline.md)).
- **Resilient LLM Gateway & Valkey Budgets**: One internal interface (`internal/llm/gateway.go`) fronts Gemini and Ollama with schema enforcement, timeouts, retries, provider fallback, and token/cost telemetry — backed by atomic Valkey rate limits, short-term TTL caches, and per-prompt FlightClaw call budgets ([ADR-0012](./docs/adr/0012-internal-llm-gateway.md), [ADR-0013](./docs/adr/0013-short-term-caches-and-search-budgets.md)).
- **Stack**: Go (Gin, SQLite / Turso libSQL) backend with a SvelteKit (TypeScript) frontend.
- **Hosting & Services**: Deployed on [Render](https://render.com) with [Turso](https://turso.tech) for persistent libSQL/SQLite storage, [Aiven for Valkey](https://aiven.io/valkey) for sessions, rate limits, and TTL caches, and [Axiom](https://axiom.co) for telemetry and error logging (`AXIOM_TOKEN`, optional).

## Roadmap

See [ADR-0015](./docs/adr/0015-constraint-based-trip-solver-pivot.md) for the full 3-milestone / 9-PR implementation plan and sunset scope (stubbed `/route-finder` and preview-only `Stays`/`Cars` search tabs removed):

1. **Fan-Out Scenario Execution & Streaming Solver Workspace** — Bounded-parallel leg executor (`errgroup`, `singleflight`, Valkey leg cache, FlightClaw budgets), progressive SSE matrix streaming, `AnchorEvent` feasibility, lodging costing, and cache-backed ambiguity delta re-scoring.
2. **Save-to-Trip Handoff, High-Trust Ingestion & Policy-RAG Co-Pilot** — Grounded matrix trade-off narrator, one-click save to Trip Timeline, PDF confidence scores + FlightAware cross-validation, idempotent inbound email webhook, credit-card Guide-to-Benefits RAG with citations, and background disruption recovery.
3. **Unified Travel Analytics & Production LLM Eval Harness** — YTD loyalty status progress, card-protection audit, and golden eval suite across Gemini and Ollama in CI with Axiom telemetry.

## Quick Start

```bash
# Build frontend and backend
make build

# Run backend server (http://localhost:8080)
make server

# Run frontend dev server (http://localhost:5173)
make dev
```

## Testing

```bash
go test ./...    # Backend tests
npm run check    # Frontend type check
```