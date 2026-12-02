# 0002. OS-Automatic Dark Mode via CSS Custom Properties

## Metadata
- **Status**: Accepted
- **Date**: 2026-12-01
- **Deciders**: Ogechukwu Flagg-Igbo
- **Consulted**: Core Contributors
- **Informed**: All Team Members

---

## Context & Problem Statement
Travel App's Material theme (introduced in `19b7059`) defined light-mode design tokens in `:root` inside `src/app.css`. Users running macOS, Windows, iOS, or Android in dark mode had no dark surface palette, and `src/routes/+error.svelte` still referenced legacy variables (`--muted`, `--accent`, `--accent-hover`) rather than the current design tokens.

We needed dark mode support across all pages and components without adding client-side state complexity or flash-of-unstyled-content (FOUC) on initial load.

## Decision Drivers
- Zero flash-of-unstyled-content (FOUC) on SSR/initial paint.
- Automatic alignment with the user's OS/browser color-scheme preference.
- Minimal maintenance overhead: single source of truth for theme tokens in `src/app.css`.
- Consistent token usage across all routes, including error pages (`src/routes/+error.svelte`).

## Considered Options
- **Option 1**: OS-automatic dark mode using `@media (prefers-color-scheme: dark)` overriding `:root` CSS custom properties in `src/app.css`.
- **Option 2**: Manual theme toggle persisted in `localStorage` with a blocking inline `<script>` in `src/app.html` and a `data-theme` attribute.
- **Option 3**: CSS utility framework dark-mode classes (e.g., Tailwind `dark:` variants) on individual components.

## Decision Outcome
Chosen Option: **Option 1 (`@media (prefers-color-scheme: dark)` overriding `:root` tokens in `src/app.css`)**, implemented in commit `3a67ab65668ae118fa4f3cd3e1651896ad84cabc`.

By overriding `--brand-primary`, `--bg`, `--surface`, `--surface-alt`, `--border`, `--text`, `--text-muted`, semantic status tokens (`--success`, `--warning`, `--danger`, `--info`), and elevation shadows (`--shadow-sm`, `--shadow-md`) inside `@media (prefers-color-scheme: dark)`, the entire SvelteKit frontend adapts automatically to OS appearance without JavaScript. `src/routes/+error.svelte` was also updated to use `--text-muted`, `--brand-primary`, `--brand-primary-hover`, and `--radius-sm`.

## Consequences
### Positive Impacts
- Zero JavaScript required and zero FOUC on page load.
- All pages and components automatically inherit dark mode via existing CSS variables.
- Easy to extend later: if a manual in-app theme switcher is needed in the future, `data-theme="dark"` / `data-theme="light"` selectors can be layered onto the same token definitions.

### Negative Impacts / Trade-offs
- Users cannot override their OS preference inside the app without a future manual toggle.
- Visual regression coverage requires capturing both light and dark mode screenshots (`screenshots/*-dark.png`).

## Validation & Benchmarks
- Verified across all routes and key components with dark mode screenshots added in commit `3a67ab65668ae118fa4f3cd3e1651896ad84cabc`:
  - `screenshots/01-home-flights-dark.png`
  - `screenshots/02-bookings-dark.png`
  - `screenshots/03-route-finder-dark.png`
  - `screenshots/04-route-finder-chat-dark.png`
  - `screenshots/05-not-found-dark.png`
  - `screenshots/component-navbar-dark.png`
  - `screenshots/component-footer-dark.png`
  - `screenshots/component-route-chat-card-dark.png`

## References & Related Artifacts
- Commit [`3a67ab65668ae118fa4f3cd3e1651896ad84cabc`](https://github.com/FlaggIgbo/travel-app/commit/3a67ab65668ae118fa4f3cd3e1651896ad84cabc)
- `src/app.css`
- `src/routes/+error.svelte`
