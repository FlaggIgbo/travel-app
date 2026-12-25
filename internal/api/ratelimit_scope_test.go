package api

import (
	"bytes"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"travel-app/internal/db"
)

func TestSearchRateLimit_VisitorAndUserScoping(t *testing.T) {
	gin.SetMode(gin.TestMode)

	store := newRecordingCounterStore()
	apiHandler := &API{
		Counters: store,
	}

	router := gin.New()
	router.POST("/api/llm/flights/search", apiHandler.RateLimitLLMSearch(), okDownstream)

	// 1. Unauthenticated visitor -> scoped by IP
	visitorReq := httptest.NewRequest(http.MethodPost, "/api/llm/flights/search", bytes.NewBufferString(`{"origin":"NYC"}`))
	visitorReq.RemoteAddr = "203.0.113.195:54321"
	rec1 := httptest.NewRecorder()
	router.ServeHTTP(rec1, visitorReq)
	if rec1.Code != http.StatusOK {
		t.Fatalf("expected 200 from visitor search, got %d", rec1.Code)
	}

	call1 := store.lastCall()
	if !strings.Contains(call1.key, ":ip:") {
		t.Fatalf("expected visitor search to be scoped by :ip:, got key %s", call1.key)
	}

	// 2. Authenticated user -> scoped by user ID
	authedRouter := gin.New()
	authedRouter.Use(func(c *gin.Context) {
		c.Set("user", &db.User{ID: "usr-signed-in-42"})
		c.Next()
	})
	authedRouter.POST("/api/llm/flights/search", apiHandler.RateLimitLLMSearch(), okDownstream)

	userReq := httptest.NewRequest(http.MethodPost, "/api/llm/flights/search", bytes.NewBufferString(`{"origin":"NYC"}`))
	userReq.RemoteAddr = "203.0.113.195:54321" // same IP as visitor!
	rec2 := httptest.NewRecorder()
	authedRouter.ServeHTTP(rec2, userReq)
	if rec2.Code != http.StatusOK {
		t.Fatalf("expected 200 from signed-in user search, got %d", rec2.Code)
	}

	call2 := store.lastCall()
	if !strings.Contains(call2.key, ":user:") {
		t.Fatalf("expected signed-in user search to be scoped by :user:, got key %s", call2.key)
	}
	if call1.key == call2.key {
		t.Fatalf("expected visitor and signed-in user to have distinct rate limit keys, got both %s", call1.key)
	}
}

func TestSearchRateLimit_VisitorsGetSmallerBudgetThanSignedInUsers(t *testing.T) {
	gin.SetMode(gin.TestMode)

	rule := rateLimitRules[rateLimitLLMSearch]
	anonLimit := rule.limitFor(false)
	userLimit := rule.limitFor(true)
	if anonLimit >= userLimit {
		t.Fatalf("expected anonymous search budget (%d) to be stricter than signed-in budget (%d)", anonLimit, userLimit)
	}

	anonStore := newRecordingCounterStore()
	anonRouter := gin.New()
	anonRouter.POST("/api/llm/flights/search", (&API{Counters: anonStore}).RateLimitLLMSearch(), okDownstream)

	userStore := newRecordingCounterStore()
	userRouter := gin.New()
	userRouter.Use(withUserID("usr-budget-1"))
	userRouter.POST("/api/llm/flights/search", (&API{Counters: userStore}).RateLimitLLMSearch(), okDownstream)

	search := func(r http.Handler, remoteAddr string) int {
		req := httptest.NewRequest(http.MethodPost, "/api/llm/flights/search", bytes.NewBufferString(`{"origin":"NYC"}`))
		req.RemoteAddr = remoteAddr
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		return rec.Code
	}

	// Anonymous visitors are stopped at the stricter visitor budget.
	for i := int64(0); i < anonLimit; i++ {
		if code := search(anonRouter, "198.51.100.77:1111"); code != http.StatusOK {
			t.Fatalf("anonymous request %d: expected 200, got %d", i+1, code)
		}
	}
	if code := search(anonRouter, "198.51.100.77:1111"); code != http.StatusTooManyRequests {
		t.Fatalf("expected anonymous request %d to be limited, got %d", anonLimit+1, code)
	}

	// The same signed-in user keeps their larger per-user allowance.
	for i := int64(0); i < userLimit; i++ {
		if code := search(userRouter, "198.51.100.77:1111"); code != http.StatusOK {
			t.Fatalf("signed-in request %d: expected 200, got %d", i+1, code)
		}
	}
	if code := search(userRouter, "198.51.100.77:1111"); code != http.StatusTooManyRequests {
		t.Fatalf("expected signed-in request %d to be limited, got %d", userLimit+1, code)
	}
}

func TestParseConfirmationPDF_DoesNotCacheInValkey(t *testing.T) {
	gin.SetMode(gin.TestMode)

	kv := newMockKVStore()
	apiHandler := &API{
		Sessions: kv,
		KV:       kv,
	}

	router := gin.New()
	router.Use(withUserID("user-pdf-test"))
	router.POST("/api/bookings/parse-confirmation", apiHandler.ParseConfirmationPDF)

	// Build a valid dummy multipart PDF
	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)
	part, err := writer.CreateFormFile("file", "delta_flight.pdf")
	if err != nil {
		t.Fatalf("failed to create form file: %v", err)
	}
	// Valid PDF header and minimal content
	_, _ = part.Write([]byte("%PDF-1.4\n1 0 obj\n<< /Type /Catalog >>\nendobj\ntrailer\n<< /Root 1 0 R >>\n%%EOF\n"))
	_ = writer.Close()

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/bookings/parse-confirmation", body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	router.ServeHTTP(rec, req)

	// Regardless of whether parse succeeded or fell back, KV store must have 0 items!
	if len(kv.items) != 0 {
		t.Fatalf("expected 0 items in Valkey KV store (PDFs must not be cached), found %d items: %+v",
			len(kv.items), kv.items)
	}
}
