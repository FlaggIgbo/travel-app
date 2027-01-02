import test from 'node:test';
import assert from 'node:assert/strict';
import { normalizeSearchResponse } from '../src/lib/searchResponse.ts';

test('normalizeSearchResponse replaces null results with an empty array', () => {
  const input = { results: null, summary: 'No flights found' };
  const out = normalizeSearchResponse(input);
  assert.deepEqual(out.results, []);
  assert.equal(out.summary, 'No flights found');
  assert.equal(input.results, null, 'must not mutate the original object');
});

test('normalizeSearchResponse replaces undefined results with an empty array', () => {
  const input = { summary: 'No flights found' };
  const out = normalizeSearchResponse(input);
  assert.deepEqual(out.results, []);
});

test('normalizeSearchResponse preserves an existing results array', () => {
  const flights = [{ id: 'aa-100', price: 220 }];
  const input = { results: flights, summary: 'Found 1' };
  const out = normalizeSearchResponse(input);
  assert.deepEqual(out.results, flights);
});
