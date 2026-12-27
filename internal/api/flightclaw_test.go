package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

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
	searchPayload := `{"origin":"EWR","destination":"LHR","departureDate":"2027-07-01","cabinClass":"Economy","passengers":2}`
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

	cityPayload := `{"origin":"New York City","destination":"Chicago","departureDate":"2027-07-19","cabinClass":"Economy","passengers":1}`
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
	if !strings.HasPrefix(fallbackResp.PartnerURL, "https://www.kayak.com/flights/NYC-CHI/2027-07-19") {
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

func TestFlightClawStatusValkeyPresenceAndTTL(t *testing.T) {
	gin.SetMode(gin.TestMode)

	apiHandler := &API{
		OAuth: &OAuthConfig{BaseURL: "http://localhost:8080"},
	}
	router := gin.New()
	router.GET("/api/auth/flightclaw/status", apiHandler.FlightClawStatus)

	callStatus := func(cookies ...*http.Cookie) map[string]any {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/api/auth/flightclaw/status", nil)
		for _, ck := range cookies {
			req.AddCookie(ck)
		}
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
		}
		var out map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return out
	}

	// 1. Never connected (no cookie, no token) -> disconnected
	res1 := callStatus()
	if res1["status"] != "disconnected" || res1["connected"] != false {
		t.Fatalf("expected disconnected, got %+v", res1)
	}

	sid := "ttl-test-sid-1"
	anonCookie := &http.Cookie{Name: FlightClawAnonCookieName, Value: sid}
	tokenKey := flightClawTokenKeyPrefix + "sid:" + sid

	// 2. Token present in Valkey -> connected
	if err := apiHandler.saveFlightClawToken(tokenKey, &flightclaw.Token{AccessToken: "tok-1"}, flightClawTokenTTL); err != nil {
		t.Fatalf("saveFlightClawToken failed: %v", err)
	}
	defer apiHandler.clearFlightClawToken(tokenKey)

	res2 := callStatus(anonCookie)
	if res2["status"] != "connected" || res2["connected"] != true {
		t.Fatalf("expected connected, got %+v", res2)
	}

	// 3. Token missing from Valkey (TTL expired) while sid cookie remains -> expired (reconnect required)
	apiHandler.clearFlightClawToken(tokenKey)
	res3 := callStatus(anonCookie)
	if res3["status"] != "expired" || res3["connected"] != false {
		t.Fatalf("expected expired, got %+v", res3)
	}

	// 4. Default token TTL is 5 minutes
	if flightClawTokenTTL != 5*time.Minute {
		t.Fatalf("expected flightClawTokenTTL = 5m, got %v", flightClawTokenTTL)
	}
}

