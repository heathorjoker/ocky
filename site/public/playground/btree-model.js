// The rules behind the brick 5 playground, with no drawing code.
//
// Two small models of ocky, fed with the same commands:
//   LogStore: ocky today, an append-only log plus a map in RAM
//   Tree:     where brick 5 is heading, a B+ tree of slotted pages
//
// put() and get() return a list of steps. Each step has a sentence and a
// full snapshot, so the page can play them forwards and backwards.

export const NODE_HEADER = 8; // type(1) + reserved(3) + link(4)
export const PAGE_HEADER = 4; // numSlots(2) + freeEnd(2)
export const SLOT = 4; // offset(2) + length(2)
export const CHECKSUM = 4; // CRC32-C at the end of every page
export const OVERHEAD = NODE_HEADER + PAGE_HEADER + CHECKSUM;

const enc = new TextEncoder();
export const bytes = (s) => enc.encode(s);
const size = (s) => bytes(s).length;

// Keys compare as raw bytes, like in Go: "10" < "9" and "Bob" < "alice".
export function compare(a, b) {
  const x = bytes(a);
  const y = bytes(b);
  for (let i = 0; i < Math.min(x.length, y.length); i++) {
    if (x[i] !== y[i]) return x[i] - y[i];
  }
  return x.length - y.length;
}

const CRC_TABLE = Array.from({ length: 256 }, (_, n) => {
  for (let k = 0; k < 8; k++) n = n & 1 ? (n >>> 1) ^ 0x82f63b78 : n >>> 1;
  return n >>> 0;
});
export function crc32c(buf) {
  let c = 0xffffffff;
  for (const b of buf) c = CRC_TABLE[(c ^ b) & 255] ^ (c >>> 8);
  return (c ^ 0xffffffff) >>> 0;
}

const recordLength = (e, leaf) => 2 + size(e.key) + (leaf ? size(e.value) : 4);
const plural = (n, word) => `${n} ${word}${n === 1 ? '' : 's'}`;

export class Tree {
  constructor(pageSize) {
    this.pageSize = pageSize;
    this.end = pageSize - NODE_HEADER - CHECKSUM; // length of the slotted page
    this.pages = new Map();
    this.nextId = 1; // page 0 is the file header
    this.root = this.alloc('leaf').id;
    this.steps = [];
    this.split = null; // set between a split and telling the parent
  }

  alloc(type) {
    // Offsets are counted inside the slotted page, as page.go does.
    const page = { id: this.nextId++, type, link: 0, freeEnd: this.end, slots: [] };
    this.pages.set(page.id, page);
    return page;
  }

  get capacity() {
    return this.end - PAGE_HEADER;
  }

  // A split always works if no entry needs more than half a page.
  check(key, value) {
    const largest = Math.floor(this.capacity / 2);
    const need = SLOT + Math.max(2 + size(key) + size(value), 2 + size(key) + 4);
    if (need <= largest) return null;
    return `Too big for a ${this.pageSize}-byte page: the record and its slot need ${need} bytes, and the playground allows ${largest} so that at least two fit. Use shorter text or a bigger page.`;
  }

  used(page) {
    return page.slots.reduce((n, s) => n + SLOT + s.len, 0);
  }
  free(page) {
    return this.capacity - this.used(page);
  }
  gap(page) {
    return page.freeEnd - PAGE_HEADER - page.slots.length * SLOT;
  }

  // InsertAt: later slots shift right, the bytes go just before the last record.
  insertAt(page, i, entry) {
    const len = recordLength(entry, page.type === 'leaf');
    if (this.gap(page) < len + SLOT) this.rebuild(page, page.slots); // compact
    page.freeEnd -= len;
    page.slots.splice(i, 0, { ...entry, off: page.freeEnd, len });
  }

  rebuild(page, entries) {
    page.slots = [];
    page.freeEnd = this.end;
    for (const { key, value, child } of entries) {
      const entry = page.type === 'leaf' ? { key, value } : { key, child };
      page.freeEnd -= recordLength(entry, page.type === 'leaf');
      page.slots.push({ ...entry, off: page.freeEnd, len: recordLength(entry, page.type === 'leaf') });
    }
  }

