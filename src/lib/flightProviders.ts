/**
 * Reusable FlightClaw OAuth and KAYAK fallback redirect helpers for the AI Trip Planner.
 *
 * Uses erasable TypeScript syntax only (no enums, namespaces, or $lib imports) so
 * Node's built-in test runner can import this module directly.
 */

export interface KayakRedirectOptions {
  origin: string;
  destination: string;
  departureDate?: string;
  returnDate?: string;
  tripType?: string;
  cabinClass?: string;
  passengers?: number;
  bags?: 'carryon' | '1checked' | '2checked';
}

export type FlightClawAuthReason =
  | 'route_lookup'
  | 'live_fares'
  | 'direct_checkout'
  | 'session_expired';

export interface FlightClawPlannerAuthOptions {
  nextPath?: string;
  reason?: FlightClawAuthReason;
  connect?: (nextPath?: string) => void;
}

/**
 * Extracts a normalized 3-letter uppercase IATA code from a raw airport input
 * (e.g. "jfk" or "New York (JFK)"). Returns an empty string when no IATA code matches.
 */
export function normalizeAirportCode(raw: string): string {
  const trimmed = raw.trim();
  if (!trimmed) return '';
  if (/^[A-Za-z]{3}$/.test(trimmed)) {
    return trimmed.toUpperCase();
  }
  const parenMatch = trimmed.match(/\((\w{3})\)/);
  if (parenMatch) {
    return parenMatch[1].toUpperCase();
  }
  return '';
}

/**
 * Builds a client-side KAYAK flight search deep link matching backend
 * BuildKayakSearchURLWithOptions.
 *
 * TODO(milestone-1): Reuse for AI Trip Planner manual booking redirects,
 * per-scenario leg deep links, and FlightClaw outage/disconnected fallbacks.
 */
export function buildKayakSearchURL(options: KayakRedirectOptions): string {
  const orig = normalizeAirportCode(options.origin);
  const dst = normalizeAirportCode(options.destination);
  if (!orig || !dst) return 'https://www.kayak.com/flights';

  let path = `https://www.kayak.com/flights/${encodeURIComponent(orig)}-${encodeURIComponent(dst)}`;
  if (options.departureDate) {
    path += `/${encodeURIComponent(options.departureDate)}`;
    if (options.tripType !== 'oneway' && options.returnDate) {
      path += `/${encodeURIComponent(options.returnDate)}`;
    }
  }

  const cabin = (options.cabinClass ?? '').trim().toLowerCase();
  if (cabin === 'premium economy' || cabin === 'premium_economy' || cabin === 'premium') {
    path += '/premium';
  } else if (cabin === 'business') {
    path += '/business';
  } else if (cabin === 'first' || cabin === 'first class') {
    path += '/first';
  }

  if (options.passengers && options.passengers > 1) {
    path += `/${options.passengers}adults`;
  }

  const filters: string[] = [];
  if (options.bags === '1checked') filters.push('bfc=1');
  else if (options.bags === '2checked') filters.push('bfc=2');
  else filters.push('cfc=1');

  let query = 'sort=bestflight_a';
  if (filters.length > 0) {
    query += `&fs=${encodeURIComponent(filters.join(';'))}`;
  }

  return `${path}?${query}`;
}

/**
 * Opens a KAYAK fallback search tab when FlightClaw is unavailable, disconnected,
 * or the traveler chooses manual booking on KAYAK.
 *
 * TODO(milestone-1): Wire into scenario comparison cards and automatic fallback
 * prompts when /api/llm/scenarios/search reports FlightClaw downtime.
 */
export function redirectToKayakFallback(
  options: KayakRedirectOptions,
  targetWindow?: Pick<Window, 'open'> | null
): string {
  const url = buildKayakSearchURL(options);
  const win = targetWindow ?? (typeof window !== 'undefined' ? window : null);
  if (win && typeof win.open === 'function') {
    win.open(url, '_blank', 'noopener,noreferrer');
  }
  return url;
}

/**
 * Initiates FlightClaw OAuth 2.1 for AI Trip Planner workflows requiring an active
 * session (route lookups, live fare pulls, direct checkout, or expired reconnection).
 *
 * TODO(milestone-1): Connect to /api/llm/scenarios/search (PR 1.2-1.3) so scenario
 * fan-out requests can prompt OAuth reconnect before falling back to KAYAK.
 */
