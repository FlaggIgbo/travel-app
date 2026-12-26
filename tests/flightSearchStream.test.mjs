import assert from 'node:assert/strict';
import { test } from 'node:test';
import { parseSSEBuffer } from '../src/lib/flightSearchStream.ts';

test('parseSSEBuffer handles split chunks and typed events', () => {
  const received = [];
  let buf = '';

  buf += 'event: stage\ndata: {"stage":"fetching"}\n\nevent: res';
  buf = parseSSEBuffer(buf, (ev) => received.push(ev));

  assert.equal(received.length, 1);
  assert.deepEqual(received[0], {
    event: 'stage',
    data: '{"stage":"fetching"}'
  });
  assert.equal(buf, 'event: res');

  buf += 'ults\ndata: {"results":[1,2]}\n\n';
  buf = parseSSEBuffer(buf, (ev) => received.push(ev));

  assert.equal(received.length, 2);
  assert.deepEqual(received[1], {
    event: 'results',
    data: '{"results":[1,2]}'
  });
  assert.equal(buf, '');
});

test('parseSSEBuffer normalizes CRLF and ignores keepalive comments', () => {
  const received = [];
  const remainder = parseSSEBuffer(
    ': keepalive\r\n\r\nevent: done\r\ndata: {"ok":true}\r\n\r\n',
    (ev) => received.push(ev)
  );

  assert.equal(remainder, '');
  assert.equal(received.length, 1);
  assert.deepEqual(received[0], { event: 'done', data: '{"ok":true}' });
});
