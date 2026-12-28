package places

import (
	"strings"
	"testing"
)

var (
	forestHillsCedar  = Waypoint{Label: "The Cedar, Forest Hills", Point: Point{Lat: 40.7447, Lon: -73.9485}}
	midtownNYC = Waypoint{Label: "350 5th Ave, 5th Floor", Point: Point{Lat: 40.7484, Lon: -73.9857}}
	jfkAirport = Waypoint{Label: "JFK", Point: Point{Lat: 40.6413, Lon: -73.7781}}
)

func TestEstimateGroundTransfers_IsDeterministicAndUnpricedByDefault(t *testing.T) {
	first := EstimateGroundTransfers(jfkAirport, forestHillsCedar, GroundOptions{})
	second := EstimateGroundTransfers(jfkAirport, forestHillsCedar, GroundOptions{})
	if len(first) != len(second) || len(first) == 0 {
		t.Fatalf("expected stable, non-empty results, got %d and %d", len(first), len(second))
	}
	for i := range first {
		if first[i].Mode != second[i].Mode ||
			first[i].DurationMinutes != second[i].DurationMinutes ||
			first[i].DistanceKm != second[i].DistanceKm ||
			first[i].PricingStatus != second[i].PricingStatus {
			t.Fatalf("estimate %d is not deterministic: %+v vs %+v", i, first[i], second[i])
		}
		if first[i].PricingStatus != PricingUnpriced {
			t.Fatalf("transfer should be unpriced without a fare source, got %q", first[i].PricingStatus)
		}
		if first[i].CostUSD != nil {
			t.Fatalf("unpriced transfer must not carry a cost, got %v", *first[i].CostUSD)
		}
		if first[i].DurationMinutes <= 0 {
			t.Fatalf("expected a positive duration, got %d", first[i].DurationMinutes)
		}
		if first[i].UnpricedReason == "" {
			t.Fatal("unpriced transfers must explain why")
		}
		// Road distance must exceed the great-circle distance for a driving detour factor.
		if first[i].DistanceKm <= first[i].StraightKm {
			t.Fatalf("expected route distance > straight-line distance, got %.1f vs %.1f", first[i].DistanceKm, first[i].StraightKm)
		}
	}
}

func TestEstimateGroundTransfers_HeuristicCostsAreLabelled(t *testing.T) {
	transfers := EstimateGroundTransfers(jfkAirport, midtownNYC, GroundOptions{HeuristicCosts: true})
	if len(transfers) == 0 {
		t.Fatal("expected transfers")
	}
	for _, transfer := range transfers {
		if transfer.PricingStatus != PricingHeuristic {
			t.Fatalf("%s: expected heuristic pricing, got %q", transfer.Mode, transfer.PricingStatus)
		}
		if transfer.CostUSD == nil {
			t.Fatalf("%s: expected a heuristic cost", transfer.Mode)
		}
		if !strings.Contains(transfer.CostBasis, "heuristic") {
			t.Fatalf("%s: cost basis must advertise that it is a heuristic, got %q", transfer.Mode, transfer.CostBasis)
		}
	}
}

func TestEstimateGroundTransfers_OrdersByDuration(t *testing.T) {
	// A very short hop: walking beats waiting for a rideshare pickup.
	from := Waypoint{Label: "hotel", Point: Point{Lat: 40.7447, Lon: -73.9485}}
	to := Waypoint{Label: "corner", Point: Point{Lat: 40.7472, Lon: -73.9455}}
	transfers := EstimateGroundTransfers(from, to, GroundOptions{Modes: []GroundMode{ModeRideshare, ModeWalk}})
	if len(transfers) != 2 {
		t.Fatalf("expected two modes, got %d", len(transfers))
	}
	if transfers[0].DurationMinutes > transfers[1].DurationMinutes {
		t.Fatalf("modes not ordered by duration: %+v", transfers)
	}
	for i := 1; i < len(transfers); i++ {
		if transfers[i-1].DurationMinutes > transfers[i].DurationMinutes {
			t.Fatalf("ordering violated at %d", i)
		}
	}
}

func TestEstimateGroundTransfers_ProvidesDirectionsLink(t *testing.T) {
	transfers := EstimateGroundTransfers(jfkAirport, forestHillsCedar, GroundOptions{Modes: []GroundMode{ModeTransit}})
	if len(transfers) != 1 {
		t.Fatalf("expected one transit transfer, got %d", len(transfers))
	}
	links := transfers[0].Links
	if len(links) == 0 {
		t.Fatal("unpriced transfers must still offer a directions link")
	}
	link := links[0]
	if !strings.HasPrefix(link.URL, "https://www.google.com/maps/dir/?") {
		t.Fatalf("unexpected directions URL %q", link.URL)
	}
	if !strings.Contains(link.URL, "travelmode=transit") {
		t.Fatalf("expected transit travel mode in %q", link.URL)
	}
}

func TestEstimateGroundTransfers_RejectsInvalidPoints(t *testing.T) {
	if got := EstimateGroundTransfers(Waypoint{}, forestHillsCedar, GroundOptions{}); got != nil {
		t.Fatalf("expected nil for an invalid origin, got %+v", got)
	}
}

func TestAirportBuffers(t *testing.T) {
	deplaneDomestic, checkInDomestic := AirportBuffers(false)
	if deplaneDomestic != DeplaningMinutes || checkInDomestic != CheckInMinutes {
		t.Fatalf("unexpected domestic buffers: %d/%d", deplaneDomestic, checkInDomestic)
	}
	deplaneIntl, checkInIntl := AirportBuffers(true)
	if deplaneIntl <= deplaneDomestic || checkInIntl <= checkInDomestic {
		t.Fatalf("international buffers must be longer: %d/%d vs %d/%d", deplaneIntl, checkInIntl, deplaneDomestic, checkInDomestic)
	}
}
