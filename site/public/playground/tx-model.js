// The rules behind the brick 8 demo (transactions), no drawing.
//
//   step 1  no transactions: every set is saved on its own (pages, ✓, fsync)
//   step 2  begin / commit / rollback: one basket for the whole transaction,
//           one ✓ and one fsync at commit; while it runs, everyone waits
//   step 3  isolation: readers see the committed state at once; only a
//           second writer waits
//   step 4  the shell: begin, commit, rollback, the ocky*> prompt, exit
//           rolls back
//   step 5  power cuts at any moment, and the speed of one fsync for many
//
// Times follow the notes: one fsync about 4.6 ms on the author's Mac.

export const FSYNC_MS = 4.6;
const SET_MS = 0.027; // the work of one set in RAM, roughly

export function features(step) {
  return { tx: step >= 2, iso: step >= 3, shell: step >= 4, crash: step >= 5 };
}

const START = [['anna', '100'], ['ben', '50']];

export class TxLab {
  constructor(step) {
    this.f = features(step);
    this.base = new Map(START); // the database file
    this.log = []; // {kind:'page', key, value} | {kind:'mark'}
    this.committed = new Map(START); // what readers see
    this.basket = null; // Map key -> value (null: deleted) while a transaction runs
    this.fsyncs = 0;
    this.ms = 0;
    this.writer = []; // console lines {line, answer, cls}
    this.reader = [];
    this.waiting = []; // reader gets waiting for the transaction (step 2)
    this.other = false; // a second writer waiting for the writer lock
    this.steps = [];
    this.down = false; // power is off
  }

  get open() {
    return !!this.basket;
  }

  snap(text, focus = {}, quick) {
    this.steps.push({
      text, focus, quick,
      state: {
        committed: [...this.committed], basket: this.basket && [...this.basket], log: this.log.map((e) => ({ ...e })),
        fsyncs: this.fsyncs, ms: this.ms, open: this.open, down: this.down, other: this.other,
        waiting: this.waiting.length,
        writer: this.writer.map((c) => ({ ...c })), reader: this.reader.map((c) => ({ ...c })),
      },
    });
  }

  say(who, line) {
    (who === 'r' ? this.reader : this.writer).push({ line });
  }
  answer(who, text, cls) {
    const c = (who === 'r' ? this.reader : this.writer).at(-1);
    c.answer = text;
    if (cls) c.cls = cls;
  }

  // What the writer sees: its own basket first.
  see(key) {
    if (this.basket?.has(key)) return this.basket.get(key);
    return this.committed.get(key) ?? null;
  }

  // ---- the writer -------------------------------------------------------

  run(line) {
    this.steps = [];
    const [cmd, key, ...rest] = line.trim().split(/\s+/);
    const value = rest.join(' ');
    const c = (cmd || '').toLowerCase();
    if (this.down) {
      this.say('w', line);
      this.answer('w', 'ocky is not running: press Start ocky', 'err');
      this.snap('The power is off. Start ocky again first.');
      return this.steps;
    }
    if (c === 'set' && key && value) this.set(key, value, line);
    else if (c === 'del' && key) this.del(key, line);
    else if (c === 'get' && key) this.get(key, line);
    else if (c === 'begin' && this.f.tx) this.begin(line);
    else if (c === 'commit' && this.f.tx) this.commit(line);
    else if (c === 'rollback' && this.f.tx) this.rollback(line);
    else if (c === 'exit' && this.f.shell) this.exit(line);
    else {
      this.say('w', line);
      this.answer('w', this.f.tx ? 'commands: set, del, get, begin, commit, rollback' + (this.f.shell ? ', exit' : '') : 'commands: set key value, del key, get key', 'err');
      this.snap('ocky does not know that command at this step.');
    }
    return this.steps;
  }

