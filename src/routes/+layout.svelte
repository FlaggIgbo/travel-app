<script lang="ts">
  import '../app.css';
  import { page } from '$app/stores';

  let { children } = $props();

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

  /**
   * FUNCTION STUB: Handle user authentication modal/login.
   *
   * TODO(nav-auth):
   *  1. Open OAuth provider popup (Google / Apple / Email SSO).
   *  2. Sync user profile and saved passenger details.
   */
  function handleUserAuth() {
    alert('TODO: Implement User Authentication & Passenger Profile sync');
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

        <button class="signin-btn" onclick={handleUserAuth}>
          Sign In
        </button>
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
