package llm

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"travel-app/internal/telemetry"
)

// UsageRecorder captures LLM usage (token consumption and estimated cost) per session in Turso/SQLite.
type UsageRecorder interface {
	RecordLLMUsage(ctx context.Context, chatSessionID string, tokensUsed int, estimatedCost float64) error
}

var (
	recorderMu           sync.RWMutex
	globalUsageRecorder  UsageRecorder
	defaultGatewayMu     sync.RWMutex
	globalDefaultGateway Gateway
)

// SetUsageRecorder configures the package-level usage recorder (e.g. *db.DB).
func SetUsageRecorder(r UsageRecorder) {
	recorderMu.Lock()
	globalUsageRecorder = r
	recorderMu.Unlock()
}

func getUsageRecorder() UsageRecorder {
	recorderMu.RLock()
	defer recorderMu.RUnlock()
	return globalUsageRecorder
}

type chatSessionIDKey struct{}

// WithChatSessionID attaches a chat session ID to ctx so gateway calls record usage against it.
// Features that already know their session (e.g. a user's flight-search chat) pass this instead of
// threading an extra parameter through every layer.
func WithChatSessionID(ctx context.Context, sessionID string) context.Context {
	if strings.TrimSpace(sessionID) == "" {
		return ctx
	}
	return context.WithValue(ctx, chatSessionIDKey{}, sessionID)
}

func chatSessionIDFromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	if v, ok := ctx.Value(chatSessionIDKey{}).(string); ok {
		return v
	}
	return ""
}

// SetDefaultGateway overrides the package-level default gateway (useful for testing).
func SetDefaultGateway(gw Gateway) {
	defaultGatewayMu.Lock()
	globalDefaultGateway = gw
	defaultGatewayMu.Unlock()
}

type gatewayContextKey struct{}

// WithGateway attaches a Gateway to ctx.
func WithGateway(ctx context.Context, gw Gateway) context.Context {
	if gw == nil {
		return ctx
	}
	return context.WithValue(ctx, gatewayContextKey{}, gw)
}

// GatewayFromContext returns the Gateway attached to ctx, or DefaultGateway() if none.
func GatewayFromContext(ctx context.Context) Gateway {
	if ctx != nil {
		if gw, ok := ctx.Value(gatewayContextKey{}).(Gateway); ok && gw != nil {
			return gw
		}
	}
	return DefaultGateway()
}

// DefaultGateway returns the shared Gateway instance.
func DefaultGateway() Gateway {
	defaultGatewayMu.RLock()
	gw := globalDefaultGateway
	defaultGatewayMu.RUnlock()
	if gw != nil {
		return gw
	}
	defaultGatewayMu.Lock()
	defer defaultGatewayMu.Unlock()
	if globalDefaultGateway == nil {
		globalDefaultGateway = NewGateway()
	}
	return globalDefaultGateway
}

// JSONSchema specifies the structured output schema enforced by the gateway.
type JSONSchema struct {
	Type        string              `json:"type"` // "object"
	Description string              `json:"description,omitempty"`
	Properties  map[string]Property `json:"properties"`
	Required    []string            `json:"required,omitempty"`
}

// Property represents an attribute definition within a JSONSchema.
type Property struct {
	Type        string              `json:"type"` // "string", "number", "integer", "boolean", "array", "object"
	Description string              `json:"description,omitempty"`
	Enum        []string            `json:"enum,omitempty"`
	Items       *Property           `json:"items,omitempty"`
	Properties  map[string]Property `json:"properties,omitempty"`
	Required    []string            `json:"required,omitempty"`
}

