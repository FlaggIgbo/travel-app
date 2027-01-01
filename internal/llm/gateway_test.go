package llm

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"
)

type mockUsageRecorder struct {
	records []struct {
		SessionID string
		Tokens    int
		Cost      float64
	}
}

func (m *mockUsageRecorder) RecordLLMUsage(ctx context.Context, sessionID string, tokens int, cost float64) error {
	m.records = append(m.records, struct {
		SessionID string
		Tokens    int
		Cost      float64
	}{sessionID, tokens, cost})
	return nil
}

type staticMockProvider struct {
	name    string
	model   string
	calls   atomic.Int32
	handler func(attempt int) (*ProviderResult, error)
}

func (p *staticMockProvider) Name() string       { return p.name }
func (p *staticMockProvider) Model() string      { return p.model }
func (p *staticMockProvider) EngineName() string { return p.name + "-" + p.model }
func (p *staticMockProvider) Execute(ctx context.Context, req GatewayRequest) (*ProviderResult, error) {
	c := int(p.calls.Add(1))
	if p.handler != nil {
		return p.handler(c)
	}
	return &ProviderResult{
		Content:      `{"origin":"JFK","destination":"LHR","departureDate":"2026-12-19","cabinClass":"Economy","tripType":"roundtrip"}`,
		PromptTokens: 20,
		OutputTokens: 30,
		TotalTokens:  50,
	}, nil
}

func TestGateway_RetriesTemporaryErrorTwiceThenSucceeds(t *testing.T) {
	var attempts int
	provider := &staticMockProvider{
		name:  "gemini",
		model: "gemini-3.5-flash-lite",
		handler: func(attempt int) (*ProviderResult, error) {
			attempts++
			if attempt < 3 {
				// Temporary 503 error on first 2 attempts
				return nil, &HTTPError{StatusCode: http.StatusServiceUnavailable, Body: "service temporarily unavailable"}
			}
			return &ProviderResult{
				Content:      `{"origin":"JFK","destination":"LHR","departureDate":"2026-12-19","cabinClass":"Economy","tripType":"roundtrip"}`,
				PromptTokens: 10,
				OutputTokens: 20,
				TotalTokens:  30,
			}, nil
		},
	}

	recorder := &mockUsageRecorder{}
	gw := NewGateway(
		WithProviders(provider),
		WithUsageRecorder(recorder),
		WithRetryBackoff(1*time.Millisecond),
	)

	req := GatewayRequest{
		ChatSessionID: "sess-retry-test",
		Prompt:        "Fly JFK to LHR",
		Schema:        flightSearchIntentSchema,
	}

	resp, err := gw.Execute(context.Background(), req)
	if err != nil {
		t.Fatalf("gateway failed: %v", err)
	}

	if attempts != 3 {
		t.Fatalf("expected 3 total attempts (1 initial + 2 retries), got %d", attempts)
	}
	if resp.Retries != 2 {
		t.Fatalf("expected 2 retries recorded, got %d", resp.Retries)
	}
	if resp.TokensUsed != 30 {
		t.Fatalf("expected 30 tokens, got %d", resp.TokensUsed)
	}
	if len(recorder.records) != 1 {
		t.Fatalf("expected 1 usage record, got %d", len(recorder.records))
	}
	if recorder.records[0].SessionID != "sess-retry-test" || recorder.records[0].Tokens != 30 {
		t.Fatalf("unexpected recorder entry: %+v", recorder.records[0])
	}
}

func TestGateway_PermanentErrorNotRetried(t *testing.T) {
	var attempts int
	provider := &staticMockProvider{
		name:  "gemini",
		model: "gemini-3.5-flash-lite",
		handler: func(attempt int) (*ProviderResult, error) {
			attempts++
			// 400 Bad Request is permanent
			return nil, &HTTPError{StatusCode: http.StatusBadRequest, Body: "invalid payload"}
		},
	}

	gw := NewGateway(
		WithProviders(provider),
		WithRetryBackoff(1*time.Millisecond),
	)

	req := GatewayRequest{
		Prompt: "Fly JFK to LHR",
	}

	_, err := gw.Execute(context.Background(), req)
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if attempts != 1 {
		t.Fatalf("expected exactly 1 attempt for permanent error, got %d", attempts)
	}
}

func TestGateway_FallsBackToSecondProviderAfterRetriesExhausted(t *testing.T) {
	var geminiCalls int
	gemini := &staticMockProvider{
		name:  "gemini",
		model: "gemini-3.5-flash-lite",
		handler: func(attempt int) (*ProviderResult, error) {
			geminiCalls++
			return nil, &HTTPError{StatusCode: http.StatusServiceUnavailable, Body: "gemini down"}
		},
	}

	var ollamaCalls int
	ollama := &staticMockProvider{
		name:  "ollama",
		model: "gemma4:31b",
		handler: func(attempt int) (*ProviderResult, error) {
			ollamaCalls++
			return &ProviderResult{
				Content:      `{"origin":"JFK","destination":"LHR","departureDate":"2026-12-19","cabinClass":"Economy","tripType":"roundtrip"}`,
				PromptTokens: 15,
				OutputTokens: 25,
				TotalTokens:  40,
			}, nil
		},
	}

	gw := NewGateway(
		WithProviders(gemini, ollama),
		WithRetryBackoff(1*time.Millisecond),
	)

	resp, err := gw.Execute(context.Background(), GatewayRequest{
		Prompt: "flights from JFK to LHR",
		Schema: flightSearchIntentSchema,
	})
	if err != nil {
		t.Fatalf("gateway fallback failed: %v", err)
	}

	if geminiCalls != 3 {
		t.Fatalf("expected 3 Gemini attempts (1 initial + 2 retries), got %d", geminiCalls)
	}
	if ollamaCalls != 1 {
		t.Fatalf("expected 1 Ollama attempt, got %d", ollamaCalls)
	}
	if resp.Provider != "ollama" {
		t.Fatalf("expected ollama provider, got %s", resp.Provider)
	}
}

