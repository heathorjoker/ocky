// The rules behind the brick 7 demo (buffer pool), no drawing.
//
//   step 1  no pool: every page read goes to the log or the database file
//   step 2  a few page slots and a page table; when all are taken, a new
//           page is simply not kept; a committed change drops its pages
//   step 3  the clock: every slot has a mark, a hand gives marked pages a
//           second chance and throws out the first unmarked one
//   step 4  at commit the new versions go straight into the pool
//   step 5  hits and misses are counted, and `stats` shows them
//
// The tree is fixed and small: a root, three inner pages and six leaves.

export const TREE = {
  1: { level: 0, keys: ['i', 'r'], kids: [2, 3, 4] },
  2: { level: 1, keys: ['e'], kids: [5, 6] },
  3: { level: 1, keys: ['m'], kids: [7, 8] },
  4: { level: 1, keys: ['v'], kids: [9, 10] },
  5: { level: 2, range: 'a–d' }, 6: { level: 2, range: 'e–h' }, 7: { level: 2, range: 'i–l' },
  8: { level: 2, range: 'm–q' }, 9: { level: 2, range: 'r–u' }, 10: { level: 2, range: 'v–z' },
};

export function features(step) {
  return { pool: step >= 2, clock: step >= 3, keep: step >= 4, stats: step >= 5 };
}

// The pages a lookup of key reads, root first.
export function path(key) {
  const out = [1];
  let id = 1;
  while (TREE[id].kids) {
    const n = TREE[id];
    let i = 0;
    while (i < n.keys.length && key >= n.keys[i]) i++;
    id = n.kids[i];
    out.push(id);
  }
  return out;
}

export class Pool {
  constructor(step, size = 6) {
    this.f = features(step);
    this.size = size;
    this.slots = Array.from({ length: size }, () => null); // {page, mark, version}
    this.table = new Map(); // page -> slot
    this.free = Array.from({ length: size }, (_, i) => size - 1 - i); // a stack, as in pool.go: slot 0 is used first
    this.hand = 0;
    this.hits = 0;
    this.misses = 0;
    this.evictions = 0;
    this.disk = 0; // reads from the log or the database file
    this.version = Object.fromEntries(Object.keys(TREE).map((id) => [id, 1]));
    this.console = [];
    this.steps = [];
  }

  snap(text, focus = {}, quick) {
    this.steps.push({
      text, focus, quick,
      state: {
        slots: this.slots.map((s) => s && { ...s }), table: [...this.table], hand: this.hand,
        hits: this.hits, misses: this.misses, evictions: this.evictions, disk: this.disk, version: { ...this.version },
        console: this.console.map((c) => ({ ...c })),
      },
    });
  }

  // One page read: from the pool if it is there, otherwise from disk.
  read(id, quick) {
    if (!this.f.pool) {
      this.disk++;
      this.snap(`Page ${id} is read from disk (the log or the database file). There is no pool yet, so this happens on every read, even for the root.`, { page: id, disk: true }, quick);
      return;
    }
    if (this.table.has(id)) {
      const slot = this.table.get(id);
      this.hits++;
      if (this.f.clock) this.slots[slot].mark = true;
      this.snap(`Page ${id}: the page table says slot ${slot}. A hit: a copy is handed out from RAM, no disk.${this.f.clock ? ' Its mark is set: it was just used.' : ''}`, { page: id, slot, hit: true }, quick);
      return;
    }
    this.misses++;
    this.disk++;
    this.snap(`Page ${id} is not in the page table: a miss. It is read from disk.`, { page: id, disk: true, miss: true }, quick);
    this.keep(id, this.version[id], quick);
  }

  // Put a page into the pool, making room with the clock if needed.
  keep(id, version, quick, why = '') {
    if (this.table.has(id)) {
      const slot = this.table.get(id);
      this.slots[slot] = { ...this.slots[slot], version }; // keeps its mark
      this.snap(`${why}Page ${id} in slot ${slot} is replaced by the new version.`, { page: id, slot, put: true }, quick);
      return;
    }
    if (!this.free.length) {
      if (!this.f.clock) {
        this.snap(`${why}Every slot is taken, so page ${id} is simply not kept. Making room is step 3.`, { page: id, full: true }, quick);
        return;
      }
      this.evict(quick);
    }
    const slot = this.free.pop();
    this.slots[slot] = { page: id, mark: false, version };
    this.table.set(id, slot);
    this.snap(`${why}Page ${id} goes into slot ${slot}, and the page table learns: page ${id} → slot ${slot}.${this.f.clock ? ' It starts without a mark: it earns one when it is read again.' : ''}`, { page: id, slot, put: true }, quick);
  }

