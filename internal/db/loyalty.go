package db

import (
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
)

// LoyaltyStatus represents an airline frequent-flyer / elite status attached to a user's profile.
type LoyaltyStatus struct {
	ID           string    `json:"id"`
	UserID       string    `json:"userId"`
	AirlineCode  string    `json:"airlineCode"`
	AirlineName  string    `json:"airlineName"`
	ProgramName  string    `json:"programName"`
	Tier         string    `json:"tier"`
	Alliance     string    `json:"alliance"`
	AllianceTier string    `json:"allianceTier"`
	MemberNumber string    `json:"memberNumber,omitempty"`
	CreatedAt    time.Time `json:"createdAt"`
}

// ListLoyaltyStatuses returns all airline loyalty statuses saved on userID's profile.
func (d *DB) ListLoyaltyStatuses(userID string) ([]LoyaltyStatus, error) {
	if strings.TrimSpace(userID) == "" {
		return nil, errors.New("userID is required")
	}

	rows, err := d.Query(`
		SELECT id, user_id, airline_code, airline_name, program_name, tier, alliance, alliance_tier, COALESCE(member_number, ''), created_at
		FROM user_loyalty_statuses
		WHERE user_id = ?
		ORDER BY created_at ASC
	`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	statuses := make([]LoyaltyStatus, 0)
	for rows.Next() {
		var s LoyaltyStatus
		var createdAt sql.NullTime
		if err := rows.Scan(
			&s.ID, &s.UserID, &s.AirlineCode, &s.AirlineName, &s.ProgramName,
			&s.Tier, &s.Alliance, &s.AllianceTier, &s.MemberNumber, &createdAt,
		); err != nil {
			return nil, err
		}
		if createdAt.Valid {
			s.CreatedAt = createdAt.Time
		}
		statuses = append(statuses, s)
	}
	return statuses, rows.Err()
}

// UpsertLoyaltyStatus creates or updates an airline loyalty status for (userID, airlineCode).
func (d *DB) UpsertLoyaltyStatus(userID string, s LoyaltyStatus) (*LoyaltyStatus, error) {
	if strings.TrimSpace(userID) == "" {
		return nil, errors.New("userID is required")
	}
	airlineCode := strings.ToUpper(strings.TrimSpace(s.AirlineCode))
	tier := strings.TrimSpace(s.Tier)
	if airlineCode == "" || tier == "" {
		return nil, errors.New("airlineCode and tier are required")
	}

	id := strings.TrimSpace(s.ID)
	if id == "" {
		id = "loy-" + uuid.NewString()
	}

	_, err := d.Exec(`
		INSERT INTO user_loyalty_statuses (id, user_id, airline_code, airline_name, program_name, tier, alliance, alliance_tier, member_number)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(user_id, airline_code) DO UPDATE SET
			airline_name = excluded.airline_name,
			program_name = excluded.program_name,
			tier = excluded.tier,
			alliance = excluded.alliance,
			alliance_tier = excluded.alliance_tier,
			member_number = excluded.member_number
	`, id, userID, airlineCode, strings.TrimSpace(s.AirlineName), strings.TrimSpace(s.ProgramName),
		tier, strings.TrimSpace(s.Alliance), strings.TrimSpace(s.AllianceTier), strings.TrimSpace(s.MemberNumber),
	)
	if err != nil {
		return nil, err
	}

	var out LoyaltyStatus
	var createdAt sql.NullTime
	err = d.QueryRow(`
		SELECT id, user_id, airline_code, airline_name, program_name, tier, alliance, alliance_tier, COALESCE(member_number, ''), created_at
		FROM user_loyalty_statuses
		WHERE user_id = ? AND airline_code = ?
		LIMIT 1
	`, userID, airlineCode).Scan(
		&out.ID, &out.UserID, &out.AirlineCode, &out.AirlineName, &out.ProgramName,
		&out.Tier, &out.Alliance, &out.AllianceTier, &out.MemberNumber, &createdAt,
	)
	if err != nil {
		return nil, err
	}
	if createdAt.Valid {
		out.CreatedAt = createdAt.Time
	}
	return &out, nil
}

// DeleteLoyaltyStatus removes a loyalty status by ID scoped to userID.
func (d *DB) DeleteLoyaltyStatus(userID, id string) error {
	if strings.TrimSpace(userID) == "" {
		return errors.New("userID is required")
	}
	res, err := d.Exec(`DELETE FROM user_loyalty_statuses WHERE id = ? AND user_id = ?`, id, userID)
	if err != nil {
		return err
	}
	rowsAffected, _ := res.RowsAffected()
	if rowsAffected == 0 {
		return sql.ErrNoRows
	}
	return nil
}
