package places

import (
	"testing"
)

// Downtown Chicago, close to the Loop.
var chicagoLoop = Point{Lat: 41.8781, Lon: -87.6298}

func TestNearestAirports_RanksByDistanceWithinMetro(t *testing.T) {
	choices := NearestAirports(chicagoLoop, NearestOptions{Limit: 2, MaxKm: 150, RestrictTo: []string{"ORD", "MDW"}})
	if len(choices) == 0 {
		t.Fatal("expected CHI airports near the Loop")
	}
	codes := make([]string, 0, len(choices))
	for _, c := range choices {
		codes = append(codes, c.Code)
		if c.MetroCode != "CHI" {
			t.Fatalf("airport %s reported metro %q, want CHI", c.Code, c.MetroCode)
		}
		if c.GroundKm <= 0 {
			t.Fatalf("airport %s has non-positive ground distance", c.Code)
		}
	}
	if codes[0] != "MDW" {
		t.Fatalf("expected MDW (Midway) nearest to the Loop, got %v", codes)
	}
	if len(choices) != 2 {
		t.Fatalf("expected both restricted airports, got %v", codes)
	}
}

func TestNearestAirports_RespectsMetroRestriction(t *testing.T) {
	// A point in New Jersey: EWR is closest overall, but the request says NYC only.
	point := Point{Lat: 40.7357, Lon: -74.1724}
	unrestricted := NearestAirports(point, NearestOptions{Limit: 1, MaxKm: 150})
	if len(unrestricted) != 1 || unrestricted[0].Code != "EWR" {
		t.Fatalf("expected EWR nearest to Newark, got %+v", unrestricted)
	}

	restricted := NearestAirports(point, NearestOptions{Limit: 3, MaxKm: 150, RestrictTo: []string{"JFK", "LGA"}})
	for _, choice := range restricted {
		if choice.Code != "JFK" && choice.Code != "LGA" {
			t.Fatalf("restriction violated: got %s", choice.Code)
		}
	}
	if len(restricted) == 0 {
		t.Fatal("expected restricted NYC airports even though EWR is closer")
	}
}

func TestNearestAirports_FallsBackWhenRestrictionIsFarAway(t *testing.T) {
	// A point in Los Angeles with a CHI restriction: better to return the far-but-correct
	// metro airport than a nearby airport in another city.
	la := Point{Lat: 34.0522, Lon: -118.2437}
	choices := NearestAirports(la, NearestOptions{Limit: 1, MaxKm: 50, RestrictTo: []string{"ORD"}})
	if len(choices) != 1 || choices[0].Code != "ORD" {
		t.Fatalf("expected ORD fallback, got %+v", choices)
	}
	if choices[0].GroundKm < 2500 {
		t.Fatalf("expected a cross-country distance, got %.0f km", choices[0].GroundKm)
	}
}

func TestNearestAirports_InvalidPoint(t *testing.T) {
	if got := NearestAirports(Point{}, NearestOptions{}); got != nil {
		t.Fatalf("expected nil for an invalid point, got %+v", got)
	}
}

func TestAirportByCode(t *testing.T) {
	choice, ok := AirportByCode("lga")
	if !ok {
		t.Fatal("expected LGA to resolve")
	}
	if choice.MetroCode != "NYC" {
		t.Fatalf("expected NYC metro for LGA, got %q", choice.MetroCode)
	}
	if !choice.Point.Valid() {
		t.Fatalf("expected coordinates for LGA, got %+v", choice.Point)
	}
	if _, ok := AirportByCode("ZZZ"); ok {
		t.Fatal("expected unknown code to fail")
	}
}
