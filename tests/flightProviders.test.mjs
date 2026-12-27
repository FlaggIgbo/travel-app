import test from 'node:test';
import assert from 'node:assert/strict';
import {
  normalizeAirportCode,
  buildKayakSearchURL,
  redirectToKayakFallback,
  requestFlightClawPlannerAuth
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