func TestFlightClawCreateCheckoutEndpoint(t *testing.T) {
	gin.SetMode(gin.TestMode)

	const fcBaseURL = "https://mock.flightclaw.test"
	var gotCallArgs map[string]any
	var returnValidationErr bool
	fcHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/mcp" {
			http.NotFound(w, r)
			return
		}
		if r.Header.Get("Authorization") != "Bearer fc-live-token" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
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
			w.Header().Set("Mcp-Session-Id", "fc-co-sess")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"jsonrpc": "2.0",
				"id":      rpc.ID,
				"result":  map[string]any{"protocolVersion": "2025-03-26"},
			})
		case "notifications/initialized":
			w.WriteHeader(http.StatusAccepted)
		case "tools/call":
			args, _ := rpc.Params["arguments"].(map[string]any)
			gotCallArgs = args
			offerID, _ := args["offer_id"].(string)
			if returnValidationErr {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"jsonrpc": "2.0",
					"id":      rpc.ID,
					"result": map[string]any{
						"isError": true,
						"content": []map[string]any{{
							"type": "text",
							"text": "Fix these passenger details, then call create_checkout again: passengers[0].nationality is required for this airline: a 2-letter country code, e.g. GB",
						}},
					},
				})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"jsonrpc": "2.0",
				"id":      rpc.ID,
				"result": map[string]any{
					"content": []map[string]any{{
						"type": "text",
						"text": `{"checkout_id":"chk_live_1","checkout_url":"https://checkout.flightclaw.com/session/` + offerID + `","total_amount":542.00,"total_currency":"USD"}`,
					}},
				},
			})
		}
	})

	kv := newMockKVStore()
	apiHandler := &API{
		Sessions:   kv,
		KV:         kv,
		FlightClaw: flightclaw.NewClient(fcBaseURL+"/mcp", &http.Client{Transport: handlerRoundTripper{handler: fcHandler}}),
	}

	router := gin.New()
	router.POST("/api/flightclaw/checkout", apiHandler.FlightClawCreateCheckout)

	// 1. Disconnected visitor -> 401 flightclaw_not_connected
	unauthRec := httptest.NewRecorder()
	unauthReq := httptest.NewRequest(http.MethodPost, "/api/flightclaw/checkout", bytes.NewBufferString(`{"offerId":"off_1","savedTravelers":["ada"]}`))
	unauthReq.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(unauthRec, unauthReq)
	if unauthRec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 when disconnected, got %d: %s", unauthRec.Code, unauthRec.Body.String())
	}

	// 2. Connected visitor -> 200 with hosted checkout URL
	sid := "checkout-sid-1"
	anonCookie := &http.Cookie{Name: FlightClawAnonCookieName, Value: sid}
	tokenKey := flightClawTokenKeyPrefix + "sid:" + sid
	if err := apiHandler.saveFlightClawToken(tokenKey, &flightclaw.Token{AccessToken: "fc-live-token"}, flightClawTokenTTL); err != nil {
		t.Fatalf("saveFlightClawToken failed: %v", err)
	}
	defer apiHandler.clearFlightClawToken(tokenKey)

	okBody := `{"offerId":"off_live_1","passengers":[{"givenName":"Ada","familyName":"Lovelace","bornOn":"1990-01-01","gender":"f","title":"ms","nationality":"gb","email":"ada@example.com","phoneNumber":"+15551234567"}]}`
	okRec := httptest.NewRecorder()
	okReq := httptest.NewRequest(http.MethodPost, "/api/flightclaw/checkout", bytes.NewBufferString(okBody))
	okReq.Header.Set("Content-Type", "application/json")
	okReq.AddCookie(anonCookie)
	router.ServeHTTP(okRec, okReq)
	if okRec.Code != http.StatusOK {
		t.Fatalf("expected 200 from checkout, got %d: %s", okRec.Code, okRec.Body.String())
	}
	var out flightclaw.CheckoutResult
	if err := json.Unmarshal(okRec.Body.Bytes(), &out); err != nil {
		t.Fatalf("failed to decode checkout response: %v", err)
	}
	if out.CheckoutURL != "https://checkout.flightclaw.com/session/off_live_1" || out.TotalAmount != 542.0 {
		t.Fatalf("unexpected checkout response: %+v", out)
	}
	gotPax, ok := gotCallArgs["passengers"].([]any)
	if !ok || len(gotPax) != 1 {
		t.Fatalf("expected 1 passenger sent to FlightClaw, got %#v", gotCallArgs["passengers"])
	}
	if firstPax, ok := gotPax[0].(map[string]any); !ok || firstPax["nationality"] != "GB" {
		t.Fatalf("expected normalized nationality GB sent to FlightClaw, got %#v", gotPax[0])
	}

	// 3. Invalid payload missing passenger info -> 400
	badRec := httptest.NewRecorder()
	badReq := httptest.NewRequest(http.MethodPost, "/api/flightclaw/checkout", bytes.NewBufferString(`{"offerId":"off_live_1"}`))
	badReq.Header.Set("Content-Type", "application/json")
	badReq.AddCookie(anonCookie)
	router.ServeHTTP(badRec, badReq)
	if badRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 when missing passenger info, got %d", badRec.Code)
	}

	// 4. Invalid nationality code (not ISO-2) -> 400
	badNatBody := `{"offerId":"off_live_1","passengers":[{"givenName":"Ada","familyName":"Lovelace","bornOn":"1990-01-01","nationality":"GBR","email":"ada@example.com","phoneNumber":"+15551234567"}]}`
	badNatRec := httptest.NewRecorder()
	badNatReq := httptest.NewRequest(http.MethodPost, "/api/flightclaw/checkout", bytes.NewBufferString(badNatBody))
	badNatReq.Header.Set("Content-Type", "application/json")
	badNatReq.AddCookie(anonCookie)
	router.ServeHTTP(badNatRec, badNatReq)
	if badNatRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid nationality code, got %d: %s", badNatRec.Code, badNatRec.Body.String())
	}

	// 5. FlightClaw passenger validation error -> 422 invalid_passenger_details
	returnValidationErr = true
	valBody := `{"offerId":"off_live_1","passengers":[{"givenName":"Ada","familyName":"Lovelace","bornOn":"1990-01-01","email":"ada@example.com","phoneNumber":"+15551234567"}]}`
	valRec := httptest.NewRecorder()
	valReq := httptest.NewRequest(http.MethodPost, "/api/flightclaw/checkout", bytes.NewBufferString(valBody))
	valReq.Header.Set("Content-Type", "application/json")
	valReq.AddCookie(anonCookie)
	router.ServeHTTP(valRec, valReq)
	returnValidationErr = false
	if valRec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422 for FlightClaw passenger validation error, got %d: %s", valRec.Code, valRec.Body.String())
	}
	var valResp map[string]any
	if err := json.Unmarshal(valRec.Body.Bytes(), &valResp); err != nil {
		t.Fatalf("failed to decode 422 response: %v", err)
	}
	if valResp["code"] != "invalid_passenger_details" {
		t.Fatalf("expected code invalid_passenger_details, got %#v", valResp["code"])
	}
	if msg, _ := valResp["error"].(string); !strings.Contains(msg, "nationality is required") {
		t.Fatalf("expected error to mention nationality is required, got %q", msg)
	}
}

