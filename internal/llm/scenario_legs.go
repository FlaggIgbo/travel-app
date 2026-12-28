package llm

import (
	"context"
	"fmt"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"travel-app/internal/places"
	"travel-app/internal/stays"
	"travel-app/internal/traveldata"
)

// LegKind classifies a concrete, door-to-door itinerary leg.
type LegKind string

const (
	LegKindGround LegKind = "ground"
	LegKindFlight LegKind = "flight"
	LegKindStay   LegKind = "stay"
	LegKindAnchor LegKind = "anchor"
)

// Leg pricing status values.
const (
	LegPricingPriced              = "priced"
	LegPricingHeuristic           = "heuristic_estimate"
	LegPricingUnpriced            = "unpriced"
	LegPricingNotApplicable       = "not_applicable"
	legPlanVersion                = "leg-plan-v1"
	legUnpricedFlightsNotSearched = "flight_offers_not_searched"
	legUnpricedAddressNotResolved = "address_not_geocoded"
	legUnpricedNoFareSource       = "no_ground_fare_source"
)

// LegEndpoint is one end of a concrete leg, plus what we actually learned about it.
//
// ResolvedClass/ResolvedType/LodgingKind answer "what is this named place?" without
// asking the traveler to classify their own address as a hotel.
type LegEndpoint struct {
	Label            string        `json:"label"`
	Kind             string        `json:"kind"` // "address" | "place" | "airport" | "lodging" | "event"
	Query            string        `json:"query,omitempty"`
	DisplayAddress   string        `json:"displayAddress,omitempty"`
	MetroCode        string        `json:"metroCode,omitempty"`
	AirportCode      string        `json:"airportCode,omitempty"`
	Airports         []string      `json:"airports,omitempty"`
	Point            *places.Point `json:"point,omitempty"`
	ResolutionStatus string        `json:"resolutionStatus"` // "verified" | "city_level" | "unresolved"
	ResolvedClass    string        `json:"resolvedClass,omitempty"`
	ResolvedType     string        `json:"resolvedType,omitempty"`
	LodgingKind      string        `json:"lodgingKind,omitempty"`
}

// LegTimeWindow expresses when a leg may or must happen. Flight-dependent legs carry
// a named anchor plus buffers and are re-timed once a real offer is picked; anchor-
// dependent legs are fully resolved here because the anchor event time is known.
type LegTimeWindow struct {
	Anchor              string   `json:"anchor,omitempty"` // "flight_departure"|"flight_arrival"|"anchor_start"|"anchor_end"|"check_in"|"check_out"
	EarliestISO         string   `json:"earliestIso,omitempty"`
	LatestISO           string   `json:"latestIso,omitempty"`
	LatestArrivalISO    string   `json:"latestArrivalIso,omitempty"`
	RecommendedStartISO string   `json:"recommendedStartIso,omitempty"`
	BufferMinutes       int      `json:"bufferMinutes,omitempty"`
	Timezone            string   `json:"timezone,omitempty"`
	Notes               []string `json:"notes,omitempty"`
}

// GroundAlternative is another airport/mode pairing for the same ground hop, so the
// solver can price door-to-door per candidate flight instead of committing early.
type GroundAlternative struct {
	AirportCode     string   `json:"airportCode,omitempty"`
	Mode            string   `json:"mode"`
	DurationMinutes int      `json:"durationMinutes"`
	DistanceKm      float64  `json:"distanceKm"`
	CostUSD         *float64 `json:"costUsd,omitempty"`
	PricingStatus   string   `json:"pricingStatus"`
}

// ConcreteLeg is one executable step of a trip.
type ConcreteLeg struct {
	ID                 string              `json:"id"`
	Sequence           int                 `json:"sequence"`
	Kind               LegKind             `json:"kind"`
	Mode               string              `json:"mode"`
	Title              string              `json:"title"`
	From               LegEndpoint         `json:"from"`
	To                 LegEndpoint         `json:"to"`
	StartISO           string              `json:"startIso,omitempty"`
	EndISO             string              `json:"endIso,omitempty"`
	Window             LegTimeWindow       `json:"window"`
	DurationMinutes    int                 `json:"durationMinutes,omitempty"`
	DistanceKm         float64             `json:"distanceKm,omitempty"`
	CostUSD            *float64            `json:"costUsd,omitempty"`
	PricingStatus      string              `json:"pricingStatus"`
	UnpricedReason     string              `json:"unpricedReason,omitempty"`
	FlightIntent       *FlightSearchIntent `json:"flightIntent,omitempty"`
	Rate               *stays.Quote        `json:"rate,omitempty"`
	GroundAlternatives []GroundAlternative `json:"groundAlternatives,omitempty"`
	Links              []places.Link       `json:"links,omitempty"`
	Notes              []string            `json:"notes,omitempty"`
}

