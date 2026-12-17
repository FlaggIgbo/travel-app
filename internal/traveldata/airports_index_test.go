package traveldata

import (
	"strings"
	"testing"
)

func TestGlobalEmbeddedAirportsMumbaiAndNYC(t *testing.T) {
	code, aps := ResolveSearchCode("Mumbai")
	if code != "BOM" {
		t.Fatalf("expected Mumbai -> BOM, got %q", code)
	}
	hasBOM, hasNMI := false, false
	for _, ap := range aps {
		if ap.Code == "BOM" {
			hasBOM = true
		}
		if ap.Code == "NMI" {
			hasNMI = true
		}
	}
	if !hasBOM || !hasNMI {
		t.Fatalf("expected Mumbai airports to include both BOM and NMI, got %+v", aps)
	}

	aliasCode, _ := ResolveSearchCode("Bombay")
	if aliasCode != "BOM" {
		t.Fatalf("expected Bombay alias -> BOM, got %q", aliasCode)
	}

	groups := SearchAirports("mumbai", 5)
	if len(groups) == 0 || groups[0].Code != "BOM" || !groups[0].IsMetro {
		t.Fatalf("expected first SearchAirports(mumbai) group to be BOM metro, got %+v", groups)
	}

	nycGroups := SearchAirports("nyc", 5)
	if len(nycGroups) == 0 || nycGroups[0].Code != "NYC" || !nycGroups[0].IsMetro {
		t.Fatalf("expected first SearchAirports(nyc) group to be NYC metro, got %+v", nycGroups)
	}

	dur := EstimateFlightDuration("JFK", "BOM")
	if !strings.HasPrefix(dur, "~15h") && !strings.HasPrefix(dur, "~16h") {
		t.Fatalf("expected realistic JFK->BOM duration ~15h-16h, got %q", dur)
	}
}
