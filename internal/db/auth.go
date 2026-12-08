package db

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
)

const (
	DemoUserID    = "usr-demo-alex"
	DemoUserEmail = "alex@travelapp.demo"
	DemoUserName  = "Alex Rivers"
)

// User represents an authenticated Travel App user.
type User struct {
	ID        string    `json:"id"`
	Email     string    `json:"email"`
	Name      string    `json:"name"`
	AvatarURL string    `json:"avatarUrl,omitempty"`
	CreatedAt time.Time `json:"createdAt"`
}

// OAuthIdentity carries normalized profile claims returned by an OAuth provider.
type OAuthIdentity struct {
	Provider       string // "google" | "github"
	ProviderUserID string // immutable provider subject/numeric ID
	Email          string
	EmailVerified  bool
	Name           string
	AvatarURL      string
}

var (
	ErrUserExists      = errors.New("user with this email already exists")
	ErrUnverifiedEmail = errors.New("oauth email is not verified")
	ErrMissingEmail    = errors.New("oauth provider did not return an email address")
)

// EnsureDemoUser creates (or returns) the demo account used when ENABLE_DEMO_LOGIN=true
// and as the owner of the seeded sample bookings.
func (d *DB) EnsureDemoUser() (*User, error) {
	existing, err := d.GetUserByEmail(DemoUserEmail)
	if err != nil {
		return nil, err
	}
	if existing != nil {
		return existing, nil
	}

	now := time.Now().UTC()
	_, err = d.Exec(
		`INSERT OR IGNORE INTO users (id, email, name, avatar_url, created_at) VALUES (?, ?, ?, '', ?)`,
		DemoUserID, DemoUserEmail, DemoUserName, now,
	)
	if err != nil {
		return nil, fmt.Errorf("failed to insert demo user: %w", err)
	}

	return d.GetUserByEmail(DemoUserEmail)
}

