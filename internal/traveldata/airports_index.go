package traveldata

import (
	"bytes"
	"compress/gzip"
	_ "embed"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strings"
)

//go:embed data/airports.json.gz
var embeddedAirportsGZ []byte

type embeddedAirportRecord struct {
	Code     string   `json:"c"`
	Name     string   `json:"n"`
	City     string   `json:"ct"`
	CityCode string   `json:"cc"`
	Country  string   `json:"co"`
	Lat      float64  `json:"la,omitempty"`
	Lon      float64  `json:"lo,omitempty"`
	Timezone string   `json:"tz,omitempty"`
	Rank     float64  `json:"r,omitempty"`
	Aliases  []string `json:"a,omitempty"`
}

type embeddedDatasetPayload struct {
	GeneratedAt string                  `json:"generatedAt"`
	Sources     []string                `json:"sources"`
	Airports    []embeddedAirportRecord `json:"airports"`
}

// AirportSearchGroup represents a KAYAK-style metro or single-airport search result.
type AirportSearchGroup struct {
	Code     string    `json:"code"`
	City     string    `json:"city"`
	Country  string    `json:"country"`
	IsMetro  bool      `json:"isMetro"`
	Airports []Airport `json:"airports"`
}

var (
	globalAirports    map[string]embeddedAirportRecord
	globalCityGroups  map[string][]embeddedAirportRecord
	globalCityByName  map[string]string // lowercase city/alias -> CityCode
	globalSearchList        []embeddedAirportRecord
	globalAllAirportsSorted []Airport
	globalDatasetMeta       struct {
		GeneratedAt string
		Count       int
	}
)

func init() {
	loadEmbeddedAirports()
}

func loadEmbeddedAirports() {
	globalAirports = make(map[string]embeddedAirportRecord, 5500)
	globalCityGroups = make(map[string][]embeddedAirportRecord, 4000)
	globalCityByName = make(map[string]string, 8000)

	if len(embeddedAirportsGZ) == 0 {
		return
	}
	gz, err := gzip.NewReader(bytes.NewReader(embeddedAirportsGZ))
	if err != nil {
		return
	}
	defer gz.Close()

	var payload embeddedDatasetPayload
	if err := json.NewDecoder(gz).Decode(&payload); err != nil {
		return
	}

	globalDatasetMeta.GeneratedAt = payload.GeneratedAt
	globalDatasetMeta.Count = len(payload.Airports)
	globalSearchList = payload.Airports

	// Track best rank per city name so major cities win collisions (e.g. "London" -> LON, not London ON).
	cityNameRank := make(map[string]float64, 8000)

	for _, rec := range payload.Airports {
		code := strings.ToUpper(strings.TrimSpace(rec.Code))
		if code == "" {
			continue
		}
		cc := strings.ToUpper(strings.TrimSpace(rec.CityCode))
		if cc == "" {
			cc = code
		}
		rec.Code = code
		rec.CityCode = cc
		globalAirports[code] = rec
		globalCityGroups[cc] = append(globalCityGroups[cc], rec)

		registerCityName := func(raw string, rank float64) {
			key := strings.ToLower(strings.TrimSpace(raw))
			if len(key) < 3 {
				return
			}
			if prev, ok := cityNameRank[key]; !ok || rank > prev {
				cityNameRank[key] = rank
				globalCityByName[key] = cc
			}
		}

		// Slight boost if airport code matches its city code (e.g. BOM for Mumbai).
		effectiveRank := rec.Rank
		if rec.Code == rec.CityCode {
			effectiveRank += 0.05
		}
		registerCityName(rec.City, effectiveRank)
		for _, alias := range rec.Aliases {
			registerCityName(alias, effectiveRank-0.02)
		}
	}

	// Sort each city's constituent airports: exact city-code match or highest rank first.
	for cc, list := range globalCityGroups {
		sort.SliceStable(list, func(i, j int) bool {
			iPrimary := list[i].Code == cc
			jPrimary := list[j].Code == cc
			if iPrimary != jPrimary {
				return iPrimary
			}
			if list[i].Rank != list[j].Rank {
				return list[i].Rank > list[j].Rank
			}
			return list[i].Code < list[j].Code
		})
		globalCityGroups[cc] = list
	}

	sorted := make([]Airport, 0, len(globalAirports))
	for _, rec := range globalAirports {
		sorted = append(sorted, recordToAirport(rec))
	}
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Code < sorted[j].Code })
	globalAllAirportsSorted = sorted
}

