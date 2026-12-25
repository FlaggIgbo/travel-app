package traveldata

import "testing"

func TestIsAirportHubForCarrier(t *testing.T) {
	if !IsAirportHubForCarrier("AA", "ORD") {
		t.Fatal("expected ORD to be an American Airlines hub")
	}
	if !IsAirportHubForCarrier("aa", "jfk") {
		t.Fatal("expected case-insensitive lookup to treat JFK as an AA hub")
	}
	if IsAirportHubForCarrier("AA", "MDW") {
		t.Fatal("expected MDW not to be an American Airlines hub")
	}
	if IsAirportHubForCarrier("ZZ", "ORD") {
		t.Fatal("expected unknown carrier to have no hubs")
	}
}

func TestAirportPairHubScorePrioritizesCarrierHubs(t *testing.T) {
	// AA hubs: DFW, CLT, ORD, MIA, PHL, LAX, JFK. MDW (Southwest) and LGA are not AA hubs.
	ordJFK := AirportPairHubScore("ORD", "JFK", []string{"AA"})
	mdwLGA := AirportPairHubScore("MDW", "LGA", []string{"AA"})
	if ordJFK <= mdwLGA {
		t.Fatalf("expected AA hub pair ORD->JFK (%d) to outrank non-hub pair MDW->LGA (%d)", ordJFK, mdwLGA)
	}

	// Without carrier preference, major hubs still outrank secondary airports.
	if AirportHubScore("ORD", nil) <= AirportHubScore("MDW", nil) {
		t.Fatalf("expected ORD hub score to exceed MDW hub score")
	}
	if AirportHubScore("", []string{"AA"}) != 0 {
		t.Fatal("expected empty airport code to score zero")
	}

	// Preferred hubs get a decisive bonus (+10) over generic hub membership.
	if AirportHubScore("ORD", []string{"AA"}) <= AirportHubScore("ORD", nil) {
		t.Fatal("expected carrier preference to boost the hub score")
	}
}

func TestGetAirline(t *testing.T) {
	al, ok := GetAirline("aa")
	if !ok || al.Code != "AA" || al.Name == "" {
		t.Fatalf("expected AA airline metadata, got %+v (ok=%v)", al, ok)
	}
	if _, ok := GetAirline("ZZ"); ok {
		t.Fatal("expected unknown carrier to be missing")
	}
}
