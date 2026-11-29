package db

import (
	"os"
	"path/filepath"
	"testing"
)

func TestBookingsCRUD(t *testing.T) {
	tempDir, err := os.MkdirTemp("", "travel_db_test_*")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(tempDir)

	// Copy schema and seed
	schemaData, err := os.ReadFile(filepath.Join("..", "..", "db", "schema.sql"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(tempDir, "db"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tempDir, "db", "schema.sql"), schemaData, 0644); err != nil {
		t.Fatal(err)
	}

	database, err := New(tempDir)
	if err != nil {
		t.Fatalf("Failed to open database: %v", err)
	}
	defer database.Close()

	// 1. Create a booking
	booking, err := database.CreateBooking(Booking{
		Type:             "flight",
		ConfirmationCode: "TEST-123",
		Carrier:          "Delta",
		VehicleNumber:    "DL 400",
		Origin:           "JFK",
		Destination:      "SFO",
		DepartureTime:    "2026-12-01 08:00",
		ArrivalTime:      "2026-12-01 11:30",
		PassengerName:    "Test User",
		Price:            350.00,
		Status:           "confirmed",
	})
	if err != nil {
		t.Fatalf("Failed to create booking: %v", err)
	}
	if booking.ID == "" {
		t.Errorf("Expected ID to be populated, got empty")
	}

	// 2. Read booking
	fetched, err := database.GetBooking(booking.ID)
	if err != nil || fetched == nil {
		t.Fatalf("Failed to fetch booking: %v", err)
	}
	if fetched.ConfirmationCode != "TEST-123" {
		t.Errorf("Expected confirmation code TEST-123, got %s", fetched.ConfirmationCode)
	}

	// 3. List bookings
	list, err := database.ListBookings("flight", "", "")
	if err != nil {
		t.Fatalf("Failed to list bookings: %v", err)
	}
	if len(list) != 1 {
		t.Errorf("Expected 1 booking, got %d", len(list))
	}

	// 4. Delete booking
	if err := database.DeleteBooking(booking.ID); err != nil {
		t.Fatalf("Failed to delete booking: %v", err)
	}

	// 5. Test Hotel booking
	hotelBooking, err := database.CreateBooking(Booking{
		Type:             BookingTypeHotel,
		ConfirmationCode: "HTL-9988",
		Carrier:          "Marriott",
		VehicleNumber:    "Room 402",
		Origin:           "NYC",
		Destination:      "PROP",
		DepartureTime:    "2026-12-15 15:00",
		ArrivalTime:      "2026-12-18 11:00",
		PassengerName:    "Test Guest",
		Price:            450.00,
		Status:           "confirmed",
	})
	if err != nil {
		t.Fatalf("Failed to create hotel booking: %v", err)
	}
	if hotelBooking.Type != BookingTypeHotel {
		t.Errorf("Expected type %s, got %s", BookingTypeHotel, hotelBooking.Type)
	}

	// 6. Test Airbnb/Homestay booking
	airbnbBooking, err := database.CreateBooking(Booking{
		Type:             BookingTypeAirbnb,
		ConfirmationCode: "BNB-5541",
		Carrier:          "Airbnb",
		VehicleNumber:    "Listing #9910",
		Origin:           "LON",
		Destination:      "PROP",
		DepartureTime:    "2026-12-20 15:00",
		ArrivalTime:      "2026-12-25 10:00",
		PassengerName:    "Test Guest",
		Price:            600.00,
		Status:           "confirmed",
	})
	if err != nil {
		t.Fatalf("Failed to create airbnb booking: %v", err)
	}
	if airbnbBooking.Type != BookingTypeAirbnb {
		t.Errorf("Expected type %s, got %s", BookingTypeAirbnb, airbnbBooking.Type)
	}

	hotelList, err := database.ListBookings("hotel", "", "")
	if err != nil || len(hotelList) != 1 {
		t.Fatalf("Expected 1 hotel booking in list, got %d (err: %v)", len(hotelList), err)
	}

	airbnbList, err := database.ListBookings("airbnb", "", "")
	if err != nil || len(airbnbList) != 1 {
		t.Fatalf("Expected 1 airbnb booking in list, got %d (err: %v)", len(airbnbList), err)
	}
}

func TestBookingTypeEnum(t *testing.T) {
	validTypes := []BookingType{
		BookingTypeFlight,
		BookingTypePlane,
		BookingTypeTrain,
		BookingTypeBus,
		BookingTypeHotel,
		BookingTypeAirbnb,
		BookingTypeHomestay,
	}

	for _, bt := range validTypes {
		if !bt.IsValid() {
			t.Errorf("Expected %s to be valid", bt)
		}
	}

	if BookingType("spaceship").IsValid() {
		t.Errorf("Expected 'spaceship' to be invalid")
	}

	if BookingTypePlane.Normalize() != BookingTypeFlight {
		t.Errorf("Expected BookingTypePlane to normalize to %s, got %s", BookingTypeFlight, BookingTypePlane.Normalize())
	}
}
