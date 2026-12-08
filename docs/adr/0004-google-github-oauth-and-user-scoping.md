# [ADR-0004] Passwordless Google & GitHub OAuth with `oauth_accounts` and User-Scoped Bookings

## Metadata
- **Status**: Accepted
- **Date**: 2026-12-08
- **Deciders**: Travel App Maintainers
- **Supersedes**: Prototype email-only login from [ADR-0003](./0003-memcached-sessions-and-users-table.md) (retains Memcached session storage and bookings-only auth gating)

---

## Context & Problem Statement
ADR-0003 introduced Memcached sessions and a `users` table with an email-only prototype login (`POST /api/auth/login`, `POST /api/auth/register`) and left `bookings` unscoped across users. Before exposing the app beyond local prototypes, we need:
1. Real passwordless authentication via **Google** and **GitHub** OAuth2.
2. Safe multi-provider identity linking without trusting unverified emails or breaking when a user changes their email at a provider.
3. Per-user tenancy (`user_id`) on `bookings` so each signed-in user only sees and mutates their own reservations.
4. Complete removal of the insecure email-only login while keeping a strictly opt-in `ENABLE_DEMO_LOGIN=true` bypass for offline dev/screenshot runs.

## Decision Outcome
1. **Separate `oauth_accounts` table:** Added `oauth_accounts(provider, provider_user_id, user_id)` with primary key `(provider, provider_user_id)` and `ON DELETE CASCADE` referencing `users(id)` (`PRAGMA foreign_keys = ON`).
2. **Verified-email auto-linking:** `DB.UpsertOAuthUser` resolves by `(provider, provider_user_id)` first; only links a new provider to an existing `users.email` row when `email_verified == true`.
3. **Minimal OAuth scopes & no stored provider tokens:** Requests `openid email profile` (Google, with PKCE `S256`) and `read:user user:email` (GitHub, checking `/user/emails` for `verified`). Provider access tokens are discarded immediately after fetching user identity.
4. **CSRF protection & cookies:** Uses a short-lived `HttpOnly; SameSite=Lax` cookie (`travel_oauth_state`) holding random `state`, PKCE `verifier`, and validated relative `next` path. Sets `Secure` automatically when served over TLS / `X-Forwarded-Proto: https`.
5. **Routes:** Replaced `POST /api/auth/login` and `POST /api/auth/register` with `GET /api/auth/{google|github}`, `GET /api/auth/{google|github}/callback`, and `POST /api/auth/demo` (returns `404` unless `ENABLE_DEMO_LOGIN=true`).
6. **Per-user bookings scoping:** Added `bookings.user_id` (with automatic migration for existing SQLite files) and enforced `WHERE user_id = ?` across `ListBookings`, `GetBooking`, `CreateBooking`, `UpdateBooking`, and `DeleteBooking`.
