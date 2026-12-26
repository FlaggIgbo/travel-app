package llm

import (
	"fmt"
	"strings"
	"time"

	"travel-app/internal/traveldata"
)

// IntentValidationError represents incomplete or invalid flight search parameters
// detected by the deterministic Go validation layer before any fare fetch occurs.
// The API layer maps this to HTTP 422 Unprocessable Entity so clients can prompt
// the user to clarify missing or unrecognized fields instead of treating it as a 5xx outage.
type IntentValidationError struct {
	Message               string            `json:"error"`
	MissingFields         []string          `json:"missingFields,omitempty"`
	InvalidFields         map[string]string `json:"invalidFields,omitempty"`
	ClarificationQuestion string            `json:"clarificationQuestion,omitempty"`
}

func (e *IntentValidationError) Error() string {
	if e == nil {
		return ""
	}
	if e.Message != "" {
		return e.Message
	}
	return "invalid flight search parameters"
}

var allowedCabinClasses = map[string]string{
	"economy":         "Economy",
	"premium economy": "Premium Economy",
	"premium_economy": "Premium Economy",
	"premium":         "Premium Economy",
	"business":        "Business",
	"first":           "First",
	"first class":     "First",
}

// ValidateFlightSearchIntent deterministically validates a parsed or structured
// FlightSearchIntent against the embedded traveldata airport/city index, calendar
// constraints relative to refTime, and numeric bounds.
func ValidateFlightSearchIntent(intent *FlightSearchIntent, refTime time.Time) error {
	if intent == nil {
		return &IntentValidationError{
			Message:               "Flight search intent is empty",
			MissingFields:         []string{"origin", "destination", "departureDate"},
			ClarificationQuestion: "Where are you flying from, where are you headed, and on what dates?",
		}
	}

	var missing []string
	invalid := make(map[string]string)

	// 1. Origin validation against embedded traveldata airport/city registry.
	originInput := strings.TrimSpace(intent.Origin)
	if originInput == "" {
		originInput = strings.TrimSpace(intent.OriginCity)
	}
	if originInput == "" {
		missing = append(missing, "origin")
	} else {
		code, aps := traveldata.LookupCityGroup(originInput)
		if code == "" || len(aps) == 0 {
			invalid["origin"] = fmt.Sprintf("Unrecognized origin airport or city %q", originInput)
		} else {
			intent.Origin = code
			intent.OriginAirports = airportCodes(aps)
			if intent.OriginCity == "" && aps[0].City != "" {
				intent.OriginCity = aps[0].City
			}
		}
	}

	// 2. Destination validation against embedded traveldata airport/city registry.
	destInput := strings.TrimSpace(intent.Destination)
	if destInput == "" {
		destInput = strings.TrimSpace(intent.DestinationCity)
	}
	if destInput == "" {
		missing = append(missing, "destination")
	} else {
		code, aps := traveldata.LookupCityGroup(destInput)
		if code == "" || len(aps) == 0 {
			invalid["destination"] = fmt.Sprintf("Unrecognized destination airport or city %q", destInput)
		} else {
			intent.Destination = code
			intent.DestinationAirports = airportCodes(aps)
			if intent.DestinationCity == "" && aps[0].City != "" {
				intent.DestinationCity = aps[0].City
			}
		}
	}

	if intent.Origin != "" && intent.Destination != "" &&
		strings.EqualFold(intent.Origin, intent.Destination) &&
		invalid["origin"] == "" && invalid["destination"] == "" {
		invalid["destination"] = fmt.Sprintf("Origin and destination cannot be the same (%s)", intent.Origin)
	}

	// 3. Date validation (no silent +1 month / +7 day fabrication).
	todayStr := refTime.Format("2006-01-02")
	todayDate, _ := time.Parse("2006-01-02", todayStr)

	depStr := strings.TrimSpace(intent.DepartureDate)
	var depDate time.Time
	var depValid bool
	if depStr == "" {
		missing = append(missing, "departureDate")
	} else {
		parsed, err := time.Parse("2006-01-02", depStr)
		if err != nil {
			invalid["departureDate"] = fmt.Sprintf("Departure date %q must be in YYYY-MM-DD format", depStr)
		} else if parsed.Before(todayDate) {
			invalid["departureDate"] = fmt.Sprintf("Departure date %s is in the past (today is %s)", depStr, todayStr)
		} else {
			depDate = parsed
			depValid = true
			intent.DepartureDate = depStr
		}
	}

	if intent.TripType == "" {
		if strings.TrimSpace(intent.ReturnDate) == "" {
			intent.TripType = "oneway"
		} else {
			intent.TripType = "roundtrip"
		}
	}

	retStr := strings.TrimSpace(intent.ReturnDate)
	if intent.TripType == "roundtrip" {
		if retStr == "" {
			missing = append(missing, "returnDate")
		} else {
			parsedRet, err := time.Parse("2006-01-02", retStr)
			if err != nil {
				invalid["returnDate"] = fmt.Sprintf("Return date %q must be in YYYY-MM-DD format", retStr)
			} else if depValid && parsedRet.Before(depDate) {
				invalid["returnDate"] = fmt.Sprintf("Return date %s cannot be earlier than departure date %s", retStr, depStr)
			} else if !depValid && parsedRet.Before(todayDate) {
				invalid["returnDate"] = fmt.Sprintf("Return date %s is in the past", retStr)
			} else {
				intent.ReturnDate = retStr
			}
		}
	} else {
		intent.TripType = "oneway"
		intent.ReturnDate = ""
	}

	// 4. Cabin class & numeric bounds.
	if strings.TrimSpace(intent.CabinClass) == "" {
		intent.CabinClass = "Economy"
	} else {
		if normalized, ok := allowedCabinClasses[strings.ToLower(strings.TrimSpace(intent.CabinClass))]; ok {
			intent.CabinClass = normalized
		} else {
			invalid["cabinClass"] = fmt.Sprintf("Unsupported cabin class %q", intent.CabinClass)
		}
	}

	if intent.Passengers == 0 {
		intent.Passengers = 1
	} else if intent.Passengers < 1 || intent.Passengers > 9 {
		invalid["passengers"] = fmt.Sprintf("Passengers must be between 1 and 9 (got %d)", intent.Passengers)
	}

	if intent.MaxPrice < 0 {
		invalid["maxPrice"] = "Budget (maxPrice) cannot be negative"
	}
	if intent.CarryOnBags < 0 || intent.CarryOnBags > 5 {
		invalid["carryOnBags"] = fmt.Sprintf("Carry-on bags must be between 0 and 5 (got %d)", intent.CarryOnBags)
	}
	if intent.CheckedBags < 0 || intent.CheckedBags > 5 {
		invalid["checkedBags"] = fmt.Sprintf("Checked bags must be between 0 and 5 (got %d)", intent.CheckedBags)
	}
	if intent.MaxStops < 0 || intent.MaxStops > 3 {
		invalid["maxStops"] = fmt.Sprintf("Max stops must be between 0 and 3 (got %d)", intent.MaxStops)
	}

	if len(missing) > 0 || len(invalid) > 0 {
		return &IntentValidationError{
			Message:               buildValidationSummary(missing, invalid),
			MissingFields:         missing,
			InvalidFields:         invalid,
			ClarificationQuestion: buildClarificationQuestion(intent, missing, invalid),
		}
	}

	intent.MissingFields = nil
	return nil
}