func TestGateway_EnforcesSchemaRequiredFields(t *testing.T) {
	provider := &staticMockProvider{
		name:  "ollama",
		model: "gemma4:31b",
		handler: func(attempt int) (*ProviderResult, error) {
			// Missing required "tripType" and "departureDate"
			return &ProviderResult{
				Content: `{"origin":"JFK","destination":"LHR","cabinClass":"Economy"}`,
			}, nil
		},
	}

	gw := NewGateway(
		WithProviders(provider),
		WithRetryBackoff(1*time.Millisecond),
	)

	_, err := gw.Execute(context.Background(), GatewayRequest{
		Prompt: "flights from JFK to LHR",
		Schema: flightSearchIntentSchema,
	})
	if err == nil {
		t.Fatal("expected schema validation failure, got nil error")
	}
	if !strings.Contains(err.Error(), "schema validation") {
		t.Fatalf("expected schema validation error, got: %v", err)
	}
}

func TestGateway_SchemaGenerators(t *testing.T) {
	schema := &JSONSchema{
		Type: "object",
		Properties: map[string]Property{
			"carrier": {Type: "string", Description: "Airline name"},
			"price":   {Type: "number", Description: "Price in USD"},
		},
		Required: []string{"carrier", "price"},
	}

	// 1. Gemini Schema uppercase conversion
	gem := schema.ToGeminiSchema()
	if gem["type"] != "OBJECT" {
		t.Fatalf("expected OBJECT type in Gemini schema, got %v", gem["type"])
	}
	props, ok := gem["properties"].(map[string]any)
	if !ok {
		t.Fatalf("expected properties map, got %T", gem["properties"])
	}
	carrierProp := props["carrier"].(map[string]any)
	if carrierProp["type"] != "STRING" {
		t.Fatalf("expected STRING type, got %v", carrierProp["type"])
	}
	priceProp := props["price"].(map[string]any)
	if priceProp["type"] != "NUMBER" {
		t.Fatalf("expected NUMBER type, got %v", priceProp["type"])
	}

	// 2. Ollama Schema lowercase conversion
	ollama := schema.ToOllamaSchema()
	ollamaMap, ok := ollama.(map[string]any)
	if !ok {
		t.Fatalf("expected map[string]any for Ollama schema, got %T", ollama)
	}
	if ollamaMap["type"] != "object" {
		t.Fatalf("expected object type, got %v", ollamaMap["type"])
	}

	// 3. Schema validation check
	if err := schema.Validate([]byte(`{"carrier":"Delta","price":250}`)); err != nil {
		t.Fatalf("valid JSON failed schema validation: %v", err)
	}
	if err := schema.Validate([]byte(`{"carrier":"Delta"}`)); err == nil {
		t.Fatal("expected validation error for missing required field price")
	}
	if err := schema.Validate([]byte(`not json`)); err == nil {
		t.Fatal("expected validation error for invalid JSON")
	}
}

func TestGateway_CostCalculations(t *testing.T) {
	// Gemini Lite
	costLite := calculateEstimatedCost("gemini", "gemini-3.5-flash-lite", 1000, 500)
	// (1000 * 0.075 + 500 * 0.30) / 1M = 0.000075 + 0.000150 = 0.000225
	if costLite < 0.00022 || costLite > 0.00023 {
		t.Fatalf("unexpected costLite: %f", costLite)
	}

	// Gemini Flash
	costFlash := calculateEstimatedCost("gemini", "gemini-3.5-flash", 1000, 500)
	// (1000 * 0.15 + 500 * 0.60) / 1M = 0.000150 + 0.000300 = 0.000450
	if costFlash < 0.00044 || costFlash > 0.00046 {
		t.Fatalf("unexpected costFlash: %f", costFlash)
	}

	// Ollama Local (no API key)
	t.Setenv("OLLAMA_API_KEY", "")
	costLocal := calculateEstimatedCost("ollama", "lfm3", 1000, 500)
	if costLocal != 0.0 {
		t.Fatalf("expected 0.0 for local Ollama, got %f", costLocal)
	}

	// Ollama Cloud (with API key)
	t.Setenv("OLLAMA_API_KEY", "test-key")
	costCloud := calculateEstimatedCost("ollama", "gemma4:31b", 1000, 500)
	// 1500 * 0.20 / 1M = 0.000300
	if costCloud < 0.00029 || costCloud > 0.00031 {
		t.Fatalf("unexpected costCloud: %f", costCloud)
	}
}

func TestGateway_ParseNaturalLanguagePromptWithGateway(t *testing.T) {
	origGw := DefaultGateway()
	t.Cleanup(func() { SetDefaultGateway(origGw) })

	mockProvider := &staticMockProvider{
		name:  "gemini",
		model: "gemini-3.5-flash-lite",
		handler: func(attempt int) (*ProviderResult, error) {
			return &ProviderResult{
				Content: `{"origin":"SFO","destination":"NRT","departureDate":"2026-12-25","returnDate":"2027-01-05","cabinClass":"Business","tripType":"roundtrip"}`,
			}, nil
		},
	}

	SetDefaultGateway(NewGateway(WithProviders(mockProvider)))

	intent, err := ParseNaturalLanguagePrompt(context.Background(), "Fly from San Francisco to Tokyo for Christmas business class")
	if err != nil {
		t.Fatalf("ParseNaturalLanguagePrompt failed: %v", err)
	}
	if intent.Origin != "SFO" || intent.Destination != "NRT" {
		t.Fatalf("unexpected route: %s -> %s", intent.Origin, intent.Destination)
	}
	if intent.CabinClass != "Business" {
		t.Fatalf("expected Business class, got %s", intent.CabinClass)
	}
	if intent.TripType != "roundtrip" {
		t.Fatalf("expected roundtrip, got %s", intent.TripType)
	}
	if intent.DepartureDate != "2026-12-25" || intent.ReturnDate != "2027-01-05" {
		t.Fatalf("unexpected dates: %s -> %s", intent.DepartureDate, intent.ReturnDate)
	}
}