// LegPlan is the door-to-door chain for one candidate scenario.
//
// Legs are the sequential travel chain (home → airport → flight → ground → anchor →
// ground → flight → home). Stays are lodging spans: they are time spans, not
// point-in-time transitions, so they live beside the chain instead of inside its
// numbering.
type LegPlan struct {
	ScenarioID       string               `json:"scenarioId"`
	Version          string               `json:"version"`
	Timezone         string               `json:"timezone,omitempty"`
	LodgingRequired  bool                 `json:"lodgingRequired"`
	Legs             []ConcreteLeg        `json:"legs"`
	Stays            []ConcreteLeg        `json:"stays,omitempty"`
	PricedTotalUSD   *float64             `json:"pricedTotalUsd,omitempty"`
	UnpricedLegCount int                  `json:"unpricedLegCount"`
	Assumptions      []ScenarioAssumption `json:"assumptions,omitempty"`
	Notes            []string             `json:"notes,omitempty"`
	GeneratedAt      time.Time            `json:"generatedAt"`
}

// LegPlannerOptions wires the optional network-backed resolvers. A nil Geocoder or
// nil Rates provider is valid: the plan then carries explicitly unresolved or
// unpriced legs instead of invented coordinates or invented fares.
type LegPlannerOptions struct {
	Geocoder             places.Geocoder
	Rates                stays.Provider
	HeuristicGroundCosts bool
	MaxAirportKm         float64
	Now                  time.Time
}

// LegPlanner builds concrete leg plans. It is safe for concurrent use: resolved
// endpoints are memoised under a mutex so a fan-out across scenarios geocodes each
// address once.
type LegPlanner struct {
	geocoder             places.Geocoder
	rates                stays.Provider
	heuristicGroundCosts bool
	maxAirportKm         float64
	now                  time.Time

	mu       sync.Mutex
	resolved map[string]LegEndpoint
}

// NewLegPlanner constructs a planner with defaults applied.
func NewLegPlanner(opts LegPlannerOptions) *LegPlanner {
	maxKm := opts.MaxAirportKm
	if maxKm <= 0 {
		maxKm = 120
	}
	now := opts.Now
	if now.IsZero() {
		now = nowFunc()
	}
	return &LegPlanner{
		geocoder:             opts.Geocoder,
		rates:                opts.Rates,
		heuristicGroundCosts: opts.HeuristicGroundCosts,
		maxAirportKm:         maxKm,
		now:                  now,
		resolved:             make(map[string]LegEndpoint),
	}
}

