package places

import (
	"fmt"
	"math"
	"net/url"
	"sort"
	"strings"
)

// GroundMode is a way of covering the first/last mile.
type GroundMode string

const (
	ModeRideshare GroundMode = "rideshare"
	ModeTransit   GroundMode = "transit"
	ModeDrive     GroundMode = "drive"
	ModeWalk      GroundMode = "walk"
	ModeRail      GroundMode = "rail"
)

// Pricing status values returned for ground transfers.
const (
	// PricingUnpriced means no provider gave us a fare. The UI shows a directions
	// deep link instead of a number.
	PricingUnpriced = "unpriced"
	// PricingHeuristic means the fare is a distance heuristic the caller explicitly
	// opted into; it is never presented as a quote.
	PricingHeuristic = "heuristic_estimate"
)

// Link is a labelled deep link (maps directions, booking search, etc.).
type Link struct {
	Label string `json:"label"`
	URL   string `json:"url"`
}

// GroundTransfer is a deterministic estimate of one ground connection.
//
// Duration comes from geometry and a documented, mode-specific detour factor and
// average speed. Cost stays nil unless a real provider supplied it (or the caller
// opted into heuristics), because a fabricated fare is worse than an honest
// "unpriced" chip with directions a traveler can price themselves.
type GroundTransfer struct {
	Mode            GroundMode `json:"mode"`
	FromLabel       string     `json:"fromLabel"`
	ToLabel         string     `json:"toLabel"`
	From            Point      `json:"from"`
	To              Point      `json:"to"`
	StraightKm      float64    `json:"straightKm"`
	DistanceKm      float64    `json:"distanceKm"`
	DurationMinutes int        `json:"durationMinutes"`
	CostUSD         *float64   `json:"costUsd,omitempty"`
	PricingStatus   string     `json:"pricingStatus"`
	CostBasis       string     `json:"costBasis,omitempty"`
	UnpricedReason  string     `json:"unpricedReason,omitempty"`
	Links           []Link     `json:"links,omitempty"`
}

// GroundOptions configures EstimateGroundTransfers.
type GroundOptions struct {
	// Modes lists candidate modes, defaulting to rideshare + transit. The fastest is
	// ordered first.
	Modes []GroundMode
	// HeuristicCosts opts into distance-based fare estimates. Off by default and
	// always labelled as heuristic when on.
	HeuristicCosts bool
	// Riders is used for transit tickets and rideshare seat pricing.
	Riders int
}

// modeProfile captures the assumptions behind a ground estimate. Keeping them in one
// table makes the numbers auditable and testable rather than sprinkled magic.
type modeProfile struct {
	detourFactor float64 // route distance / great-circle distance
	speedKmh     float64 // average in-service speed including stops
	overheadMin  int     // hailing, platform wait, parking, pickup
	travelmode   string  // Google Maps directions mode
}

var modeProfiles = map[GroundMode]modeProfile{
	ModeRideshare: {detourFactor: 1.35, speedKmh: 32, overheadMin: 6, travelmode: "driving"},
	ModeTransit:   {detourFactor: 1.45, speedKmh: 22, overheadMin: 10, travelmode: "transit"},
	ModeDrive:     {detourFactor: 1.35, speedKmh: 38, overheadMin: 5, travelmode: "driving"},
	ModeWalk:      {detourFactor: 1.50, speedKmh: 4.6, overheadMin: 0, travelmode: "walking"},
	ModeRail:      {detourFactor: 1.25, speedKmh: 45, overheadMin: 12, travelmode: "transit"},
}

