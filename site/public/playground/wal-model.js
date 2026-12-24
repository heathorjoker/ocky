// The rules behind the "tree and write-ahead log" playground, no drawing.
//
// ocky has no WAL yet. This is one simple way it could work, close to what
// SQLite does: the log holds whole copies of changed pages.
//
//   1. A change is made to pages in RAM.
//   2. Copies of those pages go to the end of the log, then a commit mark.
//      Once that is on disk, ocky answers OK. The database file is still old.
//   3. A checkpoint copies the pages from the log into the file, and empties
//      the log.
//
// Every method returns steps: a sentence plus a full snapshot of the tree in
// RAM, the log and the file. crash() can start from any of those snapshots.
import { Tree } from './btree-model.js';

export const ENTRY = 12; // page or commit(4) + change number(4) + CRC32-C(4)
export const LIMIT = 12; // page copies in the log that start a checkpoint

const copy = (x) => structuredClone(x);
const plural = (n, one, many = one + 's') => `${n} ${n === 1 ? one : many}`;
const list = (ids) => (ids.length < 2 ? ids.join('') : `${ids.slice(0, -1).join(', ')} and ${ids.at(-1)}`);
export const same = (a, b) => JSON.stringify(a) === JSON.stringify(b);

// The newest copy of each page in the log, in page order.
export function newest(wal) {
  const pages = new Map();
  for (const e of wal) if (e.kind === 'page') pages.set(e.id, e.image);
  return new Map([...pages].sort((a, b) => a[0] - b[0]));
}

export class WalDB {
  constructor(pageSize) {
    this.pageSize = pageSize;
    this.tree = new Tree(pageSize);
    this.file = this.images(); // what the database file holds
    this.wal = [];
    this.torn = null; // a page that was half written when the power went
    this.console = [];
    this.change = 0;
    this.steps = [];
  }

  // Every page as it is in RAM. Page 0 only says where the root is.
  images() {
    const all = new Map([[0, { id: 0, root: this.tree.root }]]);
    for (const p of this.tree.pages.values()) all.set(p.id, copy(p));
    return all;
  }

  get walSize() {
    return this.wal.reduce((n, e) => n + e.length, 0);
  }
  get copies() {
    return this.wal.filter((e) => e.kind === 'page').length;
  }

  records() {
    const all = [];
    for (const p of this.tree?.pages.values() ?? []) if (p.type === 'leaf') for (const s of p.slots) all.push([s.key, s.value]);
    return all;
  }

  step(text, focus = {}, extra = {}) {
    this.steps.push({
      text, focus, ...extra,
      state: extra.state ?? this.tree?.snapshot() ?? null,
      db: { pageSize: this.pageSize, file: new Map(this.file), wal: this.wal, torn: this.torn, console: this.console },
    });
  }

  ask(line) {
    this.console = [...this.console, { line }];
  }
  answer(text) {
    this.console = [...this.console.slice(0, -1), { ...this.console.at(-1), answer: text }];
  }

  append(entry) {
    const length = ENTRY + (entry.kind === 'page' ? this.pageSize : 0);
    this.wal = [...this.wal, { ...entry, change: this.change, offset: this.walSize, length }];
  }

  check(key, value) {
    return this.tree.check(key, value);
  }

  get(key) {
    this.steps = [];
    this.ask(`get ${key}`);
    const steps = this.tree.get(key);
    steps.forEach((s, i) => {
      if (i === steps.length - 1) this.answer(this.records().find(([k]) => k === key)?.[1] ?? '(nil)');
      this.step(s.text, s.focus, { state: s.state });
    });
    return this.steps;
  }

  put(key, value) {
    this.steps = [];
    this.change++;
    this.ask(`set ${key} ${value}`);
    const before = this.images();

    // 1. RAM only.
    for (const s of this.tree.put(key, value)) {
      this.step(s.text.replace('Only this page is written.', 'Only this page changes, and only in RAM so far.'), s.focus, { state: s.state });
    }

    // 2. The log.
    const changed = [...this.images().values()].filter((p) => !before.has(p.id) || !same(before.get(p.id), p));
    changed.forEach((image, i) => {
      this.append({ kind: 'page', id: image.id, image, label: key });
      const what = image.id === 0 ? `Page 0 changed too, because it says which page is the root` : `${before.has(image.id) ? 'Changed' : 'New'} page ${image.id}`;
      this.step(`${what}: a full copy goes to the end of the log (${i + 1} of ${changed.length}).`, { entry: this.wal.length - 1, page: image.id || undefined }, { quick: 1500 });
    });
    this.append({ kind: 'commit', label: key });
    const size = this.wal.slice(-changed.length - 1).reduce((n, e) => n + e.length, 0);
    this.answer('OK');
    this.step(`The commit mark ✓ completes the change. ocky waits until these ${size} bytes are safely on disk, and only then answers OK. The database file has not been touched.`, { entry: this.wal.length - 1, commit: true, page: changed.findLast((p) => p.type === 'leaf')?.id }, { committed: changed.map((p) => p.id) });

    if (this.auto !== false && this.copies >= LIMIT) this.copyToFile(`The log now holds ${this.copies} page copies, and the limit here is ${LIMIT}. So ocky starts a checkpoint by itself.`);
    return this.steps;
  }

