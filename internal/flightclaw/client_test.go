package flightclaw

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type roundTripperFunc func(*http.Request) (*http.Response, error)

func (f roundTripperFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func inMemoryHTTPClient(h http.Handler) *http.Client {
	return &http.Client{
		Transport: roundTripperFunc(func(req *http.Request) (*http.Response, error) {
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			return rec.Result(), nil
		}),
	}
}

func TestOAuthDiscoveryRegistrationAndExchange(t *testing.T) {
	const baseURL = "https://mock.flightclaw.test"
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/.well-known/oauth-protected-resource/mcp":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"authorization_servers": []string{baseURL},
			})
		case "/.well-known/oauth-authorization-server":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"issuer":                 baseURL,
				"authorization_endpoint": baseURL + "/oauth/authorize",
				"token_endpoint":         baseURL + "/oauth/token",
				"registration_endpoint":  baseURL + "/oauth/register",
				"scopes_supported":       []string{"flights:read", "flights:book"},
			})
		case "/oauth/register":
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"client_id": "fc-dyn-client-123",
			})
		case "/oauth/token":
			if err := r.ParseForm(); err != nil {
				http.Error(w, "bad form", http.StatusBadRequest)
				return
			}
			if r.FormValue("grant_type") == "authorization_code" {
				if r.FormValue("code_verifier") == "" || r.FormValue("client_id") != "fc-dyn-client-123" {
					http.Error(w, "missing pkce or client_id", http.StatusBadRequest)
					return
				}
				_ = json.NewEncoder(w).Encode(map[string]any{
					"access_token":  "fc-access-abc",
					"refresh_token": "fc-refresh-xyz",
					"token_type":    "Bearer",
					"expires_in":    3600,
				})
				return
			}
			if r.FormValue("grant_type") == "refresh_token" && r.FormValue("refresh_token") == "fc-refresh-xyz" {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"access_token": "fc-access-refreshed",
					"token_type":   "Bearer",
					"expires_in":   3600,
				})
				return
			}
			http.Error(w, "unsupported grant", http.StatusBadRequest)
		default:
			http.NotFound(w, r)
		}
	})

	client := NewClient(baseURL+"/mcp", inMemoryHTTPClient(handler))
	verifier, err := GeneratePKCEVerifier()
	if err != nil {
		t.Fatalf("GeneratePKCEVerifier failed: %v", err)
	}

	authURL, reg, err := client.BuildAuthorizeURL(context.Background(), "http://localhost:8080/api/auth/flightclaw/callback", "state-1", verifier)
	if err != nil {
		t.Fatalf("BuildAuthorizeURL failed: %v", err)
	}
	if reg.ClientID != "fc-dyn-client-123" {
		t.Fatalf("unexpected client_id: %q", reg.ClientID)
	}
	if !strings.Contains(authURL, "code_challenge_method=S256") || !strings.Contains(authURL, "state=state-1") {
		t.Fatalf("unexpected authorize URL: %s", authURL)
	}

	tok, err := client.ExchangeCode(context.Background(), "http://localhost:8080/api/auth/flightclaw/callback", "code-99", verifier, reg.ClientID, reg.ClientSecret)
	if err != nil {
		t.Fatalf("ExchangeCode failed: %v", err)
	}
	if tok.AccessToken != "fc-access-abc" || tok.RefreshToken != "fc-refresh-xyz" {
		t.Fatalf("unexpected token: %+v", tok)
	}

	refreshed, err := client.RefreshToken(context.Background(), tok)
	if err != nil {
		t.Fatalf("RefreshToken failed: %v", err)
	}
	if refreshed.AccessToken != "fc-access-refreshed" || refreshed.RefreshToken != "fc-refresh-xyz" {
		t.Fatalf("unexpected refreshed token: %+v", refreshed)
	}
}

