import type { User } from '$lib/types';

// Shared reactive auth state across pages.
export const authState = $state<{
  user: User | null;
  loading: boolean;
  initialized: boolean;
  showAuthModal: boolean;
  authModalMode: 'login' | 'register';
  authPromptMessage: string | null;
}>({
  user: null,
  loading: true,
  initialized: false,
  showAuthModal: false,
  authModalMode: 'login',
  authPromptMessage: null,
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

export function openAuthModal(
  mode: 'login' | 'register' = 'login',
  promptMessage: string | null = null,
) {
  authState.authModalMode = mode;
  authState.authPromptMessage = promptMessage;
  authState.showAuthModal = true;
}

export function closeAuthModal() {
  authState.showAuthModal = false;
  authState.authPromptMessage = null;
}

export async function login(email: string): Promise<User> {
  const res = await fetch('/api/auth/login', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    credentials: 'same-origin',
    body: JSON.stringify({ email }),
  });

  const data = await res.json().catch(() => ({}));
  if (!res.ok) {
    throw new Error(data.error || 'Failed to sign in');
  }

  authState.user = data.user;
  authState.initialized = true;
  closeAuthModal();
  return data.user;
}

export async function register(name: string, email: string): Promise<User> {
  const res = await fetch('/api/auth/register', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    credentials: 'same-origin',
    body: JSON.stringify({ name, email }),
  });

  const data = await res.json().catch(() => ({}));
  if (!res.ok) {
    throw new Error(data.error || 'Failed to create account');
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
