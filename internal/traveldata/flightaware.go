package traveldata

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"
	_ "time/tzdata"

	"travel-app/internal/telemetry"
)

var iataToICAO = map[string]string{
	"DL": "DAL",
	"UA": "UAL",
	"AA": "AAL",
	"B6": "JBU",
	"WN": "SWA",
	"AS": "ASA",
	"BA": "BAW",
	"LH": "DLH",
	"AF": "AFR",
	"KL": "KLM",
	"VS": "VIR",
	"AC": "ACA",
	"NH": "ANA",
	"JL": "JAL",
	"SQ": "SIA",
	"EK": "UAE",
	"QR": "QTR",
	"TK": "THY",
	"IB": "IBE",
	"LX": "SWR",
	"EI": "EIN",
	"TP": "TAP",
}

var trackpollRegex = regexp.MustCompile(`(?s)var\s+trackpollBootstrap\s*=\s*(\{.*?\});\s*</script>`)

type flightAwareFetcher func(ctx context.Context, icaoIdent string) (string, error)

var defaultFlightAwareClient = &http.Client{Timeout: 5 * time.Second}

func fetchFlightAwareHTML(ctx context.Context, icaoIdent string) (string, error) {
	url := fmt.Sprintf("https://www.flightaware.com/live/flight/%s", icaoIdent)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36")
	req.Header.Set("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8")
	req.Header.Set("Accept-Language", "en-US,en;q=0.9")

	resp, err := defaultFlightAwareClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("flightaware returned HTTP %d", resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return "", err
	}
	return string(body), nil
}

// LookupFlightWithDate resolves flight details in order:
//  1. FlightAware live schedule matching the requested date (YYYY-MM-DD).
//  2. FlightAware live schedule matching tomorrow (relative to now).
//  3. Local stub fallback (LookupFlight).
func LookupFlightWithDate(ctx context.Context, rawCode, rawDate string, now time.Time) (FlightLookupResult, bool) {
	return lookupFlightWithDate(ctx, rawCode, rawDate, now, fetchFlightAwareHTML)
}

func lookupFlightWithDate(ctx context.Context, rawCode, rawDate string, now time.Time, fetcher flightAwareFetcher) (FlightLookupResult, bool) {
	cleaned := strings.ToUpper(strings.TrimSpace(rawCode))
	matches := flightCodeRegex.FindStringSubmatch(cleaned)
	if len(matches) == 0 {
		return FlightLookupResult{}, false
	}

	airlineCode := matches[1]
	flightNum := matches[2]

	airline, ok := airlines[airlineCode]
	if !ok {
		return FlightLookupResult{}, false
	}

	targetDate, hasTargetDate := parseDateOnly(rawDate)
	tomorrowDate := now.AddDate(0, 0, 1)
	tomorrowStr := tomorrowDate.Format("2006-01-02")

	if flightNum != "" && fetcher != nil {
		if icao, hasICAO := iataToICAO[airlineCode]; hasICAO {
			if html, err := fetcher(ctx, icao+flightNum); err == nil {
				legs := parseFlightAwareBootstrap(html)
				// 1. Search with requested date
				if hasTargetDate {
					if leg, found := findLegForDate(legs, targetDate.Format("2006-01-02"), now.Location()); found {
						return legToLookupResult(airline, flightNum, leg, nil, "FlightAware"), true
					}
				}
				// 2. Search with date == tomorrow
				if leg, found := findLegForDate(legs, tomorrowStr, now.Location()); found {
					var shiftDate *time.Time
					if hasTargetDate {
						shiftDate = &targetDate
					}
					return legToLookupResult(airline, flightNum, leg, shiftDate, "FlightAware (tomorrow schedule)"), true
				}
			} else {
				telemetry.Log("warn", "flightaware.lookup_failed", map[string]any{
					"flight_code": cleaned,
					"icao_ident":  icao + flightNum,
					"error":       err.Error(),
				})
			}
		}
	}

	// 3. Fallback to local stub
	stubBaseNow := now
	if hasTargetDate {
		// LookupFlight uses now.AddDate(0, 0, 1) as baseDate, so subtract 1 day to land on targetDate
		stubBaseNow = targetDate.AddDate(0, 0, -1)
	}
	return LookupFlight(rawCode, stubBaseNow)
}

