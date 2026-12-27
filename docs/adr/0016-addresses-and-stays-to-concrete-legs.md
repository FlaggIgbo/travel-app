# [ADR-0016] Turning Addresses and Stays into Concrete Door-to-Door Legs

## Metadata
- **Status**: Proposed
- **Date**: 2026-12-27
- **Deciders**: Ogechukwu Flagg-Igbo
- **Related**: [ADR-0015](./0015-constraint-based-trip-solver-pivot.md) (constraint-based trip solver pivot, PR 1.3 feasibility/lodging costing), [ADR-0006](./0006-flightaware-and-opentraveldata-flight-lookup.md) (OpenTravelData airport registry), [ADR-0013](./0013-short-term-caches-and-search-budgets.md) (caches & upstream budgets), [ADR-0014](./0014-core-flight-search-v1-pipeline.md) (flight search pipeline)

---

## Context & Problem Statement

`FlightSearchIntent` only accepts 3-letter airport/metro codes. The solver can therefore
express *"CHI → NYC, late evening"* but not the trip a traveler actually describes:

1. `5137 S Ellis Ave, Chicago` → CHI airport (ground)
2. CHI → NYC airport on American Airlines, late evening Dec *i-1* (flight)
3. NYC airport → `The Delmar, 41-21 28th St, Long Island City` (ground; is a hotel cost due?)
4. The Delmar → `53 W 21st St, 5th Floor`, arriving before 3:00pm EST Dec *i* (ground)
5. Meeting 3:00pm–5:00pm EST Dec *i*
6. `53 W 21st St` → best viable NYC airport after 5:00pm (ground)
7. NYC airport → CHI airport → `5137 S Ellis Ave` (flight + ground)

Three capabilities are missing:

- **Address → airport choice**: which of ORD/MDW (or JFK/LGA/EWR) actually serves a street address, and how long the first mile takes.
- **Place verification**: is "The Delmar" a hotel, an apartment building, or a private home? Today the parser guesses `kindHint: "unknown"` and the UI carries an ambiguity chip.
- **Ground timing/cost**: a ground hop currently has no duration, no price, and no link to price it.

FlightClaw remains the only *flight* source. Ground routing/cost and lodging rates need
other providers, or explicit "unpriced" links until they exist.

## Decision Drivers

- **Never invent a price.** A fabricated nightly rate or rideshare fare silently corrupts
  every effective-cost ranking downstream, and the product promise is deterministic,
  auditable math.
- **Keep the neuro-symbolic split.** LLMs copy addresses and name places; Go geocodes,
  measures, and sequences.
- **Lodging is opt-in.** The default must be "no hotel cost assumed"; a stay is priced only
  when the traveler names one.
- **Don't ask the traveler what a computer can look up.** Whether an address is a hotel is a
  map-data question, not a user question.
- **Honest degradation.** Missing geocoder, failed geocode, unavailable rate provider must
  each produce a labelled, actionable leg — never a dropped leg and never a guess.
- **Stay inside upstream usage policies** ([ADR-0013](./0013-short-term-caches-and-search-budgets.md)):
  cache every lookup, coalesce concurrent lookups, respect 1 req/s.

## Considered Options

- **Option A (Rejected): Extend `FlightSearchIntent` with address fields and let the LLM
  emit airports per address.** Ambiguity in the prompt becomes wrong airports, and there is
  no way to distinguish "the parser guessed MDW" from "the traveler asked for Midway".
- **Option B (Rejected): Google Places / Mapbox / paid geocoder as the default.**
  Excellent data, but requires a billing key in every environment, blocks local dev and
  tests, and locks address resolution behind a vendor before the format is settled.
- **Option C (Chosen): Deterministic leg planning on top of OpenStreetMap/Nominatim +
  OpenTravelData + xotelo, with priced-or-unpriced legs and deep links.**
  - Nominatim yields coordinates *and* OSM tags (`class`/`type`), which is exactly the
    "what is this place?" answer, free and self-hostable.
  - `internal/traveldata` already embeds 5k+ airports with coordinates; nearest-airport
    ranking needs no new dataset.
  - Ground distance/duration is pure geometry + documented speed profiles: reproducible,
    testable, no API.
  - xotelo supplies hotel rate observations; when it is unavailable we emit an unpriced
    stay with a booking link rather than a number.

## Decision Outcome

Chosen Option: **Option C**, implemented as three small packages plus a planner:

### `internal/places` — addresses, airports, ground transfers
- `NominatimClient` (OSM): `/search` + `/reverse`, mandatory identifying `User-Agent`,
  1.1 s minimum request gap, 24 h TTL cache, `singleflight`-style coalescing so a fan-out
  over 8 scenarios geocodes each address once.
- `pickBestPlace` prefers building/amenity hits over administrative boundaries and rewards a
  house-number match, so `5137 S Ellis Ave` cannot collapse to "Chicago".
- `Place.LodgingKind()` maps OSM tags to `hotel | apartment | home | unknown`.
- `NearestAirports` ranks the embedded OpenTravelData airports by great-circle distance,
  **restricted to the metro the request named**; a far-but-correct airport beats a
  nearby airport in the wrong city.
- `EstimateGroundTransfers` returns deterministic duration/distance per mode
  (rideshare/transit/drive/walk/rail) with documented detour factors and average speeds.
  Cost is `nil` + `PricingStatus: "unpriced"` + a Google Maps directions link unless a fare
  provider exists or the caller opts into clearly-labelled heuristics
  (`LEG_HEURISTIC_GROUND_COSTS=true`).
