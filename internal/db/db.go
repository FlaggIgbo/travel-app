package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"
	_ "github.com/tursodatabase/libsql-client-go/libsql"
	"travel-app/internal/telemetry"
)

// BookingType defines the enumerated categories for travel reservations.
type BookingType string

const (
	BookingTypeFlight   BookingType = "flight"
	BookingTypePlane    BookingType = "plane" // synonym for flight
	BookingTypeTrain    BookingType = "train"
	BookingTypeBus      BookingType = "bus"
	BookingTypeHotel    BookingType = "hotel"
	BookingTypeAirbnb   BookingType = "airbnb"
	BookingTypeHomestay BookingType = "homestay" // homestay / vacation rental
)

// AllBookingTypes lists all valid booking type enumerations.
var AllBookingTypes = []BookingType{
	BookingTypeFlight,
	BookingTypePlane,
	BookingTypeTrain,
	BookingTypeBus,
	BookingTypeHotel,
	BookingTypeAirbnb,
	BookingTypeHomestay,
}

// IsValid checks whether the booking type is recognized.
func (b BookingType) IsValid() bool {
	switch strings.ToLower(string(b)) {
	case string(BookingTypeFlight),
		string(BookingTypePlane),
		string(BookingTypeTrain),
		string(BookingTypeBus),
		string(BookingTypeHotel),
		string(BookingTypeAirbnb),
		string(BookingTypeHomestay):
		return true
	default:
		return false
	}
}

// Normalize converts synonyms (e.g. plane -> flight) and lowercases the type.
func (b BookingType) Normalize() BookingType {
	switch strings.ToLower(string(b)) {
	case "plane":
		return BookingTypeFlight
	default:
		return BookingType(strings.ToLower(string(b)))
	}
}

// BookingSegment represents an individual leg of a one-way, round-trip, or multi-city booking.
type BookingSegment struct {
	ID              string `json:"id"`
	BookingID       string `json:"bookingId,omitempty"`
	SegmentIndex    int    `json:"segmentIndex"`
	Carrier         string `json:"carrier"`
	VehicleNumber   string `json:"vehicleNumber"`
	Origin          string `json:"origin"`
	OriginName      string `json:"originName"`
	Destination     string `json:"destination"`
	DestinationName string `json:"destinationName"`
	DepartureTime   string `json:"departureTime"`
	ArrivalTime     string `json:"arrivalTime"`
	DepartureUTC    string `json:"departureUtc,omitempty"`
	ArrivalUTC      string `json:"arrivalUtc,omitempty"`
	DepartureTZ     string `json:"departureTz,omitempty"`
	ArrivalTZ       string `json:"arrivalTz,omitempty"`
	Seat            string `json:"seat"`
	CabinClass      string `json:"cabinClass"`
	BookingClass    string `json:"bookingClass"`
	AircraftType    string `json:"aircraftType"`
	AircraftName    string `json:"aircraftName"`
}

// Booking represents a reservation across flight, train, bus, hotel, or airbnb/homestay.
type Booking struct {
	ID               string           `json:"id"`
	UserID           string           `json:"userId"`
	TripID           string           `json:"tripId,omitempty"`
	Type             BookingType      `json:"type"`     // "flight", "plane", "train", "bus", "hotel", "airbnb", "homestay"
	TripType         string           `json:"tripType"` // "oneway", "roundtrip", "multicity"
	ConfirmationCode string           `json:"confirmationCode"`
	Carrier          string           `json:"carrier"`
	VehicleNumber    string           `json:"vehicleNumber"` // Flight #, train #, bus route, room #, listing ID
	Origin           string           `json:"origin"`
	OriginName       string           `json:"originName"`
	Destination      string           `json:"destination"`
	DestinationName  string           `json:"destinationName"`
	DepartureTime    string           `json:"departureTime"`
	ArrivalTime      string           `json:"arrivalTime"`
	DepartureUTC     string           `json:"departureUtc,omitempty"`
	ArrivalUTC       string           `json:"arrivalUtc,omitempty"`
	DepartureTZ      string           `json:"departureTz,omitempty"`
	ArrivalTZ        string           `json:"arrivalTz,omitempty"`
	Seat             string           `json:"seat"`
	CabinClass       string           `json:"cabinClass"`
	BookingClass     string           `json:"bookingClass"`
	LoyaltyOverride  string           `json:"loyaltyOverride"`
	PaymentCard      string           `json:"paymentCard"`
	AircraftType     string           `json:"aircraftType"`
	AircraftName     string           `json:"aircraftName"`
	Segments         []BookingSegment `json:"segments,omitempty"`
	PassengerName    string           `json:"passengerName"`
	Price            float64     `json:"price"`
	Currency         string      `json:"currency"`
	Status              string      `json:"status"` // "confirmed", "upcoming", "completed", "cancelled"
	Notes               string      `json:"notes"`
	ConfirmationPDFKey  string      `json:"confirmationPdfKey,omitempty"`
	ConfirmationPDFName string      `json:"confirmationPdfName,omitempty"`
	CreatedAt           time.Time   `json:"createdAt"`
	UpdatedAt        time.Time   `json:"updatedAt"`
}

