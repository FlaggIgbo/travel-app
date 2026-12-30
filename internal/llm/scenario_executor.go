package llm

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"travel-app/internal/telemetry"

	"golang.org/x/sync/singleflight"
)

const (
	// FlightClawLegCacheKeyPrefix matches ADR-0013 and internal/api/flightclaw.go.
	// Note: internal/api/flightclaw.go stores raw []flightclaw.FlightOffer under this prefix.
	FlightClawLegCacheKeyPrefix = "flightclaw_leg:"
	// DefaultLegCacheTTL is 5 minutes (ADR-0013).
	DefaultLegCacheTTL = 5 * time.Minute

	defaultScenarioConcurrencyCap = 3
	defaultScenarioCallBudget     = 6
	defaultScenarioTimeCap        = 35 * time.Second
	defaultScenarioPerLegTimeout  = 15 * time.Second
)

var (
	// ErrScenarioBudgetExhausted indicates the scenario flight search call budget was reached.
	ErrScenarioBudgetExhausted = errors.New("scenario call budget exhausted")
)

type searchBudgetContextKey struct{}

// WithSearchBudget attaches a shared per-prompt ScenarioBudget to ctx so downstream
// FlightSearcher implementations (e.g., FlightClaw constituent fan-out) share the same
// hard call budget and deadline instead of creating a separate nested budget per leg.
func WithSearchBudget(ctx context.Context, budget *ScenarioBudget) context.Context {
	if budget == nil {
		return ctx
	}
	return context.WithValue(ctx, searchBudgetContextKey{}, budget)
}

// SearchBudgetFromContext retrieves the shared ScenarioBudget from ctx, if present.
func SearchBudgetFromContext(ctx context.Context) *ScenarioBudget {
	if ctx == nil {
		return nil
	}
	b, _ := ctx.Value(searchBudgetContextKey{}).(*ScenarioBudget)
	return b
}

// BudgetAwareFlightSearcher is an optional interface implemented by FlightSearcher
// backends that consume the shared *ScenarioBudget from ctx directly on real upstream
// misses (avoiding double-charging or wasting budget on provider-layer cache hits).
type BudgetAwareFlightSearcher interface {
	FlightSearcher
	ManagesSearchBudget() bool
}

// FlightLegCacheKey returns the deterministic 5-minute Valkey cache key for a raw FlightClaw leg (ADR-0013).
func FlightLegCacheKey(orig, dest, depDate, retDate, cabin string, adults int, directOnly bool) string {
	raw := fmt.Sprintf("%s|%s|%s|%s|%s|%d|%v",
		strings.ToUpper(strings.TrimSpace(orig)),
		strings.ToUpper(strings.TrimSpace(dest)),
		strings.TrimSpace(depDate),
		strings.TrimSpace(retDate),
		strings.ToLower(strings.TrimSpace(cabin)),
		adults,
		directOnly,
	)
	sum := sha256.Sum256([]byte(raw))
	return FlightClawLegCacheKeyPrefix + hex.EncodeToString(sum[:12])
}

// LegCacheKeyForIntent computes the canonical leg identity key for a FlightSearchIntent.
func LegCacheKeyForIntent(intent *FlightSearchIntent) string {
	if intent == nil {
		return ""
	}
	return FlightLegCacheKey(
		intent.Origin,
		intent.Destination,
		intent.DepartureDate,
		intent.ReturnDate,
		intent.CabinClass,
		intent.Passengers,
		intent.DirectOnly,
	)
}

// ScenarioLegResultCacheKey returns the Valkey cache key used by ScenarioExecutor to store
// and retrieve enriched []FlightResult values.
func ScenarioLegResultCacheKey(intent *FlightSearchIntent) string {
	key := LegCacheKeyForIntent(intent)
	if key == "" {
		return ""
	}
	return "scenario_leg_result:" + strings.TrimPrefix(key, FlightClawLegCacheKeyPrefix)
}

// ScenarioBudget enforces a thread-safe call budget and time cap for a flight or scenario search.
type ScenarioBudget struct {
	mu            sync.Mutex
	maxCalls      int
	usedCalls     int
	perLegTimeout time.Duration
	deadline      time.Time
}