func TestOffersToFlightResults_RoundTripLegsAndNonstopGuard(t *testing.T) {
	intent := &llm.FlightSearchIntent{
		Origin:        "JFK",
		Destination:   "LHR",
		DepartureDate: "2027-06-10",
		ReturnDate:    "2027-06-17",
		TripType:      "roundtrip",
		Passengers:    1,
	}
	offers := []flightclaw.FlightOffer{{
		ID:            "off_rt_1",
		Airline:       "Delta Air Lines",
		AirlineCode:   "DL",
		FlightNumber:  "DL 2",
		Origin:        "JFK",
		Destination:   "LHR",
		DepartureDate: "2027-06-10",
		DepartureTime: "18:30",
		ArrivalDate:   "2027-06-11",
		ArrivalTime:   "06:45",
		Duration:      "7h 15m",
		Stops:         0,
		Price:         640,
		Currency:      "USD",
		CabinClass:    "Economy",
		Legs: []flightclaw.FlightLeg{
			{
				Airline:       "Delta Air Lines",
				AirlineCode:   "DL",
				FlightNumber:  "DL 2",
				Origin:        "JFK",
				Destination:   "LHR",
				DepartureDate: "2027-06-10",
				DepartureTime: "18:30",
				ArrivalDate:   "2027-06-11",
				ArrivalTime:   "06:45",
				Duration:      "7h 15m",
				Stops:         0,
			},
			{
				Airline:       "Delta Air Lines",
				AirlineCode:   "DL",
				FlightNumber:  "DL 3",
				Origin:        "LHR",
				Destination:   "JFK",
				DepartureDate: "2027-06-17",
				DepartureTime: "10:15",
				ArrivalDate:   "2027-06-17",
				ArrivalTime:   "14:40",
				Duration:      "8h 25m",
				Stops:         1,
				StopAirports:  []string{"BOS"},
			},
		},
	}}

	results := offersToFlightResults(offers, intent)
	if len(results) != 1 {
		t.Fatalf("expected 1 result, got %d", len(results))
	}
	r := results[0]
	if len(r.Legs) != 2 {
		t.Fatalf("expected 2 legs on FlightResult, got %d", len(r.Legs))
	}
	if r.Legs[1].Origin != "LHR" || r.Legs[1].Destination != "JFK" || r.Legs[1].DepartureTime != "10:15" || r.Legs[1].Stops != 1 {
		t.Fatalf("unexpected return leg: %+v", r.Legs[1])
	}
	for _, tag := range r.Tags {
		if tag == "Nonstop" {
			t.Fatalf("did not expect Nonstop tag when return leg has 1 stop, got %v", r.Tags)
		}
	}
	if strings.Contains(r.PartnerURL, "stops%3D0") {
		t.Fatalf("did not expect stops=0 KAYAK filter when return leg has 1 stop, got %q", r.PartnerURL)
	}
	if !strings.Contains(r.LLMRecommendationReason, "round-trip") {
		t.Fatalf("expected round-trip in recommendation reason, got %q", r.LLMRecommendationReason)
	}
}