func parseDateOnly(raw string) (time.Time, bool) {
	trimmed := strings.TrimSpace(raw)
	if len(trimmed) < 10 {
		return time.Time{}, false
	}
	t, err := time.ParseInLocation("2006-01-02", trimmed[:10], time.Local)
	if err != nil {
		return time.Time{}, false
	}
	return t, true
}

type flightAwareBootstrap struct {
	Flights map[string]struct {
		ActivityLog struct {
			Flights []flightAwareLeg `json:"flights"`
		} `json:"activityLog"`
	} `json:"flights"`
}

type flightAwareAirport struct {
	TZ               string `json:"TZ"`
	IATA             string `json:"iata"`
	FriendlyName     string `json:"friendlyName"`
	FriendlyLocation string `json:"friendlyLocation"`
}

type flightAwareTimes struct {
	Scheduled *int64 `json:"scheduled"`
}

type flightAwareAircraft struct {
	Type         string `json:"type"`
	FriendlyType string `json:"friendlyType"`
	TypeDetails  struct {
		Manufacturer string `json:"manufacturer"`
		Model        string `json:"model"`
	} `json:"typeDetails"`
}

type flightAwareLeg struct {
	Origin             flightAwareAirport  `json:"origin"`
	Destination        flightAwareAirport  `json:"destination"`
	Aircraft           flightAwareAircraft `json:"aircraft"`
	GateDepartureTimes flightAwareTimes    `json:"gateDepartureTimes"`
	GateArrivalTimes   flightAwareTimes    `json:"gateArrivalTimes"`
	TakeoffTimes       flightAwareTimes    `json:"takeoffTimes"`
	LandingTimes       flightAwareTimes    `json:"landingTimes"`
}

func (l flightAwareLeg) scheduledTimes() (int64, int64, bool) {
	var dep, arr int64
	if l.GateDepartureTimes.Scheduled != nil && *l.GateDepartureTimes.Scheduled > 0 {
		dep = *l.GateDepartureTimes.Scheduled
	} else if l.TakeoffTimes.Scheduled != nil && *l.TakeoffTimes.Scheduled > 0 {
		dep = *l.TakeoffTimes.Scheduled
	}
	if l.GateArrivalTimes.Scheduled != nil && *l.GateArrivalTimes.Scheduled > 0 {
		arr = *l.GateArrivalTimes.Scheduled
	} else if l.LandingTimes.Scheduled != nil && *l.LandingTimes.Scheduled > 0 {
		arr = *l.LandingTimes.Scheduled
	}
	if dep == 0 || arr == 0 || arr <= dep {
		return 0, 0, false
	}
	return dep, arr, true
}

func parseFlightAwareBootstrap(html string) []flightAwareLeg {
	m := trackpollRegex.FindStringSubmatch(html)
	if len(m) < 2 {
		return nil
	}
	var payload flightAwareBootstrap
	if err := json.Unmarshal([]byte(m[1]), &payload); err != nil {
		return nil
	}
	var legs []flightAwareLeg
	for _, f := range payload.Flights {
		legs = append(legs, f.ActivityLog.Flights...)
	}
	return legs
}

func loadFlightAwareLocation(tz string, fallback *time.Location) *time.Location {
	clean := strings.TrimPrefix(strings.TrimSpace(tz), ":")
	if clean != "" {
		if loc, err := time.LoadLocation(clean); err == nil {
			return loc
		}
	}
	if fallback != nil {
		return fallback
	}
	return time.UTC
}