  // Many puts with one quick step each.
  putMany(records) {
    const all = [];
    for (const [key, value] of records) {
      const steps = this.put(key, value);
      const i = steps.findIndex((s) => s.committed);
      const ids = steps[i].committed;
      all.push({ ...steps[i], quick: 900, text: `set ${key} ${value}: ${ids.length === 1 ? 'page' : 'pages'} ${list(ids)} changed, so ${plural(ids.length, 'page copy', 'page copies')} and a commit mark went into the log.` });
      if (i < steps.length - 1) all.push({ ...steps.at(-1), quick: 2400 });
    }
    return all;
  }

  checkpoint() {
    this.steps = [];
    if (!this.wal.length) this.step('The log is empty, so there is nothing to copy. The file already has everything.');
    else this.copyToFile('A checkpoint starts: the newest copy of each page goes from the log into the database file.');
    return this.steps;
  }

  // 3. Log -> file. Also the repair after a crash.
  copyToFile(why) {
    const pages = newest(this.wal);
    const copies = this.copies;
    this.step(why);
    for (const [id, image] of pages) {
      const isNew = !this.file.has(id);
      this.file = new Map(this.file).set(id, image);
      if (this.torn === id) this.torn = null;
      this.step(`Page ${id} is written to the database file${isNew ? ', which grows by one page' : ', over the old version'}.`, { writing: id }, { quick: 1300 });
    }
    this.wal = [];
    this.step(`${copies > pages.size ? `${copies} copies in the log became only ${plural(pages.size, 'page write')}, because just the newest copy of each page counts. ` : ''}The file is safely on disk, so the log is not needed any more. It starts again from empty.`);
  }

  // The power goes out at the moment shown by step.
  crash(step) {
    this.steps = [];
    this.tree = null;
    this.file = step.db.file;
    this.wal = step.db.wal;
    this.torn = step.focus.writing ?? step.db.torn;
    this.console = step.db.console;
    const open = this.console.at(-1);
    if (open?.line && open.answer === undefined) this.answer('no answer');
    this.console = [...this.console, { note: 'power cut, ocky starts again' }];

    const damaged = this.torn === null ? '' : ` Page ${this.torn} was being written at that moment, so it may be damaged.`;
    this.step(`Power cut! Everything in RAM is gone, and with it the tree above. The log and the database file are still on disk.${damaged}`);

    const end = this.wal.findLastIndex((e) => e.kind === 'commit') + 1;
    const lost = this.wal.length - end;
    if (lost) {
      this.step(`ocky starts and reads the log first. The last ${plural(lost, 'entry has', 'entries have')} no commit mark after ${lost === 1 ? 'it' : 'them'}, so that change was never finished, and never answered with OK.`, { from: end });
      this.wal = this.wal.slice(0, end);
      this.step(`The unfinished part is cut off. Half a change is never used.`);
    }
    if (this.wal.length) this.copyToFile(`${lost ? 'Everything left' : 'ocky starts and reads the log first. Everything'} in the log is complete, so it is safe to copy into the database file.`);
    else if (!lost) this.step('ocky starts and reads the log first. It is empty, so the database file is already complete.');

    this.tree = this.load();
    this.step(`ocky reads page 0 to find the root, and the tree is back with ${plural(this.records().length, 'record')}. Every change that was answered with OK is there.`);
    return this.steps;
  }

  // Build the tree in RAM from the file alone.
  load() {
    const tree = new Tree(this.pageSize);
    tree.root = this.file.get(0).root;
    tree.pages = new Map([...this.file].filter(([id]) => id).map(([id, p]) => [id, copy(p)]));
    tree.nextId = Math.max(...tree.pages.keys()) + 1;
    return tree;
  }
}

