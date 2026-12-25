# travel-app

A modern travel application featuring LLM-assisted flight discovery, Google & GitHub OAuth, and user-scoped multi-modal reservation management.

**Live:** https://trip.sarl

## Overview

- **Flight Search**: Clean search interface with natural language LLM search function stubs and TODOs.
- **Bookings Management**: Unified dashboard to manage reservations across flights, trains, buses, hotels, and airbnbs (homestays).
- **LLM Gateway**: One internal interface (`internal/llm/gateway.go`) fronts Gemini and Ollama for both confirmation-PDF parsing and natural-language flight search — enforcing JSON schemas, per-call timeouts, two retries on temporary errors, provider fallback, and token/cost logging to Axiom plus the `chat_sessions` table ([ADR-0012](./docs/adr/0012-internal-llm-gateway.md)).
- **Stack**: Go (Gin, SQLite / Turso libSQL) backend with a SvelteKit (TypeScript) frontend.
- **Hosting & Services**: Deployed on [Render](https://render.com) with [Turso](https://turso.tech) for persistent libSQL/SQLite storage, [Aiven for Valkey](https://aiven.io/valkey) for server-side sessions, and [Axiom](https://axiom.co) for telemetry and error logging (`AXIOM_TOKEN`, optional).

## Quick Start

```bash
# Build frontend and backend
make build

# Run backend server (http://localhost:8080)
make server

# Run frontend dev server (http://localhost:5173)
make dev
```

## Testing

```bash
go test ./...    # Backend tests
npm run check    # Frontend type check
```