func TestGateway_ParseNaturalLanguagePromptReturnsErrLLMUnavailableWhenGatewayFails(t *testing.T) {
	origGw := DefaultGateway()
	t.Cleanup(func() { SetDefaultGateway(origGw) })

	failingProvider := &staticMockProvider{
		name:  "gemini",
		model: "gemini-3.5-flash-lite",
		handler: func(attempt int) (*ProviderResult, error) {
			return nil, errors.New("provider offline")
		},
	}

	SetDefaultGateway(NewGateway(
		WithProviders(failingProvider),
		WithRetryBackoff(1*time.Millisecond),
	))

	// Gateway outage must surface ErrLLMUnavailable instead of falling back to hardcoded JFK->LHR heuristics.
	_, err := ParseNaturalLanguagePrompt(context.Background(), "Fly from NYC to London")
	if !errors.Is(err, ErrLLMUnavailable) {
		t.Fatalf("expected ErrLLMUnavailable, got: %v", err)
	}
}

func TestGateway_ParseNaturalLanguagePromptReturnsErrLLMInvalidOutputOnMalformedJSON(t *testing.T) {
	origGw := DefaultGateway()
	t.Cleanup(func() { SetDefaultGateway(origGw) })

	// Provider returns a valid JSON object whose field types cannot unmarshal into FlightSearchIntent.
	malformedProvider := &staticMockProvider{
		name:  "gemini",
		model: "gemini-3.5-flash-lite",
		handler: func(attempt int) (*ProviderResult, error) {
			return &ProviderResult{
				Content: `{"origin":"NYC","destination":"LON","departureDate":"2027-01-15","cabinClass":"Economy","tripType":"oneway","maxPrice":"not-a-number"}`,
			}, nil
		},
	}

	SetDefaultGateway(NewGateway(
		WithProviders(malformedProvider),
		WithRetryBackoff(1*time.Millisecond),
	))

	_, err := ParseNaturalLanguagePrompt(context.Background(), "Fly from NYC to London on Jan 15")
	if !errors.Is(err, ErrLLMInvalidOutput) {
		t.Fatalf("expected ErrLLMInvalidOutput, got: %v", err)
	}
}

func TestGeminiProvider_LiveHTTPMock(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.URL.Path, "generateContent") {
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
		var req struct {
			GenerationConfig struct {
				ResponseMimeType string `json:"responseMimeType"`
				ResponseSchema   any    `json:"responseSchema"`
			} `json:"generationConfig"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Fatalf("failed to decode request: %v", err)
		}
		if req.GenerationConfig.ResponseMimeType != "application/json" {
			t.Fatalf("expected application/json responseMimeType, got %s", req.GenerationConfig.ResponseMimeType)
		}
		if req.GenerationConfig.ResponseSchema == nil {
			t.Fatal("expected non-nil responseSchema in generationConfig")
		}

		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"candidates": [{
				"content": {
					"parts": [{"text": "{\"origin\":\"JFK\",\"destination\":\"LAX\",\"departureDate\":\"2026-12-19\",\"cabinClass\":\"Economy\",\"tripType\":\"oneway\"}"}]
				}
			}],
			"usageMetadata": {
				"promptTokenCount": 25,
				"candidatesTokenCount": 35,
				"totalTokenCount": 60
			}
		}`))
	}))
	defer srv.Close()

	origGeminiBase := geminiAPIBaseURL
	geminiAPIBaseURL = srv.URL
	t.Cleanup(func() { geminiAPIBaseURL = origGeminiBase })

	p := NewGeminiProvider("test-gem-key", srv.Client())
	res, err := p.Execute(context.Background(), GatewayRequest{
		Prompt: "JFK to LAX",
		Schema: flightSearchIntentSchema,
	})
	if err != nil {
		t.Fatalf("GeminiProvider execute failed: %v", err)
	}
	if res.TotalTokens != 60 || res.PromptTokens != 25 || res.OutputTokens != 35 {
		t.Fatalf("unexpected token counts: %+v", res)
	}
	if !strings.Contains(res.Content, "LAX") {
		t.Fatalf("unexpected content: %s", res.Content)
	}
}

func TestGateway_UsesChatSessionIDFromContext(t *testing.T) {
	provider := &staticMockProvider{name: "gemini", model: "gemini-3.5-flash-lite"}
	recorder := &mockUsageRecorder{}
	gw := NewGateway(
		WithProviders(provider),
		WithUsageRecorder(recorder),
	)

	ctx := WithChatSessionID(context.Background(), "flight-search:user-7")
	if _, err := gw.Execute(ctx, GatewayRequest{Prompt: "JFK to LHR"}); err != nil {
		t.Fatalf("gateway failed: %v", err)
	}
	if len(recorder.records) != 1 || recorder.records[0].SessionID != "flight-search:user-7" {
		t.Fatalf("expected usage recorded against context session id, got %+v", recorder.records)
	}

	// A missing session id still records usage under a generated id.
	if _, err := gw.Execute(context.Background(), GatewayRequest{Prompt: "JFK to LHR"}); err != nil {
		t.Fatalf("gateway failed: %v", err)
	}
	if len(recorder.records) != 2 || !strings.HasPrefix(recorder.records[1].SessionID, "chat-") {
		t.Fatalf("expected generated session id, got %+v", recorder.records)
	}
}