// DB wraps our SQLite / Turso (libSQL) database connection.
// City-code -> city airports mappings (e.g., CHI -> (ORD, MDW), NYC -> (EWR, LGA, JFK))
// are provided by `internal/traveldata` (derived from OpenTravelData / OpenFlights).
type DB struct {
	*sql.DB
}

// New opens and initializes the Turso (libSQL) database.
func New(dataDir string) (*DB, error) {
	dbDir := filepath.Join(dataDir, "db")

	tursoURL := strings.TrimSpace(os.Getenv("TURSO_DATABASE_URL"))
	if tursoURL == "" {
		tursoURL = strings.TrimSpace(os.Getenv("LIBSQL_URL"))
	}
	if tursoURL == "" {
		return nil, fmt.Errorf("TURSO_DATABASE_URL (or LIBSQL_URL) is required (e.g. http://127.0.0.1:8081 for local Docker Turso)")
	}

	dsn := tursoURL
	authToken := strings.TrimSpace(os.Getenv("TURSO_AUTH_TOKEN"))
	if authToken != "" && !strings.Contains(dsn, "authToken=") {
		sep := "?"
		if strings.Contains(dsn, "?") {
			sep = "&"
		}
		dsn = dsn + sep + "authToken=" + authToken
	}

	database, err := sql.Open("libsql", dsn)
	if err != nil {
		return nil, fmt.Errorf("failed to open turso/libsql database: %w", err)
	}

	if err := database.Ping(); err != nil {
		database.Close()
		return nil, fmt.Errorf("failed to ping turso/libsql database: %w", err)
	}

	wrapped := &DB{database}
	if err := wrapped.initSchemaAndSeed(dbDir); err != nil {
		// Log warning but proceed if schema is already ready
		fmt.Printf("Notice: DB schema init: %v\n", err)
		telemetry.Log("warn", "db.schema_init", map[string]any{
			"error": err.Error(),
		})
	}

	return wrapped, nil
}

func (d *DB) hasColumn(table, column string) (bool, error) {
	rows, err := d.Query(fmt.Sprintf("PRAGMA table_info(%s)", table))
	if err != nil {
		return false, err
	}
	defer rows.Close()

	for rows.Next() {
		var cid int
		var name, colType string
		var notNull int
		var dflt sql.NullString
		var pk int
		if err := rows.Scan(&cid, &name, &colType, &notNull, &dflt, &pk); err != nil {
			return false, err
		}
		if strings.EqualFold(name, column) {
			return true, nil
		}
	}
	return false, rows.Err()
}

