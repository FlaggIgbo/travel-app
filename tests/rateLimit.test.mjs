import test from 'node:test';
import assert from 'node:assert/strict';
import { parseRetryAfterSeconds, tooManyRequestsMessage, temporarilyUnavailableMessage } from '../src/lib/rateLimit.ts';

test('parseRetryAfterSeconds prefers body retryAfter and falls back to header', () => {
  const response = new Response(null, { status: 429, headers: { 'Retry-After': '45' } });
  assert.equal(parseRetryAfterSeconds(response, { retryAfter: 42 }), 42);
  assert.equal(parseRetryAfterSeconds(response, {}), 45);
  assert.equal(parseRetryAfterSeconds(response), 45);
});

test('parseRetryAfterSeconds rounds up and has a minimum of one second', () => {
  const response = new Response(null, { status: 429 });
  assert.equal(parseRetryAfterSeconds(response, { retryAfter: 1.2 }), 2);
  assert.equal(parseRetryAfterSeconds(response, { retryAfter: 0 }), 1);
  assert.equal(parseRetryAfterSeconds(response, { retryAfter: 'not-a-number' }), 1);
});

test('tooManyRequestsMessage renders the exact retry count', () => {
  assert.equal(tooManyRequestsMessage(42), 'Too many requests. Try again in 42 seconds');
  assert.equal(tooManyRequestsMessage(1), 'Too many requests. Try again in 1 seconds');
});

test('temporarilyUnavailableMessage explains the 503 retry window', () => {
  const response = new Response(null, { status: 503, headers: { 'Retry-After': '5' } });
  assert.equal(
    temporarilyUnavailableMessage(parseRetryAfterSeconds(response, { retryAfter: 5 })),
    'Search is temporarily unavailable. Try again in 5 seconds'
  );
  // Missing/NaN retry hints fall back to the 5 second service default.
  assert.equal(
    temporarilyUnavailableMessage(Number.NaN),
    'Search is temporarily unavailable. Try again in 5 seconds'
  );
});
