package session

import (
	"testing"
	"time"

	"travel-app/internal/session/testvalkey"
)

func TestValkeyStore(t *testing.T) {
	url, stop := testvalkey.Start(t)
	defer stop()

	store, err := NewValkeyStore(url)
	if err != nil {
		t.Fatalf("NewValkeyStore failed: %v", err)
	}
	defer store.Close()

	sid, err := store.Create("usr-123", time.Hour)
	if err != nil {
		t.Fatalf("Create failed: %v", err)
	}
	if sid == "" {
		t.Fatal("expected non-empty session ID")
	}

	uid, err := store.GetUserID(sid)
	if err != nil {
		t.Fatalf("GetUserID failed: %v", err)
	}
	if uid != "usr-123" {
		t.Fatalf("expected usr-123, got %q", uid)
	}

	if err := store.Delete(sid); err != nil {
		t.Fatalf("Delete failed: %v", err)
	}

	uid, err = store.GetUserID(sid)
	if err != nil {
		t.Fatalf("GetUserID after delete failed: %v", err)
	}
	if uid != "" {
		t.Fatalf("expected empty userID after delete, got %q", uid)
	}

	// Deleting a missing key should succeed cleanly
	if err := store.Delete("nonexistent-session-id"); err != nil {
		t.Fatalf("Delete missing key failed: %v", err)
	}
}

func TestValkeyIncrementWindowAtomicAndExpiry(t *testing.T) {
	setupStore := func(t *testing.T) (*ValkeyStore, func()) {
		t.Helper()
		url, stop := testvalkey.Start(t)
		store, err := NewValkeyStore(url)
		if err != nil {
			stop()
			t.Fatalf("NewValkeyStore failed: %v", err)
		}
		return store, func() {
			store.Close()
			stop()
		}
	}

	store, cleanup := setupStore(t)
	defer cleanup()

	if _, _, err := store.IncrementWindow("", time.Minute); err == nil {
		t.Fatal("expected error for empty key")
	}
	if _, _, err := store.IncrementWindow("   ", time.Minute); err == nil {
		t.Fatal("expected error for blank key")
	}
	if _, _, err := store.IncrementWindow("rate:invalid-window", 0); err == nil {
		t.Fatal("expected error for zero window")
	}
	if _, _, err := store.IncrementWindow("rate:invalid-window", -time.Second); err == nil {
		t.Fatal("expected error for negative window")
	}

	const window = 400 * time.Millisecond
	const key = "rate:expiry-test"

	count, remaining, err := store.IncrementWindow(key, window)
	if err != nil {
		t.Fatalf("IncrementWindow failed: %v", err)
	}
	if count != 1 {
		t.Fatalf("expected count 1, got %d", count)
	}
	if remaining <= 0 || remaining > window {
		t.Fatalf("expected remaining in (0, %s], got %s", window, remaining)
	}
	firstRemaining := remaining

	time.Sleep(80 * time.Millisecond)
	for i := int64(2); i <= 5; i++ {
		count, remaining, err = store.IncrementWindow(key, window)
		if err != nil {
			t.Fatalf("IncrementWindow %d failed: %v", i, err)
		}
		if count != i {
			t.Fatalf("expected count %d, got %d", i, count)
		}
		if remaining >= firstRemaining {
			t.Fatalf("retries must not extend window: first remaining %s, retry %d remaining %s", firstRemaining, i, remaining)
		}
	}

	// Wait past the original window (not a window restarted by the retries).
	time.Sleep(400 * time.Millisecond)
	count, remaining, err = store.IncrementWindow(key, window)
	if err != nil {
		t.Fatalf("IncrementWindow after expiry failed: %v", err)
	}
	if count != 1 {
		t.Fatalf("expected fresh count 1 after expiry, got %d", count)
	}
	if remaining <= window/2 {
		t.Fatalf("expected fresh window remaining near %s, got %s", window, remaining)
	}
}

func TestValkeyIncrementWindowConcurrent(t *testing.T) {
	url, stop := testvalkey.Start(t)
	defer stop()
	store, err := NewValkeyStore(url)
	if err != nil {
		t.Fatalf("NewValkeyStore failed: %v", err)
	}
	defer store.Close()

	const (
		workers = 64
		key     = "rate:concurrent-test"
		window  = time.Minute
	)

	type result struct {
		count      int64
		retryAfter time.Duration
		err        error
	}
	results := make(chan result, workers)
	start := make(chan struct{})
	for i := 0; i < workers; i++ {
		go func() {
			<-start
			count, retryAfter, err := store.IncrementWindow(key, window)
			results <- result{count: count, retryAfter: retryAfter, err: err}
		}()
	}
	close(start)

	seen := make(map[int64]bool, workers)
	for i := 0; i < workers; i++ {
		res := <-results
		if res.err != nil {
			t.Fatalf("concurrent IncrementWindow failed: %v", res.err)
		}
		if res.count < 1 || res.count > workers {
			t.Fatalf("count %d out of expected range 1..%d", res.count, workers)
		}
		if seen[res.count] {
			t.Fatalf("duplicate count %d returned under concurrency", res.count)
		}
		seen[res.count] = true
		if res.retryAfter <= 0 || res.retryAfter > window {
			t.Fatalf("unexpected remaining duration %s", res.retryAfter)
		}
	}
	for want := int64(1); want <= workers; want++ {
		if !seen[want] {
			t.Fatalf("missing count %d from concurrent increments", want)
		}
	}

	finalCount, _, err := store.IncrementWindow(key, window)
	if err != nil {
		t.Fatalf("final IncrementWindow failed: %v", err)
	}
	if finalCount != workers+1 {
		t.Fatalf("expected final count %d, got %d", workers+1, finalCount)
	}
}

func TestNormalizeValkeyURL(t *testing.T) {
	cases := []struct {
		in      string
		want    string
		wantErr bool
	}{
		{"", "", true},
		{"   ", "", true},
		{"127.0.0.1:6379", "valkey://127.0.0.1:6379", false},
		{"valkey://127.0.0.1:6379", "valkey://127.0.0.1:6379", false},
		{"rediss://default:secret@valkey.example.com:6379", "rediss://default:secret@valkey.example.com:6379", false},
		{"valkeys://default:secret@valkey.example.com:6379", "valkeys://default:secret@valkey.example.com:6379", false},
	}
	for _, tc := range cases {
		got, err := normalizeValkeyURL(tc.in)
		if tc.wantErr {
			if err == nil {
				t.Errorf("normalizeValkeyURL(%q): expected error, got %q", tc.in, got)
			}
			continue
		}
		if err != nil {
			t.Errorf("normalizeValkeyURL(%q): unexpected error: %v", tc.in, err)
			continue
		}
		if got != tc.want {
			t.Errorf("normalizeValkeyURL(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
