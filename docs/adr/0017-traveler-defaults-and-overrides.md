# [ADR-0017] Traveler Defaults with Explicit Overrides: Economy, Domestic Carry-On, International Suitcase

## Metadata
- **Status**: Proposed
- **Date**: 2026-12-27
- **Deciders**: Travel App maintainers
- **Consulted**: Solver / flight-search pipeline owners
- **Informed**: Frontend, QA

---

## Context & Problem Statement

The AI trip advisor is meant to be usable by a traveler who types nothing but a route
and a date. Today every unstated criterion is ambiguous:

- `FlightSearchIntent.CabinClass` is defaulted to `Economy` in three places
  (`normalizeFlightSearchIntent`, `ValidateFlightSearchIntent`, and the PDF parser),
  each with its own copy of the string.
- Bag counts are plain `int`, where `0` means both "the traveler asked for no bags" and
  "the traveler said nothing". The validator cannot tell the two apart, and nothing
  distinguishes a domestic weekend hop from a two-week international trip.
- The frontend hard-coded `carryOnBags: 1, checkedBags: 0` into every search payload, so
  a traveler who never touched the baggage selector was silently recorded as having
  refused a checked bag — including on international itineraries where a suitcase is
  the norm.

The result was a product that had *implicit* defaults it could not explain, could not
record, and could not let a traveler override unambiguously.

The requirement (Case 5: "Consider others / defaults"):

1. Default one carry-on for domestic travel.
2. Default one suitcase (checked bag) for international travel.
3. Default Economy class.
4. Travelers must be able to override any default, and overrides must win.

## Decision Drivers

- **Never silently overrule a traveler.** A stated "carry-on only" must not become a
  billed suitcase; an explicit `0` is data, not an omission.
- **One source of truth.** Bag and cabin defaults belong in one deterministic,
  testable function, not scattered string literals.
- **Explainable assumptions.** The UI must be able to say "1 suitcase assumed" instead
  of presenting an assumption as a stated preference.
- **Route-aware.** Domestic vs. international must be derived from the embedded
  OpenTravelData airport registry (`Country` per airport, metro codes supported), not
  from a hard-coded airport list.
- **Honest when unknown.** If a route cannot be resolved to two countries, no
  international-only default (and therefore no invented checked-bag fee) may be
  applied.

## Considered Options

1. **Defaults in the LLM prompt.** Ask the model to fill unstated bags/cabin.
   *Pro*: no Go changes. *Con*: non-deterministic, unverifiable, and it makes the
   model invent fees-relevant constraints; the ADR-0014 pipeline deliberately moved
   parsing away from silent LLM assumptions.
2. **Defaults in the frontend.** Pre-fill the form selectors.
   *Pro*: trivial. *Con*: the API still cannot distinguish `0` from "unset" for any
   other client (mobile, CLI, scenario solver), and the defaults leak into every
   payload as if the traveler chose them.
3. **Defaults in the deterministic backend, with pointer-typed overrides.**
   *Pro*: one place, route-aware, testable, explainable via `defaultedFields`, works
   for every client. *Con*: the request payload type changes from `int` to `*int`, and
   free-form prompts need a cue-based "explicit zero" detector.

## Decision Outcome

Chosen Option: **3 — deterministic backend defaults with pointer-typed overrides.**

- `internal/traveldata/trip_defaults.go` owns the constants and the resolver:
  - `RouteScopeFor(origin, destination)` → `domestic` | `international` | `unknown`,
    using `LookupCityGroup` so both airport codes (`ORD`) and metro codes (`CHI`, `LON`)
    resolve to ISO countries.
  - `ResolveTripCriteria(origin, destination, TripPreferenceOverrides) TripCriteria`
    applies `Economy`, `1 carry-on`, and `0 checked` domestically, `1 carry-on` +
    `1 checked` internationally, and `unknown` routes fall back to the domestic
    allowance so no baggage fee is fabricated.
  - `TripPreferenceOverrides` uses `*string` / `*int`: `nil` = unstated (default
    applies), pointer to `0` = an explicit "no bags" decision that is honoured.
  - `TripCriteria.DefaultedFields` records which values were assumed.
