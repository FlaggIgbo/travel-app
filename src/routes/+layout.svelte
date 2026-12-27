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
  import { installGlobalErrorHandlers } from '$lib/telemetry';

  let { children } = $props();

  let demoSubmitting = $state(false);
  let accountMenuOpen = $state(false);
  let authModalEl = $state<HTMLDivElement | null>(null);

  function closeAccountMenu() {
    accountMenuOpen = false;
  }

  onMount(() => {
    initAuth();
    consumeAuthErrorFromURL();
    return installGlobalErrorHandlers();
  });

  $effect(() => {
    if (!authState.showAuthModal) return;
    const prevFocused = document.activeElement as HTMLElement | null;

    // Move focus into the modal on open
    queueMicrotask(() => {
      const firstFocusable = authModalEl?.querySelector<HTMLElement>(
        'button, [href], input, select, textarea, [tabindex]:not([tabindex="-1"])'
      );
      (firstFocusable ?? authModalEl)?.focus();
    });

    function handleWindowKeydown(e: KeyboardEvent) {
      if (e.key === 'Escape') {
        e.preventDefault();
        closeAuthModal();
        return;
      }
      if (e.key === 'Tab' && authModalEl) {
        const focusables = Array.from(
          authModalEl.querySelectorAll<HTMLElement>(
            'button:not([disabled]), [href], input:not([disabled]), select:not([disabled]), textarea:not([disabled]), [tabindex]:not([tabindex="-1"])'
          )
        );
        if (focusables.length === 0) return;
        const first = focusables[0];
        const last = focusables[focusables.length - 1];
        if (e.shiftKey && document.activeElement === first) {
          e.preventDefault();
          last.focus();
        } else if (!e.shiftKey && document.activeElement === last) {
          e.preventDefault();
          first.focus();
        }
      }
    }

    window.addEventListener('keydown', handleWindowKeydown);
    return () => {
      window.removeEventListener('keydown', handleWindowKeydown);
      prevFocused?.focus?.();
    };
  });

  // ----------------------------------------------------------------------
  // Header Navigation & Shell Helpers
  // ----------------------------------------------------------------------
  // TODO(pwa): Make the frontend a Progressive Web App (PWA) with a web app
  // manifest, theme-color support for light/dark mode, offline bookings cache,
  // and a SvelteKit service worker (src/service-worker.ts) for installability.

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
    closeAccountMenu();
    await logout();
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

        <nav class="main-tabs" aria-label="Primary navigation">
          <a
            href="/"
            class="tab-link"
            class:active={$page.url.pathname === '/'}
          >
            <svg class="nav-svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
              <path d="M17.8 19.2 16 11l3.5-3.5C21 6 21.5 4 21 3c-1-.5-3 0-4.5 1.5L13 8 4.8 6.2c-.5-.1-.9.1-1.1.5l-.3.5c-.2.5-.1 1 .3 1.3L9 12l-2 3H4l-1 1 3 2 2 3 1-1v-3l3-2 3.5 5.3c.3.4.8.5 1.3.3l.5-.2c.4-.3.6-.7.5-1.2z"/>
            </svg>
            <span>Flights</span>
          </a>
          <a
            href="/bookings"
            class="tab-link"
            class:active={$page.url.pathname.startsWith('/bookings')}
          >
            <svg class="nav-svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
              <rect x="3" y="4" width="18" height="16" rx="2"/>
              <path d="M7 8h10M7 12h6M7 16h8"/>
            </svg>
            <span>Manage Bookings</span>
          </a>
          <a
            href="/route-finder"
            class="tab-link"
            class:active={$page.url.pathname.startsWith('/route-finder')}
          >
            <svg class="nav-svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
              <circle cx="12" cy="12" r="10"/>
              <polygon points="16.24 7.76 14.12 14.12 7.76 16.24 9.88 9.88 16.24 7.76"/>
            </svg>
            <span>Route Finder</span>
          </a>
          <a
            href="/profile"
            class="tab-link"
            class:active={$page.url.pathname.startsWith('/profile')}
          >
            <svg class="nav-svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
              <circle cx="12" cy="8" r="4"/>
              <path d="M4 20c0-3.3 3.6-6 8-6s8 2.7 8 6"/>
            </svg>
            <span>Profile</span>
          </a>
        </nav>
      </div>

      <div class="nav-actions">
        {#if authState.user}
          <div class="account-menu-wrap">
            <button
              type="button"
              class="user-pill"
              aria-expanded={accountMenuOpen}
              aria-haspopup="menu"
              onclick={() => (accountMenuOpen = !accountMenuOpen)}
            >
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
              <svg class="chevron-svg" viewBox="0 0 20 20" fill="currentColor" aria-hidden="true">
                <path fill-rule="evenodd" d="M5.23 7.21a.75.75 0 0 1 1.06.02L10 11.168l3.71-3.938a.75.75 0 1 1 1.08 1.04l-4.25 4.5a.75.75 0 0 1-1.08 0l-4.25-4.5a.75.75 0 0 1 .02-1.06Z" clip-rule="evenodd"/>
              </svg>
            </button>

            {#if accountMenuOpen}
              <div class="account-dropdown" role="menu">
                <div class="account-dropdown-header">
                  <strong>{authState.user.name}</strong>
                  <span>{authState.user.email}</span>
                </div>
                <a href="/profile" class="dropdown-item" role="menuitem" onclick={closeAccountMenu}>
                  Profile &amp; Loyalty
                </a>
                <a href="/bookings" class="dropdown-item" role="menuitem" onclick={closeAccountMenu}>
                  Manage Bookings
                </a>
                <button type="button" class="dropdown-item danger" role="menuitem" onclick={handleLogout}>
                  Sign Out
                </button>
              </div>
            {/if}
          </div>
        {:else}
          <button type="button" class="signin-btn" onclick={handleUserAuth}>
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
        <a href="/bookings">Bookings Hub</a>
        <a href="/route-finder">Route Finder</a>
        <a href="/privacy">Privacy Policy</a>
        <a href="https://github.com/FlaggIgbo/travel-app" target="_blank" rel="noopener noreferrer">GitHub</a>
      </div>
    </div>
  </footer>

  <!-- Mobile Bottom Tab Bar -->
  <nav class="mobile-bottom-nav" aria-label="Mobile navigation">
    <a href="/" class="bottom-tab" class:active={$page.url.pathname === '/'}>
      <svg class="nav-svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
        <path d="M17.8 19.2 16 11l3.5-3.5C21 6 21.5 4 21 3c-1-.5-3 0-4.5 1.5L13 8 4.8 6.2c-.5-.1-.9.1-1.1.5l-.3.5c-.2.5-.1 1 .3 1.3L9 12l-2 3H4l-1 1 3 2 2 3 1-1v-3l3-2 3.5 5.3c.3.4.8.5 1.3.3l.5-.2c.4-.3.6-.7.5-1.2z"/>
      </svg>
      <span>Flights</span>
    </a>
    <a href="/bookings" class="bottom-tab" class:active={$page.url.pathname.startsWith('/bookings')}>
      <svg class="nav-svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
        <rect x="3" y="4" width="18" height="16" rx="2"/>
        <path d="M7 8h10M7 12h6M7 16h8"/>
      </svg>
      <span>Bookings</span>
    </a>
    <a href="/route-finder" class="bottom-tab" class:active={$page.url.pathname.startsWith('/route-finder')}>
      <svg class="nav-svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
        <circle cx="12" cy="12" r="10"/>
        <polygon points="16.24 7.76 14.12 14.12 7.76 16.24 9.88 9.88 16.24 7.76"/>
      </svg>
      <span>Routes</span>
    </a>
    <a href="/profile" class="bottom-tab" class:active={$page.url.pathname.startsWith('/profile')}>
      <svg class="nav-svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
        <circle cx="12" cy="8" r="4"/>
        <path d="M4 20c0-3.3 3.6-6 8-6s8 2.7 8 6"/>
      </svg>
      <span>Profile</span>
    </a>
  </nav>
</div>

{#if authState.showAuthModal}
  <div class="auth-backdrop" role="presentation" onclick={closeAuthModal}>
    <div
      bind:this={authModalEl}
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
    width: 100%;
    overflow-x: clip;
    background-color: var(--surface);
    border-bottom: 1px solid var(--border);
    box-shadow: var(--shadow-sm);
    position: sticky;
    top: 0;
    z-index: 100;
    backdrop-filter: blur(8px);
  }

  .nav-container {
    max-width: 1200px;
    margin: 0 auto;
    padding: 0.65rem 1.5rem;
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 1.5rem;
  }

  .brand-group {
    display: flex;
    align-items: center;
    gap: 1.75rem;
    min-width: 0;
  }

  .nav-svg {
    width: 1rem;
    height: 1rem;
    flex-shrink: 0;
  }

  .account-menu-wrap {
    position: relative;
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
    cursor: pointer;
    transition: border-color 0.15s ease;
  }

  .user-pill:hover {
    border-color: var(--brand-primary);
  }

  .chevron-svg {
    width: 1rem;
    height: 1rem;
    color: var(--text-muted);
  }

  .account-dropdown {
    position: absolute;
    right: 0;
    top: calc(100% + 0.5rem);
    min-width: 220px;
    background-color: var(--surface);
    border: 1px solid var(--border);
    border-radius: var(--radius-md);
    box-shadow: var(--shadow-lg);
    padding: 0.4rem;
    display: flex;
    flex-direction: column;
    gap: 0.15rem;
    z-index: 200;
  }

  .account-dropdown-header {
    padding: 0.5rem 0.7rem;
    border-bottom: 1px solid var(--border);
    margin-bottom: 0.2rem;
    display: flex;
    flex-direction: column;
    gap: 0.1rem;
    font-size: 0.82rem;
  }

  .account-dropdown-header span {
    color: var(--text-muted);
    font-size: 0.8rem;
  }

  .dropdown-item {
    display: block;
    width: 100%;
    text-align: left;
    background: transparent;
    border: none;
    border-radius: var(--radius-sm);
    padding: 0.5rem 0.7rem;
    font-size: 0.86rem;
    font-weight: 600;
    color: var(--text);
    cursor: pointer;
    text-decoration: none;
  }

  .dropdown-item:hover {
    background-color: var(--surface-alt);
  }

  .dropdown-item.danger {
    color: var(--danger);
  }

  .mobile-bottom-nav {
    display: none;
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
    gap: 0.35rem;
  }

  .tab-link {
    position: relative;
    display: inline-flex;
    align-items: center;
    gap: 0.45rem;
    padding: 0.5rem 0.85rem;
    border-radius: 999px;
    color: var(--text-muted);
    font-size: 0.9rem;
    font-weight: 600;
    white-space: nowrap;
    transition: color 0.15s ease, background-color 0.15s ease;
  }

  .tab-link:hover {
    color: var(--text);
    background-color: var(--surface-alt);
  }

  .tab-link.active {
    color: var(--brand-primary);
    background-color: var(--brand-primary-soft);
  }

  .nav-actions {
    display: flex;
    align-items: center;
    gap: 0.75rem;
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
    color: var(--brand-primary-contrast);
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
    color: var(--color-price-rise);
    background: var(--color-price-rise-bg);
    border: 1px solid var(--color-price-rise);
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
    flex-wrap: wrap;
    gap: 0.75rem 1.25rem;
  }

  .footer-links a:hover {
    color: var(--brand-primary);
  }

  @media (max-width: 960px) {
    .layout {
      padding-bottom: 4.5rem;
    }

    .nav-container {
      padding: 0.65rem 1rem;
    }

    .main-tabs {
      display: none;
    }

    .mobile-bottom-nav {
      position: fixed;
      left: 0;
      right: 0;
      bottom: 0;
      z-index: 150;
      display: grid;
      grid-template-columns: repeat(4, 1fr);
      background-color: var(--surface);
      border-top: 1px solid var(--border);
      box-shadow: 0 -2px 10px rgba(15, 23, 42, 0.08);
      padding: 0.35rem 0.25rem calc(0.35rem + env(safe-area-inset-bottom, 0px));
    }

    .bottom-tab {
      display: flex;
      flex-direction: column;
      align-items: center;
      justify-content: center;
      gap: 0.2rem;
      padding: 0.35rem 0.25rem;
      color: var(--text-muted);
      font-size: 0.8rem;
      font-weight: 600;
      border-radius: var(--radius-sm);
      transition: color 0.15s ease, background-color 0.15s ease;
    }

    .bottom-tab.active {
      color: var(--brand-primary);
      background-color: var(--brand-primary-soft);
    }
  }
</style>