func TestJSONSchema_ToOllamaSchemaForwardsEnumAndItems(t *testing.T) {
	raw := flightSearchIntentSchema.ToOllamaSchema()
	schemaMap, ok := raw.(map[string]any)
	if !ok {
		t.Fatalf("expected map[string]any, got %T", raw)
	}
	props, ok := schemaMap["properties"].(map[string]any)
	if !ok {
		t.Fatalf("expected properties map, got %T", schemaMap["properties"])
	}

	tripProp, ok := props["tripType"].(map[string]any)
	if !ok {
		t.Fatalf("expected tripType property map")
	}
	if enumVals, ok := tripProp["enum"].([]string); !ok || len(enumVals) == 0 {
		t.Fatalf("expected tripType enum forwarded in Ollama schema, got %#v", tripProp["enum"])
	}

	airlinesProp, ok := props["preferredAirlines"].(map[string]any)
	if !ok {
		t.Fatalf("expected preferredAirlines property map")
	}
	itemsMap, ok := airlinesProp["items"].(map[string]any)
	if !ok || itemsMap["type"] != "string" {
		t.Fatalf("expected preferredAirlines items forwarded with type=string, got %#v", airlinesProp["items"])
	}
}

func TestJSONSchema_NestedObjectAndArrayValidationAndConversion(t *testing.T) {
	nestedSchema := &JSONSchema{
		Type: "object",
		Properties: map[string]Property{
			"origin": {
				Type: "object",
				Properties: map[string]Property{
					"query":    {Type: "string"},
					"cityHint": {Type: "string"},
				},
				Required: []string{"query"},
			},
			"pairs": {
				Type: "array",
				Items: &Property{
					Type: "object",
					Properties: map[string]Property{
						"outboundDate": {Type: "string"},
					},
					Required: []string{"outboundDate"},
				},
			},
		},
		Required: []string{"origin"},
	}

	gem := nestedSchema.ToGeminiSchema()
	gemProps := gem["properties"].(map[string]any)
	gemOrigin := gemProps["origin"].(map[string]any)
	if gemOrigin["type"] != "OBJECT" {
		t.Fatalf("expected Gemini nested object type OBJECT, got %#v", gemOrigin["type"])
	}
	if _, ok := gemOrigin["properties"].(map[string]any)["query"]; !ok {
		t.Fatalf("expected Gemini nested properties.query, got %#v", gemOrigin)
	}
	if req, ok := gemOrigin["required"].([]string); !ok || len(req) != 1 || req[0] != "query" {
		t.Fatalf("expected Gemini nested required=[query], got %#v", gemOrigin["required"])
	}

	ollama := nestedSchema.ToOllamaSchema().(map[string]any)
	olProps := ollama["properties"].(map[string]any)
	olPairs := olProps["pairs"].(map[string]any)
	olPairItems := olPairs["items"].(map[string]any)
	if olPairItems["type"] != "object" {
		t.Fatalf("expected Ollama array item type object, got %#v", olPairItems["type"])
	}
	if _, ok := olPairItems["properties"].(map[string]any)["outboundDate"]; !ok {
		t.Fatalf("expected Ollama nested item property outboundDate, got %#v", olPairItems)
	}

	if err := nestedSchema.Validate([]byte(`{"origin":{"cityHint":"Chicago"}}`)); !errors.Is(err, ErrSchemaValidation) {
		t.Fatalf("expected missing nested required field error, got: %v", err)
	}
	if err := nestedSchema.Validate([]byte(`{"origin":{"query":"Bronzeville"},"pairs":[{"outboundDate":""},{"other":"missing"}]}`)); !errors.Is(err, ErrSchemaValidation) {
		t.Fatalf("expected missing array item required field error, got: %v", err)
	}
	if err := nestedSchema.Validate([]byte(`{"origin":{"query":"Bronzeville"},"pairs":[{"outboundDate":"2026-12-27"}]}`)); err != nil {
		t.Fatalf("expected valid nested payload to pass, got: %v", err)
	}
}

func TestGatewayProviders_ForwardMaxTokens(t *testing.T) {
	var seenGeminiMaxTokens int
	gemSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			GenerationConfig struct {
				MaxOutputTokens int `json:"maxOutputTokens"`
			} `json:"generationConfig"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatalf("decode Gemini body: %v", err)
		}
		seenGeminiMaxTokens = body.GenerationConfig.MaxOutputTokens
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"candidates":[{"content":{"parts":[{"text":"{}"}]}}]}`))
	}))
	defer gemSrv.Close()

	origGem := geminiAPIBaseURL
	geminiAPIBaseURL = gemSrv.URL
	t.Cleanup(func() { geminiAPIBaseURL = origGem })

	gem := NewGeminiProvider("test-key", gemSrv.Client())
	if _, err := gem.Execute(context.Background(), GatewayRequest{Prompt: "hi", MaxTokens: 1536}); err != nil {
		t.Fatalf("Gemini Execute failed: %v", err)
	}
	if seenGeminiMaxTokens != 1536 {
		t.Fatalf("expected maxOutputTokens=1536, got %d", seenGeminiMaxTokens)
	}

	var seenOllamaNumPredict []int
	olSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Options struct {
				NumPredict int `json:"num_predict"`
			} `json:"options"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatalf("decode Ollama body: %v", err)
		}
		seenOllamaNumPredict = append(seenOllamaNumPredict, body.Options.NumPredict)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"message":{"content":"{}"},"prompt_eval_count":5,"eval_count":5}`))
	}))
	defer olSrv.Close()

	t.Setenv("OLLAMA_BASE_URL", olSrv.URL)
	ol := NewOllamaProvider(olSrv.Client())
	if _, err := ol.Execute(context.Background(), GatewayRequest{Prompt: "hi"}); err != nil {
		t.Fatalf("Ollama default Execute failed: %v", err)
	}
	if _, err := ol.Execute(context.Background(), GatewayRequest{Prompt: "hi", MaxTokens: 2048}); err != nil {
		t.Fatalf("Ollama custom Execute failed: %v", err)
	}
	if len(seenOllamaNumPredict) != 2 || seenOllamaNumPredict[0] != 1536 || seenOllamaNumPredict[1] != 2048 {
		t.Fatalf("expected Ollama num_predict [1536 2048], got %v", seenOllamaNumPredict)
	}
}

