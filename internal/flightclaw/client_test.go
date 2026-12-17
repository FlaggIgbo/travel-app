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
