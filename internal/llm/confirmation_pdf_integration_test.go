package llm

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"travel-app/internal/storage"
)

// TestParseConfirmationPDFIntegration fetches a real confirmation PDF from MinIO (local)
// or private Cloudflare R2 (Render lower environments) and parses it via the configured
// environment LLM (Ollama lfm3 locally, Ollama Cloud gemma4 on Render previews, or Gemini in prod).
//
// Gated by CONFIRMATION_TEST_KEY (e.g. CONFIRMATION_TEST_KEY=testing/lga-ord-confirmation.pdf)
// so standard unit tests stay offline and fast.
func TestParseConfirmationPDFIntegration(t *testing.T) {
	key := strings.TrimSpace(os.Getenv("CONFIRMATION_TEST_KEY"))
	if key == "" {
		t.Skip("CONFIRMATION_TEST_KEY not set; skipping R2/MinIO + LLM confirmation PDF integration test")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	cfg := storage.ConfigFromEnv(filepath.Join("..", ".."))
	store := storage.NewClient(cfg)

	pdfBytes, contentType, err := store.GetObject(ctx, key)
	if err != nil {
		t.Fatalf("failed to fetch %q from %s (%s): %v", key, store.Provider(), store.Bucket(), err)
	}
	if len(pdfBytes) == 0 {
		t.Fatalf("fetched empty object for %q", key)
	}

	parsed, err := ParseConfirmationPDF(ctx, pdfBytes, filepath.Base(key))
	if err != nil {
		t.Fatalf("ParseConfirmationPDF failed: %v", err)
	}
	if parsed == nil {
		t.Fatal("ParseConfirmationPDF returned nil")
	}

	// Log only non-PII metadata
	t.Logf("provider=%s contentType=%s engine=%s type=%s route=%s->%s",
		store.Provider(), contentType, parsed.ParserEngine, parsed.Type, parsed.Origin, parsed.Destination)

	if parsed.Type != "flight" {
		t.Fatalf("expected type=flight, got %q", parsed.Type)
	}
	if parsed.Origin != "LGA" || parsed.Destination != "ORD" {
		t.Fatalf("expected route LGA->ORD, got %s->%s", parsed.Origin, parsed.Destination)
	}
	if !strings.EqualFold(strings.TrimSpace(os.Getenv("ENV")), "production") {
		if !strings.HasPrefix(parsed.ParserEngine, "ollama-") {
			t.Fatalf("expected Ollama parser engine in non-production, got %q", parsed.ParserEngine)
		}
	}
}
