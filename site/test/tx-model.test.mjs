import { test } from 'node:test';
import assert from 'node:assert/strict';
import { TxLab } from '../public/playground/tx-model.js';

const m = (lab) => Object.fromEntries(lab.committed);

test('step 1: a power cut in the middle of a transfer loses money', () => {
  const t = new TxLab(1);
  t.transfer('cut'); t.restart();
  assert.deepEqual(m(t), { anna: '70', ben: '50' });
});

test('step 2+: the same cut inside a transaction leaves nothing', () => {
  const t = new TxLab(2);
  t.transfer('cut'); t.restart();
  assert.deepEqual(m(t), { anna: '100', ben: '50' });
  t.transfer('ok');
  assert.deepEqual(m(t), { anna: '70', ben: '80' });
  assert.equal(t.fsyncs, 1);
  assert.deepEqual(t.log.map((e) => e.kind), ['page', 'page', 'mark']);
});

test('rollback writes nothing; the reader waits at step 2 and not at step 3', () => {
  const a = new TxLab(2);
  a.run('begin'); a.run('set anna 0'); a.read('anna');
  assert.equal(a.reader.at(-1).answer, 'waiting…');
  a.run('rollback');
  assert.equal(a.reader.at(-1).answer, '100');
  assert.equal(a.log.length, 0);
  const b = new TxLab(3);
  b.run('begin'); b.run('set anna 70'); b.read('anna');
  assert.equal(b.reader.at(-1).answer, '100');
  b.run('get anna');
  assert.equal(b.writer.at(-1).answer, '70');
  b.run('commit'); b.read('anna');
  assert.equal(b.reader.at(-1).answer, '70');
});

test('a cut before the ✓ drops the whole commit', () => {
  const t = new TxLab(5);
  t.run('set x 1');
  t.run('begin'); t.run('set anna 1'); t.run('set ben 2'); t.run('del x');
  t.cut('pages'); t.restart();
  assert.deepEqual(m(t), { anna: '100', ben: '50', x: '1' });
  assert.deepEqual(t.log.map((e) => e.kind), ['page', 'mark']);
});

test('exit rolls back; speed counts fsyncs', () => {
  const t = new TxLab(5);
  t.run('begin'); t.run('set ben 80'); t.run('exit');
  assert.equal(t.open, false);
  assert.equal(m(t).ben, '50');
  t.speed(false); assert.equal(t.fsyncs, 100);
  t.speed(true); assert.equal(t.fsyncs, 101);
});