export function requestFlightClawPlannerAuth(options: FlightClawPlannerAuthOptions = {}): void {
  const nextPath = options.nextPath ?? '/';
  if (options.connect) {
    options.connect(nextPath);
  }
}

/** sessionStorage key for a search attempt parked across the FlightClaw OAuth round trip. */
export const PENDING_FLIGHTCLAW_SEARCH_KEY = 'flightclaw:pending-search';

/**
 * The FlightClaw token itself only lives 5 minutes (see flightClawTokenTTL), so a
 * stashed search older than this can no longer be replayed successfully.
 */
export const PENDING_FLIGHTCLAW_SEARCH_MAX_AGE_MS = 10 * 60 * 1000;

export interface PendingFlightClawSearch {
  prompt: string;
  cabinClass?: string;
  passengers?: number;
  bags?: 'carryon' | '1checked' | '2checked';
  reason?: FlightClawAuthReason;
  createdAt: number;
}

/** Minimal Storage shape so callers (and tests) can inject a fake. */
export interface FlightClawSearchStorage {
  getItem(key: string): string | null;
  setItem(key: string, value: string): void;
  removeItem(key: string): void;
}

function resolveFlightClawSearchStorage(
  storage?: FlightClawSearchStorage | null
): FlightClawSearchStorage | null {
  if (storage) return storage;
  try {
    return typeof sessionStorage !== 'undefined' ? sessionStorage : null;
  } catch {
    // Safari private mode and cookie-blocking configs can throw on access.
    return null;
  }
}

/**
 * Remembers the search the traveler was trying to run so it can be replayed
 * automatically once the FlightClaw OAuth round trip lands back on the planner.
 *
 * Only the prompt and the filter state are stored: the prompt is far too long to
 * round-trip through the `next` query param (and would leak into history,
 * Referer, and access logs). Returns false when there is nothing worth resuming
 * or storage is unavailable.
 */
export function savePendingFlightClawSearch(
  pending: Omit<PendingFlightClawSearch, 'createdAt'>,
  storage?: FlightClawSearchStorage | null,
  now: number = Date.now()
): boolean {
  const store = resolveFlightClawSearchStorage(storage);
  const prompt = (pending.prompt ?? '').trim();
  if (!store || !prompt) return false;

  try {
    store.setItem(
      PENDING_FLIGHTCLAW_SEARCH_KEY,
      JSON.stringify({ ...pending, prompt, createdAt: now })
    );
    return true;
  } catch {
    return false;
  }
}

/**
 * Reads and clears the pending search. Always clears (single use) even when the
 * entry is stale or corrupt, so a bad stash can never fire a search twice.
 */
export function takePendingFlightClawSearch(
  storage?: FlightClawSearchStorage | null,
  now: number = Date.now(),
  maxAgeMs: number = PENDING_FLIGHTCLAW_SEARCH_MAX_AGE_MS
): PendingFlightClawSearch | null {
  const store = resolveFlightClawSearchStorage(storage);
  if (!store) return null;

  let raw: string | null = null;
  try {
    raw = store.getItem(PENDING_FLIGHTCLAW_SEARCH_KEY);
  } catch {
    return null;
  }
  if (!raw) return null;

  try {
    store.removeItem(PENDING_FLIGHTCLAW_SEARCH_KEY);
  } catch {
    /* ignore: the entry is unusable either way */
  }

  try {
    const parsed = JSON.parse(raw) as Partial<PendingFlightClawSearch>;
    if (!parsed || typeof parsed.prompt !== 'string' || !parsed.prompt.trim()) return null;
    if (typeof parsed.createdAt !== 'number' || now - parsed.createdAt > maxAgeMs) return null;
    return { ...parsed, prompt: parsed.prompt.trim() } as PendingFlightClawSearch;
  } catch {
    return null;
  }
}

/** Drops any stashed search, e.g. after a cancelled or failed OAuth connection. */
export function clearPendingFlightClawSearch(storage?: FlightClawSearchStorage | null): void {
  const store = resolveFlightClawSearchStorage(storage);
  try {
    store?.removeItem(PENDING_FLIGHTCLAW_SEARCH_KEY);
  } catch {
    /* ignore */
  }
}
