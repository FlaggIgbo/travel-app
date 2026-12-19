package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"travel-app/internal/telemetry"
)

func TestClientTelemetryForwardsToAxiom(t *testing.T) {
	gin.SetMode(gin.TestMode)

	var (
		mu       sync.Mutex
		gotBatch []map[string]any
	)
	hc := &http.Client{
		Transport: handlerRoundTripper{
			handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var batch []map[string]any
				_ = json.NewDecoder(r.Body).Decode(&batch)
				mu.Lock()
				gotBatch = append(gotBatch, batch...)
				mu.Unlock()
				w.WriteHeader(http.StatusOK)
			}),
		},
	}

	tc := telemetry.NewClient(telemetry.Config{
		Token:         "xaat-test",
		Dataset:       "travel-app",
		BaseURL:       "https://api.axiom.test",
		Env:           "test",
		FlushInterval: time.Hour,
		HTTPClient:    hc,
	})
	telemetry.SetDefault(tc)
	defer func() {
		tc.Close()
		telemetry.SetDefault(nil)
	}()

	router := gin.New()
	apiHandler := &API{}
	router.POST("/api/telemetry", apiHandler.ClientTelemetry)

	body := `{"level":"error","event":"client.flight_search_failed","message":"HTTP error 500","url":"https://trip.sarl/"}`
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/telemetry", bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusNoContent {
		t.Fatalf("expected 204, got %d", rec.Code)
	}
	tc.Close()

	mu.Lock()
	defer mu.Unlock()
	if len(gotBatch) != 1 {
		t.Fatalf("expected 1 client event in Axiom, got %d", len(gotBatch))
	}
	ev := gotBatch[0]
	if ev["event"] != "client.flight_search_failed" || ev["level"] != "error" || ev["source"] != "browser" || ev["message"] != "HTTP error 500" {
		t.Fatalf("unexpected client event: %+v", ev)
	}
}
