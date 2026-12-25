# [ADR-0012] Internal LLM Gateway for Schema-Enforced, Retried, Metered Provider Calls

## Metadata
- **Status**: Accepted
- **Date**: 2026-12-25
- **Deciders**: Ogechukwu Flagg-Igbo
- **Related**: [ADR-0005](./0005-turso-libsql-database.md) (Turso/libSQL), [ADR-0011](./0011-atomic-valkey-rate-limiting.md) (rate limits on LLM endpoints)

---

## Context & Problem Statement

Two features call LLM providers directly:

1. **Confirmation PDF reader** (`internal/llm/confirmation_pdf.go`) — Gemini multimodal (raw PDF) and Ollama Cloud (`/api/chat`).
2. **Flight search prompt parser** (`internal/llm/flights.go`) — natural language → structured search criteria.

Each feature previously owned its own HTTP request building, timeouts, response decoding, and fallback ordering. Adding a third provider (or a new feature) meant copying that code again. Three concrete gaps existed:

- **No schema enforcement.** Prompts asked for JSON, but nothing verified which fields came back. A truncated or partial model reply silently produced zero-value structs.
- **No retries for temporary failures.** A `503`/`429`/timeout from Gemini immediately fell through to the next provider (or to the offline parser), discarding a recoverable call.
- **No cost visibility.** Token counts and estimated spend were never captured, so per-session LLM cost was unknown.

## Decision Drivers

- **Single seam for features**: features call one internal interface; provider details live in one place.
- **Structured outputs across providers**: must work for Gemini *and* Ollama (Cloud and local), without OpenAI.
- **Bounded latency**: every call has a timeout; retries must be capped.
- **Graceful degradation**: a dead provider falls back, and the existing offline deterministic parsers remain the final safety net.
- **Observability & cost control**: record tokens, cost, latency, retries, and errors; store per-session usage in Turso.

## Considered Options

- **Option 1: Thin `Gateway` interface in `internal/llm` with pluggable `Provider`s** — schema converted per provider (`responseSchema` for Gemini, JSON-schema `format` for Ollama), shared retry/timeout/fallback/telemetry logic in one `Execute`.
- **Option 2: One generic HTTP client + provider-specific branches inside each feature** — least new abstractions, but keeps duplicating request/response handling and re-introduces the original gaps per feature.
- **Option 3: Adopt a third-party LLM SDK** — brings provider coverage for free, but adds a dependency (and OpenAI-shaped APIs) for only two providers, and hides the schema/timeouts behavior we want to control.

## Decision Outcome

Chosen Option: **Option 1 — a lightweight internal gateway**.

### Architecture & Implementation

1. **`llm.Gateway`** (`internal/llm/gateway.go`):
   ```go
   type Gateway interface {
       Execute(ctx context.Context, req GatewayRequest) (*GatewayResponse, error)
   }
   ```
   `GatewayRequest` carries `ChatSessionID`, `SystemPrompt`, `Prompt`, optional `PDFData` (multimodal), `Schema`, and `Timeout`. `GatewayResponse` returns `RawJSON`, provider/model/engine, `TokensUsed`, `EstimatedCost`, `Duration`, and `Retries`.
2. **Providers** implement `Name() / Model() / EngineName() / Execute()`:
   - `GeminiProvider` — `generateContent` with `responseMimeType: application/json` **and** `responseSchema` generated from `JSONSchema.ToGeminiSchema()`; reads `usageMetadata` for token counts.
   - `OllamaProvider` — `/api/chat` with `format` set to a JSON-schema object (falling back to `"json"` when no schema is supplied); reads `prompt_eval_count` / `eval_count`.
3. **Schema enforcement**: the gateway validates every response after `stripJSONFences` against `JSONSchema.Required`. A reply missing required fields counts as a provider failure and triggers fallback.
4. **Timeouts, retries, fallback**: per-request timeout (default 30s Gemini / 90s Ollama); `maxRetries = 2` for temporary errors only (`429`, `5xx`, timeouts, connection resets/refusals, EOF); `4xx` client/auth errors are never retried. Provider order is environment-driven: production `Gemini → Ollama Cloud`, elsewhere `Ollama (Cloud or local) → Gemini (if key set)`.
5. **Metering**: each successful call emits a `gateway.request` event to Axiom (provider, model, tokens, cost, latency, retries, session id) and, when a usage recorder is configured, inserts a row via `db.DB.RecordLLMUsage`.
6. **Persistence** (`db/schema.sql`, `internal/db/db.go`): new `chat_sessions` table with `chat_session_id`, `tokens_used`, `estimated_cost` (plus `id`, `created_at`), created by schema script and by `ensureLLMUsageTable()` for pre-existing databases. `*db.DB` is wired in as the recorder at startup (`llm.SetUsageRecorder`) and per-handler.
7. **Feature adoption**:
   - `ParseConfirmationPDF` calls the gateway with `confirmationSchema`, keeps `builtin-pdf-parser` as the final fallback, and reports `parserEngine` from the gateway.
   - `ParseNaturalLanguagePrompt` calls the gateway with `flightSearchIntentSchema`, then normalizes the intent (one-way detection, defaults) and falls back to the deterministic heuristic parser if the gateway fails.

## Consequences

### Positive Impacts
- PDF reader and flight search share one call path: new providers or features touch one file.
- Malformed model output is rejected instead of silently becoming empty fields.
- Transient upstream failures are recovered without user-visible degradation.
- Token usage, estimated cost (`gemini-3.5-flash-lite` $0.075/$0.30 per 1M in/out, `gemini-3.5-flash` $0.15/$0.60, Ollama Cloud $0.20 per 1M, local Ollama free), latency, and retries are queryable per chat session.

### Negative Impacts / Trade-offs
- Retries add up to two extra round-trips before fallback, so a fully failing provider costs more wall-clock time (bounded by per-attempt timeouts).
- Cost figures are estimates from a static price table in code; pricing changes require a code change.
- `chat_sessions` is append-only per request (one row per call), not one row per session; aggregation happens at query time.

### Neutral / Operational
- Provider ordering is controlled by `ENV`, `GEMINI_API_KEY`, `OLLAMA_API_KEY`, `OLLAMA_BASE_URL`, `OLLAMA_MODEL`, `GEMINI_MODEL`; no new secrets.
- Unit tests inject fake providers/recorders via `WithProviders`, `WithUsageRecorder`, `WithRetryBackoff`, and `SetDefaultGateway`, so the suite stays offline.

## Validation & Benchmarks

- `internal/llm/gateway_test.go`: retry-twice-then-succeed, permanent-error-not-retried, fallback after retries exhausted, schema rejection of missing required fields, Gemini/Ollama schema conversion, cost math, prompt-parse via gateway, heuristic fallback when the gateway fails, and Gemini request shape (`responseMimeType`, `responseSchema`, `usageMetadata`).
- `internal/llm/confirmation_pdf_test.go`: existing PDF tests still pass, with the production fallback test now asserting 3 Gemini attempts (1 + 2 retries) before Ollama Cloud.
- `internal/db/db_test.go`: `chat_sessions` insert/query round-trip.

## References & Related Artifacts

- `internal/llm/gateway.go`, `internal/llm/gateway_test.go`
- `internal/llm/confirmation_pdf.go`, `internal/llm/flights.go`
- `internal/db/db.go` (`RecordLLMUsage`, `GetLLMUsageBySession`), `db/schema.sql`
- Gemini structured output: `generationConfig.responseSchema`; Ollama structured output: `format` as JSON schema
