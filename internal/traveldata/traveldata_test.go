package traveldata

import (
	"testing"
	"time"
)

func TestResolveCityAirports(t *testing.T) {
	chi := ResolveCityAirports("CHI")
	if len(chi) != 2 || chi[0].Code != "ORD" || chi[1].Code != "MDW" {
		t.Fatalf("expected CHI -> [ORD, MDW], got %+v", chi)
	}

	nyc := ResolveCityAirports("NYC")
	if len(nyc) != 3 || nyc[0].Code != "JFK" || nyc[1].Code != "LGA" || nyc[2].Code != "EWR" {
		t.Fatalf("expected NYC -> [JFK, LGA, EWR], got %+v", nyc)
	}

	if got := PrimaryAirportForCity("chicago"); got != "ORD" {
		t.Fatalf("expected PrimaryAirportForCity(chicago) == ORD, got %q", got)
	}
}

func TestLookupFlight(t *testing.T) {
	fixedNow := time.Date(2026, 12, 8, 10, 0, 0, 0, time.Local)

	res, ok := LookupFlight("DL 112", fixedNow)
	if !ok {
		t.Fatal("expected DL 112 to resolve")
	}
	if res.AirlineCode != "DL" || res.AirlineName != "Delta Air Lines" {
		t.Fatalf("unexpected airline: %+v", res)
	}
	if res.Origin != "JFK" || res.Destination != "LHR" {
		t.Fatalf("expected JFK -> LHR, got %s -> %s", res.Origin, res.Destination)
	}
	if res.DepartureTime != "2026-12-09 19:30" {
		t.Fatalf("unexpected departure time: %q", res.DepartureTime)
	}
	if res.ArrivalTime != "2026-12-10 02:40" {
		t.Fatalf("unexpected arrival time: %q", res.ArrivalTime)
	}

	airlineOnly, ok := LookupFlight("UA", fixedNow)
	if !ok || airlineOnly.AirlineName != "United Airlines" || airlineOnly.Origin == "" || airlineOnly.Destination == "" {
		t.Fatalf("expected UA airline-only lookup to succeed, got %+v (ok=%v)", airlineOnly, ok)
	}

	if _, ok := LookupFlight("ZZ999", fixedNow); ok {
		t.Fatal("expected unknown airline ZZ999 to return false")
	}
}
