package places

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	defaultNominatimBaseURL = "https://nominatim.openstreetmap.org"
	defaultNominatimAgent   = "travel-app/1.0 (+https://github.com/FlaggIgbo/travel-app)"
	// Nominatim's public usage policy is a hard 1 request/second ceiling. We keep a
	// little headroom so bursts from concurrent chat turns still comply.
	defaultNominatimMinGap = 1100 * time.Millisecond
	defaultPlaceCacheTTL   = 24 * time.Hour
	defaultPlaceCacheSize  = 2048
)

// NominatimOptions configures a NominatimClient. Every field is optional; the
// zero value talks to the public OSM endpoint with policy-compliant defaults.
type NominatimOptions struct {
	BaseURL     string
	UserAgent   string
	HTTPClient  *http.Client
	MinInterval time.Duration
	CacheTTL    time.Duration
	CacheSize   int
	Now         func() time.Time
}

// NominatimClient geocodes against Nominatim (OpenStreetMap). It enforces the
// 1 req/s policy, caches results, and de-duplicates concurrent identical queries.
type NominatimClient struct {
	baseURL     string
	userAgent   string
	client      *http.Client
	minInterval time.Duration
	cache       *placeCache
	flights     *placeFlightGroup
	now         func() time.Time

	rateMu      sync.Mutex
	lastRequest time.Time
}

// NewNominatimClient builds a client with defaults applied.
func NewNominatimClient(opts NominatimOptions) *NominatimClient {
	base := strings.TrimRight(strings.TrimSpace(opts.BaseURL), "/")
	if base == "" {
		base = defaultNominatimBaseURL
	}
	agent := strings.TrimSpace(opts.UserAgent)
	if agent == "" {
		agent = strings.TrimSpace(os.Getenv("NOMINATIM_USER_AGENT"))
	}
	if agent == "" {
		agent = defaultNominatimAgent
	}
	client := opts.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 8 * time.Second}
	}
	minGap := opts.MinInterval
	if minGap <= 0 {
		minGap = defaultNominatimMinGap
	}
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	return &NominatimClient{
		baseURL:     base,
		userAgent:   agent,
		client:      client,
		minInterval: minGap,
		cache:       newPlaceCache(opts.CacheTTL, opts.CacheSize, now),
		flights:     newPlaceFlightGroup(),
		now:         now,
	}
}

// GeocoderFromEnv returns a Nominatim-backed geocoder when geocoding is configured
// for this deployment.
//
// The public Nominatim endpoint forbids production bulk usage, so in ENV=production
// geocoding stays off unless a dedicated endpoint is supplied. When it is off, the
// solver still expands flights; ground legs are emitted as explicitly unresolved
// instead of guessing coordinates.
func GeocoderFromEnv() (Geocoder, bool) {
	base := strings.TrimRight(strings.TrimSpace(os.Getenv("NOMINATIM_BASE_URL")), "/")
	enabled := strings.EqualFold(strings.TrimSpace(os.Getenv("PLACES_GEOCODER_ENABLED")), "true")
	if base == "" {
		if strings.EqualFold(strings.TrimSpace(os.Getenv("ENV")), "production") && !enabled {
			return nil, false
		}
		base = defaultNominatimBaseURL
	}
	return NewNominatimClient(NominatimOptions{
		BaseURL:   base,
		UserAgent: os.Getenv("NOMINATIM_USER_AGENT"),
	}), true
}

// Lookup resolves the single best match for a free-text query.
func (c *NominatimClient) Lookup(ctx context.Context, query string) (Place, error) {
	q := strings.TrimSpace(query)
	if q == "" {
		return Place{}, ErrNoMatch
	}
	key := "lookup:" + strings.ToLower(q)
	if p, ok := c.cache.get(key); ok {
		return p, nil
	}
	return c.flights.do(ctx, key, func(workCtx context.Context) (Place, error) {
		var best Place
		var found bool
		for _, candidate := range fallbackGeocodeQueries(q) {
			results, err := c.search(workCtx, candidate, 5)
			if err != nil {
				return Place{}, err
			}
			if p, ok := pickBestPlace(candidate, results); ok {
				best, found = p, true
				break
			}
		}
		if !found {
			return Place{}, fmt.Errorf("%w: %q", ErrNoMatch, q)
		}
		best.Query = q
		best.Source = "nominatim"
		c.cache.put(key, best)
		return best, nil
	})
}

