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
