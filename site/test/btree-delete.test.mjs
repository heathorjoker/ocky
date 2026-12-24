import { test } from 'node:test';
import assert from 'node:assert/strict';
import { Tree, compare } from '../public/playground/btree-model.js';

function rng(seed) {
  return () => ((seed = (seed * 1103515245 + 12345) >>> 0) / 2 ** 32);
}
// Every leaf at the same depth, keys sorted, leaf links in order.
function check(t, want) {
  const depths = new Set();
  const walk = (id, d) => {
    const p = t.pages.get(id);
    assert.ok(p, `page ${id} exists`);
    for (let i = 1; i < p.slots.length; i++) assert.ok(compare(p.slots[i - 1].key, p.slots[i].key) < 0);
    if (p.type === 'leaf') return depths.add(d);
    walk(p.link, d + 1);
    for (const s of p.slots) walk(s.child, d + 1);
  };
  walk(t.root, 0);
  assert.equal(depths.size, 1, 'all leaves equally deep');
  const all = t.scan('', '').at(-1).focus.probes;
  assert.deepEqual(all, [...want.keys()].sort(compare));
}

for (const size of [64, 96, 128]) {
  test(`random puts and deletes at ${size} bytes match a map`, () => {
    const r = rng(size);
    const t = new Tree(size);
    const want = new Map();
    for (let n = 0; n < 1500; n++) {
      const k = 'k' + Math.floor(r() * 120).toString(36);
      if (r() < 0.55) { t.put(k, 'v' + n % 97); want.set(k, 'v' + n % 97); }
      else { t.delete(k); want.delete(k); }
      if (n % 50 === 0) check(t, want);
    }
    check(t, want);
    for (const k of [...want.keys()]) { t.delete(k); want.delete(k); }
    check(t, want);
    assert.equal(t.pages.size, 1, 'shrinks back to one leaf');
  });
}

test('scan includes from, excludes to, and starts at the next key when from is missing', () => {
  const t = new Tree(64);
  for (const k of 'b d f h j l n p r t'.split(' ')) t.put(k, 'x');
  const keys = (a, b) => t.scan(a, b).at(-1).focus.probes;
  assert.deepEqual(keys('d', 'j'), ['d', 'f', 'h']);
  assert.deepEqual(keys('c', 'i'), ['d', 'f', 'h']);
  assert.deepEqual(keys('s', ''), ['t']);
  assert.deepEqual(keys('u', ''), []);
});
