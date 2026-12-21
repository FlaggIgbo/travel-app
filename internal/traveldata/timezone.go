package traveldata

import (
	"fmt"
	"strings"
	"time"
)

// LocationResolution describes the resolved timezone and metro grouping key for a travel hub or city.
type LocationResolution struct {
	Code         string `json:"code"`
	Name         string `json:"name,omitempty"`
	CityCode     string `json:"cityCode"`
	IANATimezone string `json:"ianaTimezone"`
	Kind         string `json:"kind"`   // "airport" | "station" | "city"
	Source       string `json:"source"` // "airports_dataset" | "seed_stations" | "city_group"
}

type stationEntry struct {
	Code     string
	Name     string
	CityCode string
	Timezone string
}

// initialStations provides immediate V1 coverage for major rail/bus hubs and seed locations
// before the full offline station registry (stations.json.gz) is synced.
var initialStations = map[string]stationEntry{
	"NYP":  {Code: "NYP", Name: "New York Penn Station", CityCode: "NYC", Timezone: "America/New_York"},
	"WAS":  {Code: "WAS", Name: "Washington Union Station", CityCode: "WAS", Timezone: "America/New_York"},
	"XPG":  {Code: "XPG", Name: "Paris Gare du Nord", CityCode: "PAR", Timezone: "Europe/Paris"},
	"STP":  {Code: "STP", Name: "London St Pancras Intl", CityCode: "LON", Timezone: "Europe/London"},
	"QQS":  {Code: "QQS", Name: "London St Pancras Intl", CityCode: "LON", Timezone: "Europe/London"},
	"PABT": {Code: "PABT", Name: "New York Port Authority", CityCode: "NYC", Timezone: "America/New_York"},
	"BOS":  {Code: "BOS", Name: "Boston South Station", CityCode: "BOS", Timezone: "America/New_York"},
	"SEA":  {Code: "SEA", Name: "Seattle Greyhound Station", CityCode: "SEA", Timezone: "America/Los_Angeles"},
	"VAC":  {Code: "VAC", Name: "Vancouver Pacific Central", CityCode: "YVR", Timezone: "America/Vancouver"},
	"TYO":  {Code: "TYO", Name: "Tokyo City Center", CityCode: "TYO", Timezone: "Asia/Tokyo"},
	"LON":  {Code: "LON", Name: "London", CityCode: "LON", Timezone: "Europe/London"},
	"NYC":  {Code: "NYC", Name: "New York", CityCode: "NYC", Timezone: "America/New_York"},
	"PAR":  {Code: "PAR", Name: "Paris", CityCode: "PAR", Timezone: "Europe/Paris"},
}

var ianaShortLabel = map[string]string{
	"America/New_York":    "ET",
	"America/Toronto":     "ET",
	"America/Chicago":     "CT",
	"America/Mexico_City": "CT",
	"America/Denver":      "MT",
	"America/Phoenix":     "MT",
	"America/Los_Angeles": "PT",
	"America/Vancouver":   "PT",
	"America/Anchorage":   "AKT",
	"Pacific/Honolulu":    "HT",
	"Europe/London":       "GMT",
	"Europe/Dublin":       "GMT",
	"Europe/Lisbon":       "WET",
	"Europe/Paris":        "CET",
	"Europe/Berlin":       "CET",
	"Europe/Amsterdam":    "CET",
	"Europe/Madrid":       "CET",
	"Europe/Rome":         "CET",
	"Europe/Zurich":       "CET",
	"Europe/Istanbul":     "TRT",
	"Asia/Dubai":          "GST",
	"Asia/Qatar":          "AST",
	"Asia/Tokyo":          "JST",
	"Asia/Seoul":          "KST",
	"Asia/Singapore":      "SGT",
	"Asia/Hong_Kong":      "HKT",
	"Asia/Taipei":         "CST",
	"Asia/Shanghai":       "CST",
	"Australia/Sydney":    "AET",
	"America/Sao_Paulo":   "BRT",
}

// optionalExternalStationResolver allows an external station registry (e.g. stations.json.gz)
// to plug in non-airport station resolution without creating a circular dependency.
var optionalExternalStationResolver func(code, nameOrCity string) (LocationResolution, bool)

// ResolveLocation resolves an airport IATA code, rail/bus station code, or city/metro name
// into an IANA timezone and canonical metro CityCode.
func ResolveLocation(code, nameOrCity string) (LocationResolution, bool) {
	return ResolveLocationForType("", code, nameOrCity)
}

