package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"travel-app/internal/db"
	"travel-app/internal/session"
	"travel-app/internal/session/testvalkey"
	"travel-app/internal/telemetry"
)

type counterCall struct {
	key    string
	window time.Duration
}

type recordingCounterStore struct {
	mu          sync.Mutex
	counts      map[string]int64
	calls       []counterCall
	retryAfter  time.Duration
	failErr     error
	sessionUser string
}

func newRecordingCounterStore() *recordingCounterStore {
	return &recordingCounterStore{counts: make(map[string]int64)}
}

func (s *recordingCounterStore) Create(string, time.Duration) (string, error) {
	return "test-session", nil
}

func (s *recordingCounterStore) GetUserID(string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sessionUser, nil
}

func (s *recordingCounterStore) Delete(string) error { return nil }

func (s *recordingCounterStore) IncrementWindow(key string, window time.Duration) (int64, time.Duration, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls = append(s.calls, counterCall{key: key, window: window})
	if s.failErr != nil {
		return 0, 0, s.failErr
	}
	s.counts[key]++
	retryAfter := s.retryAfter
	if retryAfter <= 0 {
		retryAfter = window
	}
	return s.counts[key], retryAfter, nil
}

func (s *recordingCounterStore) callCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.calls)
}

func (s *recordingCounterStore) lastCall() counterCall {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.calls) == 0 {
		return counterCall{}
	}
	return s.calls[len(s.calls)-1]
}

func okDownstream(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

func withUserID(userID string) gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Set("user", &db.User{ID: userID})
		c.Next()
	}
}