// UpsertOAuthUser resolves an OAuth login against oauth_accounts + users inside a transaction:
//  1. If (provider, provider_user_id) already exists in oauth_accounts, log into that user
//     (even if the user changed their email at the provider).
//  2. Otherwise, if a user with the same normalized email already exists, auto-link this
//     provider ONLY when email_verified is true; reject with ErrUnverifiedEmail otherwise.
//  3. Otherwise, require a verified email, create a new users row (UUID) and link it in
//     oauth_accounts atomically.
func (d *DB) UpsertOAuthUser(identity OAuthIdentity) (*User, error) {
	provider := strings.ToLower(strings.TrimSpace(identity.Provider))
	providerUserID := strings.TrimSpace(identity.ProviderUserID)
	email := strings.ToLower(strings.TrimSpace(identity.Email))
	name := strings.TrimSpace(identity.Name)
	avatarURL := strings.TrimSpace(identity.AvatarURL)

	if provider == "" || providerUserID == "" {
		return nil, errors.New("provider and providerUserID are required")
	}

	tx, err := d.Begin()
	if err != nil {
		return nil, fmt.Errorf("failed to begin transaction: %w", err)
	}
	defer tx.Rollback()

	// 1. Existing link in oauth_accounts (primary lookup by immutable provider_user_id)
	var u User
	err = tx.QueryRow(`
		SELECT u.id, u.email, u.name, COALESCE(u.avatar_url, ''), u.created_at
		FROM oauth_accounts oa
		JOIN users u ON u.id = oa.user_id
		WHERE oa.provider = ? AND oa.provider_user_id = ?
		LIMIT 1
	`, provider, providerUserID).Scan(&u.ID, &u.Email, &u.Name, &u.AvatarURL, &u.CreatedAt)
	if err == nil {
		// Refresh missing profile fields if provider supplied them
		updatedName := u.Name
		if updatedName == "" && name != "" {
			updatedName = name
		}
		updatedAvatar := u.AvatarURL
		if avatarURL != "" && avatarURL != u.AvatarURL {
			updatedAvatar = avatarURL
		}
		if updatedName != u.Name || updatedAvatar != u.AvatarURL {
			if _, err := tx.Exec(
				`UPDATE users SET name = ?, avatar_url = ? WHERE id = ?`,
				updatedName, updatedAvatar, u.ID,
			); err != nil {
				return nil, fmt.Errorf("failed to refresh user profile: %w", err)
			}
			u.Name = updatedName
			u.AvatarURL = updatedAvatar
		}
		if err := tx.Commit(); err != nil {
			return nil, fmt.Errorf("failed to commit oauth login: %w", err)
		}
		return &u, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("failed to query oauth_accounts: %w", err)
	}

	// New provider link requires an email address and verified status
	if email == "" {
		return nil, ErrMissingEmail
	}
	if !identity.EmailVerified {
		return nil, ErrUnverifiedEmail
	}

	// 2. Check for existing user by email (safe auto-link because email_verified == true)
	err = tx.QueryRow(`
		SELECT id, email, name, COALESCE(avatar_url, ''), created_at
		FROM users
		WHERE email = ?
		LIMIT 1
	`, email).Scan(&u.ID, &u.Email, &u.Name, &u.AvatarURL, &u.CreatedAt)
	if err == nil {
		if _, err := tx.Exec(
			`INSERT INTO oauth_accounts (provider, provider_user_id, user_id) VALUES (?, ?, ?)`,
			provider, providerUserID, u.ID,
		); err != nil {
			return nil, fmt.Errorf("failed to link oauth account: %w", err)
		}
		if u.AvatarURL == "" && avatarURL != "" {
			if _, err := tx.Exec(`UPDATE users SET avatar_url = ? WHERE id = ?`, avatarURL, u.ID); err != nil {
				return nil, fmt.Errorf("failed to update avatar: %w", err)
			}
			u.AvatarURL = avatarURL
		}
		if err := tx.Commit(); err != nil {
			return nil, fmt.Errorf("failed to commit oauth account link: %w", err)
		}
		return &u, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("failed to lookup user by email: %w", err)
	}

	// 3. Create brand-new user and linked oauth_accounts row
	if name == "" {
		name = strings.Split(email, "@")[0]
	}
	newUser := User{
		ID:        uuid.NewString(),
		Email:     email,
		Name:      name,
		AvatarURL: avatarURL,
		CreatedAt: time.Now().UTC(),
	}

	if _, err := tx.Exec(
		`INSERT INTO users (id, email, name, avatar_url, created_at) VALUES (?, ?, ?, ?, ?)`,
		newUser.ID, newUser.Email, newUser.Name, newUser.AvatarURL, newUser.CreatedAt,
	); err != nil {
		return nil, fmt.Errorf("failed to insert user: %w", err)
	}

	if _, err := tx.Exec(
		`INSERT INTO oauth_accounts (provider, provider_user_id, user_id) VALUES (?, ?, ?)`,
		provider, providerUserID, newUser.ID,
	); err != nil {
		return nil, fmt.Errorf("failed to insert oauth account: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("failed to commit new oauth user: %w", err)
	}

	return &newUser, nil
}

// GetUserByEmail fetches a user by email, returning nil if not found.
func (d *DB) GetUserByEmail(email string) (*User, error) {
	normalizedEmail := strings.ToLower(strings.TrimSpace(email))
	row := d.QueryRow(
		`SELECT id, email, name, COALESCE(avatar_url, ''), created_at FROM users WHERE email = ? LIMIT 1`,
		normalizedEmail,
	)

	var u User
	err := row.Scan(&u.ID, &u.Email, &u.Name, &u.AvatarURL, &u.CreatedAt)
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
		`SELECT id, email, name, COALESCE(avatar_url, ''), created_at FROM users WHERE id = ? LIMIT 1`,
		id,
	)

	var u User
	err := row.Scan(&u.ID, &u.Email, &u.Name, &u.AvatarURL, &u.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &u, nil
}
