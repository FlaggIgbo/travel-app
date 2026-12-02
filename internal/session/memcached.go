package session

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/bradfitz/gomemcache/memcache"
)

const keyPrefix = "travel_session:"

// Store defines session persistence operations.
type Store interface {
	Create(userID string, ttl time.Duration) (string, error)
	GetUserID(sessionID string) (string, error)
	Delete(sessionID string) error
}

// MemcachedStore persists user sessions in Memcached with TTL expiration.
type MemcachedStore struct {
	client *memcache.Client
}

// NewMemcachedStore creates a Memcached-backed session store for the given server addresses.
func NewMemcachedStore(addrs ...string) *MemcachedStore {
	return &MemcachedStore{
		client: memcache.New(addrs...),
	}
}

func generateSessionID() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// Create stores a new session ID -> userID mapping in Memcached with the given TTL.
func (m *MemcachedStore) Create(userID string, ttl time.Duration) (string, error) {
	if strings.TrimSpace(userID) == "" {
		return "", errors.New("userID is required")
	}

	sessionID, err := generateSessionID()
	if err != nil {
		return "", fmt.Errorf("failed to generate session ID: %w", err)
	}

	ttlSeconds := int32(ttl.Seconds())
	if ttlSeconds <= 0 {
		ttlSeconds = 3600
	}

	err = m.client.Set(&memcache.Item{
		Key:        keyPrefix + sessionID,
		Value:      []byte(userID),
		Expiration: ttlSeconds,
	})
	if err != nil {
		return "", fmt.Errorf("memcached set failed: %w", err)
	}

	return sessionID, nil
}

// GetUserID retrieves the userID for a session ID, returning "" if missing or expired.
func (m *MemcachedStore) GetUserID(sessionID string) (string, error) {
	if strings.TrimSpace(sessionID) == "" {
		return "", nil
	}

	item, err := m.client.Get(keyPrefix + sessionID)
	if errors.Is(err, memcache.ErrCacheMiss) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("memcached get failed: %w", err)
	}

	return string(item.Value), nil
}

// Delete removes a session from Memcached.
func (m *MemcachedStore) Delete(sessionID string) error {
	if strings.TrimSpace(sessionID) == "" {
		return nil
	}

	err := m.client.Delete(keyPrefix + sessionID)
	if errors.Is(err, memcache.ErrCacheMiss) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("memcached delete failed: %w", err)
	}
	return nil
}
