package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"travel-app/internal/traveldata"
)

type mockKVStore struct {
	mu      sync.RWMutex
	items   map[string]string
	ttls    map[string]time.Duration
	failErr error
}

func newMockKVStore() *mockKVStore {
	return &mockKVStore{
		items: make(map[string]string),
		ttls:  make(map[string]time.Duration),
	}
}

func (m *mockKVStore) GetValue(key string) (string, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.failErr != nil {
		return "", m.failErr
	}
	return m.items[key], nil
}

func (m *mockKVStore) SetValue(key, value string, ttl time.Duration) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.failErr != nil {
		return m.failErr
	}
	m.items[key] = value
	m.ttls[key] = ttl
	return nil
}

func (m *mockKVStore) Create(userID string, ttl time.Duration) (string, error) {
	return "sess-1", nil
}

func (m *mockKVStore) GetUserID(sessionID string) (string, error) {
	return "user-1", nil
}

func (m *mockKVStore) Delete(sessionID string) error {
	return nil
}

func (m *mockKVStore) DeleteValue(key string) error {
	if m.failErr != nil {
		return m.failErr
	}
	delete(m.items, key)
	delete(m.ttls, key)
	return nil
}

func TestLookupFlight_CachingAndFailover(t *testing.T) {
	gin.SetMode(gin.TestMode)

	kv := newMockKVStore()
	apiHandler := &API{
		Sessions: kv,
		KV:       kv,
	}

	router := gin.New()
	router.GET("/api/flights/lookup", apiHandler.LookupFlight)

	// 1. Initial lookup should query traveldata and cache the result for 5 minutes
	rec1 := httptest.NewRecorder()
	req1 := httptest.NewRequest(http.MethodGet, "/api/flights/lookup?code=DL112&date=2026-12-14", nil)
	router.ServeHTTP(rec1, req1)
	if rec1.Code != http.StatusOK {
		t.Fatalf("expected 200 from initial lookup, got %d: %s", rec1.Code, rec1.Body.String())
	}

	var res1 traveldata.FlightLookupResult
	if err := json.Unmarshal(rec1.Body.Bytes(), &res1); err != nil {
		t.Fatalf("failed to decode result: %v", err)
	}
	if res1.AirlineCode != "DL" {
		t.Fatalf("expected AirlineCode DL, got %s", res1.AirlineCode)
	}

	cacheKey := flightStatusCacheKey("DL112", "2026-12-14")
	cachedVal, ok := kv.items[cacheKey]
	if !ok || cachedVal == "" {
		t.Fatalf("expected key %s to be set in Valkey KV store", cacheKey)
	}
	if kv.ttls[cacheKey] != 5*time.Minute {
		t.Fatalf("expected 5-minute TTL for flight status cache, got %v", kv.ttls[cacheKey])
	}

	// 2. Modify cached value to prove subsequent request returns directly from cache
	var mutated traveldata.FlightLookupResult
	_ = json.Unmarshal([]byte(cachedVal), &mutated)
	mutated.AircraftName = "Cached Dreamliner Test"
	rawMutated, _ := json.Marshal(mutated)
	kv.items[cacheKey] = string(rawMutated)

	rec2 := httptest.NewRecorder()
	req2 := httptest.NewRequest(http.MethodGet, "/api/flights/lookup?code=DL112&date=2026-12-14", nil)
	router.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusOK {
		t.Fatalf("expected 200 from cached lookup, got %d: %s", rec2.Code, rec2.Body.String())
	}
	var res2 traveldata.FlightLookupResult
	_ = json.Unmarshal(rec2.Body.Bytes(), &res2)
	if res2.AircraftName != "Cached Dreamliner Test" {
		t.Fatalf("expected cached aircraft name 'Cached Dreamliner Test', got %q", res2.AircraftName)
	}

	// 3. When Valkey is down, should return 503 with Retry-After: 5
	kv.failErr = errors.New("valkey connection refused")
	rec3 := httptest.NewRecorder()
	req3 := httptest.NewRequest(http.MethodGet, "/api/flights/lookup?code=DL112&date=2026-12-14", nil)
	router.ServeHTTP(rec3, req3)
	if rec3.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 when Valkey is down, got %d", rec3.Code)
	}
	if rec3.Header().Get("Retry-After") != "5" {
		t.Fatalf("expected Retry-After: 5 header, got %q", rec3.Header().Get("Retry-After"))
	}
}
