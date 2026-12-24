import { test } from 'node:test';
import assert from 'node:assert/strict';
globalThis.HTMLElement = class {};
globalThis.customElements = { define() {} };
const { simulate, SCENES } = await import('../public/playground/lock-demo.js');

test('two sets without a lock crash, with the lock they take turns', () => {
  assert.equal(simulate(SCENES.sets.ops, false).at(-1).crash, true);
  const ok = simulate(SCENES.sets.ops, true);
  assert.ok(!ok.some((s) => s.crash));
  assert.deepEqual(ok.at(-1).map, [['x', '1'], ['y', '2']]);
  // never two holders of the write lock
  assert.ok(ok.every((s) => s.lock.mode !== 'write' || s.lock.by.length === 1));
});

test('two gets share the read lock, without a lock they are fine too', () => {
  assert.ok(simulate(SCENES.gets.ops, true).some((s) => s.lock.mode === 'read' && s.lock.by.length === 2));
  assert.ok(!simulate(SCENES.gets.ops, false).some((s) => s.crash));
});

test('mixed: the set waits for readers, D waits behind the writer', () => {
  const s = simulate(SCENES.mixed.ops, true);
  assert.ok(!s.some((x) => x.crash));
  assert.equal(s.at(-1).g.find((o) => o.name === 'D').answer, '9');
  assert.equal(simulate(SCENES.mixed.ops, false).at(-1).crash, true);
});
