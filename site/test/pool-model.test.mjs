import { test } from 'node:test';
import assert from 'node:assert/strict';
import { Pool, path } from '../public/playground/pool-model.js';

test('path walks root, inner, leaf', () => {
  assert.deepEqual(path('a'), [1, 2, 5]);
  assert.deepEqual(path('i'), [1, 3, 7]);
  assert.deepEqual(path('z'), [1, 4, 10]);
});

test('no pool: every read is a disk read', () => {
  const p = new Pool(1);
  p.get('c'); p.get('c');
  assert.equal(p.disk, 6);
});

test('step 2: a second get is all hits; a full pool keeps nothing new', () => {
  const p = new Pool(2, 4);
  p.get('c'); p.get('c');
  assert.equal(p.hits, 3);
  p.get('z'); // 4 and 10: only one fits
  assert.equal(p.table.size, 4);
  assert.ok(!p.table.has(10));
});

test('clock: the root almost never leaves, and the table matches the slots', () => {
  const p = new Pool(3, 6);
  let lost = 0;
  for (let i = 0; i < 300; i++) {
    p.get('abcdefghijklmnopqrstuvwxyz'[(i * 7919) % 26]);
    if (!p.table.has(1)) lost++;
    for (const [page, slot] of p.table) assert.equal(p.slots[slot].page, page);
  }
  assert.ok(lost <= 2, `root missing ${lost} times`);
  // even 3 slots keep the root, because it is read on every lookup
  const small = new Pool(3, 3);
  let gone = 0;
  for (let i = 0; i < 300; i++) { small.get('abcdefghijklmnopqrstuvwxyz'[(i * 7919) % 26]); if (!small.table.has(1)) gone++; }
  assert.ok(gone <= 2, `root missing ${gone} times`);
});

test('step 2 drops the changed leaf, step 4 keeps the new version', () => {
  const a = new Pool(2, 6); a.get('c'); a.set('c');
  assert.ok(!a.table.has(5));
  const b = new Pool(4, 6); b.get('c'); b.set('c');
  const before = b.disk;
  b.get('c');
  assert.equal(b.disk, before);
  assert.equal(b.slots[b.table.get(5)].version, 2);
});
