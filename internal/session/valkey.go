package session

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/valkey-io/valkey-go"
)

const (
	keyPrefix     = "travel_session:"
	valkeyTimeout = 5 * time.Second
)

// incrementWindowScript atomically increments a fixed-window counter and
// ensures the expiry is set only when the window is first created.
const incrementWindowScript = `
local count = redis.call('INCR', KEYS[1])
if count == 1 then
  redis.call('PEXPIRE', KEYS[1], ARGV[1])
end
return {count, redis.call('PTTL', KEYS[1])}
`

// Store defines session persistence operations.
type Store interface {
	Create(userID string, ttl time.Duration) (string, error)
	GetUserID(sessionID string) (string, error)
	Delete(sessionID string) error
}

// KVStore defines generic key-value persistence with TTL (e.g. OAuth tokens & caches).
type KVStore interface {
	GetValue(key string) (string, error)
	SetValue(key, value string, ttl time.Duration) error
	DeleteValue(key string) error
}

// CounterStore defines atomic fixed-window counters (e.g. rate limits).
type CounterStore interface {
	IncrementWindow(key string, window time.Duration) (count int64, retryAfter time.Duration, err error)
}

// ValkeyStore persists user sessions in Valkey (e.g. Aiven for Valkey) with TTL expiration.
type ValkeyStore struct {
	client valkey.Client
}

// normalizeValkeyURL ensures the connection string has a recognized scheme.
// Accepts valkeys://, valkey://, rediss://, redis://, or bare host:port (defaults to valkey://).
func normalizeValkeyURL(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", errors.New("VALKEY_URL is required")
	}
	if !strings.Contains(trimmed, "://") {
		trimmed = "valkey://" + trimmed
	}
	return trimmed, nil
}

// NewValkeyStore creates a Valkey-backed session store from a connection URL.
func NewValkeyStore(valkeyURL string) (*ValkeyStore, error) {
	normalized, err := normalizeValkeyURL(valkeyURL)
	if err != nil {
		return nil, err
	}

	opt, err := valkey.ParseURL(normalized)
	if err != nil {
		return nil, fmt.Errorf("invalid VALKEY_URL: %w", err)
	}
	// Avoid client-side tracking overhead for simple session key/value lookups.
	opt.DisableCache = true

	client, err := valkey.NewClient(opt)
	if err != nil {
		return nil, fmt.Errorf("failed to connect to Valkey: %w", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), valkeyTimeout)
	defer cancel()
	if err := client.Do(ctx, client.B().Ping().Build()).Error(); err != nil {
		client.Close()
		return nil, fmt.Errorf("Valkey ping failed: %w", err)
	}

	return &ValkeyStore{client: client}, nil
}

// Close releases the underlying Valkey client connections.
func (v *ValkeyStore) Close() {
	if v != nil && v.client != nil {
		v.client.Close()
	}
}

func generateSessionID() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// Create stores a new session ID -> userID mapping in Valkey with the given TTL.
func (v *ValkeyStore) Create(userID string, ttl time.Duration) (string, error) {
	if strings.TrimSpace(userID) == "" {
		return "", errors.New("userID is required")
	}

	sessionID, err := generateSessionID()
	if err != nil {
		return "", fmt.Errorf("failed to generate session ID: %w", err)
	}

	ttlSeconds := int64(ttl.Seconds())
	if ttlSeconds <= 0 {
		ttlSeconds = 3600
	}

	ctx, cancel := context.WithTimeout(context.Background(), valkeyTimeout)
	defer cancel()

	cmd := v.client.B().Set().Key(keyPrefix + sessionID).Value(userID).ExSeconds(ttlSeconds).Build()
	if err := v.client.Do(ctx, cmd).Error(); err != nil {
		return "", fmt.Errorf("valkey set failed: %w", err)
	}

	return sessionID, nil
}

// GetUserID retrieves the userID for a session ID, returning "" if missing or expired.
func (v *ValkeyStore) GetUserID(sessionID string) (string, error) {
	if strings.TrimSpace(sessionID) == "" {
		return "", nil
	}

	ctx, cancel := context.WithTimeout(context.Background(), valkeyTimeout)
	defer cancel()

	cmd := v.client.B().Get().Key(keyPrefix + sessionID).Build()
	userID, err := v.client.Do(ctx, cmd).ToString()
	if valkey.IsValkeyNil(err) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("valkey get failed: %w", err)
	}

	return userID, nil
}

