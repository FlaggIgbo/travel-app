package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"travel-app/internal/flightclaw"
	"travel-app/internal/llm"
)

type recordingFCHandler struct {
	mu           sync.Mutex
	calls        []flightclaw.SearchParams
	metroOffers  []map[string]any
	legOffersMap map[string][]map[string]any
}

func (h *recordingFCHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/mcp" {
		http.NotFound(w, r)
		return
	}
	var rpc struct {
		ID     any            `json:"id"`
		Method string         `json:"method"`
		Params map[string]any `json:"params"`
	}
	_ = json.NewDecoder(r.Body).Decode(&rpc)
	switch rpc.Method {
	case "initialize":
		w.Header().Set("Mcp-Session-Id", "sess-test")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"jsonrpc": "2.0",
			"id":      rpc.ID,
			"result":  map[string]any{"protocolVersion": "2025-03-26"},
		})
	case "notifications/initialized":
		w.WriteHeader(http.StatusAccepted)
	case "tools/call":
		args, _ := rpc.Params["arguments"].(map[string]any)
		orig, _ := args["origin"].(string)
		dest, _ := args["destination"].(string)
		date, _ := args["date"].(string)

		h.mu.Lock()
		h.calls = append(h.calls, flightclaw.SearchParams{
			Origin:        orig,
			Destination:   dest,
			DepartureDate: date,
		})
		pairKey := orig + "->" + dest

		var returnOffers []map[string]any
		if (orig == "CHI" && dest == "NYC") || (orig == "NYC" && dest == "CHI") {
			returnOffers = h.metroOffers
		} else if custom, ok := h.legOffersMap[pairKey]; ok {
			returnOffers = custom
		} else {
			returnOffers = []map[string]any{
				{
					"id":             fmt.Sprintf("off_%s_%s", orig, dest),
					"airline":        "American Airlines",
					"airline_code":   "AA",
					"flight_number":  fmt.Sprintf("AA %s", orig),
					"origin":         orig,
					"destination":    dest,
					"departure_time": "08:00",
					"arrival_time":   "11:00",
					"duration":       "3h",
					"stops":          0,
					"price":          250,
					"currency":       "USD",
				},
			}
		}
		h.mu.Unlock()

		raw, _ := json.Marshal(map[string]any{"offers": returnOffers})
		_ = json.NewEncoder(w).Encode(map[string]any{
			"jsonrpc": "2.0",
			"id":      rpc.ID,
			"result": map[string]any{
				"content": []map[string]any{
					{"type": "text", "text": string(raw)},
				},
			},
		})
	}
}

func TestFlightClawLegCachingAcrossScenariosAndPrompts(t *testing.T) {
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

	// Scenario 1: First request for ORD -> JFK
	intent1 := &llm.FlightSearchIntent{
		Origin:        "ORD",
		Destination:   "JFK",
		DepartureDate: "2026-12-19",
		CabinClass:    "Economy",
		Passengers:    1,
	}
	results1, err := searcher.Search(context.Background(), intent1)
	if err != nil {
		t.Fatalf("unexpected error on scenario 1: %v", err)
	}
	if len(results1) == 0 {
		t.Fatal("expected results for scenario 1")
	}

	fcHandler.mu.Lock()
	callsAfter1 := len(fcHandler.calls)
	fcHandler.mu.Unlock()
	if callsAfter1 != 1 {
		t.Fatalf("expected 1 call to FlightClaw for scenario 1, got %d", callsAfter1)
	}

	// Verify the leg was stored in the shared Valkey leg cache
	legKey := flightLegCacheKey("ORD", "JFK", "2026-12-19", "", "Economy", 1, false)
	cached, ok := kv.items[legKey]
	if !ok || cached == "" {
		t.Fatalf("expected shared leg cache key %s to be set in Valkey", legKey)
	}

	// Scenario 2: Different overall search scenario or prompt that requires the same leg ORD -> JFK
	intent2 := &llm.FlightSearchIntent{
		Origin:        "ORD",
		Destination:   "JFK",
		DepartureDate: "2026-12-19",
		CabinClass:    "Economy",
		Passengers:    1,
		RawPrompt:     "Find an alternative flight ORD to JFK next week",
	}
	results2, err := searcher.Search(context.Background(), intent2)
	if err != nil {
		t.Fatalf("unexpected error on scenario 2: %v", err)
	}
	if len(results2) == 0 {
		t.Fatal("expected results for scenario 2")
	}

	// FlightClaw calls must NOT increase! The leg was served from Valkey shared cache!
	fcHandler.mu.Lock()
	callsAfter2 := len(fcHandler.calls)
	fcHandler.mu.Unlock()
	if callsAfter2 != 1 {
		t.Fatalf("expected scenario 2 to hit shared Valkey leg cache (calls=1), but got %d calls", callsAfter2)
	}
}