  change(key, value, line) {
    this.say('w', line);
    if (!this.open) {
      // a change on its own: a transaction of one change
      this.basket = new Map([[key, value]]);
      this.snap(this.f.tx ? `A change outside a transaction is a transaction of one change: ${key} goes into a fresh basket.` : `${key} is changed in a basket of its own.`, { basket: key });
      this.save(false);
      this.answer('w', 'OK');
      this.snap(`OK. ${key} is saved: it took one fsync. ${this.f.tx ? '' : 'A second set would be a second, separate save.'}`, { committed: key });
      return;
    }
    this.basket.set(key, value);
    this.answer('w', 'OK');
    this.snap(`${key} ${value === null ? 'is deleted' : `= ${value}`}, in the basket only, in RAM. OK here means "done in RAM"; nothing is on disk yet, and ${this.f.iso ? 'readers still see the old value' : 'everyone else waits'}.`, { basket: key });
  }

  set(key, value, line) {
    this.change(key, value, line);
  }
  del(key, line) {
    if (this.see(key) === null) {
      this.say('w', line);
      this.answer('w', 'not found', 'err');
      this.snap(`${key} does not exist. ${this.open ? 'The transaction goes on: nothing was changed.' : ''}`);
      return;
    }
    this.change(key, null, line);
  }

  get(key, line) {
    this.say('w', line);
    const v = this.see(key);
    this.answer('w', v ?? '(nil)');
    this.snap(this.open && this.basket.has(key) ? `Inside the transaction, ${key} is read through the basket, so the transaction sees its own change: ${v ?? '(nil)'}.` : `${key} is ${v ?? '(nil)'}.`, { committed: key, basket: key });
  }

  begin(line) {
    this.say('w', line);
    if (this.open) {
      this.answer('w', 'a transaction is already open', 'err');
      this.snap('Only one transaction at a time in this shell. Commit or roll back first.');
      return;
    }
    this.basket = new Map();
    this.answer('w', 'OK');
    this.snap(`A new, empty basket. The writer lock is taken: other writers wait${this.f.iso ? '' : ', and in this step readers wait too'}.${this.f.shell ? ' The prompt shows ocky*> while it is open.' : ''}`, { lock: true });
  }

  // Write the basket to the log: pages, then ✓, then fsync, then switch.
  // cut: 'pages' stops after the pages, before the ✓ (a power cut).
  save(cut) {
    const b = this.basket;
    const n = b.size;
    for (const [key, value] of b) {
      this.log.push({ kind: 'page', key, value, fresh: true });
      this.snap(`The page holding ${key} goes to the log.`, { log: this.log.length - 1 }, 900);
    }
    if (cut === 'pages') return;
    this.log.push({ kind: 'mark', n, fresh: true });
    this.snap(`Then one ✓: "the ${n === 1 ? 'page' : `${n} pages`} before me count together".`, { log: this.log.length - 1 }, 1200);
    this.fsyncs++;
    this.ms += FSYNC_MS + n * SET_MS;
    this.snap('fsync: wait until the disk really has it. This is the slow part, about 4.6 ms.', { fsync: true }, 1400);
    for (const [key, value] of b) {
      if (value === null) this.committed.delete(key);
      else this.committed.set(key, value);
    }
    for (const e of this.log) delete e.fresh;
    this.basket = null;
    this.snap(this.f.iso ? 'The switch: readers are held for a moment, the committed state takes every change at once, and readers go on. They see all of it, never half.' : 'The committed state takes every change at once.', { switch: true, committed: [...b.keys()] });
  }

  commit(line) {
    this.say('w', line);
    if (!this.open) {
      this.answer('w', 'no transaction is open', 'err');
      this.snap('There is nothing to commit. Type begin first.');
      return;
    }
    if (!this.basket.size) {
      this.basket = null;
      this.answer('w', 'OK');
      this.snap('An empty transaction: nothing to write, no fsync needed.');
    } else {
      const n = this.basket.size;
      this.snap(`Commit: ${n} changed ${n === 1 ? 'page goes' : 'pages go'} to the log, with one ✓ and one fsync for all of them.`);
      this.save(false);
      this.answer('w', 'OK');
      this.snap('OK. This OK is the one that means "saved".', {});
    }
    this.release();
  }