  step(text, focus = {}) {
    this.steps.push({ text, focus, state: this.snapshot() });
  }

  snapshot() {
    return structuredClone({
      pageSize: this.pageSize,
      root: this.root,
      pages: [...this.pages.values()],
      split: this.split,
      nextId: this.nextId,
    });
  }

  // Binary search: the first slot whose key is >= key, and what it looked at.
  search(page, key) {
    let lo = 0;
    let hi = page.slots.length;
    const probes = [];
    while (lo < hi) {
      const mid = (lo + hi) >> 1;
      probes.push(page.slots[mid].key);
      if (compare(page.slots[mid].key, key) < 0) lo = mid + 1;
      else hi = mid;
    }
    return { at: lo, found: lo < page.slots.length && page.slots[lo].key === key, probes };
  }

  // Walk from the root to the leaf for key, one page read per level.
  descend(key) {
    const path = [];
    let page = this.pages.get(this.root);
    while (page.type === 'inner') {
      const { at, found } = this.search(page, key);
      const i = found ? at : at - 1; // the last separator <= key, -1 = leftmost child
      const child = i < 0 ? page.link : page.slots[i].child;
      const low = i < 0 ? null : page.slots[i].key;
      const high = page.slots[i + 1]?.key;
      const why =
        low === null
          ? `${key} is below ${high}`
          : high === undefined
            ? `${key} is ${found ? 'equal to' : 'at or above'} ${low}`
            : `${key} is at or above ${low} and below ${high}`;
      path.push({ page, i });
      this.step(`Read ${path.length}: page ${page.id}${page.id === this.root ? ', the root' : ''}. ${why}, so go to page ${child}.`, {
        page: page.id, token: key, edge: [page.id, child], read: path.length,
      });
      page = this.pages.get(child);
    }
    return { leaf: page, path };
  }

  get(key) {
    this.steps = [];
    const { leaf, path } = this.descend(key);
    const { at, found, probes } = this.search(leaf, key);
    const reads = path.length + 1;
    const looked = probes.length ? `Binary search compares with ${probes.join(', then ')}.` : 'It is empty.';
    this.step(`Read ${reads}: page ${leaf.id}, a leaf. ${looked}`, { page: leaf.id, token: key, probes, read: reads });
    this.step(
      found
        ? `Found ${key} = ${leaf.slots[at].value}, with ${plural(reads, 'page read')} out of ${plural(this.pages.size, 'page')}.`
        : `${key} is not there. It could only be in page ${leaf.id}, so ${plural(reads, 'page read')} ${reads === 1 ? 'is' : 'are'} enough to be sure.`,
      { page: leaf.id, record: found ? key : undefined, miss: !found, read: reads },
    );
    return this.steps;
  }

  put(key, value) {
    this.steps = [];
    const { leaf, path } = this.descend(key);
    const reads = path.length + 1;
    const entry = { key, value };
    const len = recordLength(entry, true);
    const { at, found } = this.search(leaf, key);
    if (found) {
      const old = leaf.slots[at];
      this.step(`Read ${reads}: page ${leaf.id}, a leaf. It already has ${key} = ${old.value}, so this replaces it.`, { page: leaf.id, record: key, token: key, read: reads });
      leaf.slots.splice(at, 1);
    }
    const need = len + SLOT;
    const free = this.free(leaf);
    if (need <= free) {
      if (!found) {
        this.step(`Read ${reads}: page ${leaf.id}, a leaf. The record needs ${need} bytes with its slot and ${free} are free, so it fits.`, { page: leaf.id, token: key, read: reads });
      }
      const shifted = leaf.slots.length - at;
      this.insertAt(leaf, at, entry);
      const move = shifted && !found ? ` ${plural(shifted, 'later slot')} moved over to keep the keys sorted.` : '';
      this.step(`${key} goes into slot ${at} of page ${leaf.id}, and its bytes go at the end of the free space.${move} Only this page is written.`, { page: leaf.id, record: key });
      return this.steps;
    }
    this.step(`${found ? '' : `Read ${reads}: page ${leaf.id}, a leaf. `}The ${found ? 'new ' : ''}record needs ${need} bytes with its slot, but only ${free} are free. The page is full, so it must split.`, {
      page: leaf.id, token: key, full: true, read: reads,
    });
    const all = leaf.slots.slice();
    all.splice(at, 0, { ...entry, len });
    const cut = this.cutLeaf(all);
    const right = this.alloc('leaf');
    right.link = leaf.link;
    leaf.link = right.id;
    this.rebuild(leaf, all.slice(0, cut));
    this.rebuild(right, all.slice(cut));
    const up = all[cut].key;
    this.split = { left: leaf.id, right: right.id };
    this.step(`Page ${leaf.id} splits. The upper half moves to a new page ${right.id} beside it, and ${key} goes where it belongs.`, { page: compare(key, up) < 0 ? leaf.id : right.id, record: key, also: [leaf.id, right.id] });
    this.addToParent(path, leaf, right, up, 'copied');
    return this.steps;
  }