func (d *DB) migrateExistingTables() error {
	hasAvatar, err := d.hasColumn("users", "avatar_url")
	if err != nil {
		return err
	}
	if !hasAvatar {
		if _, err := d.Exec(`ALTER TABLE users ADD COLUMN avatar_url TEXT DEFAULT ''`); err != nil {
			return fmt.Errorf("failed to add users.avatar_url: %w", err)
		}
	}

	hasUserID, err := d.hasColumn("bookings", "user_id")
	if err != nil {
		return err
	}
	if !hasUserID {
		if _, err := d.Exec(`ALTER TABLE bookings ADD COLUMN user_id TEXT NOT NULL DEFAULT ''`); err != nil {
			return fmt.Errorf("failed to add bookings.user_id: %w", err)
		}
	}

	if _, err := d.Exec(`CREATE INDEX IF NOT EXISTS idx_bookings_user_id ON bookings(user_id)`); err != nil {
		return fmt.Errorf("failed to create idx_bookings_user_id: %w", err)
	}

	hasBookingClass, err := d.hasColumn("bookings", "booking_class")
	if err != nil {
		return err
	}
	if !hasBookingClass {
		if _, err := d.Exec(`ALTER TABLE bookings ADD COLUMN booking_class TEXT DEFAULT ''`); err != nil {
			return fmt.Errorf("failed to add bookings.booking_class: %w", err)
		}
	}

	hasLoyaltyOverride, err := d.hasColumn("bookings", "loyalty_override")
	if err != nil {
		return err
	}
	if !hasLoyaltyOverride {
		if _, err := d.Exec(`ALTER TABLE bookings ADD COLUMN loyalty_override TEXT DEFAULT ''`); err != nil {
			return fmt.Errorf("failed to add bookings.loyalty_override: %w", err)
		}
	}

	hasTripType, err := d.hasColumn("bookings", "trip_type")
	if err != nil {
		return err
	}
	if !hasTripType {
		if _, err := d.Exec(`ALTER TABLE bookings ADD COLUMN trip_type TEXT DEFAULT 'oneway'`); err != nil {
			return fmt.Errorf("failed to add bookings.trip_type: %w", err)
		}
	}

	for _, col := range []struct {
		table string
		name  string
	}{
		{"bookings", "trip_id"},
		{"bookings", "payment_card"},
		{"bookings", "aircraft_type"},
		{"bookings", "aircraft_name"},
		{"bookings", "departure_utc"},
		{"bookings", "arrival_utc"},
		{"bookings", "departure_tz"},
		{"bookings", "arrival_tz"},
		{"bookings", "confirmation_pdf_key"},
		{"bookings", "confirmation_pdf_name"},
		{"booking_segments", "aircraft_type"},
		{"booking_segments", "aircraft_name"},
		{"booking_segments", "departure_utc"},
		{"booking_segments", "arrival_utc"},
		{"booking_segments", "departure_tz"},
		{"booking_segments", "arrival_tz"},
	} {
		var tbl string
		if err := d.QueryRow(`SELECT name FROM sqlite_master WHERE type='table' AND name=?`, col.table).Scan(&tbl); err != nil {
			continue
		}
		has, err := d.hasColumn(col.table, col.name)
		if err != nil {
			return err
		}
		if !has {
			if _, err := d.Exec(fmt.Sprintf(`ALTER TABLE %s ADD COLUMN %s TEXT DEFAULT ''`, col.table, col.name)); err != nil {
				return fmt.Errorf("failed to add %s.%s: %w", col.table, col.name, err)
			}
		}
	}

	if _, err := d.Exec(`CREATE INDEX IF NOT EXISTS idx_bookings_user_dep_utc ON bookings(user_id, departure_utc)`); err != nil {
		return fmt.Errorf("failed to create idx_bookings_user_dep_utc: %w", err)
	}
	if _, err := d.Exec(`CREATE INDEX IF NOT EXISTS idx_bookings_trip_id ON bookings(trip_id)`); err != nil {
		return fmt.Errorf("failed to create idx_bookings_trip_id: %w", err)
	}

	if err := d.ensureLLMUsageTable(); err != nil {
		return err
	}

	return nil
}

// ensureLLMUsageTable creates the chat_sessions table used to record LLM token usage and cost.
func (d *DB) ensureLLMUsageTable() error {
	if _, err := d.Exec(`
		CREATE TABLE IF NOT EXISTS chat_sessions (
			id TEXT PRIMARY KEY DEFAULT (lower(hex(randomblob(16)))),
			chat_session_id TEXT NOT NULL,
			tokens_used INTEGER NOT NULL DEFAULT 0,
			estimated_cost REAL NOT NULL DEFAULT 0.0,
			created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP
		)
	`); err != nil {
		return fmt.Errorf("failed to create chat_sessions: %w", err)
	}
	if _, err := d.Exec(`CREATE INDEX IF NOT EXISTS idx_chat_sessions_chat_session_id ON chat_sessions(chat_session_id)`); err != nil {
		return fmt.Errorf("failed to create idx_chat_sessions_chat_session_id: %w", err)
	}
	return nil
}

