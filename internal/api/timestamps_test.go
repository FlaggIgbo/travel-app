package api

import (
	"os"
	"path/filepath"
	"regexp"
	"testing"
	"time"

	"travel-app/internal/db"
)

func TestNormalizeBookingTimestampsSeedDataAndDST(t *testing.T) {
	// bk-101: JFK -> LHR (cross-TZ, EST vs GMT = 6h45m)
	bk101 := db.Booking{
		ID:            "bk-101",
		Type:          db.BookingTypeFlight,
		Origin:        "JFK",
		Destination:   "LHR",
		DepartureTime: "2026-12-18 19:30",
		ArrivalTime:   "2026-12-19 07:15",
	}
	normalizeBookingTimestamps(&bk101)
	if bk101.DepartureTZ != "America/New_York" || bk101.ArrivalTZ != "Europe/London" {
		t.Fatalf("unexpected bk-101 TZ: %s -> %s", bk101.DepartureTZ, bk101.ArrivalTZ)
	}
	if bk101.DepartureUTC != "2026-12-19T00:30:00Z" || bk101.ArrivalUTC != "2026-12-19T07:15:00Z" {
		t.Fatalf("unexpected bk-101 UTC: %s -> %s", bk101.DepartureUTC, bk101.ArrivalUTC)
	}

	// bk-102: SFO -> HND (Date Line crossing)
	bk102 := db.Booking{
		ID:            "bk-102",
		Type:          db.BookingTypeFlight,
		Origin:        "SFO",
		Destination:   "HND",
		DepartureTime: "2027-01-14 11:20",
		ArrivalTime:   "2027-01-15 15:35",
	}
	normalizeBookingTimestamps(&bk102)
	depT, _ := time.Parse(time.RFC3339, bk102.DepartureUTC)
	arrT, _ := time.Parse(time.RFC3339, bk102.ArrivalUTC)
	if arrT.Sub(depT) != 11*time.Hour+15*time.Minute {
		t.Fatalf("expected SFO->HND duration 11h15m, got %v", arrT.Sub(depT))
	}

	// bk-104: Eurostar XPG -> STP (non-airport rail stations)
	bk104 := db.Booking{
		ID:              "bk-104",
		Type:            db.BookingTypeTrain,
		Origin:          "XPG",
		OriginName:      "Paris Gare du Nord",
		Destination:     "STP",
		DestinationName: "London St Pancras Intl",
		DepartureTime:   "2026-12-23 13:12",
		ArrivalTime:     "2026-12-23 14:30",
	}
	normalizeBookingTimestamps(&bk104)
	if bk104.DepartureTZ != "Europe/Paris" || bk104.ArrivalTZ != "Europe/London" {
		t.Fatalf("unexpected bk-104 TZ: %s -> %s", bk104.DepartureTZ, bk104.ArrivalTZ)
	}
	if bk104.DepartureUTC != "2026-12-23T12:12:00Z" || bk104.ArrivalUTC != "2026-12-23T14:30:00Z" {
		t.Fatalf("unexpected bk-104 UTC: %s -> %s", bk104.DepartureUTC, bk104.ArrivalUTC)
	}

	// bk-107: Park Hyatt Tokyo lodging (both check-in and check-out share property TZ)
	bk107 := db.Booking{
		ID:              "bk-107",
		Type:            db.BookingTypeHotel,
		Origin:          "TYO",
		OriginName:      "Tokyo City Center",
		Destination:     "TYO",
		DestinationName: "Park Hyatt Tokyo, Shinjuku",
		DepartureTime:   "2027-01-15 15:00",
		ArrivalTime:     "2027-01-18 11:00",
	}
	normalizeBookingTimestamps(&bk107)
	if bk107.DepartureTZ != "Asia/Tokyo" || bk107.ArrivalTZ != "Asia/Tokyo" {
		t.Fatalf("unexpected bk-107 TZ: %s / %s", bk107.DepartureTZ, bk107.ArrivalTZ)
	}

	// User explicit timezone fallback override for unmapped stop
	custom := db.Booking{
		ID:            "bk-custom",
		Type:          db.BookingTypeBus,
		Origin:        "UNMAPPED1",
		Destination:   "UNMAPPED2",
		DepartureTZ:   "America/Chicago",
		ArrivalTZ:     "America/New_York",
		DepartureTime: "2026-07-10 09:00",
		ArrivalTime:   "2026-07-10 14:00",
	}
	normalizeBookingTimestamps(&custom)
	if custom.DepartureUTC != "2026-07-10T14:00:00Z" || custom.ArrivalUTC != "2026-07-10T18:00:00Z" {
		t.Fatalf("expected explicit TZ override UTCs, got %s -> %s", custom.DepartureUTC, custom.ArrivalUTC)
	}
}

