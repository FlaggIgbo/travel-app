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
	if _, err := ol.Execute(context.Background(), GatewayRequest{Prompt: "hi", MaxTokens: 1536}); err != nil {
		t.Fatalf("Ollama custom Execute failed: %v", err)
	}
	if len(seenOllamaNumPredict) != 2 || seenOllamaNumPredict[0] != 512 || seenOllamaNumPredict[1] != 1536 {
		t.Fatalf("expected Ollama num_predict [512 1536], got %v", seenOllamaNumPredict)
	}
}
