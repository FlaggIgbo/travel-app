package db

import (
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
)

// PaymentCard represents a travel credit card saved on a user's profile.
type PaymentCard struct {
	ID        string    `json:"id"`
	UserID    string    `json:"userId"`
	CardSlug  string    `json:"cardSlug"`
	CardName  string    `json:"cardName"`
	Issuer    string    `json:"issuer"`
	IsDefault bool      `json:"isDefault"`
	CreatedAt time.Time `json:"createdAt"`
}

// ListPaymentCards returns all saved credit cards for userID.
func (d *DB) ListPaymentCards(userID string) ([]PaymentCard, error) {
	if strings.TrimSpace(userID) == "" {
		return nil, errors.New("userID is required")
	}
	rows, err := d.Query(`
		SELECT id, user_id, card_slug, card_name, issuer, is_default, created_at
		FROM user_payment_cards
		WHERE user_id = ?
		ORDER BY is_default DESC, created_at ASC
	`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	cards := make([]PaymentCard, 0)
	for rows.Next() {
		var c PaymentCard
		var isDef int
		var createdAt sql.NullTime
		if err := rows.Scan(&c.ID, &c.UserID, &c.CardSlug, &c.CardName, &c.Issuer, &isDef, &createdAt); err != nil {
			return nil, err
		}
		c.IsDefault = isDef != 0
		if createdAt.Valid {
			c.CreatedAt = createdAt.Time
		}
		cards = append(cards, c)
	}
	return cards, rows.Err()
}

// UpsertPaymentCard saves or updates a payment card on userID's profile.
func (d *DB) UpsertPaymentCard(userID string, c PaymentCard) (*PaymentCard, error) {
	if strings.TrimSpace(userID) == "" {
		return nil, errors.New("userID is required")
	}
	slug := strings.TrimSpace(c.CardSlug)
	if slug == "" {
		return nil, errors.New("cardSlug is required")
	}
	id := strings.TrimSpace(c.ID)
	if id == "" {
		id = "crd-" + uuid.NewString()
	}

	tx, err := d.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	if c.IsDefault {
		if _, err := tx.Exec(`UPDATE user_payment_cards SET is_default = 0 WHERE user_id = ?`, userID); err != nil {
			return nil, err
		}
	}

	isDef := 0
	if c.IsDefault {
		isDef = 1
	}

	if _, err := tx.Exec(`
		INSERT INTO user_payment_cards (id, user_id, card_slug, card_name, issuer, is_default)
		VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT(user_id, card_slug) DO UPDATE SET
			card_name = excluded.card_name,
			issuer = excluded.issuer,
			is_default = excluded.is_default
	`, id, userID, slug, strings.TrimSpace(c.CardName), strings.TrimSpace(c.Issuer), isDef); err != nil {
		return nil, err
	}

	if err := tx.Commit(); err != nil {
		return nil, err
	}

	var out PaymentCard
	var outDef int
	var createdAt sql.NullTime
	err = d.QueryRow(`
		SELECT id, user_id, card_slug, card_name, issuer, is_default, created_at
		FROM user_payment_cards
		WHERE user_id = ? AND card_slug = ?
		LIMIT 1
	`, userID, slug).Scan(&out.ID, &out.UserID, &out.CardSlug, &out.CardName, &out.Issuer, &outDef, &createdAt)
	if err != nil {
		return nil, err
	}
	out.IsDefault = outDef != 0
	if createdAt.Valid {
		out.CreatedAt = createdAt.Time
	}
	return &out, nil
}

// DeletePaymentCard removes a saved card by ID scoped to userID.
func (d *DB) DeletePaymentCard(userID, id string) error {
	if strings.TrimSpace(userID) == "" {
		return errors.New("userID is required")
	}
	res, err := d.Exec(`DELETE FROM user_payment_cards WHERE id = ? AND user_id = ?`, id, userID)
	if err != nil {
		return err
	}
	rowsAffected, _ := res.RowsAffected()
	if rowsAffected == 0 {
		return sql.ErrNoRows
	}
	return nil
}