// Plan returns the concrete leg chain for a single candidate scenario.
func (p *LegPlanner) Plan(ctx context.Context, tmpl ScenarioTemplate, cand ScenarioCandidate, origin, dest ResolvedScenarioHub) (LegPlan, error) {
	destLoc := loadLocationOrUTC(dest.IANATimezone)
	originLoc := loadLocationOrUTC(origin.IANATimezone)
	deplaning, checkIn := places.AirportBuffers(hubsCrossBorder(origin, dest))

	homeEP := p.resolvePlace(ctx, tmpl.Origin, "address", origin)
	destEP := p.resolvePlace(ctx, tmpl.Destination, "place", dest)

	lodgingRequired := tmpl.Lodging.Mentioned && strings.TrimSpace(tmpl.Lodging.NameOrAddress) != ""
	var lodgingEP LegEndpoint
	if lodgingRequired {
		lodgingEP = p.resolvePlace(ctx, ScenarioPlaceSpec{
			Query:     tmpl.Lodging.NameOrAddress,
			CityHint:  firstNonEmptyString(tmpl.Destination.CityHint, dest.City),
			MetroHint: dest.Code,
		}, "lodging", dest)
	}

	anchorEP := destEP
	if tmpl.AnchorEvent != nil {
		anchorEP = p.resolvePlace(ctx, tmpl.AnchorEvent.Location, "event", dest)
		if strings.TrimSpace(anchorEP.Query) == "" {
			anchorEP = destEP
		}
	}

	plan := LegPlan{
		ScenarioID:      cand.ID,
		Version:         legPlanVersion,
		Timezone:        dest.IANATimezone,
		LodgingRequired: lodgingRequired,
		GeneratedAt:     p.now,
	}
	plan.Notes = append(plan.Notes, endpointNotes(homeEP, origin, "origin")...)
	plan.Notes = append(plan.Notes, endpointNotes(lodgingEP, dest, "lodging")...)

	originChoices := p.airportChoices(homeEP.Point, origin)
	destArrivalAnchor := lodgingEP
	if !lodgingRequired {
		destArrivalAnchor = anchorEP
	}
	if _, ok := endpointPoint(destArrivalAnchor); !ok {
		destArrivalAnchor = destEP
	}
	destArrivalChoices := p.airportChoices(destArrivalAnchor.Point, dest)

	destReturnChoices := destArrivalChoices
	if anchorPt, ok := endpointPoint(anchorEP); ok {
		destReturnChoices = p.airportChoices(&anchorPt, dest)
	}

	seq := 0
	addLeg := func(leg ConcreteLeg) {
		seq++
		leg.Sequence = seq
		leg.ID = fmt.Sprintf("leg-%d", seq)
		plan.Legs = append(plan.Legs, leg)
	}

	// 1. Home → departure airport (ground).
	if leg, ok := p.groundToAirports("home → airport", homeEP, originChoices, LegTimeWindow{
		Anchor:        "flight_departure",
		BufferMinutes: checkIn,
		Timezone:      origin.IANATimezone,
		Notes:         []string{"Departure time follows the chosen flight offer; the solver re-times this leg once an offer is picked."},
	}); ok {
		addLeg(leg)
	}

	// 2. Outbound flight (airport group → destination airport group).
	addLeg(flightLeg("outbound flight", cand.OutboundIntent, metroGroupEndpoint(origin), metroGroupEndpoint(dest), tmpl.Outbound, cand.OutboundIntent.DepartureDate, originLoc, destLoc))

	// 3. Arrival airport → lodging (or straight to the anchor place).
	afterFlight := LegTimeWindow{
		Anchor:        "flight_arrival",
		BufferMinutes: deplaning,
		Timezone:      dest.IANATimezone,
		Notes:         []string{fmt.Sprintf("Allows %d min to deplane and collect bags before the ground transfer.", deplaning)},
	}
	groundTarget := lodgingEP
	if !lodgingRequired {
		groundTarget = anchorEP
	}
	if leg, ok := p.groundFromAirports("airport → destination", groundTarget, destArrivalChoices, afterFlight); ok {
		addLeg(leg)
	}

	// 4. Lodging → anchor place (always emitted when lodging is named; unresolved if geocoding failed).
	if lodgingRequired {
		anchorStartISO := cand.AnchorStartISO
		window := LegTimeWindow{
			Anchor:    "anchor_start",
			LatestISO: anchorStartISO,
			Timezone:  dest.IANATimezone,
			Notes:     []string{"Must arrive at the door before the anchor event starts."},
		}
		if leg, ok := p.groundFixed("lodging → anchor", lodgingEP, anchorEP, window); ok {
			if leg.DurationMinutes > 0 {
				window.RecommendedStartISO = subtractMinutes(anchorStartISO, leg.DurationMinutes)
				leg.Window = window
			}
			addLeg(leg)
		}
	}

	// 5. Anchor event.
	if tmpl.AnchorEvent != nil || cand.AnchorStartISO != "" {
		title := "Anchor event"
		if tmpl.AnchorEvent != nil && strings.TrimSpace(tmpl.AnchorEvent.Title) != "" {
			title = tmpl.AnchorEvent.Title
		}
		addLeg(ConcreteLeg{
			Kind:          LegKindAnchor,
			Mode:          "event",
			Title:         title,
			From:          anchorEP,
			To:            anchorEP,
			StartISO:      cand.AnchorStartISO,
			EndISO:        cand.AnchorEndISO,
			Window:        LegTimeWindow{Anchor: "anchor_start", Timezone: dest.IANATimezone},
			PricingStatus: LegPricingNotApplicable,
		})
	}

	// 6. Anchor → best viable return airport (ground), leaving after the event.
	if leg, ok := p.groundToAirports("anchor → airport", anchorEP, destReturnChoices, LegTimeWindow{
		Anchor:        "anchor_end",
		EarliestISO:   cand.AnchorEndISO,
		BufferMinutes: checkIn,
		Timezone:      dest.IANATimezone,
		Notes:         []string{"Airport choice is provisional until return offers are ranked; ground duration plus check-in buffer are the tie-breakers."},
	}); ok {
		addLeg(leg)
	}

	// 7. Return flight, then airport → home.
	addLeg(flightLeg("return flight", cand.ReturnIntent, metroGroupEndpoint(dest), metroGroupEndpoint(origin), tmpl.Return, cand.ReturnIntent.DepartureDate, destLoc, originLoc))
	if leg, ok := p.groundFromAirports("airport → home", homeEP, originChoices, LegTimeWindow{
		Anchor:        "flight_arrival",
		BufferMinutes: deplaning,
		Timezone:      origin.IANATimezone,
	}); ok {
		addLeg(leg)
	}

	// Lodging spans.
	if lodgingRequired {
		plan.Stays = append(plan.Stays, p.stayLeg(ctx, tmpl, cand, lodgingEP, dest, destLoc))
	} else {
		plan.Assumptions = append(plan.Assumptions, ScenarioAssumption{
			Field:       "lodging",
			Assumption:  "No lodging cost assumed: the request named no place to stay.",
			Alternative: "Name a hotel or apartment to include nightly rates.",
		})
	}

	plan.PricedTotalUSD, plan.UnpricedLegCount = summarisePlanCost(plan)
	plan.Notes = append(plan.Notes, "Ground durations are deterministic geometry+speed estimates; ground and flight fares stay unpriced until a fare provider or search result supplies them.")
	return plan, nil
}