func (d *DB) execScript(script string) error {
	if _, err := d.Exec(script); err == nil {
		return nil
	}
	// Fallback: execute statement-by-statement for drivers that disallow multi-statement Exec
	for _, stmt := range strings.Split(script, ";") {
		trimmed := strings.TrimSpace(stmt)
		if trimmed == "" {
			continue
		}
		if _, err := d.Exec(trimmed); err != nil {
			return err
		}
	}
	if _, err := d.Exec(`CREATE INDEX IF NOT EXISTS idx_bookings_user_dep_utc ON bookings(user_id, departure_utc)`); err != nil {
		return fmt.Errorf("failed to create idx_bookings_user_dep_utc: %w", err)
	}
	if _, err := d.Exec(`CREATE INDEX IF NOT EXISTS idx_bookings_trip_id ON bookings(trip_id)`); err != nil {
		return fmt.Errorf("failed to create idx_bookings_trip_id: %w", err)
	}

	return nil
}

func (d *DB) initSchemaAndSeed(dbDir string) error {
	schemaPath := filepath.Join(dbDir, "schema.sql")
	if schemaBytes, err := os.ReadFile(schemaPath); err == nil {
		if err := d.execScript(string(schemaBytes)); err != nil {
			// If an existing pre-migration DB failed on index creation before ALTER TABLE,
			// attempt column migrations first and then re-apply schema.
			if migErr := d.migrateExistingTables(); migErr != nil {
				return fmt.Errorf("schema execution failed: %w (migration error: %v)", err, migErr)
			}
			if retryErr := d.execScript(string(schemaBytes)); retryErr != nil {
				return fmt.Errorf("schema execution failed after migration: %w", retryErr)
			}
		}
	}

	if err := d.migrateExistingTables(); err != nil {
		return fmt.Errorf("schema migration failed: %w", err)
	}

	// Ensure demo user exists before seeding demo bookings so the user_id FK is satisfied.
	demoUser, err := d.EnsureDemoUser()
	if err != nil {
		return fmt.Errorf("demo user seed failed: %w", err)
	}

	// Assign any legacy unowned bookings (from before user_id scoping) to the demo user.
	if demoUser != nil {
		_, _ = d.Exec(`UPDATE bookings SET user_id = ? WHERE user_id = ''`, demoUser.ID)
	}

	// Check if bookings table has rows; if not, seed sample trips for the demo user.
	var count int
	err = d.QueryRow("SELECT COUNT(*) FROM bookings").Scan(&count)
	if err != nil || count == 0 {
		seedPath := filepath.Join(dbDir, "seed_data.sql")
		if seedBytes, err := os.ReadFile(seedPath); err == nil {
			seedSQL := string(seedBytes)
			if demoUser != nil && demoUser.ID != DemoUserID {
				seedSQL = strings.ReplaceAll(seedSQL, DemoUserID, demoUser.ID)
			}
			if err := d.execScript(seedSQL); err != nil {
				return fmt.Errorf("seed execution failed: %w", err)
			}
		}
	}

	if _, err := d.Exec(`CREATE INDEX IF NOT EXISTS idx_bookings_user_dep_utc ON bookings(user_id, departure_utc)`); err != nil {
		return fmt.Errorf("failed to create idx_bookings_user_dep_utc: %w", err)
	}
	if _, err := d.Exec(`CREATE INDEX IF NOT EXISTS idx_bookings_trip_id ON bookings(trip_id)`); err != nil {
		return fmt.Errorf("failed to create idx_bookings_trip_id: %w", err)
	}

	return nil
}