func recordToAirport(r embeddedAirportRecord) Airport {
	return Airport{
		Code:     r.Code,
		Name:     r.Name,
		City:     r.City,
		CityCode: r.CityCode,
		Country:  r.Country,
		Timezone: r.Timezone,
		Lat:      r.Lat,
		Lon:      r.Lon,
	}
}

// LookupAirportRecord returns full embedded metadata (including IANA timezone and city code)
// for a 3-letter IATA airport code.
func LookupAirportRecord(code string) (Airport, bool) {
	return globalGetAirport(code)
}

// LookupCityGroup returns the city/metro code and constituent airports for a city code or name.
func LookupCityGroup(cityOrCode string) (string, []Airport) {
	return globalResolveCity(cityOrCode)
}

func globalGetAirport(code string) (Airport, bool) {
	rec, ok := globalAirports[strings.ToUpper(strings.TrimSpace(code))]
	if !ok {
		return Airport{}, false
	}
	return recordToAirport(rec), true
}

func globalResolveCity(cityOrCode string) (string, []Airport) {
	q := strings.TrimSpace(cityOrCode)
	if q == "" {
		return "", nil
	}
	upper := strings.ToUpper(q)

	// 1. Direct metro/city code match (e.g. "BOM", "NYC", "LON").
	if group, ok := globalCityGroups[upper]; ok && len(group) > 0 {
		// If the user typed a specific airport code that belongs to a multi-airport metro
		// (e.g. "NMI" or "JFK") and that code != CityCode, return just that airport.
		if ap, isAp := globalAirports[upper]; isAp && ap.CityCode != upper {
			return ap.Code, []Airport{recordToAirport(ap)}
		}
		out := make([]Airport, 0, len(group))
		for _, r := range group {
			out = append(out, recordToAirport(r))
		}
		return upper, out
	}

	// 2. Specific airport code match (e.g. "NMI", "JFK", "LGA").
	if rec, ok := globalAirports[upper]; ok {
		return rec.Code, []Airport{recordToAirport(rec)}
	}

	// 3. City name or alias match (e.g. "Mumbai", "Bombay", "Bengaluru").
	if cc, ok := globalCityByName[strings.ToLower(q)]; ok {
		if group, ok := globalCityGroups[cc]; ok && len(group) > 0 {
			out := make([]Airport, 0, len(group))
			for _, r := range group {
				out = append(out, recordToAirport(r))
			}
			return cc, out
		}
	}

	return "", nil
}

// AllAirports returns every embedded airport record (with coordinates when known),
// sorted by IATA code for deterministic iteration. Callers must treat the returned
// slice as read-only.
func AllAirports() []Airport {
	return globalAllAirportsSorted
}

// AirportMetroCode returns the metro/city group code for an airport code, falling back
// to the airport code itself when the airport has no multi-airport grouping.
func AirportMetroCode(code string) string {
	upper := strings.ToUpper(strings.TrimSpace(code))
	if rec, ok := globalAirports[upper]; ok && rec.CityCode != "" {
		return rec.CityCode
	}
	return upper
}