  // Where to cut so that both halves are as even in bytes as possible.
  cutLeaf(entries) {
    const sizes = entries.map((e) => e.len + SLOT);
    const total = sizes.reduce((a, b) => a + b, 0);
    let best = 1;
    let bestMax = Infinity;
    let left = 0;
    for (let i = 1; i < entries.length; i++) {
      left += sizes[i - 1];
      const max = Math.max(left, total - left);
      if (max < bestMax) [best, bestMax] = [i, max];
    }
    return best;
  }

  addToParent(path, left, right, key, how) {
    const because = how === 'copied'
      ? `${key} is copied up: the leaf keeps the real record, and the copy is a signpost`
      : `${key} moves up: it was only a signpost, so one copy is enough`;
    if (!path.length) {
      const root = this.alloc('inner');
      root.link = left.id;
      this.insertAt(root, 0, { key, child: right.id });
      this.root = root.id;
      this.split = null;
      this.step(`There is no page above, so page ${root.id} becomes the new root. ${because}. Every leaf is now one level deeper, together.`, { page: root.id, separator: key });
      return;
    }
    const { page, i } = path.pop();
    const entry = { key, child: right.id };
    const len = recordLength(entry, false);
    const at = i + 1;
    if (len + SLOT <= this.free(page)) {
      this.insertAt(page, at, entry);
      this.split = null;
      this.step(`Page ${page.id} gets the signpost ${key}, pointing to page ${right.id}. ${because}.`, { page: page.id, separator: key });
      return;
    }
    const all = page.slots.slice();
    all.splice(at, 0, { ...entry, len });
    this.step(`Page ${page.id} should get the signpost ${key}, but it is full too. So it splits as well.`, { page: page.id, full: true });
    const mid = this.cutInner(all);
    const sibling = this.alloc('inner');
    sibling.link = all[mid].child;
    this.rebuild(page, all.slice(0, mid));
    this.rebuild(sibling, all.slice(mid + 1));
    this.split = { left: page.id, right: sibling.id, floating: all[mid].key };
    this.step(`Page ${page.id} splits into pages ${page.id} and ${sibling.id}. The middle signpost, ${all[mid].key}, belongs to neither half: it goes up.`, { page: page.id, separator: all[mid].key, also: [page.id, sibling.id] });
    this.addToParent(path, page, sibling, all[mid].key, 'moved');
  }

  cutInner(entries) {
    const sizes = entries.map((e) => e.len + SLOT);
    const total = sizes.reduce((a, b) => a + b, 0);
    let best = 1;
    let bestMax = Infinity;
    let left = sizes[0];
    for (let i = 1; i < entries.length - 1; i++) {
      const max = Math.max(left, total - left - sizes[i]);
      if (max < bestMax) [best, bestMax] = [i, max];
      left += sizes[i];
    }
    return best;
  }
}