// stayLeg turns a named place to stay into a priced-or-unpriced lodging span.
func (p *LegPlanner) stayLeg(ctx context.Context, tmpl ScenarioTemplate, cand ScenarioCandidate, lodgingEP LegEndpoint, dest ResolvedScenarioHub, loc *time.Location) ConcreteLeg {
	stay := ConcreteLeg{
		ID:             "stay-1",
		Sequence:       1,
		Kind:           LegKindStay,
		Mode:           "stay",
		Title:          "Stay at " + firstNonEmptyString(lodgingEP.Label, tmpl.Lodging.NameOrAddress),
		From:           lodgingEP,
		To:             lodgingEP,
		PricingStatus:  LegPricingUnpriced,
		UnpricedReason: "no_rate_provider",
	}
	stay.StartISO = stayCheckInISO(cand.OutboundIntent.DepartureDate, loc)
	stay.EndISO = stayCheckOutISO(cand.ReturnIntent.DepartureDate, loc)
	if _, ok := endpointPoint(lodgingEP); ok {
		stay.Notes = append(stay.Notes, "Resolved to a real place; lodging kind drives whether nightly rates apply.")
	}
	if kind := lodgingEP.LodgingKind; kind != "" && kind != "unknown" {
		stay.Notes = append(stay.Notes, fmt.Sprintf("Place resolves as %s.", kind))
	}
	if lodgingEP.LodgingKind == "home" || lodgingEP.LodgingKind == "apartment" {
		stay.UnpricedReason = "non_hotel_lodging"
		stay.Notes = append(stay.Notes, fmt.Sprintf("Place resolves as %s; hotel nightly rates were not queried.", lodgingEP.LodgingKind))
		return stay
	}

	if p.rates == nil {
		return stay
	}
	quote := p.rates.Rate(ctx, stays.RateRequest{
		HotelName: firstNonEmptyString(stayNameFromSpec(tmpl.Lodging), lodgingEP.Label),
		CityHint:  firstNonEmptyString(tmpl.Destination.CityHint, dest.City),
		CheckIn:   cand.OutboundIntent.DepartureDate,
		CheckOut:  cand.ReturnIntent.DepartureDate,
		Adults:    maxIntValue(tmpl.Traveler.Passengers, 1),
		Rooms:     1,
		Currency:  "USD",
	})
	stay.Rate = &quote
	stay.Links = quote.Links
	if quote.PricingStatus == stays.PricingPriced && quote.TotalUSD != nil {
		stay.CostUSD = quote.TotalUSD
		stay.PricingStatus = LegPricingPriced
		stay.UnpricedReason = ""
		if quote.NightlyUSD != nil {
			stay.Notes = append(stay.Notes, fmt.Sprintf("Nightly median across %d observed rates.", quote.ObservationCount))
		}
	} else {
		stay.UnpricedReason = firstNonEmptyString(quote.UnpricedReason, "no_rates_returned")
	}
	return stay
}

// groundFixed estimates a ground hop between two known points with a fixed mode set.
func (p *LegPlanner) groundFixed(id string, from, to LegEndpoint, window LegTimeWindow) (ConcreteLeg, bool) {
	fromPoint, fromOK := endpointPoint(from)
	toPoint, toOK := endpointPoint(to)
	if !fromOK || !toOK {
		return ConcreteLeg{
			Kind:           LegKindGround,
			Mode:           string(places.ModeRideshare),
			Title:          id,
			From:           from,
			To:             to,
			Window:         window,
			PricingStatus:  LegPricingUnpriced,
			UnpricedReason: legUnpricedAddressNotResolved,
			Notes:          []string{"Address could not be geocoded, so the ground commute is not estimated."},
		}, true
	}
	transfers := places.EstimateGroundTransfers(
		places.Waypoint{Label: from.Label, Point: fromPoint},
		places.Waypoint{Label: to.Label, Point: toPoint},
		places.GroundOptions{HeuristicCosts: p.heuristicGroundCosts},
	)
	if len(transfers) == 0 {
		return ConcreteLeg{}, false
	}
	primary := transfers[0]
	leg := ConcreteLeg{
		Kind:            LegKindGround,
		Mode:            string(primary.Mode),
		Title:           id,
		From:            from,
		To:              to,
		Window:          window,
		DurationMinutes: primary.DurationMinutes,
		DistanceKm:      primary.DistanceKm,
		CostUSD:         primary.CostUSD,
		PricingStatus:   primary.PricingStatus,
		UnpricedReason:  primary.UnpricedReason,
		Links:           primary.Links,
	}
	for _, alt := range transfers[1:] {
		leg.GroundAlternatives = append(leg.GroundAlternatives, GroundAlternative{
			Mode:            string(alt.Mode),
			DurationMinutes: alt.DurationMinutes,
			DistanceKm:      alt.DistanceKm,
			CostUSD:         alt.CostUSD,
			PricingStatus:   alt.PricingStatus,
		})
	}
	return leg, true
}

// groundToAirports estimates a hop from a fixed origin to the best airport option.
func (p *LegPlanner) groundToAirports(id string, from LegEndpoint, choices []places.AirportChoice, window LegTimeWindow) (ConcreteLeg, bool) {
	return p.groundWithAirports(id, from, choices, window, false)
}