  // The clock: marked pages get a second chance, the first unmarked leaves.
  evict(quick) {
    for (;;) {
      const s = this.slots[this.hand];
      const at = this.hand;
      this.hand = (this.hand + 1) % this.size;
      if (s.mark) {
        s.mark = false;
        this.snap(`All slots are full. The hand is at slot ${at}: page ${s.page} is marked, so it gets a second chance. The mark is cleared and the hand moves on.`, { slot: at, chance: true, hand: at }, quick ?? 1500);
        continue;
      }
      this.table.delete(s.page);
      this.slots[at] = null;
      this.free.push(at);
      this.evictions++;
      this.snap(`The hand is at slot ${at}: page ${s.page} is not marked, so it was not used since the hand last came by. It leaves the pool. Nothing needs writing: the log already has it.`, { slot: at, evict: s.page, hand: at }, quick ?? 1700);
      return at;
    }
  }

  begin(line) {
    this.steps = [];
    if (line) this.console.push({ line });
  }
  answer(text) {
    this.console.at(-1).answer = text;
  }

  get(key, quick) {
    this.begin(`get ${key}`);
    const p = path(key);
    this.snap(`A lookup of ${key} reads ${p.length} pages: ${p.join(', then ')}.`, { path: p }, quick);
    for (const id of p) this.read(id, quick);
    this.answer(`(value of ${key})`);
    this.snap(this.summary(p), { path: p }, quick);
    return this.steps;
  }

  set(key) {
    this.begin(`set ${key} x`);
    const p = path(key);
    for (const id of p) this.read(id);
    const leaf = p.at(-1);
    this.version[leaf]++;
    this.snap(`The change is made to leaf ${leaf} in the basket, then committed: the page goes to the log with a ✓, and one fsync.`, { page: leaf, commit: true });
    if (!this.f.pool) {
      this.answer('OK');
      this.snap('OK. With no pool, the next read of this page comes from the log.', { page: leaf });
    } else if (!this.f.keep) {
      if (this.table.has(leaf)) {
        const slot = this.table.get(leaf);
        this.table.delete(leaf);
        this.slots[slot] = null;
        this.free.push(slot);
        this.answer('OK');
        this.snap(`The pool's copy of page ${leaf} is now old, so it is dropped: slot ${slot} becomes free. The next read must fetch the new version from the log. (Step 4 improves this.)`, { slot, drop: leaf });
      } else {
        this.answer('OK');
        this.snap(`Page ${leaf} was not in the pool, so there is nothing to drop.`);
      }
    } else {
      this.answer('OK');
      this.keep(leaf, this.version[leaf], undefined, 'Only after the fsync: ');
    }
    return this.steps;
  }

  // Many lookups with one quick step each, then a summary.
  many(keys, label) {
    this.begin(label);
    const before = { hits: this.hits, misses: this.misses, disk: this.disk };
    for (const k of keys) {
      const p = path(k);
      for (const id of p) this.read(id, 700);
    }
    const reads = keys.length * 3;
    this.answer(`${keys.length} lookups`);
    this.snap(this.f.pool
      ? `${keys.length} lookups read ${reads} pages: ${this.hits - before.hits} from the pool, ${this.disk - before.disk} from disk.${this.f.clock ? ' The root and the inner pages keep their marks, so they stay.' : ''}`
      : `${keys.length} lookups read ${reads} pages, all ${reads} from disk.`);
    return this.steps;
  }

  stats() {
    this.begin('stats');
    const total = this.hits + this.misses;
    // the same three lines as the real shell
    this.answer(`buffer pool: ${this.table.size} of ${this.size} pages in use\nreads: ${this.hits} from RAM, ${this.misses} from disk (${total ? ((this.hits / total) * 100).toFixed(1) : '0.0'}% from RAM)\npages that left to make room: ${this.evictions}`);
    this.snap(`stats shows how often the pool helped. A high hit rate means most reads never touch the disk.`);
    return this.steps;
  }

  summary(p) {
    if (!this.f.pool) return `Done: ${p.length} disk reads for one lookup.`;
    return `Done. ${this.f.stats ? `So far: ${this.hits} hits, ${this.misses} misses.` : 'Look up the same key again: now every page is a hit.'}`;
  }
}