func findLegForDate(legs []flightAwareLeg, targetDateStr string, fallbackLoc *time.Location) (flightAwareLeg, bool) {
	for _, leg := range legs {
		if leg.Origin.IATA == "" || leg.Destination.IATA == "" {
			continue
		}
		depUnix, _, ok := leg.scheduledTimes()
		if !ok {
			continue
		}
		loc := loadFlightAwareLocation(leg.Origin.TZ, fallbackLoc)
		if time.Unix(depUnix, 0).In(loc).Format("2006-01-02") == targetDateStr {
			return leg, true
		}
	}
	return flightAwareLeg{}, false
}

func legToLookupResult(airline Airline, flightNum string, leg flightAwareLeg, shiftDate *time.Time, source string) FlightLookupResult {
	depUnix, arrUnix, _ := leg.scheduledTimes()
	origLoc := loadFlightAwareLocation(leg.Origin.TZ, time.Local)
	destLoc := loadFlightAwareLocation(leg.Destination.TZ, origLoc)

	depTime := time.Unix(depUnix, 0).In(origLoc)
	arrTime := time.Unix(arrUnix, 0).In(destLoc)
	duration := arrTime.Sub(depTime)
	if shiftDate != nil {
		depTime = time.Date(shiftDate.Year(), shiftDate.Month(), shiftDate.Day(), depTime.Hour(), depTime.Minute(), 0, 0, origLoc)
		arrTime = depTime.Add(duration).In(destLoc)
	}

	origCode := strings.ToUpper(strings.TrimSpace(leg.Origin.IATA))
	destCode := strings.ToUpper(strings.TrimSpace(leg.Destination.IATA))

	origAp, origKnown := airports[origCode]
	destAp, destKnown := airports[destCode]

	origCity := origAp.City
	if !origKnown || origCity == "" {
		origCity = strings.Split(leg.Origin.FriendlyLocation, ",")[0]
	}
	destCity := destAp.City
	if !destKnown || destCity == "" {
		destCity = strings.Split(leg.Destination.FriendlyLocation, ",")[0]
	}

	origName := formatAirportDisplay(origAp, origCode)
	if !origKnown && leg.Origin.FriendlyName != "" {
		if origCity != "" {
			origName = fmt.Sprintf("%s (%s)", leg.Origin.FriendlyName, origCity)
		} else {
			origName = leg.Origin.FriendlyName
		}
	}
	destName := formatAirportDisplay(destAp, destCode)
	if !destKnown && leg.Destination.FriendlyName != "" {
		if destCity != "" {
			destName = fmt.Sprintf("%s (%s)", leg.Destination.FriendlyName, destCity)
		} else {
			destName = leg.Destination.FriendlyName
		}
	}

	aircraftType := strings.ToUpper(strings.TrimSpace(leg.Aircraft.Type))
	aircraftName := strings.TrimSpace(leg.Aircraft.FriendlyType)
	if aircraftName == "" && (leg.Aircraft.TypeDetails.Manufacturer != "" || leg.Aircraft.TypeDetails.Model != "") {
		aircraftName = strings.TrimSpace(leg.Aircraft.TypeDetails.Manufacturer + " " + leg.Aircraft.TypeDetails.Model)
	}
	aircraftName = strings.TrimSuffix(aircraftName, " (twin-jet)")
	aircraftName = strings.TrimSuffix(aircraftName, " (quad-jet)")

	return FlightLookupResult{
		AirlineCode:         airline.Code,
		AirlineName:         airline.Name,
		FlightNumber:        fmt.Sprintf("%s %s", airline.Code, flightNum),
		Origin:              origCode,
		OriginName:          origName,
		OriginCity:          origCity,
		Destination:         destCode,
		DestinationName:     destName,
		DestinationCity:     destCity,
		DepartureTime:       depTime.Format("2006-01-02 15:04"),
		ArrivalTime:         arrTime.Format("2006-01-02 15:04"),
		OriginTimezone:      AirportTimezoneLabel(leg.Origin.TZ, origCode),
		DestinationTimezone: AirportTimezoneLabel(leg.Destination.TZ, destCode),
		AircraftType:        aircraftType,
		AircraftName:        aircraftName,
		DurationMinutes:     int(duration.Minutes()),
		Source:              source,
	}
}
