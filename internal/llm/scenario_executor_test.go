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
	mu          sync.Mutex
	calls       int
	activeCalls int
	maxActive   int
	searchFn    func(ctx context.Context, intent *FlightSearchIntent) ([]FlightResult, error)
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
	uniqueLegs := []FlightSearchIntent{
		candidates[0].OutboundIntent,
		candidates[0].ReturnIntent,
		candidates[1].OutboundIntent,
		candidates[1].ReturnIntent,
	}
	return &ExpandedScenarioSet{
		Scenarios:        candidates,
		UniqueFlightLegs: uniqueLegs,
	}
}

func TestScenarioBudget_ConcurrencyAndClamping(t *testing.T) {
	budget := NewScenarioBudget(5, 10*time.Second, 25*time.Second)

	// PerLegTimeout should be clamped to timeCap (10s) and EffectiveLegTimeout <= 10s.
	eff := budget.EffectiveLegTimeout()
	if eff <= 0 || eff > 10*time.Second {
		t.Fatalf("expected EffectiveLegTimeout in (0, 10s], got %s", eff)
	}

	// Concurrent TryAcquire across 20 goroutines must grant exactly 5 calls.
	var granted int32
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if budget.TryAcquire() {
				atomic.AddInt32(&granted, 1)
			}
		}()
	}
	wg.Wait()

	if got := atomic.LoadInt32(&granted); got != 5 {
		t.Fatalf("expected exactly 5 acquired calls, got %d", got)
	}
	if budget.CallsMade() != 5 {
		t.Fatalf("expected CallsMade=5, got %d", budget.CallsMade())
	}
	if budget.Remaining() != 0 {
		t.Fatalf("expected Remaining=0, got %d", budget.Remaining())
	}

	// Expired deadline must clamp EffectiveLegTimeout to 0.
	expired := &ScenarioBudget{
		maxCalls:      5,
		perLegTimeout: 5 * time.Second,
		deadline:      time.Now().Add(-1 * time.Second),
	}
	if got := expired.EffectiveLegTimeout(); got != 0 {
		t.Fatalf("expected EffectiveLegTimeout=0 for expired budget, got %s", got)
	}
}

func TestDeduplicateScenarioFlightLegs_KeyParityAndPriority(t *testing.T) {
	candidates := []ScenarioCandidate{
		{
			ID: "sc_1",
			OutboundIntent: FlightSearchIntent{
				Origin:            "aus",
				Destination:       "sea",
				DepartureDate:     "2027-02-09",
				CabinClass:        "Economy",
				Passengers:        1,
				DirectOnly:        true,
				PreferredAirlines: []string{"AA"},
			},
			ReturnIntent: FlightSearchIntent{
				Origin:        "SEA",
				Destination:   "AUS",
				DepartureDate: "2027-02-10",
				CabinClass:    "Economy",
				Passengers:    1,
			},
		},
		{
			ID: "sc_2",
			// Same canonical leg as sc_1 outbound, differing only in casing & PreferredAirlines.
			OutboundIntent: FlightSearchIntent{
				Origin:            "AUS",
				Destination:       "SEA",
				DepartureDate:     "2027-02-09",
				CabinClass:        "economy",
				Passengers:        1,
				DirectOnly:        true,
				PreferredAirlines: []string{"DL"},
			},
			// Empty ReturnIntent (one-way) should be skipped.
			ReturnIntent: FlightSearchIntent{},
		},
	}

	legs := deduplicateScenarioFlightLegs(candidates)
	if len(legs) != 2 {
		t.Fatalf("expected 2 unique legs (deduped by canonical key, empty return skipped), got %d: %+v", len(legs), legs)
	}
	// Priority order: sc_1 outbound first, sc_1 return second.
	if legs[0].Origin != "aus" && legs[0].Origin != "AUS" {
		t.Fatalf("expected leg[0] to be AUS->SEA, got %s->%s", legs[0].Origin, legs[0].Destination)
	}
	if legs[1].Origin != "SEA" || legs[1].Destination != "AUS" {
		t.Fatalf("expected leg[1] to be SEA->AUS, got %s->%s", legs[1].Origin, legs[1].Destination)
	}
}

