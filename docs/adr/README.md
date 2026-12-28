# Architecture Decision Records (ADRs)

This directory documents the significant architectural and design decisions made for **Travel App**.

## Decision Log

| Number | Date | Title | Status |
|--------|------|-------|--------|
| [0001](./0001-record-architecture-decisions.md) | 2026-11-24 | Record Architecture Decisions | Accepted |
| [0002](./0002-os-automatic-dark-mode.md) | 2026-12-01 | OS-Automatic Dark Mode via CSS Custom Properties | Accepted |
| [0003](./0003-memcached-sessions-and-users-table.md) | 2026-12-02 | Memcached Session Management, Users Table, and Bookings-Only Authentication | Superseded by [0009](./0009-aiven-valkey-sessions.md) |
| [0004](./0004-google-github-oauth-and-user-scoping.md) | 2026-12-08 | Passwordless Google & GitHub OAuth with `oauth_accounts` and User-Scoped Bookings | Accepted |
| [0005](./0005-turso-libsql-database.md) | 2026-12-08 | Turso (libSQL) as Required Cloud-Hosted SQLite Database | Accepted |
| [0006](./0006-flightaware-and-opentraveldata-flight-lookup.md) | 2026-12-08 | Free Flight & Airport Data via FlightAware Live Lookup and OpenTravelData | Accepted |
| [0007](./0007-remote-pr-preview-e2e-testing.md) | 2026-12-09 | Run CI Playwright E2E Tests Against Deployed Render PR Previews | Accepted |
| [0008](./0008-hmac-signed-cookie-sessions.md) | 2026-12-08 | HMAC-SHA256 Signed Cookie Sessions Instead of Hosted Cache or In-Memory Store | Superseded by [0009](./0009-aiven-valkey-sessions.md) |
| [0009](./0009-aiven-valkey-sessions.md) | 2026-12-16 | Aiven for Valkey as Sole Session Store | Accepted |
| [0010](./0010-normalized-time-trip-grouping-and-timeline.md) | 2026-12-21 | Normalized UTC+IANA Time Storage, Persisted Trip Grouping, and Local-Day Itinerary Timeline | Accepted |
| [0011](./0011-atomic-valkey-rate-limiting.md) | 2026-12-23 | Atomic Fixed-Window Rate Limiting via Valkey Lua Counters | Accepted |
| [0012](./0012-internal-llm-gateway.md) | 2026-12-25 | Internal LLM Gateway for Schema-Enforced, Retried, Metered Provider Calls | Accepted |
| [0013](./0013-short-term-caches-and-search-budgets.md) | 2026-12-25 | Short-Term Valkey Caches and Per-Prompt FlightClaw Call Budgets | Accepted |
| [0014](./0014-core-flight-search-v1-pipeline.md) | 2026-12-25 | Core Flight Search v1 Pipeline: Structured Parsing, Deterministic Validation & Ranking, and SSE Streaming | Proposed |
| [0015](./0015-constraint-based-trip-solver-pivot.md) | 2026-12-27 | Pivot to Constraint-Based Trip Solver & Personal Travel OS: Unified Solve-to-Manage Architecture and Feature Sunset | Accepted |
| [0016](./0016-addresses-and-stays-to-concrete-legs.md) | 2026-12-27 | Turning Addresses and Stays into Concrete Door-to-Door Legs (Nominatim + OpenTravelData + xotelo, priced-or-unpriced) | Proposed |
| [0017](./0017-traveler-defaults-and-overrides.md) | 2026-12-27 | Traveler Defaults with Explicit Overrides: Economy, Domestic Carry-On, International Suitcase | Proposed |

## ADR Lifecycle

- **Proposed**: Under discussion, not yet decided.
- **Accepted**: Decision made and ready to implement or in effect.
- **Rejected**: Discussed but decided against.
- **Superseded**: Replaced by a subsequent ADR (link the superseding ADR).
- **Deprecated**: No longer applicable or active.

## Creating a New ADR

1. Copy [`template.md`](./template.md) to `XXXX-<title-in-kebab-case>.md`.
2. Fill out the sections succinctly with context, options, decision, and consequences.
3. Add an entry to the table above.