// ListBookings queries bookings owned by userID with optional type, status, and text search filters.
func (d *DB) ListBookings(userID, typeFilter, statusFilter, search string) ([]Booking, error) {
	if strings.TrimSpace(userID) == "" {
		return nil, errors.New("userID is required")
	}

	query := `SELECT id, user_id, COALESCE(trip_id, ''), type, COALESCE(trip_type, 'oneway'), confirmation_code, carrier, vehicle_number,
		origin, origin_name, destination, destination_name,
		departure_time, arrival_time,
		COALESCE(departure_utc, ''), COALESCE(arrival_utc, ''), COALESCE(departure_tz, ''), COALESCE(arrival_tz, ''),
		seat, cabin_class, COALESCE(booking_class, ''), COALESCE(loyalty_override, ''),
		COALESCE(payment_card, ''), COALESCE(aircraft_type, ''), COALESCE(aircraft_name, ''),
		passenger_name, price, currency, status, notes,
		COALESCE(confirmation_pdf_key, ''), COALESCE(confirmation_pdf_name, ''),
		created_at, updated_at
		FROM bookings WHERE user_id = ?`

	args := []any{userID}

	if typeFilter != "" && typeFilter != "all" {
		query += " AND type = ?"
		args = append(args, strings.ToLower(typeFilter))
	}

	if statusFilter != "" && statusFilter != "all" {
		query += " AND status = ?"
		args = append(args, strings.ToLower(statusFilter))
	}

	if search != "" {
		searchPattern := "%" + strings.ToLower(search) + "%"
		query += ` AND (
			LOWER(confirmation_code) LIKE ? OR
			LOWER(carrier) LIKE ? OR
			LOWER(vehicle_number) LIKE ? OR
			LOWER(origin) LIKE ? OR
			LOWER(origin_name) LIKE ? OR
			LOWER(destination) LIKE ? OR
			LOWER(destination_name) LIKE ? OR
			LOWER(passenger_name) LIKE ?
		)`
		for i := 0; i < 8; i++ {
			args = append(args, searchPattern)
		}
	}

	query += " ORDER BY CASE WHEN COALESCE(departure_utc, '') != '' THEN departure_utc ELSE departure_time END ASC"

	rows, err := d.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var bookings []Booking
	for rows.Next() {
		var b Booking
		var createdAt, updatedAt sql.NullTime
		err := rows.Scan(
			&b.ID, &b.UserID, &b.TripID, &b.Type, &b.TripType, &b.ConfirmationCode, &b.Carrier, &b.VehicleNumber,
			&b.Origin, &b.OriginName, &b.Destination, &b.DestinationName,
			&b.DepartureTime, &b.ArrivalTime,
			&b.DepartureUTC, &b.ArrivalUTC, &b.DepartureTZ, &b.ArrivalTZ,
			&b.Seat, &b.CabinClass, &b.BookingClass, &b.LoyaltyOverride,
			&b.PaymentCard, &b.AircraftType, &b.AircraftName,
			&b.PassengerName, &b.Price, &b.Currency, &b.Status, &b.Notes,
			&b.ConfirmationPDFKey, &b.ConfirmationPDFName,
			&createdAt, &updatedAt,
		)
		if err != nil {
			return nil, err
		}
		if createdAt.Valid {
			b.CreatedAt = createdAt.Time
		}
		if updatedAt.Valid {
			b.UpdatedAt = updatedAt.Time
		}
		segs, err := d.listBookingSegments(b.ID)
		if err != nil {
			return nil, err
		}
		b.Segments = segs
		bookings = append(bookings, b)
	}

	return bookings, nil
}

// GetBooking retrieves a single booking by ID scoped to userID.
func (d *DB) GetBooking(userID, id string) (*Booking, error) {
	if strings.TrimSpace(userID) == "" {
		return nil, errors.New("userID is required")
	}

	query := `SELECT id, user_id, COALESCE(trip_id, ''), type, COALESCE(trip_type, 'oneway'), confirmation_code, carrier, vehicle_number,
		origin, origin_name, destination, destination_name,
		departure_time, arrival_time,
		COALESCE(departure_utc, ''), COALESCE(arrival_utc, ''), COALESCE(departure_tz, ''), COALESCE(arrival_tz, ''),
		seat, cabin_class, COALESCE(booking_class, ''), COALESCE(loyalty_override, ''),
		COALESCE(payment_card, ''), COALESCE(aircraft_type, ''), COALESCE(aircraft_name, ''),
		passenger_name, price, currency, status, notes,
		COALESCE(confirmation_pdf_key, ''), COALESCE(confirmation_pdf_name, ''),
		created_at, updated_at
		FROM bookings WHERE id = ? AND user_id = ? LIMIT 1`

	var b Booking
	var createdAt, updatedAt sql.NullTime
	err := d.QueryRow(query, id, userID).Scan(
		&b.ID, &b.UserID, &b.TripID, &b.Type, &b.TripType, &b.ConfirmationCode, &b.Carrier, &b.VehicleNumber,
		&b.Origin, &b.OriginName, &b.Destination, &b.DestinationName,
		&b.DepartureTime, &b.ArrivalTime,
		&b.DepartureUTC, &b.ArrivalUTC, &b.DepartureTZ, &b.ArrivalTZ,
		&b.Seat, &b.CabinClass, &b.BookingClass, &b.LoyaltyOverride,
		&b.PaymentCard, &b.AircraftType, &b.AircraftName,
		&b.PassengerName, &b.Price, &b.Currency, &b.Status, &b.Notes,
		&b.ConfirmationPDFKey, &b.ConfirmationPDFName,
		&createdAt, &updatedAt,
	)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if createdAt.Valid {
		b.CreatedAt = createdAt.Time
	}
	if updatedAt.Valid {
		b.UpdatedAt = updatedAt.Time
	}
	segs, err := d.listBookingSegments(b.ID)
	if err != nil {
		return nil, err
	}
	b.Segments = segs
	return &b, nil
}

