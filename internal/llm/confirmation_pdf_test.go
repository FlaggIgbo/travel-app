package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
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

func TestOllamaProviderConfirmationParsing(t *testing.T) {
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

	p := NewOllamaProvider(srv.Client())
	res, err := p.Execute(context.Background(), GatewayRequest{
		SystemPrompt: confirmationSystemPrompt,
		Prompt:       "Flight JFK to LAX confirmation XYZ789",
		Schema:       confirmationSchema,
	})
	if err != nil {
		t.Fatalf("OllamaProvider.Execute failed: %v", err)
	}
	if p.Model() != "gemma4:31b" || capturedModel != "gemma4:31b" {
		t.Fatalf("expected gemma4:31b model, got model=%q captured=%q", p.Model(), capturedModel)
	}
	if capturedAuth != "Bearer test-key" {
		t.Fatalf("expected Bearer auth header, got %q", capturedAuth)
	}
	var parsed ParsedConfirmation
	if err := json.Unmarshal([]byte(stripJSONFences(res.Content)), &parsed); err != nil {
		t.Fatalf("decode parsed result: %v", err)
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

// buildMinimalTestPDF generates a tiny valid single-page PDF containing the given text.
func buildMinimalTestPDF(text string) []byte {
	stream := fmt.Sprintf("BT /F1 12 Tf 72 720 Td (%s) Tj ET\n", text)
	objs := []string{
		"1 0 obj\n<< /Type /Catalog /Pages 2 0 R >>\nendobj\n",
		"2 0 obj\n<< /Type /Pages /Kids [3 0 R] /Count 1 >>\nendobj\n",
		"3 0 obj\n<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents 4 0 R /Resources << /Font << /F1 5 0 R >> >> >>\nendobj\n",
		fmt.Sprintf("4 0 obj\n<< /Length %d >>\nstream\n%sendstream\nendobj\n", len(stream), stream),
		"5 0 obj\n<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>\nendobj\n",
	}

	var buf bytes.Buffer
	buf.WriteString("%PDF-1.4\n")
	offsets := make([]int, len(objs)+1)
	for i, obj := range objs {
		offsets[i+1] = buf.Len()
		buf.WriteString(obj)
	}
	xrefOffset := buf.Len()
	fmt.Fprintf(&buf, "xref\n0 %d\n0000000000 65535 f \n", len(objs)+1)
	for i := 1; i <= len(objs); i++ {
		fmt.Fprintf(&buf, "%010d 00000 n \n", offsets[i])
	}
	fmt.Fprintf(&buf, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objs)+1, xrefOffset)
	return buf.Bytes()
}

func TestParseConfirmationPDFProductionFallsBackToOllamaCloudBeforeRegex(t *testing.T) {
	geminiCalls := 0
	geminiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		geminiCalls++
		http.Error(w, `{"error":{"message":"service unavailable"}}`, http.StatusServiceUnavailable)
	}))
	defer geminiSrv.Close()

	ollamaCalls := 0
	var capturedAuth string
	ollamaSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ollamaCalls++
		capturedAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"message":{"content":"{\"type\":\"flight\",\"confirmationCode\":\"FALLBK\",\"carrier\":\"Delta\",\"origin\":\"JFK\",\"destination\":\"LAX\"}"}}`))
	}))
	defer ollamaSrv.Close()

	origGeminiBase := geminiAPIBaseURL
	geminiAPIBaseURL = geminiSrv.URL
	t.Cleanup(func() { geminiAPIBaseURL = origGeminiBase })

	t.Setenv("ENV", "production")
	t.Setenv("GEMINI_API_KEY", "test-gemini-key")
	t.Setenv("OLLAMA_API_KEY", "test-ollama-cloud-key")
	t.Setenv("OLLAMA_BASE_URL", ollamaSrv.URL)
	t.Setenv("OLLAMA_MODEL", "")

	pdfBytes := buildMinimalTestPDF("Confirmation code: ABC123 Flight AA 100 (JFK - ORD)")
	parsed, err := ParseConfirmationPDF(context.Background(), pdfBytes, "confirmation.pdf")
	if err != nil {
		t.Fatalf("ParseConfirmationPDF failed: %v", err)
	}
	if geminiCalls != 3 {
		t.Fatalf("expected 3 Gemini attempts (1 initial + 2 retries on temporary 503 error), got %d", geminiCalls)
	}
	if ollamaCalls != 1 {
		t.Fatalf("expected 1 Ollama Cloud fallback attempt, got %d", ollamaCalls)
	}
	if capturedAuth != "Bearer test-ollama-cloud-key" {
		t.Fatalf("expected Bearer auth header on Ollama fallback, got %q", capturedAuth)
	}
	if parsed.ParserEngine != "ollama-gemma4:31b" {
		t.Fatalf("expected parser engine ollama-gemma4:31b, got %q", parsed.ParserEngine)
	}
	if parsed.ConfirmationCode != "FALLBK" || parsed.Origin != "JFK" || parsed.Destination != "LAX" {
		t.Fatalf("unexpected parsed result: %+v", parsed)
	}
}

func TestParseConfirmationPDFProductionSkipsLocalOllamaWhenKeyUnset(t *testing.T) {
	ollamaCalls := 0
	ollamaSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ollamaCalls++
		http.Error(w, "should not be called", http.StatusInternalServerError)
	}))
	defer ollamaSrv.Close()

	t.Setenv("ENV", "production")
	t.Setenv("GEMINI_API_KEY", "")
	t.Setenv("OLLAMA_API_KEY", "")
	t.Setenv("OLLAMA_BASE_URL", ollamaSrv.URL)

	pdfBytes := buildMinimalTestPDF("Confirmation code: ABC123 Flight AA 100 (JFK - ORD)")
	parsed, err := ParseConfirmationPDF(context.Background(), pdfBytes, "confirmation.pdf")
	if err != nil {
		t.Fatalf("ParseConfirmationPDF failed: %v", err)
	}
	if ollamaCalls != 0 {
		t.Fatalf("expected 0 Ollama calls in production without OLLAMA_API_KEY, got %d", ollamaCalls)
	}
	if parsed.ParserEngine != "builtin-pdf-parser" {
		t.Fatalf("expected builtin-pdf-parser fallback, got %q", parsed.ParserEngine)
	}
	if parsed.ConfirmationCode != "ABC123" || parsed.Origin != "JFK" || parsed.Destination != "ORD" {
		t.Fatalf("unexpected regex fallback result: %+v", parsed)
	}
}