// groundFromAirports estimates a hop from the best airport option to a fixed target.
func (p *LegPlanner) groundFromAirports(id string, to LegEndpoint, choices []places.AirportChoice, window LegTimeWindow) (ConcreteLeg, bool) {
	return p.groundWithAirports(id, to, choices, window, true)
}

func (p *LegPlanner) groundWithAirports(id string, fixed LegEndpoint, choices []places.AirportChoice, window LegTimeWindow, reverse bool) (ConcreteLeg, bool) {
	if len(choices) == 0 {
		return ConcreteLeg{}, false
	}
	fixedPoint, fixedOK := endpointPoint(fixed)
	if !fixedOK {
		primary := airportEndpoint(choices[0])
		leg := ConcreteLeg{
			Kind:           LegKindGround,
			Mode:           string(places.ModeRideshare),
			Title:          id,
			Window:         window,
			PricingStatus:  LegPricingUnpriced,
			UnpricedReason: legUnpricedAddressNotResolved,
			Notes:          []string{"Address could not be geocoded, so the ground commute is not estimated."},
		}
		if reverse {
			leg.From, leg.To = primary, fixed
		} else {
			leg.From, leg.To = fixed, primary
		}
		return leg, true
	}

	type candidate struct {
		choice   places.AirportChoice
		transfer places.GroundTransfer
	}
	var candidates []candidate
	for _, choice := range choices {
		if !choice.Point.Valid() {
			continue
		}
		airportWaypoint := places.Waypoint{Label: airportLabel(choice), Point: choice.Point}
		fixedWaypoint := places.Waypoint{Label: fixed.Label, Point: fixedPoint}
		from, to := fixedWaypoint, airportWaypoint
		if reverse {
			from, to = airportWaypoint, fixedWaypoint
		}
		transfers := places.EstimateGroundTransfers(from, to, places.GroundOptions{HeuristicCosts: p.heuristicGroundCosts})
		if len(transfers) == 0 {
			continue
		}
		candidates = append(candidates, candidate{choice: choice, transfer: transfers[0]})
	}
	if len(candidates) == 0 {
		return ConcreteLeg{}, false
	}
	sort.SliceStable(candidates, func(i, j int) bool {
		if candidates[i].transfer.DurationMinutes != candidates[j].transfer.DurationMinutes {
			return candidates[i].transfer.DurationMinutes < candidates[j].transfer.DurationMinutes
		}
		return candidates[i].choice.Code < candidates[j].choice.Code
	})

	primary := candidates[0]
	leg := ConcreteLeg{
		Kind:            LegKindGround,
		Mode:            string(primary.transfer.Mode),
		Title:           id,
		Window:          window,
		DurationMinutes: primary.transfer.DurationMinutes,
		DistanceKm:      primary.transfer.DistanceKm,
		CostUSD:         primary.transfer.CostUSD,
		PricingStatus:   primary.transfer.PricingStatus,
		UnpricedReason:  primary.transfer.UnpricedReason,
		Links:           primary.transfer.Links,
	}
	if reverse {
		leg.From, leg.To = airportEndpoint(primary.choice), fixed
	} else {
		leg.From, leg.To = fixed, airportEndpoint(primary.choice)
	}
	for _, alt := range candidates[1:] {
		leg.GroundAlternatives = append(leg.GroundAlternatives, GroundAlternative{
			AirportCode:     alt.choice.Code,
			Mode:            string(alt.transfer.Mode),
			DurationMinutes: alt.transfer.DurationMinutes,
			DistanceKm:      alt.transfer.DistanceKm,
			CostUSD:         alt.transfer.CostUSD,
			PricingStatus:   alt.transfer.PricingStatus,
		})
	}
	if len(choices) > 1 {
		leg.Notes = append(leg.Notes, fmt.Sprintf("Considered %d airport options from %s; the fastest ground option is used until a flight offer fixes the airport.", len(choices), fixed.Label))
	}
	return leg, true
}

// airportChoices returns airport candidates for a point, restricted to the request's
// metro group so we never silently reroute a traveler to another city's airport.
func (p *LegPlanner) airportChoices(point *places.Point, hub ResolvedScenarioHub) []places.AirportChoice {
	var choices []places.AirportChoice
	if point != nil && point.Valid() {
		choices = places.NearestAirports(*point, places.NearestOptions{
			Limit:      4,
			MaxKm:      p.maxAirportKm,
			RestrictTo: hub.Airports,
		})
	}
	if len(choices) == 0 {
		// Unresolved address (or nothing within range): keep the metro's airports so the
		// leg still exists and is marked unpriced rather than disappearing from the chain.
		for _, code := range hub.Airports {
			if choice, ok := places.AirportByCode(code); ok {
				choices = append(choices, choice)
			}
		}
	}
	return pruneAirportChoices(choices)
}

