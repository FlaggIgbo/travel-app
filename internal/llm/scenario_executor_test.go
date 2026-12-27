package llm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type mockLegSearcher struct {
	mu           sync.Mutex
	calls        int
	activeCalls  int
	maxActive    int
	searchFn     func(ctx context.Context, intent *FlightSearchIntent) ([]FlightResult, error)
}

func (m *mockLegSearcher) Search(ctx context.Context, intent *FlightSearchIntent) ([]FlightResult, error) {
	m.mu.Lock()
	m.calls++
	m.activeCalls++
	if m.activeCalls > m.maxActive {
		m.maxActive = m.activeCalls
	}
	m.mu.Unlock()

	defer func() {
		m.mu.Lock()
		m.activeCalls--
		m.mu.Unlock()
	}()

	if m.searchFn != nil {
		return m.searchFn(ctx, intent)
	}
	return []FlightResult{
		{
			ID:          fmt.Sprintf("fl-%s-%s", intent.Origin, intent.Destination),
			Airline:     "Delta Air Lines",
			AirlineCode: "DL",
			Price:       299.0,
		},
	}, nil
}

func makeTestExpandedScenarioSet() *ExpandedScenarioSet {
	candidates := []ScenarioCandidate{
		{
			ID:         "scenario_1",
			Label:      "Feb 10 - Feb 10",
			AnchorDate: "2027-02-10",
			OutboundIntent: FlightSearchIntent{
				Origin:        "AUS",
				Destination:   "SEA",
				DepartureDate: "2027-02-09",
				CabinClass:    "Economy",
				Passengers:    1,
				DirectOnly:    true,
			},
			ReturnIntent: FlightSearchIntent{
				Origin:        "SEA",
				Destination:   "AUS",
				DepartureDate: "2027-02-10",
				CabinClass:    "Economy",
				Passengers:    1,
				DirectOnly:    false,
			},
		},
		{
			ID:         "scenario_2",
			Label:      "Feb 11 - Feb 11",
			AnchorDate: "2027-02-11",
			OutboundIntent: FlightSearchIntent{
				Origin:        "AUS",
				Destination:   "SEA",
				DepartureDate: "2027-02-10",
				CabinClass:    "Economy",
				Passengers:    1,
				DirectOnly:    true,
			},
			ReturnIntent: FlightSearchIntent{
				Origin:        "SEA",
				Destination:   "AUS",
				DepartureDate: "2027-02-11",
				CabinClass:    "Economy",
				Passengers:    1,
				DirectOnly:    false,
			},
		},
	}
	uniqueLegs := deduplicateScenarioFlightLegs(candidates)
	return &ExpandedScenarioSet{
		Scenarios:        candidates,
		UniqueFlightLegs: uniqueLegs,
	}
}