// SearchAirports performs fast in-memory prefix/substring search over all embedded commercial
// airports and returns KAYAK-style grouped results (metro "All airports" + constituent airports).
func SearchAirports(query string, limit int) []AirportSearchGroup {
	q := strings.TrimSpace(query)
	if q == "" {
		return nil
	}
	if limit <= 0 {
		limit = 6
	}
	if limit > 15 {
		limit = 15
	}

	qLower := strings.ToLower(q)
	qUpper := strings.ToUpper(q)

	// Check curated city aliases first (e.g. "new york city" -> "NYC").
	aliasCityCode := ""
	if mapped, ok := cityAliases[qLower]; ok {
		aliasCityCode = mapped
	} else if mapped, ok := globalCityByName[qLower]; ok {
		aliasCityCode = mapped
	}

	type scoredGroup struct {
		cityCode string
		score    float64
		matched  []embeddedAirportRecord
	}

	byCity := make(map[string]*scoredGroup)

	addMatch := func(rec embeddedAirportRecord, score float64) {
		sg, ok := byCity[rec.CityCode]
		if !ok {
			sg = &scoredGroup{cityCode: rec.CityCode, score: score}
			byCity[rec.CityCode] = sg
		} else if score > sg.score {
			sg.score = score
		}
		sg.matched = append(sg.matched, rec)
	}

	for _, rec := range globalSearchList {
		score := 0.0
		codeUpper := rec.Code
		ccUpper := rec.CityCode
		cityLower := strings.ToLower(rec.City)
		nameLower := strings.ToLower(rec.Name)

		switch {
		case codeUpper == qUpper:
			score = 1000 + rec.Rank*100
		case ccUpper == qUpper || (aliasCityCode != "" && ccUpper == aliasCityCode):
			score = 950 + rec.Rank*100
		case strings.HasPrefix(cityLower, qLower):
			score = 800 + rec.Rank*150
		case strings.HasPrefix(codeUpper, qUpper) && len(qUpper) <= 3:
			score = 720 + rec.Rank*100
		case strings.HasPrefix(nameLower, qLower):
			score = 650 + rec.Rank*120
		default:
			matchedAlias := false
			for _, a := range rec.Aliases {
				al := strings.ToLower(a)
				if al == qLower {
					score = 880 + rec.Rank*120
					matchedAlias = true
					break
				}
				if strings.HasPrefix(al, qLower) {
					score = 700 + rec.Rank*120
					matchedAlias = true
					break
				}
			}
			if !matchedAlias {
				if strings.Contains(cityLower, qLower) {
					score = 500 + rec.Rank*150
				} else if strings.Contains(nameLower, qLower) {
					score = 400 + rec.Rank*150
				}
			}
		}

		if score > 0 {
			addMatch(rec, score)
		}
	}

	groups := make([]*scoredGroup, 0, len(byCity))
	for _, sg := range byCity {
		groups = append(groups, sg)
	}
	sort.Slice(groups, func(i, j int) bool {
		if groups[i].score != groups[j].score {
			return groups[i].score > groups[j].score
		}
		return groups[i].cityCode < groups[j].cityCode
	})
	if len(groups) > limit {
		groups = groups[:limit]
	}

	out := make([]AirportSearchGroup, 0, len(groups))
	for _, sg := range groups {
		allInCity := globalCityGroups[sg.cityCode]
		if len(allInCity) == 0 {
			allInCity = sg.matched
		}
		// Cap constituent airports displayed under one metro to the top 5 most popular.
		if len(allInCity) > 5 {
			allInCity = allInCity[:5]
		}
		aps := make([]Airport, 0, len(allInCity))
		for _, r := range allInCity {
			aps = append(aps, recordToAirport(r))
		}
		cityName := aps[0].City
		country := aps[0].Country
		out = append(out, AirportSearchGroup{
			Code:     sg.cityCode,
			City:     cityName,
			Country:  country,
			IsMetro:  len(aps) > 1,
			Airports: aps,
		})
	}
	return out
}

// EstimateFlightDuration returns a realistic estimated nonstop flight block time
// between two IATA airport codes using great-circle distance from embedded coordinates.
func EstimateFlightDuration(origCode, dstCode string) string {
	o, ok1 := globalAirports[strings.ToUpper(strings.TrimSpace(origCode))]
	d, ok2 := globalAirports[strings.ToUpper(strings.TrimSpace(dstCode))]
	if !ok1 || !ok2 || (o.Lat == 0 && o.Lon == 0) || (d.Lat == 0 && d.Lon == 0) {
		return ""
	}
	km := haversineKm(o.Lat, o.Lon, d.Lat, d.Lon)
	if km < 20 {
		return ""
	}
	// Cruise ~820 km/h + 35 min taxi/climb/descent overhead, rounded to nearest 5 min.
	mins := int(math.Round((km/820.0*60.0+35.0)/5.0)) * 5
	h := mins / 60
	m := mins % 60
	if h > 0 && m > 0 {
		return fmt.Sprintf("~%dh %dm", h, m)
	}
	if h > 0 {
		return fmt.Sprintf("~%dh", h)
	}
	return fmt.Sprintf("~%dm", m)
}

func haversineKm(lat1, lon1, lat2, lon2 float64) float64 {
	const earthR = 6371.0
	dLat := (lat2 - lat1) * math.Pi / 180
	dLon := (lon2 - lon1) * math.Pi / 180
	a := math.Sin(dLat/2)*math.Sin(dLat/2) +
		math.Cos(lat1*math.Pi/180)*math.Cos(lat2*math.Pi/180)*math.Sin(dLon/2)*math.Sin(dLon/2)
	return earthR * 2 * math.Atan2(math.Sqrt(a), math.Sqrt(1-a))
}
