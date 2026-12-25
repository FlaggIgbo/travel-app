package db

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func openTestDB(t *testing.T) (*DB, func()) {
	t.Helper()
	if os.Getenv("TURSO_DATABASE_URL") == "" && os.Getenv("LIBSQL_URL") == "" {
		t.Skip("TURSO_DATABASE_URL not set; skipping Turso DB test")
	}
	tempDir, err := os.MkdirTemp("", "travel_db_test_*")
	if err != nil {
		t.Fatal(err)
	}

	schemaData, err := os.ReadFile(filepath.Join("..", "..", "db", "schema.sql"))
	if err != nil {
		os.RemoveAll(tempDir)
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(tempDir, "db"), 0755); err != nil {
		os.RemoveAll(tempDir)
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tempDir, "db", "schema.sql"), schemaData, 0644); err != nil {
		os.RemoveAll(tempDir)
		t.Fatal(err)
	}

	if os.Getenv("TURSO_DATABASE_URL") == "" && os.Getenv("LIBSQL_URL") == "" {
		t.Skip("TURSO_DATABASE_URL not set; skipping Turso DB test")
	}
	database, err := New(tempDir)
	if err != nil {
		os.RemoveAll(tempDir)
		t.Fatalf("Failed to open database: %v", err)
	}

	return database, func() {
		database.Close()
		os.RemoveAll(tempDir)
	}
}

func TestBookingsCRUDAndUserScoping(t *testing.T) {
	database, cleanup := openTestDB(t)
	defer cleanup()

	alice, err := database.UpsertOAuthUser(OAuthIdentity{
		Provider:       "google",
		ProviderUserID: "google-alice-1",
		Email:          "alice@example.com",
		EmailVerified:  true,
		Name:           "Alice",
	})
	if err != nil {
		t.Fatalf("Failed to create alice: %v", err)
	}

	bob, err := database.UpsertOAuthUser(OAuthIdentity{
		Provider:       "github",
		ProviderUserID: "gh-bob-2",
		Email:          "bob@example.com",
		EmailVerified:  true,
		Name:           "Bob",
	})
	if err != nil {
		t.Fatalf("Failed to create bob: %v", err)
	}

	// 1. Create a booking for Alice
	booking, err := database.CreateBooking(alice.ID, Booking{
		Type:             "flight",
		ConfirmationCode: "TEST-123",
		Carrier:          "Delta",
		VehicleNumber:    "DL 400",
		Origin:           "JFK",
		Destination:      "SFO",
		DepartureTime:    "2026-12-01 08:00",
		ArrivalTime:      "2026-12-01 11:30",
		PassengerName:    "Alice",
		Price:            350.00,
		Status:           "confirmed",
	})
	if err != nil {
		t.Fatalf("Failed to create booking: %v", err)
	}
	if booking.ID == "" || booking.UserID != alice.ID {
		t.Fatalf("Expected booking owned by alice (%s), got ID=%q UserID=%q", alice.ID, booking.ID, booking.UserID)
	}

	// 2. Alice can read it; Bob cannot see, update, or delete it
	fetched, err := database.GetBooking(alice.ID, booking.ID)
	if err != nil || fetched == nil {
		t.Fatalf("Failed to fetch booking for alice: %v", err)
	}
	if fetched.ConfirmationCode != "TEST-123" {
		t.Errorf("Expected confirmation code TEST-123, got %s", fetched.ConfirmationCode)
	}

	bobView, err := database.GetBooking(bob.ID, booking.ID)
	if err != nil {
		t.Fatalf("Unexpected error querying booking as bob: %v", err)
	}
	if bobView != nil {
		t.Fatalf("Expected nil when bob fetches alice's booking, got %+v", bobView)
	}

	bobList, err := database.ListBookings(bob.ID, "", "", "")
	if err != nil {
		t.Fatalf("Failed to list bookings for bob: %v", err)
	}
	if len(bobList) != 0 {
		t.Fatalf("Expected 0 bookings for bob, got %d", len(bobList))
	}

	if _, err := database.UpdateBooking(bob.ID, booking.ID, *fetched); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("Expected sql.ErrNoRows when bob updates alice's booking, got %v", err)
	}
	if err := database.DeleteBooking(bob.ID, booking.ID); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("Expected sql.ErrNoRows when bob deletes alice's booking, got %v", err)
	}

	// 3. List bookings for Alice
	list, err := database.ListBookings(alice.ID, "flight", "", "")
	if err != nil {
		t.Fatalf("Failed to list bookings: %v", err)
	}
	if len(list) != 1 {
		t.Errorf("Expected 1 booking, got %d", len(list))
	}

	// 4. Delete booking as Alice
	if err := database.DeleteBooking(alice.ID, booking.ID); err != nil {
		t.Fatalf("Failed to delete booking: %v", err)
	}

	// 5. Test Hotel & Airbnb bookings for Alice
	hotelBooking, err := database.CreateBooking(alice.ID, Booking{
		Type:             BookingTypeHotel,
		ConfirmationCode: "HTL-9988",
		Carrier:          "Marriott",
		VehicleNumber:    "Room 402",
		Origin:           "NYC",
		Destination:      "PROP",
		DepartureTime:    "2026-12-15 15:00",
		ArrivalTime:      "2026-12-18 11:00",
		PassengerName:    "Alice",
		Price:            450.00,
		Status:           "confirmed",
	})
	if err != nil {
		t.Fatalf("Failed to create hotel booking: %v", err)
	}
	if hotelBooking.Type != BookingTypeHotel {
		t.Errorf("Expected type %s, got %s", BookingTypeHotel, hotelBooking.Type)
	}

	airbnbBooking, err := database.CreateBooking(alice.ID, Booking{
		Type:             BookingTypeAirbnb,
		ConfirmationCode: "BNB-5541",
		Carrier:          "Airbnb",
		VehicleNumber:    "Listing #9910",
		Origin:           "LON",
		Destination:      "PROP",
		DepartureTime:    "2026-12-20 15:00",
		ArrivalTime:      "2026-12-25 10:00",
		PassengerName:    "Alice",
		Price:            600.00,
		Status:           "confirmed",
	})
	if err != nil {
		t.Fatalf("Failed to create airbnb booking: %v", err)
	}
	if airbnbBooking.Type != BookingTypeAirbnb {
		t.Errorf("Expected type %s, got %s", BookingTypeAirbnb, airbnbBooking.Type)
	}

	hotelList, err := database.ListBookings(alice.ID, "hotel", "", "")
	if err != nil || len(hotelList) != 1 {
		t.Fatalf("Expected 1 hotel booking in list, got %d (err: %v)", len(hotelList), err)
	}

	airbnbList, err := database.ListBookings(alice.ID, "airbnb", "", "")
	if err != nil || len(airbnbList) != 1 {
		t.Fatalf("Expected 1 airbnb booking in list, got %d (err: %v)", len(airbnbList), err)
	}
}