func TestScenarioExecutor_ConcurrencyCap(t *testing.T) {
	expanded := makeTestExpandedScenarioSet()
	if len(expanded.UniqueFlightLegs) != 4 {
		t.Fatalf("expected 4 unique legs, got %d", len(expanded.UniqueFlightLegs))
	}

	capLimit := 2
	exec := NewScenarioExecutor(capLimit)

	// Use deterministic channel barriers instead of time.Sleep.
	started := make(chan struct{}, 4)
	release := make(chan struct{})

	searcher := &mockLegSearcher{
		searchFn: func(ctx context.Context, intent *FlightSearchIntent) ([]FlightResult, error) {
			started <- struct{}{}
			<-release
			return []FlightResult{{ID: "f1", Price: 300}}, nil
		},
	}

	done := make(chan *ScenarioSearchResponse, 1)
	errCh := make(chan error, 1)
	go func() {
		resp, err := exec.ExecuteScenarioSearch(context.Background(), expanded, searcher, nil)
		if err != nil {
			errCh <- err
			return
		}
		done <- resp
	}()

	// Wait for exactly capLimit workers to be active.
	for i := 0; i < capLimit; i++ {
		select {
		case <-started:
		case <-time.After(2 * time.Second):
			t.Fatalf("timed out waiting for worker %d to start", i+1)
		}
	}

	// Ensure no 3rd worker starts while the first 2 are blocked.
	select {
	case <-started:
		t.Fatalf("concurrency cap violated: more than %d workers started concurrently", capLimit)
	case <-time.After(30 * time.Millisecond):
	}

	// Release all workers.
	close(release)

	select {
	case err := <-errCh:
		t.Fatalf("unexpected error: %v", err)
	case resp := <-done:
		if resp.Status != "completed" {
			t.Fatalf("expected status=completed, got %s", resp.Status)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for ExecuteScenarioSearch")
	}

	if searcher.maxActive > capLimit {
		t.Fatalf("concurrency cap violated: max active %d > cap %d", searcher.maxActive, capLimit)
	}
	if searcher.calls != 4 {
		t.Fatalf("expected 4 calls, got %d", searcher.calls)
	}
}

func TestScenarioExecutor_SingleflightDeduplication(t *testing.T) {
	exec := NewScenarioExecutor(4)

	var searchCalls int32
	inFlight := make(chan struct{})
	release := make(chan struct{})

	searcher := &mockLegSearcher{
		searchFn: func(ctx context.Context, intent *FlightSearchIntent) ([]FlightResult, error) {
			if atomic.AddInt32(&searchCalls, 1) == 1 {
				close(inFlight)
			}
			<-release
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
		Scenarios:        []ScenarioCandidate{{ID: "s1", OutboundIntent: intent, ReturnIntent: intent}},
		UniqueFlightLegs: []FlightSearchIntent{intent},
	}
	set2 := &ExpandedScenarioSet{
		Scenarios:        []ScenarioCandidate{{ID: "s2", OutboundIntent: intent, ReturnIntent: intent}},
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

	// Wait until caller 1 is actively inside searcher.Search, then launch caller 2.
	select {
	case <-inFlight:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for first caller to enter searcher.Search")
	}

	go func() {
		defer wg.Done()
		resp2, err2 = exec.ExecuteScenarioSearch(context.Background(), set2, searcher, nil)
	}()

	// Give caller 2 a moment to coalesce onto singleflight, then release.
	time.Sleep(30 * time.Millisecond)
	close(release)
	wg.Wait()

	if err1 != nil || err2 != nil {
		t.Fatalf("unexpected error: %v / %v", err1, err2)
	}
	if resp1.Status != "completed" || resp2.Status != "completed" {
		t.Fatalf("expected both completed, got %s / %s", resp1.Status, resp2.Status)
	}
	if gotCalls := atomic.LoadInt32(&searchCalls); gotCalls != 1 {
		t.Fatalf("expected singleflight to coalesce into 1 call, got %d", gotCalls)
	}
}

func TestScenarioExecutor_SingleflightLeaderCancelDoesNotFailWaiter(t *testing.T) {
	exec := NewScenarioExecutor(4)

	inFlight := make(chan struct{})
	release := make(chan struct{})

	searcher := &mockLegSearcher{
		searchFn: func(ctx context.Context, intent *FlightSearchIntent) ([]FlightResult, error) {
			select {
			case <-inFlight:
			default:
				close(inFlight)
			}
			select {
			case <-release:
				return []FlightResult{{ID: "offer-survived", Price: 275}}, nil
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		},
	}

	intent := FlightSearchIntent{
		Origin:        "AUS",
		Destination:   "SEA",
		DepartureDate: "2027-02-09",
		CabinClass:    "Economy",
		Passengers:    1,
	}
	set := &ExpandedScenarioSet{
		Scenarios:        []ScenarioCandidate{{ID: "s1", OutboundIntent: intent}},
		UniqueFlightLegs: []FlightSearchIntent{intent},
	}

	leaderCtx, cancelLeader := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	wg.Add(2)

	var waiterResp *ScenarioSearchResponse
	var waiterErr error

	// Leader starts first.
	go func() {
		defer wg.Done()
		_, _ = exec.ExecuteScenarioSearch(leaderCtx, set, searcher, nil)
	}()

	select {
	case <-inFlight:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for leader to enter searcher.Search")
	}

	// Waiter coalesces onto the same leg.
	go func() {
		defer wg.Done()
		waiterResp, waiterErr = exec.ExecuteScenarioSearch(context.Background(), set, searcher, nil)
	}()

	time.Sleep(30 * time.Millisecond)
	// Leader disconnects! Waiter's upstream call must NOT be aborted.
	cancelLeader()
	time.Sleep(20 * time.Millisecond)
	close(release)
	wg.Wait()

	if waiterErr != nil {
		t.Fatalf("expected waiter to succeed after leader canceled, got err: %v", waiterErr)
	}
	if waiterResp == nil || waiterResp.Status != "completed" {
		t.Fatalf("expected waiter status=completed, got %+v", waiterResp)
	}
}

func TestScenarioExecutor_SingleflightBudgetExhaustedLeaderDoesNotPoisonWaiter(t *testing.T) {
	exec := NewScenarioExecutor(4)

	searcher := &mockLegSearcher{
		searchFn: func(ctx context.Context, intent *FlightSearchIntent) ([]FlightResult, error) {
			return []FlightResult{{ID: "offer-fresh", Price: 220}}, nil
		},
	}

	intent := FlightSearchIntent{
		Origin:        "AUS",
		Destination:   "SEA",
		DepartureDate: "2027-02-09",
		CabinClass:    "Economy",
		Passengers:    1,
	}
	set := &ExpandedScenarioSet{
		Scenarios:        []ScenarioCandidate{{ID: "s1", OutboundIntent: intent}},
		UniqueFlightLegs: []FlightSearchIntent{intent},
	}

	// Exhausted budget (0 calls remaining).
	exhausted := NewScenarioBudget(1, 35*time.Second, 15*time.Second)
	exhausted.TryAcquire()

	fresh := NewScenarioBudget(4, 35*time.Second, 15*time.Second)

	respExhausted, err := exec.ExecuteScenarioSearch(context.Background(), set, searcher, exhausted)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(respExhausted.LegResults) == 0 || respExhausted.LegResults[0].ErrorCode != "budget_exhausted" {
		t.Fatalf("expected exhausted caller to get budget_exhausted, got %+v", respExhausted.LegResults)
	}

	respFresh, err := exec.ExecuteScenarioSearch(context.Background(), set, searcher, fresh)
	if err != nil {
		t.Fatalf("unexpected error for fresh caller: %v", err)
	}
	if respFresh.Status != "completed" {
		t.Fatalf("expected fresh caller to succeed, got status=%s legs=%+v", respFresh.Status, respFresh.LegResults)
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

	// Pre-populate one leg into Valkey using ScenarioLegResultCacheKey.
	cachedLeg := expanded.UniqueFlightLegs[0]
	cachedKey := ScenarioLegResultCacheKey(&cachedLeg)
	if cachedKey == "" {
		t.Skip("ScenarioLegResultCacheKey disabled (Option B: single cache layer in FlightSearcher)")
	}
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

	// 4 legs total, 1 was cached, so only 3 should spend budget.
	if budget.CallsMade() != 3 {
		t.Fatalf("expected 3 calls made (1 skipped due to cache), got %d", budget.CallsMade())
	}

	expectedLegKey := LegCacheKeyForIntent(&cachedLeg)
	var foundCached bool
	for _, legRes := range resp.LegResults {
		if legRes.LegKey == expectedLegKey {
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

func TestScenarioExecutor_BudgetExhaustionPruningAndPriority(t *testing.T) {
	expanded := makeTestExpandedScenarioSet() // 2 scenarios, 4 unique legs in scenario-pair order
	// Concurrency 1 makes dispatch order strictly deterministic for this priority assertion.
	exec := NewScenarioExecutor(1)

	// Budget limited to 2 calls: should complete scenario_1 (outbound + return) and prune scenario_2.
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

	if budgetExhaustedCount != 2 {
		t.Fatalf("expected 2 legs to have ErrorCode=budget_exhausted, got %d", budgetExhaustedCount)
	}
	if okCount != 2 {
		t.Fatalf("expected exactly 2 successful legs, got %d", okCount)
	}

	// Deterministic priority: scenario_1 should be complete, scenario_2 failed.
	if resp.Scenarios[0].Status != "complete" {
		t.Fatalf("expected scenario_1 to be complete under priority pruning, got %s", resp.Scenarios[0].Status)
	}
	if resp.Scenarios[1].Status != "failed" {
		t.Fatalf("expected scenario_2 to be failed under priority pruning, got %s", resp.Scenarios[1].Status)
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

func TestScenarioExecutor_UnauthorizedFailsFast(t *testing.T) {
	expanded := makeTestExpandedScenarioSet()
	exec := NewScenarioExecutor(2)

	searcher := &mockLegSearcher{
		searchFn: func(ctx context.Context, intent *FlightSearchIntent) ([]FlightResult, error) {
			return nil, fmt.Errorf("%w: token expired", ErrSearcherUnauthorized)
		},
	}

	_, err := exec.ExecuteScenarioSearch(context.Background(), expanded, searcher, nil)
	if err == nil || !errors.Is(err, ErrSearcherUnauthorized) {
		t.Fatalf("expected ErrSearcherUnauthorized to fail fast, got: %v", err)
	}
}

func TestScenarioExecutor_OneWayAndEmptyScenarios(t *testing.T) {
	exec := NewScenarioExecutor(2)
	searcher := &mockLegSearcher{}

	// Empty scenarios should preserve "expanded" status rather than "failed".
	emptyResp, err := exec.ExecuteScenarioSearch(context.Background(), &ExpandedScenarioSet{}, searcher, nil)
	if err != nil {
		t.Fatalf("unexpected error on empty set: %v", err)
	}
	if emptyResp.Status != "expanded" {
		t.Fatalf("expected status=expanded for 0 scenarios, got %q", emptyResp.Status)
	}

	// One-way scenario (empty ReturnIntent) should mark complete when outbound succeeds.
	out := FlightSearchIntent{
		Origin:        "AUS",
		Destination:   "SEA",
		DepartureDate: "2027-02-09",
		CabinClass:    "Economy",
		Passengers:    1,
	}
	oneWaySet := &ExpandedScenarioSet{
		Scenarios:        []ScenarioCandidate{{ID: "ow_1", OutboundIntent: out}},
		UniqueFlightLegs: []FlightSearchIntent{out},
	}
	owResp, err := exec.ExecuteScenarioSearch(context.Background(), oneWaySet, searcher, nil)
	if err != nil {
		t.Fatalf("unexpected error on one-way set: %v", err)
	}
	if owResp.Status != "completed" || owResp.Scenarios[0].Status != "complete" {
		t.Fatalf("expected one-way scenario complete, got overall=%s cand=%s", owResp.Status, owResp.Scenarios[0].Status)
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