func normalizeBookingTrip(b *Booking) {
	switch strings.ToLower(strings.TrimSpace(b.TripType)) {
	case "roundtrip", "multicity":
		b.TripType = strings.ToLower(strings.TrimSpace(b.TripType))
	default:
		b.TripType = "oneway"
	}

	if len(b.Segments) == 0 {
		return
	}

	first := b.Segments[0]
	last := b.Segments[len(b.Segments)-1]
	b.Origin = first.Origin
	b.OriginName = first.OriginName
	b.DepartureTime = first.DepartureTime
	b.ArrivalTime = last.ArrivalTime
	if first.DepartureUTC != "" {
		b.DepartureUTC = first.DepartureUTC
	}
	if first.DepartureTZ != "" {
		b.DepartureTZ = first.DepartureTZ
	}
	if last.ArrivalUTC != "" {
		b.ArrivalUTC = last.ArrivalUTC
	}
	if last.ArrivalTZ != "" {
		b.ArrivalTZ = last.ArrivalTZ
	}

	if b.TripType == "roundtrip" && len(b.Segments) >= 2 {
		b.Destination = first.Destination
		b.DestinationName = first.DestinationName
	} else {
		b.Destination = last.Destination
		b.DestinationName = last.DestinationName
	}

	if b.Carrier == "" {
		b.Carrier = first.Carrier
	}
	if b.VehicleNumber == "" {
		b.VehicleNumber = first.VehicleNumber
	}
	if b.Seat == "" {
		b.Seat = first.Seat
	}
	if b.CabinClass == "" {
		b.CabinClass = first.CabinClass
	}
	if b.BookingClass == "" {
		b.BookingClass = first.BookingClass
	}
	if b.AircraftType == "" {
		b.AircraftType = first.AircraftType
	}
	if b.AircraftName == "" {
		b.AircraftName = first.AircraftName
	}
}