// pruneAirportChoices drops airports that are not realistically in play: a metro
// group can contain far-flung regional fields (SWF, RFD, PWK) that would otherwise
// pollute the alternatives with 3-4 hour transfers.
func pruneAirportChoices(choices []places.AirportChoice) []places.AirportChoice {
	if len(choices) <= 1 {
		return choices
	}
	threshold := choices[0].GroundKm * 2
	if threshold < 35 {
		threshold = 35
	}
	pruned := make([]places.AirportChoice, 0, len(choices))
	for _, choice := range choices {
		if choice.GroundKm <= threshold {
			pruned = append(pruned, choice)
		}
	}
	if len(pruned) == 0 {
		return choices[:1]
	}
	return pruned
}

// resolvePlace geocodes a place spec once per planner instance and memoises the
// result, including failures, so a fan-out over scenarios does not hammer the
// geocoder with the same unresolved address.
func (p *LegPlanner) resolvePlace(ctx context.Context, spec ScenarioPlaceSpec, kind string, hub ResolvedScenarioHub) LegEndpoint {
	query := strings.TrimSpace(spec.Query)
	cityHint := strings.TrimSpace(spec.CityHint)

	endpoint := LegEndpoint{
		Kind:             kind,
		Query:            query,
		Label:            firstNonEmptyString(query, cityHint, strings.Join(hub.Airports, "/")),
		MetroCode:        hub.Code,
		Airports:         append([]string(nil), hub.Airports...),
		ResolutionStatus: "unresolved",
	}
	if query == "" || p.geocoder == nil {
		// No geocoder configured (or nothing to resolve): stay honest and mark the
		// endpoint unresolved rather than guessing coordinates from the airport city.
		return endpoint
	}

	lookup := query
	if cityHint != "" && !strings.Contains(strings.ToLower(query), strings.ToLower(cityHint)) {
		lookup = query + ", " + cityHint
	}

	p.mu.Lock()
	if cached, ok := p.resolved[strings.ToLower(kind+"|"+lookup)]; ok {
		p.mu.Unlock()
		cached.Query = query
		return cached
	}
	p.mu.Unlock()

	place, err := p.geocoder.Lookup(ctx, lookup)
	if err != nil {
		p.mu.Lock()
		p.resolved[strings.ToLower(kind+"|"+lookup)] = endpoint
		p.mu.Unlock()
		return endpoint
	}

	point := place.Point
	endpoint.Point = &point
	endpoint.DisplayAddress = place.AddrLine()
	endpoint.Label = firstNonEmptyString(place.DisplayName, place.AddrLine(), query)
	endpoint.ResolutionStatus = "verified"
	endpoint.ResolvedClass = place.Class
	endpoint.ResolvedType = place.Type
	if kind == "lodging" {
		// Only a stay candidate can be a hotel/apartment/home; an office building that hosts
		// the anchor meeting is not a lodging option.
		endpoint.LodgingKind = place.LodgingKind()
	}

	p.mu.Lock()
	p.resolved[strings.ToLower(kind+"|"+lookup)] = endpoint
	p.mu.Unlock()
	return endpoint
}

func flightLeg(title string, intent FlightSearchIntent, from, to LegEndpoint, rule ScenarioLegRule, date string, depLoc, arrLoc *time.Location) ConcreteLeg {
	leg := ConcreteLeg{
		Kind:           LegKindFlight,
		Mode:           "flight",
		Title:          title,
		From:           from,
		To:             to,
		Window:         flightWindow(rule, date, depLoc, arrLoc),
		PricingStatus:  LegPricingUnpriced,
		UnpricedReason: legUnpricedFlightsNotSearched,
		FlightIntent:   &intent,
	}
	if len(intent.PreferredAirlines) > 0 {
		leg.Notes = append(leg.Notes, "Carrier constraint: "+strings.Join(intent.PreferredAirlines, ", "))
	}
	return leg
}

// flightWindow converts a leg rule into a concrete local-time window. Departure
// bounds use depLoc and arrival bounds use arrLoc so cross-timezone constraints
// stay accurate.
func flightWindow(rule ScenarioLegRule, date string, depLoc, arrLoc *time.Location) LegTimeWindow {
	if depLoc == nil {
		depLoc = time.UTC
	}
	if arrLoc == nil {
		arrLoc = depLoc
	}
	window := LegTimeWindow{Anchor: "flight_departure", Timezone: depLoc.String()}
	if date == "" {
		return window
	}
	day, err := time.Parse("2006-01-02", date)
	if err != nil {
		return window
	}
	localIn := func(hhmm string, loc *time.Location) string {
		parts := strings.Split(strings.TrimSpace(hhmm), ":")
		if len(parts) != 2 {
			return ""
		}
		h, errH := parseInt(parts[0])
		m, errM := parseInt(parts[1])
		if errH != nil || errM != nil {
			return ""
		}
		return time.Date(day.Year(), day.Month(), day.Day(), h, m, 0, 0, loc).Format(time.RFC3339)
	}

	if earliest, latest, ok := legWindowHours(rule.TimeWindow); ok {
		window.EarliestISO = localIn(earliest, depLoc)
		window.LatestISO = localIn(latest, depLoc)
	}
	if v := strings.TrimSpace(rule.EarliestDepLocal); v != "" {
		if iso := localIn(v, depLoc); iso != "" {
			window.EarliestISO = iso
		}
	}
	if v := strings.TrimSpace(rule.LatestArrLocal); v != "" {
		if iso := localIn(v, arrLoc); iso != "" {
			window.LatestArrivalISO = iso
		}
	}
	if rule.DirectOnly {
		window.Notes = append(window.Notes, "Nonstop only.")
	}
	return window
}

