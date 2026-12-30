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
	"travel-app/internal/db"
	"travel-app/internal/flightclaw"
	"travel-app/internal/llm"
)

func TestLLMScenarioSearch_BenchmarkAndSSE(t *testing.T) {
	gin.SetMode(gin.TestMode)

	origGw := llm.DefaultGateway()
	t.Cleanup(func() { llm.SetDefaultGateway(origGw) })

	futureYear := time.Now().Year() + 1
	benchmarkJSON, _ := json.Marshal(map[string]any{
		"origin":      map[string]any{"query": "Bronzeville, Chicago", "cityHint": "Chicago", "metroHint": ""},
		"destination": map[string]any{"query": "Midtown, New York", "cityHint": "New York", "metroHint": ""},
		"lodging":     map[string]any{"mentioned": true, "nameOrAddress": "The Cedar Forest Hills", "kindHint": "unknown"},
		"schedule": map[string]any{
			"mode":              "anchor_loop",
			"anchorYear":        futureYear,
			"anchorMonth":       12,
			"anchorDays":        []int{28, 29, 30, 31},
			"outboundDayOffset": -1,
			"returnDayOffset":   0,
			"rangeStart":        "",
			"rangeEnd":          "",
			"frequency":         "",
		},
		"anchorEvent": map[string]any{
			"title":          "meeting",
			"location":       map[string]any{"query": "Midtown, New York", "cityHint": "New York", "metroHint": ""},
			"startTimeLocal": "15:00",
			"endTimeLocal":   "17:00",
			"timezoneHint":   "EST",
		},
		"outbound": map[string]any{
			"timeWindow":        "late_evening",
			"preferredAirlines": []string{"AA"},
			"carrierRequired":   true,
			"carrierMentioned":  true,
			"directOnly":        false,
		},
		"return": map[string]any{
			"timeWindow":        "after_anchor",
			"earliestDepLocal":  "17:00",
			"preferredAirlines": []string{},
			"carrierRequired":   false,
			"carrierMentioned":  false,
			"directOnly":        false,
		},
		"traveler": map[string]any{"passengers": 1, "cabinClass": "Economy", "carryOnBags": 1},
	})

	llm.SetDefaultGateway(llm.NewGateway(llm.WithProviders(&stubLLMProvider{
		handler: func() (*llm.ProviderResult, error) {
			return &llm.ProviderResult{
				Content:      string(benchmarkJSON),
				PromptTokens: 100,
				OutputTokens: 150,
				TotalTokens:  250,
			}, nil
		},
	})))

	kv := newMockKVStore()
	a := &API{KV: kv, Sessions: kv}
	router := gin.New()
	router.POST("/api/llm/scenarios/search", a.LLMScenarioSearch)

	payload, _ := json.Marshal(llm.ScenarioSearchRequest{
		Prompt:   "Compare 4 trips Bronzeville Chicago to Midtown NYC staying at The Cedar Forest Hills Dec i-1 to i for i in [28,29,30,31]",
		Timezone: "America/Chicago",
	})

	t.Run("JSON response expands 4 candidate scenarios", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/api/llm/scenarios/search", bytes.NewBuffer(payload))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)

		if w.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
		}
		var resp llm.ScenarioSearchResponse
		if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
			t.Fatalf("decode response: %v", err)
		}
		if resp.Status != "expanded" {
			t.Fatalf("expected status=expanded, got %q", resp.Status)
		}
		if len(resp.Scenarios) != 4 || len(resp.UniqueFlightLegs) != 8 {
			t.Fatalf("expected 4 scenarios and 8 unique legs, got %d scenarios / %d legs", len(resp.Scenarios), len(resp.UniqueFlightLegs))
		}
		if resp.Origin.Code != "CHI" || resp.Destination.Code != "NYC" {
			t.Fatalf("expected CHI -> NYC, got %s -> %s", resp.Origin.Code, resp.Destination.Code)
		}
	})

	t.Run("SSE response streams stage, scenarios, and done events", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/api/llm/scenarios/search", bytes.NewBuffer(payload))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "text/event-stream")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)

		if w.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
		}
		if !strings.Contains(w.Header().Get("Content-Type"), "text/event-stream") {
			t.Fatalf("expected text/event-stream Content-Type, got %q", w.Header().Get("Content-Type"))
		}
		body := w.Body.String()
		for _, marker := range []string{"event: stage", "event: scenarios", "event: done"} {
			if !strings.Contains(body, marker) {
				t.Fatalf("expected SSE body to contain %q, got:\n%s", marker, body)
			}
		}
	})

	t.Run("Executes flight legs and populates offers when FlightClaw searcher is available", func(t *testing.T) {
		fcHandler := &recordingFCHandler{}
		fcHTTPClient := &http.Client{Transport: handlerRoundTripper{handler: fcHandler}}
		execKV := newMockKVStore()
		apiWithFC := &API{
			Sessions:   execKV,
			KV:         execKV,
			FlightClaw: flightclaw.NewClient("https://mock.fc.test/mcp", fcHTTPClient),
		}
		fcRouter := gin.New()
		fcRouter.POST("/api/llm/scenarios/search", apiWithFC.LLMScenarioSearch)

		sid := "scenario-fc-sid"
		tokenKey := flightClawTokenKeyPrefix + "sid:" + sid
		_ = apiWithFC.saveFlightClawToken(tokenKey, &flightclaw.Token{AccessToken: "mock-token"}, flightClawTokenTTL)
		defer apiWithFC.clearFlightClawToken(tokenKey)

		req := httptest.NewRequest(http.MethodPost, "/api/llm/scenarios/search", bytes.NewBuffer(payload))
		req.Header.Set("Content-Type", "application/json")
		req.AddCookie(&http.Cookie{Name: FlightClawAnonCookieName, Value: sid})
		w := httptest.NewRecorder()
		fcRouter.ServeHTTP(w, req)

		if w.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
		}
		var fcResp llm.ScenarioSearchResponse
		if err := json.Unmarshal(w.Body.Bytes(), &fcResp); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if fcResp.Status != "completed" && fcResp.Status != "partial" {
			t.Fatalf("expected status=completed or partial, got %q", fcResp.Status)
		}
		if len(fcResp.LegResults) == 0 {
			t.Fatalf("expected leg results to be populated")
		}
		// Assert that at least some candidates were populated with real offers
		var hasFlights bool
		for _, sc := range fcResp.Scenarios {
			if len(sc.OutboundFlights) > 0 || len(sc.ReturnFlights) > 0 {
				hasFlights = true
				break
			}
		}
		if !hasFlights {
			t.Fatalf("expected at least one scenario to have flights populated, got: %+v", fcResp.Scenarios)
		}
	})
}

