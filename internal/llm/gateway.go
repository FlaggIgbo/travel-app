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
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"travel-app/internal/telemetry"

	"github.com/google/uuid"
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
		addGeminiEnum(propMap, v)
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

// addGeminiEnum adds the allowed values of `v` to a Gemini property map.
//
// Gemini rejects an enum that contains "" (HTTP 400 "enum[0]: cannot be empty").
// Some of our fields use "" to mean "the user did not say", so:
//   - If the enum has no "", send it as-is.
//   - If it does, drop the enum (which would forbid "") and list the allowed
//     values in the description instead. JSONSchema.Validate still enforces
//     the full list (including "") on the response.
func addGeminiEnum(propMap map[string]any, v Property) {
	nonEmpty := removeEmptyStrings(v.Enum)

	// No empty value was removed, so the enum is safe to send.
	if len(nonEmpty) == len(v.Enum) {
		propMap["enum"] = nonEmpty
		return
	}

	// Only "" was allowed; nothing useful to describe.
	if len(nonEmpty) == 0 {
		return
	}

	// Describe the allowed values in plain text instead of an enum.
	quoted := make([]string, 0, len(nonEmpty))
	for _, value := range nonEmpty {
		quoted = append(quoted, strconv.Quote(value))
	}
	hint := `Allowed values: "" (not specified), ` + strings.Join(quoted, ", ") + "."
	if v.Description != "" {
		hint = v.Description + ". " + hint
	}
	propMap["description"] = hint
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

// Validate checks that raw data is a valid JSON object and matches the schema
// (required fields, primitive types, enums, nested objects, and arrays).
func (s *JSONSchema) Validate(raw []byte) error {
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return fmt.Errorf("%w: invalid JSON: %v", ErrSchemaValidation, err)
	}
	// Literal JSON "null" unmarshals into a nil map without an error; reject it.
	if m == nil {
		return fmt.Errorf("%w: root value must be a JSON object", ErrSchemaValidation)
	}
	if s == nil {
		return nil
	}
	return validateObjectFields("", m, s.Properties, s.Required)
}

func validateObjectFields(prefix string, obj map[string]any, props map[string]Property, required []string) error {
	// Step 1: Check that every required key is present and non-null.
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

	// Step 2: Validate each present, non-null field against its Property rule.
	for field, prop := range props {
		val, exists := obj[field]
		if !exists || val == nil {
			continue
		}
		fieldPath := field
		if prefix != "" {
			fieldPath = prefix + "." + field
		}
		if err := validateValue(fieldPath, val, prop); err != nil {
			return err
		}
	}
	return nil
}

// Given a decoded JSON value `val` at `path` and a schema rule `prop`, verify that `val`
// conforms to `prop` and return nil if valid. If invalid, return an error wrapping
// `ErrSchemaValidation` that includes `path` in the message.
func validateValue(path string, val any, prop Property) error {
	if val == nil {
		return nil
	}
	switch strings.ToLower(prop.Type) {
	case "string":
		if str, ok := val.(string); ok {
			if len(prop.Enum) > 0 {
				stringInEnum := slices.Contains(prop.Enum, str)
				if !stringInEnum {
					return fmt.Errorf("%w: %s not in enum", ErrSchemaValidation, path)
				}
			}
			return nil
		} else {
			return fmt.Errorf("%w: %s must be a string", ErrSchemaValidation, path)
		}
	case "number":
		if _, ok := val.(float64); ok {
			return nil
		} else {
			return fmt.Errorf("%w: %s must be a number", ErrSchemaValidation, path)
		}
	case "integer":
		if integer, ok := val.(float64); ok {
			if math.Trunc(integer) == integer {
				return nil
			} else {
				return fmt.Errorf("%w: %s must be an integer", ErrSchemaValidation, path)
			}
		} else {
			return fmt.Errorf("%w: %s must be an integer", ErrSchemaValidation, path)
		}
	case "boolean":
		if _, ok := val.(bool); ok {
			return nil
		} else {
			return fmt.Errorf("%w: %s must be a boolean", ErrSchemaValidation, path)
		}
	case "array":
		if arr, ok := val.([]any); ok {
			if prop.Items != nil {
				for idx, element := range arr {
					arrErr := validateValue(path+fmt.Sprintf("[%d]", idx), element, *prop.Items)
					if arrErr != nil {
						return arrErr
					}
				}
				return nil
			}
			return nil
		} else {
			return fmt.Errorf("%w: %s must be an array", ErrSchemaValidation, path)
		}
	case "object":
		if obj, ok := val.(map[string]any); ok {
			if prop.Properties != nil || len(prop.Required) > 0 {
				objErr := validateObjectFields(path, obj, prop.Properties, prop.Required)
				if objErr != nil {
					return objErr
				}
			}
			return nil
		} else {
			return fmt.Errorf("%w: %s must be an object", ErrSchemaValidation, path)
		}
	default:
		return nil
	}
}

