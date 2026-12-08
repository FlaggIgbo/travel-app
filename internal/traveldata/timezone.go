package traveldata

import (
	"strings"
	"time"
)

var airportToIANA = map[string]string{
	// US Eastern
	"JFK": "America/New_York", "LGA": "America/New_York", "EWR": "America/New_York",
	"BOS": "America/New_York", "MIA": "America/New_York", "FLL": "America/New_York",
	"ATL": "America/New_York", "DTW": "America/New_York", "CLT": "America/New_York",
	"PHL": "America/New_York", "IAD": "America/New_York", "DCA": "America/New_York",
	"BWI": "America/New_York", "MCO": "America/New_York",
	// US Central
	"ORD": "America/Chicago", "MDW": "America/Chicago", "DFW": "America/Chicago",
	"DAL": "America/Chicago", "IAH": "America/Chicago", "HOU": "America/Chicago",
	"MSP": "America/Chicago", "AUS": "America/Chicago",
	// US Mountain
	"DEN": "America/Denver", "SLC": "America/Denver", "PHX": "America/Phoenix",
	// US Pacific
	"LAX": "America/Los_Angeles", "SFO": "America/Los_Angeles", "OAK": "America/Los_Angeles",
	"SJC": "America/Los_Angeles", "SEA": "America/Los_Angeles", "LAS": "America/Los_Angeles",
	// Canada
	"YYZ": "America/Toronto", "YUL": "America/Toronto", "YVR": "America/Vancouver",
	// Europe
	"LHR": "Europe/London", "LGW": "Europe/London", "STN": "Europe/London", "DUB": "Europe/Dublin",
	"LIS": "Europe/Lisbon",
	"CDG": "Europe/Paris", "ORY": "Europe/Paris", "FRA": "Europe/Berlin", "MUC": "Europe/Berlin",
	"AMS": "Europe/Amsterdam", "MAD": "Europe/Madrid", "BCN": "Europe/Madrid",
	"FCO": "Europe/Rome", "MXP": "Europe/Rome", "ZRH": "Europe/Zurich",
	"IST": "Europe/Istanbul",
	// Middle East & Asia & Oceania & LatAm
	"DXB": "Asia/Dubai", "DOH": "Asia/Qatar",
	"HND": "Asia/Tokyo", "NRT": "Asia/Tokyo", "KIX": "Asia/Tokyo",
	"ICN": "Asia/Seoul", "SIN": "Asia/Singapore", "HKG": "Asia/Hong_Kong",
	"TPE": "Asia/Taipei", "PEK": "Asia/Shanghai", "PVG": "Asia/Shanghai",
	"SYD": "Australia/Sydney",
	"MEX": "America/Mexico_City", "GRU": "America/Sao_Paulo",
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

// AirportTimezoneLabel returns a short timezone label (e.g. "ET", "CT", "PT", "GMT")
// for an airport IATA code and/or IANA timezone string.
func AirportTimezoneLabel(ianaTZ, airportCode string) string {
	cleanTZ := strings.TrimPrefix(strings.TrimSpace(ianaTZ), ":")
	if cleanTZ == "" {
		cleanTZ = airportToIANA[strings.ToUpper(strings.TrimSpace(airportCode))]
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
