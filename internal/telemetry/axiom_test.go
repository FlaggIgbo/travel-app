package telemetry

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
)

type roundTripperFunc func(*http.Request) (*http.Response, error)

func (f roundTripperFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func TestClientDisabledWithoutToken(t *testing.T) {
	c := NewClient(Config{Token: "", Dataset: "travel-app"})
	if c.Enabled() {
		t.Fatal("expected client to be disabled without token")
	}
	c.Emit("info", "test.event", map[string]any{"k": "v"})
	c.Close()
}

func TestClientIngestsBatchedEvents(t *testing.T) {
	var (
		mu       sync.Mutex
		gotPath  string
		gotAuth  string
		gotBatch []map[string]any
	)

	hc := &http.Client{
		Transport: roundTripperFunc(func(req *http.Request) (*http.Response, error) {
			var batch []map[string]any
			if err := json.NewDecoder(req.Body).Decode(&batch); err != nil {
				t.Errorf("decode batch: %v", err)
			}
			mu.Lock()
			gotPath = req.URL.Path
			gotAuth = req.Header.Get("Authorization")
			gotBatch = append(gotBatch, batch...)
			mu.Unlock()

			rec := httptest.NewRecorder()
			rec.WriteHeader(http.StatusOK)
			_, _ = rec.WriteString(`{"ingested":1}`)
			return rec.Result(), nil
		}),
	}

	c := NewClient(Config{
		Token:         "xaat-test-token",
		Dataset:       "travel-app-test",
		BaseURL:       "https://api.axiom.test/",
		Env:           "test",
		BatchSize:     10,
		FlushInterval: time.Hour,
		HTTPClient:    hc,
	})

	c.Emit("error", "flightclaw.failed", map[string]any{"origin": "NYC", "destination": "ORD"})
	c.Close()

	mu.Lock()
	defer mu.Unlock()
	if gotPath != "/v1/datasets/travel-app-test/ingest" {
		t.Fatalf("unexpected ingest path: %q", gotPath)
	}
	if gotAuth != "Bearer xaat-test-token" {
		t.Fatalf("unexpected Authorization header: %q", gotAuth)
	}
	if len(gotBatch) != 1 {
		t.Fatalf("expected 1 ingested event, got %d", len(gotBatch))
	}
	ev := gotBatch[0]
	if ev["event"] != "flightclaw.failed" || ev["level"] != "error" || ev["env"] != "test" || ev["origin"] != "NYC" {
		t.Fatalf("unexpected event payload: %+v", ev)
	}
	if _, ok := ev["_time"].(string); !ok {
		t.Fatalf("expected RFC3339 _time field, got %+v", ev["_time"])
	}
}

func TestGinMiddlewareLogsAPIRoutesAndErrors(t *testing.T) {
	gin.SetMode(gin.TestMode)

	var (
		mu       sync.Mutex
		gotBatch []map[string]any
	)
	hc := &http.Client{
		Transport: roundTripperFunc(func(req *http.Request) (*http.Response, error) {
			var batch []map[string]any
			_ = json.NewDecoder(req.Body).Decode(&batch)
			mu.Lock()
			gotBatch = append(gotBatch, batch...)
			mu.Unlock()
			rec := httptest.NewRecorder()
			rec.WriteHeader(http.StatusOK)
			return rec.Result(), nil
		}),
	}

	c := NewClient(Config{
		Token:         "xaat-test",
		Dataset:       "travel-app",
		BaseURL:       "https://api.axiom.test",
		FlushInterval: time.Hour,
		HTTPClient:    hc,
	})

	r := gin.New()
	r.Use(c.GinMiddleware())
	r.GET("/healthz", func(ctx *gin.Context) {
		ctx.Header("Cache-Control", "no-store")
		ctx.JSON(http.StatusOK, gin.H{"status": "ok"})
	})
	r.GET("/api/ping", func(ctx *gin.Context) { ctx.JSON(http.StatusOK, gin.H{"ok": true}) })
	r.GET("/assets/app.js", func(ctx *gin.Context) { ctx.String(http.StatusOK, "js") })
	r.GET("/api/boom", func(ctx *gin.Context) { ctx.JSON(http.StatusInternalServerError, gin.H{"error": "boom"}) })

	for _, path := range []string{"/healthz", "/api/ping", "/assets/app.js", "/api/boom"} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, path, nil)
		r.ServeHTTP(rec, req)
	}
	c.Close()

	mu.Lock()
	defer mu.Unlock()
	if len(gotBatch) != 2 {
		t.Fatalf("expected 2 events (/api/ping and /api/boom, skipping /healthz and static 200), got %d: %+v", len(gotBatch), gotBatch)
	}
	var sawBoomError bool
	for _, ev := range gotBatch {
		if p, _ := ev["path"].(string); strings.HasSuffix(p, "/api/boom") && ev["level"] == "error" {
			sawBoomError = true
		}
	}
	if !sawBoomError {
		t.Fatalf("expected /api/boom to be logged at level=error, got %+v", gotBatch)
	}
}

func TestRecordFatalFlushesSynchronously(t *testing.T) {
	var (
		mu       sync.Mutex
		gotBatch []map[string]any
	)
	hc := &http.Client{
		Transport: roundTripperFunc(func(req *http.Request) (*http.Response, error) {
			var batch []map[string]any
			if err := json.NewDecoder(req.Body).Decode(&batch); err != nil {
				t.Errorf("decode batch: %v", err)
			}
			mu.Lock()
			gotBatch = append(gotBatch, batch...)
			mu.Unlock()
			rec := httptest.NewRecorder()
			rec.WriteHeader(http.StatusOK)
			return rec.Result(), nil
		}),
	}

	c := NewClient(Config{
		Token:         "xaat-test",
		Dataset:       "travel-app",
		BaseURL:       "https://api.axiom.test",
		Env:           "production",
		FlushInterval: time.Hour,
		HTTPClient:    hc,
	})

	c.recordFatal("Could not connect to database: connection refused")

	mu.Lock()
	defer mu.Unlock()
	if len(gotBatch) != 1 {
		t.Fatalf("expected 1 fatal event flushed synchronously, got %d", len(gotBatch))
	}
	ev := gotBatch[0]
	if ev["level"] != "fatal" || ev["event"] != "process.fatal" || ev["env"] != "production" {
		t.Fatalf("unexpected fatal event: %+v", ev)
	}
	if msg, _ := ev["message"].(string); !strings.Contains(msg, "Could not connect to database") {
		t.Fatalf("unexpected fatal message: %q", msg)
	}
}

func TestIngestEndpoint(t *testing.T) {
	if got := ingestEndpoint("https://us-east-1.aws.edge.axiom.co/", "travel-app-logs"); got != "https://us-east-1.aws.edge.axiom.co/v1/ingest/travel-app-logs" {
		t.Fatalf("unexpected edge endpoint: %q", got)
	}
	if got := ingestEndpoint("https://api.axiom.co", "travel-app"); got != "https://api.axiom.co/v1/datasets/travel-app/ingest" {
		t.Fatalf("unexpected legacy endpoint: %q", got)
	}
}