func TestGeminiProvider_HeaderAuthNoKeyLeakAndSystemInstruction(t *testing.T) {
	fakeKey := "AIzaSySecretKeyThatMustNeverLeakInURLsOrLogs"
	var receivedURL string
	var receivedKeyHeader string
	var receivedBody struct {
		Contents []struct {
			Role  string `json:"role"`
			Parts []struct {
				Text string `json:"text"`
			} `json:"parts"`
		} `json:"contents"`
		SystemInstruction struct {
			Parts []struct {
				Text string `json:"text"`
			} `json:"parts"`
		} `json:"systemInstruction"`
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		receivedURL = r.URL.String()
		receivedKeyHeader = r.Header.Get("x-goog-api-key")
		_ = json.NewDecoder(r.Body).Decode(&receivedBody)

		// Abruptly close connection to trigger transport-level network error
		hj, ok := w.(http.Hijacker)
		if ok {
			conn, _, _ := hj.Hijack()
			_ = conn.Close()
			return
		}
		http.Error(w, "closed", http.StatusServiceUnavailable)
	}))
	defer srv.Close()

	origGem := geminiAPIBaseURL
	geminiAPIBaseURL = srv.URL
	t.Cleanup(func() { geminiAPIBaseURL = origGem })

	gem := NewGeminiProvider(fakeKey, srv.Client())
	_, err := gem.Execute(context.Background(), GatewayRequest{
		SystemPrompt: "You are a test assistant.",
		Prompt:       "Where is ORD?",
	})
	if err == nil {
		t.Fatal("expected transport error from closed connection, got nil")
	}

	// 1. Secret key must NOT be in the request URL or query params
	if strings.Contains(receivedURL, "key=") || strings.Contains(receivedURL, fakeKey) {
		t.Errorf("URL contained secret key: %s", receivedURL)
	}

	// 2. Secret key must be sent in x-goog-api-key header
	if receivedKeyHeader != fakeKey {
		t.Errorf("expected x-goog-api-key header %q, got %q", fakeKey, receivedKeyHeader)
	}

	// 3. Transport error string must not leak the secret key
	if strings.Contains(err.Error(), fakeKey) {
		t.Errorf("error string leaked secret key: %v", err)
	}

	// 4. System prompt must be placed in systemInstruction, not inside contents
	if len(receivedBody.SystemInstruction.Parts) == 0 || receivedBody.SystemInstruction.Parts[0].Text != "You are a test assistant." {
		t.Errorf("expected SystemInstruction to contain system prompt, got: %+v", receivedBody.SystemInstruction)
	}
	if len(receivedBody.Contents) > 0 && len(receivedBody.Contents[0].Parts) > 0 {
		if receivedBody.Contents[0].Parts[0].Text != "Where is ORD?" {
			t.Errorf("expected user contents to only contain user prompt, got: %+v", receivedBody.Contents[0].Parts)
		}
	}
}

type hangingProvider struct {
	calls int
}

func (h *hangingProvider) Name() string       { return "hanging-gemini" }
func (h *hangingProvider) Model() string      { return "gemini-flash" }
func (h *hangingProvider) EngineName() string { return "gemini-flash" }
func (h *hangingProvider) Execute(ctx context.Context, req GatewayRequest) (*ProviderResult, error) {
	h.calls++
	return nil, context.DeadlineExceeded
}

