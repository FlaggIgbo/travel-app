# travel-app

A pseudo-Kayak travel application prototype featuring LLM-assisted flight discovery and multi-modal reservation management.

## Overview

- **Flight Search**: Kayak-style interface with natural language LLM search function stubs and TODOs.
- **Bookings Management**: Unified dashboard to manage reservations across flights, trains, and buses.
- **Stack**: Go (Gin, SQLite) backend with a SvelteKit (TypeScript) frontend.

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