// ResolveLocationForType resolves a location taking booking type ("flight", "train", "bus", "hotel", etc.)
// into account so rail/bus station codes (like STP = London St Pancras) don't collide with minor IATA airports.
func ResolveLocationForType(bookingType, code, nameOrCity string) (LocationResolution, bool) {
	upper := strings.ToUpper(strings.TrimSpace(code))
	normType := strings.ToLower(strings.TrimSpace(bookingType))
	preferStation := normType == "train" || normType == "bus"
	preferCity := normType == "hotel" || normType == "airbnb" || normType == "homestay"

	lookupStation := func() (LocationResolution, bool) {
		if optionalExternalStationResolver != nil {
			if res, ok := optionalExternalStationResolver(upper, nameOrCity); ok && res.IANATimezone != "" {
				return res, true
			}
		}
		if upper != "" {
			if st, ok := initialStations[upper]; ok {
				return LocationResolution{
					Code:         st.Code,
					Name:         st.Name,
					CityCode:     st.CityCode,
					IANATimezone: st.Timezone,
					Kind:         "station",
					Source:       "seed_stations",
				}, true
			}
		}
		return LocationResolution{}, false
	}

	lookupAirport := func() (LocationResolution, bool) {
		if upper == "" {
			return LocationResolution{}, false
		}
		if ap, ok := LookupAirportRecord(upper); ok && ap.Timezone != "" {
			cc := ap.CityCode
			if cc == "" {
				cc = ap.Code
			}
			return LocationResolution{
				Code:         ap.Code,
				Name:         ap.Name,
				CityCode:     cc,
				IANATimezone: ap.Timezone,
				Kind:         "airport",
				Source:       "airports_dataset",
			}, true
		}
		return LocationResolution{}, false
	}

	if preferStation {
		if res, ok := lookupStation(); ok {
			return res, true
		}
		if res, ok := lookupAirport(); ok {
			return res, true
		}
	} else if preferCity {
		if res, ok := lookupCityOrName(upper, nameOrCity); ok {
			return res, true
		}
		if res, ok := lookupStation(); ok {
			return res, true
		}
		if res, ok := lookupAirport(); ok {
			return res, true
		}
	} else {
		apRes, hasAP := lookupAirport()
		stRes, hasST := lookupStation()
		if hasAP && hasST && strings.TrimSpace(nameOrCity) != "" {
			lowerName := strings.ToLower(nameOrCity)
			stWords := strings.Fields(strings.ToLower(stRes.Name))
			apWords := strings.Fields(strings.ToLower(apRes.Name))
			stHits, apHits := 0, 0
			for _, w := range stWords {
				if len(w) >= 3 && strings.Contains(lowerName, w) {
					stHits++
				}
			}
			for _, w := range apWords {
				if len(w) >= 3 && strings.Contains(lowerName, w) {
					apHits++
				}
			}
			if stHits > apHits {
				return stRes, true
			}
		}
		if hasAP {
			return apRes, true
		}
		if hasST {
			return stRes, true
		}
	}

	if res, ok := lookupCityOrName(upper, nameOrCity); ok {
		return res, true
	}

	return LocationResolution{}, false
}

func lookupCityOrName(upperCode, nameOrCity string) (LocationResolution, bool) {
	// Resolve metro code or city name via embedded city groups (e.g. "LON", "TYO", "Tokyo").
	for _, candidate := range []string{upperCode, strings.TrimSpace(nameOrCity)} {
		if candidate == "" {
			continue
		}
		if cc, aps := LookupCityGroup(candidate); cc != "" && len(aps) > 0 {
			for _, ap := range aps {
				if ap.Timezone != "" {
					metro := ap.CityCode
					if metro == "" {
						metro = cc
					}
					return LocationResolution{
						Code:         cc,
						Name:         ap.City,
						CityCode:     metro,
						IANATimezone: ap.Timezone,
						Kind:         "city",
						Source:       "city_group",
					}, true
				}
			}
		}
	}

	// Token fallback for descriptive names like "London Kensington" or "Park Hyatt Tokyo, Shinjuku".
	if trimmed := strings.TrimSpace(nameOrCity); trimmed != "" {
		cleaned := strings.NewReplacer(",", " ", "/", " ", "-", " ").Replace(trimmed)
		for _, tok := range strings.Fields(cleaned) {
			if len(tok) < 3 {
				continue
			}
			if cc, aps := LookupCityGroup(tok); cc != "" && len(aps) > 0 {
				for _, ap := range aps {
					if ap.Timezone != "" {
						metro := ap.CityCode
						if metro == "" {
							metro = cc
						}
						return LocationResolution{
							Code:         cc,
							Name:         ap.City,
							CityCode:     metro,
							IANATimezone: ap.Timezone,
							Kind:         "city",
							Source:       "city_group",
						}, true
					}
				}
			}
		}
	}

	return LocationResolution{}, false
}

