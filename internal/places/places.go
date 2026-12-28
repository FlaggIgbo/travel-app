// Package places turns free-text addresses and named places into coordinates,
// maps those coordinates onto viable airports, and estimates ground transfers
// between them.
//
// The package is deliberately deterministic and side-effect free apart from the
// optional HTTP geocoder: every derived number (distance, drive time, airport
// ranking) is computed in Go so that solver output is reproducible and testable.
// Costs are never invented — transfers are returned as "unpriced" unless a real
// fare provider supplied a price, or the caller explicitly opts into heuristic
// distance costing.
package places

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"sync"
	"time"
)

// ErrNoMatch reports that a geocoder had no confident match for a query.
var ErrNoMatch = errors.New("places: no match")

// Point is a WGS84 coordinate.
type Point struct {
	Lat float64 `json:"lat"`
	Lon float64 `json:"lon"`
}

// Valid reports whether the point carries usable coordinates.
func (p Point) Valid() bool {
	if math.IsNaN(p.Lat) || math.IsNaN(p.Lon) || math.IsInf(p.Lat, 0) || math.IsInf(p.Lon, 0) {
		return false
	}
	if p.Lat < -90 || p.Lat > 90 || p.Lon < -180 || p.Lon > 180 {
		return false
	}
	return p.Lat != 0 || p.Lon != 0
}

// Place is a geocoded address, landmark, neighborhood, or lodging candidate.
//
// Class/Type/Addresstype mirror OpenStreetMap tagging as returned by Nominatim and
// are what lets the solver answer "what actually is this named place?" — e.g. a
// building tagged tourism=hotel versus place=house versus building=apartments.
type Place struct {
	Query       string  `json:"query"`
	DisplayName string  `json:"displayName"`
	Point       Point   `json:"point"`
	Class       string  `json:"class,omitempty"`
	Type        string  `json:"type,omitempty"`
	Addresstype string  `json:"addresstype,omitempty"`
	HouseNumber string  `json:"houseNumber,omitempty"`
	Road        string  `json:"road,omitempty"`
	City        string  `json:"city,omitempty"`
	State       string  `json:"state,omitempty"`
	Postcode    string  `json:"postcode,omitempty"`
	Country     string  `json:"country,omitempty"`
	CountryCode string  `json:"countryCode,omitempty"`
	Importance  float64 `json:"importance,omitempty"`
	Source      string  `json:"source,omitempty"`
}

// AddrLine renders a compact human label ("5137 S Ellis Ave, Chicago") for leg
// endpoints and UI chips.
func (p Place) AddrLine() string {
	road := strings.TrimSpace(p.Road)
	if road == "" {
		road = strings.TrimSpace(p.DisplayName)
		if idx := strings.Index(road, ","); idx > 0 {
			road = strings.TrimSpace(road[:idx])
		}
	}
	if street := strings.TrimSpace(strings.TrimSpace(p.HouseNumber) + " " + road); street != "" {
		road = street
	}
	city := strings.TrimSpace(p.City)
	switch {
	case road != "" && city != "" && !strings.Contains(strings.ToLower(road), strings.ToLower(city)):
		return road + ", " + city
	case road != "":
		return road
	case city != "":
		return city
	default:
		return strings.TrimSpace(p.DisplayName)
	}
}

// LodgingKind classifies a resolved place for lodging purposes. It answers
// "is this actually a hotel?" without asking a user to self-identify, and never
// assumes a private address is a hotel.
func (p Place) LodgingKind() string {
	class := strings.ToLower(strings.TrimSpace(p.Class))
	typ := strings.ToLower(strings.TrimSpace(p.Type))
	addr := strings.ToLower(strings.TrimSpace(p.Addresstype))
	pick := func(values ...string) string {
		for _, v := range values {
			if v == "" {
				continue
			}
			switch v {
			case "hotel", "hostel", "motel", "guest_house", "guesthouse", "resort", "apartment_hotel":
				return "hotel"
			case "apartments", "apartment", "apartment_building", "flat":
				return "apartment"
			case "house", "detached", "residential", "house_building", "terrace":
				return "home"
			}
		}
		return ""
	}
	if kind := pick(typ, addr); kind != "" {
		return kind
	}
	// Only "accommodation" is unambiguously lodging; "tourism" also covers
	// museums, attractions, artworks, and viewpoints.
	if class == "accommodation" {
		return "hotel"
	}
	if class == "building" {
		// A building without a specific tag is a plausible short-term rental but we
		// will not claim it is a hotel.
		return "apartment"
	}
	return "unknown"
}