func TestSearchFlightsMCPStreamableHTTP(t *testing.T) {
	const baseURL = "https://mock.flightclaw.test"
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer valid-token" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		var req jsonRPCRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "bad json", http.StatusBadRequest)
			return
		}

		switch req.Method {
		case "initialize":
			w.Header().Set("Mcp-Session-Id", "sess-42")
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"jsonrpc": "2.0",
				"id":      req.ID,
				"result": map[string]any{
					"protocolVersion": "2025-03-26",
				},
			})
		case "notifications/initialized":
			w.WriteHeader(http.StatusAccepted)
		case "tools/call":
			if r.Header.Get("Mcp-Session-Id") != "sess-42" {
				http.Error(w, "missing session id", http.StatusBadRequest)
				return
			}
			w.Header().Set("Content-Type", "text/event-stream")
			duffelPayload := `{"offers":[{"id":"off_123","total_amount":"489.50","total_currency":"USD","owner":{"name":"Delta Air Lines","iata_code":"DL"},"slices":[{"duration":"PT7H15M","origin":{"iata_code":"JFK"},"destination":{"iata_code":"LHR"},"segments":[{"departing_at":"2026-06-10T18:30:00","arriving_at":"2026-06-11T06:45:00","origin":{"iata_code":"JFK"},"destination":{"iata_code":"LHR"},"marketing_carrier":{"name":"Delta Air Lines","iata_code":"DL"},"marketing_carrier_flight_number":"2"}]}]}]}`
			rpc := map[string]any{
				"jsonrpc": "2.0",
				"id":      req.ID,
				"result": map[string]any{
					"content": []map[string]any{
						{"type": "text", "text": duffelPayload},
					},
				},
			}
			raw, _ := json.Marshal(rpc)
			_, _ = w.Write([]byte("event: message\ndata: " + string(raw) + "\n\n"))
		default:
			http.NotFound(w, r)
		}
	})

	client := NewClient(baseURL+"/mcp", inMemoryHTTPClient(handler))

	// Unauthorized token returns ErrUnauthorized
	if _, err := client.SearchFlights(context.Background(), "bad-token", SearchParams{Origin: "JFK", Destination: "LHR", DepartureDate: "2026-06-10"}); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("expected ErrUnauthorized, got %v", err)
	}

	maxConn := 0
	offers, err := client.SearchFlights(context.Background(), "valid-token", SearchParams{
		Origin:         "JFK",
		Destination:    "LHR",
		DepartureDate:  "2026-06-10",
		CabinClass:     "Economy",
		Adults:         2,
		MaxConnections: &maxConn,
	})
	if err != nil {
		t.Fatalf("SearchFlights failed: %v", err)
	}
	if len(offers) != 1 {
		t.Fatalf("expected 1 offer, got %d", len(offers))
	}
	o := offers[0]
	if o.ID != "off_123" || o.Airline != "Delta Air Lines" || o.FlightNumber != "DL 2" || o.Price != 489.50 || o.Duration != "7h 15m" || o.Stops != 0 {
		t.Fatalf("unexpected offer: %+v", o)
	}
}

