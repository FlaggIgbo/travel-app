package places

import (
	"sort"
	"strings"

	"travel-app/internal/traveldata"
)

const defaultMaxAirportKm = 120.0

// AirportChoice is an airport candidate for a geocoded address, with the great-circle
// distance the traveler must cover to reach it. Road distance is derived later by the
// ground estimator, which applies a mode-specific detour factor.
type AirportChoice struct {
	Code         string  `json:"code"`
	Name         string  `json:"name"`
	City         string  `json:"city"`
	MetroCode    string  `json:"metroCode"`
	IANATimezone string  `json:"ianaTimezone,omitempty"`
	Point        Point   `json:"point"`
	GroundKm     float64 `json:"groundKm"`
}

// NearestOptions constrains airport selection. RestrictTo is normally the metro
// group the user (or the parser) named, e.g. ["ORD","MDW"] for CHI — we must not
// silently send someone to a different metro's airport.
type NearestOptions struct {
	Limit      int
	MaxKm      float64
	RestrictTo []string
}

// AirportByCode returns the airport choice for an IATA code without a distance, so
// callers can build endpoints for flights that have not been searched yet.
func AirportByCode(code string) (AirportChoice, bool) {
	// Prefer the embedded OpenTravelData record: the curated seed registry carries
	// timezone/city metadata but no coordinates, and coordinates are what make
	// ground-distance ranking possible.
	ap, ok := traveldata.LookupAirportRecord(code)
	if !ok || ap.Code == "" {
		ap, ok = traveldata.GetAirport(code)
	}
	if !ok || ap.Code == "" {
		return AirportChoice{}, false
	}
	return AirportChoice{
		Code:         ap.Code,
		Name:         ap.Name,
		City:         ap.City,
		MetroCode:    traveldata.AirportMetroCode(ap.Code),
		IANATimezone: ap.Timezone,
		Point:        Point{Lat: ap.Lat, Lon: ap.Lon},
	}, true
}

// NearestAirports ranks airports by distance from a point.
//
// When RestrictTo is set (a metro group came from the request), only those airports
// are considered. If none of them are within MaxKm we still return the closest one:
// a distant-but-correct metro airport is a better answer than a nearby airport in a
// city the traveler is not going to.
func NearestAirports(p Point, opts NearestOptions) []AirportChoice {
	if !p.Valid() {
		return nil
	}
	limit := opts.Limit
	if limit <= 0 {
		limit = 3
	}
	maxKm := opts.MaxKm
	if maxKm <= 0 {
		maxKm = defaultMaxAirportKm
	}

	var source []traveldata.Airport
	if len(opts.RestrictTo) > 0 {
		seen := make(map[string]bool, len(opts.RestrictTo))
		source = make([]traveldata.Airport, 0, len(opts.RestrictTo))
		for _, raw := range opts.RestrictTo {
			code := strings.ToUpper(strings.TrimSpace(raw))
			if code == "" || seen[code] {
				continue
			}
			seen[code] = true
			if ap, ok := traveldata.LookupAirportRecord(code); ok {
				source = append(source, ap)
			}
		}
	} else {
		source = traveldata.AllAirports()
	}

	var within []AirportChoice
	var outside []AirportChoice
	for _, ap := range source {
		if ap.Code == "" {
			continue
		}
		point := Point{Lat: ap.Lat, Lon: ap.Lon}
		if !point.Valid() {
			continue
		}
		choice := AirportChoice{
			Code:         ap.Code,
			Name:         ap.Name,
			City:         ap.City,
			MetroCode:    traveldata.AirportMetroCode(ap.Code),
			IANATimezone: ap.Timezone,
			Point:        point,
			GroundKm:     HaversineKm(p, point),
		}
		if choice.GroundKm <= maxKm {
			within = append(within, choice)
		} else {
			outside = append(outside, choice)
		}
	}

	byDistance := func(list []AirportChoice) {
		sort.Slice(list, func(i, j int) bool {
			if list[i].GroundKm != list[j].GroundKm {
				return list[i].GroundKm < list[j].GroundKm
			}
			return list[i].Code < list[j].Code
		})
	}
	byDistance(within)
	byDistance(outside)

	if len(within) == 0 {
		if len(outside) == 0 {
			return nil
		}
		within = outside[:1]
	}
	if len(within) > limit {
		within = within[:limit]
	}
	return within
}
