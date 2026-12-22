# [ADR-0010] Normalized UTC+IANA Time Storage, Persisted Trip Grouping, and Local-Day Itinerary Timeline

## Metadata
- **Status**: Accepted
- **Date**: 2026-12-21
- **Deciders**: FlaggIgbo
- **Consulted**: —
- **Informed**: —

---

## Context & Problem Statement
`travel-app` previously stored reservations as flat rows (`bookings` and `booking_segments`) with naive local `TEXT` timestamps (`2026-12-18 19:30`), no `trips` table or `trip_id` link, and a hardcoded ~55-airport `airportToIANA` map returning static short labels (`ET`, `GMT`).

This caused three structural problems:
1. **Cross-timezone, DST, and Date-Line math broke**: Naive string comparisons miscalculated flight durations (e.g., `JFK 19:30 → LHR 07:15+1` looked like `11h45m` instead of `6h45m`), failed across International Date Line crossings (`SFO → HND`), and hid EST (`-05:00`) vs. EDT (`-04:00`) offsets.
2. **Non-airport hubs had no timezone or metro resolution**: Rail, bus, and lodging codes (`NYP`, `XPG`, `STP`, `PABT`, `TYO`, UIC/CRS/NaPTAN/GTFS IDs) lacked IATA airport entries and collided with minor airports (e.g., `STP` London St Pancras vs. St. Paul Downtown Airport).
3. **Flat bookings lacked trip continuity and conflict detection**: Multi-vendor itineraries (`bk-101` flight + `bk-108` Airbnb + `bk-104` Eurostar) could not be grouped into trips, user renames/merges/splits had nowhere to persist, and travelers had no day-by-day timeline or automated transfer/lodging conflict checks.

## Decision Drivers
- Keep Turso (libSQL / SQLite) as the sole database without requiring timezone-aware column types.
- Preserve boarding-pass local wall-clock times in the UI while enabling exact UTC ordering and duration math on the backend.
- Zero runtime external geocoding or live flight-status API calls in V1.
- Preserve manual user trip edits (renames, merges, splits) across automatic re-grouping.
- Keep booking creation non-blocking while surfacing clear severity-tiered itinerary alerts.

## Considered Options
- **Option 1 (Chosen): Persist UTC + IANA zones on write, embed offline airport/station datasets, and persist `trips` with `is_locked` + local-day timeline engine**
  - *Pros*: Exact UTC ordering/diffing in SQLite, DST-accurate local wall-clock formatting in any segment's IANA zone, zero external runtime dependencies, and durable user edits.
  - *Cons*: Requires recomputing UTC/TZ fields on booking edits and maintaining an offline station sync script (`make sync-stations`).
- **Option 2: Compute UTC and trip groupings dynamically on read**
  - *Pros*: Fewer schema columns and tables.
  - *Cons*: Cannot sort bookings by canonical UTC in SQL, cannot persist manual trip renames/merges/splits or dismissed uncovered nights, and repeats timezone resolution on every request.
- **Option 3: Runtime external geocoding / timezone APIs**
  - *Pros*: No embedded station dataset to maintain.
  - *Cons*: Adds external latency, rate limits, failure modes, and violates V1 offline non-goals.

## Decision Outcome
Chosen Option: **Option 1**, implemented across PRs #24, #25, #27, #28, #29, and #31:

1. **Dual Time Representation (Layer 1 — PRs #24, #25)**:
   - Persist `departure_utc` / `arrival_utc` (RFC3339 UTC) alongside `departure_tz` / `arrival_tz` (IANA zone strings) on `bookings` and `booking_segments` on write/edit/PDF import.
   - Format UI timestamps in each segment's IANA timezone as local wall-clock times (e.g., `6:40pm Jan 18`) with DST-accurate short abbreviations (`EST`/`EDT`/`JST`/`GMT`).
2. **Offline Location & Station Registry (Layer 1 — PRs #24, #31)**:
   - Expose `Timezone`, `Lat`, `Lon`, and `CityCode` from embedded `airports.json.gz`, and add an offline rail/bus registry (`internal/traveldata/data/stations.json.gz`, generated via `scripts/sync_stations.go`) indexing Amtrak, UIC, CRS, ERA, NaPTAN, and GTFS IDs.
   - Disambiguate collisions via `ResolveLocationForType(type, code, name)` (e.g., `train` + `STP` resolves to `LON` / `Europe/London`).
3. **Persisted Trips & Grouping Engine (Layer 2 — PR #27)**:
   - Add `trips` (`id`, `user_id`, `name`, `start_utc`, `end_utc`, `is_locked`, `covered_nights`) and `bookings.trip_id REFERENCES trips(id) ON DELETE SET NULL`.
   - Group active (`status != 'cancelled'`) bookings by inspecting `booking_segments`, matching metro-area continuity within a **7-day max gap**, and splitting at home-city return boundaries.
   - Atomic `ReplaceUnlockedTripAssignments` preserves `is_locked = 1` trips (manual renames, merges, splits).
4. **Local-Day Timeline & Non-Blocking Alerts (Layer 3 — PRs #28, #29)**:
   - Bucket UTC-sorted segments into local calendar days and emit typed alerts:
     - **Error**: Overlapping UTC transit legs, `< 45m` same-hub connection, or `< 2h` cross-hub metro transfer (with `MetroTransfer` badge, e.g., `HND → NRT`).
     - **Warning**: Lodging checkout occurring after the next outbound departure.
     - **Info**: Uncovered lodging nights (automatically excluding overnight transit nights and ignoring missing return/onward travel), with one-click `POST`/`DELETE /api/trips/:id/covered-nights` overrides.
   - Expose `Trips & Timeline` alongside `All Bookings` on `/bookings`.

## Consequences
### Positive Impacts
- Accurate duration, sorting, DST, and Date-Line handling across flights, trains, buses, and lodging.
- Automated detection of tight connections, cross-airport transfers, and uncovered nights without blocking reservation entry.
- Zero runtime third-party geocoding latency or cost.

### Negative Impacts / Trade-offs
- Rail/bus stations outside `stations.json.gz` fall back to city/token matching until added via `make sync-stations`.
- Booking updates must re-run normalization and unlocked trip re-grouping on write.

### Neutral / Operational
- `make sync-stations` (with optional `--live` OpenTravelData + Wikidata merge) refreshes `stations.json.gz` offline at build/dev time.

## Validation & Benchmarks
- `go test ./...` passes (`internal/traveldata/timezone_test.go`, `stations_index_test.go`, `internal/api/timestamps_test.go`, `internal/trips/grouping_test.go`, `timeline_test.go`).
- `npm run check` passes with 0 errors and 0 warnings.
- Playwright E2E (`e2e/oauth-and-app.spec.ts`) verifies `Trips & Timeline` grouping, `HND → NRT` metro transfer badge, and covered-night dismissal persistence.
- Desktop/mobile light/dark screenshot baselines captured in `screenshots/` via `scripts/take_screenshots.py`.

## References & Related Artifacts
- PR #24 (`feat/timezone-resolution`), PR #25 (`feat/utc-iana-persistence`), PR #31 (`feat/station-registry`), PR #27 (`feat/trip-grouping`), PR #28 (`feat/itinerary-timeline-api`), PR #29 (`feat/trips-timeline-ui`)
- [`db/schema.sql`](../../db/schema.sql), [`internal/traveldata/timezone.go`](../../internal/traveldata/timezone.go), [`internal/traveldata/stations_index.go`](../../internal/traveldata/stations_index.go), [`internal/trips/grouping.go`](../../internal/trips/grouping.go), [`internal/trips/timeline.go`](../../internal/trips/timeline.go)