func TestMapCabinClass(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"", "ECONOMY"},
		{"Economy", "ECONOMY"},
		{"Premium Economy", "PREMIUM_ECONOMY"},
		{"premium_economy", "PREMIUM_ECONOMY"},
		{"Business", "BUSINESS"},
		{"First", "FIRST"},
		{"First Class", "FIRST"},
	}
	for _, tc := range cases {
		if got := mapCabinClass(tc.in); got != tc.want {
			t.Fatalf("mapCabinClass(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestParseOffersJSON_SparseOfferDoesNotFabricateAIOrNonstop(t *testing.T) {
	raw := []byte(`{"offers":[{"id":"nto_abc_0","price":178.5,"currency":"GBP","duration":"15h 59m"}, {"id":"empty_offer"}]}`)
	offers := parseOffersJSON(raw, SearchParams{Origin: "NYC", Destination: "ORD", DepartureDate: "2026-12-19"})
	if len(offers) != 1 {
		t.Fatalf("expected 1 meaningful offer (empty dropped), got %d: %+v", len(offers), offers)
	}
	o := offers[0]
	if o.Airline != "Airline" {
		t.Fatalf("expected fallback airline 'Airline', got %q", o.Airline)
	}
	if o.AirlineCode != "" {
		t.Fatalf("expected empty AirlineCode (not fabricated 'AI'), got %q", o.AirlineCode)
	}
	if o.FlightNumber != "" {
		t.Fatalf("expected empty FlightNumber, got %q", o.FlightNumber)
	}
	if o.Stops != -1 {
		t.Fatalf("expected unknown stops (-1), got %d", o.Stops)
	}
	if o.Currency != "GBP" || o.Price != 178.5 {
		t.Fatalf("unexpected price/currency: %.2f %s", o.Price, o.Currency)
	}
}

func TestParseOffersJSON_NestedPriceCarrierAndOutboundLeg(t *testing.T) {
	raw := []byte(`{
		"currency": "GBP",
		"results": [{
			"id": "nto_nested_1",
			"price": {"amount": "210.25"},
			"carrier": {"name": "United Airlines", "code": "UA"},
			"outbound": {
				"duration_minutes": 183,
				"segments": [
					{"origin": {"code": "EWR"}, "destination": {"code": "DTW"}, "departure_at": "2026-12-19T08:15:00", "arrival_at": "2026-12-19T10:00:00", "flight_number": "1234"},
					{"origin": {"code": "DTW"}, "destination": {"code": "ORD"}, "departure_at": "2026-12-19T11:00:00", "arrival_at": "2026-12-19T11:18:00", "flight_number": "567"}
				]
			}
		}]
	}`)
	offers := parseOffersJSON(raw, SearchParams{Origin: "NYC", Destination: "ORD", DepartureDate: "2026-12-19"})
	if len(offers) != 1 {
		t.Fatalf("expected 1 offer, got %d", len(offers))
	}
	o := offers[0]
	if o.Price != 210.25 || o.Currency != "GBP" {
		t.Fatalf("unexpected price/currency: %.2f %s", o.Price, o.Currency)
	}
	if o.Airline != "United Airlines" || o.AirlineCode != "UA" || o.FlightNumber != "UA 1234" {
		t.Fatalf("unexpected carrier: %+v", o)
	}
	if o.Origin != "EWR" || o.Destination != "ORD" || o.DepartureTime != "08:15" || o.ArrivalTime != "11:18" {
		t.Fatalf("unexpected route/times: %+v", o)
	}
	if o.Duration != "3h 3m" || o.Stops != 1 || len(o.StopAirports) != 1 || o.StopAirports[0] != "DTW" {
		t.Fatalf("unexpected duration/stops: %+v", o)
	}
}

func TestCheckConnection(t *testing.T) {
	const baseURL = "https://mock.flightclaw.test"
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer good-token" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		var req jsonRPCRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		if req.Method != "initialize" {
			t.Fatalf("expected initialize only, got %q", req.Method)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"jsonrpc": "2.0",
			"id":      req.ID,
			"result":  map[string]any{"protocolVersion": "2025-03-26"},
		})
	})

	client := NewClient(baseURL+"/mcp", inMemoryHTTPClient(handler))
	if err := client.CheckConnection(context.Background(), ""); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("expected ErrUnauthorized for empty token, got %v", err)
	}
	if err := client.CheckConnection(context.Background(), "bad-token"); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("expected ErrUnauthorized for bad token, got %v", err)
	}
	if err := client.CheckConnection(context.Background(), "good-token"); err != nil {
		t.Fatalf("expected nil for good token, got %v", err)
	}
}