func propertyToGeminiMap(v Property) map[string]any {
	propMap := map[string]any{
		"type": strings.ToUpper(v.Type),
	}
	if v.Description != "" {
		propMap["description"] = v.Description
	}
	if len(v.Enum) > 0 {
		propMap["enum"] = v.Enum
	}
	if v.Items != nil {
		propMap["items"] = propertyToGeminiMap(*v.Items)
	}
	if len(v.Properties) > 0 {
		nested := make(map[string]any, len(v.Properties))
		for k, prop := range v.Properties {
			nested[k] = propertyToGeminiMap(prop)
		}
		propMap["properties"] = nested
	}
	if len(v.Required) > 0 {
		propMap["required"] = v.Required
	}
	return propMap
}

// ToGeminiSchema converts the JSONSchema to Google Gemini responseSchema format.
func (s *JSONSchema) ToGeminiSchema() map[string]any {
	if s == nil {
		return nil
	}
	props := make(map[string]any, len(s.Properties))
	for k, v := range s.Properties {
		props[k] = propertyToGeminiMap(v)
	}
	out := map[string]any{
		"type":       strings.ToUpper(s.Type),
		"properties": props,
	}
	if len(s.Required) > 0 {
		out["required"] = s.Required
	}
	if s.Description != "" {
		out["description"] = s.Description
	}
	return out
}

func propertyToOllamaMap(v Property) map[string]any {
	propMap := map[string]any{
		"type": strings.ToLower(v.Type),
	}
	if v.Description != "" {
		propMap["description"] = v.Description
	}
	if len(v.Enum) > 0 {
		propMap["enum"] = v.Enum
	}
	if v.Items != nil {
		propMap["items"] = propertyToOllamaMap(*v.Items)
	}
	if len(v.Properties) > 0 {
		nested := make(map[string]any, len(v.Properties))
		for k, prop := range v.Properties {
			nested[k] = propertyToOllamaMap(prop)
		}
		propMap["properties"] = nested
	}
	if len(v.Required) > 0 {
		propMap["required"] = v.Required
	}
	return propMap
}

// ToOllamaSchema converts the JSONSchema to Ollama format (JSON schema object).
func (s *JSONSchema) ToOllamaSchema() any {
	if s == nil {
		return "json"
	}
	props := make(map[string]any, len(s.Properties))
	for k, v := range s.Properties {
		props[k] = propertyToOllamaMap(v)
	}
	out := map[string]any{
		"type":       strings.ToLower(s.Type),
		"properties": props,
	}
	if len(s.Required) > 0 {
		out["required"] = s.Required
	}
	return out
}

// ErrSchemaValidation indicates a provider responded, but its payload failed JSON schema validation.
var ErrSchemaValidation = errors.New("schema validation failed")

// Validate checks that raw data is valid JSON and contains all required schema fields
// (recursing into present nested objects and object arrays).
func (s *JSONSchema) Validate(raw []byte) error {
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return fmt.Errorf("%w: invalid JSON: %v", ErrSchemaValidation, err)
	}
	if s == nil {
		return nil
	}
	return validateObjectFields("", m, s.Properties, s.Required)
}

