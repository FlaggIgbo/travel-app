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

	"golang.org/x/sync/errgroup"
	"golang.org/x/sync/singleflight"
	"travel-app/internal/telemetry"
)

const (
	// FlightClawLegCacheKeyPrefix matches ADR-0013 and internal/api/flightclaw.go
	FlightClawLegCacheKeyPrefix = "flightclaw_leg:"
	// DefaultLegCacheTTL is 5 minutes (ADR-0013)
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

// FlightLegCacheKey returns the deterministic 5-minute Valkey cache key for a flight leg (ADR-0013).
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

// LegCacheKeyForIntent computes the cache key for a FlightSearchIntent.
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

// ScenarioBudget enforces a thread-safe call budget and time cap for a scenario search.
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

// TryAcquire attempts to claim 1 upstream call from the budget.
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

// Remaining returns how many calls are left.
func (b *ScenarioBudget) Remaining() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	rem := b.maxCalls - b.usedCalls
	if rem < 0 {
		return 0
	}
	return rem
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

	// Step 1: Pre-check cache for each unique leg. If KV store fails with an error, fail closed (503).
	uniqueLegs := expanded.UniqueFlightLegs
	legResultsMap := make(map[string]*ScenarioLegResult, len(uniqueLegs))
	var mapMu sync.Mutex

	// We create a bounded semaphore channel.
	sem := make(chan struct{}, e.concurrencyCap)

	g, gCtx := errgroup.WithContext(ctx)

	for _, leg := range uniqueLegs {
		intent := leg
		legKey := LegCacheKeyForIntent(&intent)

		g.Go(func() error {
			// Acquire semaphore
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-gCtx.Done():
				return gCtx.Err()
			}

			res, err := e.executeSingleLeg(gCtx, intent, legKey, searcher, kv, budget)
			if err != nil {
				// If the error is ErrCacheUnavailable, fail closed immediately.
				if errors.Is(err, ErrCacheUnavailable) {
					return err
				}
				// Other errors are captured inside res (or synthesized if res is nil).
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

			mapMu.Lock()
			legResultsMap[legKey] = res
			mapMu.Unlock()
			return nil
		})
	}

	if err := g.Wait(); err != nil {
		if errors.Is(err, ErrCacheUnavailable) {
			return nil, err
		}
		// Any context cancel / deadline
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
	}

	// Step 2: Assemble ordered LegResults matching UniqueFlightLegs
	orderedLegResults := make([]ScenarioLegResult, 0, len(uniqueLegs))
	for _, leg := range uniqueLegs {
		key := LegCacheKeyForIntent(&leg)
		if res, ok := legResultsMap[key]; ok && res != nil {
			orderedLegResults = append(orderedLegResults, *res)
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

	// Step 3: Populate candidate scenarios with flight results and evaluate complete/partial status
	completedCount := 0
	partialCount := 0
	failedCount := 0

	updatedCandidates := make([]ScenarioCandidate, len(expanded.Scenarios))
	for i, cand := range expanded.Scenarios {
		outKey := LegCacheKeyForIntent(&cand.OutboundIntent)
		retKey := LegCacheKeyForIntent(&cand.ReturnIntent)

		outRes := legResultsMap[outKey]
		retRes := legResultsMap[retKey]

		c := cand
		if outRes != nil && len(outRes.Flights) > 0 {
			c.OutboundFlights = outRes.Flights
		} else if outRes != nil && outRes.Error != "" {
			c.OutboundError = outRes.Error
		}

		if retRes != nil && len(retRes.Flights) > 0 {
			c.ReturnFlights = retRes.Flights
		} else if retRes != nil && retRes.Error != "" {
			c.ReturnError = retRes.Error
		}

		hasOut := len(c.OutboundFlights) > 0
		hasRet := len(c.ReturnFlights) > 0

		if hasOut && hasRet {
			c.Status = "complete"
			completedCount++
		} else if hasOut || hasRet {
			c.Status = "partial"
			partialCount++
		} else {
			c.Status = "failed"
			failedCount++
		}
		updatedCandidates[i] = c
	}

	overallStatus := "completed"
	if completedCount == 0 && partialCount > 0 {
		overallStatus = "partial"
	} else if completedCount == 0 && partialCount == 0 {
		overallStatus = "failed"
	} else if completedCount < len(updatedCandidates) {
		overallStatus = "partial"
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
	// 1. Check Valkey cache first
	if kv != nil {
		cached, err := kv.GetValue(legKey)
		if err != nil {
			return nil, fmt.Errorf("%w: leg cache read failed: %v", ErrCacheUnavailable, err)
		}
		if cached != "" {
			var flights []FlightResult
			if jsonErr := json.Unmarshal([]byte(cached), &flights); jsonErr == nil && len(flights) > 0 {
				telemetry.Log("info", "scenario.leg_cache_hit", map[string]any{
					"origin":      intent.Origin,
					"destination": intent.Destination,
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

	// If no searcher was provided (e.g. FlightClaw not connected or test mode without searcher),
	// return empty fares with structured error.
	if searcher == nil {
		return &ScenarioLegResult{
			LegKey:    legKey,
			Intent:    intent,
			Status:    "failed",
			ErrorCode: "upstream_error",
			Error:     "FlightClaw is not connected",
		}, nil
	}

	// 2. Coalesce in-flight queries via singleflight using legKey
	ch := e.sf.DoChan(legKey, func() (any, error) {
		// Inside singleflight: double-check cache in case another flight just set it
		if kv != nil {
			if cached, err := kv.GetValue(legKey); err == nil && cached != "" {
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

		// Check time cap
		if budget != nil && budget.TimeLeft() <= 0 {
			return &ScenarioLegResult{
				LegKey:    legKey,
				Intent:    intent,
				Status:    "failed",
				ErrorCode: "timeout",
				Error:     "prompt time cap reached before leg could be searched",
			}, nil
		}

		// Try acquire call budget
		if budget != nil && !budget.TryAcquire() {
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

		// Bounded per-leg timeout
		perLeg := defaultScenarioPerLegTimeout
		if budget != nil {
			remTime := budget.TimeLeft()
			perLeg = budget.PerLegTimeout()
			if remTime < perLeg {
				perLeg = remTime
			}
		}

		legCtx, cancel := context.WithTimeout(ctx, perLeg)
		defer cancel()

		flights, searchErr := searcher.Search(legCtx, &intent)
		if searchErr != nil {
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

			if errors.Is(searchErr, ErrCacheUnavailable) {
				return nil, searchErr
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

		// Cache successful results in Valkey
		if kv != nil {
			if raw, err := json.Marshal(flights); err == nil {
				_ = kv.SetValue(legKey, string(raw), DefaultLegCacheTTL)
			}
		}

		return &ScenarioLegResult{
			LegKey:  legKey,
			Intent:  intent,
			Flights: flights,
			Status:  "ok",
		}, nil
	})

	select {
	case <-ctx.Done():
		return &ScenarioLegResult{
			LegKey:    legKey,
			Intent:    intent,
			Status:    "failed",
			ErrorCode: "timeout",
			Error:     ctx.Err().Error(),
		}, nil
	case sfRes := <-ch:
		if sfRes.Err != nil {
			return nil, sfRes.Err
		}
		if res, ok := sfRes.Val.(*ScenarioLegResult); ok {
			return res, nil
		}
		return nil, errors.New("invalid singleflight result type")
	}
}
