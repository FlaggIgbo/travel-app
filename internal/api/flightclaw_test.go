package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"travel-app/internal/flightclaw"
	"travel-app/internal/llm"
)

func TestFlightClawInAppOAuthAndLiveSearchFlow(t *testing.T) {
	gin.SetMode(gin.TestMode)

	const fcBaseURL = "https://mock.flightclaw.test"
	fcHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/.well-known/oauth-protected-resource/mcp":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"authorization_servers": []string{fcBaseURL},
			})
		case "/.well-known/oauth-authorization-server":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"issuer":                 fcBaseURL,
				"authorization_endpoint": fcBaseURL + "/oauth/authorize",
				"token_endpoint":         fcBaseURL + "/oauth/token",
				"registration_endpoint":  fcBaseURL + "/oauth/register",
			})
		case "/oauth/register":
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{"client_id": "fc-test-client"})
		case "/oauth/token":
			_ = r.ParseForm()
			if r.FormValue("code") != "fc-code-123" || r.FormValue("code_verifier") == "" {
				http.Error(w, "invalid code or verifier", http.StatusBadRequest)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"access_token":  "fc-live-token",
				"refresh_token": "fc-live-refresh",
				"token_type":    "Bearer",
				"expires_in":    3600,
			})
		case "/mcp":
			if r.Header.Get("Authorization") != "Bearer fc-live-token" {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			var rpc struct {
				ID     any    `json:"id"`
				Method string `json:"method"`
			}
			_ = json.NewDecoder(r.Body).Decode(&rpc)
			switch rpc.Method {
			case "initialize":
				w.Header().Set("Mcp-Session-Id", "fc-sess-1")
				_ = json.NewEncoder(w).Encode(map[string]any{
					"jsonrpc": "2.0",
					"id":      rpc.ID,
					"result":  map[string]any{"protocolVersion": "2025-03-26"},
				})
			case "notifications/initialized":
				w.WriteHeader(http.StatusAccepted)
			case "tools/call":
				_ = json.NewEncoder(w).Encode(map[string]any{
					"jsonrpc": "2.0",
					"id":      rpc.ID,
					"result": map[string]any{
						"content": []map[string]any{
							{
								"type": "text",
								"text": `{"offers":[{"id":"off_live_1","airline":"United Airlines","airline_code":"UA","flight_number":"UA 14","origin":"EWR","destination":"LHR","departure_time":"19:00","arrival_time":"07:15","duration":"7h 15m","stops":0,"price":515,"currency":"USD"}]}`,
							},
						},
					},
				})
			}
		default:
			http.NotFound(w, r)
		}
	})

	fcHTTPClient := &http.Client{Transport: handlerRoundTripper{handler: fcHandler}}
	apiHandler := &API{
		OAuth:      &OAuthConfig{BaseURL: "http://localhost:8080"},
		FlightClaw: flightclaw.NewClient(fcBaseURL+"/mcp", fcHTTPClient),
	}

	router := gin.New()
	router.GET("/api/auth/flightclaw", apiHandler.FlightClawStart)
	router.GET("/api/auth/flightclaw/callback", apiHandler.FlightClawCallback)
	router.GET("/api/auth/flightclaw/status", apiHandler.FlightClawStatus)
	router.POST("/api/auth/flightclaw/disconnect", apiHandler.FlightClawDisconnect)
	router.POST("/api/llm/flights/search", apiHandler.LLMFlightSearch)

	// 1. Start OAuth flow
	startRec := httptest.NewRecorder()
	startReq := httptest.NewRequest(http.MethodGet, "/api/auth/flightclaw?next=/", nil)
	router.ServeHTTP(startRec, startReq)
	if startRec.Code != http.StatusFound {
		t.Fatalf("expected 302 from start, got %d", startRec.Code)
	}
	loc := startRec.Header().Get("Location")
	parsedLoc, err := url.Parse(loc)
	if err != nil {
		t.Fatalf("invalid redirect location %q: %v", loc, err)
	}
	state := parsedLoc.Query().Get("state")
	if state == "" || parsedLoc.Query().Get("code_challenge_method") != "S256" {
		t.Fatalf("missing state or PKCE in redirect URL: %s", loc)
	}

	// 2. Callback with state cookie + code
	cbRec := httptest.NewRecorder()
	cbReq := httptest.NewRequest(http.MethodGet, "/api/auth/flightclaw/callback?code=fc-code-123&state="+url.QueryEscape(state), nil)
	for _, ck := range startRec.Result().Cookies() {
		cbReq.AddCookie(ck)
	}
	router.ServeHTTP(cbRec, cbReq)
	if cbRec.Code != http.StatusFound || !strings.Contains(cbRec.Header().Get("Location"), "flightclaw=connected") {
		t.Fatalf("unexpected callback response: %d loc=%q", cbRec.Code, cbRec.Header().Get("Location"))
	}

	var anonCookie *http.Cookie
	for _, ck := range cbRec.Result().Cookies() {
		if ck.Name == FlightClawAnonCookieName {
			anonCookie = ck
		}
	}
	if anonCookie == nil || anonCookie.Value == "" {
		t.Fatalf("expected %s cookie to be set for anonymous user", FlightClawAnonCookieName)
	}

	// 3. Status should report connected
	statusRec := httptest.NewRecorder()
	statusReq := httptest.NewRequest(http.MethodGet, "/api/auth/flightclaw/status", nil)
	statusReq.AddCookie(anonCookie)
	router.ServeHTTP(statusRec, statusReq)
	var statusBody struct {
		Connected bool `json:"connected"`
	}
	_ = json.Unmarshal(statusRec.Body.Bytes(), &statusBody)
	if !statusBody.Connected {
		t.Fatalf("expected connected=true, got %s", statusRec.Body.String())
	}

	// 4. Flight search should return live FlightClaw offer
	searchPayload := `{"origin":"EWR","destination":"LHR","departureDate":"2026-07-01","cabinClass":"Economy","passengers":2}`
	searchRec := httptest.NewRecorder()
	searchReq := httptest.NewRequest(http.MethodPost, "/api/llm/flights/search", bytes.NewBufferString(searchPayload))
	searchReq.Header.Set("Content-Type", "application/json")
	searchReq.AddCookie(anonCookie)
	router.ServeHTTP(searchRec, searchReq)
	if searchRec.Code != http.StatusOK {
		t.Fatalf("expected 200 from search, got %d: %s", searchRec.Code, searchRec.Body.String())
	}
	var searchResp llm.LLMSearchResponse
	if err := json.Unmarshal(searchRec.Body.Bytes(), &searchResp); err != nil {
		t.Fatalf("failed to decode search response: %v", err)
	}
	if searchResp.Source != "flightclaw" || len(searchResp.Results) != 1 || searchResp.Results[0].ID != "off_live_1" {
		t.Fatalf("expected live flightclaw result, got source=%q results=%+v", searchResp.Source, searchResp.Results)
	}

	// 5. Disconnect and verify unauthenticated response (no fabricated flights, KAYAK URL + exact IATA codes)
	discRec := httptest.NewRecorder()
	discReq := httptest.NewRequest(http.MethodPost, "/api/auth/flightclaw/disconnect", nil)
	discReq.AddCookie(anonCookie)
	router.ServeHTTP(discRec, discReq)
	if discRec.Code != http.StatusOK {
		t.Fatalf("expected 200 from disconnect, got %d", discRec.Code)
	}

	cityPayload := `{"origin":"New York City","destination":"Chicago","departureDate":"2026-12-19","cabinClass":"Economy","passengers":1}`
	fallbackRec := httptest.NewRecorder()
	fallbackReq := httptest.NewRequest(http.MethodPost, "/api/llm/flights/search", bytes.NewBufferString(cityPayload))
	fallbackReq.Header.Set("Content-Type", "application/json")
	fallbackReq.AddCookie(anonCookie)
	router.ServeHTTP(fallbackRec, fallbackReq)
	var fallbackResp llm.LLMSearchResponse
	_ = json.Unmarshal(fallbackRec.Body.Bytes(), &fallbackResp)
	if fallbackResp.Source != "route_directory" || len(fallbackResp.Results) == 0 {
		t.Fatalf("expected source=route_directory with valid operating routes, got source=%q len=%d", fallbackResp.Source, len(fallbackResp.Results))
	}
	for _, r := range fallbackResp.Results {
		if r.Price != 0 {
			t.Fatalf("expected route_directory result to have Price=0 (no synthetic price), got %v", r.Price)
		}
		if !strings.HasPrefix(r.PartnerURL, "https://www.kayak.com/flights/") || !strings.Contains(r.PartnerURL, "fs=airlines%3D~"+r.AirlineCode) {
			t.Fatalf("expected KAYAK URL with airline filter on route result, got %q", r.PartnerURL)
		}
	}
	if fallbackResp.QueryIntent.Origin != "NYC" || fallbackResp.QueryIntent.Destination != "CHI" {
		t.Fatalf("expected resolved metro codes NYC -> CHI, got %s -> %s", fallbackResp.QueryIntent.Origin, fallbackResp.QueryIntent.Destination)
	}
	if len(fallbackResp.QueryIntent.OriginAirports) < 3 || len(fallbackResp.QueryIntent.DestinationAirports) < 2 {
		t.Fatalf("expected constituent airports for NYC/CHI, got %v -> %v", fallbackResp.QueryIntent.OriginAirports, fallbackResp.QueryIntent.DestinationAirports)
	}
	if !strings.HasPrefix(fallbackResp.PartnerURL, "https://www.kayak.com/flights/NYC-CHI/2026-12-19") {
		t.Fatalf("expected KAYAK partner URL, got %q", fallbackResp.PartnerURL)
	}
}