// TestScenarioExecutor_NoCacheSchemaCollisionWithFlightClaw verifies that raw []flightclaw.FlightOffer
// entries written to Valkey by flightClawRequestSearcher do not silently corrupt enriched
// []llm.FlightResult responses returned by ScenarioExecutor (P0 #1).
func TestScenarioExecutor_NoCacheSchemaCollisionWithFlightClaw(t *testing.T) {
	gin.SetMode(gin.TestMode)

	fcHandler := &recordingFCHandler{}
	fcHTTPClient := &http.Client{Transport: handlerRoundTripper{handler: fcHandler}}
	kv := newMockKVStore()
	apiHandler := &API{
		Sessions:   kv,
		KV:         kv,
		FlightClaw: flightclaw.NewClient("https://mock.fc.test/mcp", fcHTTPClient),
	}

	searcher := &flightClawRequestSearcher{
		api: apiHandler,
		tok: &flightclaw.Token{AccessToken: "mock-token"},
		key: "test-tok-key",
		ttl: 5 * time.Minute,
	}

	intent := llm.FlightSearchIntent{
		Origin:        "ORD",
		Destination:   "JFK",
		DepartureDate: "2027-03-10",
		CabinClass:    "Economy",
		Passengers:    1,
	}

	// Step 1: Populate raw []flightclaw.FlightOffer into Valkey via flightClawRequestSearcher.
	if _, err := searcher.Search(context.Background(), &intent); err != nil {
		t.Fatalf("seed search failed: %v", err)
	}
	fcHandler.mu.Lock()
	seedCalls := len(fcHandler.calls)
	fcHandler.mu.Unlock()
	if seedCalls != 1 {
		t.Fatalf("expected 1 seed FlightClaw call, got %d", seedCalls)
	}

	// Step 2: Run ScenarioExecutor against the same Valkey store.
	exec := llm.NewScenarioExecutor(2)
	expanded := &llm.ExpandedScenarioSet{
		Scenarios: []llm.ScenarioCandidate{
			{ID: "sc_cache", OutboundIntent: intent},
		},
		UniqueFlightLegs: []llm.FlightSearchIntent{intent},
	}
	ctx := llm.WithKVStore(context.Background(), kv)
	resp, err := exec.ExecuteScenarioSearch(ctx, expanded, searcher, llm.NewScenarioBudget(4, 35*time.Second, 15*time.Second))
	if err != nil {
		t.Fatalf("ExecuteScenarioSearch failed: %v", err)
	}
	if resp.Status != "completed" || len(resp.Scenarios[0].OutboundFlights) == 0 {
		t.Fatalf("expected completed scenario with flights, got status=%s legs=%+v", resp.Status, resp.LegResults)
	}

	// Must have enriched FlightResult fields (PartnerURL, BookingLink, LLMRecommendationReason) —
	// not raw FlightOffer fields unmarshaled case-insensitively with empty enrichments!
	got := resp.Scenarios[0].OutboundFlights[0]
	if got.PartnerURL == "" || got.BookingLink == "" || got.LLMRecommendationReason == "" {
		t.Fatalf("cache schema collision detected! Expected enriched FlightResult fields, got PartnerURL=%q BookingLink=%q Reason=%q",
			got.PartnerURL, got.BookingLink, got.LLMRecommendationReason)
	}

	// Must still have spent 0 additional FlightClaw calls!
	fcHandler.mu.Lock()
	totalCalls := len(fcHandler.calls)
	fcHandler.mu.Unlock()
	if totalCalls != 1 {
		t.Fatalf("expected 0 extra FlightClaw calls on cross-endpoint cache hit, got total=%d", totalCalls)
	}
}

