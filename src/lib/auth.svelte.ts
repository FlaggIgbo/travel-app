import type { User } from '$lib/types';

export type OAuthProvider = 'google' | 'github';
export type FlightClawStatus =
  | 'unknown'
  | 'checking'
  | 'connected'
  | 'expired'
  | 'unreachable'
  | 'disconnected';

const AUTH_ERROR_MESSAGES: Record<string, string> = {
  access_denied: 'Sign-in was cancelled. Choose Google or GitHub to try again.',
  invalid_state: 'Your sign-in session expired or could not be verified. Please try again.',
  email_unverified:
    'Your provider email is not verified. Please verify your email with that provider before signing in.',
  missing_email: 'No email address was returned by the provider. Please ensure an email is available.',
  provider_not_configured:
    'This OAuth provider is not configured on the server yet. Set its client ID and secret in your environment.',
  session_failed: 'Sign-in succeeded, but starting your session failed. Please try again.',
  oauth_credentials_error:
    'OAuth credentials error: the provider rejected the login request (4xx). Please verify your credentials and try again.',
  oauth_failed: 'Authentication failed. Please try again.',
};

// Shared reactive auth state across pages.
export const authState = $state<{
  user: User | null;
  loading: boolean;
  initialized: boolean;
  showAuthModal: boolean;
  authPromptMessage: string | null;
  authError: string | null;
  providers: {
    google: boolean;
    github: boolean;
  };
  demoLoginEnabled: boolean;
  flightclawConnected: boolean;
  flightclawStatus: FlightClawStatus;
  flightclawReason: string | null;
}>({
  user: null,
  loading: true,
  initialized: false,
  showAuthModal: false,
  authPromptMessage: null,
  authError: null,
  providers: {
    google: false,
    github: false,
  },
  demoLoginEnabled: false,
  flightclawConnected: false,
  flightclawStatus: 'unknown',
  flightclawReason: null,
});

// Holds an in-flight /api/auth/me request so concurrent calls share it.
let initPromise: Promise<void> | null = null;

export async function initAuth(force = false): Promise<void> {
  if (authState.initialized && !force) {
    return;
  }
  if (initPromise && !force) {
    return initPromise;
  }

  initPromise = (async () => {
    authState.loading = true;
    try {
      const res = await fetch('/api/auth/me', { credentials: 'same-origin' });
      if (res.ok) {
        const data = await res.json();
        authState.user = data.authenticated ? data.user : null;
        if (data.providers) {
          authState.providers = {
            google: Boolean(data.providers.google),
            github: Boolean(data.providers.github),
          };
        }
        authState.demoLoginEnabled = Boolean(data.demoLoginEnabled);
        authState.flightclawConnected = Boolean(data.flightclawConnected);
        if (authState.flightclawStatus === 'unknown') {
          authState.flightclawStatus = data.flightclawConnected ? 'checking' : 'disconnected';
        }
      } else {
        authState.user = null;
      }
    } catch {
      authState.user = null;
    } finally {
      authState.loading = false;
      authState.initialized = true;
      initPromise = null;
    }
  })();

  return initPromise;
}

export function consumeAuthErrorFromURL(): void {
  if (typeof window === 'undefined') return;
  const url = new URL(window.location.href);
  const errCode = url.searchParams.get('auth_error');
  if (!errCode) return;

  authState.authError =
    AUTH_ERROR_MESSAGES[errCode] || 'Authentication failed. Please try again.';
  authState.showAuthModal = true;

  url.searchParams.delete('auth_error');
  const cleaned = url.pathname + (url.searchParams.toString() ? `?${url.searchParams.toString()}` : '') + url.hash;
  window.history.replaceState({}, '', cleaned);
}

export function openAuthModal(promptMessage: string | null = null) {
  authState.authPromptMessage = promptMessage;
  authState.authError = null;
  authState.showAuthModal = true;
}

export function closeAuthModal() {
  authState.showAuthModal = false;
  authState.authPromptMessage = null;
  authState.authError = null;
}

export function startOAuthLogin(provider: OAuthProvider, nextPath?: string): void {
  if (typeof window === 'undefined') return;
  const targetNext = nextPath || window.location.pathname || '/bookings';
  const safeNext = targetNext.startsWith('/') && !targetNext.startsWith('//') ? targetNext : '/bookings';
  window.location.href = `/api/auth/${provider}?next=${encodeURIComponent(safeNext)}`;
}

// Dev-only bypass gated behind ENABLE_DEMO_LOGIN=true on the backend.
export async function demoLogin(): Promise<User> {
  authState.authError = null;
  const res = await fetch('/api/auth/demo', {
    method: 'POST',
    credentials: 'same-origin',
  });

  const data = await res.json().catch(() => ({}));
  if (!res.ok) {
    const message = data.error || 'Demo sign-in is not available';
    authState.authError = message;
    throw new Error(message);
  }

  authState.user = data.user;
  authState.initialized = true;
  closeAuthModal();
  return data.user;
}

export async function logout(): Promise<void> {
  try {
    await fetch('/api/auth/logout', {
      method: 'POST',
      credentials: 'same-origin',
    });
  } finally {
    authState.user = null;
  }
}

export function clearSessionUser(): void {
  authState.user = null;
}

export function connectFlightClaw(nextPath?: string): void {
  if (typeof window === 'undefined') return;
  const targetNext = nextPath || window.location.pathname || '/';
  const safeNext = targetNext.startsWith('/') && !targetNext.startsWith('//') ? targetNext : '/';
  window.location.href = `/api/auth/flightclaw?next=${encodeURIComponent(safeNext)}`;
}

export function setFlightClawStatus(status: FlightClawStatus, reason: string | null = null): void {
  authState.flightclawStatus = status;
  authState.flightclawConnected = status === 'connected';
  authState.flightclawReason = reason;
}

let statusCheckPromise: Promise<FlightClawStatus> | null = null;

export async function checkFlightClawStatus(force = false): Promise<FlightClawStatus> {
  if (typeof window === 'undefined') return authState.flightclawStatus;
  if (statusCheckPromise && !force) return statusCheckPromise;

  authState.flightclawStatus = 'checking';
  authState.flightclawReason = null;

  statusCheckPromise = (async () => {
    try {
      const qs = force ? '?verify=true&force=true' : '?verify=true';
      const res = await fetch(`/api/auth/flightclaw/status${qs}`, {
        credentials: 'same-origin',
      });
      if (!res.ok) {
        setFlightClawStatus('unreachable', 'Could not verify FlightClaw status.');
        return 'unreachable' as FlightClawStatus;
      }
      const data = await res.json();
      const rawStatus = String(data.status || (data.connected ? 'connected' : 'disconnected'));
      const status: FlightClawStatus =
        rawStatus === 'connected' ||
        rawStatus === 'expired' ||
        rawStatus === 'unreachable' ||
        rawStatus === 'disconnected'
          ? rawStatus
          : data.connected
            ? 'connected'
            : 'disconnected';
      setFlightClawStatus(status, data.reason || null);
      return status;
    } catch {
      setFlightClawStatus('unreachable', 'Could not reach server to verify FlightClaw.');
      return 'unreachable' as FlightClawStatus;
    } finally {
      statusCheckPromise = null;
    }
  })();

  return statusCheckPromise;
}

export async function disconnectFlightClaw(): Promise<void> {
  try {
    await fetch('/api/auth/flightclaw/disconnect', {
      method: 'POST',
      credentials: 'same-origin',
    });
  } finally {
    setFlightClawStatus('disconnected', null);
  }
}
