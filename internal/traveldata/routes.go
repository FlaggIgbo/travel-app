package traveldata

import (
	"fmt"
	"sort"
	"strings"
)

// RouteOption represents a real-world airline route between two specific airports
// (similar to flightsfrom.com), without synthetic prices or fabricated flight numbers.
type RouteOption struct {
	AirlineCode  string
	AirlineName  string
	Origin       string
	Destination  string
	Duration     string
	Frequency    string
	Stops        int
	StopAirports []string
}

type curatedRouteEntry struct {
	Airlines  []string
	Duration  string
	Frequency string
}

// curatedNonstopRoutes maps canonical airport pairs ("AAA-BBB", order-insensitive lookup)
// to real airlines that operate nonstop service and typical block duration.
var curatedNonstopRoutes = map[string]curatedRouteEntry{
	// NYC <-> Chicago
	"LGA-ORD": {Airlines: []string{"UA", "AA", "DL"}, Duration: "2h 35m", Frequency: "Multiple daily"},
	"EWR-ORD": {Airlines: []string{"UA", "AA"}, Duration: "2h 30m", Frequency: "Multiple daily"},
	"JFK-ORD": {Airlines: []string{"AA", "DL", "B6"}, Duration: "2h 40m", Frequency: "Daily nonstop"},
	"LGA-MDW": {Airlines: []string{"WN"}, Duration: "2h 35m", Frequency: "Multiple daily"},
	"EWR-MDW": {Airlines: []string{"WN"}, Duration: "2h 30m", Frequency: "Daily nonstop"},

	// NYC <-> London
	"JFK-LHR": {Airlines: []string{"BA", "AA", "DL", "VS", "B6"}, Duration: "7h 05m", Frequency: "Multiple daily"},
	"EWR-LHR": {Airlines: []string{"UA", "BA"}, Duration: "7h 10m", Frequency: "Multiple daily"},
	"JFK-LGW": {Airlines: []string{"BA", "B6"}, Duration: "7h 15m", Frequency: "Daily nonstop"},

	// NYC <-> West Coast & Major US
	"JFK-LAX": {Airlines: []string{"DL", "AA", "B6"}, Duration: "6h 10m", Frequency: "Multiple daily"},
	"EWR-LAX": {Airlines: []string{"UA", "AS"}, Duration: "6h 05m", Frequency: "Multiple daily"},
	"JFK-SFO": {Airlines: []string{"DL", "AA", "B6", "AS"}, Duration: "6h 25m", Frequency: "Multiple daily"},
	"EWR-SFO": {Airlines: []string{"UA", "AS"}, Duration: "6h 20m", Frequency: "Multiple daily"},
	"JFK-MIA": {Airlines: []string{"AA", "DL", "B6"}, Duration: "3h 10m", Frequency: "Multiple daily"},
	"LGA-MIA": {Airlines: []string{"AA", "DL"}, Duration: "3h 10m", Frequency: "Multiple daily"},
	"EWR-MIA": {Airlines: []string{"UA", "AA"}, Duration: "3h 05m", Frequency: "Multiple daily"},
	"JFK-BOS": {Airlines: []string{"DL", "AA", "B6"}, Duration: "1h 15m", Frequency: "Multiple daily"},
	"LGA-BOS": {Airlines: []string{"DL", "AA", "B6"}, Duration: "1h 15m", Frequency: "Multiple daily"},
	"EWR-BOS": {Airlines: []string{"UA"}, Duration: "1h 15m", Frequency: "Multiple daily"},
	"JFK-ATL": {Airlines: []string{"DL", "B6"}, Duration: "2h 30m", Frequency: "Multiple daily"},
	"LGA-ATL": {Airlines: []string{"DL", "AA", "WN"}, Duration: "2h 30m", Frequency: "Multiple daily"},
	"EWR-ATL": {Airlines: []string{"DL", "UA"}, Duration: "2h 25m", Frequency: "Multiple daily"},
	"JFK-SEA": {Airlines: []string{"DL", "AS", "B6"}, Duration: "6h 05m", Frequency: "Multiple daily"},
	"EWR-SEA": {Airlines: []string{"UA", "AS"}, Duration: "6h 00m", Frequency: "Multiple daily"},
	"LGA-DFW": {Airlines: []string{"AA", "DL"}, Duration: "3h 55m", Frequency: "Multiple daily"},
	"EWR-DFW": {Airlines: []string{"UA", "AA"}, Duration: "3h 50m", Frequency: "Multiple daily"},

	// NYC <-> Europe / Asia / Middle East
	"JFK-CDG": {Airlines: []string{"AF", "DL", "AA", "B6"}, Duration: "7h 25m", Frequency: "Multiple daily"},
	"EWR-CDG": {Airlines: []string{"UA", "AF"}, Duration: "7h 30m", Frequency: "Daily nonstop"},
	"JFK-AMS": {Airlines: []string{"KL", "DL", "B6"}, Duration: "7h 20m", Frequency: "Multiple daily"},
	"JFK-FRA": {Airlines: []string{"LH", "DL", "SQ"}, Duration: "7h 40m", Frequency: "Multiple daily"},
	"EWR-FRA": {Airlines: []string{"UA", "LH"}, Duration: "7h 45m", Frequency: "Daily nonstop"},
	"JFK-MAD": {Airlines: []string{"IB", "AA", "DL"}, Duration: "7h 15m", Frequency: "Multiple daily"},
	"JFK-FCO": {Airlines: []string{"DL", "AA"}, Duration: "8h 15m", Frequency: "Daily nonstop"},
	"JFK-HND": {Airlines: []string{"NH", "JL", "AA"}, Duration: "14h 15m", Frequency: "Daily nonstop"},
	"EWR-HND": {Airlines: []string{"UA"}, Duration: "14h 10m", Frequency: "Daily nonstop"},
	"JFK-DXB": {Airlines: []string{"EK"}, Duration: "12h 40m", Frequency: "Multiple daily"},
	"JFK-BOM": {Airlines: []string{"AI"}, Duration: "14h 55m", Frequency: "Daily nonstop"},
	"EWR-BOM": {Airlines: []string{"AI", "UA"}, Duration: "15h 05m", Frequency: "Daily nonstop"},
	"JFK-SIN": {Airlines: []string{"SQ"}, Duration: "18h 40m", Frequency: "Daily nonstop"},
	"EWR-SIN": {Airlines: []string{"SQ"}, Duration: "18h 35m", Frequency: "Daily nonstop"},

	// Chicago <-> Major US & International
	"ORD-LAX": {Airlines: []string{"UA", "AA"}, Duration: "4h 25m", Frequency: "Multiple daily"},
	"ORD-SFO": {Airlines: []string{"UA", "AA", "AS"}, Duration: "4h 35m", Frequency: "Multiple daily"},
	"ORD-MIA": {Airlines: []string{"AA", "UA"}, Duration: "3h 05m", Frequency: "Multiple daily"},
	"ORD-BOS": {Airlines: []string{"UA", "AA", "B6"}, Duration: "2h 20m", Frequency: "Multiple daily"},
	"ORD-ATL": {Airlines: []string{"DL", "UA", "AA"}, Duration: "2h 00m", Frequency: "Multiple daily"},
	"ORD-SEA": {Airlines: []string{"UA", "AA", "AS"}, Duration: "4h 25m", Frequency: "Multiple daily"},
	"ORD-DFW": {Airlines: []string{"AA", "UA"}, Duration: "2h 30m", Frequency: "Multiple daily"},
	"ORD-DEN": {Airlines: []string{"UA", "AA"}, Duration: "2h 35m", Frequency: "Multiple daily"},
	"MDW-DEN": {Airlines: []string{"WN"}, Duration: "2h 35m", Frequency: "Multiple daily"},
	"MDW-LAS": {Airlines: []string{"WN"}, Duration: "3h 55m", Frequency: "Multiple daily"},
	"MDW-ATL": {Airlines: []string{"WN", "DL"}, Duration: "1h 55m", Frequency: "Multiple daily"},
	"ORD-LHR": {Airlines: []string{"UA", "AA", "BA"}, Duration: "7h 50m", Frequency: "Multiple daily"},
	"ORD-FRA": {Airlines: []string{"UA", "LH"}, Duration: "8h 30m", Frequency: "Multiple daily"},
	"ORD-CDG": {Airlines: []string{"UA", "AF", "AA"}, Duration: "8h 15m", Frequency: "Daily nonstop"},
	"ORD-FCO": {Airlines: []string{"UA", "AA"}, Duration: "9h 20m", Frequency: "Seasonal daily"},
	"ORD-HND": {Airlines: []string{"UA", "NH", "JL"}, Duration: "13h 10m", Frequency: "Daily nonstop"},

	// West Coast & Transpacific / Transatlantic
	"LAX-SFO": {Airlines: []string{"UA", "AA", "DL", "AS", "WN"}, Duration: "1h 25m", Frequency: "Multiple daily"},
	"LAX-HND": {Airlines: []string{"NH", "JL", "UA", "AA", "DL"}, Duration: "11h 50m", Frequency: "Multiple daily"},
	"LAX-NRT": {Airlines: []string{"SQ", "JL", "NH", "UA"}, Duration: "11h 45m", Frequency: "Daily nonstop"},
	"LAX-LHR": {Airlines: []string{"BA", "VS", "AA", "UA"}, Duration: "10h 25m", Frequency: "Multiple daily"},
	"LAX-CDG": {Airlines: []string{"AF", "DL"}, Duration: "10h 50m", Frequency: "Daily nonstop"},
	"LAX-SYD": {Airlines: []string{"UA", "AA", "DL"}, Duration: "14h 50m", Frequency: "Daily nonstop"},
	"SFO-HND": {Airlines: []string{"UA", "NH", "JL"}, Duration: "11h 15m", Frequency: "Multiple daily"},
	"SFO-LHR": {Airlines: []string{"UA", "BA", "VS"}, Duration: "10h 20m", Frequency: "Multiple daily"},
	"SFO-CDG": {Airlines: []string{"UA", "AF"}, Duration: "10h 45m", Frequency: "Daily nonstop"},
	"SFO-SIN": {Airlines: []string{"SQ", "UA"}, Duration: "16h 55m", Frequency: "Multiple daily"},
	"BOS-LHR": {Airlines: []string{"BA", "VS", "DL", "B6", "UA"}, Duration: "6h 40m", Frequency: "Multiple daily"},
	"MIA-LHR": {Airlines: []string{"BA", "AA", "VS"}, Duration: "8h 35m", Frequency: "Multiple daily"},
	"MIA-MAD": {Airlines: []string{"IB", "AA"}, Duration: "8h 30m", Frequency: "Multiple daily"},
	"ATL-LHR": {Airlines: []string{"DL", "BA", "VS"}, Duration: "8h 15m", Frequency: "Multiple daily"},
	"IAD-LHR": {Airlines: []string{"UA", "BA", "VS"}, Duration: "7h 20m", Frequency: "Multiple daily"},
	"SEA-HND": {Airlines: []string{"DL", "NH"}, Duration: "10h 25m", Frequency: "Daily nonstop"},
	"SEA-LHR": {Airlines: []string{"BA", "DL", "VS"}, Duration: "9h 25m", Frequency: "Daily nonstop"},
}