func TestGateway_TimeoutFallsBackImmediatelyWithoutRetrying(t *testing.T) {
	hanging := &hangingProvider{}
	fallback := &staticMockProvider{
		name:  "ollama",
		model: "gemma4",
		handler: func(attempt int) (*ProviderResult, error) {
			return &ProviderResult{
				Content:      `{"status":"ok"}`,
				PromptTokens: 10,
				OutputTokens: 10,
				TotalTokens:  20,
			}, nil
		},
	}

	gw := NewGateway(
		WithProviders(hanging, fallback),
		WithRetryBackoff(10*time.Millisecond),
	)

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	resp, err := gw.Execute(ctx, GatewayRequest{
		Prompt:  "test",
		Timeout: 50 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("expected fallback to succeed, got error: %v", err)
	}
	if resp.Provider != "ollama" {
		t.Errorf("expected response from fallback provider 'ollama', got: %s", resp.Provider)
	}
	// Hanging provider must only be called once: no retry on timeout!
	if hanging.calls != 1 {
		t.Errorf("expected hanging provider to be called exactly 1 time, got %d", hanging.calls)
	}
}

func TestGateway_RecordsUsageEvenWhenSchemaValidationFails(t *testing.T) {
	recorder := &mockUsageRecorder{}
	invalidSchemaProvider := &staticMockProvider{
		name:  "gemini",
		model: "gemini-3.5-flash-lite",
		handler: func(attempt int) (*ProviderResult, error) {
			return &ProviderResult{
				Content:      `{"wrong_field": "val"}`, // Missing required "target"
				PromptTokens: 100,
				OutputTokens: 50,
				TotalTokens:  150,
			}, nil
		},
	}
	fallbackProvider := &staticMockProvider{
		name:  "ollama",
		model: "gemma4",
		handler: func(attempt int) (*ProviderResult, error) {
			return &ProviderResult{
				Content:      `{"target": "valid"}`,
				PromptTokens: 100,
				OutputTokens: 30,
				TotalTokens:  130,
			}, nil
		},
	}

	schema := &JSONSchema{
		Type:       "object",
		Properties: map[string]Property{"target": {Type: "string"}},
		Required:   []string{"target"},
	}

	gw := NewGateway(
		WithProviders(invalidSchemaProvider, fallbackProvider),
		WithUsageRecorder(recorder),
		WithRetryBackoff(5*time.Millisecond),
	)

	resp, err := gw.Execute(context.Background(), GatewayRequest{
		ChatSessionID: "sess-usage-test",
		Prompt:        "test prompt",
		Schema:        schema,
	})
	if err != nil {
		t.Fatalf("expected fallback to succeed, got %v", err)
	}
	if resp.Provider != "ollama" {
		t.Fatalf("expected ollama provider, got %s", resp.Provider)
	}

	// Usage must be recorded for BOTH the failed Gemini attempt and the successful Ollama attempt
	if len(recorder.records) < 2 {
		t.Fatalf("expected at least 2 usage records (one per completed LLM reply), got %d: %+v", len(recorder.records), recorder.records)
	}
	if recorder.records[0].SessionID != "sess-usage-test" {
		t.Errorf("expected session sess-usage-test, got %s", recorder.records[0].SessionID)
	}
}

func TestJSONSchema_EnforcesEnumAndPrimitiveTypes(t *testing.T) {
	schema := &JSONSchema{
		Type: "object",
		Properties: map[string]Property{
			"cabin": {Type: "string", Enum: []string{"Economy", "Business"}},
			"price": {Type: "number"},
			"stops": {Type: "integer"},
			"valid": {Type: "boolean"},
			"tags":  {Type: "array", Items: &Property{Type: "string"}},
		},
		Required: []string{"cabin", "price"},
	}

	// Valid payload
	validJSON := []byte(`{"cabin":"Economy","price":250.5,"stops":1,"valid":true,"tags":["cheap"]}`)
	if err := schema.Validate(validJSON); err != nil {
		t.Fatalf("expected valid payload to pass, got: %v", err)
	}

	// Invalid Enum
	invalidEnumJSON := []byte(`{"cabin":"First","price":250.5}`)
	if err := schema.Validate(invalidEnumJSON); err == nil || !strings.Contains(err.Error(), "not in enum") {
		t.Errorf("expected enum validation error, got: %v", err)
	}

	// Invalid number (passed string)
	invalidNumberJSON := []byte(`{"cabin":"Economy","price":"250.5"}`)
	if err := schema.Validate(invalidNumberJSON); err == nil || !strings.Contains(err.Error(), "must be a number") {
		t.Errorf("expected number validation error, got: %v", err)
	}

	// Invalid integer (passed float)
	invalidIntegerJSON := []byte(`{"cabin":"Economy","price":250.5,"stops":1.5}`)
	if err := schema.Validate(invalidIntegerJSON); err == nil || !strings.Contains(err.Error(), "must be an integer") {
		t.Errorf("expected integer validation error, got: %v", err)
	}

	// Invalid array element
	invalidArrayJSON := []byte(`{"cabin":"Economy","price":250.5,"tags":[123]}`)
	if err := schema.Validate(invalidArrayJSON); err == nil || !strings.Contains(err.Error(), "must be a string") {
		t.Errorf("expected array element type error, got: %v", err)
	}
}

func TestGateway_ContextInjectionOverridesDefault(t *testing.T) {
	customProvider := &staticMockProvider{
		name:  "custom-injected",
		model: "mock",
		handler: func(attempt int) (*ProviderResult, error) {
			return &ProviderResult{
				Content:      `{"result": true}`,
				PromptTokens: 5,
				OutputTokens: 5,
				TotalTokens:  10,
			}, nil
		},
	}
	customGW := NewGateway(WithProviders(customProvider))

	ctx := WithGateway(context.Background(), customGW)
	extracted := GatewayFromContext(ctx)
	if extracted != customGW {
		t.Fatalf("expected GatewayFromContext to return custom injected gateway")
	}

	// Default fallback when context has none
	if GatewayFromContext(context.Background()) == nil {
		t.Fatalf("expected default gateway when none in context")
	}
}

func TestTruncateUTF8(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		maxBytes int
		want     string
	}{
		{name: "ascii truncation", input: "hello world", maxBytes: 5, want: "hello"},
		{name: "unchanged when within limit", input: "short", maxBytes: 10, want: "short"},
		{name: "zero limit", input: "hello", maxBytes: 0, want: ""},
		{name: "negative limit", input: "hello", maxBytes: -3, want: ""},
		{name: "does not split 3-byte euro sign", input: "Price: €50", maxBytes: 8, want: "Price: "},
		{name: "includes euro sign when exact fit", input: "Price: €50", maxBytes: 10, want: "Price: €"},
		{name: "does not split 4-byte emoji", input: "🛫JFK", maxBytes: 2, want: ""},
		{name: "includes 4-byte emoji when exact fit", input: "🛫JFK", maxBytes: 4, want: "🛫"},
		{name: "characters after 3-byte euro sign", input: "€50", maxBytes: 4, want: "€5"},
		{name: "characters after 4-byte emoji", input: "🛫JFK", maxBytes: 6, want: "🛫JF"},
		{name: "multiple multi-byte runes", input: "a€b€c", maxBytes: 5, want: "a€b"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := truncateUTF8(tc.input, tc.maxBytes)
			if got != tc.want {
				t.Errorf("truncateUTF8(%q, %d) = %q, want %q", tc.input, tc.maxBytes, got, tc.want)
			}
			if !utf8.ValidString(got) {
				t.Errorf("truncateUTF8(%q, %d) produced invalid UTF-8: %q", tc.input, tc.maxBytes, got)
			}
			if tc.maxBytes > 0 && len(got) > tc.maxBytes {
				t.Errorf("truncateUTF8(%q, %d) length %d exceeds maxBytes", tc.input, tc.maxBytes, len(got))
			}
		})
	}
}

