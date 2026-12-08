#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
PORT="${E2E_PORT:-18080}"

if [[ ! -d "$ROOT_DIR/build" ]]; then
  (cd "$ROOT_DIR" && npm run build)
fi

if [[ ! -x "$ROOT_DIR/travel-app" ]]; then
  (cd "$ROOT_DIR" && go build -o travel-app .)
fi

TMP_RUN_DIR="$(mktemp -d "${TMPDIR:-/tmp}/travel-app-e2e.XXXXXX")"
SERVER_PID=""

cleanup() {
  if [[ -n "$SERVER_PID" ]] && kill -0 "$SERVER_PID" 2>/dev/null; then
    kill "$SERVER_PID" 2>/dev/null || true
    wait "$SERVER_PID" 2>/dev/null || true
  fi
  rm -rf "$TMP_RUN_DIR"
}
trap cleanup EXIT INT TERM

ln -s "$ROOT_DIR/build" "$TMP_RUN_DIR/build"
mkdir -p "$TMP_RUN_DIR/db"
cp "$ROOT_DIR/db/schema.sql" "$TMP_RUN_DIR/db/schema.sql"
cp "$ROOT_DIR/db/seed_data.sql" "$TMP_RUN_DIR/db/seed_data.sql"

cd "$TMP_RUN_DIR"
ENV=development \
PORT="$PORT" \
APP_BASE_URL="http://127.0.0.1:${PORT}" \
ENABLE_MOCK_OAUTH=true \
ENABLE_DEMO_LOGIN=false \
SESSION_STORE=cookie \
SESSION_SECRET=e2e-test-session-secret \
TURSO_DATABASE_URL="${TURSO_DATABASE_URL:-http://127.0.0.1:8081}" \
  "$ROOT_DIR/travel-app" -host 127.0.0.1 -port "$PORT" &
SERVER_PID=$!
wait "$SERVER_PID"