// ResolveIANATimezone returns the IANA timezone string for a location code / name,
// preferring an explicit override when valid.
func ResolveIANATimezone(explicitTZ, code, nameOrCity string) string {
	cleanTZ := strings.TrimPrefix(strings.TrimSpace(explicitTZ), ":")
	if cleanTZ != "" {
		if _, err := time.LoadLocation(cleanTZ); err == nil {
			return cleanTZ
		}
	}
	if res, ok := ResolveLocation(code, nameOrCity); ok {
		return res.IANATimezone
	}
	return ""
}

// NormalizeLocalTimestamp converts a naive local wall-clock timestamp (e.g. "2026-12-18 19:30"
// or "2026-12-18T19:30") into a canonical RFC3339 UTC instant using ianaTZ.
// If localStr already carries an explicit offset/Z, it is converted directly to UTC.
func NormalizeLocalTimestamp(localStr, ianaTZ string) (utcISO string, localWallClock string, resolvedTZ string, err error) {
	raw := strings.TrimSpace(localStr)
	if raw == "" {
		return "", "", strings.TrimSpace(ianaTZ), fmt.Errorf("empty timestamp")
	}

	// Check if caller already supplied an RFC3339 instant with offset/Z.
	if t, parseErr := time.Parse(time.RFC3339, raw); parseErr == nil {
		utc := t.UTC()
		tz := strings.TrimPrefix(strings.TrimSpace(ianaTZ), ":")
		if tz != "" {
			if loc, locErr := time.LoadLocation(tz); locErr == nil {
				return utc.Format(time.RFC3339), utc.In(loc).Format("2006-01-02 15:04"), tz, nil
			}
		}
		return utc.Format(time.RFC3339), utc.Format("2006-01-02 15:04"), "UTC", nil
	}

	tz := strings.TrimPrefix(strings.TrimSpace(ianaTZ), ":")
	if tz == "" {
		return "", raw, "", fmt.Errorf("missing IANA timezone for local timestamp %q", raw)
	}
	loc, err := time.LoadLocation(tz)
	if err != nil {
		return "", raw, tz, fmt.Errorf("invalid IANA timezone %q: %w", tz, err)
	}

	layouts := []string{
		"2006-01-02 15:04:05",
		"2006-01-02T15:04:05",
		"2006-01-02 15:04",
		"2006-01-02T15:04",
		"2006-01-02",
	}
	for _, layout := range layouts {
		if t, parseErr := time.ParseInLocation(layout, raw, loc); parseErr == nil {
			return t.UTC().Format(time.RFC3339), t.Format("2006-01-02 15:04"), tz, nil
		}
	}

	return "", raw, tz, fmt.Errorf("unrecognized timestamp format %q", raw)
}

// FormatShortTZAt returns the DST-accurate timezone abbreviation (e.g. "EST", "EDT", "JST", "GMT", "BST")
// for an IANA timezone at a specific UTC instant.
func FormatShortTZAt(ianaTZ string, at time.Time) string {
	cleanTZ := strings.TrimPrefix(strings.TrimSpace(ianaTZ), ":")
	if cleanTZ == "" {
		return ""
	}
	loc, err := time.LoadLocation(cleanTZ)
	if err != nil {
		return ""
	}
	zone, _ := at.In(loc).Zone()
	return zone
}

// AirportTimezoneLabel returns a short timezone label (e.g. "ET", "CT", "PT", "GMT")
// for an airport/station code and/or IANA timezone string, backed by the embedded airports dataset.
func AirportTimezoneLabel(ianaTZ, airportCode string) string {
	cleanTZ := strings.TrimPrefix(strings.TrimSpace(ianaTZ), ":")
	if cleanTZ == "" {
		cleanTZ = ResolveIANATimezone("", airportCode, "")
	}
	if cleanTZ == "" {
		return ""
	}
	if label, ok := ianaShortLabel[cleanTZ]; ok {
		return label
	}
	if loc, err := time.LoadLocation(cleanTZ); err == nil {
		zone, _ := time.Now().In(loc).Zone()
		return zone
	}
	return ""
}