// Given a valid UTF-8 string `s` and a maximum byte length `maxBytes`, return the longest
// prefix of `s` whose byte length is <= maxBytes without splitting any multi-byte UTF-8
// character in half.
func truncateUTF8(s string, maxBytes int) string {
	if maxBytes <= 0 || len(s) == 0 {
		return ""
	}
	if maxBytes >= len(s) {
		return s
	}

	var outputString strings.Builder
	idx := 0
	for maxBytes > 0 {
		if idx >= len(s) {
			break
		}
		r, bytesCurrentChar := utf8.DecodeRuneInString(s[idx:])
		if bytesCurrentChar > maxBytes {
			break
		}
		outputString.WriteString(string(r))
		idx += bytesCurrentChar
		maxBytes -= bytesCurrentChar
	}
	return outputString.String()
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

const maxHTTPErrorLogBytes = 512

func (e *HTTPError) Error() string {
	// Keep error messages compact so large HTML 502/503 pages don't bloat logs.
	body := strings.TrimSpace(e.Body)
	if len(body) > maxHTTPErrorLogBytes {
		body = truncateUTF8(body, maxHTTPErrorLogBytes) + "...(truncated)"
	}
	return fmt.Sprintf("HTTP %d: %s", e.StatusCode, body)
}

// providerErrorAction tells the gateway how to react after a provider attempt fails.
type providerErrorAction int

const (
	// actionRetrySameProvider retries the same provider with backoff (e.g. transient 429/502/503).
	actionRetrySameProvider providerErrorAction = iota
	// actionFallbackNextProvider stops retrying this provider and immediately tries the next provider.
	actionFallbackNextProvider
	// actionAbortRequest stops the entire gateway call without trying any fallback providers.
	actionAbortRequest
)

// Determine how to handle LLM provider errors
func classifyProviderError(ctx context.Context, err error) providerErrorAction {
	if errors.Is(ctx.Err(), context.Canceled) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
		// Abort regardless of err
		return actionAbortRequest
	}

	if err == nil {
		// Defense against nil err
		return actionFallbackNextProvider
	}

	if errors.Is(err, context.DeadlineExceeded) {
		// e.g. parent ctx is still alive, initial LLM provider call times out after 20s (context.DeadlineExceeded)
		// fallback to next provider to use the remaining budget
		return actionFallbackNextProvider
	}

	if httpErr, ok := errors.AsType[*HTTPError](err); ok {
		switch httpErr.StatusCode {
		case http.StatusServiceUnavailable, http.StatusTooManyRequests,
			http.StatusInternalServerError, http.StatusBadGateway:
			// 429, 500, 502 and 503 error codes should retry
			return actionRetrySameProvider
		default:
			return actionFallbackNextProvider
		}
	}

	// Transient connection reset retries same provider
	if strings.Contains(err.Error(), "connection reset by peer") {
		return actionRetrySameProvider
	}

	// Default: Fallback
	return actionFallbackNextProvider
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

// Persist billed LLM usage to `recorder` even when the caller's request `ctx` is already
// canceled or only milliseconds away from its deadline, without hanging forever if the DB is slow.
func recordUsageWithBudget(ctx context.Context, recorder UsageRecorder, sessionID string, tokensUsed int, cost float64) (err error) {
	if ctx == nil {
		ctx = context.Background()
	}
	// Keep trace/request values, but ignore the caller's cancellation
	writeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()

	// Turn a recorder panic into an error
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("record LLM usage panicked: %v", r)
		}
	}()

	if err := recorder.RecordLLMUsage(writeCtx, sessionID, tokensUsed, cost); err != nil {
		return fmt.Errorf("record LLM usage: %w", err)
	}
	return nil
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
			// Fallback rough estimate (~4 characters per token) when provider omits usage metadata.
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
		if recErr := recordUsageWithBudget(ctx, recorder, sessionID, tokensUsed, cost); recErr != nil {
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
		res, retries, action, err := g.executeProviderWithRetry(ctx, provider, req)
		if err == nil && res != nil {
			// Record every billed attempt that returned output, even if schema validation fails.
			tokensUsed, promptTokens, outputTokens, cost := g.recordAttemptUsage(ctx, chatSessionID, provider, req.Prompt, res)

			cleanedJSON := []byte(stripJSONFences(res.Content))

			// Schema enforcement check
			if req.Schema != nil {
				if valErr := req.Schema.Validate(cleanedJSON); valErr != nil {
					lastErr = fmt.Errorf("provider %s failed schema validation: %w", provider.Name(), valErr)
					telemetry.Log("error", "gateway.schema_error", map[string]any{
						"provider":        provider.Name(),
						"model":           provider.Model(),
						"tokens_used":     tokensUsed,
						"estimated_cost":  cost,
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

		if err == nil {
			// A provider that returns neither a result nor an error is treated as a failure
			// so we never fall through with a nil error and a nil payload.
			err = errors.New("provider returned no result")
		}
		lastErr = err

		// Do not try fallback providers when the caller canceled or the overall budget expired.
		if action == actionAbortRequest || ctx.Err() != nil {
			break
		}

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

func (g *gatewayImpl) executeProviderWithRetry(ctx context.Context, p Provider, req GatewayRequest) (*ProviderResult, int, providerErrorAction, error) {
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
				return nil, retries, actionAbortRequest, ctx.Err()
			case <-time.After(time.Duration(attempt) * g.retryBackoff):
			}
		}

		res, err := p.Execute(ctx, req)
		if err == nil {
			return res, retries, actionFallbackNextProvider, nil
		}

		lastErr = err

		// Classify the failure to decide whether to retry, fall back, or abort immediately.
		action := classifyProviderError(ctx, err)
		if action != actionRetrySameProvider {
			return nil, retries, action, err
		}
	}

	return nil, retries, actionFallbackNextProvider, lastErr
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
	// Gemini rejects requests where contents[0].parts is empty or null.
	if len(userParts) == 0 {
		return nil, errors.New("gemini request requires non-empty prompt or PDF payload")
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
		text = truncateUTF8(text, maxOllamaInputChars)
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

	// Keep num_ctx large enough for 24k chars of input + system prompt + 1536 output tokens
	// so Ollama does not silently evict early tokens from the KV cache.
	reqBody := map[string]any{
		"model":  cfg.model,
		"stream": false,
		"think":  false,
		"format": formatValue,
		"options": map[string]any{
			"temperature": 0.1,
			"num_ctx":     16384,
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