func TestUpsertOAuthUser(t *testing.T) {
	database, cleanup := openTestDB(t)
	defer cleanup()

	// 1. First Google login creates user + oauth_accounts row
	u1, err := database.UpsertOAuthUser(OAuthIdentity{
		Provider:       "google",
		ProviderUserID: "sub-1001",
		Email:          "Sam@Example.com",
		EmailVerified:  true,
		Name:           "Sam Traveler",
		AvatarURL:      "https://example.com/sam.png",
	})
	if err != nil {
		t.Fatalf("Expected new Google user to succeed, got %v", err)
	}
	if u1.Email != "sam@example.com" || u1.Name != "Sam Traveler" {
		t.Fatalf("Unexpected user fields: %+v", u1)
	}

	// 2. Repeat Google login with same sub works even if provider reports a different email
	u1Repeat, err := database.UpsertOAuthUser(OAuthIdentity{
		Provider:       "google",
		ProviderUserID: "sub-1001",
		Email:          "sam.new@example.com",
		EmailVerified:  true,
		Name:           "Sam Traveler",
		AvatarURL:      "https://example.com/sam-v2.png",
	})
	if err != nil {
		t.Fatalf("Expected repeat Google login to succeed, got %v", err)
	}
	if u1Repeat.ID != u1.ID {
		t.Fatalf("Expected same user ID %s on repeat login, got %s", u1.ID, u1Repeat.ID)
	}
	if u1Repeat.AvatarURL != "https://example.com/sam-v2.png" {
		t.Errorf("Expected avatar URL refresh, got %q", u1Repeat.AvatarURL)
	}

	// 3. Unverified GitHub email matching Sam's email must NOT auto-link
	_, err = database.UpsertOAuthUser(OAuthIdentity{
		Provider:       "github",
		ProviderUserID: "99901",
		Email:          "sam@example.com",
		EmailVerified:  false,
		Name:           "Imposter",
	})
	if !errors.Is(err, ErrUnverifiedEmail) {
		t.Fatalf("Expected ErrUnverifiedEmail for unverified auto-link attempt, got %v", err)
	}

	// 4. Verified GitHub email matching Sam's email auto-links to the same user ID
	u1Linked, err := database.UpsertOAuthUser(OAuthIdentity{
		Provider:       "github",
		ProviderUserID: "99901",
		Email:          "sam@example.com",
		EmailVerified:  true,
		Name:           "Sam on GitHub",
	})
	if err != nil {
		t.Fatalf("Expected verified GitHub account to link, got %v", err)
	}
	if u1Linked.ID != u1.ID {
		t.Fatalf("Expected linked user ID %s, got %s", u1.ID, u1Linked.ID)
	}

	// 5. Missing email on a brand-new provider account fails with ErrMissingEmail
	_, err = database.UpsertOAuthUser(OAuthIdentity{
		Provider:       "github",
		ProviderUserID: "77777",
		Email:          "",
		EmailVerified:  true,
		Name:           "No Email",
	})
	if !errors.Is(err, ErrMissingEmail) {
		t.Fatalf("Expected ErrMissingEmail, got %v", err)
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

func TestLegacyDBMigration(t *testing.T) {
	tursoURL := os.Getenv("TURSO_DATABASE_URL")
	if tursoURL == "" {
		tursoURL = os.Getenv("LIBSQL_URL")
	}
	if tursoURL == "" {
		t.Skip("TURSO_DATABASE_URL not set; skipping Turso legacy migration test")
	}
	tempDir := t.TempDir()
	dbDir := filepath.Join(tempDir, "db")
	if err := os.MkdirAll(dbDir, 0755); err != nil {
		t.Fatal(err)
	}

	// Simulate a pre-OAuth DB without users.avatar_url, oauth_accounts, or bookings.user_id
	rawDB, err := sql.Open("libsql", tursoURL)
	if err != nil {
		t.Fatal(err)
	}
	_, err = rawDB.Exec(`
		CREATE TABLE users (
			id TEXT PRIMARY KEY,
			email TEXT NOT NULL UNIQUE,
			name TEXT NOT NULL,
			created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP
		);
		CREATE TABLE bookings (
			id TEXT PRIMARY KEY,
			type TEXT NOT NULL,
			confirmation_code TEXT NOT NULL,
			carrier TEXT NOT NULL,
			vehicle_number TEXT,
			origin TEXT NOT NULL,
			origin_name TEXT,
			destination TEXT NOT NULL,
			destination_name TEXT,
			departure_time TEXT NOT NULL,
			arrival_time TEXT NOT NULL,
			seat TEXT,
			cabin_class TEXT,
			passenger_name TEXT NOT NULL,
			price REAL NOT NULL,
			currency TEXT DEFAULT 'USD',
			status TEXT NOT NULL,
			notes TEXT,
			created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP,
			updated_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP
		);
		INSERT INTO bookings (id, type, confirmation_code, carrier, vehicle_number, origin, origin_name, destination, destination_name, departure_time, arrival_time, seat, cabin_class, passenger_name, price, currency, status, notes)
		VALUES ('bk-legacy', 'flight', 'LEG-1', 'Delta', 'DL 100', 'JFK', 'JFK Intl', 'LAX', 'LAX Intl', '2026-12-01 08:00', '2026-12-01 11:00', '12A', 'Economy', 'Alex Rivers', 300, 'USD', 'confirmed', '');
	`)
	if err != nil {
		t.Fatal(err)
	}
	rawDB.Close()

	schemaData, err := os.ReadFile(filepath.Join("..", "..", "db", "schema.sql"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dbDir, "schema.sql"), schemaData, 0644); err != nil {
		t.Fatal(err)
	}

	if os.Getenv("TURSO_DATABASE_URL") == "" && os.Getenv("LIBSQL_URL") == "" {
		t.Skip("TURSO_DATABASE_URL not set; skipping Turso DB test")
	}
	database, err := New(tempDir)
	if err != nil {
		t.Fatalf("Expected legacy DB migration to succeed, got %v", err)
	}
	defer database.Close()

	demo, err := database.EnsureDemoUser()
	if err != nil || demo == nil {
		t.Fatalf("Expected demo user after migration, got %v", err)
	}

	bookings, err := database.ListBookings(demo.ID, "", "", "")
	if err != nil {
		t.Fatalf("ListBookings failed after migration: %v", err)
	}
	if len(bookings) != 1 || bookings[0].ID != "bk-legacy" {
		t.Fatalf("Expected legacy booking assigned to demo user, got %+v", bookings)
	}
}

func TestRoundTripAndMultiCitySegments(t *testing.T) {
	tempDir := t.TempDir()
	dbDir := filepath.Join(tempDir, "db")
	if err := os.MkdirAll(dbDir, 0755); err != nil {
		t.Fatal(err)
	}
	schemaData, err := os.ReadFile(filepath.Join("..", "..", "db", "schema.sql"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dbDir, "schema.sql"), schemaData, 0644); err != nil {
		t.Fatal(err)
	}

	if os.Getenv("TURSO_DATABASE_URL") == "" && os.Getenv("LIBSQL_URL") == "" {
		t.Skip("TURSO_DATABASE_URL not set; skipping Turso DB test")
	}
	database, err := New(tempDir)
	if err != nil {
		t.Fatalf("Failed to init DB: %v", err)
	}
	defer database.Close()

	user, err := database.EnsureDemoUser()
	if err != nil || user == nil {
		t.Fatalf("Failed to get demo user: %v", err)
	}

	created, err := database.CreateBooking(user.ID, Booking{
		Type:             "flight",
		TripType:         "roundtrip",
		ConfirmationCode: "RT-9988",
		PassengerName:    "Alex Rivers",
		Price:            420.00,
		Status:           "upcoming",
		Segments: []BookingSegment{
			{
				Carrier:       "American Airlines",
				VehicleNumber: "AA 2388",
				Origin:        "LGA",
				Destination:   "ORD",
				DepartureTime: "2026-12-14 11:36",
				ArrivalTime:   "2026-12-14 13:15",
				CabinClass:    "Economy",
				BookingClass:  "O",
			},
			{
				Carrier:       "American Airlines",
				VehicleNumber: "AA 2389",
				Origin:        "ORD",
				Destination:   "LGA",
				DepartureTime: "2026-12-18 16:00",
				ArrivalTime:   "2026-12-18 19:20",
				CabinClass:    "Economy",
				BookingClass:  "O",
			},
		},
	})
	if err != nil {
		t.Fatalf("CreateBooking roundtrip failed: %v", err)
	}
	if created.TripType != "roundtrip" || len(created.Segments) != 2 {
		t.Fatalf("expected roundtrip with 2 segments, got tripType=%q len=%d", created.TripType, len(created.Segments))
	}
	if created.Origin != "LGA" || created.Destination != "ORD" || created.ArrivalTime != "2026-12-18 19:20" {
		t.Fatalf("unexpected roundtrip summary: %+v", created)
	}

	// Update to multi-city with 3 legs
	created.TripType = "multicity"
	created.Segments = append(created.Segments, BookingSegment{
		Carrier:       "British Airways",
		VehicleNumber: "BA 178",
		Origin:        "JFK",
		Destination:   "LHR",
		DepartureTime: "2026-12-20 20:05",
		ArrivalTime:   "2026-12-21 08:10",
	})
	updated, err := database.UpdateBooking(user.ID, created.ID, *created)
	if err != nil {
		t.Fatalf("UpdateBooking multicity failed: %v", err)
	}
	if updated.TripType != "multicity" || len(updated.Segments) != 3 || updated.Destination != "LHR" {
		t.Fatalf("unexpected multicity update: %+v", updated)
	}
}

func TestRecordLLMUsage(t *testing.T) {
	database, cleanup := openTestDB(t)
	defer cleanup()

	sessionID := "test-session-123"
	if err := database.RecordLLMUsage(t.Context(), sessionID, 150, 0.00045); err != nil {
		t.Fatalf("RecordLLMUsage failed: %v", err)
	}
	if err := database.RecordLLMUsage(t.Context(), sessionID, 200, 0.00060); err != nil {
		t.Fatalf("RecordLLMUsage second record failed: %v", err)
	}

	records, err := database.GetLLMUsageBySession(t.Context(), sessionID)
	if err != nil {
		t.Fatalf("GetLLMUsageBySession failed: %v", err)
	}
	if len(records) != 2 {
		t.Fatalf("expected 2 usage records, got %d", len(records))
	}
	if records[0].ChatSessionID != sessionID || records[0].TokensUsed != 150 || records[0].EstimatedCost != 0.00045 {
		t.Fatalf("unexpected record 0: %+v", records[0])
	}
	if records[1].ChatSessionID != sessionID || records[1].TokensUsed != 200 || records[1].EstimatedCost != 0.00060 {
		t.Fatalf("unexpected record 1: %+v", records[1])
	}
}
