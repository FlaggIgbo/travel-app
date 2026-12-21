package trips

import (
	"testing"

	"travel-app/internal/db"
)

func seedBookingsFixture() []db.Booking {
	return []db.Booking{
		{
			ID: "bk-101", Type: db.BookingTypeFlight, ConfirmationCode: "BA-89241",
			Origin: "JFK", OriginName: "John F. Kennedy Intl, New York",
			Destination: "LHR", DestinationName: "Heathrow, London",
			DepartureTime: "2026-12-18 19:30", ArrivalTime: "2026-12-19 07:15",
			DepartureTZ: "America/New_York", ArrivalTZ: "Europe/London",
			DepartureUTC: "2026-12-19T00:30:00Z", ArrivalUTC: "2026-12-19T07:15:00Z",
			Status: "upcoming",
		},
		{
			ID: "bk-102", Type: db.BookingTypeFlight, ConfirmationCode: "NH-44910",
			Origin: "SFO", OriginName: "San Francisco Intl",
			Destination: "HND", DestinationName: "Haneda, Tokyo",
			DepartureTime: "2027-01-14 11:20", ArrivalTime: "2027-01-15 15:35",
			DepartureTZ: "America/Los_Angeles", ArrivalTZ: "Asia/Tokyo",
			DepartureUTC: "2027-01-14T19:20:00Z", ArrivalUTC: "2027-01-15T06:35:00Z",
			Status: "confirmed",
		},
		{
			ID: "bk-103", Type: db.BookingTypeTrain, ConfirmationCode: "AC-78921",
			Origin: "NYP", OriginName: "New York Penn Station",
			Destination: "WAS", DestinationName: "Washington Union Station",
			DepartureTime: "2026-12-05 08:00", ArrivalTime: "2026-12-05 10:55",
			DepartureTZ: "America/New_York", ArrivalTZ: "America/New_York",
			DepartureUTC: "2026-12-05T13:00:00Z", ArrivalUTC: "2026-12-05T15:55:00Z",
			Status: "upcoming",
		},
		{
			ID: "bk-104", Type: db.BookingTypeTrain, ConfirmationCode: "ES-33120",
			Origin: "XPG", OriginName: "Paris Gare du Nord",
			Destination: "STP", DestinationName: "London St Pancras Intl",
			DepartureTime: "2026-12-23 13:12", ArrivalTime: "2026-12-23 14:30",
			DepartureTZ: "Europe/Paris", ArrivalTZ: "Europe/London",
			DepartureUTC: "2026-12-23T12:12:00Z", ArrivalUTC: "2026-12-23T14:30:00Z",
			Status: "confirmed",
		},
		{
			ID: "bk-105", Type: db.BookingTypeBus, ConfirmationCode: "FL-90214",
			Origin: "BOS", OriginName: "Boston South Station",
			Destination: "PABT", DestinationName: "New York Port Authority",
			DepartureTime: "2026-12-02 09:30", ArrivalTime: "2026-12-02 14:15",
			DepartureTZ: "America/New_York", ArrivalTZ: "America/New_York",
			DepartureUTC: "2026-12-02T14:30:00Z", ArrivalUTC: "2026-12-02T19:15:00Z",
			Status: "upcoming",
		},
		{
			ID: "bk-106", Type: db.BookingTypeBus, ConfirmationCode: "GH-66129",
			Origin: "SEA", OriginName: "Seattle Greyhound Station",
			Destination: "VAC", DestinationName: "Vancouver Pacific Central",
			DepartureTime: "2026-11-10 07:45", ArrivalTime: "2026-11-10 11:30",
			DepartureTZ: "America/Los_Angeles", ArrivalTZ: "America/Vancouver",
			DepartureUTC: "2026-11-10T15:45:00Z", ArrivalUTC: "2026-11-10T19:30:00Z",
			Status: "completed",
		},
		{
			ID: "bk-107", Type: db.BookingTypeHotel, ConfirmationCode: "HT-55412",
			Origin: "TYO", OriginName: "Tokyo City Center",
			Destination: "TYO", DestinationName: "Park Hyatt Tokyo, Shinjuku",
			DepartureTime: "2027-01-15 15:00", ArrivalTime: "2027-01-18 11:00",
			DepartureTZ: "Asia/Tokyo", ArrivalTZ: "Asia/Tokyo",
			DepartureUTC: "2027-01-15T06:00:00Z", ArrivalUTC: "2027-01-18T02:00:00Z",
			Status: "confirmed",
		},
		{
			ID: "bk-108", Type: db.BookingTypeAirbnb, ConfirmationCode: "AB-99401",
			Origin: "LHR", OriginName: "London Kensington",
			Destination: "LHR", DestinationName: "Kensington High St Homestay",
			DepartureTime: "2026-12-19 15:00", ArrivalTime: "2026-12-23 10:00",
			DepartureTZ: "Europe/London", ArrivalTZ: "Europe/London",
			DepartureUTC: "2026-12-19T15:00:00Z", ArrivalUTC: "2026-12-23T10:00:00Z",
			Status: "upcoming",
		},
	}
}