// NewScenarioBudget creates a new ScenarioBudget.
func NewScenarioBudget(maxCalls int, timeCap, perLegTimeout time.Duration) *ScenarioBudget {
	if maxCalls <= 0 {
		maxCalls = defaultScenarioCallBudget
		if env := os.Getenv("FLIGHTCLAW_SCENARIO_BUDGET"); env != "" {
			if n, err := strconv.Atoi(env); err == nil && n > 0 {
				maxCalls = n
			}
		}
	}
	if timeCap <= 0 {
		timeCap = defaultScenarioTimeCap
		if env := os.Getenv("FLIGHTCLAW_TIME_CAP_SECS"); env != "" {
			if s, err := strconv.Atoi(env); err == nil && s > 0 {
				timeCap = time.Duration(s) * time.Second
			}
		}
	}
	if perLegTimeout <= 0 {
		perLegTimeout = defaultScenarioPerLegTimeout
		if env := os.Getenv("FLIGHTCLAW_PER_LEG_TIMEOUT_SECS"); env != "" {
			if s, err := strconv.Atoi(env); err == nil && s > 0 {
				perLegTimeout = time.Duration(s) * time.Second
			}
		}
	}
	if perLegTimeout > timeCap {
		perLegTimeout = timeCap
	}
	return &ScenarioBudget{
		maxCalls:      maxCalls,
		perLegTimeout: perLegTimeout,
		deadline:      time.Now().Add(timeCap),
	}
}

// TryAcquire attempts to claim 1 upstream call from the budget, safe for concurrent goroutines.
func (b *ScenarioBudget) TryAcquire() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.usedCalls >= b.maxCalls {
		return false
	}
	b.usedCalls++
	return true
}

// CallsMade returns the number of calls acquired so far.
func (b *ScenarioBudget) CallsMade() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.usedCalls
}

// Remaining returns how many calls are left (never negative).
func (b *ScenarioBudget) Remaining() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return max(0, b.maxCalls-b.usedCalls)
}

// TimeLeft returns the remaining duration before the overall deadline.
func (b *ScenarioBudget) TimeLeft() time.Duration {
	b.mu.Lock()
	defer b.mu.Unlock()
	return time.Until(b.deadline)
}

// PerLegTimeout returns the configured timeout for a single leg.
func (b *ScenarioBudget) PerLegTimeout() time.Duration {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.perLegTimeout
}

// EffectiveLegTimeout returns the bounded timeout for a single leg, clamped to the
// remaining overall prompt deadline (and 0 if the deadline has already expired).
func (b *ScenarioBudget) EffectiveLegTimeout() time.Duration {
	remaining := time.Until(b.deadline)
	if remaining <= 0 {
		return 0
	}
	return min(b.perLegTimeout, remaining)
}

// ScenarioExecutor coordinates bounded concurrency, singleflight deduplication,
// short-term Valkey caching, and budget tracking across unique scenario flight legs.
type ScenarioExecutor struct {
	concurrencyCap int
	sf             singleflight.Group
}

// DefaultScenarioExecutor is the shared executor used across scenario requests.
var DefaultScenarioExecutor = NewScenarioExecutor(defaultScenarioConcurrencyCap)

// NewScenarioExecutor initializes a ScenarioExecutor with the given concurrency limit.
func NewScenarioExecutor(concurrencyCap int) *ScenarioExecutor {
	if concurrencyCap <= 0 {
		concurrencyCap = defaultScenarioConcurrencyCap
	}
	return &ScenarioExecutor{
		concurrencyCap: concurrencyCap,
	}
}

