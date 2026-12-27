import test from 'node:test';
import assert from 'node:assert/strict';
import { lookupSampleRoute } from '../src/lib/routeFinder.ts';

test('matches supported sample route questions', () => {
  const nyc = lookupSampleRoute('Best way from NYC to Boston without flying?');
  assert.equal(nyc.matched, true);
  assert.match(nyc.text, /New York to Boston/);
  assert.ok(nyc.options.some((opt) => opt.mode.includes('Amtrak')));

  const paris = lookupSampleRoute('Fastest route from Paris to London?');
  assert.equal(paris.matched, true);
  assert.ok(paris.options.some((opt) => opt.mode.includes('Eurostar')));

  const seattle = lookupSampleRoute('Cheapest option from Seattle to Vancouver?');
  assert.equal(seattle.matched, true);
  assert.ok(seattle.options.some((opt) => opt.mode.includes('Cascades')));
});

test('does not borrow a route when only one endpoint is recognized', () => {
  const tokyo = lookupSampleRoute('Tokyo to London?');
  assert.equal(tokyo.matched, false);
  assert.deepEqual(tokyo.options, []);
  assert.doesNotMatch(tokyo.text, /Paris|Eurostar/);

  const la = lookupSampleRoute('LA to New York?');
  assert.equal(la.matched, false);
  assert.deepEqual(la.options, []);
  assert.doesNotMatch(la.text, /Boston|Amtrak/);
});

test('requires a matching supported city pair in the correct direction', () => {
  assert.equal(lookupSampleRoute('London to Paris?').matched, false);
  assert.equal(lookupSampleRoute('NYC to Boston or London?').matched, false);
  assert.equal(lookupSampleRoute('Where should I go?').matched, false);
});

test('supports between phrasing', () => {
  const reply = lookupSampleRoute('Is there a train between New York and Boston?');
  assert.equal(reply.matched, true);
  assert.ok(reply.options.length > 0);
  assert.match(reply.text, /New York to Boston/);
});