  rollback(line) {
    this.say('w', line);
    if (!this.open) {
      this.answer('w', 'no transaction is open', 'err');
      this.snap('There is nothing to roll back.');
      return;
    }
    const n = this.basket.size;
    this.basket = null;
    this.answer('w', 'OK');
    this.snap(`The basket is thrown away, with its ${n} ${n === 1 ? 'change' : 'changes'}. Nothing ever reached the disk, so there is nothing to undo.`, { thrown: true });
    this.release();
  }

  exit(line) {
    this.say('w', line);
    if (this.open) {
      const n = this.basket.size;
      this.basket = null;
      this.answer('w', `rolled back an open transaction (${n} ${n === 1 ? 'change' : 'changes'})\nbye`);
      this.snap('exit with an open transaction rolls it back and says so. Nothing is ever committed by accident.', { thrown: true });
      this.release();
    } else {
      this.answer('w', 'bye');
      this.snap('Nothing was open. (In this demo the shell simply carries on.)');
    }
  }

  // The writer lock is free again: let the waiting ones in.
  release() {
    if (this.waiting.length) {
      for (const r of this.reader.filter((r) => r.wait)) {
        r.answer = this.committed.get(r.key) ?? '(nil)';
        delete r.wait;
      }
      this.snap(`The waiting reader${this.waiting.length > 1 ? 's' : ''} can go on now, and read the committed state.`, { reader: true });
      this.waiting = [];
    }
    if (this.other) {
      this.other = false;
      this.snap('The second writer gets the writer lock now. (It has nothing to do, so it lets go at once.)', { other: true });
    }
  }

  // ---- the others -------------------------------------------------------

  read(key) {
    this.steps = [];
    this.reader.push({ line: `get ${key}`, key });
    if (this.down) {
      this.answer('r', 'ocky is not running', 'err');
      this.snap('The power is off.');
      return this.steps;
    }
    if (this.open && !this.f.iso) {
      this.reader.at(-1).wait = true;
      this.reader.at(-1).answer = 'waiting…';
      this.waiting.push(key);
      this.snap(`A transaction is running, and in this step it holds the whole database: the reader waits until it commits or rolls back. Step 3 lets readers through.`, { reader: true });
      return this.steps;
    }
    const v = this.committed.get(key) ?? null;
    this.answer('r', v ?? '(nil)');
    this.snap(this.open && this.basket.has(key)
      ? `The reader gets ${v ?? '(nil)'} at once: readers read the committed state, never the basket. The transaction's ${key} = ${this.basket.get(key) ?? '(deleted)'} stays invisible until commit.`
      : `The reader gets ${v ?? '(nil)'}, from the committed state.`, { reader: true, committed: key });
    return this.steps;
  }

  secondWriter() {
    this.steps = [];
    if (!this.open) {
      this.snap('No transaction is running, so a second writer would get the lock at once. Type begin first, then try again.');
      return this.steps;
    }
    this.other = true;
    this.snap('A second writer calls begin. The writer lock is taken, so it waits: one writer at a time, like SQLite.', { other: true });
    return this.steps;
  }

  // ---- power ------------------------------------------------------------

  cut(when) {
    this.steps = [];
    if (this.down) {
      this.snap('The power is already off.');
      return this.steps;
    }
    if (when === 'pages' && this.open && this.basket.size) {
      this.say('w', 'commit');
      this.snap('Commit starts writing the pages to the log…');
      this.save('pages');
      this.answer('w', '(no answer: the power went out)', 'err');
    }
    this.down = true;
    const lost = this.basket?.size ?? 0;
    this.basket = null;
    this.waiting = [];
    this.other = false;
    for (const r of this.reader.filter((r) => r.wait)) { r.answer = 'connection lost'; delete r.wait; }
    this.snap(`⚡ The power goes out. RAM is gone${lost ? `, with the basket and its ${lost} ${lost === 1 ? 'change' : 'changes'}` : ''}. Only the files remain.`, { down: true });
    return this.steps;
  }