func TestScenarioExecutor_ConcurrencyCap(t *testing.T) {
	expanded := makeTestExpandedScenarioSet()
	if len(expanded.UniqueFlightLegs) != 4 {
		t.Fatalf("expected 4 unique legs, got %d", len(expanded.UniqueFlightLegs))
	}

	cap := 2
	exec := NewScenarioExecutor(cap)

	searcher := &mockLegSearcher{
		searchFn: func(ctx context.Context, intent *FlightSearchIntent) ([]FlightResult, error) {
			time.Sleep(50 * time.Millisecond)
			return []FlightResult{{ID: "f1", Price: 300}}, nil
		},
	}

	ctx := context.Background()
	resp, err := exec.ExecuteScenarioSearch(ctx, expanded, searcher, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if resp.Status != "completed" {
		t.Fatalf("expected status=completed, got %s", resp.Status)
	}
	if searcher.maxActive > cap {
		t.Fatalf("concurrency cap violated: max active %d > cap %d", searcher.maxActive, cap)
	}
	if searcher.calls != 4 {
		t.Fatalf("expected 4 calls, got %d", searcher.calls)
	}
}

func TestScenarioExecutor_SingleflightDeduplication(t *testing.T) {
	exec := NewScenarioExecutor(4)

	var searchCalls int32
	searcher := &mockLegSearcher{
		searchFn: func(ctx context.Context, intent *FlightSearchIntent) ([]FlightResult, error) {
			atomic.AddInt32(&searchCalls, 1)
			time.Sleep(60 * time.Millisecond)
			return []FlightResult{{ID: "offer-1", Price: 250}}, nil
		},
	}

	intent := FlightSearchIntent{
		Origin:        "AUS",
		Destination:   "SEA",
		DepartureDate: "2027-02-09",
		CabinClass:    "Economy",
		Passengers:    1,
		DirectOnly:    true,
	}

	set1 := &ExpandedScenarioSet{
		Scenarios: []ScenarioCandidate{
			{
				ID:             "s1",
				OutboundIntent: intent,
				ReturnIntent:   intent,
			},
		},
		UniqueFlightLegs: []FlightSearchIntent{intent},
	}
	set2 := &ExpandedScenarioSet{
		Scenarios: []ScenarioCandidate{
			{
				ID:             "s2",
				OutboundIntent: intent,
				ReturnIntent:   intent,
			},
		},
		UniqueFlightLegs: []FlightSearchIntent{intent},
	}

	var wg sync.WaitGroup
	wg.Add(2)
	var resp1, resp2 *ScenarioSearchResponse
	var err1, err2 error

	go func() {
		defer wg.Done()
		resp1, err1 = exec.ExecuteScenarioSearch(context.Background(), set1, searcher, nil)
	}()
	go func() {
		defer wg.Done()
		resp2, err2 = exec.ExecuteScenarioSearch(context.Background(), set2, searcher, nil)
	}()
	wg.Wait()

	if err1 != nil || err2 != nil {
		t.Fatalf("unexpected error: %v / %v", err1, err2)
	}
	if resp1.Status != "completed" || resp2.Status != "completed" {
		t.Fatalf("expected both completed, got %s / %s", resp1.Status, resp2.Status)
	}
	// Assert upstream searcher was called only once despite 2 simultaneous searches
	if gotCalls := atomic.LoadInt32(&searchCalls); gotCalls != 1 {
		t.Fatalf("expected singleflight to coalesce into 1 call, got %d", gotCalls)
	}
}

type mockTestKVStore struct {
	mu    sync.RWMutex
	items map[string]string
}

func newMockTestKVStore() *mockTestKVStore {
	return &mockTestKVStore{items: make(map[string]string)}
}

func (m *mockTestKVStore) GetValue(key string) (string, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.items[key], nil
}

func (m *mockTestKVStore) SetValue(key, value string, ttl time.Duration) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.items[key] = value
	return nil
}

func TestScenarioExecutor_ValkeyCacheHitSkipsBudget(t *testing.T) {
	expanded := makeTestExpandedScenarioSet()
	exec := NewScenarioExecutor(4)

	kv := newMockTestKVStore()
	ctx := WithKVStore(context.Background(), kv)

	// Pre-populate one leg into Valkey
	cachedLeg := expanded.UniqueFlightLegs[0]
	cachedKey := LegCacheKeyForIntent(&cachedLeg)
	cachedOffers := []FlightResult{{ID: "cached-offer-1", Price: 199.0, Airline: "Delta"}}
	raw, _ := json.Marshal(cachedOffers)
	_ = kv.SetValue(cachedKey, string(raw), 5*time.Minute)

	budget := NewScenarioBudget(4, 35*time.Second, 15*time.Second)
	searcher := &mockLegSearcher{
		searchFn: func(ctx context.Context, intent *FlightSearchIntent) ([]FlightResult, error) {
			return []FlightResult{{ID: "live-offer", Price: 350.0}}, nil
		},
	}

	resp, err := exec.ExecuteScenarioSearch(ctx, expanded, searcher, budget)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// 4 legs total, 1 was cached, so only 3 should spend budget
	if budget.CallsMade() != 3 {
		t.Fatalf("expected 3 calls made (1 skipped due to cache), got %d", budget.CallsMade())
	}

	// Verify the cached leg was returned with Cached: true
	var foundCached bool
	for _, legRes := range resp.LegResults {
		if legRes.LegKey == cachedKey {
			foundCached = true
			if !legRes.Cached {
				t.Fatalf("expected legRes.Cached=true for pre-populated leg")
			}
			if len(legRes.Flights) != 1 || legRes.Flights[0].Price != 199.0 {
				t.Fatalf("expected cached flight price 199.0, got %v", legRes.Flights)
			}
		}
	}
	if !foundCached {
		t.Fatalf("cached leg result not found in response")
	}
}

