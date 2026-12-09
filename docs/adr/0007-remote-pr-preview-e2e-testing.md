# [ADR-0007] Run CI Playwright E2E Tests Against Deployed Render PR Previews

## Metadata
- **Status**: Accepted
- **Date**: 2026-12-09
- **Deciders**: Travel App Maintainers
- **Consulted**: —
- **Informed**: Engineering Team

---

## Context & Problem Statement
Previously, `.github/workflows/ci.yml` ran two separate Playwright E2E jobs on pull requests:
1. `playwright-tests`: built the Svelte frontend and Go binary inside GitHub Actions, started a local `libsql-server` service container, and ran Playwright against `http://127.0.0.1:18080`.
2. `remote-e2e`: waited for the Render PR Preview (`https://travel-app-pr-<PR_NUMBER>.onrender.com`) and ran the same Playwright suite against the deployed preview environment.

Running both jobs duplicated CI minutes and Playwright browser installs, while the local CI job only validated an artificial localhost setup rather than the real deployed container, TLS/proxy headers, Turso Cloud connection, and production environment variables.

## Decision Drivers
- **Production-like verification**: E2E tests in CI should validate the actual deployed lower environment (Render PR Preview) rather than an ephemeral localhost build.
- **Reduced CI redundancy**: Avoid building the full Go + Svelte app twice in CI when Render already builds and deploys every PR.
- **Preserve fast local developer workflow**: Local `npm run test:e2e` must still work against `localhost` without needing a deployed Render environment.

## Considered Options
- **Option 1: Keep both `playwright-tests` (localhost) and `remote-e2e` (Render PR Preview)** — Redundant E2E runs on every PR, slower CI feedback, and extra maintenance.
- **Option 2: Run only localhost `playwright-tests` in CI** — Faster than waiting on Render, but misses deployment, reverse-proxy (`X-Forwarded-Proto`), Turso Cloud, and Dockerfile issues.
- **Option 3: Run CI Playwright E2E exclusively against Render PR Previews; keep localhost `webServer` for local dev** — Single authoritative CI E2E signal against the real deployed preview, while `playwright.config.ts` falls back to `./scripts/start-e2e-server.sh` when `PLAYWRIGHT_BASE_URL` is unset.

## Decision Outcome
Chosen Option: **Option 3**, because:
It focuses CI E2E testing on the deployed lower environment (`https://travel-app-pr-${{ github.event.pull_request.number }}.onrender.com`) where real Docker build, Turso Cloud, cookie/OAuth configuration, and Render routing are exercised together, while keeping local `npm run test:e2e` self-contained.

Key implementation details:
- Removed the `playwright-tests` job from `.github/workflows/ci.yml`, retaining `unit-tests` (Svelte typecheck + `go test -v ./...`) and `remote-e2e` (on `pull_request`).
- `remote-e2e` polls `${PREVIEW_URL}/api/auth/me` (and `/` for `200`) up to 36 times (10s interval) before running `npm run test:e2e` with `PLAYWRIGHT_BASE_URL`.
- `playwright.config.ts` disables `webServer` when `PLAYWRIGHT_BASE_URL` is set and launches `./scripts/start-e2e-server.sh` on `127.0.0.1:18080` when run locally without `PLAYWRIGHT_BASE_URL`.

## Consequences
### Positive Impacts
- CI E2E catches real deployment, environment variable, and reverse-proxy issues on every PR.
- Eliminates duplicate Go/Node builds and `libsql-server` service setup from GitHub Actions.
- Local developers still have one-command `npm run test:e2e` against `localhost`.

### Negative Impacts / Trade-offs
- `remote-e2e` depends on Render PR Previews being enabled and healthy; Render build delays or outages can block PR checks.
- Push events to `main`/`master` run `unit-tests` only (since PR previews are tied to `pull_request` events).

### Neutral / Operational
- Failed remote Playwright traces, screenshots, and reports are uploaded as the `remote-playwright-test-failures` GitHub Actions artifact (7-day retention).

## Validation & Benchmarks
- Pull request CI runs `unit-tests` and `remote-e2e` against `https://travel-app-pr-<number>.onrender.com`.
- Local E2E runs via `npm run test:e2e` using `playwright.config.ts` and `scripts/start-e2e-server.sh`.

## References & Related Artifacts
- [`.github/workflows/ci.yml`](../../.github/workflows/ci.yml)
- [`playwright.config.ts`](../../playwright.config.ts)
- [`scripts/start-e2e-server.sh`](../../scripts/start-e2e-server.sh)
- [`render.yaml`](../../render.yaml)
