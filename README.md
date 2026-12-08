# travel-app

A modern travel application featuring LLM-assisted flight discovery, Google & GitHub OAuth, and user-scoped multi-modal reservation management.

**Live:** https://trip.sarl

## Overview

- **Flight Search**: Clean search interface with natural language LLM search function stubs and TODOs.
- **Bookings Management**: Unified dashboard to manage reservations across flights, trains, buses, hotels, and airbnbs (homestays).
- **Stack**: Go (Gin, SQLite / Turso libSQL) backend with a SvelteKit (TypeScript) frontend.
- **Hosting & Services**: Deployed on [Render](https://render.com) with [Turso](https://turso.tech) for persistent libSQL/SQLite storage and optional [Upstash](https://upstash.com) Redis (or stateless HMAC-SHA256 cookies) for sessions.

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