// Geocoder resolves free-text queries to places.
type Geocoder interface {
	Lookup(ctx context.Context, query string) (Place, error)
}

// HaversineKm returns the great-circle distance between two points in kilometres.
func HaversineKm(a, b Point) float64 {
	const earthRadiusKm = 6371.0088
	lat1 := a.Lat * math.Pi / 180
	lat2 := b.Lat * math.Pi / 180
	dLat := (b.Lat - a.Lat) * math.Pi / 180
	dLon := (b.Lon - a.Lon) * math.Pi / 180
	h := math.Sin(dLat/2)*math.Sin(dLat/2) +
		math.Cos(lat1)*math.Cos(lat2)*math.Sin(dLon/2)*math.Sin(dLon/2)
	return 2 * earthRadiusKm * math.Asin(math.Min(1, math.Sqrt(h)))
}

// placeCache is a bounded TTL cache. Nominatim's usage policy requires caching
// results, and repeated chat turns frequently re-ask for the same address.
type placeCache struct {
	mu    sync.Mutex
	ttl   time.Duration
	max   int
	items map[string]placeCacheEntry
	now   func() time.Time
}

type placeCacheEntry struct {
	place Place
	at    time.Time
}

func newPlaceCache(ttl time.Duration, max int, now func() time.Time) *placeCache {
	if ttl <= 0 {
		ttl = defaultPlaceCacheTTL
	}
	if max <= 0 {
		max = defaultPlaceCacheSize
	}
	if now == nil {
		now = time.Now
	}
	return &placeCache{ttl: ttl, max: max, items: make(map[string]placeCacheEntry), now: now}
}

func (c *placeCache) get(key string) (Place, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	entry, ok := c.items[key]
	if !ok {
		return Place{}, false
	}
	if c.now().Sub(entry.at) > c.ttl {
		delete(c.items, key)
		return Place{}, false
	}
	return entry.place, true
}

func (c *placeCache) put(key string, p Place) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.items) >= c.max {
		// Drop expired entries first; if none, drop an arbitrary one. The cache is a
		// latency optimisation, never a source of truth.
		now := c.now()
		dropped := false
		for k, v := range c.items {
			if now.Sub(v.at) > c.ttl {
				delete(c.items, k)
				dropped = true
			}
		}
		if !dropped {
			for k := range c.items {
				delete(c.items, k)
				break
			}
		}
	}
	c.items[key] = placeCacheEntry{place: p, at: c.now()}
}

// placeFlightGroup coalesces concurrent identical geocode lookups so a fan-out
// across scenarios hits Nominatim once per address, not once per scenario.
type placeFlightGroup struct {
	mu    sync.Mutex
	calls map[string]*placeFlightCall
}

type placeFlightCall struct {
	done  chan struct{}
	place Place
	err   error
}

func newPlaceFlightGroup() *placeFlightGroup {
	return &placeFlightGroup{calls: make(map[string]*placeFlightCall)}
}

const placeFlightTimeout = 15 * time.Second

func (g *placeFlightGroup) do(ctx context.Context, key string, fn func(context.Context) (Place, error)) (Place, error) {
	if g == nil {
		return fn(ctx)
	}
	g.mu.Lock()
	if call, ok := g.calls[key]; ok {
		g.mu.Unlock()
		select {
		case <-call.done:
			return call.place, call.err
		case <-ctx.Done():
			return Place{}, ctx.Err()
		}
	}
	call := &placeFlightCall{done: make(chan struct{})}
	g.calls[key] = call
	g.mu.Unlock()

	// Run on a detached context with a hard ceiling so one canceled caller
	// cannot poison other coalesced waiters, and always unblock waiters on panic.
	go func() {
		defer func() {
			if r := recover(); r != nil {
				call.err = fmt.Errorf("places: panic during lookup: %v", r)
			}
			close(call.done)
			g.mu.Lock()
			delete(g.calls, key)
			g.mu.Unlock()
		}()
		workCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), placeFlightTimeout)
		defer cancel()
		call.place, call.err = fn(workCtx)
	}()

	select {
	case <-call.done:
		return call.place, call.err
	case <-ctx.Done():
		return Place{}, ctx.Err()
	}
}

// formatCoord renders a coordinate pair for deep links.
func formatCoord(p Point) string {
	return fmt.Sprintf("%.6f,%.6f", p.Lat, p.Lon)
}