func TestComputeGroupingPlanSeedData(t *testing.T) {
	bookings := seedBookingsFixture()
	// Add a cancelled booking that overlaps London dates; it must be excluded.
	bookings = append(bookings, db.Booking{
		ID: "bk-cancelled", Type: db.BookingTypeHotel, Origin: "LHR", Destination: "LHR",
		DepartureTime: "2026-12-20 15:00", ArrivalTime: "2026-12-22 11:00",
		DepartureTZ: "Europe/London", ArrivalTZ: "Europe/London",
		DepartureUTC: "2026-12-20T15:00:00Z", ArrivalUTC: "2026-12-22T11:00:00Z",
		Status: "cancelled",
	})

	plan := ComputeGroupingPlan("usr-demo-alex", nil, bookings)

	if _, ok := plan.BookingTripMap["bk-cancelled"]; ok {
		t.Fatal("expected cancelled booking to be excluded from trips")
	}

	// London / Paris trip must group bk-101, bk-108, bk-104 via LHR/STP -> LON & adjacent dates
	t101 := plan.BookingTripMap["bk-101"]
	t108 := plan.BookingTripMap["bk-108"]
	t104 := plan.BookingTripMap["bk-104"]
	if t101 == "" || t101 != t108 || t101 != t104 {
		t.Fatalf("expected bk-101, bk-108, bk-104 in same London/Paris trip, got %q, %q, %q", t101, t108, t104)
	}

	// Tokyo trip must group bk-102 + bk-107 via HND/TYO -> TYO
	t102 := plan.BookingTripMap["bk-102"]
	t107 := plan.BookingTripMap["bk-107"]
	if t102 == "" || t102 != t107 {
		t.Fatalf("expected bk-102 and bk-107 in same Tokyo trip, got %q and %q", t102, t107)
	}
	if t101 == t102 {
		t.Fatal("expected London/Paris and Tokyo to be separate trips")
	}

	// bk-105 (BOS->NYC Dec 2) and bk-103 (NYC->WAS Dec 5) should split at home-city NYC boundary
	if plan.BookingTripMap["bk-105"] == plan.BookingTripMap["bk-103"] {
		t.Fatalf("expected bk-105 and bk-103 to split across NYC home-city boundary, both got %q", plan.BookingTripMap["bk-103"])
	}
}

func TestComputeGroupingPlanPreservesLockedTripsAndMultiLegSegments(t *testing.T) {
	lockedTrip := db.Trip{
		ID:       "trip-custom-locked",
		UserID:   "u1",
		Name:     "My Locked Euro Trip",
		IsLocked: true,
	}

	bookings := []db.Booking{
		{
			ID: "bk-locked", TripID: "trip-custom-locked", Type: db.BookingTypeFlight,
			Origin: "JFK", Destination: "LHR",
			DepartureUTC: "2026-12-19T00:30:00Z", ArrivalUTC: "2026-12-19T07:15:00Z",
			Status: "confirmed",
		},
		{
			ID: "bk-multileg", Type: db.BookingTypeFlight, TripType: "roundtrip",
			Origin: "SFO", Destination: "NRT",
			DepartureUTC: "2027-01-14T19:20:00Z", ArrivalUTC: "2027-01-20T18:00:00Z",
			Status: "confirmed",
			Segments: []db.BookingSegment{
				{Origin: "SFO", Destination: "NRT", DepartureUTC: "2027-01-14T19:20:00Z", ArrivalUTC: "2027-01-15T06:35:00Z"},
				{Origin: "NRT", Destination: "SFO", DepartureUTC: "2027-01-20T09:00:00Z", ArrivalUTC: "2027-01-20T18:00:00Z"},
			},
		},
		{
			ID: "bk-hotel-tokyo", Type: db.BookingTypeHotel,
			Origin: "TYO", Destination: "TYO",
			DepartureUTC: "2027-01-15T06:00:00Z", ArrivalUTC: "2027-01-20T02:00:00Z",
			Status: "confirmed",
		},
	}

	plan := ComputeGroupingPlan("u1", []db.Trip{lockedTrip}, bookings)

	if _, reassigned := plan.BookingTripMap["bk-locked"]; reassigned {
		t.Fatal("expected locked booking to remain untouched by unlocked regrouping")
	}
	if plan.BookingTripMap["bk-multileg"] == "" || plan.BookingTripMap["bk-multileg"] != plan.BookingTripMap["bk-hotel-tokyo"] {
		t.Fatalf("expected multileg NRT flight and TYO hotel to group together, got %q vs %q",
			plan.BookingTripMap["bk-multileg"], plan.BookingTripMap["bk-hotel-tokyo"])
	}
}

func TestComputeGroupingPlanTwoOneWayRoundTrip(t *testing.T) {
	originDestPairs := [][2]string{
		{"JFK", "LHR"}, // destination metro sorts alphabetically before home
		{"LHR", "JFK"},
		{"SFO", "HND"},
	}
	for _, pair := range originDestPairs {
		origin, dest := pair[0], pair[1]
		t.Run(origin+"-"+dest, func(t *testing.T) {
			bookings := []db.Booking{
				{
					ID: "outbound", Type: db.BookingTypeFlight,
					Origin: origin, Destination: dest,
					DepartureUTC: "2027-01-14T19:20:00Z", ArrivalUTC: "2027-01-15T06:35:00Z",
					Status: "confirmed",
				},
				{
					ID: "return", Type: db.BookingTypeFlight,
					Origin: dest, Destination: origin,
					DepartureUTC: "2027-01-20T09:00:00Z", ArrivalUTC: "2027-01-20T18:00:00Z",
					Status: "confirmed",
				},
			}

			plan := ComputeGroupingPlan("u1", nil, bookings)
			outboundTrip := plan.BookingTripMap["outbound"]
			returnTrip := plan.BookingTripMap["return"]
			if outboundTrip == "" || outboundTrip != returnTrip {
				t.Fatalf("expected outbound %s->%s and return %s->%s in one trip, got %q and %q",
					origin, dest, dest, origin, outboundTrip, returnTrip)
			}
			if len(plan.UnlockedTrips) != 1 {
				t.Fatalf("expected 1 trip for a round trip, got %d", len(plan.UnlockedTrips))
			}
		})
	}
}