func TestCreateCheckout(t *testing.T) {
	const baseURL = "https://mock.flightclaw.test"
	var gotArgs map[string]any
	var returnValidationError bool

	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tok-checkout" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		var req struct {
			ID     any            `json:"id"`
			Method string         `json:"method"`
			Params map[string]any `json:"params"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		switch req.Method {
		case "initialize":
			w.Header().Set("Mcp-Session-Id", "sess-co-1")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"jsonrpc": "2.0",
				"id":      req.ID,
				"result":  map[string]any{"protocolVersion": "2025-03-26"},
			})
		case "notifications/initialized":
			w.WriteHeader(http.StatusAccepted)
		case "tools/call":
			if req.Params["name"] != "create_checkout" {
				t.Fatalf("expected create_checkout, got %v", req.Params["name"])
			}
			gotArgs, _ = req.Params["arguments"].(map[string]any)
			if returnValidationError {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"jsonrpc": "2.0",
					"id":      req.ID,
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
				"id":      req.ID,
				"result": map[string]any{
					"content": []map[string]any{{
						"type": "text",
						"text": `{"checkout_id":"chk_123","checkout_url":"https://checkout.flightclaw.com/pay/chk_123","total_amount":"268.50","total_currency":"USD"}`,
					}},
				},
			})
		}
	})

	client := NewClient(baseURL+"/mcp", inMemoryHTTPClient(handler))

	res, err := client.CreateCheckout(context.Background(), "tok-checkout", CheckoutParams{
		OfferID: "off_999",
		Passengers: []CheckoutPassenger{{
			GivenName:   "Ada",
			FamilyName:  "Lovelace",
			BornOn:      "1990-01-01",
			Gender:      "f",
			Title:       "ms",
			Nationality: "GB",
			Email:       "ada@example.com",
			PhoneNumber: "+15551234567",
		}},
	})
	if err != nil {
		t.Fatalf("CreateCheckout failed: %v", err)
	}
	if res.CheckoutURL != "https://checkout.flightclaw.com/pay/chk_123" || res.CheckoutID != "chk_123" {
		t.Fatalf("unexpected checkout result: %+v", res)
	}
	if res.TotalAmount != 268.50 || res.TotalCurrency != "USD" {
		t.Fatalf("unexpected checkout total: %+v", res)
	}
	if gotArgs["offer_id"] != "off_999" {
		t.Fatalf("expected offer_id off_999, got %v", gotArgs["offer_id"])
	}
	gotPax, ok := gotArgs["passengers"].([]any)
	if !ok || len(gotPax) != 1 {
		t.Fatalf("expected 1 passenger in args, got %#v", gotArgs["passengers"])
	}
	firstPax, ok := gotPax[0].(map[string]any)
	if !ok || firstPax["nationality"] != "GB" {
		t.Fatalf("expected passengers[0].nationality == GB, got %#v", gotPax[0])
	}

	// MCP isError response returns typed *ToolError.
	returnValidationError = true
	_, err = client.CreateCheckout(context.Background(), "tok-checkout", CheckoutParams{
		OfferID: "off_999",
		Passengers: []CheckoutPassenger{{
			GivenName:   "Ada",
			FamilyName:  "Lovelace",
			BornOn:      "1990-01-01",
			Email:       "ada@example.com",
			PhoneNumber: "+15551234567",
		}},
	})
	returnValidationError = false
	var toolErr *ToolError
	if !errors.As(err, &toolErr) || toolErr.Tool != "create_checkout" {
		t.Fatalf("expected *ToolError for create_checkout, got %T: %v", err, err)
	}
	if !strings.Contains(toolErr.Message, "passengers[0].nationality is required") {
		t.Fatalf("unexpected ToolError message: %q", toolErr.Message)
	}

	// Saved traveler names format also works.
	_, err = client.CreateCheckout(context.Background(), "tok-checkout", CheckoutParams{
		OfferID:        "off_888",
		SavedTravelers: []string{"ada"},
	})
	if err != nil {
		t.Fatalf("CreateCheckout saved travelers failed: %v", err)
	}
	pax, ok := gotArgs["passengers"].([]any)
	if !ok || len(pax) != 1 || pax[0] != "ada" {
		t.Fatalf("expected saved traveler string slice [ada], got %#v", gotArgs["passengers"])
	}

	if _, err := client.CreateCheckout(context.Background(), "bad-tok", CheckoutParams{OfferID: "off_1"}); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("expected ErrUnauthorized for bad token, got %v", err)
	}
}

func TestParseOffersJSON_RoundTripSlicesAndOutboundInboundAndLegs(t *testing.T) {
	t.Run("Duffel slices with 2 legs", func(t *testing.T) {
		raw := []byte(`{
			"offers": [{
				"id": "off_rt_slices",
				"total_amount": "642.00",
				"total_currency": "USD",
				"owner": {"name": "Delta Air Lines", "iata_code": "DL"},
				"slices": [
					{
						"duration": "PT7H15M",
						"origin": {"iata_code": "JFK"},
						"destination": {"iata_code": "LHR"},
						"segments": [{
							"departing_at": "2027-06-10T18:30:00",
							"arriving_at": "2027-06-11T06:45:00",
							"origin": {"iata_code": "JFK"},
							"destination": {"iata_code": "LHR"},
							"marketing_carrier": {"name": "Delta Air Lines", "iata_code": "DL"},
							"marketing_carrier_flight_number": "2"
						}]
					},
					{
						"duration": "PT8H25M",
						"origin": {"iata_code": "LHR"},
						"destination": {"iata_code": "JFK"},
						"segments": [
							{
								"departing_at": "2027-06-17T10:15:00",
								"arriving_at": "2027-06-17T11:55:00",
								"origin": {"iata_code": "LHR"},
								"destination": {"iata_code": "BOS"},
								"marketing_carrier": {"name": "Virgin Atlantic", "iata_code": "VS"},
								"marketing_carrier_flight_number": "11"
							},
							{
								"departing_at": "2027-06-17T13:30:00",
								"arriving_at": "2027-06-17T14:40:00",
								"origin": {"iata_code": "BOS"},
								"destination": {"iata_code": "JFK"},
								"marketing_carrier": {"name": "Delta Air Lines", "iata_code": "DL"},
								"marketing_carrier_flight_number": "401"
							}
						]
					}
				]
			}]
		}`)
		offers := parseOffersJSON(raw, SearchParams{
			Origin:        "JFK",
			Destination:   "LHR",
			DepartureDate: "2027-06-10",
			ReturnDate:    "2027-06-17",
		})
		if len(offers) != 1 {
			t.Fatalf("expected 1 offer, got %d", len(offers))
		}
		o := offers[0]
		if len(o.Legs) != 2 {
			t.Fatalf("expected 2 legs for round-trip, got %d: %+v", len(o.Legs), o.Legs)
		}
		out := o.Legs[0]
		if out.Origin != "JFK" || out.Destination != "LHR" || out.DepartureDate != "2027-06-10" || out.DepartureTime != "18:30" || out.ArrivalDate != "2027-06-11" || out.ArrivalTime != "06:45" || out.Stops != 0 || out.Duration != "7h 15m" {
			t.Fatalf("unexpected outbound leg: %+v", out)
		}
		ret := o.Legs[1]
		if ret.Origin != "LHR" || ret.Destination != "JFK" || ret.DepartureDate != "2027-06-17" || ret.DepartureTime != "10:15" || ret.ArrivalDate != "2027-06-17" || ret.ArrivalTime != "14:40" || ret.Stops != 1 || len(ret.StopAirports) != 1 || ret.StopAirports[0] != "BOS" || ret.Duration != "8h 25m" || ret.AirlineCode != "VS" || ret.FlightNumber != "VS 11" {
			t.Fatalf("unexpected return leg: %+v", ret)
		}
	})

	t.Run("outbound and inbound keys", func(t *testing.T) {
		raw := []byte(`{
			"offers": [{
				"id": "off_rt_out_in",
				"price": 410,
				"currency": "USD",
				"airline": "United Airlines",
				"airline_code": "UA",
				"outbound": {
					"origin": "ORD",
					"destination": "LGA",
					"departure_time": "2027-07-01T08:00:00",
					"arrival_time": "2027-07-01T11:10:00",
					"duration": "2h 10m",
					"stops": 0,
					"flight_number": "UA 501"
				},
				"inbound": {
					"origin": "LGA",
					"destination": "ORD",
					"departure_time": "2027-07-05T17:20:00",
					"arrival_time": "2027-07-05T18:45:00",
					"duration": "2h 25m",
					"stops": 0,
					"flight_number": "UA 508"
				}
			}]
		}`)
		offers := parseOffersJSON(raw, SearchParams{
			Origin:        "ORD",
			Destination:   "LGA",
			DepartureDate: "2027-07-01",
			ReturnDate:    "2027-07-05",
		})
		if len(offers) != 1 || len(offers[0].Legs) != 2 {
			t.Fatalf("expected 1 offer with 2 legs, got %+v", offers)
		}
		ret := offers[0].Legs[1]
		if ret.Origin != "LGA" || ret.Destination != "ORD" || ret.DepartureTime != "17:20" || ret.ArrivalTime != "18:45" || ret.FlightNumber != "UA 508" || ret.Duration != "2h 25m" {
			t.Fatalf("unexpected inbound leg: %+v", ret)
		}
	})

	t.Run("legs array", func(t *testing.T) {
		raw := []byte(`{
			"offers": [{
				"id": "off_rt_legs",
				"price": 325,
				"currency": "USD",
				"carrier": {"name": "American Airlines", "code": "AA"},
				"legs": [
					{"origin": "SFO", "destination": "LAX", "departure_time": "09:00", "arrival_time": "10:25", "duration": "1h 25m", "stops": 0},
					{"origin": "LAX", "destination": "SFO", "departure_time": "19:15", "arrival_time": "20:40", "duration": "1h 25m", "stops": 0}
				]
			}]
		}`)
		offers := parseOffersJSON(raw, SearchParams{
			Origin:        "SFO",
			Destination:   "LAX",
			DepartureDate: "2027-08-10",
			ReturnDate:    "2027-08-12",
		})
		if len(offers) != 1 || len(offers[0].Legs) != 2 {
			t.Fatalf("expected 1 offer with 2 legs, got %+v", offers)
		}
		if offers[0].Legs[0].DepartureDate != "2027-08-10" || offers[0].Legs[1].DepartureDate != "2027-08-12" {
			t.Fatalf("expected fallback dates on legs, got %+v", offers[0].Legs)
		}
	})
}
