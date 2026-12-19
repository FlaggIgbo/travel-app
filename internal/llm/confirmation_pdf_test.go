package llm

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestParseConfirmationFromTextAirline(t *testing.T) {
	sample := `Alex Rivera <alex.rivera@example.com>
Your trip confirmation (JFK - ORD)
Confirmation code: ABC123
Monday, June 15, 2026
JFK
New York John F. Kennedy
9:30 AM
AA 100
ORD
Chicago O'Hare
11:25 AM
Seat: 14C
Class: Economy (Q)
Your purchase
Alex Rivera
Ticket #: 0010000000001
Total cost $249.50`

	parsed := parseConfirmationFromText(sample, "trip-confirmation.pdf")
	normalizeParsedConfirmation(parsed)

	if parsed.ConfirmationCode != "ABC123" {
		t.Fatalf("expected ABC123, got %q", parsed.ConfirmationCode)
	}
	if parsed.Carrier != "American Airlines" || parsed.VehicleNumber != "AA 100" {
		t.Fatalf("unexpected carrier/flight: %q / %q", parsed.Carrier, parsed.VehicleNumber)
	}
	if parsed.Origin != "JFK" || parsed.Destination != "ORD" {
		t.Fatalf("unexpected route: %s -> %s", parsed.Origin, parsed.Destination)
	}
	if parsed.DepartureTime != "2026-06-15 09:30" || parsed.ArrivalTime != "2026-06-15 11:25" {
		t.Fatalf("unexpected times: %q -> %q", parsed.DepartureTime, parsed.ArrivalTime)
	}
	if parsed.Seat != "14C" || parsed.CabinClass != "Economy" || parsed.BookingClass != "Q" {
		t.Fatalf("unexpected seat/cabin/class: %q / %q / %q", parsed.Seat, parsed.CabinClass, parsed.BookingClass)
	}
	if parsed.PassengerName != "Alex Rivera" {
		t.Fatalf("unexpected passenger: %q", parsed.PassengerName)
	}
	if parsed.Price != 249.50 {
		t.Fatalf("expected price 249.50, got %.2f", parsed.Price)
	}
	if parsed.Notes != "Ticket #: 0010000000001" {
		t.Fatalf("unexpected notes: %q", parsed.Notes)
	}
}

func TestParseConfirmationPDFEmptyRejected(t *testing.T) {
	if _, err := ParseConfirmationPDF(context.Background(), nil, "empty.pdf"); err == nil {
		t.Fatal("expected error for empty PDF payload")
	}
}

func TestResolveOllamaConfig(t *testing.T) {
	t.Setenv("OLLAMA_API_KEY", "")
	t.Setenv("OLLAMA_BASE_URL", "")
	t.Setenv("OLLAMA_MODEL", "")

	localCfg := resolveOllamaConfig()
	if localCfg.baseURL != "http://localhost:11434" || localCfg.model != "lfm3" || localCfg.apiKey != "" {
		t.Fatalf("unexpected local config: %+v", localCfg)
	}

	t.Setenv("OLLAMA_API_KEY", "test-ollama-key")
	cloudCfg := resolveOllamaConfig()
	if cloudCfg.baseURL != "https://ollama.com" || cloudCfg.model != "gemma4:31b" || cloudCfg.apiKey != "test-ollama-key" {
		t.Fatalf("unexpected cloud config: %+v", cloudCfg)
	}

	t.Setenv("OLLAMA_MODEL", "gemma4:12b")
	t.Setenv("OLLAMA_BASE_URL", "https://custom.ollama.example/")
	customCfg := resolveOllamaConfig()
	if customCfg.baseURL != "https://custom.ollama.example" || customCfg.model != "gemma4:12b" {
		t.Fatalf("unexpected custom config: %+v", customCfg)
	}
}

func TestParseWithOllamaText(t *testing.T) {
	var capturedAuth string
	var capturedModel string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/chat" {
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
		capturedAuth = r.Header.Get("Authorization")
		var req struct {
			Model string `json:"model"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Fatalf("decode request: %v", err)
		}
		capturedModel = req.Model
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"message":{"content":"{\"type\":\"flight\",\"confirmationCode\":\"XYZ789\",\"carrier\":\"Delta\",\"origin\":\"JFK\",\"destination\":\"LAX\"}"}}`))
	}))
	defer srv.Close()

	t.Setenv("OLLAMA_BASE_URL", srv.URL)
	t.Setenv("OLLAMA_API_KEY", "test-key")
	t.Setenv("OLLAMA_MODEL", "")

	parsed, model, err := parseWithOllamaText(context.Background(), "Flight JFK to LAX confirmation XYZ789")
	if err != nil {
		t.Fatalf("parseWithOllamaText failed: %v", err)
	}
	if model != "gemma4:31b" || capturedModel != "gemma4:31b" {
		t.Fatalf("expected gemma4:31b model, got model=%q captured=%q", model, capturedModel)
	}
	if capturedAuth != "Bearer test-key" {
		t.Fatalf("expected Bearer auth header, got %q", capturedAuth)
	}
	if parsed.ConfirmationCode != "XYZ789" || parsed.Origin != "JFK" || parsed.Destination != "LAX" {
		t.Fatalf("unexpected parsed result: %+v", parsed)
	}
}

func TestResolveGeminiModel(t *testing.T) {
	t.Setenv("GEMINI_MODEL", "")
	if got := resolveGeminiModel(); got != "gemini-3.5-flash-lite" {
		t.Fatalf("expected default gemini-3.5-flash-lite, got %q", got)
	}

	t.Setenv("GEMINI_MODEL", "gemini-3.5-flash")
	if got := resolveGeminiModel(); got != "gemini-3.5-flash" {
		t.Fatalf("expected override gemini-3.5-flash, got %q", got)
	}
}
