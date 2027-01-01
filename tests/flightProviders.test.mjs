import test from 'node:test';
import assert from 'node:assert/strict';
import {
  normalizeAirportCode,
  buildKayakSearchURL,
  redirectToKayakFallback,
  requestFlightClawPlannerAuth,
  PENDING_FLIGHTCLAW_SEARCH_KEY,
  PENDING_FLIGHTCLAW_SEARCH_MAX_AGE_MS,
  savePendingFlightClawSearch,
  takePendingFlightClawSearch,
  clearPendingFlightClawSearch
} from '../src/lib/flightProviders.ts';

test('normalizeAirportCode handles exact IATA codes, parenthesized codes, and invalid values', () => {
  assert.equal(normalizeAirportCode('jfk'), 'JFK');
  assert.equal(normalizeAirportCode('  LAX  '), 'LAX');
  assert.equal(normalizeAirportCode('New York (EWR)'), 'EWR');
  assert.equal(normalizeAirportCode('London (lhr)'), 'LHR');
  assert.equal(normalizeAirportCode(''), '');
  assert.equal(normalizeAirportCode('Seattle'), '');
  assert.equal(normalizeAirportCode('12'), '');
});

test('buildKayakSearchURL falls back when origin or destination cannot be normalized', () => {
  assert.equal(
    buildKayakSearchURL({ origin: '', destination: 'LHR' }),
    'https://www.kayak.com/flights'
  );
  assert.equal(
    buildKayakSearchURL({ origin: 'New York', destination: 'LHR' }),
    'https://www.kayak.com/flights'
  );
});

test('buildKayakSearchURL builds round-trip business multi-adult checked-bag link', () => {
  const url = buildKayakSearchURL({
    origin: 'New York (JFK)',
    destination: 'lhr',
    departureDate: '2026-05-10',
    returnDate: '2026-05-18',
    tripType: 'roundtrip',
    cabinClass: 'Business',
    passengers: 2,
    bags: '1checked'
  });
  assert.equal(
    url,
    'https://www.kayak.com/flights/JFK-LHR/2026-05-10/2026-05-18/business/2adults?sort=bestflight_a&fs=bfc%3D1'
  );
});

test('buildKayakSearchURL builds one-way economy carry-on link and omits return date', () => {
  const url = buildKayakSearchURL({
    origin: 'SFO',
    destination: 'SEA',
    departureDate: '2026-06-01',
    returnDate: '2026-06-05',
    tripType: 'oneway',
    cabinClass: 'Economy',
    passengers: 1,
    bags: 'carryon'
  });
  assert.equal(
    url,
    'https://www.kayak.com/flights/SFO-SEA/2026-06-01?sort=bestflight_a&fs=cfc%3D1'
  );
});

test('buildKayakSearchURL maps premium economy, first class, and 2 checked bags', () => {
  assert.equal(
    buildKayakSearchURL({
      origin: 'ORD',
      destination: 'CDG',
      departureDate: '2026-07-01',
      cabinClass: 'Premium Economy',
      bags: '2checked'
    }),
    'https://www.kayak.com/flights/ORD-CDG/2026-07-01/premium?sort=bestflight_a&fs=bfc%3D2'
  );
  assert.equal(
    buildKayakSearchURL({
      origin: 'LAX',
      destination: 'HND',
      cabinClass: 'First Class'
    }),
    'https://www.kayak.com/flights/LAX-HND/first?sort=bestflight_a&fs=cfc%3D1'
  );
});

test('redirectToKayakFallback opens a safe new tab and tolerates null window', () => {
  const calls = [];
  const mockWindow = {
    open: (url, target, features) => {
      calls.push({ url, target, features });
      return null;
    }
  };
  const opts = {
    origin: 'JFK',
    destination: 'BOS',
    departureDate: '2026-08-12'
  };
  const expected = 'https://www.kayak.com/flights/JFK-BOS/2026-08-12?sort=bestflight_a&fs=cfc%3D1';

  assert.equal(redirectToKayakFallback(opts, mockWindow), expected);
  assert.deepEqual(calls, [
    { url: expected, target: '_blank', features: 'noopener,noreferrer' }
  ]);
  assert.equal(redirectToKayakFallback(opts, null), expected);
});

