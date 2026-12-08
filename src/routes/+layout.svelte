<script lang="ts">
  import '../app.css';
  import { onMount } from 'svelte';
  import { page } from '$app/stores';
  import {
    authState,
    initAuth,
    consumeAuthErrorFromURL,
    openAuthModal,
    closeAuthModal,
    startOAuthLogin,
    demoLogin,
    logout,
  } from '$lib/auth.svelte';

  let { children } = $props();

  let demoSubmitting = $state(false);

  onMount(() => {
    initAuth();
    consumeAuthErrorFromURL();
  });

  // ----------------------------------------------------------------------
  // Header Navigation & Shell Function Stubs & TODOs
  // ----------------------------------------------------------------------
  // TODO(pwa): Make the frontend a Progressive Web App (PWA) with a web app
  // manifest, theme-color support for light/dark mode, offline bookings cache,
  // and a SvelteKit service worker (src/service-worker.ts) for installability.

  // Current currency
  let selectedCurrency = $state('USD');

  /**
   * FUNCTION STUB: Switch currency preference across app.
   *
   * TODO(nav-currency):
   *  1. Fetch live FX rates from foreign exchange API (e.g. Open Exchange Rates).
   *  2. Persist chosen currency in localStorage or user profile.
   *  3. Broadcast currency change event or update global store.
   */
  function handleCurrencySwitch(newCurrency: string) {
    selectedCurrency = newCurrency;
    console.log(`[STUB] Currency changed to ${newCurrency}`);
  }

  function handleUserAuth() {
    openAuthModal();
  }

  async function handleDemoLogin() {
    demoSubmitting = true;
    try {
      await demoLogin();
    } catch {
      // authState.authError is populated by demoLogin()
    } finally {
      demoSubmitting = false;
    }
  }

  async function handleLogout() {
    await logout();
  }

  /**
   * FUNCTION STUB: Fetch user travel alerts & notification count.
   *
   * TODO(nav-notifications):
   *  1. Connect to WebSocket / SSE endpoint for live flight delays or gate changes.
   *  2. Render notification dropdown drawer.
   */
  function handleNotificationsToggle() {
    console.log('[STUB] Toggle notification drawer');
  }
</script>