// dispatchLegsBounded executes uniqueLegs concurrently with at most concurrencyCap
// workers running simultaneously, preserving deterministic dispatch order.
func dispatchLegsBounded(
	ctx context.Context,
	uniqueLegs []FlightSearchIntent,
	concurrencyCap int,
	runLeg func(ctx context.Context, intent FlightSearchIntent, legKey string) (*ScenarioLegResult, error),
) (map[string]*ScenarioLegResult, error) {
	var (
		wg       sync.WaitGroup
		mu       sync.Mutex
		firstErr error
	)

	scenarioLegResultMap := make(map[string]*ScenarioLegResult)
	if len(uniqueLegs) == 0 || ctx == nil {
		return scenarioLegResultMap, nil
	}

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}

	internalConcurrencyCap := concurrencyCap
	if internalConcurrencyCap <= 0 {
		internalConcurrencyCap = 1
	}

	jobs := make(chan FlightSearchIntent, len(uniqueLegs))
	for _, leg := range uniqueLegs {
		jobs <- leg // join the line in priority order
	}
	close(jobs) // nobody else is coming

	for i := 0; i < internalConcurrencyCap; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for leg := range jobs {
				if ctx.Err() != nil {
					return
				}

				legKey := LegCacheKeyForIntent(&leg)
				res, err := runLeg(ctx, leg, legKey) // outside the lock, so searches overlap

				mu.Lock()
				if ctx.Err() != nil {
					mu.Unlock()
					return
				}
				if err != nil {
					telemetry.Log("error", "runLeg func() error", map[string]any{
						"error": err.Error(),
					})
					if firstErr == nil {
						firstErr = err
						cancel()
					}
					mu.Unlock()
					return
				}
				if res == nil {
					res = &ScenarioLegResult{Status: "failed", LegKey: legKey, Intent: leg}
				}
				scenarioLegResultMap[legKey] = res
				mu.Unlock()
			}
		}()
	}
	wg.Wait()

	if firstErr != nil {
		return nil, firstErr
	}

	if err := ctx.Err(); err != nil { // parent was canceled
		return nil, err
	}
	return scenarioLegResultMap, nil
}