- `AirportBuffers` centralises curb/buffer assumptions (30 min deplaning domestic, 60 intl;
  90/150 min pre-departure) used for feasibility math.

### `internal/stays` — lodging spans
- `Provider` interface + `XoteloClient` (`/api/search` → hotel key, `/api/rates` → rates).
- Responses are treated as untrusted: money-shaped values are collected by walking the
  JSON, split into nightly vs stay-total buckets, and reduced with a median. A schema
  change degrades to `unpriced`, never to a wrong number.
- `STAYS_RATES_DISABLED=true` removes the provider entirely; every stay then renders
  unpriced with a booking link.

### `internal/llm/scenario_legs.go` — the planner
- `LegPlanner.Plan` emits the chronological chain
  `ground → flight → ground → [ground] → anchor → ground → flight → ground`
  (the bracketed ground leg exists only when a stay is named) plus `Stays` as *spans*
  rather than point-in-time legs.
- Flight legs reference their `FlightSearchIntent` and stay `unpriced`
  (`flight_offers_not_searched`): prices come from real offers, never from prose
  (see [ADR-0015](./0015-constraint-based-trip-solver-pivot.md)).
- Anchored legs carry windows: the "arrive before 3:00pm" leg gets
  `LatestISO = anchor_start` and `RecommendedStartISO = anchor_start − ground duration`;
  the return ground leg gets `EarliestISO = anchor_end`; flight-dependent legs carry a
  named anchor (`flight_departure`/`flight_arrival`) plus buffer and are re-timed when an
  offer is picked.
- Multi-airport ground legs keep per-airport `GroundAlternatives` so door-to-door cost can
  be evaluated per candidate offer instead of committing to one airport early.
- Opt-in via `POST /api/llm/scenarios/search` `includeLegPlans: true`. Planning is
  enrichment: a failing candidate is counted in `legPlanning` (`ok|partial|failed`) rather
  than failing the solve.

### Lodging default rule
`collectScenarioAssumptions` now always emits an explicit assumption when no stay is
named — *"No lodging cost assumed: the request named no place to stay."* — and the prompt
schema instructs the LLM `lodging.mentioned = false` unless a place is named. No hotel
cost, no hotel ambiguity chip, no "is this a hotel?" question for an address the traveler
knows.

## Consequences

### Positive Impacts
- The solver can finally express and time the trip the traveler described, including "arrive
  before the meeting" and "leave after it".
- Every number in a leg is either provider-sourced (`priced`), geometry-derived (`duration`,
  `distance`), explicitly heuristic, or explicitly `unpriced` with a link.
- Address resolution, airport proximity and lodging classification are testable offline
  (`httptest` fixtures + stubbed geocoder/rate provider); `go test ./...` needs no network.
- Unlocks per-offer door-to-door ranking: `GroundAlternatives` + buffers make
  "JFK vs LGA vs EWR" and "ORD vs MDW" a deterministic comparison.

### Negative Impacts / Trade-offs
- Nominatim's public instance forbids production bulk use, so production defaults to
  geocoder-off unless `NOMINATIM_BASE_URL` points at a self-hosted instance. Unresolved
  addresses still produce legs, but without a ground estimate.
- Ground duration uses average speeds, not live traffic. Peak-hour travel will be
  underestimated; a routing provider (OSRM/Valhalla) is the follow-up.
- xotelo's response shape is treated as provisional; the tolerant parser is validated by
  fixtures and covered by an explicit "degrade to unpriced" test.
- Leg planning adds an opt-in network hop to the scenario endpoint; it is not on the
  default path.

### Neutral / Operational
- New env: `NOMINATIM_BASE_URL`, `NOMINATIM_USER_AGENT`, `PLACES_GEOCODER_ENABLED`,
  `XOTELO_BASE_URL`, `XOTELO_API_KEY`, `STAYS_RATES_DISABLED`,
  `LEG_HEURISTIC_GROUND_COSTS` (all documented in `.env.example`).
- No route, schema or rate-limit changes: the feature rides on the existing
  `POST /api/llm/scenarios/search` payload and rate limiter.
- UI work (leg timeline in the scenario matrix, unpriced chips, assumption chips) is the
  next PR; this ADR covers the deterministic data model and providers.

## Validation & Benchmarks
- `go test ./internal/places ./internal/stays ./internal/llm`:
  - house-number disambiguation over boundary hits; cache/coalescing hit counts;
  - metro-restricted airport ranking and far-but-correct fallback;
  - deterministic ground estimates, unpriced-by-default, heuristic labelling, directions links;
  - median nightly pricing, stay-total normalisation, "no rates → unpriced with link",
  - leg chain kind order, anchor-window math (`LatestISO`, `RecommendedStartISO`),
  - no lodging named → 7 legs, no stay span, explicit assumption,
  - geocode failure → legs retained with `unpriced`/`address_not_geocoded`,
  - `includeLegPlans` off → response shape unchanged.
- Manual: run the ADR-0015 benchmark prompt with `includeLegPlans: true` and confirm the
  8-leg chain for a named stay.

## References & Related Artifacts
- `internal/places/{places,nominatim,airports,ground}.go`
- `internal/stays/xotelo.go`
- `internal/llm/scenario_legs.go`, `internal/llm/scenarios.go`
- `internal/traveldata/airports_index.go` (`AllAirports`, `AirportMetroCode`)
- Nominatim usage policy — https://operations.osmfoundation.org/policies/nominatim/
- OpenStreetMap tagging for accommodation — https://wiki.openstreetmap.org/wiki/Key:tourism
- xotelo hotel price data — https://xotelo.com/