// EstimateGroundTransfers returns one estimate per requested mode, fastest first.
// Both the distance ordering and the duration maths are deterministic so solver
// rankings are reproducible across runs and machines.
func EstimateGroundTransfers(from Waypoint, to Waypoint, opts GroundOptions) []GroundTransfer {
	if !from.Point.Valid() || !to.Point.Valid() {
		return nil
	}
	modes := opts.Modes
	if len(modes) == 0 {
		modes = []GroundMode{ModeRideshare, ModeTransit}
	}
	riders := opts.Riders
	if riders <= 0 {
		riders = 1
	}

	straight := HaversineKm(from.Point, to.Point)

	out := make([]GroundTransfer, 0, len(modes))
	for _, mode := range modes {
		profile, ok := modeProfiles[mode]
		if !ok {
			continue
		}
		routeKm := straight * profile.detourFactor
		minutes := int(math.Ceil(routeKm/profile.speedKmh*60)) + profile.overheadMin
		if minutes < 4 {
			minutes = 4
		}

		transfer := GroundTransfer{
			Mode:            mode,
			FromLabel:       from.Label,
			ToLabel:         to.Label,
			From:            from.Point,
			To:              to.Point,
			StraightKm:      round1(straight),
			DistanceKm:      round1(routeKm),
			DurationMinutes: minutes,
			PricingStatus:   PricingUnpriced,
			UnpricedReason:  "no_ground_fare_source",
			Links:           groundLinks(from, to, profile.travelmode),
		}
		if opts.HeuristicCosts {
			if fare, basis, ok := heuristicFare(mode, routeKm, riders); ok {
				transfer.CostUSD = &fare
				transfer.PricingStatus = PricingHeuristic
				transfer.CostBasis = basis
				transfer.UnpricedReason = ""
			}
		}
		out = append(out, transfer)
	}

	sort.SliceStable(out, func(i, j int) bool {
		if out[i].DurationMinutes != out[j].DurationMinutes {
			return out[i].DurationMinutes < out[j].DurationMinutes
		}
		return out[i].Mode < out[j].Mode
	})
	return out
}

// Waypoint is a labelled coordinate.
type Waypoint struct {
	Label string
	Point Point
}

// heuristicFare is the opt-in distance model. Deliberately coarse and clearly
// labelled: it exists so early solver scoring is not blind, not to pretend we have
// ride-hail or transit fares.
func heuristicFare(mode GroundMode, routeKm float64, riders int) (float64, string, bool) {
	switch mode {
	case ModeRideshare, ModeDrive:
		// Base fare + per-km, shared across the car rather than per rider.
		return round2(3.50 + 1.60*routeKm), "distance_heuristic_v1(base+per_km)", true
	case ModeTransit:
		return round2(2.90 * float64(riders)), "distance_heuristic_v1(flat_transit_fare)", true
	case ModeRail:
		return round2((2.75 + 0.09*routeKm) * float64(riders)), "distance_heuristic_v1(rail_base+per_km)", true
	case ModeWalk:
		free := 0.0
		return free, "distance_heuristic_v1(walking_free)", true
	default:
		return 0, "", false
	}
}

// groundLinks builds the explicit "price this yourself" links used whenever a
// transfer has no fare source.
func groundLinks(from Waypoint, to Waypoint, travelmode string) []Link {
	if travelmode == "" {
		travelmode = "driving"
	}
	q := url.Values{}
	q.Set("api", "1")
	q.Set("origin", formatCoord(from.Point))
	q.Set("destination", formatCoord(to.Point))
	q.Set("travelmode", travelmode)
	return []Link{{
		Label: fmt.Sprintf("%s directions", titleCase(travelmode)),
		URL:   "https://www.google.com/maps/dir/?" + q.Encode(),
	}}
}

// Airport timing buffers. These are the deterministic gate-to-curb assumptions used
// when sequencing a ground transfer against a flight; they are intentionally
// conservative and documented so the solver can explain its own feasibility calls.
const (
	// DeplaningMinutes is curb arrival after wheels-down (deplaning + bags).
	DeplaningMinutes = 30
	// DeplaningMinutesIntl accounts for immigration and customs.
	DeplaningMinutesIntl = 60
	// CheckInMinutes is the latest sensible airport-arrival buffer before departure.
	CheckInMinutes = 90
	// CheckInMinutesIntl covers international document checks.
	CheckInMinutesIntl = 150
)

// AirportBuffers returns the curb-side buffers for a flight, choosing international
// values when the itinerary crosses countries.
func AirportBuffers(international bool) (deplaningMin, checkInMin int) {
	if international {
		return DeplaningMinutesIntl, CheckInMinutesIntl
	}
	return DeplaningMinutes, CheckInMinutes
}

func round1(v float64) float64 { return math.Round(v*10) / 10 }
func round2(v float64) float64 { return math.Round(v*100) / 100 }

func titleCase(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}
