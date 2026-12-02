package db

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"
)

// User represents an authenticated Travel App user.
type User struct {
	ID        string    `json:"id"`
	Email     string    `json:"email"`
	Name      string    `json:"name"`
	CreatedAt time.Time `json:"createdAt"`
}

var ErrUserExists = errors.New("user with this email already exists")

func generateToken(numBytes int) (string, error) {
	b := make([]byte, numBytes)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// seedDemoUser creates a default demo account when the users table is empty.
func (d *DB) seedDemoUser() error {
	var count int
	if err := d.QueryRow("SELECT COUNT(*) FROM users").Scan(&count); err != nil {
		return err
	}
	if count > 0 {
		return nil
	}

	_, err := d.CreateUser("alex@travelapp.demo", "Alex Rivers")
	return err
}

// CreateUser inserts a new user with a normalized lowercase email.
func (d *DB) CreateUser(email, name string) (*User, error) {
	normalizedEmail := strings.ToLower(strings.TrimSpace(email))
	if normalizedEmail == "" {
		return nil, errors.New("email is required")
	}

	existing, err := d.GetUserByEmail(normalizedEmail)
	if err != nil {
		return nil, err
	}
	if existing != nil {
		return nil, ErrUserExists
	}

	token, err := generateToken(8)
	if err != nil {
		return nil, err
	}
	id := "usr-" + token
	now := time.Now().UTC()

	_, err = d.Exec(
		`INSERT INTO users (id, email, name, created_at) VALUES (?, ?, ?, ?)`,
		id, normalizedEmail, strings.TrimSpace(name), now,
	)
	if err != nil {
		return nil, fmt.Errorf("failed to insert user: %w", err)
	}

	return &User{
		ID:        id,
		Email:     normalizedEmail,
		Name:      strings.TrimSpace(name),
		CreatedAt: now,
	}, nil
}

// GetUserByEmail fetches a user by email, returning nil if not found.
func (d *DB) GetUserByEmail(email string) (*User, error) {
	normalizedEmail := strings.ToLower(strings.TrimSpace(email))
	row := d.QueryRow(
		`SELECT id, email, name, created_at FROM users WHERE email = ? LIMIT 1`,
		normalizedEmail,
	)

	var u User
	err := row.Scan(&u.ID, &u.Email, &u.Name, &u.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &u, nil
}

// GetUserByID fetches a user by ID, returning nil if not found.
func (d *DB) GetUserByID(id string) (*User, error) {
	if strings.TrimSpace(id) == "" {
		return nil, nil
	}
	row := d.QueryRow(
		`SELECT id, email, name, created_at FROM users WHERE id = ? LIMIT 1`,
		id,
	)

	var u User
	err := row.Scan(&u.ID, &u.Email, &u.Name, &u.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &u, nil
}
