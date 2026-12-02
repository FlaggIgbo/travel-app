<script lang="ts">
  import '../app.css';
  import { onMount } from 'svelte';
  import { page } from '$app/stores';
  import {
    authState,
    initAuth,
    openAuthModal,
    closeAuthModal,
    login,
    register,
    logout,
  } from '$lib/auth.svelte';

  let { children } = $props();

  let authName = $state('');
  let authEmail = $state('');
  let authError = $state<string | null>(null);
  let authSubmitting = $state(false);

  onMount(() => {
    initAuth();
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
    authError = null;
    openAuthModal('login');
  }

  function fillDemoCredentials() {
    authState.authModalMode = 'login';
    authEmail = 'alex@travelapp.demo';
    authError = null;
  }

  async function handleAuthSubmit(e: Event) {
    e.preventDefault();
    authError = null;
    authSubmitting = true;
    try {
      if (authState.authModalMode === 'login') {
        await login(authEmail);
      } else {
        await register(authName, authEmail);
      }
    } catch (err) {
      authError = err instanceof Error ? err.message : 'Authentication failed';
    } finally {
      authSubmitting = false;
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
          <span class="brand-mark">✈</span>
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
            <span class="user-avatar">{authState.user.name.charAt(0).toUpperCase()}</span>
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
        <p><strong>Travel App</strong> — Multi-modal travel management with LLM flight search stubs.</p>
        <p class="copyright">© 2026 Travel App. Function Stubs & TODOs architecture.</p>
      </div>
      <div class="footer-links">
        <a href="/">Flight Finder</a>
        <a href="/bookings">Bookings Hub (Flights, Trains, Buses, Hotels, Homestays)</a>
        <a href="/route-finder">Route Finder</a>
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
        <h2 id="auth-modal-title">
          {authState.authModalMode === 'login' ? 'Sign In to Manage Bookings' : 'Create Account'}
        </h2>
        <button class="auth-close" onclick={closeAuthModal} aria-label="Close sign in dialog">
          ✕
        </button>
      </div>

      {#if authState.authPromptMessage}
        <p class="auth-prompt">{authState.authPromptMessage}</p>
      {/if}

      <div class="auth-tabs">
        <button
          type="button"
          class="auth-tab"
          class:active={authState.authModalMode === 'login'}
          onclick={() => {
            authState.authModalMode = 'login';
            authError = null;
          }}
        >
          Sign In
        </button>
        <button
          type="button"
          class="auth-tab"
          class:active={authState.authModalMode === 'register'}
          onclick={() => {
            authState.authModalMode = 'register';
            authError = null;
          }}
        >
          Create Account
        </button>
      </div>

      <form class="auth-form" onsubmit={handleAuthSubmit}>
        {#if authState.authModalMode === 'register'}
          <label class="auth-field">
            <span>Full Name</span>
            <input
              type="text"
              bind:value={authName}
              placeholder="Alex Rivers"
              required
              autocomplete="name"
            />
          </label>
        {/if}

        <label class="auth-field">
          <span>Email</span>
          <input
            type="email"
            bind:value={authEmail}
            placeholder="alex@travelapp.demo"
            required
            autocomplete="email"
          />
        </label>

        {#if authError}
          <div class="auth-error" role="alert">{authError}</div>
        {/if}

        <button type="submit" class="auth-submit" disabled={authSubmitting}>
          {#if authSubmitting}
            Please wait...
          {:else if authState.authModalMode === 'login'}
            Sign In
          {:else}
            Create Account
          {/if}
        </button>
      </form>

      {#if authState.authModalMode === 'login'}
        <div class="auth-demo-box">
          <span>Demo user: <code>alex@travelapp.demo</code></span>
          <button type="button" class="demo-fill-btn" onclick={fillDemoCredentials}>
            Fill Demo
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

  .brand-mark {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    width: 34px;
    height: 34px;
    background-color: var(--brand-primary-soft);
    color: var(--brand-primary);
    font-size: 1.05rem;
    border-radius: 10px;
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
    margin-bottom: 1rem;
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

  .auth-prompt {
    background: rgba(37, 99, 235, 0.08);
    border: 1px solid rgba(37, 99, 235, 0.22);
    color: var(--text);
    padding: 0.65rem 0.85rem;
    border-radius: var(--radius-sm);
    font-size: 0.88rem;
    margin: 0 0 1rem;
  }

  .auth-tabs {
    display: grid;
    grid-template-columns: 1fr 1fr;
    gap: 0.5rem;
    margin-bottom: 1rem;
  }

  .auth-tab {
    padding: 0.5rem;
    border: 1px solid var(--border);
    background: var(--surface-alt);
    color: var(--text-muted);
    border-radius: var(--radius-sm);
    font-weight: 600;
    cursor: pointer;
  }

  .auth-tab.active {
    background: var(--brand-primary);
    border-color: var(--brand-primary);
    color: #fff;
  }

  .auth-form {
    display: flex;
    flex-direction: column;
    gap: 0.85rem;
  }

  .auth-field {
    display: flex;
    flex-direction: column;
    gap: 0.35rem;
    font-size: 0.85rem;
    font-weight: 600;
  }

  .auth-field input {
    padding: 0.55rem 0.75rem;
    border: 1px solid var(--border);
    border-radius: var(--radius-sm);
    background: var(--surface);
    color: var(--text);
    font-size: 0.95rem;
  }

  .auth-error {
    color: #b91c1c;
    background: #fef2f2;
    border: 1px solid #fecaca;
    padding: 0.55rem 0.75rem;
    border-radius: var(--radius-sm);
    font-size: 0.85rem;
  }

  .auth-submit {
    margin-top: 0.25rem;
    padding: 0.65rem 1rem;
    border: none;
    border-radius: var(--radius-sm);
    background: var(--brand-primary);
    color: #fff;
    font-weight: 600;
    font-size: 0.95rem;
    cursor: pointer;
  }

  .auth-submit:disabled {
    opacity: 0.65;
    cursor: not-allowed;
  }

  .auth-demo-box {
    margin-top: 1rem;
    padding-top: 0.85rem;
    border-top: 1px solid var(--border);
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 0.5rem;
    font-size: 0.8rem;
    color: var(--text-muted);
  }

  .demo-fill-btn {
    padding: 0.3rem 0.6rem;
    border: 1px solid var(--border);
    border-radius: var(--radius-sm);
    background: var(--surface-alt);
    color: var(--text);
    font-size: 0.78rem;
    font-weight: 600;
    cursor: pointer;
    white-space: nowrap;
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
