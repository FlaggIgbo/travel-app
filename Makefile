.PHONY: build build-frontend build-server dev server serve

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
