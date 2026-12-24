import { test } from 'node:test';
import assert from 'node:assert/strict';
import { Net, wire, read } from '../public/playground/net-model.js';

const lastWire = (c, n) => c.wire.slice(-n).map((l) => l.t);

test('wire format matches the notes', () => {
  assert.deepEqual(wire({ lines: ['OK', 'OK', '1'], errPos: -1, err: '', inTx: true }), ['.OK', '.OK', '.1', '$*']);
  assert.deepEqual(wire({ lines: ['.x\ny'], errPos: -1, err: '' }), ['..x', '.y', '$']);
  const a = read(['!12 unexpected "world"', '$']);
  assert.equal(a.errPos, 12);
  assert.equal(a.err, 'unexpected "world"');
});

test('a mistake: !12 and nothing runs', () => {
  const n = new Net(2);
  n.send(0, 'set a hello world');
  assert.deepEqual(lastWire(n.clients[0], 2), ['!12 unexpected "world" after SET; use quotes for text with spaces, or ; between statements', '$']);
});

test('two clients: isolation, waiting writer, vanish rolls back', () => {
  const n = new Net(3);
  n.send(0, 'begin; set anna 70');
  assert.deepEqual(lastWire(n.clients[0], 3), ['.OK', '.OK', '$*']);
  n.send(1, 'get anna');
  assert.deepEqual(lastWire(n.clients[1], 2), ['.100', '$']);
  n.send(1, 'set ben 80');
  assert.ok(n.clients[1].pending);
  n.vanish(0);
  assert.equal(n.clients[1].pending, null);
  assert.deepEqual(Object.fromEntries(n.db), { anna: '100', ben: '80' });
  assert.match(n.log.at(-1), /disconnected|rolled back/);
  assert.ok(n.log.some((l) => l.includes('left with an open transaction: rolled back')));
});

test('commit wakes the waiting writer; exit says $bye', () => {
  const n = new Net(4);
  n.send(0, 'begin; set anna 70');
  n.send(1, 'begin; set ben 80; commit');
  assert.ok(n.clients[1].pending);
  n.send(0, 'commit');
  assert.deepEqual(Object.fromEntries(n.db), { anna: '70', ben: '80' });
  n.send(0, 'exit');
  assert.equal(lastWire(n.clients[0], 1)[0], '$bye');
  assert.equal(n.clients[0].sess, null);
});

test('step 5: Ctrl-C rolls back open transactions and keeps commits', () => {
  const n = new Net(5);
  n.send(1, 'set ben 80');
  n.send(0, 'begin; set anna 70');
  n.stop();
  assert.equal(n.up, false);
  assert.deepEqual(n.log.slice(-4), ['ocky: stopping: closing connections, rolling back open transactions', `ocky: ${n.clients[0].addr} left with an open transaction: rolled back`, `ocky: ${n.clients[1].addr} disconnected`, 'ocky: stopped; the database is closed with a checkpoint']);
  n.connect(0);
  assert.equal(n.clients[0].sess, null);
  n.start(); n.connect(0);
  n.send(0, 'get anna; get ben');
  assert.deepEqual(n.clients[0].wire.slice(-3).map((l) => l.t), ['.100', '.80', '$']);
});