func TestOffersToFlightResults_SkipsBogusAirlineAndUnknownStopsOnKayak(t *testing.T) {
	intent := &llm.FlightSearchIntent{
		Origin:        "NYC",
		Destination:   "ORD",
		DepartureDate: "2026-12-19",
		Passengers:    1,
		CarryOnBags:   1,
	}
	offers := []flightclaw.FlightOffer{{
		ID:          "nto_1",
		Airline:     "Airline",
		AirlineCode: "",
		Origin:      "NYC",
		Destination: "ORD",
		Duration:    "15h 59m",
		Stops:       -1,
		Price:       178.5,
		Currency:    "GBP",
		CabinClass:  "Economy",
	}}
	results := offersToFlightResults(offers, intent)
	if len(results) != 1 {
		t.Fatalf("expected 1 result, got %d", len(results))
	}
	r := results[0]
	if strings.Contains(r.PartnerURL, "airlines%3D~") || strings.Contains(r.PartnerURL, "stops%3D0") {
		t.Fatalf("expected no bogus airline/stops filter on KAYAK URL, got %q", r.PartnerURL)
	}
	for _, tag := range r.Tags {
		if tag == "Nonstop" {
			t.Fatalf("did not expect Nonstop tag for unknown stops, got tags=%v", r.Tags)
		}
	}
	if strings.Contains(r.LLMRecommendationReason, "-1") || strings.Contains(r.LLMRecommendationReason, "on Airline") {
		t.Fatalf("unexpected placeholder reasoning: %q", r.LLMRecommendationReason)
	}
}

