# [ADR-0004] Passwordless Google & GitHub OAuth with `oauth_accounts` and User-Scoped Bookings

## Metadata
- **Status**: Accepted
- **Date**: 2026-12-08
- **Deciders**: Travel App Maintainers
- **Supersedes**: Prototype email-only login from [ADR-0003](./0003-memcached-sessions-and-users-table.md) (retains bookings-only auth gating)

---

## Context & Problem Statement
ADR-0003 introduced sessions and a `users` table with an email-only prototype login (`POST /api/auth/login`, `POST /api/auth/register`) and left `bookings` unscoped across users. Before exposing the app beyond local prototypes, we need:
1. Real passwordless authentication via **Google** and **GitHub** OAuth2.
2. Safe multi-provider identity linking without trusting unverified emails or breaking when a user changes their email at a provider.
3. Per-user tenancy (`user_id`) on `bookings` so each signed-in user only sees and mutates their own reservations.
4. Complete removal of the insecure email-only login while supporting offline local development and E2E testing without real third-party OAuth credentials.

## Decision Drivers
- **Security**: Eliminate passwordless email-spoofing; verify email ownership before linking providers; protect OAuth callbacks against CSRF and authorization code interception.
- **Minimal Privilege & Privacy**: Request only identity scopes and discard provider access tokens immediately after resolving the user profile.
- **Multi-Provider Continuity**: Users should be able to sign in with Google or GitHub and reach the same account if their email is verified.
- **Local & E2E Testability**: Developers and automated tests must be able to exercise the full OAuth redirect/callback flow offline.

## Considered Options
- **Option 1: Email as primary key in `users` without `oauth_accounts`** — Simpler schema, but breaks if a user changes their email at a provider and risks account takeover on unverified emails.
- **Option 2: Separate `oauth_accounts` table + verified-email linking + PKCE/CSRF state cookie** — Cleanly separates provider identities `(provider, provider_user_id)` from `users(id)` while safely linking verified emails.

## Decision Outcome
Chosen Option: **Option 2**, implemented as follows:
1. **Separate `oauth_accounts` table:** Added `oauth_accounts(provider, provider_user_id, user_id)` with primary key `(provider, provider_user_id)` and `ON DELETE CASCADE` referencing `users(id)`.
2. **Verified-email auto-linking:** `DB.UpsertOAuthUser` resolves by `(provider, provider_user_id)` first; only links a new provider to an existing `users.email` row when `email_verified == true`.
3. **Minimal OAuth scopes & no stored provider tokens:** Requests `openid email profile` (Google, with PKCE `S256`) and `read:user user:email` (GitHub, checking `/user/emails` for `verified`). Provider access tokens are discarded immediately after fetching user identity.
4. **CSRF protection & cookies:** Uses a short-lived `HttpOnly; SameSite=Lax` cookie (`travel_oauth_state`) holding random `state`, PKCE `verifier`, and validated relative `next` path. Sets `Secure` automatically when served over TLS / `X-Forwarded-Proto: https`.
5. **Routes:** Replaced `POST /api/auth/login` and `POST /api/auth/register` with `GET /api/auth/{google|github}`, `GET /api/auth/{google|github}/callback`, and `POST /api/auth/demo` (returns `404` unless `ENABLE_DEMO_LOGIN=true`).
6. **In-memory Mock OAuth Server:** Added `MockOAuthServer` (`internal/api/mock_oauth.go`), enabled via `ENABLE_MOCK_OAUTH=true` (disabled in production `render.yaml`), to simulate Google and GitHub OAuth2 authorization, token exchange, and userinfo/emails endpoints locally.
7. **Per-user bookings scoping:** Added `bookings.user_id` (with automatic migration for legacy tables) and enforced `WHERE user_id = ?` across `ListBookings`, `GetBooking`, `CreateBooking`, `UpdateBooking`, and `DeleteBooking`.

## Consequences
### Positive Impacts
- Eliminates unauthenticated email-only impersonation while preserving frictionless anonymous access to Flight Search and Route Finder.
- Users cannot view, modify, or delete another user's bookings.
- Full OAuth callback, PKCE, and CSRF flows can be tested deterministically offline via `MockOAuthServer`.

### Negative Impacts / Trade-offs
- Requires configuring `GOOGLE_CLIENT_ID`/`GOOGLE_CLIENT_SECRET` and `GITHUB_CLIENT_ID`/`GITHUB_CLIENT_SECRET` in deployed environments.
- Adds a `/privacy` page and OAuth callback URL management (`APP_BASE_URL`).

## Validation & Benchmarks
- `go test -v ./internal/api ./internal/db` covers OAuth state/CSRF validation, PKCE, verified-email linking, `ENABLE_DEMO_LOGIN` gating, and per-user booking isolation.
- `e2e/oauth-and-app.spec.ts` exercises OAuth sign-in, session persistence, and user-scoped bookings end-to-end.

## References & Related Artifacts
- [`db/schema.sql`](../../db/schema.sql)
- [`internal/api/oauth.go`](../../internal/api/oauth.go)
- [`internal/api/mock_oauth.go`](../../internal/api/mock_oauth.go)
- [`internal/api/auth.go`](../../internal/api/auth.go)
- [`internal/db/auth.go`](../../internal/db/auth.go)
- [`src/routes/privacy/+page.svelte`](../../src/routes/privacy/+page.svelte)