func (d *DB) listBookingSegments(bookingID string) ([]BookingSegment, error) {
	rows, err := d.Query(`
		SELECT id, booking_id, segment_index, carrier, COALESCE(vehicle_number, ''),
			origin, COALESCE(origin_name, ''), destination, COALESCE(destination_name, ''),
			departure_time, arrival_time,
			COALESCE(departure_utc, ''), COALESCE(arrival_utc, ''), COALESCE(departure_tz, ''), COALESCE(arrival_tz, ''),
			COALESCE(seat, ''), COALESCE(cabin_class, ''), COALESCE(booking_class, ''),
			COALESCE(aircraft_type, ''), COALESCE(aircraft_name, '')
		FROM booking_segments
		WHERE booking_id = ?
		ORDER BY segment_index ASC
	`, bookingID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var segs []BookingSegment
	for rows.Next() {
		var s BookingSegment
		if err := rows.Scan(
			&s.ID, &s.BookingID, &s.SegmentIndex, &s.Carrier, &s.VehicleNumber,
			&s.Origin, &s.OriginName, &s.Destination, &s.DestinationName,
			&s.DepartureTime, &s.ArrivalTime,
			&s.DepartureUTC, &s.ArrivalUTC, &s.DepartureTZ, &s.ArrivalTZ,
			&s.Seat, &s.CabinClass, &s.BookingClass,
			&s.AircraftType, &s.AircraftName,
		); err != nil {
			return nil, err
		}
		segs = append(segs, s)
	}
	return segs, rows.Err()
}

func replaceBookingSegmentsTx(tx *sql.Tx, bookingID string, segs []BookingSegment) error {
	if _, err := tx.Exec(`DELETE FROM booking_segments WHERE booking_id = ?`, bookingID); err != nil {
		return err
	}
	for i, s := range segs {
		segID := strings.TrimSpace(s.ID)
		if segID == "" {
			segID = "seg-" + uuid.NewString()
		}
		if _, err := tx.Exec(`
			INSERT INTO booking_segments (
				id, booking_id, segment_index, carrier, vehicle_number,
				origin, origin_name, destination, destination_name,
				departure_time, arrival_time, departure_utc, arrival_utc, departure_tz, arrival_tz,
				seat, cabin_class, booking_class,
				aircraft_type, aircraft_name
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		`, segID, bookingID, i, s.Carrier, s.VehicleNumber,
			s.Origin, s.OriginName, s.Destination, s.DestinationName,
			s.DepartureTime, s.ArrivalTime, s.DepartureUTC, s.ArrivalUTC, s.DepartureTZ, s.ArrivalTZ,
			s.Seat, s.CabinClass, s.BookingClass,
			s.AircraftType, s.AircraftName,
		); err != nil {
			return err
		}
	}
	return nil
}

// CreateBooking inserts a new reservation owned by userID into the database.
func (d *DB) CreateBooking(userID string, b Booking) (*Booking, error) {
	if strings.TrimSpace(userID) == "" {
		return nil, errors.New("userID is required")
	}

	if b.ID == "" {
		b.ID = fmt.Sprintf("bk-%d", time.Now().UnixNano()%1000000)
	}
	b.UserID = userID
	if b.Currency == "" {
		b.Currency = "USD"
	}
	if b.Status == "" {
		b.Status = "confirmed"
	}
	if b.Type == "" {
		b.Type = BookingTypeFlight
	} else {
		b.Type = b.Type.Normalize()
	}
	normalizeBookingTrip(&b)

	tx, err := d.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	query := `INSERT INTO bookings (
		id, user_id, trip_id, type, trip_type, confirmation_code, carrier, vehicle_number,
		origin, origin_name, destination, destination_name,
		departure_time, arrival_time, departure_utc, arrival_utc, departure_tz, arrival_tz,
		seat, cabin_class, booking_class, loyalty_override,
		payment_card, aircraft_type, aircraft_name,
		passenger_name, price, currency, status, notes,
		confirmation_pdf_key, confirmation_pdf_name,
		created_at, updated_at
	) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)`

	if _, err := tx.Exec(query,
		b.ID, b.UserID, b.TripID, b.Type, b.TripType, b.ConfirmationCode, b.Carrier, b.VehicleNumber,
		b.Origin, b.OriginName, b.Destination, b.DestinationName,
		b.DepartureTime, b.ArrivalTime, b.DepartureUTC, b.ArrivalUTC, b.DepartureTZ, b.ArrivalTZ,
		b.Seat, b.CabinClass, b.BookingClass, b.LoyaltyOverride,
		b.PaymentCard, b.AircraftType, b.AircraftName,
		b.PassengerName, b.Price, b.Currency, b.Status, b.Notes,
		b.ConfirmationPDFKey, b.ConfirmationPDFName,
	); err != nil {
		return nil, err
	}

	if err := replaceBookingSegmentsTx(tx, b.ID, b.Segments); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}

	return d.GetBooking(userID, b.ID)
}