func legWindowHours(window string) (string, string, bool) {
	switch strings.ToLower(strings.TrimSpace(window)) {
	case "morning":
		return "05:00", "11:59", true
	case "afternoon":
		return "12:00", "16:59", true
	case "evening":
		return "17:00", "20:59", true
	case "late_evening":
		return "19:00", "23:59", true
	default:
		return "", "", false
	}
}

// summarisePlanCost totals only legs that carry a real price, and counts legs the UI
// must render as unpriced. Heuristic estimates are excluded from the headline total.
func summarisePlanCost(plan LegPlan) (*float64, int) {
	total := 0.0
	priced := false
	unpriced := 0
	count := func(legs []ConcreteLeg) {
		for _, leg := range legs {
			if leg.PricingStatus == LegPricingUnpriced {
				unpriced++
			}
			if leg.CostUSD != nil && leg.PricingStatus == LegPricingPriced {
				total += *leg.CostUSD
				priced = true
			}
		}
	}
	count(plan.Legs)
	count(plan.Stays)
	if !priced {
		return nil, unpriced
	}
	rounded := round2(total)
	return &rounded, unpriced
}

func metroGroupEndpoint(hub ResolvedScenarioHub) LegEndpoint {
	return LegEndpoint{
		Kind:             "airport",
		Label:            firstNonEmptyString(hub.City, hub.Code) + " airports",
		MetroCode:        hub.Code,
		Airports:         append([]string(nil), hub.Airports...),
		ResolutionStatus: "city_level",
	}
}

func airportEndpoint(choice places.AirportChoice) LegEndpoint {
	point := choice.Point
	return LegEndpoint{
		Kind:             "airport",
		Label:            airportLabel(choice),
		AirportCode:      choice.Code,
		MetroCode:        choice.MetroCode,
		Point:            &point,
		ResolutionStatus: "verified",
	}
}

func airportLabel(choice places.AirportChoice) string {
	name := strings.TrimSpace(choice.Name)
	if name == "" {
		return choice.Code
	}
	return choice.Code + " (" + name + ")"
}

// hubsCrossBorder reports whether the itinerary crosses a national border, which
// selects the longer check-in and customs buffers.
func hubsCrossBorder(origin, dest ResolvedScenarioHub) bool {
	countryOf := func(hub ResolvedScenarioHub) string {
		for _, code := range hub.Airports {
			if ap, ok := traveldata.GetAirport(code); ok && strings.TrimSpace(ap.Country) != "" {
				return strings.ToUpper(strings.TrimSpace(ap.Country))
			}
		}
		return ""
	}
	a, b := countryOf(origin), countryOf(dest)
	return a != "" && b != "" && a != b
}

// endpointNotes flags the case where a geocoded address does not actually belong to
// the metro the request named — e.g. "233 S Wacker Dr, Chicago" resolving to a Chicago
// suburb served by a different airport group.
func endpointNotes(endpoint LegEndpoint, hub ResolvedScenarioHub, role string) []string {
	if endpoint.Point == nil || !endpoint.Point.Valid() || len(hub.Airports) == 0 {
		return nil
	}
	nearest := places.NearestAirports(*endpoint.Point, places.NearestOptions{Limit: 1, MaxKm: 250})
	if len(nearest) == 0 {
		return nil
	}
	if nearest[0].MetroCode == hub.Code {
		return nil
	}
	return []string{fmt.Sprintf("%s address %q geocodes closest to %s (%s), not the requested %s metro; airport choice may need confirmation.",
		role, endpoint.Label, nearest[0].Code, nearest[0].MetroCode, hub.Code)}
}

func stayCheckInISO(date string, loc *time.Location) string {
	day, err := time.Parse("2006-01-02", strings.TrimSpace(date))
	if err != nil {
		return ""
	}
	return time.Date(day.Year(), day.Month(), day.Day(), 15, 0, 0, 0, loc).Format(time.RFC3339)
}

func stayCheckOutISO(date string, loc *time.Location) string {
	day, err := time.Parse("2006-01-02", strings.TrimSpace(date))
	if err != nil {
		return ""
	}
	return time.Date(day.Year(), day.Month(), day.Day(), 11, 0, 0, 0, loc).Format(time.RFC3339)
}

// subtractMinutes shifts an RFC3339 timestamp back by a duration, preserving the
// original zone offset. Returns "" when the input is not parseable.
func subtractMinutes(iso string, minutes int) string {
	t, err := time.Parse(time.RFC3339, strings.TrimSpace(iso))
	if err != nil {
		return ""
	}
	return t.Add(-time.Duration(minutes) * time.Minute).Format(time.RFC3339)
}