func testRequest(router http.Handler, method, path, body, remoteAddr string) *httptest.ResponseRecorder {
	var reader *bytes.Reader
	if body == "" {
		reader = bytes.NewReader(nil)
	} else {
		reader = bytes.NewReader([]byte(body))
	}
	req := httptest.NewRequest(method, path, reader)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if remoteAddr != "" {
		req.RemoteAddr = remoteAddr
	}
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

func TestRateLimitBudgetsAnd429Response(t *testing.T) {
	gin.SetMode(gin.TestMode)

	const (
		ipA  = "203.0.113.10:1234"
		ipB  = "203.0.113.11:1234"
		user = "user-123456"
	)

	cases := []struct {
		name       string
		route      rateLimitRoute
		method     string
		path       string
		limit      int
		identity   string
		remoteAddr string
		userID     string
		auth       bool
	}{
		{"llm_search", rateLimitLLMSearch, http.MethodPost, "/api/llm/flights/search", int(rateLimitRules[rateLimitLLMSearch].limitFor(false)), ipA, ipA, "", false},
		{"flight_lookup", rateLimitFlightLookup, http.MethodGet, "/api/flights/lookup", 20, ipB, ipB, "", false},
		{"telemetry", rateLimitTelemetry, http.MethodPost, "/api/telemetry", 60, ipA, ipA, "", false},
		{"parse_confirmation", rateLimitParseConfirmation, http.MethodPost, "/api/bookings/parse-confirmation", 5, user, ipA, user, true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store := newRecordingCounterStore()
			// 41.1s must round up to 42 seconds.
			store.retryAfter = 41*time.Second + 100*time.Millisecond
			api := &API{Sessions: store}
			router := gin.New()
			downstreamCalls := 0
			downstream := func(c *gin.Context) {
				downstreamCalls++
				okDownstream(c)
			}

			switch tc.route {
			case rateLimitLLMSearch:
				router.POST(tc.path, api.RateLimitLLMSearch(), downstream)
			case rateLimitFlightLookup:
				router.GET(tc.path, api.RateLimitFlightLookup(), downstream)
			case rateLimitTelemetry:
				router.POST(tc.path, api.RateLimitTelemetry(), downstream)
			case rateLimitParseConfirmation:
				router.POST(tc.path, withUserID(tc.userID), api.RateLimitParseConfirmation(), downstream)
			}

			for i := 0; i < tc.limit; i++ {
				rec := testRequest(router, tc.method, tc.path, "", tc.remoteAddr)
				if rec.Code != http.StatusOK {
					t.Fatalf("request %d: expected 200, got %d: %s", i+1, rec.Code, rec.Body.String())
				}
			}
			if downstreamCalls != tc.limit {
				t.Fatalf("expected %d downstream calls, got %d", tc.limit, downstreamCalls)
			}

			rec := testRequest(router, tc.method, tc.path, "", tc.remoteAddr)
			if rec.Code != http.StatusTooManyRequests {
				t.Fatalf("expected 429 on request %d, got %d: %s", tc.limit+1, rec.Code, rec.Body.String())
			}
			if got := rec.Header().Get("Retry-After"); got != "42" {
				t.Fatalf("expected Retry-After 42, got %q", got)
			}
			var body struct {
				Error      string `json:"error"`
				RetryAfter int64  `json:"retryAfter"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
				t.Fatalf("decode 429 body: %v", err)
			}
			if body.Error != "Too many requests" || body.RetryAfter != 42 {
				t.Fatalf("unexpected 429 body: %+v", body)
			}
			if downstreamCalls != tc.limit {
				t.Fatalf("rejected request must not run downstream handler: got %d calls", downstreamCalls)
			}
			if got := store.callCount(); got != tc.limit+1 {
				t.Fatalf("expected every limited request to count, got %d store calls", got)
			}
			last := store.lastCall()
			rule := rateLimitRules[tc.route]
			if last.window != rule.Window {
				t.Fatalf("expected window %s, got %s", rule.Window, last.window)
			}
			if !strings.Contains(last.key, rule.Endpoint) {
				t.Fatalf("expected key to include endpoint %q, got %q", rule.Endpoint, last.key)
			}
			if strings.Contains(last.key, tc.identity) {
				t.Fatalf("key must not include raw identity %q: %q", tc.identity, last.key)
			}
		})
	}
}

func TestRateLimitCountsMalformedRequests(t *testing.T) {
	gin.SetMode(gin.TestMode)

	cases := []struct {
		name       string
		route      rateLimitRoute
		method     string
		path       string
		body       string
		limit      int
		userID     string
		remoteAddr string
	}{
		{"llm_search", rateLimitLLMSearch, http.MethodPost, "/api/llm/flights/search", `{"prompt":`, int(rateLimitRules[rateLimitLLMSearch].limitFor(false)), "", "198.51.100.1:1234"},
		{"flight_lookup", rateLimitFlightLookup, http.MethodGet, "/api/flights/lookup", "", 20, "", "198.51.100.2:1234"},
		{"telemetry", rateLimitTelemetry, http.MethodPost, "/api/telemetry", `{"message":`, 60, "", "198.51.100.3:1234"},
		{"parse_confirmation", rateLimitParseConfirmation, http.MethodPost, "/api/bookings/parse-confirmation", "not multipart", 5, "user-malformed", "198.51.100.4:1234"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store := newRecordingCounterStore()
			api := &API{Sessions: store}
			router := gin.New()
			switch tc.route {
			case rateLimitLLMSearch:
				router.POST(tc.path, api.RateLimitLLMSearch(), api.LLMFlightSearch)
			case rateLimitFlightLookup:
				router.GET(tc.path, api.RateLimitFlightLookup(), api.LookupFlight)
			case rateLimitTelemetry:
				router.POST(tc.path, api.RateLimitTelemetry(), api.ClientTelemetry)
			case rateLimitParseConfirmation:
				router.POST(tc.path, withUserID(tc.userID), api.RateLimitParseConfirmation(), api.ParseConfirmationPDF)
			}

			for i := 0; i < tc.limit; i++ {
				rec := testRequest(router, tc.method, tc.path, tc.body, tc.remoteAddr)
				if rec.Code == http.StatusTooManyRequests {
					t.Fatalf("malformed request %d unexpectedly rejected: %s", i+1, rec.Body.String())
				}
				if rec.Code < 400 || rec.Code >= 500 {
					t.Fatalf("expected malformed request %d to fail with 4xx, got %d: %s", i+1, rec.Code, rec.Body.String())
				}
			}
			rec := testRequest(router, tc.method, tc.path, tc.body, tc.remoteAddr)
			if rec.Code != http.StatusTooManyRequests {
				t.Fatalf("expected malformed request %d to be limited, got %d: %s", tc.limit+1, rec.Code, rec.Body.String())
			}
			if store.callCount() != tc.limit+1 {
				t.Fatalf("expected %d counter increments, got %d", tc.limit+1, store.callCount())
			}
		})
	}
}

func TestRateLimitBucketIndependence(t *testing.T) {
	gin.SetMode(gin.TestMode)

	store := newRecordingCounterStore()
	api := &API{Sessions: store}
	router := gin.New()
	router.POST("/api/llm/flights/search", api.RateLimitLLMSearch(), okDownstream)
	router.GET("/api/flights/lookup", api.RateLimitFlightLookup(), okDownstream)
	router.POST("/api/bookings/parse-confirmation", func(c *gin.Context) {
		userID := c.GetHeader("X-Test-User")
		c.Set("user", &db.User{ID: userID})
		c.Next()
	}, api.RateLimitParseConfirmation(), okDownstream)

	const (
		ipA      = "198.51.100.10:1234"
		ipB      = "198.51.100.11:1234"
		ipv6A    = "[2001:db8:abcd:1234::1]:1234"
		ipv6Same = "[2001:db8:abcd:1234::ffff]:5678"
		ipv6Diff = "[2001:db8:abcd:1235::1]:1234"
	)

	anonSearchLimit := int(rateLimitRules[rateLimitLLMSearch].limitFor(false))

	// Exhaust search for IP A.
	for i := 0; i < anonSearchLimit; i++ {
		if rec := testRequest(router, http.MethodPost, "/api/llm/flights/search", "", ipA); rec.Code != http.StatusOK {
			t.Fatalf("search request %d: got %d", i+1, rec.Code)
		}
	}
	if rec := testRequest(router, http.MethodPost, "/api/llm/flights/search", "", ipA); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("expected exhausted search bucket, got %d", rec.Code)
	}
	// Different IP still has its own search budget.
	if rec := testRequest(router, http.MethodPost, "/api/llm/flights/search", "", ipB); rec.Code != http.StatusOK {
		t.Fatalf("expected different IP to have separate budget, got %d", rec.Code)
	}
	// Same IP on a different endpoint still has its own lookup budget.
	if rec := testRequest(router, http.MethodGet, "/api/flights/lookup", "", ipA); rec.Code != http.StatusOK {
		t.Fatalf("expected different endpoint to have separate budget, got %d", rec.Code)
	}

	// IPv6 addresses in the same /64 share a bucket.
	for i := 0; i < anonSearchLimit; i++ {
		if rec := testRequest(router, http.MethodPost, "/api/llm/flights/search", "", ipv6A); rec.Code != http.StatusOK {
			t.Fatalf("ipv6 request %d: got %d", i+1, rec.Code)
		}
	}
	if rec := testRequest(router, http.MethodPost, "/api/llm/flights/search", "", ipv6Same); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("expected IPv6 addresses in same /64 to share bucket, got %d", rec.Code)
	}
	if rec := testRequest(router, http.MethodPost, "/api/llm/flights/search", "", ipv6Diff); rec.Code != http.StatusOK {
		t.Fatalf("expected different IPv6 /64 to have separate bucket, got %d", rec.Code)
	}

	// PDF uploads are bucketed by signed-in user ID.
	userAReq := func(userID string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/bookings/parse-confirmation", nil)
		req.Header.Set("X-Test-User", userID)
		req.RemoteAddr = ipA // same IP must still not merge users
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}
	for i := 0; i < 5; i++ {
		if rec := userAReq("user-a"); rec.Code != http.StatusOK {
			t.Fatalf("pdf request %d: got %d", i+1, rec.Code)
		}
	}
	if rec := userAReq("user-a"); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("expected user A to be limited, got %d", rec.Code)
	}
	if rec := userAReq("user-b"); rec.Code != http.StatusOK {
		t.Fatalf("expected user B to have separate budget, got %d", rec.Code)
	}

	// Raw IPs and user IDs must never appear in bucket keys.
	store.mu.Lock()
	defer store.mu.Unlock()
	for _, call := range store.calls {
		for _, raw := range []string{"198.51.100.10", "198.51.100.11", "2001:db8:abcd:1234", "2001:db8:abcd:1235", "user-a", "user-b"} {
			if strings.Contains(call.key, raw) {
				t.Fatalf("bucket key %q leaks raw identity %q", call.key, raw)
			}
		}
	}
}

func TestRateLimitKeyHashesIdentityAndNormalizesIPv6(t *testing.T) {
	ipRule := rateLimitRules[rateLimitLLMSearch]
	key := rateLimitKey(ipRule, "203.0.113.5")
	if strings.Contains(key, "203.0.113.5") {
		t.Fatalf("key leaks raw IP: %q", key)
	}
	if !strings.Contains(key, ipRule.Endpoint) {
		t.Fatalf("key should include endpoint: %q", key)
	}
	if key != rateLimitKey(ipRule, " 203.0.113.5 ") {
		t.Fatal("same IP should produce the same key")
	}
	if key == rateLimitKey(ipRule, "203.0.113.6") {
		t.Fatal("different IPs should produce different keys")
	}

	if got, want := rateLimitKey(ipRule, "2001:db8:1:2::1"), rateLimitKey(ipRule, "2001:db8:1:2:abcd:ef01:2345:6789"); got != want {
		t.Fatalf("IPv6 addresses in same /64 should share key:\n%s\n%s", got, want)
	}
	if rateLimitKey(ipRule, "2001:db8:1:2::1") == rateLimitKey(ipRule, "2001:db8:1:3::1") {
		t.Fatal("different IPv6 /64s should not share key")
	}

	userRule := rateLimitRules[rateLimitParseConfirmation]
	userKey := rateLimitKey(userRule, "user-secret-id")
	if strings.Contains(userKey, "user-secret-id") {
		t.Fatalf("key leaks raw user ID: %q", userKey)
	}
	if userKey == rateLimitKey(userRule, "user-other-id") {
		t.Fatal("different user IDs should produce different keys")
	}
}

func TestRateLimitRetryAfterRoundingMinimum(t *testing.T) {
	cases := []struct {
		in   time.Duration
		want int64
	}{
		{-time.Second, 1},
		{0, 1},
		{time.Millisecond, 1},
		{time.Second, 1},
		{time.Second + time.Nanosecond, 2},
		{41*time.Second + 100*time.Millisecond, 42},
	}
	for _, tc := range cases {
		if got := retryAfterSeconds(tc.in); got != tc.want {
			t.Errorf("retryAfterSeconds(%s) = %d, want %d", tc.in, got, tc.want)
		}
	}
}

func TestParseConfirmationUnauthenticatedReturns401(t *testing.T) {
	gin.SetMode(gin.TestMode)
	store := newRecordingCounterStore()
	api := &API{Sessions: store}
	router := gin.New()
	downstreamCalls := 0
	router.POST("/api/bookings/parse-confirmation",
		api.RequireAuth(),
		api.RateLimitParseConfirmation(),
		func(c *gin.Context) {
			downstreamCalls++
			okDownstream(c)
		},
	)

	rec := testRequest(router, http.MethodPost, "/api/bookings/parse-confirmation", "not-a-pdf", "203.0.113.50:1234")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for unauthenticated PDF upload, got %d: %s", rec.Code, rec.Body.String())
	}
	if downstreamCalls != 0 {
		t.Fatalf("expected no downstream handler work, got %d calls", downstreamCalls)
	}
	if store.callCount() != 0 {
		t.Fatalf("unauthenticated request must not consume a user rate-limit bucket, got %d increments", store.callCount())
	}
}

func TestRateLimitFailPolicy(t *testing.T) {
	gin.SetMode(gin.TestMode)

	cases := []struct {
		name       string
		failClosed bool
		setup      func(*API)
		mount      func(*gin.Engine, *API, gin.HandlerFunc)
		method     string
		path       string
		wantCode   int
	}{
		{
			name:       "search fails closed",
			failClosed: true,
			mount: func(r *gin.Engine, a *API, h gin.HandlerFunc) {
				r.POST("/api/llm/flights/search", a.RateLimitLLMSearch(), h)
			},
			method: http.MethodPost, path: "/api/llm/flights/search", wantCode: http.StatusServiceUnavailable,
		},
		{
			name:       "lookup fails closed",
			failClosed: true,
			mount: func(r *gin.Engine, a *API, h gin.HandlerFunc) {
				r.GET("/api/flights/lookup", a.RateLimitFlightLookup(), h)
			},
			method: http.MethodGet, path: "/api/flights/lookup", wantCode: http.StatusServiceUnavailable,
		},
		{
			name:       "parse confirmation fails closed",
			failClosed: true,
			mount: func(r *gin.Engine, a *API, h gin.HandlerFunc) {
				r.POST("/api/bookings/parse-confirmation", withUserID("user-fail"), a.RateLimitParseConfirmation(), h)
			},
			method: http.MethodPost, path: "/api/bookings/parse-confirmation", wantCode: http.StatusServiceUnavailable,
		},
		{
			name:       "telemetry fails open",
			failClosed: false,
			mount: func(r *gin.Engine, a *API, h gin.HandlerFunc) {
				r.POST("/api/telemetry", a.RateLimitTelemetry(), h)
			},
			method: http.MethodPost, path: "/api/telemetry", wantCode: http.StatusOK,
		},
	}

	for _, failureMode := range []string{"store_error", "missing_store"} {
		for _, tc := range cases {
			t.Run(failureMode+"/"+tc.name, func(t *testing.T) {
				store := newRecordingCounterStore()
				api := &API{Sessions: store}
				if failureMode == "store_error" {
					store.failErr = errors.New("valkey unavailable")
				} else {
					api.Sessions = nil
				}
				router := gin.New()
				downstreamCalls := 0
				downstream := func(c *gin.Context) {
					downstreamCalls++
					c.JSON(http.StatusOK, gin.H{"ok": true})
				}
				tc.mount(router, api, downstream)

				rec := testRequest(router, tc.method, tc.path, "{}", "203.0.113.60:1234")
				if rec.Code != tc.wantCode {
					t.Fatalf("expected %d, got %d: %s", tc.wantCode, rec.Code, rec.Body.String())
				}
				if tc.failClosed {
					if downstreamCalls != 0 {
						t.Fatalf("fail-closed route must not run downstream handler, got %d calls", downstreamCalls)
					}
					if rec.Header().Get("Retry-After") == "" {
						t.Fatal("expected short Retry-After header on 503")
					}
				} else if downstreamCalls != 1 {
					t.Fatalf("fail-open route must still run downstream handler, got %d calls", downstreamCalls)
				}
			})
		}
	}
}

func TestRateLimitLogsAreSafe(t *testing.T) {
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

	const (
		rawIP     = "198.51.100.222"
		rawUserID = "user-secret-9876"
	)
	store := newRecordingCounterStore()
	store.retryAfter = 42 * time.Second
	api := &API{Sessions: store}
	router := gin.New()
	router.POST("/api/llm/flights/search", api.RateLimitLLMSearch(), okDownstream)
	router.POST("/api/bookings/parse-confirmation", withUserID(rawUserID), api.RateLimitParseConfirmation(), okDownstream)

	// Trigger a safe 429 log for IP-scoped route.
	for i := 0; i < 11; i++ {
		testRequest(router, http.MethodPost, "/api/llm/flights/search", "", rawIP+":1234")
	}

	// Trigger safe store-failure logs for both IP- and user-scoped routes.
	store.mu.Lock()
	store.failErr = errors.New("valkey unavailable")
	store.mu.Unlock()
	testRequest(router, http.MethodPost, "/api/llm/flights/search", "", rawIP+":1234")
	testRequest(router, http.MethodPost, "/api/bookings/parse-confirmation", "", rawIP+":1234")

	tc.Close()
	mu.Lock()
	defer mu.Unlock()
	if len(gotBatch) == 0 {
		t.Fatal("expected rate-limit telemetry events")
	}
	var sawExceeded, sawUnavailable bool
	for _, ev := range gotBatch {
		switch ev["event"] {
		case "ratelimit.exceeded":
			sawExceeded = true
		case "ratelimit.unavailable":
			sawUnavailable = true
		}
		encoded, _ := json.Marshal(ev)
		if strings.Contains(string(encoded), rawIP) {
			t.Fatalf("rate-limit log leaked raw IP: %s", encoded)
		}
		if strings.Contains(string(encoded), rawUserID) {
			t.Fatalf("rate-limit log leaked raw user ID: %s", encoded)
		}
	}
	if !sawExceeded {
		t.Fatal("expected a ratelimit.exceeded event")
	}
	if !sawUnavailable {
		t.Fatal("expected a ratelimit.unavailable event")
	}
}

func TestHealthzNotRateLimited(t *testing.T) {
	gin.SetMode(gin.TestMode)
	store := newRecordingCounterStore()
	store.failErr = errors.New("store should not be called")
	router := gin.New()
	router.GET("/healthz", Healthz)

	for i := 0; i < 100; i++ {
		rec := testRequest(router, http.MethodGet, "/healthz", "", "203.0.113.77:1234")
		if rec.Code != http.StatusOK {
			t.Fatalf("healthz request %d returned %d: %s", i+1, rec.Code, rec.Body.String())
		}
		var body map[string]string
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || body["status"] != "ok" {
			t.Fatalf("unexpected healthz body: %s (err=%v)", rec.Body.String(), err)
		}
	}
	if store.callCount() != 0 {
		t.Fatalf("healthz must not touch the rate-limit store, got %d calls", store.callCount())
	}
}

func TestRateLimitConcurrentExactlyAllowedRequestsPass(t *testing.T) {
	gin.SetMode(gin.TestMode)

	valkeyURL, stop := testvalkey.Start(t)
	defer stop()
	valkeyStore, err := session.NewValkeyStore(valkeyURL)
	if err != nil {
		t.Fatalf("NewValkeyStore failed: %v", err)
	}
	defer valkeyStore.Close()

	api := &API{Sessions: valkeyStore}
	router := gin.New()
	var (
		downstreamCalls int64
		callsMu         sync.Mutex
	)
	router.POST("/api/llm/flights/search", api.RateLimitLLMSearch(), func(c *gin.Context) {
		callsMu.Lock()
		downstreamCalls++
		callsMu.Unlock()
		c.Status(http.StatusOK)
	})

	const (
		totalRequests = 40
		remoteAddr    = "203.0.113.200:4321"
	)
	allowed := rateLimitRules[rateLimitLLMSearch].limitFor(false)
	results := make(chan *httptest.ResponseRecorder, totalRequests)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < totalRequests; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			req := httptest.NewRequest(http.MethodPost, "/api/llm/flights/search", bytes.NewReader([]byte(`{"origin":`)))
			req.Header.Set("Content-Type", "application/json")
			req.RemoteAddr = remoteAddr
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)
			results <- rec
		}()
	}
	close(start)
	wg.Wait()
	close(results)

	passed, limited := 0, 0
	for rec := range results {
		switch rec.Code {
		case http.StatusOK:
			passed++
		case http.StatusTooManyRequests:
			limited++
			if rec.Header().Get("Retry-After") == "" {
				t.Fatalf("429 response missing Retry-After: %s", rec.Body.String())
			}
			var body struct {
				Error      string `json:"error"`
				RetryAfter int64  `json:"retryAfter"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || body.Error != "Too many requests" || body.RetryAfter < 1 {
				t.Fatalf("unexpected 429 body: %s (err=%v)", rec.Body.String(), err)
			}
		default:
			t.Fatalf("unexpected concurrent response status %d: %s", rec.Code, rec.Body.String())
		}
	}
	if int64(passed) != allowed || int64(limited) != int64(totalRequests)-allowed {
		t.Fatalf("expected exactly %d allowed and %d limited, got %d allowed and %d limited", allowed, totalRequests-allowed, passed, limited)
	}
	callsMu.Lock()
	defer callsMu.Unlock()
	if downstreamCalls != allowed {
		t.Fatalf("expected exactly %d downstream handler calls, got %d", allowed, downstreamCalls)
	}
}
