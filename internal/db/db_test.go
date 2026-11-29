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
}
