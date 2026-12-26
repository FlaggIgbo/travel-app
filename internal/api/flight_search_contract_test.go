package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"travel-app/internal/llm"
)

type stubLLMProvider struct {
	handler func() (*llm.ProviderResult, error)
}

func (s *stubLLMProvider) Name() string       { return "stub" }
func (s *stubLLMProvider) EngineName() string { return "stub" }
func (s *stubLLMProvider) Model() string      { return "stub-v1" }
func (s *stubLLMProvider) Execute(ctx context.Context, req llm.GatewayRequest) (*llm.ProviderResult, error) {
	return s.handler()
}

func TestLLMFlightSearchContract_HTTPStatusCodes(t *testing.T) {
	gin.SetMode(gin.TestMode)
	futureDate := time.Now().AddDate(0, 2, 0).Format("2006-01-02")

	a := &API{}
	router := gin.New()
	router.POST("/api/llm/flights/search", a.LLMFlightSearch)

	t.Run("422 on unrecognized destination city or airport", func(t *testing.T) {
		body, _ := json.Marshal(llm.LLMSearchRequest{
			Origin:        "JFK",
			Destination:   "NARNIA",
			DepartureDate: futureDate,
			TripType:      "oneway",
		})
		req := httptest.NewRequest(http.MethodPost, "/api/llm/flights/search", bytes.NewBuffer(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)

		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("expected 422, got %d: %s", w.Code, w.Body.String())
		}
		var payload llm.IntentValidationError
		if err := json.Unmarshal(w.Body.Bytes(), &payload); err != nil {
			t.Fatalf("failed to decode 422 payload: %v", err)
		}
		if payload.InvalidFields["destination"] == "" || payload.ClarificationQuestion == "" {
			t.Fatalf("expected invalid destination and clarificationQuestion, got %+v", payload)
		}
	})

	t.Run("422 on missing departure date", func(t *testing.T) {
		body, _ := json.Marshal(llm.LLMSearchRequest{
			Origin:      "JFK",
			Destination: "LHR",
		})
		req := httptest.NewRequest(http.MethodPost, "/api/llm/flights/search", bytes.NewBuffer(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)

		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("expected 422, got %d: %s", w.Code, w.Body.String())
		}
	})

	t.Run("503 with Retry-After when LLM gateway is unavailable for prompt-only search", func(t *testing.T) {
		origGw := llm.DefaultGateway()
		t.Cleanup(func() { llm.SetDefaultGateway(origGw) })
		llm.SetDefaultGateway(llm.NewGateway(
			llm.WithProviders(&stubLLMProvider{
				handler: func() (*llm.ProviderResult, error) {
					return nil, errors.New("upstream 503")
				},
			}),
			llm.WithRetryBackoff(1*time.Millisecond),
		))

		body, _ := json.Marshal(llm.LLMSearchRequest{
			Prompt: "Fly from NYC to London next Friday",
		})
		req := httptest.NewRequest(http.MethodPost, "/api/llm/flights/search", bytes.NewBuffer(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)

		if w.Code != http.StatusServiceUnavailable {
			t.Fatalf("expected 503, got %d: %s", w.Code, w.Body.String())
		}
		if w.Header().Get("Retry-After") != "5" {
			t.Fatalf("expected Retry-After: 5, got %q", w.Header().Get("Retry-After"))
		}
	})

	t.Run("502 when LLM returns malformed structured output", func(t *testing.T) {
		origGw := llm.DefaultGateway()
		t.Cleanup(func() { llm.SetDefaultGateway(origGw) })
		llm.SetDefaultGateway(llm.NewGateway(
			llm.WithProviders(&stubLLMProvider{
				handler: func() (*llm.ProviderResult, error) {
					return &llm.ProviderResult{
						Content: `{"origin":"NYC","destination":"LON","departureDate":"2027-01-15","cabinClass":"Economy","tripType":"oneway","maxPrice":"bad"}`,
					}, nil
				},
			}),
			llm.WithRetryBackoff(1*time.Millisecond),
		))

		body, _ := json.Marshal(llm.LLMSearchRequest{
			Prompt: "Fly from NYC to London on Jan 15",
		})
		req := httptest.NewRequest(http.MethodPost, "/api/llm/flights/search", bytes.NewBuffer(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)

		if w.Code != http.StatusBadGateway {
			t.Fatalf("expected 502, got %d: %s", w.Code, w.Body.String())
		}
	})

	t.Run("200 for valid structured search even when LLM gateway is down", func(t *testing.T) {
		origGw := llm.DefaultGateway()
		t.Cleanup(func() { llm.SetDefaultGateway(origGw) })
		llm.SetDefaultGateway(llm.NewGateway(llm.WithProviders()))

		body, _ := json.Marshal(llm.LLMSearchRequest{
			Origin:        "JFK",
			Destination:   "LHR",
			DepartureDate: futureDate,
			TripType:      "oneway",
		})
		req := httptest.NewRequest(http.MethodPost, "/api/llm/flights/search", bytes.NewBuffer(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)

		if w.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
		}
	})

	t.Run("SSE stream returns 422 before flushing headers on invalid input", func(t *testing.T) {
		body, _ := json.Marshal(llm.LLMSearchRequest{
			Origin:        "JFK",
			Destination:   "NARNIA",
			DepartureDate: futureDate,
			TripType:      "oneway",
		})
		req := httptest.NewRequest(http.MethodPost, "/api/llm/flights/search", bytes.NewBuffer(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "text/event-stream")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)

		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("expected 422 before SSE stream starts, got %d: %s", w.Code, w.Body.String())
		}
		if strings.Contains(w.Header().Get("Content-Type"), "text/event-stream") {
			t.Fatalf("expected JSON error content-type on 422, got %q", w.Header().Get("Content-Type"))
		}
	})

	t.Run("SSE stream emits typed intent, stage, results, explanation, and done events", func(t *testing.T) {
		origGw := llm.DefaultGateway()
		t.Cleanup(func() { llm.SetDefaultGateway(origGw) })
		llm.SetDefaultGateway(llm.NewGateway(llm.WithProviders()))

		body, _ := json.Marshal(llm.LLMSearchRequest{
			Origin:        "JFK",
			Destination:   "LHR",
			DepartureDate: futureDate,
			TripType:      "oneway",
		})
		req := httptest.NewRequest(http.MethodPost, "/api/llm/flights/search", bytes.NewBuffer(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "text/event-stream")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)

		if w.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
		}
		if !strings.Contains(w.Header().Get("Content-Type"), "text/event-stream") {
			t.Fatalf("expected text/event-stream content-type, got %q", w.Header().Get("Content-Type"))
		}
		if w.Header().Get("X-Accel-Buffering") != "no" {
			t.Fatalf("expected X-Accel-Buffering: no, got %q", w.Header().Get("X-Accel-Buffering"))
		}
		raw := w.Body.String()
		for _, wantEvent := range []string{"event: intent\n", "event: stage\n", "event: results\n", "event: explanation\n", "event: done\n"} {
			if !strings.Contains(raw, wantEvent) {
				t.Fatalf("expected SSE body to contain %q, got:\n%s", wantEvent, raw)
			}
		}
	})
}
