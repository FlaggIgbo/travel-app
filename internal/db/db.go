package db

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"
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

// Booking represents a reservation across flight, train, bus, hotel, or airbnb/homestay.
type Booking struct {
	ID               string      `json:"id"`
	Type             BookingType `json:"type"` // "flight", "plane", "train", "bus", "hotel", "airbnb", "homestay"
	ConfirmationCode string      `json:"confirmationCode"`
	Carrier          string      `json:"carrier"`
	VehicleNumber    string      `json:"vehicleNumber"` // Flight #, train #, bus route, room #, listing ID
	Origin           string    `json:"origin"`
	OriginName       string    `json:"originName"`
	Destination      string    `json:"destination"`
	DestinationName  string    `json:"destinationName"`
	DepartureTime    string    `json:"departureTime"`
	ArrivalTime      string    `json:"arrivalTime"`
	Seat             string    `json:"seat"`
	CabinClass       string    `json:"cabinClass"`
	PassengerName    string    `json:"passengerName"`
	Price            float64   `json:"price"`
	Currency         string    `json:"currency"`
	Status           string    `json:"status"` // "confirmed", "upcoming", "completed", "cancelled"
	Notes            string    `json:"notes"`
	CreatedAt        time.Time `json:"createdAt"`
	UpdatedAt        time.Time `json:"updatedAt"`
}

// DB wraps our SQLite database connection.
//
// TODO(db-architecture):
//  1. Migrate the `bookings` table from SQLite to MySQL (exact schema/migration setup TBD).
//  2. Add a lightweight NoSQL database (exact DB TBD) for `city-code -> city airports`
//     mappings (e.g., CHI -> (ORD, MDW), NYC -> (EWR, LGA, JFK)).
//  3. Spin up both the MySQL and NoSQL databases locally via Docker (e.g., docker-compose).
type DB struct {
	*sql.DB
}

// New opens and initializes the SQLite database.
func New(dataDir string) (*DB, error) {
	dbDir := filepath.Join(dataDir, "db")
	if err := os.MkdirAll(dbDir, 0755); err != nil {
		return nil, fmt.Errorf("failed to create db directory: %w", err)
	}

	dbPath := filepath.Join(dbDir, "data.sqlite3")
	database, err := sql.Open("sqlite", dbPath)
	if err != nil {
		return nil, fmt.Errorf("failed to open sqlite database: %w", err)
	}

	if err := database.Ping(); err != nil {
		database.Close()
		return nil, fmt.Errorf("failed to ping sqlite database: %w", err)
	}

	wrapped := &DB{database}
	if err := wrapped.initSchemaAndSeed(dbDir); err != nil {
		// Log warning but proceed if schema is already ready
		fmt.Printf("Notice: DB schema init: %v\n", err)
	}

	return wrapped, nil
}

func (d *DB) initSchemaAndSeed(dbDir string) error {
	schemaPath := filepath.Join(dbDir, "schema.sql")
	if schemaBytes, err := os.ReadFile(schemaPath); err == nil {
		if _, err := d.Exec(string(schemaBytes)); err != nil {
			return fmt.Errorf("schema execution failed: %w", err)
		}
	}

	// Check if bookings table has rows; if not, seed it
	var count int
	err := d.QueryRow("SELECT COUNT(*) FROM bookings").Scan(&count)
	if err != nil || count == 0 {
		seedPath := filepath.Join(dbDir, "seed_data.sql")
		if seedBytes, err := os.ReadFile(seedPath); err == nil {
			if _, err := d.Exec(string(seedBytes)); err != nil {
				return fmt.Errorf("seed execution failed: %w", err)
			}
		}
	}

	if err := d.seedDemoUser(); err != nil {
		return fmt.Errorf("demo user seed failed: %w", err)
	}

	return nil
}