// Reverse resolves coordinates back to the nearest addressable place.
func (c *NominatimClient) Reverse(ctx context.Context, p Point) (Place, error) {
	if !p.Valid() {
		return Place{}, ErrNoMatch
	}
	params := url.Values{
		"format":         {"jsonv2"},
		"lat":            {strconv.FormatFloat(p.Lat, 'f', 6, 64)},
		"lon":            {strconv.FormatFloat(p.Lon, 'f', 6, 64)},
		"addressdetails": {"1"},
		"zoom":           {"18"},
	}
	body, err := c.get(ctx, "/reverse", params)
	if err != nil {
		return Place{}, err
	}
	var raw nominatimResult
	if err := json.Unmarshal(body, &raw); err != nil {
		return Place{}, fmt.Errorf("places: decode reverse response: %w", err)
	}
	place := raw.toPlace()
	if !place.Point.Valid() {
		return Place{}, ErrNoMatch
	}
	place.Source = "nominatim"
	return place, nil
}

func (c *NominatimClient) search(ctx context.Context, query string, limit int) ([]Place, error) {
	if limit <= 0 {
		limit = 5
	}
	params := url.Values{
		"q":               {query},
		"format":          {"jsonv2"},
		"addressdetails":  {"1"},
		"limit":           {strconv.Itoa(limit)},
		"accept-language": {"en"},
	}
	body, err := c.get(ctx, "/search", params)
	if err != nil {
		return nil, err
	}
	var raws []nominatimResult
	if err := json.Unmarshal(body, &raws); err != nil {
		return nil, fmt.Errorf("places: decode search response: %w", err)
	}
	out := make([]Place, 0, len(raws))
	for _, raw := range raws {
		p := raw.toPlace()
		if !p.Point.Valid() {
			continue
		}
		p.Source = "nominatim"
		out = append(out, p)
	}
	return out, nil
}