func TestValidateValue_ArrayEnumsNestedArraysAndRootNull(t *testing.T) {
	schema := &JSONSchema{
		Type: "object",
		Properties: map[string]Property{
			"tags": {
				Type:  "array",
				Items: &Property{Type: "string", Enum: []string{"fast", "cheap"}},
			},
			"matrix": {
				Type: "array",
				Items: &Property{
					Type:  "array",
					Items: &Property{Type: "integer"},
				},
			},
		},
	}

	// Root null must be rejected even when Required is empty.
	if err := schema.Validate([]byte(`null`)); !errors.Is(err, ErrSchemaValidation) {
		t.Errorf("expected ErrSchemaValidation for root null, got: %v", err)
	}

	// Valid payload passes.
	if err := schema.Validate([]byte(`{"tags":["fast","cheap"],"matrix":[[1,2],[3]]}`)); err != nil {
		t.Fatalf("expected valid payload to pass, got: %v", err)
	}

	// Invalid enum inside array element must fail with indexed path.
	if err := schema.Validate([]byte(`{"tags":["fast","luxury"]}`)); !errors.Is(err, ErrSchemaValidation) || !strings.Contains(err.Error(), "tags[1]") {
		t.Errorf("expected array item enum error for tags[1], got: %v", err)
	}

	// Invalid element inside nested array must fail with nested indexed path.
	if err := schema.Validate([]byte(`{"matrix":[[1,2.5]]}`)); !errors.Is(err, ErrSchemaValidation) || !strings.Contains(err.Error(), "matrix[0][1]") {
		t.Errorf("expected nested array integer error for matrix[0][1], got: %v", err)
	}

	// Non-array value for an array property must fail validation.
	if err := schema.Validate([]byte(`{"tags":"not-an-array"}`)); !errors.Is(err, ErrSchemaValidation) || !strings.Contains(err.Error(), "tags") {
		t.Errorf("expected array type error for non-array tags, got: %v", err)
	}

	// Array property without Items constraint should accept any valid JSON array.
	untypedArraySchema := &JSONSchema{
		Type: "object",
		Properties: map[string]Property{
			"notes": {Type: "array"},
		},
	}
	if err := untypedArraySchema.Validate([]byte(`{"notes":["a", 1, true]}`)); err != nil {
		t.Errorf("expected untyped array to pass validation, got: %v", err)
	}

	// Nested object validation error must include the full dotted path.
	nestedObjSchema := &JSONSchema{
		Type: "object",
		Properties: map[string]Property{
			"origin": {
				Type: "object",
				Properties: map[string]Property{
					"code": {Type: "STRING"}, // Also verifies case-insensitive prop.Type handling.
				},
			},
		},
	}
	if err := nestedObjSchema.Validate([]byte(`{"origin":{"code":123}}`)); !errors.Is(err, ErrSchemaValidation) || !strings.Contains(err.Error(), "origin.code") {
		t.Errorf("expected nested object error with path origin.code, got: %v", err)
	}
}

func TestClassifyProviderError_Policy(t *testing.T) {
	liveCtx := context.Background()

	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()

	expiredCtx, expireCancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer expireCancel()

	tests := []struct {
		name string
		ctx  context.Context
		err  error
		want providerErrorAction
	}{
		{
			name: "parent canceled aborts without fallback",
			ctx:  canceledCtx,
			err:  context.Canceled,
			want: actionAbortRequest,
		},
		{
			name: "parent deadline exceeded aborts without fallback",
			ctx:  expiredCtx,
			err:  context.DeadlineExceeded,
			want: actionAbortRequest,
		},
		{
			name: "per-attempt timeout falls back immediately",
			ctx:  liveCtx,
			err:  context.DeadlineExceeded,
			want: actionFallbackNextProvider,
		},
		{
			name: "HTTP 504 gateway timeout falls back immediately",
			ctx:  liveCtx,
			err:  &HTTPError{StatusCode: http.StatusGatewayTimeout, Body: "Gateway Timeout"},
			want: actionFallbackNextProvider,
		},
		{
			name: "HTTP 503 retries same provider",
			ctx:  liveCtx,
			err:  &HTTPError{StatusCode: http.StatusServiceUnavailable, Body: "overloaded"},
			want: actionRetrySameProvider,
		},
		{
			name: "HTTP 429 retries same provider",
			ctx:  liveCtx,
			err:  &HTTPError{StatusCode: http.StatusTooManyRequests, Body: "rate limit"},
			want: actionRetrySameProvider,
		},
		{
			name: "HTTP 400 mentioning timeout does not retry",
			ctx:  liveCtx,
			err:  &HTTPError{StatusCode: http.StatusBadRequest, Body: "invalid timeout field"},
			want: actionFallbackNextProvider,
		},
		{
			name: "HTTP 500 retries same provider",
			ctx:  liveCtx,
			err:  &HTTPError{StatusCode: http.StatusInternalServerError, Body: "internal error"},
			want: actionRetrySameProvider,
		},
		{
			name: "HTTP 502 retries same provider",
			ctx:  liveCtx,
			err:  &HTTPError{StatusCode: http.StatusBadGateway, Body: "bad gateway"},
			want: actionRetrySameProvider,
		},
		{
			name: "HTTP 401 unauthorized falls back to next provider",
			ctx:  liveCtx,
			err:  &HTTPError{StatusCode: http.StatusUnauthorized, Body: "invalid api key"},
			want: actionFallbackNextProvider,
		},
		{
			name: "unknown provider error falls back to next provider",
			ctx:  liveCtx,
			err:  errors.New("empty Gemini response"),
			want: actionFallbackNextProvider,
		},
		{
			name: "transient connection reset retries same provider",
			ctx:  liveCtx,
			err:  errors.New("read tcp 10.0.0.1:443: connection reset by peer"),
			want: actionRetrySameProvider,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := classifyProviderError(tc.ctx, tc.err)
			if got != tc.want {
				t.Errorf("classifyProviderError(%s) = %v, want %v", tc.name, got, tc.want)
			}
		})
	}
}

