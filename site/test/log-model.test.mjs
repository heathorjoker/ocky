import { test } from 'node:test';
import assert from 'node:assert/strict';
import { LogLab } from '../public/playground/log-model.js';

const keys = (lab) => [...lab.map].sort();

test('brick 1 forgets everything on restart', () => {
  const lab = new LogLab(1, 1);
  lab.run('set a 1');
  lab.start();
  assert.equal(lab.map.size, 0);
});

test('brick 2 step 2 writes the exact record bytes from store/log.go', () => {
  const lab = new LogLab(2, 2);
  lab.run('set ab xyz');
  assert.deepEqual(lab.file, [1, 0, 0, 0, 2, 0, 0, 0, 3, 97, 98, 120, 121, 122]);
});

test('replay rebuilds the map, deletes included', () => {
  const lab = new LogLab(2, 5);
  for (const c of ['set a 1', 'set b 2', 'set a 3', 'del b', 'set c 4']) lab.run(c);
  const before = [...lab.map];
  lab.start();
  assert.deepEqual([...lab.map].sort(), before.sort());
  assert.equal(lab.parse().records.length, 5);
});

test('brick 3 header and CRC: the file starts with OCKY 1 and records verify', () => {
  const lab = new LogLab(3, 5);
  lab.run('set k v');
  assert.deepEqual(lab.file.slice(0, 8), [79, 67, 75, 89, 0, 0, 0, 1]);
  assert.equal(lab.parse().records[0].crcOk, true);
});

test('without CRC a damaged byte loads silently; with CRC it is refused', () => {
  for (const [step, refuses] of [[1, false], [2, true]]) {
    const lab = new LogLab(3, step);
    lab.run('set alice rome');
    lab.run('set bob oslo');
    const at = lab.parse().records[0].start + (step >= 2 ? 13 : 9); // first byte of "alice"
    lab.flip(at);
    lab.start();
    assert.equal(!lab.on, refuses, `step ${step}`);
    if (!refuses) assert.deepEqual(keys(lab).map(([k]) => k), ['Alice', 'bob']);
  }
});

test('a torn last record: brick 2 refuses, brick 3 step 4 cuts it off', () => {
  for (const [b, s, starts] of [[2, 4, false], [3, 4, true]]) {
    const lab = new LogLab(b, s);
    lab.run('set a 1');
    const steps = lab.run('set b 2');
    lab.crash(steps.find((x) => x.focus.cache).state);
    lab.start();
    assert.equal(lab.on, starts, `brick ${b}`);
    if (starts) {
      assert.deepEqual([...lab.map], [['a', '1']]);
      assert.equal(lab.parse().records.length, 1);
    }
  }
});

test('damage in the middle is refused even with recovery', () => {
  const lab = new LogLab(3, 4);
  lab.run('set a 1');
  lab.run('set b 2');
  lab.flip(lab.parse().records[0].start + 13);
  lab.start();
  assert.equal(lab.on, false);
});

test('a wrong magic byte is refused', () => {
  const lab = new LogLab(3, 3);
  lab.run('set a 1');
  lab.flip(1);
  lab.start();
  assert.equal(lab.on, false);
});
