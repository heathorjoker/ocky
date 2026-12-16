// Run with: npm test
import test from 'node:test';
import assert from 'node:assert/strict';
import { Tree, LogStore, encodePage, compare, crc32c, bytes, OVERHEAD } from '../public/playground/btree-model.js';

function checkTree(state, expected) {
  const pages = new Map(state.pages.map((p) => [p.id, p]));
  const leaves = [];
  const seen = new Set();
  const depths = new Set();
  (function walk(id, low, high, depth) {
    assert(!seen.has(id), `page ${id} reached twice`);
    seen.add(id);
    const p = pages.get(id);
    p.slots.forEach((s, i) => {
      if (i) assert(compare(p.slots[i - 1].key, s.key) < 0, 'slots sorted');
      if (low !== null) assert(compare(s.key, low) >= 0, 'above low');
      if (high !== null) assert(compare(s.key, high) < 0, 'below high');
    });
    checkBytes(p, state.pageSize);
    if (p.type === 'leaf') {
      leaves.push(p);
      depths.add(depth);
      return;
    }
    assert(p.slots.length >= 1);
    walk(p.link, low, p.slots[0].key, depth + 1);
    p.slots.forEach((s, i) => walk(s.child, s.key, p.slots[i + 1]?.key ?? high, depth + 1));
  })(state.root, null, null, 0);
  assert.equal(seen.size, pages.size, 'no lost pages');
  assert.equal(depths.size, 1, 'all leaves at one depth');
  leaves.forEach((l, i) => assert.equal(l.link, leaves[i + 1]?.id ?? 0, 'leaf links'));
  const got = leaves.flatMap((l) => l.slots.map((s) => [s.key, s.value]));
  assert.deepEqual(got, [...expected].sort((a, b) => compare(a[0], b[0])));
}

function checkBytes(p, pageSize) {
  const slotsEnd = 4 + p.slots.length * 4;
  assert(p.freeEnd >= slotsEnd, 'records and slots overlap');
  const spans = p.slots.map((s) => [s.off, s.off + s.len]).sort((a, b) => a[0] - b[0]);
  spans.forEach(([from, to], i) => {
    assert(from >= p.freeEnd && to <= pageSize - 12);
    if (i) assert(from >= spans[i - 1][1], 'records overlap');
  });
  const { buf } = encodePage(p, pageSize);
  assert.equal(buf.length, pageSize);
}

function random(seed) {
  return () => ((seed = (seed * 1103515245 + 12345) & 0x7fffffff) / 0x7fffffff);
}

for (const pageSize of [64, 96, 128, 256, 4096]) {
  test(`random puts and gets, ${pageSize}-byte pages`, () => {
    for (let seed = 1; seed <= 10; seed++) {
      const rnd = random(seed);
      const tree = new Tree(pageSize);
      const want = new Map();
      for (let n = 0; n < 120; n++) {
        const key = 'k' + Math.floor(rnd() * 90).toString(36).repeat(1 + Math.floor(rnd() * 4));
        const value = 'v'.repeat(Math.floor(rnd() * 12));
        if (tree.check(key, value)) continue;
        const steps = tree.put(key, value);
        want.set(key, value);
        checkTree(steps.at(-1).state, want);
        assert.equal(steps.at(-1).state.split, null);
      }
      for (const [k, v] of want) assert.match(tree.get(k).at(-1).text, new RegExp(`^Found ${k} = ${v},`));
      assert.match(tree.get('nope').at(-1).text, /not there/);
    }
  });
}

test('the sizes match the brick 5 notes', () => {
  assert.equal(OVERHEAD, 16);
  assert.equal(new Tree(4096).end, 4084);
});

test('crc32c known value', () => assert.equal(crc32c(bytes('123456789')), 0xe3069283));
test('keys compare as bytes', () => {
  assert(compare('10', '9') < 0);
  assert(compare('Bob', 'alice') < 0);
});
test('log keeps old lines, map keeps the latest', () => {
  const s = new LogStore();
  s.put('alice', 'rome');
  const end = s.put('alice', 'paris').at(-1).state;
  assert.equal(end.log.length, 2);
  assert.deepEqual(end.map, [['alice', 'paris']]);
  assert.equal(end.size, 8 + 22 + 23);
});