// TestScenarioExecutor_SharedBudgetCapsConstituentFanOut verifies that ScenarioExecutor and
// flightClawRequestSearcher share one per-prompt budget so constituent fan-out cannot
// multiply calls beyond the scenario budget (P0 #2).
func TestScenarioExecutor_SharedBudgetCapsConstituentFanOut(t *testing.T) {
	gin.SetMode(gin.TestMode)

	fcHandler := &recordingFCHandler{
		metroOffers: []map[string]any{}, // force constituent fan-out for CHI <-> NYC
	}
	fcHTTPClient := &http.Client{Transport: handlerRoundTripper{handler: fcHandler}}
	kv := newMockKVStore()
	apiHandler := &API{
		Sessions:   kv,
		KV:         kv,
		FlightClaw: flightclaw.NewClient("https://mock.fc.test/mcp", fcHTTPClient),
	}

	searcher := &flightClawRequestSearcher{
		api: apiHandler,
		tok: &flightclaw.Token{AccessToken: "mock-token"},
		key: "test-tok-key",
		ttl: 5 * time.Minute,
	}

	outIntent := llm.FlightSearchIntent{
		Origin:              "CHI",
		OriginAirports:      []string{"ORD", "MDW"},
		Destination:         "NYC",
		DestinationAirports: []string{"JFK", "LGA", "EWR"},
		DepartureDate:       "2027-03-10",
		CabinClass:          "Economy",
		Passengers:          1,
		PreferredAirlines:   []string{"AA"},
	}
	retIntent := llm.FlightSearchIntent{
		Origin:              "NYC",
		OriginAirports:      []string{"JFK", "LGA", "EWR"},
		Destination:         "CHI",
		DestinationAirports: []string{"ORD", "MDW"},
		DepartureDate:       "2027-03-12",
		CabinClass:          "Economy",
		Passengers:          1,
		PreferredAirlines:   []string{"AA"},
	}

	expanded := &llm.ExpandedScenarioSet{
		Scenarios: []llm.ScenarioCandidate{
			{ID: "sc_metro", OutboundIntent: outIntent, ReturnIntent: retIntent},
		},
		UniqueFlightLegs: []llm.FlightSearchIntent{outIntent, retIntent},
	}

	// Hard cap of 4 total FlightClaw calls across both metro legs + any constituent fan-out.
	budget := llm.NewScenarioBudget(4, 35*time.Second, 15*time.Second)
	exec := llm.NewScenarioExecutor(2)
	ctx := llm.WithKVStore(context.Background(), kv)

	_, err := exec.ExecuteScenarioSearch(ctx, expanded, searcher, budget)
	if err != nil {
		t.Fatalf("ExecuteScenarioSearch failed: %v", err)
	}

	fcHandler.mu.Lock()
	totalCalls := len(fcHandler.calls)
	fcHandler.mu.Unlock()
	if totalCalls > 4 {
		t.Fatalf("shared budget bypassed! Expected <= 4 total FlightClaw calls across metro fan-out, got %d", totalCalls)
	}
	if totalCalls == 0 {
		t.Fatalf("expected at least 1 FlightClaw call, got 0")
	}
}