<div class="layout">
  <header class="top-nav">
    <div class="nav-container">
      <div class="brand-group">
        <a href="/" class="brand-logo">
          <img
            src="/icons/icon.svg"
            alt=""
            class="brand-mark-img"
            width="34"
            height="34"
          />
          <span class="brand-name">Travel App</span>
        </a>

        <nav class="main-tabs">
          <a
            href="/"
            class="tab-link"
            class:active={$page.url.pathname === '/'}
          >
            <span class="tab-icon">✈️</span> Flights
          </a>
          <a
            href="/bookings"
            class="tab-link"
            class:active={$page.url.pathname.startsWith('/bookings')}
          >
            <span class="tab-icon">📋</span> Manage Bookings
            <span class="badge">Multi-Modal</span>
          </a>
          <a
            href="/route-finder"
            class="tab-link"
            class:active={$page.url.pathname.startsWith('/route-finder')}
          >
            <span class="tab-icon">🧭</span> Route Finder
          </a>
          <a
            href="/profile"
            class="tab-link"
            class:active={$page.url.pathname.startsWith('/profile')}
          >
            <span class="tab-icon">🪪</span> Profile
          </a>
        </nav>
      </div>

      <div class="nav-actions">
        <!-- Currency Selector Stub -->
        <select
          class="currency-select"
          value={selectedCurrency}
          onchange={(e) => handleCurrencySwitch(e.currentTarget.value)}
          aria-label="Select currency"
        >
          <option value="USD">USD ($)</option>
          <option value="EUR">EUR (€)</option>
          <option value="GBP">GBP (£)</option>
          <option value="JPY">JPY (¥)</option>
        </select>

        <button class="icon-btn" onclick={handleNotificationsToggle} title="Travel Alerts">
          🔔
        </button>

        {#if authState.user}
          <div class="user-pill" title={authState.user.email}>
            {#if authState.user.avatarUrl}
              <img
                src={authState.user.avatarUrl}
                alt={authState.user.name}
                class="user-avatar-img"
                referrerpolicy="no-referrer"
              />
            {:else}
              <span class="user-avatar">{authState.user.name.charAt(0).toUpperCase()}</span>
            {/if}
            <span class="user-name">{authState.user.name}</span>
          </div>
          <button class="signin-btn" onclick={handleLogout}>
            Sign Out
          </button>
        {:else}
          <button class="signin-btn" onclick={handleUserAuth}>
            Sign In
          </button>
        {/if}
      </div>
    </div>
  </header>

  <main class="page-content">
    {@render children()}
  </main>

  <footer class="app-footer">
    <div class="footer-container">
      <div class="footer-brand">
        <p><strong>Travel App</strong> — Multi-modal travel management &amp; AI flight discovery.</p>
        <p class="copyright">© 2026 Travel App.</p>
      </div>
      <div class="footer-links">
        <a href="/">Flight Finder</a>
        <a href="/bookings">Bookings Hub (Flights, Trains, Buses, Hotels, Homestays)</a>
        <a href="/route-finder">Route Finder</a>
        <a href="/privacy">Privacy Policy</a>
        <a href="https://github.com/FlaggIgbo/travel-app" target="_blank" rel="noopener noreferrer">GitHub</a>
      </div>
    </div>
  </footer>
</div>

{#if authState.showAuthModal}
  <div class="auth-backdrop" role="presentation" onclick={closeAuthModal}>
    <div
      class="auth-modal"
      role="dialog"
      aria-modal="true"
      aria-labelledby="auth-modal-title"
      tabindex="-1"
      onclick={(e) => e.stopPropagation()}
      onkeydown={(e) => {
        if (e.key === 'Escape') closeAuthModal();
      }}
    >
      <div class="auth-modal-header">
        <h2 id="auth-modal-title">Sign In to Travel App</h2>
        <button class="auth-close" onclick={closeAuthModal} aria-label="Close sign in dialog">
          ✕
        </button>
      </div>

      <p class="auth-subtitle">
        {authState.authPromptMessage || 'Continue with Google or GitHub to access and manage your personal bookings. No passwords required.'}
      </p>

      {#if authState.authError}
        <div class="auth-error" role="alert">{authState.authError}</div>
      {/if}

      <div class="oauth-buttons">
        <button
          type="button"
          class="oauth-btn oauth-google"
          onclick={() => startOAuthLogin('google', $page.url.pathname === '/' ? '/bookings' : $page.url.pathname)}
        >
          <svg class="oauth-icon" viewBox="0 0 24 24" aria-hidden="true">
            <path fill="#4285F4" d="M23.49 12.27c0-.79-.07-1.54-.2-2.27H12v4.51h6.47a5.53 5.53 0 0 1-2.4 3.63v3.01h3.88c2.27-2.09 3.54-5.17 3.54-8.88z"/>
            <path fill="#34A853" d="M12 24c3.24 0 5.95-1.07 7.94-2.91l-3.88-3.01c-1.07.72-2.45 1.15-4.06 1.15-3.12 0-5.77-2.11-6.72-4.95H1.29v3.11A12 12 0 0 0 12 24z"/>
            <path fill="#FBBC05" d="M5.28 14.28a7.2 7.2 0 0 1 0-4.56V6.61H1.29a12 12 0 0 0 0 10.78l3.99-3.11z"/>
            <path fill="#EA4335" d="M12 4.77c1.76 0 3.34.61 4.58 1.8l3.44-3.44C17.95 1.19 15.24 0 12 0A12 12 0 0 0 1.29 6.61l3.99 3.11c.95-2.84 3.6-4.95 6.72-4.95z"/>
          </svg>
          <span>Continue with Google</span>
        </button>

        <button
          type="button"
          class="oauth-btn oauth-github"
          onclick={() => startOAuthLogin('github', $page.url.pathname === '/' ? '/bookings' : $page.url.pathname)}
        >
          <svg class="oauth-icon" viewBox="0 0 24 24" aria-hidden="true">
            <path fill="currentColor" d="M12 .5C5.65.5.5 5.65.5 12c0 5.08 3.29 9.39 7.86 10.91.57.11.78-.25.78-.55 0-.27-.01-1.16-.02-2.11-3.2.69-3.88-1.36-3.88-1.36-.52-1.33-1.28-1.69-1.28-1.69-1.05-.71.08-.7.08-.7 1.16.08 1.77 1.19 1.77 1.19 1.03 1.77 2.7 1.26 3.36.96.1-.75.4-1.26.73-1.55-2.55-.29-5.24-1.28-5.24-5.68 0-1.25.45-2.28 1.19-3.08-.12-.29-.52-1.46.11-3.05 0 0 .97-.31 3.18 1.18a11.1 11.1 0 0 1 5.79 0c2.2-1.49 3.17-1.18 3.17-1.18.63 1.59.23 2.76.11 3.05.74.8 1.19 1.83 1.19 3.08 0 4.41-2.69 5.38-5.26 5.67.41.36.78 1.06.78 2.14 0 1.54-.01 2.79-.01 3.17 0 .31.21.67.79.55A11.51 11.51 0 0 0 23.5 12C23.5 5.65 18.35.5 12 .5z"/>
          </svg>
          <span>Continue with GitHub</span>
        </button>
      </div>

      {#if authState.demoLoginEnabled}
        <div class="auth-demo-box">
          <span>Dev mode enabled (<code>ENABLE_DEMO_LOGIN</code>)</span>
          <button
            type="button"
            class="demo-login-btn"
            disabled={demoSubmitting}
            onclick={handleDemoLogin}
          >
            {demoSubmitting ? 'Signing in...' : 'Continue as Demo User'}
          </button>
        </div>
      {/if}
    </div>
  </div>
{/if}

<style>
  .layout {
    display: flex;
    flex-direction: column;
    min-height: 100vh;
  }

  .top-nav {
    background-color: var(--surface);
    border-bottom: 1px solid var(--border);
    box-shadow: var(--shadow-sm);
    position: sticky;
    top: 0;
    z-index: 100;
  }

  .nav-container {
    max-width: 1200px;
    margin: 0 auto;
    padding: 0.75rem 1.5rem;
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 1.5rem;
  }

  .brand-group {
    display: flex;
    align-items: center;
    gap: 2rem;
  }

  .brand-logo {
    display: flex;
    align-items: center;
    gap: 0.6rem;
    text-decoration: none;
  }

  .brand-mark-img {
    display: block;
    width: 34px;
    height: 34px;
    border-radius: 9px;
    flex-shrink: 0;
  }

  .brand-name {
    font-family: var(--font-display);
    font-size: 1.15rem;
    font-weight: 700;
    letter-spacing: -0.02em;
    color: var(--text);
  }

  .main-tabs {
    display: flex;
    align-items: center;
    gap: 0.5rem;
  }

  .tab-link {
    display: inline-flex;
    align-items: center;
    gap: 0.45rem;
    padding: 0.5rem 0.9rem;
    border-radius: var(--radius-sm);
    color: var(--text-muted);
    font-size: 0.95rem;
    font-weight: 600;
    transition: all 0.15s ease;
  }

  .tab-link:hover {
    color: var(--text);
    background-color: var(--surface-alt);
  }

  .tab-link.active {
    color: var(--brand-primary);
    background-color: var(--brand-primary-soft);
  }

  .badge {
    font-size: 0.7rem;
    padding: 2px 6px;
    background: var(--surface-alt);
    color: var(--brand-primary);
    border-radius: 10px;
    border: 1px solid var(--border);
    margin-left: 2px;
  }

  .nav-actions {
    display: flex;
    align-items: center;
    gap: 0.75rem;
  }

  .currency-select {
    background-color: var(--surface-alt);
    border: 1px solid var(--border);
    color: var(--text);
    padding: 0.4rem 0.6rem;
    border-radius: var(--radius-sm);
    font-size: 0.85rem;
    cursor: pointer;
  }

  .icon-btn {
    background: none;
    border: 1px solid var(--border);
    color: var(--text);
    padding: 0.4rem 0.6rem;
    border-radius: var(--radius-sm);
    cursor: pointer;
    font-size: 0.9rem;
  }

  .signin-btn {
    background-color: var(--surface-alt);
    color: var(--text);
    border: 1px solid var(--border);
    padding: 0.45rem 1rem;
    border-radius: var(--radius-sm);
    font-weight: 600;
    font-size: 0.9rem;
    cursor: pointer;
    transition: all 0.15s ease;
  }

  .signin-btn:hover {
    border-color: var(--brand-primary);
    color: var(--brand-primary);
  }

  .user-pill {
    display: inline-flex;
    align-items: center;
    gap: 0.45rem;
    padding: 0.25rem 0.65rem 0.25rem 0.3rem;
    background-color: var(--surface-alt);
    border: 1px solid var(--border);
    border-radius: 999px;
    font-size: 0.85rem;
    font-weight: 600;
    color: var(--text);
  }

  .user-avatar {
    width: 1.5rem;
    height: 1.5rem;
    border-radius: 999px;
    background-color: var(--brand-primary);
    color: #fff;
    display: inline-flex;
    align-items: center;
    justify-content: center;
    font-size: 0.78rem;
    font-weight: 700;
  }

  .user-avatar-img {
    width: 1.5rem;
    height: 1.5rem;
    border-radius: 999px;
    object-fit: cover;
  }

  .auth-backdrop {
    position: fixed;
    inset: 0;
    background: rgba(15, 23, 42, 0.55);
    backdrop-filter: blur(4px);
    display: flex;
    align-items: center;
    justify-content: center;
    padding: 1rem;
    z-index: 1000;
  }

  .auth-modal {
    width: 100%;
    max-width: 420px;
    background: var(--surface);
    border: 1px solid var(--border);
    border-radius: var(--radius-lg, 14px);
    box-shadow: 0 24px 48px rgba(15, 23, 42, 0.22);
    padding: 1.5rem;
  }

  .auth-modal-header {
    display: flex;
    align-items: center;
    justify-content: space-between;
    margin-bottom: 0.6rem;
  }

  .auth-modal-header h2 {
    margin: 0;
    font-size: 1.15rem;
  }

  .auth-close {
    background: transparent;
    border: none;
    color: var(--text-muted);
    font-size: 1.1rem;
    cursor: pointer;
    padding: 0.25rem 0.4rem;
  }

  .auth-subtitle {
    color: var(--text-muted);
    font-size: 0.9rem;
    line-height: 1.45;
    margin: 0 0 1.25rem;
  }

  .auth-error {
    color: #b91c1c;
    background: #fef2f2;
    border: 1px solid #fecaca;
    padding: 0.6rem 0.8rem;
    border-radius: var(--radius-sm);
    font-size: 0.85rem;
    margin-bottom: 1rem;
  }

  .oauth-buttons {
    display: flex;
    flex-direction: column;
    gap: 0.75rem;
  }

  .oauth-btn {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    gap: 0.65rem;
    width: 100%;
    padding: 0.72rem 1rem;
    border-radius: var(--radius-sm);
    font-weight: 600;
    font-size: 0.95rem;
    cursor: pointer;
    transition: all 0.15s ease;
  }

  .oauth-icon {
    width: 1.15rem;
    height: 1.15rem;
    flex-shrink: 0;
  }

  .oauth-google {
    background: var(--surface);
    color: var(--text);
    border: 1px solid var(--border);
  }

  .oauth-google:hover {
    background: var(--surface-alt);
    border-color: var(--brand-primary);
  }

  .oauth-github {
    background: #24292f;
    color: #ffffff;
    border: 1px solid #24292f;
  }

  .oauth-github:hover {
    background: #1b1f23;
  }

  .auth-demo-box {
    margin-top: 1.15rem;
    padding-top: 0.9rem;
    border-top: 1px solid var(--border);
    display: flex;
    flex-direction: column;
    gap: 0.5rem;
    font-size: 0.8rem;
    color: var(--text-muted);
  }

  .demo-login-btn {
    padding: 0.5rem 0.85rem;
    border: 1px dashed var(--border);
    border-radius: var(--radius-sm);
    background: var(--surface-alt);
    color: var(--text);
    font-size: 0.84rem;
    font-weight: 600;
    cursor: pointer;
  }

  .demo-login-btn:hover {
    border-color: var(--brand-primary);
    color: var(--brand-primary);
  }

  .demo-login-btn:disabled {
    opacity: 0.65;
    cursor: not-allowed;
  }

  .page-content {
    flex: 1;
  }

  .app-footer {
    background-color: var(--surface);
    border-top: 1px solid var(--border);
    margin-top: 3rem;
    padding: 2rem 1.5rem;
  }

  .footer-container {
    max-width: 1200px;
    margin: 0 auto;
    display: flex;
    flex-wrap: wrap;
    justify-content: space-between;
    align-items: center;
    gap: 1rem;
    font-size: 0.85rem;
    color: var(--text-muted);
  }

  .copyright {
    margin-top: 0.35rem;
    font-size: 0.8rem;
  }

  .footer-links {
    display: flex;
    gap: 1.25rem;
  }

  .footer-links a:hover {
    color: var(--brand-primary);
  }

  @media (max-width: 768px) {
    .nav-container {
      flex-direction: column;
      align-items: stretch;
      gap: 0.75rem;
    }
    .brand-group {
      justify-content: space-between;
    }
    .nav-actions {
      justify-content: flex-end;
    }
  }
</style>