func validateObjectFields(prefix string, obj map[string]any, props map[string]Property, required []string) error {
	var missing []string
	for _, reqField := range required {
		if val, exists := obj[reqField]; !exists || val == nil {
			if prefix != "" {
				missing = append(missing, prefix+"."+reqField)
			} else {
				missing = append(missing, reqField)
			}
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf("%w: missing required fields [%s]", ErrSchemaValidation, strings.Join(missing, ", "))
	}

	for field, prop := range props {
		val, exists := obj[field]
		if !exists || val == nil {
			continue
		}
		fieldPath := field
		if prefix != "" {
			fieldPath = prefix + "." + field
		}
		switch strings.ToLower(prop.Type) {
		case "string":
			s, ok := val.(string)
			if !ok {
				return fmt.Errorf("%w: field %s must be a string", ErrSchemaValidation, fieldPath)
			}
			if len(prop.Enum) > 0 {
				matched := false
				for _, allowed := range prop.Enum {
					if s == allowed {
						matched = true
						break
					}
				}
				if !matched {
					return fmt.Errorf("%w: field %s value %q not in enum %v", ErrSchemaValidation, fieldPath, s, prop.Enum)
				}
			}
		case "number":
			if _, ok := val.(float64); !ok {
				return fmt.Errorf("%w: field %s must be a number", ErrSchemaValidation, fieldPath)
			}
		case "integer":
			f, ok := val.(float64)
			if !ok || f != math.Trunc(f) {
				return fmt.Errorf("%w: field %s must be an integer", ErrSchemaValidation, fieldPath)
			}
		case "boolean":
			if _, ok := val.(bool); !ok {
				return fmt.Errorf("%w: field %s must be a boolean", ErrSchemaValidation, fieldPath)
			}
		case "object":
			child, ok := val.(map[string]any)
			if !ok {
				return fmt.Errorf("%w: field %s must be an object", ErrSchemaValidation, fieldPath)
			}
			if len(prop.Properties) > 0 || len(prop.Required) > 0 {
				if err := validateObjectFields(fieldPath, child, prop.Properties, prop.Required); err != nil {
					return err
				}
			}
		case "array":
			arr, ok := val.([]any)
			if !ok {
				return fmt.Errorf("%w: field %s must be an array", ErrSchemaValidation, fieldPath)
			}
			if prop.Items != nil {
				for idx, elem := range arr {
					if elem == nil {
						continue
					}
					itemPath := fmt.Sprintf("%s[%d]", fieldPath, idx)
					switch strings.ToLower(prop.Items.Type) {
					case "string":
						if _, ok := elem.(string); !ok {
							return fmt.Errorf("%w: field %s must be a string", ErrSchemaValidation, itemPath)
						}
					case "number":
						if _, ok := elem.(float64); !ok {
							return fmt.Errorf("%w: field %s must be a number", ErrSchemaValidation, itemPath)
						}
					case "integer":
						f, ok := elem.(float64)
						if !ok || f != math.Trunc(f) {
							return fmt.Errorf("%w: field %s must be an integer", ErrSchemaValidation, itemPath)
						}
					case "boolean":
						if _, ok := elem.(bool); !ok {
							return fmt.Errorf("%w: field %s must be a boolean", ErrSchemaValidation, itemPath)
						}
					case "object":
						child, ok := elem.(map[string]any)
						if !ok {
							return fmt.Errorf("%w: field %s must be an object", ErrSchemaValidation, itemPath)
						}
						if len(prop.Items.Properties) > 0 || len(prop.Items.Required) > 0 {
							if err := validateObjectFields(itemPath, child, prop.Items.Properties, prop.Items.Required); err != nil {
								return err
							}
						}
					}
				}
			}
		}
	}
	return nil
}

// GatewayRequest defines an invocation of the LLM gateway.
type GatewayRequest struct {
	ChatSessionID string
	SystemPrompt  string
	Prompt        string
	PDFData       []byte      // For multimodal Gemini input
	Schema        *JSONSchema // Enforces output schema
	Timeout       time.Duration
	MaxTokens     int // Optional output token ceiling (provider default applies when <= 0)
}

// GatewayResponse returns structured output and call metadata.
type GatewayResponse struct {
	RawJSON       []byte
	Provider      string
	Model         string
	Engine        string
	TokensUsed    int
	PromptTokens  int
	OutputTokens  int
	EstimatedCost float64
	Duration      time.Duration
	Retries       int
}

// Provider represents an LLM backend (Gemini or Ollama).
type Provider interface {
	Name() string
	Model() string
	EngineName() string
	Execute(ctx context.Context, req GatewayRequest) (*ProviderResult, error)
}

// ProviderResult holds the raw output and token usage from an individual provider.
type ProviderResult struct {
	Content      string
	PromptTokens int
	OutputTokens int
	TotalTokens  int
}

// Gateway is the unified internal interface for LLM calls across the application.
type Gateway interface {
	Execute(ctx context.Context, req GatewayRequest) (*GatewayResponse, error)
}

// HTTPError encapsulates an HTTP error status code and body.
type HTTPError struct {
	StatusCode int
	Body       string
}

func (e *HTTPError) Error() string {
	return fmt.Sprintf("HTTP %d: %s", e.StatusCode, strings.TrimSpace(e.Body))
}

// isTimeoutError reports whether an error was caused by a deadline or timeout.
// Timeouts must not be retried on the same provider so alternate providers can use
// the remaining overall budget.
func isTimeoutError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return true
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "timeout") || strings.Contains(msg, "deadline exceeded")
}

