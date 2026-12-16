// The rules behind the brick 4 playground, with no drawing code.
//
// SlottedPage follows page/page.go method by method and works on real bytes.
// PageFile follows pager/pager.go: page 0 is the file header, new pages are
// added at the end, and every page ends with a CRC32-C.
//
// insert(), remove(), compact() and read() return a list of steps. Each step
// has a sentence and a full snapshot, so they can be played both ways.
import { bytes, crc32c } from './btree-model.js';

export const HEADER = 4; // numSlots(2) + freeEnd(2)
export const SLOT = 4; // offset(2) + length(2)
export const CHECKSUM = 4;

const plural = (n, word) => `${n} ${word}${n === 1 ? '' : 's'}`;

export class SlottedPage {
  constructor(usable) {
    this.buf = new Uint8Array(usable); // like Allocate: all zeros
    this.view = new DataView(this.buf.buffer);
    this.ids = []; // which record each slot holds, only for the animation
  }
  init() {
    this.buf.fill(0);
    this.freeEnd = this.buf.length;
  }
  get numSlots() { return this.view.getUint16(0); }
  set numSlots(n) { this.view.setUint16(0, n); }
  get freeEnd() { return this.view.getUint16(2); }
  set freeEnd(n) { this.view.setUint16(2, n); }

  slot(i) {
    const at = HEADER + i * SLOT;
    return { off: this.view.getUint16(at), len: this.view.getUint16(at + 2) };
  }
  setSlot(i, off, len) {
    const at = HEADER + i * SLOT;
    this.view.setUint16(at, off);
    this.view.setUint16(at + 2, len);
  }
  isEmpty(i) {
    const { off, len } = this.slot(i);
    return off === 0 && len === 0;
  }
  slots() {
    return Array.from({ length: this.numSlots }, (_, i) => this.slot(i));
  }
  gap() {
    return this.freeEnd - (HEADER + this.numSlots * SLOT);
  }
  holes() {
    return this.buf.length - this.freeEnd - this.slots().reduce((n, s) => n + s.len, 0);
  }
  freeSpace() {
    return this.gap() + this.holes();
  }
  // The first empty slot, or the next new one.
  nextSlot() {
    for (let i = 0; i < this.numSlots; i++) if (this.isEmpty(i)) return { slot: i, reuse: true };
    return { slot: this.numSlots, reuse: false };
  }
  need(rec) {
    return rec.length + (this.nextSlot().reuse ? 0 : SLOT);
  }

  // Insert in two halves, so each can be shown.
  copyRecord(rec) {
    const off = this.freeEnd - rec.length;
    this.buf.set(rec, off);
    return off;
  }
  addSlot(off, len, id) {
    const { slot, reuse } = this.nextSlot();
    this.freeEnd = off;
    if (!reuse) this.numSlots = slot + 1;
    this.setSlot(slot, off, len);
    this.ids[slot] = id;
    return slot;
  }
  delete(i) {
    this.setSlot(i, 0, 0);
    this.ids[i] = null;
  }
  compact() {
    const tmp = new Uint8Array(this.buf.length);
    let off = this.buf.length;
    for (let i = 0; i < this.numSlots; i++) {
      if (this.isEmpty(i)) continue;
      const s = this.slot(i);
      off -= s.len;
      tmp.set(this.buf.subarray(s.off, s.off + s.len), off);
      this.setSlot(i, off, s.len);
    }
    this.buf.fill(0, HEADER + this.numSlots * SLOT, off);
    this.buf.set(tmp.subarray(off), off);
    this.freeEnd = off;
  }
}

export class PageFile {
  constructor(pageSize) {
    this.pageSize = pageSize;
    this.usable = pageSize - CHECKSUM;
    this.pages = []; // data pages; pages[0] is page 1
    this.steps = [];
    this.nextId = 1;
    this.changed = null; // page changed in RAM but not written yet
    this.allocate();
    this.pages[0].init();
  }

  allocate() {
    this.pages.push(new SlottedPage(this.usable));
    return this.pages.length;
  }
  page(id) {
    return this.pages[id - 1];
  }
  get size() {
    return (this.pages.length + 1) * this.pageSize;
  }
  get largest() {
    return this.usable - HEADER - SLOT;
  }