func parseInt(s string) (int, error) {
	var n int
	_, err := fmt.Sscanf(strings.TrimSpace(s), "%d", &n)
	return n, err
}

// endpointPoint safely dereferences an endpoint's optional coordinate.
func endpointPoint(endpoint LegEndpoint) (places.Point, bool) {
	if endpoint.Point == nil || !endpoint.Point.Valid() {
		return places.Point{}, false
	}
	return *endpoint.Point, true
}

func firstNonEmptyString(values ...string) string {
	for _, v := range values {
		if trimmed := strings.TrimSpace(v); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

func maxIntValue(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func stayNameFromSpec(spec ScenarioLodgingSpec) string {
	return strings.TrimSpace(spec.NameOrAddress)
}

	// ScenarioLegPlanner produces a door-to-door leg plan for one candidate scenario.
// It is an interface so the solver is testable without a network.
type ScenarioLegPlanner interface {
	Plan(ctx context.Context, tmpl ScenarioTemplate, cand ScenarioCandidate, origin, dest ResolvedScenarioHub) (LegPlan, error)
}

// LegPlannerDeps holds process-scoped, concurrency-safe providers shared across
// requests so caches, singleflight coalescing, and Nominatim's 1 req/s limiter
// operate process-wide rather than per HTTP request.
type LegPlannerDeps struct {
	Geocoder             places.Geocoder
	Rates                stays.Provider
	HeuristicGroundCosts bool
}

type legPlannerDepsKey struct{}

// WithLegPlannerDeps attaches explicit leg-planner dependencies to ctx.
func WithLegPlannerDeps(ctx context.Context, deps LegPlannerDeps) context.Context {
	return context.WithValue(ctx, legPlannerDepsKey{}, deps)
}

var (
	defaultLegDepsOnce sync.Once
	defaultLegDepsVal  LegPlannerDeps
)

// DefaultLegPlannerDeps returns process-wide providers initialised once from env.
func DefaultLegPlannerDeps() LegPlannerDeps {
	defaultLegDepsOnce.Do(func() {
		geocoder, _ := places.GeocoderFromEnv()
		defaultLegDepsVal = LegPlannerDeps{
			Geocoder:             geocoder,
			Rates:                stays.ProviderFromEnv(),
			HeuristicGroundCosts: strings.EqualFold(strings.TrimSpace(os.Getenv("LEG_HEURISTIC_GROUND_COSTS")), "true"),
		}
	})
	return defaultLegDepsVal
}

// defaultLegPlannerFactory builds a per-request LegPlanner backed by process-wide
// providers. Tests override this to inject fixtures.
var defaultLegPlannerFactory = func(ctx context.Context) ScenarioLegPlanner {
	deps, ok := ctx.Value(legPlannerDepsKey{}).(LegPlannerDeps)
	if !ok {
		deps = DefaultLegPlannerDeps()
	}
	return NewLegPlanner(LegPlannerOptions{
		Geocoder:             deps.Geocoder,
		Rates:                deps.Rates,
		HeuristicGroundCosts: deps.HeuristicGroundCosts,
	})
}

const (
	legPlanningTimeout        = 8 * time.Second
	legPlanningMaxConcurrency = 4
)

// AttachScenarioLegPlans fills each candidate's LegPlan with bounded concurrency
// and a dedicated enrichment timeout. Leg planning is enrichment: one candidate
// failing must not fail the whole solve, so failures are counted and reported on
// the set instead of aborting.
func AttachScenarioLegPlans(ctx context.Context, set *ExpandedScenarioSet, planner ScenarioLegPlanner) {
	if set == nil || planner == nil {
		return
	}
	planCtx, cancel := context.WithTimeout(ctx, legPlanningTimeout)
	defer cancel()

	type planResult struct {
		plan LegPlan
		err  error
	}
	results := make([]planResult, len(set.Scenarios))
	sem := make(chan struct{}, legPlanningMaxConcurrency)

	var wg sync.WaitGroup
	for i := range set.Scenarios {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			plan, err := planner.Plan(planCtx, set.Template, set.Scenarios[idx], set.Origin, set.Destination)
			results[idx] = planResult{plan: plan, err: err}
		}(i)
	}
	wg.Wait()

	planning := &ScenarioLegPlanning{Status: "ok"}
	for i, res := range results {
		if res.err != nil {
			planning.Failed++
			planning.Notes = append(planning.Notes, fmt.Sprintf("Scenario %s: leg planning failed: %v", set.Scenarios[i].ID, res.err))
			continue
		}
		planning.Planned++
		planCopy := res.plan
		set.Scenarios[i].LegPlan = &planCopy
	}
	if planning.Failed > 0 && planning.Planned > 0 {
		planning.Status = "partial"
	}
	if planning.Failed > 0 && planning.Planned == 0 {
		planning.Status = "failed"
	}
	set.LegPlanning = planning
}