// Delete removes a session from Valkey.
func (v *ValkeyStore) Delete(sessionID string) error {
	if strings.TrimSpace(sessionID) == "" {
		return nil
	}

	ctx, cancel := context.WithTimeout(context.Background(), valkeyTimeout)
	defer cancel()

	cmd := v.client.B().Del().Key(keyPrefix + sessionID).Build()
	if err := v.client.Do(ctx, cmd).Error(); err != nil {
		return fmt.Errorf("valkey delete failed: %w", err)
	}
	return nil
}

// SetValue stores an arbitrary string value in Valkey with a TTL.
func (v *ValkeyStore) SetValue(key, value string, ttl time.Duration) error {
	if strings.TrimSpace(key) == "" {
		return errors.New("key is required")
	}
	ttlSeconds := int64(ttl.Seconds())
	if ttlSeconds <= 0 {
		ttlSeconds = 3600
	}
	ctx, cancel := context.WithTimeout(context.Background(), valkeyTimeout)
	defer cancel()

	cmd := v.client.B().Set().Key(key).Value(value).ExSeconds(ttlSeconds).Build()
	if err := v.client.Do(ctx, cmd).Error(); err != nil {
		return fmt.Errorf("valkey set failed: %w", err)
	}
	return nil
}

// GetValue retrieves an arbitrary string value from Valkey, returning "" if missing.
func (v *ValkeyStore) GetValue(key string) (string, error) {
	if strings.TrimSpace(key) == "" {
		return "", nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), valkeyTimeout)
	defer cancel()

	cmd := v.client.B().Get().Key(key).Build()
	val, err := v.client.Do(ctx, cmd).ToString()
	if valkey.IsValkeyNil(err) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("valkey get failed: %w", err)
	}
	return val, nil
}

// IncrementWindow atomically increments key and returns the new count plus the
// remaining window duration. The expiry is only set on the first increment so
// retries cannot extend the fixed window.
func (v *ValkeyStore) IncrementWindow(key string, window time.Duration) (int64, time.Duration, error) {
	if strings.TrimSpace(key) == "" {
		return 0, 0, errors.New("key is required")
	}
	if window <= 0 {
		return 0, 0, errors.New("window must be positive")
	}
	windowMS := window.Milliseconds()
	if windowMS < 1 {
		windowMS = 1
	}

	ctx, cancel := context.WithTimeout(context.Background(), valkeyTimeout)
	defer cancel()

	cmd := v.client.B().Eval().
		Script(incrementWindowScript).
		Numkeys(1).
		Key(key).
		Arg(strconv.FormatInt(windowMS, 10)).
		Build()
	result := v.client.Do(ctx, cmd)

	values, err := result.ToArray()
	if err != nil {
		return 0, 0, fmt.Errorf("valkey increment window failed: %w", err)
	}
	if len(values) != 2 {
		return 0, 0, fmt.Errorf("valkey increment window: unexpected reply length %d", len(values))
	}
	count, err := values[0].ToInt64()
	if err != nil {
		return 0, 0, fmt.Errorf("valkey increment window count: %w", err)
	}
	pttlMS, err := values[1].ToInt64()
	if err != nil {
		return 0, 0, fmt.Errorf("valkey increment window pttl: %w", err)
	}
	retryAfter := window
	if pttlMS >= 0 {
		retryAfter = time.Duration(pttlMS) * time.Millisecond
		if retryAfter == 0 {
			retryAfter = time.Millisecond
		}
	}
	return count, retryAfter, nil
}

// DeleteValue removes an arbitrary key from Valkey.
func (v *ValkeyStore) DeleteValue(key string) error {
	if strings.TrimSpace(key) == "" {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), valkeyTimeout)
	defer cancel()

	cmd := v.client.B().Del().Key(key).Build()
	if err := v.client.Do(ctx, cmd).Error(); err != nil {
		return fmt.Errorf("valkey delete failed: %w", err)
	}
	return nil
}
