package traveldata

import (
	"testing"
	"time"
)

func TestResolveLocationAirportsAndSeedStations(t *testing.T) {
	cases := []struct {
		btype    string
		code     string
		name     string
		wantCity string
		wantTZ   string
	}{
		{"flight", "JFK", "", "NYC", "America/New_York"},
		{"flight", "LHR", "", "LON", "Europe/London"},
		{"flight", "HND", "", "TYO", "Asia/Tokyo"},
		{"flight", "NRT", "", "TYO", "Asia/Tokyo"},
		{"flight", "BOM", "", "BOM", "Asia/Kolkata"},
		{"flight", "NMI", "", "BOM", "Asia/Kolkata"},
		{"train", "NYP", "New York Penn Station", "NYC", "America/New_York"},
		{"train", "XPG", "Paris Gare du Nord", "PAR", "Europe/Paris"},
		{"train", "STP", "London St Pancras Intl", "LON", "Europe/London"},
		{"", "STP", "London St Pancras Intl", "LON", "Europe/London"},
		{"bus", "PABT", "New York Port Authority", "NYC", "America/New_York"},
		{"hotel", "TYO", "Park Hyatt Tokyo, Shinjuku", "TYO", "Asia/Tokyo"},
		{"airbnb", "", "London Kensington", "LON", "Europe/London"},
	}

	for _, tc := range cases {
		res, ok := ResolveLocationForType(tc.btype, tc.code, tc.name)
		if !ok {
			t.Fatalf("ResolveLocationForType(%q, %q, %q) failed", tc.btype, tc.code, tc.name)
		}
		if res.CityCode != tc.wantCity {
			t.Errorf("ResolveLocationForType(%q, %q, %q).CityCode = %q, want %q", tc.btype, tc.code, tc.name, res.CityCode, tc.wantCity)
		}
		if res.IANATimezone != tc.wantTZ {
			t.Errorf("ResolveLocationForType(%q, %q, %q).IANATimezone = %q, want %q", tc.btype, tc.code, tc.name, res.IANATimezone, tc.wantTZ)
		}
	}
}

func TestNormalizeLocalTimestampCrossTZAndDST(t *testing.T) {
	// bk-101: JFK 2026-12-18 19:30 (EST -05:00) -> LHR 2026-12-19 07:15 (GMT +00:00) = 6h 45m
	depUTC, depWall, depTZ, err := NormalizeLocalTimestamp("2026-12-18 19:30", "America/New_York")
	if err != nil {
		t.Fatalf("dep NormalizeLocalTimestamp error: %v", err)
	}
	if depUTC != "2026-12-19T00:30:00Z" || depWall != "2026-12-18 19:30" || depTZ != "America/New_York" {
		t.Fatalf("unexpected dep normalization: utc=%q wall=%q tz=%q", depUTC, depWall, depTZ)
	}

	arrUTC, _, _, err := NormalizeLocalTimestamp("2026-12-19 07:15", "Europe/London")
	if err != nil {
		t.Fatalf("arr NormalizeLocalTimestamp error: %v", err)
	}
	depT, _ := time.Parse(time.RFC3339, depUTC)
	arrT, _ := time.Parse(time.RFC3339, arrUTC)
	if dur := arrT.Sub(depT); dur != 6*time.Hour+45*time.Minute {
		t.Fatalf("expected JFK->LHR duration 6h45m, got %v", dur)
	}

	// Summer EDT (-04:00) vs Winter EST (-05:00)
	julUTC, _, _, err := NormalizeLocalTimestamp("2026-07-15 19:30", "America/New_York")
	if err != nil {
		t.Fatalf("summer NormalizeLocalTimestamp error: %v", err)
	}
	if julUTC != "2026-07-15T23:30:00Z" {
		t.Fatalf("expected EDT 23:30Z, got %q", julUTC)
	}
	julT, _ := time.Parse(time.RFC3339, julUTC)
	if got := FormatShortTZAt("America/New_York", julT); got != "EDT" {
		t.Fatalf("expected EDT in July, got %q", got)
	}
	if got := FormatShortTZAt("America/New_York", depT); got != "EST" {
		t.Fatalf("expected EST in December, got %q", got)
	}

	// bk-102: SFO 2027-01-14 11:20 (PST -08:00) -> HND 2027-01-15 15:35 (JST +09:00) crosses Date Line
	sfoUTC, _, _, err := NormalizeLocalTimestamp("2027-01-14 11:20", "America/Los_Angeles")
	if err != nil {
		t.Fatalf("SFO NormalizeLocalTimestamp error: %v", err)
	}
	hndUTC, _, _, err := NormalizeLocalTimestamp("2027-01-15 15:35", "Asia/Tokyo")
	if err != nil {
		t.Fatalf("HND NormalizeLocalTimestamp error: %v", err)
	}
	sfoT, _ := time.Parse(time.RFC3339, sfoUTC)
	hndT, _ := time.Parse(time.RFC3339, hndUTC)
	if dur := hndT.Sub(sfoT); dur != 11*time.Hour+15*time.Minute {
		t.Fatalf("expected SFO->HND duration 11h15m across Date Line, got %v", dur)
	}
}

func TestAirportTimezoneLabelUsesEmbeddedDataset(t *testing.T) {
	// Ensure airports outside the old 55-airport map (like BOM, NMI, SYD, DEL) resolve.
	if got := AirportTimezoneLabel("", "BOM"); got == "" {
		t.Fatal("expected BOM timezone label from embedded airports dataset")
	}
	if got := AirportTimezoneLabel("", "NMI"); got == "" {
		t.Fatal("expected NMI timezone label from embedded airports dataset")
	}
	if got := AirportTimezoneLabel("", "JFK"); got != "ET" {
		t.Fatalf("expected JFK -> ET, got %q", got)
	}
}