- `internal/llm/travel_defaults.go` bridges the resolver to the search pipeline:
  - `ApplyTravelDefaults` treats positive bag counts already on the intent (parsed from
    a prompt or supplied structurally) as stated values, and fills only the gaps.
  - `promptBagOverrides` detects explicit zero-bag language in free-form prompts
    ("no checked bags", "carry-on only", "just a carry-on", "checked bags only") so a
    cue-stated choice is not upgraded to the international default.
  - `LLMSearchRequest.CarryOnBags` / `CheckedBags` become `*int`, so `null`/absent means
    "use the default" and `0` means "no bags" over HTTP.
- `PrepareFlightSearchIntent` applies the defaults **after** `ValidateFlightSearchIntent`,
  so the route is already resolved to canonical airport/metro codes and the
  domestic/international split is exact.
- `FlightSearchIntent` gains `routeScope` and `defaultedFields`; the planner UI renders
  "1 suitcase assumed" (or "Carry-on only assumed") next to the route badge and its
  baggage selector now defaults to **Automatic**, which omits the bag fields entirely.

## Consequences

### Positive Impacts
- A route + date search now produces a complete, priceable itinerary with zero form
  input, and the assumptions are visible rather than implied.
- "Carry-on only" and "no checked bags" survive on international routes; explicit `0`
  is never clobbered by the suitcase default.
- Ranking and KAYAK deep links (`cfc=` / `bfc=`) inherit the same resolved criteria, so
  the fee estimate the traveler sees matches the filter actually applied.
- Baggage and cabin defaults live in one function with table-driven tests, instead of
  duplicated literals across three packages.

### Negative Impacts / Trade-offs
- `LLMSearchRequest` bag fields are now pointers: any future structured client must
  send `0` deliberately to mean "no bags" and omit the field to accept the default.
- Free-form prompts still carry `0` for "unstated"; explicit zero relies on cue
  detection, which can miss unusual phrasings (it errs toward the default, never
  toward inventing a fee).
- International searches now price one checked bag by default, which raises the
  estimated effective price for fares without an included suitcase. This is intended
  (it is the real cost of the trip) but changes prior ranking numbers.
- A metro group spanning several countries resolves to its first airport's country;
  no such group exists in the embedded dataset today.

### Neutral / Operational
- `routeScope` and `defaultedFields` are additive JSON fields; older clients ignore them.
- Prompts already cached in Valkey keep their parsed intent (and are re-resolved with
  defaults on every request), so no cache invalidation is required.

## Validation & Benchmarks
- `internal/traveldata/trip_defaults_test.go`: route classification (airport, metro,
  cross-border, lowercase, unresolved), domestic/international allowances, overrides
  winning, explicit zero surviving the international default, unknown scope not
  inventing a checked bag.
- `internal/llm/travel_defaults_test.go`: prompt cue detection, defaults applied to
  intents, stated values preserved, request-boundary `*int` semantics, and
  `PrepareFlightSearchIntent` integration for domestic, international, and fully
  overridden searches.
- `go test ./...`, `npm run check`, and `npm run test:frontend` are green.

## References & Related Artifacts
- [ADR-0014](./0014-core-flight-search-v1-pipeline.md) — structured parsing plus
  deterministic validation/ranking; the "no silent defaults" principle this ADR refines
  (defaults are now explicit, recorded, and overridable rather than fabricated).
- [ADR-0006](./0006-flightaware-and-opentraveldata-flight-lookup.md) — the embedded
  OpenTravelData registry that supplies airport countries and metro groupings.
- `internal/traveldata/trip_defaults.go`, `internal/llm/travel_defaults.go`,
  `internal/llm/flights.go` (`PrepareFlightSearchIntent`), `src/routes/+page.svelte`.