func lookupCuratedRoute(orig, dst string) (curatedRouteEntry, bool) {
	if e, ok := curatedNonstopRoutes[orig+"-"+dst]; ok {
		return e, true
	}
	if e, ok := curatedNonstopRoutes[dst+"-"+orig]; ok {
		return e, true
	}
	return curatedRouteEntry{}, false
}

func containsCode(list []string, target string) bool {
	for _, item := range list {
		if strings.EqualFold(item, target) {
			return true
		}
	}
	return false
}

// LookupRouteOptions returns real-world operating airline routes between the given origin
// and destination airport codes (flightsfrom.com style). Prices are intentionally omitted.
func LookupRouteOptions(origins, dests []string) []RouteOption {
	if len(origins) == 0 || len(dests) == 0 {
		return nil
	}

	seen := make(map[string]bool)
	var out []RouteOption

	// 1. Curated real-world nonstop routes across all origin x destination airport pairs.
	for _, rawOrig := range origins {
		orig := strings.ToUpper(strings.TrimSpace(rawOrig))
		for _, rawDst := range dests {
			dst := strings.ToUpper(strings.TrimSpace(rawDst))
			if orig == "" || dst == "" || orig == dst {
				continue
			}
			if entry, ok := lookupCuratedRoute(orig, dst); ok {
				for _, code := range entry.Airlines {
					key := code + "|" + orig + "|" + dst
					if seen[key] {
						continue
					}
					seen[key] = true
					name := code
					if al, ok := airlines[code]; ok && al.Name != "" {
						name = al.Name
					}
					out = append(out, RouteOption{
						AirlineCode: code,
						AirlineName: name,
						Origin:      orig,
						Destination: dst,
						Duration:    entry.Duration,
						Frequency:   entry.Frequency,
						Stops:       0,
					})
				}
			}
		}
	}

	// 2. If no curated nonstop routes matched, derive valid nonstop routes from hub/target network.
	if len(out) == 0 {
		for _, rawOrig := range origins {
			orig := strings.ToUpper(strings.TrimSpace(rawOrig))
			for _, rawDst := range dests {
				dst := strings.ToUpper(strings.TrimSpace(rawDst))
				if orig == "" || dst == "" || orig == dst {
					continue
				}
				for _, al := range airlines {
					origIsHub := containsCode(al.Hubs, orig)
					dstIsHub := containsCode(al.Hubs, dst)
					origServed := origIsHub || containsCode(al.Targets, orig)
					dstServed := dstIsHub || containsCode(al.Targets, dst)
					if (origIsHub && dstServed) || (dstIsHub && origServed) {
						key := al.Code + "|" + orig + "|" + dst
						if seen[key] {
							continue
						}
						seen[key] = true
						dur := EstimateFlightDuration(orig, dst)
						if dur == "" {
							dur = "Check schedule"
						}
						out = append(out, RouteOption{
							AirlineCode: al.Code,
							AirlineName: al.Name,
							Origin:      orig,
							Destination: dst,
							Duration:    dur,
							Frequency:   "Nonstop route",
							Stops:       0,
						})
					}
				}
			}
		}
	}

	// 3. If still no direct routes, suggest valid 1-stop hub connections on airlines serving both ends.
	if len(out) == 0 {
		orig := strings.ToUpper(strings.TrimSpace(origins[0]))
		dst := strings.ToUpper(strings.TrimSpace(dests[0]))
		if orig != "" && dst != "" && orig != dst {
			for _, al := range airlines {
				origServed := containsCode(al.Hubs, orig) || containsCode(al.Targets, orig)
				dstServed := containsCode(al.Hubs, dst) || containsCode(al.Targets, dst)
				if origServed && dstServed && len(al.Hubs) > 0 {
					hub := al.Hubs[0]
					if hub == orig || hub == dst {
						continue
					}
					key := al.Code + "|" + orig + "|" + dst
					if seen[key] {
						continue
					}
					seen[key] = true
					dur := EstimateFlightDuration(orig, dst)
					if dur == "" {
						dur = "Check schedule"
					}
					out = append(out, RouteOption{
						AirlineCode:  al.Code,
						AirlineName:  al.Name,
						Origin:       orig,
						Destination:  dst,
						Duration:     dur,
						Frequency:    fmt.Sprintf("1-stop via %s", hub),
						Stops:        1,
						StopAirports: []string{hub},
					})
				}
			}
		}
	}

	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Stops != out[j].Stops {
			return out[i].Stops < out[j].Stops
		}
		if out[i].Origin != out[j].Origin {
			return out[i].Origin < out[j].Origin
		}
		if out[i].Destination != out[j].Destination {
			return out[i].Destination < out[j].Destination
		}
		return out[i].AirlineName < out[j].AirlineName
	})
	return out
}