func TestSeedDataIncludesNormalizedTimestamps(t *testing.T) {
	seedBytes, err := os.ReadFile(filepath.Join("..", "..", "db", "seed_data.sql"))
	if err != nil {
		t.Fatalf("read seed_data.sql: %v", err)
	}

	rowRe := regexp.MustCompile(`(?s)\(\s*'([^']+)',\s*'[^']+',\s*'([^']+)',\s*'[^']+',\s*'[^']+',\s*'[^']+',\s*'([^']+)',\s*'([^']+)',\s*'([^']+)',\s*'([^']+)',\s*'([^']+)',\s*'([^']+)',\s*'([^']+)',\s*'([^']+)',\s*'([^']+)',\s*'([^']+)'`)
	matches := rowRe.FindAllStringSubmatch(string(seedBytes), -1)
	if len(matches) != 8 {
		t.Fatalf("expected 8 seeded booking rows in seed_data.sql, found %d", len(matches))
	}

	for _, m := range matches {
		b := db.Booking{
			ID:              m[1],
			Type:            db.BookingType(m[2]),
			Origin:          m[3],
			OriginName:      m[4],
			Destination:     m[5],
			DestinationName: m[6],
			DepartureTime:   m[7],
			ArrivalTime:     m[8],
		}
		gotDepUTC, gotArrUTC, gotDepTZ, gotArrTZ := m[9], m[10], m[11], m[12]

		normalizeBookingTimestamps(&b)
		if gotDepUTC != b.DepartureUTC || gotArrUTC != b.ArrivalUTC ||
			gotDepTZ != b.DepartureTZ || gotArrTZ != b.ArrivalTZ {
			t.Fatalf("seed row %s mismatch: got (%s, %s, %s, %s), want (%s, %s, %s, %s)",
				b.ID, gotDepUTC, gotArrUTC, gotDepTZ, gotArrTZ,
				b.DepartureUTC, b.ArrivalUTC, b.DepartureTZ, b.ArrivalTZ)
		}
	}
}

func TestDestinationCityFor(t *testing.T) {
	cases := []struct {
		name string
		b    db.Booking
		want string
	}{
		{
			name: "flight airport",
			b:    db.Booking{Type: db.BookingTypeFlight, Origin: "LGA", Destination: "ORD"},
			want: "Chicago",
		},
		{
			name: "london airport",
			b:    db.Booking{Type: db.BookingTypeFlight, Origin: "JFK", Destination: "LHR"},
			want: "London",
		},
		{
			name: "train station",
			b:    db.Booking{Type: db.BookingTypeTrain, Origin: "NYP", Destination: "WAS"},
			want: "Washington",
		},
		{
			name: "bus terminal in New York",
			b:    db.Booking{Type: db.BookingTypeBus, Origin: "BOS", Destination: "PABT"},
			want: "New York",
		},
		{
			name: "hotel uses city origin",
			b:    db.Booking{Type: db.BookingTypeHotel, Origin: "TYO", Destination: "PROP", DestinationName: "Park Hyatt"},
			want: "Tokyo",
		},
	}

	for _, tc := range cases {
		if got := destinationCityFor(tc.b); got != tc.want {
			t.Fatalf("%s: destinationCityFor() = %q, want %q", tc.name, got, tc.want)
		}
	}
}