  restart() {
    this.steps = [];
    if (!this.down) {
      this.snap('ocky is running. Cut the power first.');
      return this.steps;
    }
    this.down = false;
    this.writer.push({ line: '(ocky starts)' });
    this.snap('ocky starts and reads the log from the beginning. Pages count only if a ✓ follows them.');
    const state = new Map(this.base);
    let group = [];
    let used = 0;
    for (const e of this.log) {
      if (e.kind === 'page') group.push(e);
      else {
        for (const p of group) p.value === null ? state.delete(p.key) : state.set(p.key, p.value);
        used += group.length;
        group = [];
      }
    }
    for (const p of group) p.ignored = true;
    if (group.length) this.log = this.log.filter((e) => !e.ignored);
    this.committed = state;
    for (const e of this.log) delete e.fresh;
    this.answer('w', group.length ? `${group.length} page ${group.length === 1 ? 'copy' : 'copies'} without a ✓ ignored` : 'log OK');
    this.snap(group.length
      ? `${used} pages with a ✓ are used. The last ${group.length} ${group.length === 1 ? 'page has' : 'pages have'} no ✓ behind them: half a commit, so ${group.length === 1 ? 'it is' : 'they are'} ignored and cut off. The transaction is not there at all: ${[...state].map(([k, v]) => `${k} = ${v}`).join(', ')}.`
      : `Every page in the log has its ✓. The state is exactly the last commit: ${[...state].map(([k, v]) => `${k} = ${v}`).join(', ')}.`, { committed: true });
    return this.steps;
  }

  // ---- the transfer and the speed test ---------------------------------

  transfer(mode) {
    // move 30 from anna to ben; mode: 'ok' | 'cut' (power cut in the middle)
    this.steps = [];
    if (this.open || this.down) {
      this.snap(this.down ? 'The power is off. Start ocky again first.' : 'A transaction is already open. Commit or roll it back first.');
      return this.steps;
    }
    const a = +(this.see('anna') ?? 0) - 30;
    const b = +(this.see('ben') ?? 0) + 30;
    const all = [];
    const go = (line) => all.push(...this.run(line));
    if (this.f.tx) go('begin');
    go(`set anna ${a}`);
    if (mode === 'cut') {
      if (!this.f.tx) {
        all.push(...this.cut());
        this.steps = all;
        this.snap(`Anna already lost 30, and Ben never got it: the first set was saved on its own. Press Start ocky to see.`);
        return this.steps;
      }
      go(`set ben ${b}`);
      all.push(...this.cut());
      this.steps = all;
      this.snap('Both changes were only in the basket. Press Start ocky: neither happened, Anna still has her money.');
      return this.steps;
    }
    go(`set ben ${b}`);
    if (this.f.tx) go('commit');
    this.steps = all;
    return this.steps;
  }

  speed(together) {
    this.steps = [];
    const before = { f: this.fsyncs, ms: this.ms };
    if (together) {
      this.writer.push({ line: 'begin; set k1 … set k100; commit' });
      this.fsyncs += 1;
      this.ms += FSYNC_MS + 100 * SET_MS;
    } else {
      this.writer.push({ line: 'set k1 … set k100 (each on its own)' });
      this.fsyncs += 100;
      this.ms += 100 * (FSYNC_MS + SET_MS);
    }
    const ms = this.ms - before.ms;
    this.answer('w', `100 sets: ${this.fsyncs - before.f} fsync${this.fsyncs - before.f === 1 ? '' : 's'}, about ${ms.toFixed(1)} ms`);
    this.snap(together
      ? `One transaction: 100 changes, one ✓, one fsync. About ${ms.toFixed(1)} ms (7.3 ms measured).`
      : `Each set is its own transaction: 100 fsyncs, each waiting for the disk. About ${Math.round(ms)} ms (465 ms measured).`, { fsync: true });
    return this.steps;
  }
}