func TestGateway_CanceledParentContextDoesNotFallback(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())

	var fallbackCalls atomic.Int32
	first := &staticMockProvider{
		name:  "gemini",
		model: "gemini-flash",
		handler: func(attempt int) (*ProviderResult, error) {
			cancel()
			return nil, context.Canceled
		},
	}
	second := &staticMockProvider{
		name:  "ollama",
		model: "gemma4",
		handler: func(attempt int) (*ProviderResult, error) {
			fallbackCalls.Add(1)
			return &ProviderResult{Content: `{"ok":true}`}, nil
		},
	}

	gw := NewGateway(WithProviders(first, second), WithRetryBackoff(5*time.Millisecond))
	if _, err := gw.Execute(ctx, GatewayRequest{Prompt: "test"}); err == nil {
		t.Fatal("expected error when parent context is canceled")
	}
	if fallbackCalls.Load() != 0 {
		t.Fatalf("expected 0 fallback calls after parent cancel, got %d", fallbackCalls.Load())
	}
}

func TestGateway_RealHTTPTimeoutFallsBackWithoutRetrying(t *testing.T) {
	var geminiHits atomic.Int32
	slowSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		geminiHits.Add(1)
		select {
		case <-time.After(150 * time.Millisecond):
			w.WriteHeader(http.StatusOK)
		case <-r.Context().Done():
		}
	}))
	defer slowSrv.Close()

	origGem := geminiAPIBaseURL
	geminiAPIBaseURL = slowSrv.URL
	t.Cleanup(func() { geminiAPIBaseURL = origGem })

	gem := NewGeminiProvider("test-key", slowSrv.Client())
	fallback := &staticMockProvider{
		name:  "ollama",
		model: "gemma4",
		handler: func(attempt int) (*ProviderResult, error) {
			return &ProviderResult{Content: `{"status":"ok"}`, TotalTokens: 10}, nil
		},
	}

	gw := NewGateway(WithProviders(gem, fallback), WithRetryBackoff(5*time.Millisecond))
	resp, err := gw.Execute(context.Background(), GatewayRequest{
		Prompt:  "test",
		Timeout: 25 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("expected fallback to succeed after real HTTP timeout, got: %v", err)
	}
	if resp.Provider != "ollama" {
		t.Errorf("expected fallback provider 'ollama', got %q", resp.Provider)
	}
	if geminiHits.Load() != 1 {
		t.Errorf("expected slow Gemini endpoint to be hit exactly once (no retries on timeout), got %d", geminiHits.Load())
	}
}

type contextInspectingRecorder struct {
	called      bool
	ctxErr      error
	hasDeadline bool
}

func (r *contextInspectingRecorder) RecordLLMUsage(ctx context.Context, sessionID string, tokensUsed int, estimatedCost float64) error {
	r.called = true
	r.ctxErr = ctx.Err()
	_, r.hasDeadline = ctx.Deadline()
	return nil
}

func TestRecordUsageWithBudget_PersistsWhenCallerContextCanceled(t *testing.T) {
	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()

	rec := &contextInspectingRecorder{}
	if err := recordUsageWithBudget(canceledCtx, rec, "sess-1", 120, 0.001); err != nil {
		t.Fatalf("expected usage recording to succeed with detached context, got: %v", err)
	}
	if !rec.called {
		t.Fatal("expected RecordLLMUsage to be called")
	}
	if rec.ctxErr != nil {
		t.Errorf("expected live context for DB write, got ctx.Err()=%v", rec.ctxErr)
	}
	if !rec.hasDeadline {
		t.Errorf("expected bounded deadline on detached DB write context")
	}

	// Nil caller context should still succeed without panicking.
	nilRec := &contextInspectingRecorder{}
	if err := recordUsageWithBudget(nil, nilRec, "sess-nil", 50, 0.0005); err != nil {
		t.Fatalf("expected nil context to be handled safely, got: %v", err)
	}
	if !nilRec.called || !nilRec.hasDeadline {
		t.Errorf("expected RecordLLMUsage to be called with a bounded deadline for nil ctx")
	}
}

func TestGeminiProvider_RejectsEmptyPromptAndPDF(t *testing.T) {
	gem := NewGeminiProvider("test-key", nil)
	if _, err := gem.Execute(context.Background(), GatewayRequest{SystemPrompt: "sys only"}); err == nil {
		t.Fatal("expected error when both Prompt and PDFData are empty")
	}
}

func TestHTTPError_TruncatesLargeBody(t *testing.T) {
	hugeBody := strings.Repeat("A", 2000)
	errStr := (&HTTPError{StatusCode: http.StatusBadGateway, Body: hugeBody}).Error()
	if len(errStr) > maxHTTPErrorLogBytes+64 {
		t.Errorf("expected HTTPError.Error() to truncate huge body, got len=%d", len(errStr))
	}
	if !strings.Contains(errStr, "truncated") {
		t.Errorf("expected truncated marker in HTTPError.Error(), got: %q", errStr)
	}
}