test('requestFlightClawPlannerAuth delegates to connect with explicit or default nextPath', () => {
  const paths = [];
  requestFlightClawPlannerAuth({
    nextPath: '/planner',
    reason: 'route_lookup',
    connect: (p) => paths.push(p)
  });
  requestFlightClawPlannerAuth({
    reason: 'live_fares',
    connect: (p) => paths.push(p)
  });
  assert.deepEqual(paths, ['/planner', '/']);
});

function createMemoryStorage(overrides = {}) {
  const data = new Map();
  return {
    getItem: (key) => (data.has(key) ? data.get(key) : null),
    setItem: (key, value) => data.set(key, String(value)),
    removeItem: (key) => data.delete(key),
    has: (key) => data.has(key),
    ...overrides
  };
}

test('pending FlightClaw search round-trips prompt and filter state, then clears', () => {
  const storage = createMemoryStorage();
  const now = 1_700_000_000_000;

  assert.equal(
    savePendingFlightClawSearch(
      { prompt: '  Cheapest nonstop JFK to LHR next month  ', cabinClass: 'Business', passengers: 2, bags: '1checked', reason: 'live_fares' },
      storage,
      now
    ),
    true
  );
  assert.equal(storage.has(PENDING_FLIGHTCLAW_SEARCH_KEY), true);

  assert.deepEqual(takePendingFlightClawSearch(storage, now + 1_000), {
    prompt: 'Cheapest nonstop JFK to LHR next month',
    cabinClass: 'Business',
    passengers: 2,
    bags: '1checked',
    reason: 'live_fares',
    createdAt: now
  });
  // Single use: the stash is consumed by the first replay.
  assert.equal(takePendingFlightClawSearch(storage, now + 2_000), null);
  assert.equal(storage.has(PENDING_FLIGHTCLAW_SEARCH_KEY), false);
});

test('pending FlightClaw search is not saved for empty prompts', () => {
  const storage = createMemoryStorage();
  assert.equal(savePendingFlightClawSearch({ prompt: '' }, storage), false);
  assert.equal(savePendingFlightClawSearch({ prompt: '   ' }, storage), false);
  assert.equal(storage.has(PENDING_FLIGHTCLAW_SEARCH_KEY), false);
});

test('pending FlightClaw search expires after the token TTL window and is cleaned up', () => {
  const storage = createMemoryStorage();
  const now = 1_700_000_000_000;
  savePendingFlightClawSearch({ prompt: 'SFO to Tokyo in Business' }, storage, now);

  assert.equal(
    takePendingFlightClawSearch(storage, now + PENDING_FLIGHTCLAW_SEARCH_MAX_AGE_MS + 1),
    null
  );
  // Stale entries are still removed so they cannot fire later.
  assert.equal(storage.has(PENDING_FLIGHTCLAW_SEARCH_KEY), false);
});

test('pending FlightClaw search ignores corrupt entries without throwing', () => {
  const storage = createMemoryStorage();
  storage.setItem(PENDING_FLIGHTCLAW_SEARCH_KEY, '{not json');
  assert.equal(takePendingFlightClawSearch(storage), null);
  assert.equal(storage.has(PENDING_FLIGHTCLAW_SEARCH_KEY), false);

  storage.setItem(PENDING_FLIGHTCLAW_SEARCH_KEY, JSON.stringify({ prompt: 'no timestamp' }));
  assert.equal(takePendingFlightClawSearch(storage), null);
});

test('pending FlightClaw search degrades gracefully when storage is unavailable', () => {
  const throwing = createMemoryStorage({
    getItem: () => {
      throw new Error('blocked');
    },
    setItem: () => {
      throw new Error('blocked');
    }
  });
  assert.equal(savePendingFlightClawSearch({ prompt: 'ORD to SEA' }, throwing), false);
  assert.equal(takePendingFlightClawSearch(throwing), null);
  assert.doesNotThrow(() => clearPendingFlightClawSearch(throwing));
  assert.equal(savePendingFlightClawSearch({ prompt: 'ORD to SEA' }, null), false);
});

test('clearPendingFlightClawSearch drops an unclaimed stash', () => {
  const storage = createMemoryStorage();
  savePendingFlightClawSearch({ prompt: 'ORD to SEA' }, storage);
  clearPendingFlightClawSearch(storage);
  assert.equal(storage.has(PENDING_FLIGHTCLAW_SEARCH_KEY), false);
  assert.doesNotThrow(() => clearPendingFlightClawSearch(null));
});
