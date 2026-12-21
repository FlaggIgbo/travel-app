package db

import (
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

// Trip groups related bookings (flights, trains, buses, lodging) into a single journey.
type Trip struct {
	ID            string    `json:"id"`
	UserID        string    `json:"userId"`
	Name          string    `json:"name"`
	StartUTC      string    `json:"startUtc,omitempty"`
	EndUTC        string    `json:"endUtc,omitempty"`
	IsLocked      bool      `json:"isLocked"`
	CoveredNights []string  `json:"coveredNights,omitempty"`
	CreatedAt     time.Time `json:"createdAt"`
	UpdatedAt     time.Time `json:"updatedAt"`
}

func decodeCoveredNights(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	var out []string
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return nil
	}
	return out
}

func encodeCoveredNights(nights []string) string {
	if len(nights) == 0 {
		return "[]"
	}
	b, err := json.Marshal(nights)
	if err != nil {
		return "[]"
	}
	return string(b)
}

// ListTrips returns all persisted trips for userID ordered by start_utc ascending.
func (d *DB) ListTrips(userID string) ([]Trip, error) {
	if strings.TrimSpace(userID) == "" {
		return nil, errors.New("userID is required")
	}
	rows, err := d.Query(`
		SELECT id, user_id, name, COALESCE(start_utc, ''), COALESCE(end_utc, ''), is_locked, COALESCE(covered_nights, '[]'), created_at, updated_at
		FROM trips
		WHERE user_id = ?
		ORDER BY COALESCE(start_utc, '') ASC, name ASC
	`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var trips []Trip
	for rows.Next() {
		var tr Trip
		var lockedInt int
		var nightsRaw string
		var createdAt, updatedAt sql.NullTime
		if err := rows.Scan(&tr.ID, &tr.UserID, &tr.Name, &tr.StartUTC, &tr.EndUTC, &lockedInt, &nightsRaw, &createdAt, &updatedAt); err != nil {
			return nil, err
		}
		tr.IsLocked = lockedInt != 0
		tr.CoveredNights = decodeCoveredNights(nightsRaw)
		if createdAt.Valid {
			tr.CreatedAt = createdAt.Time
		}
		if updatedAt.Valid {
			tr.UpdatedAt = updatedAt.Time
		}
		trips = append(trips, tr)
	}
	return trips, rows.Err()
}

// GetTrip retrieves a single trip owned by userID.
func (d *DB) GetTrip(userID, tripID string) (*Trip, error) {
	if strings.TrimSpace(userID) == "" {
		return nil, errors.New("userID is required")
	}
	var tr Trip
	var lockedInt int
	var nightsRaw string
	var createdAt, updatedAt sql.NullTime
	err := d.QueryRow(`
		SELECT id, user_id, name, COALESCE(start_utc, ''), COALESCE(end_utc, ''), is_locked, COALESCE(covered_nights, '[]'), created_at, updated_at
		FROM trips
		WHERE id = ? AND user_id = ?
		LIMIT 1
	`, tripID, userID).Scan(&tr.ID, &tr.UserID, &tr.Name, &tr.StartUTC, &tr.EndUTC, &lockedInt, &nightsRaw, &createdAt, &updatedAt)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	tr.IsLocked = lockedInt != 0
	tr.CoveredNights = decodeCoveredNights(nightsRaw)
	if createdAt.Valid {
		tr.CreatedAt = createdAt.Time
	}
	if updatedAt.Valid {
		tr.UpdatedAt = updatedAt.Time
	}
	return &tr, nil
}

// UpsertTrip inserts or updates a trip record.
func (d *DB) UpsertTrip(tr Trip) error {
	if strings.TrimSpace(tr.ID) == "" || strings.TrimSpace(tr.UserID) == "" {
		return errors.New("trip id and userId are required")
	}
	locked := 0
	if tr.IsLocked {
		locked = 1
	}
	_, err := d.Exec(`
		INSERT INTO trips (id, user_id, name, start_utc, end_utc, is_locked, covered_nights, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)
		ON CONFLICT(id) DO UPDATE SET
			name = excluded.name,
			start_utc = excluded.start_utc,
			end_utc = excluded.end_utc,
			is_locked = excluded.is_locked,
			covered_nights = excluded.covered_nights,
			updated_at = CURRENT_TIMESTAMP
	`, tr.ID, tr.UserID, tr.Name, tr.StartUTC, tr.EndUTC, locked, encodeCoveredNights(tr.CoveredNights))
	return err
}

// UpdateTripMeta updates a trip's name and lock flag.
func (d *DB) UpdateTripMeta(userID, tripID, name string, isLocked *bool) (*Trip, error) {
	tr, err := d.GetTrip(userID, tripID)
	if err != nil || tr == nil {
		return tr, err
	}
	if strings.TrimSpace(name) != "" {
		tr.Name = strings.TrimSpace(name)
	}
	if isLocked != nil {
		tr.IsLocked = *isLocked
	}
	if err := d.UpsertTrip(*tr); err != nil {
		return nil, err
	}
	return d.GetTrip(userID, tripID)
}

// UpdateTripCoveredNights persists the list of YYYY-MM-DD nights marked covered by the user.
func (d *DB) UpdateTripCoveredNights(userID, tripID string, nights []string) (*Trip, error) {
	tr, err := d.GetTrip(userID, tripID)
	if err != nil || tr == nil {
		return tr, err
	}
	tr.CoveredNights = nights
	if err := d.UpsertTrip(*tr); err != nil {
		return nil, err
	}
	return d.GetTrip(userID, tripID)
}

// SetBookingTrip assigns a booking to tripID (or clears it when tripID == "").
func (d *DB) SetBookingTrip(userID, bookingID, tripID string) error {
	res, err := d.Exec(`UPDATE bookings SET trip_id = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ? AND user_id = ?`, tripID, bookingID, userID)
	if err != nil {
		return err
	}
	if rows, _ := res.RowsAffected(); rows == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// DeleteTrip removes a trip and clears bookings.trip_id references.
func (d *DB) DeleteTrip(userID, tripID string) error {
	tx, err := d.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if _, err := tx.Exec(`UPDATE bookings SET trip_id = '' WHERE user_id = ? AND trip_id = ?`, userID, tripID); err != nil {
		return err
	}
	res, err := tx.Exec(`DELETE FROM trips WHERE id = ? AND user_id = ?`, tripID, userID)
	if err != nil {
		return err
	}
	if rows, _ := res.RowsAffected(); rows == 0 {
		return sql.ErrNoRows
	}
	return tx.Commit()
}

// ReplaceUnlockedTripAssignments atomically replaces unlocked trips and updates unlocked booking assignments.
func (d *DB) ReplaceUnlockedTripAssignments(userID string, unlockedTrips []Trip, bookingTripMap map[string]string) error {
	if strings.TrimSpace(userID) == "" {
		return errors.New("userID is required")
	}
	tx, err := d.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	// Clear trip_id on bookings currently pointing to unlocked trips (or unassigned/cancelled)
	if _, err := tx.Exec(`
		UPDATE bookings SET trip_id = ''
		WHERE user_id = ? AND (
			trip_id = '' OR
			trip_id NOT IN (SELECT id FROM trips WHERE user_id = ? AND is_locked = 1)
		)
	`, userID, userID); err != nil {
		return err
	}

	if _, err := tx.Exec(`DELETE FROM trips WHERE user_id = ? AND is_locked = 0`, userID); err != nil {
		return err
	}

	for _, tr := range unlockedTrips {
		locked := 0
		if tr.IsLocked {
			locked = 1
		}
		if _, err := tx.Exec(`
			INSERT INTO trips (id, user_id, name, start_utc, end_utc, is_locked, covered_nights, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)
		`, tr.ID, userID, tr.Name, tr.StartUTC, tr.EndUTC, locked, encodeCoveredNights(tr.CoveredNights)); err != nil {
			return err
		}
	}

	for bookingID, tripID := range bookingTripMap {
		if _, err := tx.Exec(`UPDATE bookings SET trip_id = ? WHERE id = ? AND user_id = ?`, tripID, bookingID, userID); err != nil {
			return err
		}
	}

	return tx.Commit()
}
