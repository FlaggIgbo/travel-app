# Frontend build
FROM node:22-alpine AS app-builder
WORKDIR /app
COPY package.json package-lock.json* ./
RUN npm ci
COPY . .
RUN npm run build

# Go server build (pure Go SQLite, no CGO)
FROM golang:1.23-alpine AS server-builder
WORKDIR /app
COPY go.mod go.sum* ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -o travel-app .

# Final image
FROM alpine:3.20
RUN apk add --no-cache ca-certificates
WORKDIR /app
COPY --from=app-builder /app/build ./build
COPY --from=server-builder /app/travel-app .
COPY db/schema.sql db/seed_data.sql ./db/
EXPOSE 8080
ENV ENV=production
ENV PORT=8080
ENV MEMCACHED_ADDR=127.0.0.1:11211
CMD ["sh", "-c", "if [ \"$IS_PULL_REQUEST\" = \"true\" ]; then export ENV=preview; export ENABLE_MOCK_OAUTH=true; if [ -n \"$RENDER_EXTERNAL_URL\" ]; then export APP_BASE_URL=\"$RENDER_EXTERNAL_URL\"; fi; if [ -n \"$DEV_TURSO_DATABASE_URL\" ]; then export TURSO_DATABASE_URL=\"$DEV_TURSO_DATABASE_URL\"; if [ -n \"$DEV_TURSO_AUTH_TOKEN\" ]; then export TURSO_AUTH_TOKEN=\"$DEV_TURSO_AUTH_TOKEN\"; fi; fi; fi; exec ./travel-app -host 0.0.0.0"]