// isTemporaryError reports whether an error is transient and should be retried.
// Timeouts are excluded from retryable errors so fallbacks can execute before budget expires.
func isTemporaryError(err error) bool {
	if err == nil || isTimeoutError(err) {
		return false
	}
	var httpErr *HTTPError
	if errors.As(err, &httpErr) {
		switch httpErr.StatusCode {
		case http.StatusTooManyRequests, // 429
			http.StatusInternalServerError, // 500
			http.StatusBadGateway,          // 502
			http.StatusServiceUnavailable,  // 503
			http.StatusGatewayTimeout:      // 504
			return true
		default:
			return false
		}
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Temporary() {
		return true
	}
	msg := strings.ToLower(err.Error())
	if strings.Contains(msg, "service unavailable") ||
		strings.Contains(msg, "503") ||
		strings.Contains(msg, "429") ||
		strings.Contains(msg, "502") ||
		strings.Contains(msg, "connection reset") ||
		strings.Contains(msg, "connection refused") ||
		strings.Contains(msg, "eof") {
		return true
	}
	return false
}

type gatewayImpl struct {
	providers     []Provider
	usageRecorder UsageRecorder
	httpClient    *http.Client
	retryBackoff  time.Duration
	maxRetries    int
}

// GatewayOption configures a Gateway instance.
type GatewayOption func(*gatewayImpl)

// WithProviders sets explicit providers for the gateway.
func WithProviders(providers ...Provider) GatewayOption {
	return func(g *gatewayImpl) {
		g.providers = providers
	}
}

// WithUsageRecorder sets the usage recorder for the gateway.
func WithUsageRecorder(r UsageRecorder) GatewayOption {
	return func(g *gatewayImpl) {
		g.usageRecorder = r
	}
}

// WithRetryBackoff sets the base retry backoff duration for tests.
func WithRetryBackoff(d time.Duration) GatewayOption {
	return func(g *gatewayImpl) {
		g.retryBackoff = d
	}
}

// NewGateway creates a Gateway configured for Gemini and Ollama.
func NewGateway(opts ...GatewayOption) Gateway {
	g := &gatewayImpl{
		httpClient:   &http.Client{},
		retryBackoff: 50 * time.Millisecond,
		maxRetries:   2, // Temporary errors are retried twice
	}
	for _, opt := range opts {
		opt(g)
	}
	return g
}

// resolveProviders builds the ordered provider fallback list based on environment and request.
func (g *gatewayImpl) resolveProviders(req GatewayRequest) []Provider {
	if len(g.providers) > 0 {
		return g.providers
	}

	isProduction := strings.EqualFold(strings.TrimSpace(os.Getenv("ENV")), "production")
	var providers []Provider

	if isProduction {
		// Production order:
		// 1. Gemini multimodal (if GEMINI_API_KEY is set)
		// 2. Ollama Cloud (if OLLAMA_API_KEY is set)
		geminiKey := strings.TrimSpace(os.Getenv("GEMINI_API_KEY"))
		if geminiKey != "" {
			providers = append(providers, NewGeminiProvider(geminiKey, g.httpClient))
		}
		ollamaKey := strings.TrimSpace(os.Getenv("OLLAMA_API_KEY"))
		if ollamaKey != "" {
			providers = append(providers, NewOllamaProvider(g.httpClient))
		}
	} else {
		// Non-production order:
		// 1. Ollama (Cloud if OLLAMA_API_KEY set, else local Docker Ollama)
		// 2. Gemini (if GEMINI_API_KEY is set)
		providers = append(providers, NewOllamaProvider(g.httpClient))
		geminiKey := strings.TrimSpace(os.Getenv("GEMINI_API_KEY"))
		if geminiKey != "" {
			providers = append(providers, NewGeminiProvider(geminiKey, g.httpClient))
		}
	}

	return providers
}

func (g *gatewayImpl) recordAttemptUsage(ctx context.Context, sessionID string, p Provider, prompt string, res *ProviderResult) (tokensUsed, promptTokens, outputTokens int, cost float64) {
	if res == nil {
		return 0, 0, 0, 0
	}
	tokensUsed = res.TotalTokens
	promptTokens = res.PromptTokens
	outputTokens = res.OutputTokens
	if tokensUsed <= 0 {
		if promptTokens > 0 || outputTokens > 0 {
			tokensUsed = promptTokens + outputTokens
		} else {
			promptTokens = len(prompt) / 4
			outputTokens = len(res.Content) / 4
			tokensUsed = promptTokens + outputTokens
		}
	}

	cost = calculateEstimatedCost(p.Name(), p.Model(), promptTokens, outputTokens)

	recorder := g.usageRecorder
	if recorder == nil {
		recorder = getUsageRecorder()
	}
	if recorder != nil {
		if recErr := recorder.RecordLLMUsage(ctx, sessionID, tokensUsed, cost); recErr != nil {
			telemetry.Log("warn", "gateway.usage_record_failed", map[string]any{
				"error":           recErr.Error(),
				"chat_session_id": sessionID,
			})
		}
	}
	return tokensUsed, promptTokens, outputTokens, cost
}

// Execute handles schema enforcement, timeouts, retries, fallbacks, Axiom logging, and token recording.
func (g *gatewayImpl) Execute(ctx context.Context, req GatewayRequest) (*GatewayResponse, error) {
	startTime := time.Now()
	chatSessionID := strings.TrimSpace(req.ChatSessionID)
	if chatSessionID == "" {
		chatSessionID = chatSessionIDFromContext(ctx)
	}
	if chatSessionID == "" {
		chatSessionID = "chat-" + uuid.New().String()
	}
	req.ChatSessionID = chatSessionID

	providers := g.resolveProviders(req)
	if len(providers) == 0 {
		err := errors.New("no LLM providers configured or available")
		telemetry.Log("warn", "gateway.no_providers", map[string]any{
			"chat_session_id": chatSessionID,
			"error":           err.Error(),
		})
		return nil, err
	}

	var lastErr error
	for i, provider := range providers {
		res, retries, err := g.executeProviderWithRetry(ctx, provider, req)
		if res != nil {
			// Record every billed attempt that generated tokens/output, even if schema validation
			// subsequently fails and triggers a fallback.
			tokensUsed, promptTokens, outputTokens, cost := g.recordAttemptUsage(ctx, chatSessionID, provider, req.Prompt, res)

			if err == nil {
				cleanedJSON := []byte(stripJSONFences(res.Content))

				// Schema enforcement check
				if req.Schema != nil {
					if valErr := req.Schema.Validate(cleanedJSON); valErr != nil {
						lastErr = fmt.Errorf("provider %s failed schema validation: %w", provider.Name(), valErr)
						telemetry.Log("error", "gateway.schema_error", map[string]any{
							"provider":        provider.Name(),
							"model":           provider.Model(),
							"error":           valErr.Error(),
							"chat_session_id": chatSessionID,
						})
						continue // Fall back to next provider
					}
				}

				duration := time.Since(startTime)
				resp := &GatewayResponse{
					RawJSON:       cleanedJSON,
					Provider:      provider.Name(),
					Model:         provider.Model(),
					Engine:        provider.EngineName(),
					TokensUsed:    tokensUsed,
					PromptTokens:  promptTokens,
					OutputTokens:  outputTokens,
					EstimatedCost: cost,
					Duration:      duration,
					Retries:       retries,
				}

				// Log to Axiom
				telemetry.Log("info", "gateway.request", map[string]any{
					"provider":        resp.Provider,
					"model":           resp.Model,
					"parser_engine":   resp.Engine,
					"tokens_used":     resp.TokensUsed,
					"prompt_tokens":   resp.PromptTokens,
					"output_tokens":   resp.OutputTokens,
					"estimated_cost":  resp.EstimatedCost,
					"duration_ms":     duration.Milliseconds(),
					"retries":         resp.Retries,
					"chat_session_id": chatSessionID,
				})

				return resp, nil
			}
		}

		if err == nil {
			// A provider that returns neither a result nor an error is treated as a failure
			// so we never fall through with a nil error and a nil payload.
			err = errors.New("provider returned no result")
		}
		lastErr = err
		if i < len(providers)-1 {
			nextProvider := providers[i+1]
			telemetry.Log("warn", "gateway.fallback", map[string]any{
				"from_provider":   provider.Name(),
				"to_provider":     nextProvider.Name(),
				"error":           err.Error(),
				"chat_session_id": chatSessionID,
			})
		}
	}

	duration := time.Since(startTime)
	if lastErr == nil {
		lastErr = errors.New("all gateway providers failed")
	}
	telemetry.Log("error", "gateway.all_failed", map[string]any{
		"duration_ms":     duration.Milliseconds(),
		"chat_session_id": chatSessionID,
		"error":           lastErr.Error(),
	})
	return nil, fmt.Errorf("all gateway providers failed: %w", lastErr)
}

func (g *gatewayImpl) executeProviderWithRetry(ctx context.Context, p Provider, req GatewayRequest) (*ProviderResult, int, error) {
	var lastErr error
	retries := 0

	for attempt := 0; attempt <= g.maxRetries; attempt++ {
		if attempt > 0 {
			retries = attempt
			telemetry.Log("warn", "gateway.retry", map[string]any{
				"provider":        p.Name(),
				"model":           p.Model(),
				"attempt":         attempt,
				"error":           lastErr.Error(),
				"chat_session_id": req.ChatSessionID,
			})
			select {
			case <-ctx.Done():
				return nil, retries, ctx.Err()
			case <-time.After(time.Duration(attempt) * g.retryBackoff):
			}
		}

		res, err := p.Execute(ctx, req)
		if err == nil {
			return res, retries, nil
		}

		lastErr = err

		// Timeouts must not be retried on the same provider; fail fast so remaining
		// deadline budget can be used by fallback providers.
		if isTimeoutError(err) {
			return nil, retries, err
		}

		if !isTemporaryError(err) {
			// Permanent client/auth error: do not retry
			return nil, retries, err
		}
	}

	return nil, retries, lastErr
}

func calculateEstimatedCost(provider, model string, promptTokens, outputTokens int) float64 {
	switch strings.ToLower(provider) {
	case "gemini":
		// gemini-3.5-flash-lite: $0.075 / 1M prompt, $0.30 / 1M output
		// gemini-3.5-flash: $0.15 / 1M prompt, $0.60 / 1M output
		promptRate := 0.075 / 1_000_000.0
		outputRate := 0.30 / 1_000_000.0
		if strings.Contains(model, "flash") && !strings.Contains(model, "lite") {
			promptRate = 0.15 / 1_000_000.0
			outputRate = 0.60 / 1_000_000.0
		}
		return (float64(promptTokens) * promptRate) + (float64(outputTokens) * outputRate)
	case "ollama":
		// Ollama Cloud: $0.20 / 1M tokens
		// Ollama Local: free ($0.0)
		if strings.TrimSpace(os.Getenv("OLLAMA_API_KEY")) != "" {
			return float64(promptTokens+outputTokens) * (0.20 / 1_000_000.0)
		}
		return 0.0
	default:
		return 0.0
	}
}

// ----------------------------------------------------------------------
// Provider Implementations (Gemini and Ollama)
// ----------------------------------------------------------------------

// GeminiProvider handles communication with Google Gemini generateContent API.
type GeminiProvider struct {
	apiKey     string
	httpClient *http.Client
}

// NewGeminiProvider constructs a GeminiProvider.
func NewGeminiProvider(apiKey string, client *http.Client) *GeminiProvider {
	if client == nil {
		client = &http.Client{}
	}
	return &GeminiProvider{
		apiKey:     apiKey,
		httpClient: client,
	}
}

func (p *GeminiProvider) Name() string {
	return "gemini"
}

func (p *GeminiProvider) Model() string {
	return resolveGeminiModel()
}

func (p *GeminiProvider) EngineName() string {
	return p.Model()
}

func (p *GeminiProvider) Execute(ctx context.Context, req GatewayRequest) (*ProviderResult, error) {
	model := p.Model()
	endpoint := fmt.Sprintf("%s/%s:generateContent", strings.TrimRight(geminiAPIBaseURL, "/"), model)

	var userParts []map[string]any
	if len(req.PDFData) > 0 {
		// Multimodal path: Gemini reads the raw PDF, so the extracted text would only
		// duplicate tokens. Only send the prompt text when there is no PDF payload.
		userParts = append(userParts, map[string]any{
			"inlineData": map[string]string{
				"mimeType": "application/pdf",
				"data":     base64.StdEncoding.EncodeToString(req.PDFData),
			},
		})
	} else if req.Prompt != "" {
		userParts = append(userParts, map[string]any{"text": req.Prompt})
	}

	generationConfig := map[string]any{
		"responseMimeType": "application/json",
		"temperature":      0.1,
	}
	if req.MaxTokens > 0 {
		generationConfig["maxOutputTokens"] = req.MaxTokens
	}
	if req.Schema != nil {
		generationConfig["responseSchema"] = req.Schema.ToGeminiSchema()
	}

	reqBody := map[string]any{
		"contents": []map[string]any{
			{
				"role":  "user",
				"parts": userParts,
			},
		},
		"generationConfig": generationConfig,
	}

	// Instructions are isolated in systemInstruction rather than sharing the user role,
	// reducing prompt injection surface from untrusted PDF and user prompts.
	if req.SystemPrompt != "" {
		reqBody["systemInstruction"] = map[string]any{
			"parts": []map[string]any{
				{"text": req.SystemPrompt},
			},
		}
	}

	raw, err := json.Marshal(reqBody)
	if err != nil {
		return nil, err
	}

	timeout := req.Timeout
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	callCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	httpReq, err := http.NewRequestWithContext(callCtx, http.MethodPost, endpoint, bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	if p.apiKey != "" {
		httpReq.Header.Set("x-goog-api-key", p.apiKey)
	}

	resp, err := p.httpClient.Do(httpReq)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, &HTTPError{StatusCode: resp.StatusCode, Body: string(body)}
	}

	var gemResp struct {
		Candidates []struct {
			Content struct {
				Parts []struct {
					Text string `json:"text"`
				} `json:"parts"`
			} `json:"content"`
		} `json:"candidates"`
		UsageMetadata struct {
			PromptTokenCount     int `json:"promptTokenCount"`
			CandidatesTokenCount int `json:"candidatesTokenCount"`
			TotalTokenCount      int `json:"totalTokenCount"`
		} `json:"usageMetadata"`
	}
	if err := json.Unmarshal(body, &gemResp); err != nil {
		return nil, err
	}
	if len(gemResp.Candidates) == 0 || len(gemResp.Candidates[0].Content.Parts) == 0 {
		return nil, errors.New("empty Gemini response")
	}

	return &ProviderResult{
		Content:      gemResp.Candidates[0].Content.Parts[0].Text,
		PromptTokens: gemResp.UsageMetadata.PromptTokenCount,
		OutputTokens: gemResp.UsageMetadata.CandidatesTokenCount,
		TotalTokens:  gemResp.UsageMetadata.TotalTokenCount,
	}, nil
}

// OllamaProvider handles communication with Ollama /api/chat.
type OllamaProvider struct {
	httpClient *http.Client
}

// NewOllamaProvider constructs an OllamaProvider.
func NewOllamaProvider(client *http.Client) *OllamaProvider {
	if client == nil {
		client = &http.Client{}
	}
	return &OllamaProvider{httpClient: client}
}

func (p *OllamaProvider) Name() string {
	return "ollama"
}

func (p *OllamaProvider) Model() string {
	return resolveOllamaConfig().model
}

func (p *OllamaProvider) EngineName() string {
	return "ollama-" + p.Model()
}

func (p *OllamaProvider) Execute(ctx context.Context, req GatewayRequest) (*ProviderResult, error) {
	cfg := resolveOllamaConfig()

	text := req.Prompt
	if text == "" && len(req.PDFData) > 0 {
		text = ExtractPDFText(req.PDFData)
	}
	const maxOllamaInputChars = 24000
	if len(text) > maxOllamaInputChars {
		telemetry.Log("warn", "gateway.ollama.input_truncated", map[string]any{
			"original_chars":  len(text),
			"truncated_to":    maxOllamaInputChars,
			"chat_session_id": req.ChatSessionID,
		})
		text = text[:maxOllamaInputChars]
	}

	var messages []map[string]string
	if req.SystemPrompt != "" {
		messages = append(messages, map[string]string{
			"role":    "system",
			"content": req.SystemPrompt,
		})
	}
	messages = append(messages, map[string]string{
		"role":    "user",
		"content": text,
	})

	var formatValue any = "json"
	if req.Schema != nil {
		formatValue = req.Schema.ToOllamaSchema()
	}

	numPredict := req.MaxTokens
	if numPredict <= 0 {
		numPredict = 1536
	}

	reqBody := map[string]any{
		"model":  cfg.model,
		"stream": false,
		"think":  false,
		"format": formatValue,
		"options": map[string]any{
			"temperature": 0.1,
			"num_ctx":     8192,
			"num_predict": numPredict,
		},
		"messages": messages,
	}

	raw, err := json.Marshal(reqBody)
	if err != nil {
		return nil, err
	}

	timeout := req.Timeout
	if timeout <= 0 {
		timeout = 90 * time.Second
	}
	callCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	httpReq, err := http.NewRequestWithContext(callCtx, http.MethodPost, cfg.baseURL+"/api/chat", bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	if cfg.apiKey != "" {
		httpReq.Header.Set("Authorization", "Bearer "+cfg.apiKey)
	}

	resp, err := p.httpClient.Do(httpReq)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, &HTTPError{StatusCode: resp.StatusCode, Body: string(body)}
	}

	var ollamaResp struct {
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
		PromptEvalCount int `json:"prompt_eval_count"`
		EvalCount       int `json:"eval_count"`
	}
	if err := json.Unmarshal(body, &ollamaResp); err != nil {
		return nil, err
	}
	if strings.TrimSpace(ollamaResp.Message.Content) == "" {
		return nil, errors.New("empty Ollama response")
	}

	total := ollamaResp.PromptEvalCount + ollamaResp.EvalCount
	return &ProviderResult{
		Content:      ollamaResp.Message.Content,
		PromptTokens: ollamaResp.PromptEvalCount,
		OutputTokens: ollamaResp.EvalCount,
		TotalTokens:  total,
	}, nil
}