func TestFlightClawStatusVerifyProbeStatesAndCaching(t *testing.T) {
	gin.SetMode(gin.TestMode)

	const fcBaseURL = "https://mock.flightclaw.test"
	mode := "ok"
	initCalls := 0
	fcHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		initCalls++
		switch mode {
		case "ok":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"jsonrpc": "2.0",
				"id":      1,
				"result":  map[string]any{"protocolVersion": "2025-03-26"},
			})
		case "unauthorized":
			http.Error(w, "unauthorized", http.StatusUnauthorized)
		case "down":
			http.Error(w, "bad gateway", http.StatusBadGateway)
		}
	})

	fcClient := flightclaw.NewClient(fcBaseURL+"/mcp", &http.Client{Transport: handlerRoundTripper{handler: fcHandler}})
	apiHandler := &API{
		OAuth:      &OAuthConfig{BaseURL: "http://localhost:8080"},
		FlightClaw: fcClient,
	}
	router := gin.New()
	router.GET("/api/auth/flightclaw/status", apiHandler.FlightClawStatus)

	sid := "probe-test-sid-1"
	anonCookie := &http.Cookie{Name: FlightClawAnonCookieName, Value: sid}
	tokenKey := flightClawTokenKeyPrefix + "sid:" + sid
	_ = apiHandler.saveFlightClawToken(tokenKey, &flightclaw.Token{AccessToken: "tok-1"}, flightClawAnonTokenTTL)
	defer apiHandler.clearFlightClawTokenAndStatus(tokenKey)

	callStatus := func(query string) map[string]any {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/api/auth/flightclaw/status"+query, nil)
		req.AddCookie(anonCookie)
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
		}
		var out map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return out
	}

	// 1. Verified OK & cached on second call
	res1 := callStatus("?verify=true")
	if res1["status"] != "connected" || res1["connected"] != true || initCalls != 1 {
		t.Fatalf("expected connected (1 call), got %+v (calls=%d)", res1, initCalls)
	}
	res2 := callStatus("?verify=true")
	if res2["status"] != "connected" || initCalls != 1 {
		t.Fatalf("expected cached connected (still 1 call), got %+v (calls=%d)", res2, initCalls)
	}

	// 2. Force recheck when upstream is down -> unreachable
	mode = "down"
	res3 := callStatus("?verify=true&force=true")
	if res3["status"] != "unreachable" || res3["connected"] != false {
		t.Fatalf("expected unreachable, got %+v", res3)
	}

	// 3. Force recheck when token rejected -> expired and token cleared from store
	mode = "unauthorized"
	res4 := callStatus("?verify=true&force=true")
	if res4["status"] != "expired" || res4["connected"] != false {
		t.Fatalf("expected expired, got %+v", res4)
	}
	if raw, _ := apiHandler.kvStore().GetValue(tokenKey); raw != "" {
		t.Fatalf("expected dead token to be cleared after 401, still had %q", raw)
	}
}
