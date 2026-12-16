import test from 'node:test';
import assert from 'node:assert/strict';
import { PageFile, describe } from '../public/playground/pages-model.js';

const hex = (buf) => Buffer.from(buf).toString('hex');

test('exact bytes from the brick 4 notes', () => {
  const f = new PageFile(4096);
  f.insert('alice=rome');
  f.insert('bob=paris');
  const p = f.page(1);
  assert.equal(hex(p.buf.subarray(0, 12)), '00020fe90ff2000a0fe90009');
  f.remove(1, 0);
  f.compact(1);
  assert.equal(hex(p.buf.subarray(0, 12)), '00020ff3000000000ff30009');
  assert(p.buf.subarray(12, 4083).every((b) => b === 0));
});

test('a full page makes the file grow by one page', () => {
  const f = new PageFile(64);
  for (const r of ['alice=rome', 'bob=paris', 'carol=lima', 'dave=cairo']) f.insert(r);
  assert.equal(f.size, 128);
  f.insert('erin=oslo');
  assert.equal(f.size, 192);
  assert.equal(f.page(2).numSlots, 1);
});

test('insert compacts only when the gap is too small', () => {
  const f = new PageFile(64);
  for (const r of ['alice=rome', 'bob=paris', 'carol=lima', 'dave=cairo']) f.insert(r);
  f.remove(1, 1);
  assert.equal(f.page(1).holes(), 9);
  const steps = f.insert('gus=bern');
  assert(steps.some((s) => s.text.includes('compacted first')));
  assert.equal(f.page(1).holes(), 0);
  assert.deepEqual(describe(steps.at(-1).state, 1).slots.map((s) => s.text), ['alice=rome', 'gus=bern', 'carol=lima', 'dave=cairo']);
  assert.equal(f.size, 128);
});
