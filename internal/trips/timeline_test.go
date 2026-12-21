package trips

import (
	"testing"

	"travel-app/internal/db"
)

func TestBuildTimelineSeedLondonAndTokyo(t *testing.T) {
	all := seedBookingsFixture()
	// London/Paris trip: bk-101 (JFK->LHR Dec 18 19:30 -> Dec 19 07:15), bk-108 (Airbnb Dec 19->23), bk-104 (Eurostar Dec 23)
	londonTrip := db.Trip{ID: "trip-lon", Name: "London / Paris"}
	tl := BuildTimeline(londonTrip, []db.Booking{all[0], all[7], all[3]})

	if len(tl.Days) != 3 {
		t.Fatalf("expected 3 active days (Dec 18, Dec 19, Dec 23), got %d", len(tl.Days))
	}
	// Overnight flight Dec 18->19 covers night of Dec 18, Airbnb covers Dec 19..22 -> ZERO uncovered nights!
	for _, a := range tl.Alerts {
		if a.Code == "uncovered_night" {
			t.Fatalf("unexpected uncovered_night alert for London seed trip: %+v", a)
		}
	}

	// Tokyo trip: bk-102 (SFO Jan 14 11:20 -> HND Jan 15 15:35) + bk-107 (Hotel Jan 15 15:00 -> Jan 18 11:00)
	tokyoTrip := db.Trip{ID: "trip-tyo", Name: "Tokyo"}
	tlTyo := BuildTimeline(tokyoTrip, []db.Booking{all[1], all[6]})
	for _, a := range tlTyo.Alerts {
		if a.Code == "uncovered_night" {
			t.Fatalf("unexpected uncovered_night alert for Tokyo seed trip: %+v", a)
		}
		if a.Severity == SeverityError {
			t.Fatalf("unexpected error alert for Tokyo seed trip: %+v", a)
		}
	}
}

func TestBuildTimelineConflictsMetroTransfersAndDismissedNights(t *testing.T) {
	trip := db.Trip{
		ID:            "trip-test",
		Name:          "Test Alerts",
		CoveredNights: []string{"2026-12-20"},
	}
	bookings := []db.Booking{
		{
			ID: "b1", Type: db.BookingTypeFlight, Carrier: "ANA", VehicleNumber: "NH 1",
			Origin: "SFO", Destination: "HND",
			DepartureTZ: "America/Los_Angeles", ArrivalTZ: "Asia/Tokyo",
			DepartureUTC: "2026-12-19T01:00:00Z", ArrivalUTC: "2026-12-19T12:00:00Z", // 21:00 JST Dec 19
			Status: "confirmed",
		},
		{
			ID: "b2", Type: db.BookingTypeFlight, Carrier: "JAL", VehicleNumber: "JL 2",
			Origin: "NRT", Destination: "CTS", // Cross-airport transfer HND -> NRT in TYO (90m gap < 2h!)
			DepartureTZ: "Asia/Tokyo", ArrivalTZ: "Asia/Tokyo",
			DepartureUTC: "2026-12-19T13:30:00Z", ArrivalUTC: "2026-12-19T15:00:00Z",
			Status: "confirmed",
		},
		{
			ID: "b3", Type: db.BookingTypeFlight, Carrier: "JAL", VehicleNumber: "JL 3",
			Origin: "CTS", Destination: "HND", // Same-airport tight connection at CTS (30m < 45m)
			DepartureTZ: "Asia/Tokyo", ArrivalTZ: "Asia/Tokyo",
			DepartureUTC: "2026-12-19T15:30:00Z", ArrivalUTC: "2026-12-19T17:00:00Z",
			Status: "confirmed",
		},
		{
			ID: "b4", Type: db.BookingTypeHotel, Carrier: "Tokyo Inn",
			Origin: "TYO", Destination: "TYO",
			DepartureTZ: "Asia/Tokyo", ArrivalTZ: "Asia/Tokyo",
			DepartureUTC: "2026-12-21T06:00:00Z", ArrivalUTC: "2026-12-22T03:00:00Z", // checkout Dec 22 12:00 JST
			Status: "confirmed",
		},
		{
			ID: "b5", Type: db.BookingTypeFlight, Carrier: "ANA", VehicleNumber: "NH 9",
			Origin: "HND", Destination: "SFO", // departs Dec 22 10:00 JST (before hotel checkout 12:00 JST!)
			DepartureTZ: "Asia/Tokyo", ArrivalTZ: "America/Los_Angeles",
			DepartureUTC: "2026-12-22T01:00:00Z", ArrivalUTC: "2026-12-22T10:00:00Z",
			Status: "confirmed",
		},
	}

	tl := BuildTimeline(trip, bookings)

	codes := make(map[string]int)
	var dismissedFound bool
	for _, a := range tl.Alerts {
		codes[a.Code]++
		if a.Code == "uncovered_night" && a.Date == "2026-12-20" {
			dismissedFound = true
		}
	}
	if codes["tight_connection_metro_transfer"] != 1 {
		t.Fatalf("expected 1 tight_connection_metro_transfer alert (HND->NRT 90m), got %d (alerts=%+v)", codes["tight_connection_metro_transfer"], tl.Alerts)
	}
	if codes["tight_connection_same_hub"] != 1 {
		t.Fatalf("expected 1 tight_connection_same_hub alert (CTS 30m), got %d", codes["tight_connection_same_hub"])
	}
	if codes["lodging_checkout_after_departure"] != 1 {
		t.Fatalf("expected 1 lodging_checkout_after_departure warning, got %d", codes["lodging_checkout_after_departure"])
	}
	if dismissedFound {
		t.Fatal("expected dismissed night 2026-12-20 not to emit uncovered_night alert")
	}
}