// The exact bytes of one page. Each byte knows which part it belongs to.
export function encodePage(page, pageSize) {
  const buf = new Uint8Array(pageSize);
  const view = new DataView(buf.buffer);
  const part = new Array(pageSize).fill(null).map(() => ({ kind: 'free' }));
  const mark = (from, n, info) => {
    for (let i = from; i < from + n; i++) part[i] = info;
  };
  buf[0] = page.type === 'leaf' ? 1 : 2;
  view.setUint32(4, page.link);
  mark(0, 1, { kind: 'node', name: page.type === 'leaf' ? 'type: 1 = leaf' : 'type: 2 = inner' });
  mark(1, 3, { kind: 'node', name: 'reserved' });
  mark(4, 4, { kind: 'node', name: page.type === 'leaf' ? (page.link ? `link: next leaf is page ${page.link}` : 'link: no next leaf') : `link: leftmost child is page ${page.link}` });
  const base = NODE_HEADER;
  view.setUint16(base, page.slots.length);
  view.setUint16(base + 2, page.freeEnd);
  mark(base, 2, { kind: 'head', name: `number of slots: ${page.slots.length}` });
  mark(base + 2, 2, { kind: 'head', name: `records start at offset ${page.freeEnd}` });
  page.slots.forEach((s, i) => {
    const at = base + PAGE_HEADER + i * SLOT;
    view.setUint16(at, s.off);
    view.setUint16(at + 2, s.len);
    mark(at, SLOT, { kind: 'slot', key: s.key, name: `slot ${i}: ${s.key} is at offset ${s.off}, ${s.len} bytes` });
    let p = base + s.off;
    const key = bytes(s.key);
    view.setUint16(p, key.length);
    mark(p, 2, { kind: 'len', key: s.key, name: `key length: ${key.length}` });
    buf.set(key, p + 2);
    mark(p + 2, key.length, { kind: 'key', key: s.key, text: true, name: `key: ${s.key}` });
    p += 2 + key.length;
    if (page.type === 'leaf') {
      buf.set(bytes(s.value), p);
      mark(p, size(s.value), { kind: 'value', key: s.key, text: true, name: `value: ${s.value}` });
    } else {
      view.setUint32(p, s.child);
      mark(p, 4, { kind: 'value', key: s.key, name: `child: page ${s.child}` });
    }
  });
  view.setUint32(pageSize - CHECKSUM, crc32c(buf.subarray(0, pageSize - CHECKSUM)));
  mark(pageSize - CHECKSUM, CHECKSUM, { kind: 'crc', name: 'checksum of the page' });
  return { buf, part };
}

// ocky today: every change goes to the end of the log, then into the map.
export class LogStore {
  constructor() {
    this.log = [];
    this.map = new Map();
    this.size = 8; // "OCKY" + version
    this.steps = [];
  }

  step(text, focus = {}) {
    this.steps.push({ text, focus, state: { log: this.log.slice(), map: [...this.map], size: this.size } });
  }

  put(key, value) {
    this.steps = [];
    const length = 4 + 1 + 4 + 4 + size(key) + size(value);
    const old = this.map.get(key);
    this.log.push({ offset: this.size, length, key, value });
    this.size += length;
    this.step(`The change is added to the end of the log file (${length} bytes), and ocky waits until the disk has it. Nothing earlier in the file is touched.`, { log: this.log.length - 1 });
    this.map.set(key, value);
    this.step(
      old === undefined
        ? `Then ${key} goes into the map in RAM, and the shell prints OK.`
        : `Then the map in RAM changes ${key} from ${old} to ${value}. The old line stays in the log.`,
      { map: key },
    );
    return this.steps;
  }

  get(key) {
    this.steps = [];
    const value = this.map.get(key);
    this.step(
      value === undefined
        ? `${key} is not in the map, so it doesn't exist. The disk is never read.`
        : `The map in RAM answers directly: ${key} = ${value}. The disk is never read, but every key has to fit in RAM.`,
      { map: value === undefined ? undefined : key, miss: value === undefined },
    );
    return this.steps;
  }
}
