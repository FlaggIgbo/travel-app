# [ADR-0006] Free Flight & Airport Data via FlightAware Live Lookup and OpenTravelData

## Metadata
- **Status**: Accepted
- **Date**: 2026-12-08
- **Deciders**: Travel App Maintainers
- **Consulted**: —
- **Informed**: Engineering Team

---

## Context & Problem Statement
When users add or edit flight bookings in `/bookings`, entering a flight code (e.g., `DL112`) and date should autofill the airline, origin/destination airports and cities, departure/arrival times, timezones, and aircraft type. Additionally, searching or resolving metropolitan city codes (e.g., `CHI` -> `ORD`, `MDW`; `NYC` -> `JFK`, `LGA`, `EWR`) requires accurate airport-to-city mappings.

Commercial aviation APIs (Amadeus, AviationStack, FlightAware AeroAPI) require paid plans or strict free-tier quotas for schedule and aircraft metadata. We needed a zero-cost, resilient approach using open/free data sources.

## Decision Drivers
- **Zero API cost**: No paid subscriptions or API key billing for flight lookup or airport/city reference data.
- **Date-aware accuracy**: Flight numbers can operate different legs or schedules on different dates; lookup should respect the requested `YYYY-MM-DD` date.
- **High availability & offline resilience**: Bookings autofill must still return sensible defaults even if external HTTP requests fail or are blocked in offline/test environments.
- **Fast response**: External lookups must be strictly time-bounded so the UI remains responsive.

## Considered Options
- **Option 1: Paid Flight API (AeroAPI / AviationStack)** — Clean JSON APIs, but incurs per-request cost and requires managing external API secrets/quotas.
- **Option 2: Static local stubs only** — Free and fast, but cannot provide real-world flight schedules, aircraft types, or live route changes.
- **Option 3: Embedded OpenTravelData / OpenFlights + FlightAware public schedule lookup with local fallback** — Combines curated open datasets for airports/airlines/city codes with live FlightAware `trackpollBootstrap` schedule parsing and a deterministic local fallback.

## Decision Outcome
Chosen Option: **Option 3**, implemented across `internal/traveldata` and `internal/api/traveldata.go`:
1. **OpenTravelData / OpenFlights Reference Data (`internal/traveldata/traveldata.go`):**
   - Embeds curated airport metadata (`Airport`: code, name, city, cityCode, country), airline metadata (`Airline`: code, name, hubs, targets), and metropolitan `cityAirports` mappings (`CHI`, `NYC`, `LON`, `TYO`, `PAR`, `WAS`, etc.) derived from OpenTravelData (`optd_por_public`, `optd_airlines`) and OpenFlights.
   - Exposed via `GET /api/airports/city/:code` (`API.CityAirports`).
2. **FlightAware Live Schedule Parsing (`internal/traveldata/flightaware.go`):**
   - Translates IATA carrier codes to ICAO (`iataToICAO`, e.g., `DL` -> `DAL`) and fetches `https://www.flightaware.com/live/flight/<ICAO><number>` with a 5-second `http.Client` timeout.
   - Extracts `var trackpollBootstrap = {...}` JSON from the HTML to read scheduled/actual legs, origin/destination airports, timezones, and aircraft types.
3. **Date-Aware 3-Tier Resolution (`LookupFlightWithDate`, exposed via `GET /api/flights/lookup?code=...&date=...`):**
   - Tier 1: FlightAware leg matching the requested `YYYY-MM-DD` date (`"FlightAware"`).
   - Tier 2: FlightAware tomorrow schedule shifted to the requested date (`"FlightAware (tomorrow schedule)"`).
   - Tier 3: Deterministic local stub fallback (`LookupFlight`) using OpenTravelData hubs/targets.

## Consequences
### Positive Impacts
- Zero-cost flight schedule, aircraft type, timezone, and city-airport resolution.
- Resilient to network outages, rate limits, or offline tests thanks to the 5s timeout and deterministic fallback.
- Supports date-aware autofill in the bookings UI (`datetime-local` inputs).

### Negative Impacts / Trade-offs
- FlightAware HTML `trackpollBootstrap` scraping is coupled to FlightAware's page structure and could break if FlightAware changes its markup or blocks requests (mitigated by Tier 3 fallback).
- Embedded OpenTravelData maps cover major airports/airlines/cities and require periodic manual updates for new routes or airports.

### Neutral / Operational
- FlightAware fetcher is abstracted behind `flightAwareFetcher` for hermetic unit testing without live network calls.

## Validation & Benchmarks
- `go test -v ./internal/traveldata ./internal/api` tests `LookupFlightWithDate` (exact date match, tomorrow-schedule fallback, and local stub fallback), `parseFlightAwareBootstrap`, and `ResolveCityAirports`.

## References & Related Artifacts
- [`internal/traveldata/traveldata.go`](../../internal/traveldata/traveldata.go)
- [`internal/traveldata/flightaware.go`](../../internal/traveldata/flightaware.go)
- [`internal/traveldata/traveldata_test.go`](../../internal/traveldata/traveldata_test.go)
- [`internal/api/traveldata.go`](../../internal/api/traveldata.go)
- [`src/routes/bookings/+page.svelte`](../../src/routes/bookings/+page.svelte)
