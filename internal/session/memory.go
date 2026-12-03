package session

import (
	"errors"
	"strings"
	"sync"
	"time"
)

type memoryEntry struct {
	userID    string
	expiresAt time.Time
}

// MemoryStore is an in-memory session Store for unit testing without a Memcached daemon.
type MemoryStore struct {
	mu      sync.RWMutex // allows multiple concurrent readers or one writer
	entries map[string]memoryEntry
}

// NewMemoryStore creates an in-memory session Store.
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{
		entries: make(map[string]memoryEntry),
	}
}

func (m *MemoryStore) Create(userID string, ttl time.Duration) (string, error) {
	if strings.TrimSpace(userID) == "" {
		return "", errors.New("userID is required")
	}
	sid, err := generateSessionID()
	if err != nil {
		return "", err
	}
	m.mu.Lock()
	m.entries[sid] = memoryEntry{
		userID:    userID,
		expiresAt: time.Now().UTC().Add(ttl),
	}
	m.mu.Unlock()
	return sid, nil
}

func (m *MemoryStore) GetUserID(sessionID string) (string, error) {
	if strings.TrimSpace(sessionID) == "" {
		return "", nil
	}
	m.mu.RLock()
	entry, ok := m.entries[sessionID]
	m.mu.RUnlock()
	if !ok {
		return "", nil
	}
	if time.Now().UTC().After(entry.expiresAt) {
		_ = m.Delete(sessionID)
		return "", nil
	}
	return entry.userID, nil
}

func (m *MemoryStore) Delete(sessionID string) error {
	m.mu.Lock()
	delete(m.entries, sessionID)
	m.mu.Unlock()
	return nil
}