func (c *NominatimClient) get(ctx context.Context, path string, params url.Values) ([]byte, error) {
	if err := c.waitTurn(ctx); err != nil {
		return nil, err
	}
	endpoint := c.baseURL + path + "?" + params.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	// Nominatim requires an identifiable User-Agent; requests without one are blocked.
	req.Header.Set("User-Agent", c.userAgent)
	req.Header.Set("Accept", "application/json")

	resp, err := c.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("places: nominatim request failed: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, fmt.Errorf("places: read nominatim response: %w", err)
	}
	if resp.StatusCode == http.StatusTooManyRequests {
		return nil, fmt.Errorf("places: nominatim rate limited (HTTP 429)")
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("places: nominatim HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	return body, nil
}

// waitTurn serialises outbound requests to respect the provider rate limit.
func (c *NominatimClient) waitTurn(ctx context.Context) error {
	c.rateMu.Lock()
	defer c.rateMu.Unlock()

	now := c.now()
	if !c.lastRequest.IsZero() {
		if wait := c.lastRequest.Add(c.minInterval).Sub(now); wait > 0 {
			timer := time.NewTimer(wait)
			defer timer.Stop()
			select {
			case <-timer.C:
			case <-ctx.Done():
				return ctx.Err()
			}
		}
	}
	c.lastRequest = c.now()
	return nil
}

type nominatimResult struct {
	PlaceID     int64   `json:"place_id"`
	Lat         string  `json:"lat"`
	Lon         string  `json:"lon"`
	Category    string  `json:"category"`
	Class       string  `json:"class"`
	Type        string  `json:"type"`
	Addresstype string  `json:"addresstype"`
	DisplayName string  `json:"display_name"`
	Importance  float64 `json:"importance"`
	Address     struct {
		HouseNumber   string `json:"house_number"`
		Road          string `json:"road"`
		Pedestrian    string `json:"pedestrian"`
		Neighbourhood string `json:"neighbourhood"`
		Suburb        string `json:"suburb"`
		City          string `json:"city"`
		Town          string `json:"town"`
		Village       string `json:"village"`
		Municipality  string `json:"municipality"`
		County        string `json:"county"`
		State         string `json:"state"`
		Postcode      string `json:"postcode"`
		Country       string `json:"country"`
		CountryCode   string `json:"country_code"`
	} `json:"address"`
}

func (r nominatimResult) toPlace() Place {
	lat, errLat := strconv.ParseFloat(strings.TrimSpace(r.Lat), 64)
	lon, errLon := strconv.ParseFloat(strings.TrimSpace(r.Lon), 64)
	if errLat != nil || errLon != nil {
		return Place{}
	}
	class := strings.TrimSpace(r.Class)
	if class == "" {
		class = strings.TrimSpace(r.Category)
	}
	road := strings.TrimSpace(r.Address.Road)
	if road == "" {
		road = strings.TrimSpace(r.Address.Pedestrian)
	}
	city := firstNonEmpty(r.Address.City, r.Address.Town, r.Address.Village, r.Address.Municipality, r.Address.Suburb)
	return Place{
		DisplayName: strings.TrimSpace(r.DisplayName),
		Point:       Point{Lat: lat, Lon: lon},
		Class:       class,
		Type:        strings.TrimSpace(r.Type),
		Addresstype: strings.TrimSpace(r.Addresstype),
		HouseNumber: strings.TrimSpace(r.Address.HouseNumber),
		Road:        road,
		City:        city,
		State:       strings.TrimSpace(r.Address.State),
		Postcode:    strings.TrimSpace(r.Address.Postcode),
		Country:     strings.TrimSpace(r.Address.Country),
		CountryCode: strings.ToUpper(strings.TrimSpace(r.Address.CountryCode)),
		Importance:  r.Importance,
	}
}

// pickBestPlace chooses among Nominatim candidates. Street addresses win over
// administrative boundaries, and a candidate whose house number matches the query
// wins over generic neighborhood hits — "233 S Wacker Dr" must not resolve to
// "Wacker Drive, Chicago" or to the city of Chicago.
func pickBestPlace(query string, results []Place) (Place, bool) {
	if len(results) == 0 {
		return Place{}, false
	}
	wantHouse := leadingHouseNumber(query)

	bestScore := -1.0
	var best Place
	found := false
	for _, p := range results {
		score := p.Importance
		switch strings.ToLower(p.Class) {
		case "boundary", "place":
			score -= 0.35
			if strings.EqualFold(p.Addresstype, "city") || strings.EqualFold(p.Addresstype, "administrative") {
				score -= 0.2
			}
		case "building", "amenity", "tourism", "office", "shop", "highway":
			score += 0.25
		}
		if wantHouse != "" && p.HouseNumber == wantHouse {
			score += 0.8
		}
		if p.HouseNumber != "" {
			score += 0.1
		}
		if score > bestScore {
			best, bestScore = p, score
			found = true
		}
	}
	return best, found
}

var (
	houseNumberPattern = regexp.MustCompile(`^[0-9]+(?:-[0-9]+)?$`)
	unitSegmentPattern = regexp.MustCompile(`(?i)^(?:(?:apt|apartment|suite|ste|unit|floor|fl|room|rm|bldg|building)\b\.?\s*[\w-]*|(?:\d+(?:st|nd|rd|th)\s+(?:floor|fl)\b\.?)|#\s*[\w-]+)$`)
)

func leadingHouseNumber(query string) string {
	fields := strings.Fields(strings.TrimSpace(query))
	if len(fields) == 0 {
		return ""
	}
	token := strings.Trim(fields[0], "#,")
	if !houseNumberPattern.MatchString(token) {
		return ""
	}
	return token
}

// fallbackGeocodeQueries returns the verbatim query followed by progressively
// cleaned fallbacks for common Nominatim miss patterns:
//  1. Verbatim query (e.g. "350 5th Ave, 5th Floor, New York").
//  2. Unit/floor/suite segments stripped (e.g. "350 5th Ave, New York").
//  3. Leading property name stripped when followed by a street address
//     (e.g. "The Cedar, 12-34 45th Ave, Forest Hills" -> "12-34 45th Ave, Forest Hills").
func fallbackGeocodeQueries(raw string) []string {
	q := strings.TrimSpace(raw)
	if q == "" {
		return nil
	}
	seen := map[string]bool{strings.ToLower(q): true}
	out := []string{q}
	add := func(cand string) {
		c := strings.TrimSpace(cand)
		if c == "" {
			return
		}
		k := strings.ToLower(c)
		if seen[k] {
			return
		}
		seen[k] = true
		out = append(out, c)
	}

	strippedUnits := stripUnitSegments(q)
	add(strippedUnits)

	if streetOnly := stripLeadingPlaceName(strippedUnits); streetOnly != "" {
		add(streetOnly)
	}
	if streetOnlyRaw := stripLeadingPlaceName(q); streetOnlyRaw != "" {
		add(streetOnlyRaw)
	}
	return out
}

func stripUnitSegments(query string) string {
	parts := strings.Split(query, ",")
	if len(parts) <= 1 {
		return query
	}
	kept := make([]string, 0, len(parts))
	for _, part := range parts {
		trimmed := strings.TrimSpace(part)
		if trimmed == "" || unitSegmentPattern.MatchString(trimmed) {
			continue
		}
		kept = append(kept, trimmed)
	}
	return strings.Join(kept, ", ")
}

func stripLeadingPlaceName(query string) string {
	parts := strings.Split(query, ",")
	if len(parts) < 2 {
		return ""
	}
	first := strings.TrimSpace(parts[0])
	second := strings.TrimSpace(parts[1])
	if leadingHouseNumber(first) != "" {
		return ""
	}
	if leadingHouseNumber(second) == "" {
		return ""
	}
	rest := make([]string, 0, len(parts)-1)
	for _, part := range parts[1:] {
		if trimmed := strings.TrimSpace(part); trimmed != "" {
			rest = append(rest, trimmed)
		}
	}
	return strings.Join(rest, ", ")
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if trimmed := strings.TrimSpace(v); trimmed != "" {
			return trimmed
		}
	}
	return ""
}