  check(text) {
    const n = bytes(text).length;
    if (n <= this.largest) return null;
    return `That record is ${n} bytes. A record is never split across pages, and an empty ${this.pageSize}-byte page has room for ${this.largest} at most. Use a shorter record or a bigger page.`;
  }

  step(text, focus = {}) {
    this.steps.push({
      text,
      focus,
      state: {
        pageSize: this.pageSize,
        size: this.size,
        changed: this.changed,
        pages: this.pages.map((p) => ({ buf: p.buf.slice(), ids: p.ids.slice() })),
      },
    });
  }

  write(id, slot) {
    this.changed = null;
    this.step(
      `WritePage adds a fresh checksum and overwrites page ${id} in the file: bytes ${id * this.pageSize} to ${(id + 1) * this.pageSize - 1}. No other page is touched, and the file stays ${this.size} bytes.`,
      { page: id, slot, part: 'crc' },
    );
  }

  insert(text) {
    this.steps = [];
    const rec = bytes(text);
    const full = [];
    let id = 0;
    for (let i = 1; i <= this.pages.length && !id; i++) {
      if (this.page(i).need(rec) <= this.page(i).freeSpace()) id = i;
      else full.push(i);
    }
    if (full.length) {
      const last = full.at(-1);
      const p = this.page(last);
      const reuse = p.nextSlot().reuse;
      const which = full.length === 1 ? `Page ${last}` : `Pages ${full[0]} to ${last}`;
      this.step(
        full.length === 1
          ? `The record needs ${p.need(rec)} bytes in page ${last}${reuse ? '' : ', counting its slot'}, but only ${p.freeSpace()} ${p.freeSpace() === 1 ? 'is' : 'are'} free. Insert answers “page full” and changes nothing.`
          : `${which} have no room for it. Each one answers “page full” and changes nothing.`,
        { page: last, full: true },
      );
    }
    if (!id) {
      const before = this.size;
      id = this.allocate();
      this.step(`Allocate adds page ${id} at the end of the file, filled with zeros. The file grows from ${before} to ${this.size} bytes. This is the only way it ever grows.`, { page: id, added: true });
      this.page(id).init();
      this.changed = id;
      this.step(`Init turns the zeros into an empty slotted page: 0 slots, and records will start from the end, at offset ${this.usable}.`, { page: id, part: 'head' });
    }
    const p = this.page(id);
    const { reuse, slot: next } = p.nextSlot();
    const need = p.need(rec);
    const room = reuse
      ? `The record needs ${need} bytes, because empty slot ${next} can be used again`
      : `The record needs ${need} bytes: ${rec.length} for the record and ${SLOT} for a new slot`;
    if (need > p.gap()) {
      this.step(`${room}. Page ${id} has ${p.freeSpace()} free, but only ${p.gap()} of them in the gap. The rest are holes left by deletes.`, { page: id, part: 'hole' });
      this.changed = id;
      p.compact();
      this.step(`So the page is compacted first. The live records slide together at the end and the holes join the gap. Slot numbers stay the same; only the offsets inside them change.`, { page: id, part: 'slot' });
    } else {
      this.step(`${room}. Page ${id} has ${p.gap()} bytes in its gap, so it fits.`, { page: id, part: 'free' });
    }
    this.changed = id;
    const key = this.nextId++;
    const off = p.copyRecord(rec);
    this.step(`The record is copied to the right end of the gap, at offset ${off}. Records grow towards the left.`, { page: id, pending: { id: key, off, len: rec.length } });
    const slot = p.addSlot(off, rec.length, key);
    this.step(
      `${reuse ? `Slot ${slot} is used again` : `Slot ${slot} is added; slots grow towards the right`}. It stores the record’s offset, ${off}, and its length, ${rec.length}. The record’s address is now (page ${id}, slot ${slot}).`,
      { page: id, slot, part: 'head' },
    );
    this.write(id, slot);
    return this.steps;
  }

  remove(id, i) {
    this.steps = [];
    const p = this.page(id);
    const { off, len } = p.slot(i);
    this.step(`Delete (page ${id}, slot ${i}). Slot ${i} points at offset ${off}, ${plural(len, 'byte')} long.`, { page: id, slot: i });
    this.changed = id;
    p.delete(i);
    this.step(`Slot ${i} becomes (0, 0), which means empty. Nothing else moves: the old bytes stay behind as a hole, and the other slots keep their numbers.`, { page: id, emptied: i, part: 'hole' });
    this.write(id);
    return this.steps;
  }