func TestScenarioExecutor_PartialResultsPreservedOnTimeout(t *testing.T) {
	expanded := makeTestExpandedScenarioSet()
	exec := NewScenarioExecutor(4)

	timeoutLeg := expanded.UniqueFlightLegs[0]
	searcher := &mockLegSearcher{
		searchFn: func(ctx context.Context, intent *FlightSearchIntent) ([]FlightResult, error) {
			if intent.Origin == timeoutLeg.Origin &&
				intent.Destination == timeoutLeg.Destination &&
				intent.DepartureDate == timeoutLeg.DepartureDate {
				return nil, context.DeadlineExceeded
			}
			return []FlightResult{{ID: "ok-flight", Price: 299}}, nil
		},
	}

	resp, err := exec.ExecuteScenarioSearch(context.Background(), expanded, searcher, nil)
	if err != nil {
		t.Fatalf("expected no fatal error on leg timeout, got: %v", err)
	}

	if resp.Status != "partial" {
		t.Fatalf("expected overall status=partial, got %s", resp.Status)
	}

	var foundTimeout bool
	for _, lr := range resp.LegResults {
		if lr.Intent.Origin == timeoutLeg.Origin && lr.Intent.DepartureDate == timeoutLeg.DepartureDate {
			foundTimeout = true
			if lr.Status != "failed" || lr.ErrorCode != "timeout" {
				t.Fatalf("expected failed with timeout code, got status=%s code=%s", lr.Status, lr.ErrorCode)
			}
		} else {
			if lr.Status != "ok" || len(lr.Flights) == 0 {
				t.Fatalf("expected successful leg, got status=%s code=%s", lr.Status, lr.ErrorCode)
			}
		}
	}
	if !foundTimeout {
		t.Fatalf("timed out leg result not found in response")
	}

	// Verify scenario 1 (which used the timed out leg) is marked partial or failed,
	// while scenario 2 (whose legs all succeeded) is complete.
	var sc1, sc2 ScenarioCandidate
	for _, sc := range resp.Scenarios {
		if sc.ID == "scenario_1" {
			sc1 = sc
		} else if sc.ID == "scenario_2" {
			sc2 = sc
		}
	}
	if sc1.Status != "partial" && sc1.Status != "failed" {
		t.Fatalf("expected sc1 status partial/failed, got %s", sc1.Status)
	}
	if sc2.Status != "complete" {
		t.Fatalf("expected sc2 status complete, got %s", sc2.Status)
	}
}

func TestScenarioExecutor_BudgetExhaustionPruning(t *testing.T) {
	expanded := makeTestExpandedScenarioSet() // 4 unique legs
	exec := NewScenarioExecutor(4)

	// Budget limited to 2 calls
	budget := NewScenarioBudget(2, 35*time.Second, 15*time.Second)
	searcher := &mockLegSearcher{
		searchFn: func(ctx context.Context, intent *FlightSearchIntent) ([]FlightResult, error) {
			return []FlightResult{{ID: "ok", Price: 200}}, nil
		},
	}

	resp, err := exec.ExecuteScenarioSearch(context.Background(), expanded, searcher, budget)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if budget.CallsMade() > 2 {
		t.Fatalf("budget exceeded: %d calls made > 2 max", budget.CallsMade())
	}

	budgetExhaustedCount := 0
	okCount := 0
	for _, lr := range resp.LegResults {
		if lr.ErrorCode == "budget_exhausted" {
			budgetExhaustedCount++
		}
		if lr.Status == "ok" {
			okCount++
		}
	}

	if budgetExhaustedCount == 0 {
		t.Fatalf("expected at least one leg to have ErrorCode=budget_exhausted")
	}
	if okCount != 2 {
		t.Fatalf("expected exactly 2 successful legs, got %d", okCount)
	}
}

func TestScenarioExecutor_FailClosedOnValkeyError(t *testing.T) {
	expanded := makeTestExpandedScenarioSet()
	exec := NewScenarioExecutor(4)

	errKV := &erroringKVStore{err: errors.New("valkey connection refused")}
	ctx := WithKVStore(context.Background(), errKV)

	searcher := &mockLegSearcher{}
	_, err := exec.ExecuteScenarioSearch(ctx, expanded, searcher, nil)
	if err == nil || !errors.Is(err, ErrCacheUnavailable) {
		t.Fatalf("expected ErrCacheUnavailable when Valkey is down, got: %v", err)
	}
}

type erroringKVStore struct {
	err error
}

func (e *erroringKVStore) GetValue(key string) (string, error) {
	return "", e.err
}

func (e *erroringKVStore) SetValue(key, value string, ttl time.Duration) error {
	return e.err
}