// ExecuteScenarioSearch executes UniqueFlightLegs in parallel (bounded by concurrency cap),
// deduplicating in-flight calls via singleflight, skipping cached legs without spending budget,
// and preserving partial results if any leg fails.
func (e *ScenarioExecutor) ExecuteScenarioSearch(
	ctx context.Context,
	expanded *ExpandedScenarioSet,
	searcher FlightSearcher,
	budget *ScenarioBudget,
) (*ScenarioSearchResponse, error) {
	if expanded == nil {
		return nil, errors.New("expanded scenario set is nil")
	}

	if budget == nil {
		budget = NewScenarioBudget(0, 0, 0)
	}

	kv := kvStoreFromContext(ctx)
	uniqueLegs := expanded.UniqueFlightLegs

	legResultsMap, err := dispatchLegsBounded(ctx, uniqueLegs, e.concurrencyCap, func(legCtx context.Context, intent FlightSearchIntent, legKey string) (*ScenarioLegResult, error) {
		res, legErr := e.executeSingleLeg(legCtx, intent, legKey, searcher, kv, budget)
		if legErr != nil {
			if errors.Is(legErr, ErrCacheUnavailable) || errors.Is(legErr, ErrSearcherUnauthorized) {
				return nil, legErr
			}
		}
		if res == nil {
			res = &ScenarioLegResult{
				LegKey:    legKey,
				Intent:    intent,
				Status:    "failed",
				ErrorCode: "upstream_error",
				Error:     "unknown leg failure",
			}
		}
		return res, nil
	})
	if err != nil {
		if errors.Is(err, ErrCacheUnavailable) || errors.Is(err, ErrSearcherUnauthorized) {
			return nil, err
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, err
	}

	// Step 2: Assemble ordered LegResults matching UniqueFlightLegs.
	orderedLegResults := make([]ScenarioLegResult, 0, len(uniqueLegs))
	for _, leg := range uniqueLegs {
		key := LegCacheKeyForIntent(&leg)
		if res, ok := legResultsMap[key]; ok && res != nil {
			resCopy := *res
			if len(res.Flights) > 0 {
				resCopy.Flights = append([]FlightResult(nil), res.Flights...)
			}
			orderedLegResults = append(orderedLegResults, resCopy)
		} else {
			orderedLegResults = append(orderedLegResults, ScenarioLegResult{
				LegKey:    key,
				Intent:    leg,
				Status:    "failed",
				ErrorCode: "upstream_error",
				Error:     "leg execution skipped",
			})
		}
	}

	// Step 3: Populate candidate scenarios with cloned flight slices and evaluate status.
	completedCount := 0
	partialCount := 0

	updatedCandidates := make([]ScenarioCandidate, len(expanded.Scenarios))
	for i, cand := range expanded.Scenarios {
		outKey := LegCacheKeyForIntent(&cand.OutboundIntent)
		isOneWay := strings.TrimSpace(cand.ReturnIntent.Origin) == "" || strings.TrimSpace(cand.ReturnIntent.Destination) == ""
		retKey := ""
		if !isOneWay {
			retKey = LegCacheKeyForIntent(&cand.ReturnIntent)
		}

		outRes := legResultsMap[outKey]
		var retRes *ScenarioLegResult
		if !isOneWay {
			retRes = legResultsMap[retKey]
		}

		c := cand
		if outRes != nil && len(outRes.Flights) > 0 {
			c.OutboundFlights = append([]FlightResult(nil), outRes.Flights...)
		} else if outRes != nil && outRes.Error != "" {
			c.OutboundError = outRes.Error
		}

		if !isOneWay {
			if retRes != nil && len(retRes.Flights) > 0 {
				c.ReturnFlights = append([]FlightResult(nil), retRes.Flights...)
			} else if retRes != nil && retRes.Error != "" {
				c.ReturnError = retRes.Error
			}
		}

		hasOut := len(c.OutboundFlights) > 0
		hasRet := isOneWay || len(c.ReturnFlights) > 0

		if hasOut && hasRet {
			c.Status = "complete"
			completedCount++
		} else if hasOut || (!isOneWay && len(c.ReturnFlights) > 0) {
			c.Status = "partial"
			partialCount++
		} else {
			c.Status = "failed"
		}
		updatedCandidates[i] = c
	}

	overallStatus := "expanded"
	if len(updatedCandidates) > 0 {
		switch {
		case completedCount == len(updatedCandidates):
			overallStatus = "completed"
		case completedCount > 0 || partialCount > 0:
			overallStatus = "partial"
		default:
			overallStatus = "failed"
		}
	}

	expandedCopy := *expanded
	expandedCopy.Scenarios = updatedCandidates

	return &ScenarioSearchResponse{
		Status:              overallStatus,
		LegResults:          orderedLegResults,
		ExpandedScenarioSet: expandedCopy,
	}, nil
}

func (e *ScenarioExecutor) executeSingleLeg(
	ctx context.Context,
	intent FlightSearchIntent,
	legKey string,
	searcher FlightSearcher,
	kv KVStore,
	budget *ScenarioBudget,
) (*ScenarioLegResult, error) {
	cacheKey := ScenarioLegResultCacheKey(&intent)

	// 1. Check Valkey cache first (fail closed on KV errors per ADR-0013).
	if kv != nil && cacheKey != "" {
		cached, err := kv.GetValue(cacheKey)
		if err != nil {
			return nil, fmt.Errorf("%w: leg cache read failed: %v", ErrCacheUnavailable, err)
		}
		if cached != "" {
			var flights []FlightResult
			if jsonErr := json.Unmarshal([]byte(cached), &flights); jsonErr == nil && len(flights) > 0 {
				telemetry.Log("info", "scenario.leg_cache_hit", map[string]any{
					"origin":       intent.Origin,
					"destination":  intent.Destination,
					"flight_count": len(flights),
				})
				return &ScenarioLegResult{
					LegKey:  legKey,
					Intent:  intent,
					Flights: flights,
					Status:  "ok",
					Cached:  true,
				}, nil
			}
		}
	}

	// If no searcher was provided (e.g. FlightClaw not connected), return structured error.
	if searcher == nil {
		return &ScenarioLegResult{
			LegKey:    legKey,
			Intent:    intent,
			Status:    "failed",
			ErrorCode: "upstream_error",
			Error:     "FlightClaw is not connected",
		}, nil
	}

	// 2. Coalesce in-flight queries and execute upstream search.
	return e.executeLegWithCoalescing(ctx, intent, legKey, cacheKey, searcher, kv, budget)
}

// executeLegWithCoalescing shares ONE airline API call when two callers ask for the same
// flight at the same time (via singleflight), without letting Caller A's bad state break Caller B.
func (e *ScenarioExecutor) executeLegWithCoalescing(
	ctx context.Context,
	intent FlightSearchIntent,
	legKey string,
	cacheKey string,
	searcher FlightSearcher,
	kv KVStore,
	budget *ScenarioBudget,
) (*ScenarioLegResult, error) {
	// 1. If this caller is already canceled, return early without entering singleflight.
	if ctx.Err() != nil {
		return &ScenarioLegResult{
			LegKey:    legKey,
			Intent:    intent,
			Status:    "failed",
			ErrorCode: "timeout",
			Error:     "search timed out for leg",
		}, nil
	}

	// 2. If this caller's time or call budget is already exhausted, return early so they
	//    never poison the shared singleflight key for other callers with a fresh budget.
	if budget != nil {
		if budget.TimeLeft() <= 0 || budget.EffectiveLegTimeout() <= 0 {
			return &ScenarioLegResult{
				LegKey:    legKey,
				Intent:    intent,
				Status:    "failed",
				ErrorCode: "timeout",
				Error:     "prompt time cap reached before leg could be searched",
			}, nil
		}
		if budget.Remaining() <= 0 {
			telemetry.Log("warn", "scenario.budget_exhausted", map[string]any{
				"origin":      intent.Origin,
				"destination": intent.Destination,
				"calls_made":  budget.CallsMade(),
			})
			return &ScenarioLegResult{
				LegKey:    legKey,
				Intent:    intent,
				Status:    "failed",
				ErrorCode: "budget_exhausted",
				Error:     "FlightClaw call budget limit reached for this scenario search",
			}, nil
		}
	}

	// Detach the upstream search from this caller's cancellation so if the leader
	// disconnects, any coalesced waiters still receive the completed result.
	upstreamCtx := context.WithoutCancel(ctx)
	resCh := e.sf.DoChan(legKey, func() (any, error) {
		return e.runUpstreamLegSearch(upstreamCtx, intent, legKey, cacheKey, searcher, kv, budget)
	})

	// Listen to BOTH the shared singleflight result and this caller's own cancellation.
	select {
	case <-ctx.Done():
		return &ScenarioLegResult{
			LegKey:    legKey,
			Intent:    intent,
			Status:    "failed",
			ErrorCode: "timeout",
			Error:     "search timed out for leg",
		}, nil
	case sfRes := <-resCh:
		if sfRes.Err != nil {
			return nil, sfRes.Err
		}
		legRes, ok := sfRes.Val.(*ScenarioLegResult)
		if !ok || legRes == nil {
			return &ScenarioLegResult{
				LegKey:    legKey,
				Intent:    intent,
				Status:    "failed",
				ErrorCode: "upstream_error",
				Error:     "unexpected singleflight result",
			}, nil
		}
		return legRes, nil
	}
}

// runUpstreamLegSearch executes a single upstream FlightSearcher.Search call with bounded timeout,
// shared budget wiring, structured error classification, and best-effort Valkey caching.
func (e *ScenarioExecutor) runUpstreamLegSearch(
	upstreamCtx context.Context,
	intent FlightSearchIntent,
	legKey string,
	cacheKey string,
	searcher FlightSearcher,
	kv KVStore,
	budget *ScenarioBudget,
) (*ScenarioLegResult, error) {
	// Double-check Valkey cache (fail closed on KV errors per ADR-0013).
	if kv != nil && cacheKey != "" {
		cached, err := kv.GetValue(cacheKey)
		if err != nil {
			return nil, fmt.Errorf("%w: leg cache read failed: %v", ErrCacheUnavailable, err)
		}
		if cached != "" {
			var flights []FlightResult
			if jsonErr := json.Unmarshal([]byte(cached), &flights); jsonErr == nil && len(flights) > 0 {
				return &ScenarioLegResult{
					LegKey:  legKey,
					Intent:  intent,
					Flights: flights,
					Status:  "ok",
					Cached:  true,
				}, nil
			}
		}
	}

	perLeg := defaultScenarioPerLegTimeout
	if budget != nil {
		if budget.TimeLeft() <= 0 {
			return &ScenarioLegResult{
				LegKey:    legKey,
				Intent:    intent,
				Status:    "failed",
				ErrorCode: "timeout",
				Error:     "prompt time cap reached before leg could be searched",
			}, nil
		}
		perLeg = budget.EffectiveLegTimeout()
		if perLeg <= 0 {
			return &ScenarioLegResult{
				LegKey:    legKey,
				Intent:    intent,
				Status:    "failed",
				ErrorCode: "timeout",
				Error:     "prompt time cap reached before leg could be searched",
			}, nil
		}
	}

	budgetAware, isBudgetAware := searcher.(BudgetAwareFlightSearcher)
	managesOwnBudget := isBudgetAware && budgetAware.ManagesSearchBudget()

	if budget != nil && !managesOwnBudget {
		if !budget.TryAcquire() {
			telemetry.Log("warn", "scenario.budget_exhausted", map[string]any{
				"origin":      intent.Origin,
				"destination": intent.Destination,
				"calls_made":  budget.CallsMade(),
			})
			return &ScenarioLegResult{
				LegKey:    legKey,
				Intent:    intent,
				Status:    "failed",
				ErrorCode: "budget_exhausted",
				Error:     "FlightClaw call budget limit reached for this scenario search",
			}, nil
		}
	}

	legCtx, cancel := context.WithTimeout(upstreamCtx, perLeg)
	defer cancel()
	if budget != nil {
		legCtx = WithSearchBudget(legCtx, budget)
	}

	flights, searchErr := searcher.Search(legCtx, &intent)
	if searchErr != nil {
		if errors.Is(searchErr, ErrCacheUnavailable) || errors.Is(searchErr, ErrSearcherUnauthorized) {
			return nil, searchErr
		}
		if errors.Is(searchErr, ErrScenarioBudgetExhausted) {
			telemetry.Log("warn", "scenario.budget_exhausted", map[string]any{
				"origin":      intent.Origin,
				"destination": intent.Destination,
				"calls_made":  budget.CallsMade(),
			})
			return &ScenarioLegResult{
				LegKey:    legKey,
				Intent:    intent,
				Status:    "failed",
				ErrorCode: "budget_exhausted",
				Error:     "FlightClaw call budget limit reached for this scenario search",
			}, nil
		}

		isTimeout := errors.Is(searchErr, context.DeadlineExceeded) ||
			errors.Is(searchErr, context.Canceled) ||
			legCtx.Err() != nil

		if isTimeout {
			return &ScenarioLegResult{
				LegKey:    legKey,
				Intent:    intent,
				Status:    "failed",
				ErrorCode: "timeout",
				Error:     "search timed out for leg",
			}, nil
		}

		return &ScenarioLegResult{
			LegKey:    legKey,
			Intent:    intent,
			Status:    "failed",
			ErrorCode: "upstream_error",
			Error:     searchErr.Error(),
		}, nil
	}

	if len(flights) == 0 {
		return &ScenarioLegResult{
			LegKey:    legKey,
			Intent:    intent,
			Status:    "failed",
			ErrorCode: "no_fares",
			Error:     "no flights found for this leg",
		}, nil
	}

	// Best-effort cache write in Valkey with failure telemetry (ADR-0013).
	if kv != nil && cacheKey != "" {
		if raw, err := json.Marshal(flights); err == nil {
			if setErr := kv.SetValue(cacheKey, string(raw), DefaultLegCacheTTL); setErr != nil {
				telemetry.Log("warn", "valkey.scenario_leg_set_failed", map[string]any{
					"origin":      intent.Origin,
					"destination": intent.Destination,
					"error":       setErr.Error(),
				})
			}
		}
	}

	return &ScenarioLegResult{
		LegKey:  legKey,
		Intent:  intent,
		Flights: flights,
		Status:  "ok",
	}, nil
}
