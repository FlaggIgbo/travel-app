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