// UpdateBooking modifies an existing reservation owned by userID.
func (d *DB) UpdateBooking(userID, id string, b Booking) (*Booking, error) {
	if strings.TrimSpace(userID) == "" {
		return nil, errors.New("userID is required")
	}

	if b.Type != "" {
		b.Type = b.Type.Normalize()
	}
	normalizeBookingTrip(&b)

	tx, err := d.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	query := `UPDATE bookings SET
		trip_id = CASE WHEN ? != '' THEN ? ELSE trip_id END,
		type = ?, trip_type = ?, confirmation_code = ?, carrier = ?, vehicle_number = ?,
		origin = ?, origin_name = ?, destination = ?, destination_name = ?,
		departure_time = ?, arrival_time = ?,
		departure_utc = ?, arrival_utc = ?, departure_tz = ?, arrival_tz = ?,
		seat = ?, cabin_class = ?,
		booking_class = ?, loyalty_override = ?,
		payment_card = ?, aircraft_type = ?, aircraft_name = ?,
		passenger_name = ?, price = ?, currency = ?, status = ?, notes = ?,
		confirmation_pdf_key = CASE WHEN ? != '' THEN ? ELSE confirmation_pdf_key END,
		confirmation_pdf_name = CASE WHEN ? != '' THEN ? ELSE confirmation_pdf_name END,
		updated_at = CURRENT_TIMESTAMP
		WHERE id = ? AND user_id = ?`

	res, err := tx.Exec(query,
		b.TripID, b.TripID,
		b.Type, b.TripType, b.ConfirmationCode, b.Carrier, b.VehicleNumber,
		b.Origin, b.OriginName, b.Destination, b.DestinationName,
		b.DepartureTime, b.ArrivalTime,
		b.DepartureUTC, b.ArrivalUTC, b.DepartureTZ, b.ArrivalTZ,
		b.Seat, b.CabinClass,
		b.BookingClass, b.LoyaltyOverride,
		b.PaymentCard, b.AircraftType, b.AircraftName,
		b.PassengerName, b.Price, b.Currency, b.Status, b.Notes,
		b.ConfirmationPDFKey, b.ConfirmationPDFKey,
		b.ConfirmationPDFName, b.ConfirmationPDFName,
		id, userID,
	)
	if err != nil {
		return nil, err
	}

	rowsAffected, _ := res.RowsAffected()
	if rowsAffected == 0 {
		return nil, sql.ErrNoRows
	}

	if err := replaceBookingSegmentsTx(tx, id, b.Segments); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}

	return d.GetBooking(userID, id)
}

// DeleteBooking deletes a reservation by ID owned by userID.
func (d *DB) DeleteBooking(userID, id string) error {
	if strings.TrimSpace(userID) == "" {
		return errors.New("userID is required")
	}

	res, err := d.Exec("DELETE FROM bookings WHERE id = ? AND user_id = ?", id, userID)
	if err != nil {
		return err
	}
	rowsAffected, _ := res.RowsAffected()
	if rowsAffected == 0 {
		return sql.ErrNoRows
	}

	return nil
}

// LLMUsageRecord captures token consumption and estimated cost for an LLM chat/request session.
type LLMUsageRecord struct {
	ID            string    `json:"id"`
	ChatSessionID string    `json:"chatSessionId"`
	TokensUsed    int       `json:"tokensUsed"`
	EstimatedCost float64   `json:"estimatedCost"`
	CreatedAt     time.Time `json:"createdAt"`
}

// RecordLLMUsage logs an LLM invocation's token usage and estimated cost to the chat_sessions table.
// It is a no-op when the receiver is nil so callers can run without a database.
func (d *DB) RecordLLMUsage(ctx context.Context, chatSessionID string, tokensUsed int, estimatedCost float64) error {
	if d == nil || d.DB == nil {
		return nil
	}
	_, err := d.ExecContext(ctx, `
		INSERT INTO chat_sessions (id, chat_session_id, tokens_used, estimated_cost)
		VALUES (?, ?, ?, ?)
	`, uuid.New().String(), chatSessionID, tokensUsed, estimatedCost)
	return err
}

// GetLLMUsageBySession returns all recorded LLM usage rows for a chat session, oldest first.
func (d *DB) GetLLMUsageBySession(ctx context.Context, chatSessionID string) ([]LLMUsageRecord, error) {
	if d == nil || d.DB == nil {
		return nil, nil
	}
	rows, err := d.QueryContext(ctx, `
		SELECT id, chat_session_id, tokens_used, estimated_cost, created_at
		FROM chat_sessions
		WHERE chat_session_id = ?
		ORDER BY created_at ASC
	`, chatSessionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var records []LLMUsageRecord
	for rows.Next() {
		var r LLMUsageRecord
		if err := rows.Scan(&r.ID, &r.ChatSessionID, &r.TokensUsed, &r.EstimatedCost, &r.CreatedAt); err != nil {
			return nil, err
		}
		records = append(records, r)
	}
	return records, rows.Err()
}