func TestFlightClawMetroFirstSearchPreference(t *testing.T) {
	gin.SetMode(gin.TestMode)

	// When FlightClaw supports the metro code CHI -> NYC and returns offers,
	// NO constituent airport fan-out (ORD/MDW x JFK/LGA/EWR) should occur!
	fcHandler := &recordingFCHandler{
		metroOffers: []map[string]any{
			{
				"id":             "off_chi_nyc_1",
				"airline":        "United Airlines",
				"airline_code":   "UA",
				"flight_number":  "UA 101",
				"origin":         "ORD",
				"destination":    "EWR",
				"departure_time": "09:00",
				"arrival_time":   "12:00",
				"duration":       "2h",
				"stops":          0,
				"price":          180,
				"currency":       "USD",
			},
		},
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

	intent := &llm.FlightSearchIntent{
		Origin:              "CHI",
		OriginAirports:      []string{"ORD", "MDW"},
		Destination:         "NYC",
		DestinationAirports: []string{"JFK", "LGA", "EWR"},
		DepartureDate:       "2026-12-19",
		CabinClass:          "Economy",
		Passengers:          1,
	}

	results, err := searcher.Search(context.Background(), intent)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(results) != 1 || results[0].ID != "off_chi_nyc_1" {
		t.Fatalf("expected metro-code search result, got %+v", results)
	}

	// Exactly 1 call was made for CHI -> NYC! Constituent fan-out was skipped!
	fcHandler.mu.Lock()
	defer fcHandler.mu.Unlock()
	if len(fcHandler.calls) != 1 {
		t.Fatalf("expected exactly 1 call (metro code), got %d: %+v", len(fcHandler.calls), fcHandler.calls)
	}
	if fcHandler.calls[0].Origin != "CHI" || fcHandler.calls[0].Destination != "NYC" {
		t.Fatalf("expected metro query CHI -> NYC, got %s -> %s", fcHandler.calls[0].Origin, fcHandler.calls[0].Destination)
	}
}

func TestFlightClawSmartHubPruningUnderBudget(t *testing.T) {
	gin.SetMode(gin.TestMode)

	// FlightClaw returns 0 offers for metro CHI -> NYC, requiring constituent fan-out.
	// Preferred airline is AA. ORD is an AA hub, JFK is an AA hub.
	// We set default budget = 4. The fan-out must prioritize AA hubs (ORD -> JFK first)
	// and stop at the call budget limit!
	fcHandler := &recordingFCHandler{
		metroOffers: []map[string]any{}, // empty metro offers triggers fan-out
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

	intent := &llm.FlightSearchIntent{
		Origin:              "CHI",
		OriginAirports:      []string{"ORD", "MDW"},
		Destination:         "NYC",
		DestinationAirports: []string{"JFK", "LGA", "EWR"},
		DepartureDate:       "2026-12-19",
		CabinClass:          "Economy",
		Passengers:          1,
		PreferredAirlines:   []string{"AA"},
	}

	results, err := searcher.Search(context.Background(), intent)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(results) == 0 {
		t.Fatal("expected merged offers from constituent fan-out")
	}

	fcHandler.mu.Lock()
	defer fcHandler.mu.Unlock()

	// 1 metro call (CHI->NYC) + 3 fan-out calls = 4 calls total (hard budget cap = 4)
	if len(fcHandler.calls) > defaultFlightClawPromptCallBudget {
		t.Fatalf("calls %d exceeded hard prompt call budget %d", len(fcHandler.calls), defaultFlightClawPromptCallBudget)
	}

	// Verify ORD -> JFK was prioritized first among constituent pairs because AA hubs at both ORD and JFK!
	if len(fcHandler.calls) < 2 {
		t.Fatalf("expected at least metro call + 1 fan-out call, got %d", len(fcHandler.calls))
	}
	firstConstituent := fcHandler.calls[1]
	if firstConstituent.Origin != "ORD" || firstConstituent.Destination != "JFK" {
		t.Fatalf("expected AA carrier hubs (ORD -> JFK) to be prioritized first, got %s -> %s",
			firstConstituent.Origin, firstConstituent.Destination)
	}
}

func TestFlightSearch_ValkeyDownReturns503(t *testing.T) {
	gin.SetMode(gin.TestMode)

	kv := newMockKVStore()
	kv.failErr = errors.New("valkey cluster down")
	apiHandler := &API{
		Sessions: kv,
		KV:       kv,
	}

	router := gin.New()
	router.POST("/api/llm/flights/search", apiHandler.LLMFlightSearch)

	body := bytes.NewBufferString(`{"prompt":"flights from NYC to LON"}`)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/llm/flights/search", body)
	req.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 Service Unavailable when Valkey is down, got %d: %s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Retry-After") != "5" {
		t.Fatalf("expected Retry-After: 5 header, got %q", rec.Header().Get("Retry-After"))
	}
}

type deadlineCapturingTransport struct {
	mu        sync.Mutex
	deadlines []time.Duration
	inner     http.Handler
}

func (d *deadlineCapturingTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if dl, ok := req.Context().Deadline(); ok {
		d.mu.Lock()
		d.deadlines = append(d.deadlines, time.Until(dl))
		d.mu.Unlock()
	}
	rec := httptest.NewRecorder()
	d.inner.ServeHTTP(rec, req)
	resp := rec.Result()
	resp.Request = req
	return resp, nil
}

func TestFlightClawPerLegTimeout_HeadroomAndEnvOverrides(t *testing.T) {
	gin.SetMode(gin.TestMode)

	runProbe := func(t *testing.T, intent *llm.FlightSearchIntent) []time.Duration {
		t.Helper()
		fcHandler := &recordingFCHandler{
			metroOffers: []map[string]any{{
				"id":            "off_probe_1",
				"airline":       "American Airlines",
				"airline_code":  "AA",
				"flight_number": "AA 1",
				"origin":        "ORD",
				"destination":   "JFK",
				"stops":         0,
				"price":         200,
				"currency":      "USD",
			}},
		}
		tr := &deadlineCapturingTransport{inner: fcHandler}
		kv := newMockKVStore()
		apiHandler := &API{
			Sessions:   kv,
			KV:         kv,
			FlightClaw: flightclaw.NewClient("https://mock.fc.test/mcp", &http.Client{Transport: tr}),
		}
		searcher := &flightClawRequestSearcher{
			api: apiHandler,
			tok: &flightclaw.Token{AccessToken: "mock-token"},
			key: "test-tok-key",
			ttl: 5 * time.Minute,
		}
		if _, err := searcher.Search(context.Background(), intent); err != nil {
			t.Fatalf("unexpected search error: %v", err)
		}
		return tr.deadlines
	}

	t.Run("single airport search gets full prompt time cap headroom", func(t *testing.T) {
		deadlines := runProbe(t, &llm.FlightSearchIntent{
			Origin:        "ORD",
			Destination:   "JFK",
			DepartureDate: "2026-12-19",
			CabinClass:    "Economy",
			Passengers:    1,
		})
		if len(deadlines) == 0 {
			t.Fatal("expected request deadlines to be captured")
		}
		// search_flights is the last call in the MCP handshake and must have > 30s left (35s cap).
		if last := deadlines[len(deadlines)-1]; last < 30*time.Second {
			t.Fatalf("expected single-leg search_flights deadline >= 30s, got %s", last)
		}
	})

	t.Run("metro search gets at least 25s per-leg timeout", func(t *testing.T) {
		deadlines := runProbe(t, &llm.FlightSearchIntent{
			Origin:              "CHI",
			OriginAirports:      []string{"ORD", "MDW"},
			Destination:         "NYC",
			DestinationAirports: []string{"JFK", "LGA", "EWR"},
			DepartureDate:       "2026-12-19",
			CabinClass:          "Economy",
			Passengers:          1,
		})
		if len(deadlines) == 0 {
			t.Fatal("expected request deadlines to be captured")
		}
		if last := deadlines[len(deadlines)-1]; last < 20*time.Second {
			t.Fatalf("expected metro search_flights deadline >= 20s, got %s", last)
		}
	})

	t.Run("FLIGHTCLAW_PER_LEG_TIMEOUT_SECS overrides default per-leg cap", func(t *testing.T) {
		t.Setenv("FLIGHTCLAW_TIME_CAP_SECS", "12")
		t.Setenv("FLIGHTCLAW_PER_LEG_TIMEOUT_SECS", "4")
		deadlines := runProbe(t, &llm.FlightSearchIntent{
			Origin:        "ORD",
			Destination:   "JFK",
			DepartureDate: "2026-12-19",
			CabinClass:    "Economy",
			Passengers:    1,
		})
		if len(deadlines) == 0 {
			t.Fatal("expected request deadlines to be captured")
		}
		if last := deadlines[len(deadlines)-1]; last > 4500*time.Millisecond || last < 2*time.Second {
			t.Fatalf("expected search_flights deadline ~4s from env override, got %s", last)
		}
	})
}
