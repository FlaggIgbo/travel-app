#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT_DIR"

PORT="${SCREENSHOT_PORT:-8089}"
APP_URL="http://127.0.0.1:${PORT}"

echo "[screenshots] Building frontend and backend..."
npm run build --silent
go build -o travel-app .

echo "[screenshots] Starting temporary server on ${APP_URL}..."
TURSO_DATABASE_URL="${TURSO_DATABASE_URL:-http://127.0.0.1:8081}" SESSION_STORE=cookie SESSION_SECRET=dev-screenshots-secret ENABLE_DEMO_LOGIN=true ./travel-app -host 127.0.0.1 -port "$PORT" >/tmp/travel-app-screenshots.log 2>&1 &
SERVER_PID=$!

cleanup() {
  if kill -0 "$SERVER_PID" 2>/dev/null; then
    kill "$SERVER_PID" 2>/dev/null || true
    wait "$SERVER_PID" 2>/dev/null || true
  fi
}
trap cleanup EXIT

for _ in $(seq 1 40); do
  if curl -fsS "${APP_URL}/api/auth/me" >/dev/null 2>&1; then
    break
  fi
  sleep 0.25
done

if ! curl -fsS "${APP_URL}/api/auth/me" >/dev/null 2>&1; then
  echo "[screenshots] Server failed to start. Log:" >&2
  cat /tmp/travel-app-screenshots.log >&2
  exit 1
fi

echo "[screenshots] Capturing light and dark screenshots..."
if python3 -c "import selenium" >/dev/null 2>&1; then
  APP_URL="$APP_URL" python3 scripts/take_screenshots.py
elif command -v uv >/dev/null 2>&1; then
  APP_URL="$APP_URL" uv run --with selenium python3 scripts/take_screenshots.py
else
  echo "[screenshots] Error: neither python3+selenium nor uv found." >&2
  exit 1
fi
