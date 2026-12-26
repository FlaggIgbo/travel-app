package llm

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestValidateFlightSearchIntent_ValidCodesAndCities(t *testing.T) {
	ref := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)

	intent := &FlightSearchIntent{
		Origin:        "New York",
		Destination:   "LHR",
		DepartureDate: "2027-01-15",
		ReturnDate:    "2027-01-22",
		TripType:      "roundtrip",
		CabinClass:    "business",
		MaxPrice:      1800,
		Passengers:    2,
		CarryOnBags:   1,
		CheckedBags:   1,
	}

	if err := ValidateFlightSearchIntent(intent, ref); err != nil {
		t.Fatalf("expected valid intent, got error: %v", err)
	}
	if intent.Origin != "NYC" {
		t.Fatalf("expected Origin normalized to NYC, got %q", intent.Origin)
	}
	if len(intent.OriginAirports) < 2 {
		t.Fatalf("expected NYC constituent airports, got %v", intent.OriginAirports)
	}
	if intent.Destination != "LHR" {
		t.Fatalf("expected Destination LHR, got %q", intent.Destination)
	}
	if intent.CabinClass != "Business" {
		t.Fatalf("expected normalized CabinClass Business, got %q", intent.CabinClass)
	}
}

func TestValidateFlightSearchIntent_RejectsUnknownAirportInsteadOfDefaulting(t *testing.T) {
	ref := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)

	intent := &FlightSearchIntent{
		Origin:        "JFK",
		Destination:   "NARNIA",
		DepartureDate: "2027-01-15",
		TripType:      "oneway",
	}

	err := ValidateFlightSearchIntent(intent, ref)
	var valErr *IntentValidationError
	if !errors.As(err, &valErr) {
		t.Fatalf("expected IntentValidationError, got %v", err)
	}
	if valErr.InvalidFields["destination"] == "" {
		t.Fatalf("expected destination invalid field, got %+v", valErr)
	}
	if !strings.Contains(valErr.ClarificationQuestion, "destination") {
		t.Fatalf("expected helpful clarification question, got %q", valErr.ClarificationQuestion)
	}
}

func TestValidateFlightSearchIntent_RequiresExplicitDatesAndRejectsPastDates(t *testing.T) {
	ref := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)

	// Missing date
	missingDate := &FlightSearchIntent{
		Origin:      "SFO",
		Destination: "TYO",
		TripType:    "oneway",
	}
	err := ValidateFlightSearchIntent(missingDate, ref)
	var valErr *IntentValidationError
	if !errors.As(err, &valErr) {
		t.Fatalf("expected IntentValidationError for missing date, got %v", err)
	}
	if len(valErr.MissingFields) != 1 || valErr.MissingFields[0] != "departureDate" {
		t.Fatalf("expected missing departureDate, got %v", valErr.MissingFields)
	}

	// Past date
	pastDate := &FlightSearchIntent{
		Origin:        "SFO",
		Destination:   "TYO",
		DepartureDate: "2026-12-20",
		TripType:      "oneway",
	}
	err = ValidateFlightSearchIntent(pastDate, ref)
	if !errors.As(err, &valErr) || valErr.InvalidFields["departureDate"] == "" {
		t.Fatalf("expected invalid departureDate for past date, got %v", err)
	}

	// Return before departure
	reversedDates := &FlightSearchIntent{
		Origin:        "SFO",
		Destination:   "TYO",
		DepartureDate: "2027-02-10",
		ReturnDate:    "2027-02-05",
		TripType:      "roundtrip",
	}
	err = ValidateFlightSearchIntent(reversedDates, ref)
	if !errors.As(err, &valErr) || valErr.InvalidFields["returnDate"] == "" {
		t.Fatalf("expected invalid returnDate when return < departure, got %v", err)
	}
}

func TestValidateFlightSearchIntent_RejectsSameOriginAndDestination(t *testing.T) {
	ref := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)

	intent := &FlightSearchIntent{
		Origin:        "JFK",
		Destination:   "JFK",
		DepartureDate: "2027-01-10",
		TripType:      "oneway",
	}
	err := ValidateFlightSearchIntent(intent, ref)
	var valErr *IntentValidationError
	if !errors.As(err, &valErr) || valErr.InvalidFields["destination"] == "" {
		t.Fatalf("expected invalid destination for same-airport search, got %v", err)
	}
}

func TestValidateFlightSearchIntent_NumericBounds(t *testing.T) {
	ref := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)

	intent := &FlightSearchIntent{
		Origin:        "ORD",
		Destination:   "LAX",
		DepartureDate: "2027-01-10",
		TripType:      "oneway",
		MaxPrice:      -50,
		Passengers:    12,
		CheckedBags:   9,
	}
	err := ValidateFlightSearchIntent(intent, ref)
	var valErr *IntentValidationError
	if !errors.As(err, &valErr) {
		t.Fatalf("expected IntentValidationError, got %v", err)
	}
	for _, field := range []string{"maxPrice", "passengers", "checkedBags"} {
		if valErr.InvalidFields[field] == "" {
			t.Fatalf("expected invalid field %q, got %+v", field, valErr.InvalidFields)
		}
	}
}