  compact(id) {
    this.steps = [];
    const p = this.page(id);
    const holes = p.holes();
    if (!holes) {
      this.step(`Page ${id} has no holes, so there is nothing to tidy up.`, { page: id });
      return this.steps;
    }
    this.step(`Page ${id} has ${plural(holes, 'byte')} of holes. ocky only tidies them up when an insert needs the space.`, { page: id, part: 'hole' });
    this.changed = id;
    p.compact();
    this.step(`The live records slide together at the end, so the gap is now ${p.gap()} bytes. The slots keep their numbers and get new offsets.`, { page: id, part: 'slot' });
    this.write(id);
    return this.steps;
  }

  read(id, i) {
    this.steps = [];
    const p = this.page(id);
    const { off, len } = p.slot(i);
    this.step(`Read (page ${id}, slot ${i}). Page ${id} starts at byte ${id} × ${this.pageSize} = ${id * this.pageSize} of the file, so ocky jumps straight there and checks the checksum.`, { page: id, part: 'crc' });
    this.step(`Slot ${i} is always at offset ${HEADER} + ${i} × ${SLOT} = ${HEADER + i * SLOT}. It says: offset ${off}, length ${len}.`, { page: id, onlySlot: i });
    this.step(`Those ${plural(len, 'byte')} are the record: ${new TextDecoder().decode(p.buf.subarray(off, off + len))}. No other record was looked at.`, { page: id, slot: i });
    return this.steps;
  }
}

// What every byte of page `id` means, for drawing.
export function describe(state, id, pending) {
  const buf = new Uint8Array(state.pageSize);
  const view = new DataView(buf.buffer);
  const end = state.pageSize - CHECKSUM;
  const part = Array.from({ length: state.pageSize }, () => ({ kind: 'free', name: 'free' }));
  const mark = (from, n, info) => {
    for (let i = 0; i < n; i++) part[from + i] = { ...info, i };
  };
  const slots = [];
  let gap = 0;
  let holes = 0;
  if (id === 0) {
    buf.set(bytes('OCKYPAGE'));
    view.setUint32(8, 1);
    view.setUint32(12, state.pageSize);
    mark(0, 8, { kind: 'key', text: true, name: 'OCKYPAGE: says this is an ocky page file' });
    mark(8, 4, { kind: 'head', name: 'file format version: 1' });
    mark(12, 4, { kind: 'slot', name: `page size: ${state.pageSize}` });
    for (let i = 16; i < end; i++) part[i] = { kind: 'free', name: 'zeros, kept for later' };
  } else {
    const page = state.pages[id - 1];
    buf.set(page.buf);
    const p = new SlottedPage(end);
    p.buf.set(page.buf);
    if (p.freeEnd) {
      gap = p.gap();
      holes = p.holes();
      mark(0, 2, { kind: 'head', name: `number of slots: ${p.numSlots}` });
      mark(2, 2, { kind: 'head', name: `freeEnd: records start at offset ${p.freeEnd}` });
      for (let i = p.freeEnd; i < end; i++) part[i] = { kind: 'hole', text: true, name: 'hole: bytes of a deleted record' };
      p.slots().forEach(({ off, len }, i) => {
        const empty = p.isEmpty(i);
        slots.push({ i, off, len, empty, text: new TextDecoder().decode(p.buf.subarray(off, off + len)) });
        mark(HEADER + i * SLOT, SLOT, { kind: empty ? 'empty' : 'slot', slot: i, id: `s${i}`, name: empty ? `slot ${i}: empty` : `slot ${i}: offset ${off}, length ${len}` });
        if (!empty) mark(off, len, { kind: i % 2 ? 'value' : 'key', text: true, record: i, id: `r${page.ids[i]}`, name: `record of slot ${i}` });
      });
      if (pending) mark(pending.off, pending.len, { kind: 'value', text: true, pending: true, id: `r${pending.id}`, name: 'the new record, with no slot yet' });
    } else {
      for (let i = 0; i < end; i++) part[i] = { kind: 'free', name: 'zero: the page is not set up yet', zero: true };
    }
  }
  const stale = state.changed === id;
  view.setUint32(end, crc32c(buf.subarray(0, end)));
  mark(end, CHECKSUM, { kind: 'crc', stale, name: stale ? 'checksum: added when the page is written' : 'checksum of the page' });
  return { buf, part, slots, gap, holes };
}
