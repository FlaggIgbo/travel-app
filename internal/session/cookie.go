package session

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
)

type signedSessionPayload struct {
	UserID    string `json:"uid"`
	ExpiresAt int64  `json:"exp"`
	Nonce     string `json:"n,omitempty"`
}

// SignedCookieStore implements session.Store using stateless HMAC-SHA256 signed tokens
// stored directly in the HttpOnly session cookie, surviving server restarts and deploys,
// while tracking explicitly logged-out tokens in-process until expiry.
type SignedCookieStore struct {
	secret  []byte
	mu      sync.RWMutex
	revoked map[string]int64
}

// NewSignedCookieStore creates a SignedCookieStore with the given secret.
// If secret is empty, an ephemeral random 32-byte key is generated (sessions won't survive restarts).
func NewSignedCookieStore(secret string) *SignedCookieStore {
	trimmed := strings.TrimSpace(secret)
	var key []byte
	if trimmed != "" {
		key = []byte(trimmed)
	} else {
		key = make([]byte, 32)
		_, _ = rand.Read(key)
	}
	return &SignedCookieStore{
		secret:  key,
		revoked: make(map[string]int64),
	}
}

func (s *SignedCookieStore) sign(payloadB64 string) string {
	mac := hmac.New(sha256.New, s.secret)
	_, _ = mac.Write([]byte(payloadB64))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

// Create generates a signed, expiring session token for userID.
func (s *SignedCookieStore) Create(userID string, ttl time.Duration) (string, error) {
	if strings.TrimSpace(userID) == "" {
		return "", errors.New("userID is required")
	}
	if ttl <= 0 {
		ttl = 24 * time.Hour
	}

	nonceBytes := make([]byte, 8)
	_, _ = rand.Read(nonceBytes)

	payload := signedSessionPayload{
		UserID:    userID,
		ExpiresAt: time.Now().UTC().Add(ttl).Unix(),
		Nonce:     base64.RawURLEncoding.EncodeToString(nonceBytes),
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return "", fmt.Errorf("failed to marshal session payload: %w", err)
	}
	payloadB64 := base64.RawURLEncoding.EncodeToString(raw)
	sigB64 := s.sign(payloadB64)
	return payloadB64 + "." + sigB64, nil
}

// GetUserID verifies the token signature and expiration, returning "" if invalid or expired.
func (s *SignedCookieStore) GetUserID(token string) (string, error) {
	trimmed := strings.TrimSpace(token)
	if trimmed == "" {
		return "", nil
	}
	parts := strings.Split(trimmed, ".")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return "", nil
	}

	expectedSig := s.sign(parts[0])
	if !hmac.Equal([]byte(parts[1]), []byte(expectedSig)) {
		return "", nil
	}

	raw, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return "", nil
	}
	var payload signedSessionPayload
	if err := json.Unmarshal(raw, &payload); err != nil {
		return "", nil
	}
	if strings.TrimSpace(payload.UserID) == "" || time.Now().UTC().Unix() > payload.ExpiresAt {
		return "", nil
	}
	s.mu.RLock()
	_, isRevoked := s.revoked[trimmed]
	s.mu.RUnlock()
	if isRevoked {
		return "", nil
	}
	return payload.UserID, nil
}

// Delete revokes the token in-process until its expiry (in addition to clearing the HTTP cookie on logout).
func (s *SignedCookieStore) Delete(token string) error {
	trimmed := strings.TrimSpace(token)
	if trimmed == "" {
		return nil
	}
	now := time.Now().UTC().Unix()
	s.mu.Lock()
	for k, exp := range s.revoked {
		if exp < now {
			delete(s.revoked, k)
		}
	}
	s.revoked[trimmed] = now + int64((7 * 24 * time.Hour).Seconds())
	s.mu.Unlock()
	return nil
}