// ListBookings queries bookings with optional type, status, and text search filters.
func (d *DB) ListBookings(typeFilter, statusFilter, search string) ([]Booking, error) {
	// 1=1 lets us append "AND ..." filters safely below.
	query := `SELECT id, type, confirmation_code, carrier, vehicle_number,
		origin, origin_name, destination, destination_name,
		departure_time, arrival_time, seat, cabin_class,
		passenger_name, price, currency, status, notes,
		created_at, updated_at
		FROM bookings WHERE 1=1`

	var args []any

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

	query += " ORDER BY departure_time ASC"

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
			&b.ID, &b.Type, &b.ConfirmationCode, &b.Carrier, &b.VehicleNumber,
			&b.Origin, &b.OriginName, &b.Destination, &b.DestinationName,
			&b.DepartureTime, &b.ArrivalTime, &b.Seat, &b.CabinClass,
			&b.PassengerName, &b.Price, &b.Currency, &b.Status, &b.Notes,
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
		bookings = append(bookings, b)
	}

	return bookings, nil
}

// GetBooking retrieves a single booking by ID.
func (d *DB) GetBooking(id string) (*Booking, error) {
	query := `SELECT id, type, confirmation_code, carrier, vehicle_number,
		origin, origin_name, destination, destination_name,
		departure_time, arrival_time, seat, cabin_class,
		passenger_name, price, currency, status, notes,
		created_at, updated_at
		FROM bookings WHERE id = ? LIMIT 1`

	var b Booking
	var createdAt, updatedAt sql.NullTime
	err := d.QueryRow(query, id).Scan(
		&b.ID, &b.Type, &b.ConfirmationCode, &b.Carrier, &b.VehicleNumber,
		&b.Origin, &b.OriginName, &b.Destination, &b.DestinationName,
		&b.DepartureTime, &b.ArrivalTime, &b.Seat, &b.CabinClass,
		&b.PassengerName, &b.Price, &b.Currency, &b.Status, &b.Notes,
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
	return &b, nil
}

// CreateBooking inserts a new reservation into the database.
func (d *DB) CreateBooking(b Booking) (*Booking, error) {
	if b.ID == "" {
		b.ID = fmt.Sprintf("bk-%d", time.Now().UnixNano()%1000000)
	}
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

	query := `INSERT INTO bookings (
		id, type, confirmation_code, carrier, vehicle_number,
		origin, origin_name, destination, destination_name,
		departure_time, arrival_time, seat, cabin_class,
		passenger_name, price, currency, status, notes,
		created_at, updated_at
	) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)`

	_, err := d.Exec(query,
		b.ID, b.Type, b.ConfirmationCode, b.Carrier, b.VehicleNumber,
		b.Origin, b.OriginName, b.Destination, b.DestinationName,
		b.DepartureTime, b.ArrivalTime, b.Seat, b.CabinClass,
		b.PassengerName, b.Price, b.Currency, b.Status, b.Notes,
	)
	if err != nil {
		return nil, err
	}

	return d.GetBooking(b.ID)
}

// UpdateBooking modifies an existing reservation.
func (d *DB) UpdateBooking(id string, b Booking) (*Booking, error) {
	if b.Type != "" {
		b.Type = b.Type.Normalize()
	}
	query := `UPDATE bookings SET
		type = ?, confirmation_code = ?, carrier = ?, vehicle_number = ?,
		origin = ?, origin_name = ?, destination = ?, destination_name = ?,
		departure_time = ?, arrival_time = ?, seat = ?, cabin_class = ?,
		passenger_name = ?, price = ?, currency = ?, status = ?, notes = ?,
		updated_at = CURRENT_TIMESTAMP
		WHERE id = ?`

	res, err := d.Exec(query,
		b.Type, b.ConfirmationCode, b.Carrier, b.VehicleNumber,
		b.Origin, b.OriginName, b.Destination, b.DestinationName,
		b.DepartureTime, b.ArrivalTime, b.Seat, b.CabinClass,
		b.PassengerName, b.Price, b.Currency, b.Status, b.Notes,
		id,
	)
	if err != nil {
		return nil, err
	}

	rowsAffected, _ := res.RowsAffected()
	if rowsAffected == 0 {
		return nil, sql.ErrNoRows
	}

	return d.GetBooking(id)
}

// DeleteBooking deletes a reservation by ID.
func (d *DB) DeleteBooking(id string) error {
	res, err := d.Exec("DELETE FROM bookings WHERE id = ?", id)
	if err != nil {
		return err
	}
	rowsAffected, _ := res.RowsAffected()
	if rowsAffected == 0 {
		return sql.ErrNoRows
	}
	return nil
}