func buildValidationSummary(missing []string, invalid map[string]string) string {
	var parts []string
	if len(missing) > 0 {
		parts = append(parts, fmt.Sprintf("Missing required flight search fields: %s", strings.Join(missing, ", ")))
	}
	if len(invalid) > 0 {
		for _, msg := range invalid {
			parts = append(parts, msg)
		}
	}
	return strings.Join(parts, "; ")
}

func buildClarificationQuestion(intent *FlightSearchIntent, missing []string, invalid map[string]string) string {
	if msg, ok := invalid["origin"]; ok {
		return msg + ". Which departure airport or city would you like to fly from?"
	}
	if msg, ok := invalid["destination"]; ok {
		return msg + ". Which destination airport or city would you like to fly to?"
	}
	if msg, ok := invalid["departureDate"]; ok {
		return msg + ". What departure date would you like to search?"
	}
	if msg, ok := invalid["returnDate"]; ok {
		return msg + ". What return date would you like to search?"
	}

	hasMissing := func(field string) bool {
		for _, m := range missing {
			if m == field {
				return true
			}
		}
		return false
	}

	if hasMissing("origin") && hasMissing("destination") {
		return "Which departure and destination cities or airports would you like to search?"
	}
	if hasMissing("origin") {
		return "Which city or airport are you flying from?"
	}
	if hasMissing("destination") {
		return "Where would you like to fly to?"
	}
	if hasMissing("departureDate") {
		if intent.FlexibleDates || intent.DateMode == "flexible" {
			return "Flexible date search isn't enabled yet—which specific departure date (YYYY-MM-DD) would you like me to check first?"
		}
		return "What departure date would you like to search?"
	}
	if hasMissing("returnDate") {
		return "What return date would you like for this round-trip, or should I search one-way?"
	}
	return "Please adjust the highlighted flight search fields and try again."
}
