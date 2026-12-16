import test from 'node:test';
import assert from 'node:assert/strict';
import { WalDB, LIMIT, newest, same } from '../public/playground/wal-model.js';

function random(seed) {
  return () => ((seed = (seed * 1103515245 + 12345) & 0x7fffffff) / 0x7fffffff);
}
const sorted = (records) => [...records].sort((a, b) => (a[0] < b[0] ? -1 : 1));

test('a put reaches the log before the file', () => {
  const db = new WalDB(64);
  const steps = db.put('alice', 'rome');
  const ok = steps.findIndex((s) => s.db.console.at(-1).answer === 'OK');
  assert.equal(steps[ok].db.wal.at(-1).kind, 'commit');
  assert(steps.slice(0, ok).every((s) => s.db.wal.at(-1)?.kind !== 'commit'));
  assert.equal(steps.at(-1).db.file.get(1).slots.length, 0, 'file untouched');
  db.checkpoint();
  assert.equal(db.file.get(1).slots.length, 1);
  assert.equal(db.wal.length, 0);
});

test('the log starts a checkpoint by itself', () => {
  const db = new WalDB(64);
  for (let i = 0; i < 60; i++) {
    db.put('k' + i, 'v');
    assert(db.copies < LIMIT);
    const now = new Map([...db.file, ...newest(db.wal)]);
    for (const [id, p] of db.images()) assert(same(p, now.get(id)), `page ${id} is in neither the file nor the log`);
  }
  assert(db.file.size > 10);
});

// The promise of a WAL: cut the power at any step of any command, and again
// at any step of the repair. Whatever was answered with OK is there, and an
// unfinished change is either completely there or not at all.
test('power cut at every step', () => {
  for (const pageSize of [64, 96, 128]) {
    const rnd = random(pageSize);
    const db = new WalDB(pageSize);
    const want = new Map();
    for (let n = 0; n < 60; n++) {
      const key = 'k' + Math.floor(rnd() * 40);
      const value = 'v' + n;
      const before = sorted(want);
      const steps = n % 9 === 8 ? db.checkpoint() : db.put(key, value);
      if (n % 9 !== 8) want.set(key, value);
      const after = sorted(want);
      for (const s of steps) {
        const answered = n % 9 === 8 || s.db.console.at(-1).answer === 'OK';
        const other = new WalDB(pageSize);
        const repair = other.crash(s);
        assert.deepEqual(sorted(other.records()), answered ? after : before, s.text);
        assert.equal(other.torn, null);
        for (const r of repair) {
          const again = new WalDB(pageSize);
          again.crash(r);
          assert.deepEqual(sorted(again.records()), answered ? after : before, `second cut: ${r.text}`);
        }
        other.put('zz', 'works'); // and it can go on
        assert(other.records().some(([k]) => k === 'zz'));
      }
    }
  }
});
