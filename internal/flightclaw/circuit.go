package flightclaw

import (
	"sync"
	"time"
)

// CircuitState represents the current state of an upstream circuit breaker.
type CircuitState int

const (
	CircuitClosed CircuitState = iota
	CircuitOpen
	CircuitHalfOpen
)

// TODO(@FlaggIgbo): [System Design: Circuit Breaker for Upstream MCP Timeouts]
//
// When https://mcp.flightclaw.com/mcp starts timing out (e.g. 8s
// context.DeadlineExceeded) or returning 5xx errors, continuing to send
// fan-out searches wastes user latency and piles load onto a struggling
// upstream.
//
// Design and implement a thread-safe CircuitBreaker with three states:
//   - Closed:   requests are allowed. Consecutive upstream failures increment
//               a counter; reaching `failureThreshold` opens the circuit.
//   - Open:     requests are rejected immediately (Allow returns false) for
//               `openCooldown`, after which one probe request is allowed.
//   - HalfOpen: a single probe request is in flight; success closes the
//               circuit and resets failures, failure re-opens it.
//
// Example:
//   Input:  failureThreshold = 3, openCooldown = 30s
//           3 consecutive upstream timeouts -> Allow() returns false
//           after 30s -> Allow() returns true once (HalfOpen probe)
//           probe succeeds -> Allow() returns true for all callers (Closed)
//
// Questions to decide:
//   - Should a per-user 401 (ErrUnauthorized) count toward opening the global
//     circuit, or only timeouts / 5xx errors?
//   - In HalfOpen, how do you prevent a thundering herd of concurrent requests
//     from all probing at the exact moment `openCooldown` expires?
//   - When the circuit is Open, should search callers fall back to cached
//     results / KAYAK links, or return a 503 error?
type CircuitBreaker struct {
	mu               sync.Mutex
	state            CircuitState
	failures         int
	failureThreshold int
	openCooldown     time.Duration
	openedAt         time.Time
	now              func() time.Time
}

// NewCircuitBreaker creates a CircuitBreaker that opens after `failureThreshold`
// consecutive upstream failures and stays open for `openCooldown`.
func NewCircuitBreaker(failureThreshold int, openCooldown time.Duration) *CircuitBreaker {
	if failureThreshold <= 0 {
		failureThreshold = 3
	}
	if openCooldown <= 0 {
		openCooldown = 30 * time.Second
	}
	return &CircuitBreaker{
		state:            CircuitClosed,
		failureThreshold: failureThreshold,
		openCooldown:     openCooldown,
		now:              time.Now,
	}
}

// Allow reports whether a request should be sent to FlightClaw right now.
func (cb *CircuitBreaker) Allow() bool {
	// Placeholder: always allows requests until implemented.
	return true
}

// RecordSuccess marks an upstream call as succeeded and resets failure state.
func (cb *CircuitBreaker) RecordSuccess() {
	// Placeholder: no-op until implemented.
}

// RecordFailure marks an upstream call as failed.
// `countsTowardCircuit` is true for timeouts / 5xx, false for per-user 4xx.
func (cb *CircuitBreaker) RecordFailure(countsTowardCircuit bool) {
	// Placeholder: no-op until implemented.
}

// State returns the current CircuitState (for metrics and testing).
func (cb *CircuitBreaker) State() CircuitState {
	cb.mu.Lock()
	defer cb.mu.Unlock()
	return cb.state
}