func TestLLMScenarioSearch_ContractErrors(t *testing.T) {
	gin.SetMode(gin.TestMode)

	origGw := llm.DefaultGateway()
	t.Cleanup(func() { llm.SetDefaultGateway(origGw) })

	kv := newMockKVStore()
	a := &API{KV: kv, Sessions: kv}
	router := gin.New()
	router.POST("/api/llm/scenarios/search", a.LLMScenarioSearch)

	t.Run("422 when recurring schedule exceeds scenario cap", func(t *testing.T) {
		futureYear := time.Now().Year() + 1
		tooManyJSON, _ := json.Marshal(map[string]any{
			"origin":      map[string]any{"query": "Chicago", "cityHint": "Chicago", "metroHint": "CHI"},
			"destination": map[string]any{"query": "New York", "cityHint": "New York", "metroHint": "NYC"},
			"lodging":     map[string]any{"mentioned": false, "nameOrAddress": "", "kindHint": ""},
			"schedule": map[string]any{
				"mode":              "recurring",
				"anchorYear":        futureYear,
				"anchorMonth":       0,
				"anchorDays":        []int{},
				"outboundDayOffset": 0,
				"returnDayOffset":   0,
				"rangeStart":        time.Date(futureYear, 1, 1, 0, 0, 0, 0, time.UTC).Format("2006-01-02"),
				"rangeEnd":          time.Date(futureYear, 12, 31, 0, 0, 0, 0, time.UTC).Format("2006-01-02"),
				"frequency":         "daily",
			},
			"outbound": map[string]any{"timeWindow": "any", "preferredAirlines": []string{}, "carrierRequired": false, "carrierMentioned": false, "directOnly": false},
			"return":   map[string]any{"timeWindow": "any", "preferredAirlines": []string{}, "carrierRequired": false, "carrierMentioned": false, "directOnly": false},
			"traveler": map[string]any{"passengers": 1, "cabinClass": "Economy"},
		})
		llm.SetDefaultGateway(llm.NewGateway(llm.WithProviders(&stubLLMProvider{
			handler: func() (*llm.ProviderResult, error) {
				return &llm.ProviderResult{Content: string(tooManyJSON)}, nil
			},
		})))

		body, _ := json.Marshal(llm.ScenarioSearchRequest{
			Prompt: "Compare trips every day next year from Chicago to NYC",
		})
		req := httptest.NewRequest(http.MethodPost, "/api/llm/scenarios/search", bytes.NewBuffer(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "text/event-stream")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)

		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("expected 422 before SSE stream, got %d: %s", w.Code, w.Body.String())
		}
		var valErr llm.IntentValidationError
		if err := json.Unmarshal(w.Body.Bytes(), &valErr); err != nil {
			t.Fatalf("decode 422 error: %v", err)
		}
		if valErr.ClarificationQuestion == "" {
			t.Fatalf("expected clarificationQuestion on 422, got %+v", valErr)
		}
	})

	t.Run("502 when LLM returns invalid schema output", func(t *testing.T) {
		llm.SetDefaultGateway(llm.NewGateway(llm.WithProviders(&stubLLMProvider{
			handler: func() (*llm.ProviderResult, error) {
				return &llm.ProviderResult{Content: `{"origin":{}}`}, nil
			},
		})))

		body, _ := json.Marshal(llm.ScenarioSearchRequest{
			Prompt: "Bad schema output test",
		})
		req := httptest.NewRequest(http.MethodPost, "/api/llm/scenarios/search", bytes.NewBuffer(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)

		if w.Code != http.StatusBadGateway {
			t.Fatalf("expected 502, got %d: %s", w.Code, w.Body.String())
		}
	})

	t.Run("503 with Retry-After when LLM gateway is unavailable", func(t *testing.T) {
		llm.SetDefaultGateway(llm.NewGateway(
			llm.WithProviders(&stubLLMProvider{
				handler: func() (*llm.ProviderResult, error) {
					return nil, errors.New("upstream unavailable")
				},
			}),
			llm.WithRetryBackoff(1*time.Millisecond),
		))

		body, _ := json.Marshal(llm.ScenarioSearchRequest{
			Prompt: "Unavailable provider test",
		})
		req := httptest.NewRequest(http.MethodPost, "/api/llm/scenarios/search", bytes.NewBuffer(body))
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
}

func TestScenarioRateLimit_ScopingAndLimits(t *testing.T) {
	gin.SetMode(gin.TestMode)

	rule := rateLimitRules[rateLimitScenarioSearch]
	anonLimit := rule.limitFor(false)
	userLimit := rule.limitFor(true)
	if anonLimit != 3 || userLimit != 6 {
		t.Fatalf("expected scenario limits (anon=3, user=6), got (%d, %d)", anonLimit, userLimit)
	}

	anonStore := newRecordingCounterStore()
	anonRouter := gin.New()
	anonRouter.POST("/api/llm/scenarios/search", (&API{Counters: anonStore}).RateLimitScenarioSearch(), okDownstream)

	for i := int64(0); i < anonLimit; i++ {
		req := httptest.NewRequest(http.MethodPost, "/api/llm/scenarios/search", bytes.NewBufferString(`{"prompt":"test"}`))
		req.RemoteAddr = "198.51.100.88:2222"
		w := httptest.NewRecorder()
		anonRouter.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("anon request %d: expected 200, got %d", i+1, w.Code)
		}
	}
	reqOver := httptest.NewRequest(http.MethodPost, "/api/llm/scenarios/search", bytes.NewBufferString(`{"prompt":"test"}`))
	reqOver.RemoteAddr = "198.51.100.88:2222"
	wOver := httptest.NewRecorder()
	anonRouter.ServeHTTP(wOver, reqOver)
	if wOver.Code != http.StatusTooManyRequests {
		t.Fatalf("expected 429 after anon limit, got %d", wOver.Code)
	}

	userStore := newRecordingCounterStore()
	userRouter := gin.New()
	userRouter.Use(func(c *gin.Context) {
		c.Set("user", &db.User{ID: "usr-scenario-1"})
		c.Next()
	})
	userRouter.POST("/api/llm/scenarios/search", (&API{Counters: userStore}).RateLimitScenarioSearch(), okDownstream)
	reqUser := httptest.NewRequest(http.MethodPost, "/api/llm/scenarios/search", bytes.NewBufferString(`{"prompt":"test"}`))
	reqUser.RemoteAddr = "198.51.100.88:2222"
	wUser := httptest.NewRecorder()
	userRouter.ServeHTTP(wUser, reqUser)
	if wUser.Code != http.StatusOK {
		t.Fatalf("expected 200 for user request, got %d", wUser.Code)
	}
	if !strings.Contains(userStore.lastCall().key, ":user:") {
		t.Fatalf("expected :user: rate limit key, got %s", userStore.lastCall().key)
	}
}
