# Travel App

A pseudo-Kayak travel application featuring natural language LLM flight discovery and a unified booking management system for flights, trains, and buses.

Built with **Go (Gin + SQLite)** and **SvelteKit (Svelte 5 + TypeScript + Vite)**.

---

## Features

### 1. Kayak-Style Flight Search with LLM Discovery
- **Kayak Search Interface**: Round-trip / one-way toggle, cabin classes (Economy, Premium, Business, First), origin/destination airport selector with swap capability.
- **AI / LLM Flight Finder**: Free-form natural language prompt search (`"Find nonstop flights from JFK to London next month under $700"`).
- **Function Stubs & TODOs**: Structured prompt extraction, external aggregator integration (Kayak, Skyscanner, Amadeus, MCP tools), and LLM reasoning ranking.
- **Flight Result Cards**: Shows airline badges, schedule, duration, stops, pricing in Kayak orange, AI recommendation highlights, and one-click reservation saving.

### 2. Multi-Modal Bookings Management (`/bookings`)
- **Unified Itinerary Manager**: Supports **Flights** ✈️, **Trains** 🚆 (Amtrak, Eurostar), and **Buses** 🚌 (FlixBus, Greyhound).
- **Metrics Bar**: Total reservations, upcoming trips, and transportation breakdown.
- **Filtering & Search**: Filter by mode (`flight`, `train`, `bus`), status (`confirmed`, `upcoming`, `completed`, `cancelled`), or search text.
- **Reservation Actions**:
  - Add new reservations via modal form.
  - Quick-edit reservation details.
  - Cancel / update booking status.
  - Copy PNR / confirmation codes.
  - Function stubs & TODOs for calendar export (.ics), PDF generation, and automated email sync.

---

## Architecture & Code Structure

```
travel-app/
├── internal/
│   ├── api/             # Gin REST API handlers with function stubs & TODOs
│   │   ├── handlers.go  # LLM search, CRUD bookings endpoints
│   │   └── api_test.go  # API endpoint unit tests
│   ├── db/              # SQLite database layer with auto-migration & seed data
│   │   ├── db.go        # CRUD operations for bookings (flight, train, bus)
│   │   └── db_test.go   # Database integration tests
│   ├── llm/             # LLM flight search pipeline
│   │   └── flights.go   # Prompt parser stubs, aggregator stubs, ranking & TODOs
│   └── server/          # Gin engine setup, static SvelteKit asset serving
├── db/
│   ├── schema.sql       # Bookings schema
│   └── seed_data.sql    # Initial realistic travel reservations
├── src/
│   ├── routes/
│   │   ├── +layout.svelte          # Kayak-style navigation bar, shell stubs & TODOs
│   │   ├── +page.svelte            # Flight search & LLM assistant stubs & TODOs
│   │   └── bookings/+page.svelte   # Multi-modal bookings manager stubs & TODOs
│   ├── app.css                     # Kayak orange design tokens & dark styling
│   └── app.html                    # Root HTML document
├── main.go              # Server entry point
├── package.json         # SvelteKit dependencies & scripts
├── go.mod               # Go module definition (travel-app)
└── Makefile             # Development & build automation commands
```

---

## Function Stubs & TODOs Reference

### Backend
- `internal/llm/flights.go`:
  - `ParseNaturalLanguagePrompt(ctx, prompt)`: Schema-constrained LLM entity extractor (Gemini/OpenAI) for airports, dates, cabins, and budget.
  - `SearchAirlineAggregators(ctx, intent)`: External API client / MCP flight tool integration.
  - `RankAndExplainWithLLM(ctx, intent, candidates)`: Personalized trade-off evaluation and conversational summary generator.
  - `ExecuteLLMFlightSearch(ctx, req)`: Pipeline orchestrator with realistic candidate fallback.
- `internal/api/handlers.go`:
  - `LLMFlightSearch`: Natural language flight search endpoint.
  - `ListBookings`, `CreateBooking`, `UpdateBooking`, `DeleteBooking`: Unified reservation management endpoints.

### Frontend
- `src/routes/+page.svelte`:
  - `handleLLMFlightSearch`: Natural language search submission, validation, and session caching.
  - `handleFilterFlights`: Client-side multi-facet filtering (alliances, stops, price).
  - `handleSortFlights`: Multi-attribute sorting comparator.
  - `handleBookFlight`: Quick-booking pipeline saving flight offers directly into the bookings manager.
  - `handleSetPriceAlert`: Fare tracking subscription.
- `src/routes/bookings/+page.svelte`:
  - `loadBookings`: Filtered queries and pagination.
  - `handleSaveBooking`: Modal-driven reservation creation and updates.
  - `handleDeleteBooking`: Cancellation dialog and removal.
  - `handleExportItinerary`: Calendar (.ics) and PDF export stubs.
  - `handleSyncEmailReservations`: Email parser / inbox sync stub.

---

## Getting Started

### 1. Build and Run
```bash
# Build frontend and compile Go binary
make build

# Start server (runs on http://localhost:8080)
make server
```

Or run everything with npm:
```bash
npm run build:full
./travel-app
```

### 2. Development Mode
Run the backend and Vite dev server with proxy support:
```bash
# Terminal 1: Backend
go run .

# Terminal 2: Frontend (Vite)
npm run dev
```

### 3. Testing
```bash
# Run backend tests
go test ./...

# Run frontend type and template check
npm run check
```
