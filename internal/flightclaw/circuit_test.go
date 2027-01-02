package flightclaw

import (
	"testing"
	"time"
)

func TestCircuitBreaker_OpensAfterThresholdAndRecovers(t *testing.T) {
	now := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	cb := NewCircuitBreaker(3, 30*time.Second)
	cb.now = func() time.Time { return now }

	// Initially closed and allowing requests.
	if !cb.Allow() {
		t.Fatal("expected initial Allow() to be true")
	}

	// Per-user 401/4xx failures must not trip the global circuit.
	for i := 0; i < 5; i++ {
		cb.RecordFailure(false)
	}
	if cb.State() != CircuitClosed || !cb.Allow() {
		t.Fatal("per-user failures should not open the circuit")
	}

	// Two upstream timeouts should still keep the circuit closed.
	cb.RecordFailure(true)
	cb.RecordFailure(true)
	if cb.State() != CircuitClosed || !cb.Allow() {
		t.Fatal("expected circuit to remain closed below threshold")
	}

	// Third consecutive upstream timeout opens the circuit.
	cb.RecordFailure(true)
	if cb.State() != CircuitOpen {
		t.Fatalf("expected CircuitOpen, got %v", cb.State())
	}
	if cb.Allow() {
		t.Fatal("expected Allow() to be false while circuit is open")
	}

	// Advance past cooldown -> half-open allows one probe, blocks a second concurrent caller.
	now = now.Add(31 * time.Second)
	if !cb.Allow() {
		t.Fatal("expected one probe request to be allowed after cooldown")
	}
	if cb.State() != CircuitHalfOpen {
		t.Fatalf("expected CircuitHalfOpen during probe, got %v", cb.State())
	}
	if cb.Allow() {
		t.Fatal("expected second concurrent caller to be blocked while probe is in flight")
	}

	// Probe succeeds -> circuit closes again.
	cb.RecordSuccess()
	if cb.State() != CircuitClosed || !cb.Allow() {
		t.Fatal("expected circuit to close after successful probe")
	}
}
