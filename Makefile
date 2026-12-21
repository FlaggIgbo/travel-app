.PHONY: build build-frontend build-server dev server serve test test-unit test-e2e screenshots install-hooks sync-airports sync-stations

# Refresh embedded OpenTravelData + OurAirports global airport dataset
sync-airports:
	go run ./scripts/sync_airports.go

# Refresh embedded rail/bus station registry (add --live to merge OPTD + Wikidata)
sync-stations:
	go run ./scripts/sync_stations.go

# Build frontend + Go binary
build: build-frontend build-server

build-frontend:
	npm run build

build-server:
	go build -o travel-app .

# Dev: run Vite (proxies /api to backend) and Go server separately
dev:
	npm run dev

server:
	go run .

# Full production run (requires: make build first)
serve: build
	./travel-app

# Run Go unit tests
test-unit:
	go test -v ./...

# Run Playwright E2E tests against mock OAuth local server
test-e2e: build
	npm run test:e2e

# Run unit + Playwright E2E tests
test: test-unit test-e2e

# Regenerate light/dark UI screenshots
screenshots:
	./scripts/update_screenshots.sh

# Enable tracked git hooks (auto-updates screenshots on commit)
install-hooks:
	git config core.hooksPath .githooks
