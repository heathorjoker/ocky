// The rules behind the brick 4 pager demo (steps 1 to 4), no drawing.
//
//   step 1-2  a file is an array of pages; page N starts at byte N × size
//   step 3    page 0 is the header: "OCKYPAGE", version 1, the page size
//   step 4    the last 4 bytes of every page are a CRC32-C of the rest, and
//             a partial last page left by a crash is cut off on open
//
// Same layout as pager/pager.go, with tiny pages so every byte fits.
import { crc32c } from './btree-model.js';

const enc = new TextEncoder();
const dec = new TextDecoder();
export const MAGIC = 'OCKYPAGE';

export function features(step) {
  return { allocate: step >= 2, header: step >= 3, crc: step >= 4 };
}

export class PagerLab {
  constructor(step, size = 64) {
    this.f = features(step);
    this.size = size;
    this.bytes = [];
    this.damaged = new Set();
    this.open = true;
    this.steps = [];
    if (this.f.header) this.bytes.push(...this.seal(this.headerBytes()));
    // a few pages to start with
    const first = this.f.header ? 1 : 0;
    for (let i = 0; i < 3; i++) this.bytes.push(...this.seal([]));
    this.put(first, 'hello');
    this.put(first + 1, 'pages are all the same size');
  }

  get usable() {
    return this.size - (this.f.crc ? 4 : 0);
  }
  get count() {
    return Math.floor(this.bytes.length / this.size);
  }
  get first() {
    return this.f.header ? 1 : 0;
  }

  headerBytes() {
    return [...enc.encode(MAGIC), ...u32(1), ...u32(this.size)];
  }
  seal(data) {
    const page = new Array(this.usable).fill(0);
    data.slice(0, this.usable).forEach((b, i) => { page[i] = b; });
    return this.f.crc ? [...page, ...u32(crc32c(page))] : page;
  }
  put(id, text) {
    this.bytes.splice(id * this.size, this.size, ...this.seal([...enc.encode(text)]));
  }
  pageOk(id) {
    if (!this.f.crc) return true;
    const p = this.bytes.slice(id * this.size, (id + 1) * this.size);
    return p.length === this.size && crc32c(p.slice(0, this.usable)) === readU32(p, this.usable);
  }

  // What every byte is, for colours and hover text.
  parts() {
    return this.bytes.map((b, i) => {
      const id = Math.floor(i / this.size), at = i % this.size;
      const partial = (id + 1) * this.size > this.bytes.length;
      let kind = b ? 'data' : 'zero', name = b ? 'data' : 'zero';
      if (this.f.crc && at >= this.usable) [kind, name] = ['crc', `checksum of page ${id}${this.pageOk(id) ? '' : ' (does NOT match)'}`];
      else if (this.f.header && id === 0) {
        if (at < 8) [kind, name] = ['magic', 'magic "OCKYPAGE"'];
        else if (at < 12) [kind, name] = ['version', `version = ${readU32(this.bytes, 8)}`];
        else if (at < 16) [kind, name] = ['psize', `page size = ${readU32(this.bytes, 12)}`];
        else [kind, name] = ['zero', 'reserved for later (zeros)'];
      }
      return { kind, name: `page ${id}, byte ${at}: ${name}${partial ? ' (part of an unfinished page)' : ''}`, id, partial };
    });
  }

  snap(text, focus = {}) {
    this.steps.push({ text, focus, state: { bytes: [...this.bytes], damaged: [...this.damaged], open: this.open, size: this.size } });
  }
  begin() {
    this.steps = [];
  }

  check(id) {
    if (!this.open) return 'The file is not open. Press Open the file.';
    if (!Number.isInteger(id) || id < 0) return 'Choose a page number.';
    if (id >= this.count) return `There is no page ${id}: the file has ${this.count} pages (0 to ${this.count - 1}).${this.f.allocate ? ' Add a page first.' : ''}`;
    return '';
  }

  write(id, text) {
    this.begin();
    if (this.f.header && id === 0) {
      this.snap('Page 0 belongs to the pager. WritePage(0) is refused (ErrHeaderPage), so no caller can overwrite the header by mistake.', { page: 0, refuse: true });
      return this.steps;
    }
    const from = id * this.size;
    const data = [...enc.encode(text)];
    const cut = data.length > this.usable;
    this.snap(`WritePage(${id}) always writes a whole page: ${this.usable} bytes${cut ? ` (your text is cut to fit)` : ', padded with zeros'}. It goes to byte ${id} × ${this.size} = ${from}, and no other byte of the file is touched.`, { page: id, from, to: from + this.size, pending: true });
    this.put(id, text);
    for (const d of [...this.damaged]) if (d >= from && d < from + this.size) this.damaged.delete(d);
    this.snap(`Page ${id} is written in place.${this.f.crc ? ' The pager added the checksum in its last 4 bytes; the caller never sees them.' : ''}`, { page: id, from, to: from + this.size });
    return this.steps;
  }

  read(id) {
    this.begin();
    const from = id * this.size;
    this.snap(`ReadPage(${id}) reads ${this.size} bytes starting at byte ${id} × ${this.size} = ${from}. ocky jumps straight there, without reading pages 0 to ${Math.max(0, id - 1)}.`, { page: id, from, to: from + this.size });
    const raw = this.bytes.slice(from, from + this.size);
    if (this.f.crc && !this.pageOk(id)) {
      this.snap(`The checksum in the last 4 bytes does not match the other ${this.usable}: page ${id} is damaged (ErrChecksum). The other pages still read fine; the damage stays inside this one page. A checksum finds damage, but cannot repair it.`, { page: id, from, to: from + this.size, bad: true });
      return this.steps;
    }
    const usable = raw.slice(0, this.usable);
    const end = usable.indexOf(0);
    const text = dec.decode(new Uint8Array(usable.slice(0, end < 0 ? usable.length : end)));
    const hdr = this.f.header && id === 0;
    this.snap(hdr ? `It is the header page: "${String.fromCharCode(...raw.slice(0, 8))}", version ${readU32(raw, 8)}, page size ${readU32(raw, 12)}.` : `Page ${id} holds ${text ? `"${text}"` : 'only zeros'}.${this.f.crc ? ' Its checksum matches.' : ''}`, { page: id, from, to: from + this.size, found: true });
    return this.steps;
  }

  allocate() {
    this.begin();
    const id = this.count;
    this.bytes.push(...this.seal([]));
    this.snap(`Allocate() adds page ${id} at the end: ${this.size} more bytes${this.f.crc ? ', all zeros except the checksum, so the new page is readable at once' : ' of zeros'}. Only Allocate ever makes the file longer.`, { page: id, from: id * this.size, to: this.bytes.length, added: true });
    return this.steps;
  }

  flip(at) {
    this.begin();
    const was = this.bytes[at];
    const now = (was >= 65 && was <= 90) || (was >= 97 && was <= 122) ? was ^ 0x20 : (was + 1) & 255;
    this.bytes[at] = now;
    if (this.damaged.has(at)) this.damaged.delete(at);
    else this.damaged.add(at);
    const id = Math.floor(at / this.size);
    this.snap(`Byte ${at} of the file (page ${id}) is changed by hand, like damage on the disk. ${id === 0 && this.f.header ? 'Now open the file again.' : `Now read page ${id}.`} Click it again to undo.`, { page: id, from: at, to: at + 1, damage: true });
    return this.steps;
  }

  // The power goes out half way through Allocate: the file ends with part
  // of a page. Or half way through WritePage: the page is torn.
  crashAllocate() {
    this.begin();
    const half = Math.floor(this.size / 2);
    this.bytes.push(...this.seal([]).slice(0, half));
    this.open = false;
    this.snap(`Power cut during Allocate! Only ${half} of the new page's ${this.size} bytes reached the disk. The file is now ${this.bytes.length} bytes, not a whole number of pages.`, { from: this.bytes.length - half, to: this.bytes.length, torn: true });
    return this.steps;
  }
  crashWrite(id, text) {
    this.begin();
    const from = id * this.size;
    const fresh = this.seal([...enc.encode(text)]);
    const half = Math.floor(this.size / 2);
    for (let i = 0; i < half; i++) this.bytes[from + i] = fresh[i];
    this.open = false;
    this.snap(`Power cut during WritePage(${id})! The first ${half} bytes are new, the rest are still old: page ${id} is torn. Neither the old nor the new version exists any more.`, { page: id, from, to: from + this.size, torn: true });
    return this.steps;
  }

  reopen() {
    this.begin();
    this.open = true;
    const partial = this.bytes.length % this.size;
    this.snap(`ocky opens the file: ${this.bytes.length} bytes.`);
    if (this.f.header && this.bytes.length >= 8 && String.fromCharCode(...this.bytes.slice(0, 8)) !== MAGIC) return this.refuse(`The first 8 bytes are not "OCKYPAGE", so this is not an ocky page file (ErrNotPageFile). ocky refuses to open it.`, 0, 8);
    if (partial) {
      if (!this.f.crc) return this.refuse(`The file size is not a whole number of pages (ErrPartialPage). This pager refuses; step 4 learns to recover.`, this.bytes.length - partial, this.bytes.length);
      this.bytes = this.bytes.slice(0, this.bytes.length - partial);
      for (const d of [...this.damaged]) if (d >= this.bytes.length) this.damaged.delete(d);
      this.snap(`The last ${partial} bytes are part of an unfinished page. Only Allocate grows the file, and it never returned that page to anyone, so cutting it off loses nothing. The file is cut back to ${this.count} whole pages.`, { from: this.bytes.length, to: this.bytes.length + partial, drop: true });
    }
    if (this.f.header) {
      if (this.f.crc && !this.pageOk(0)) return this.refuse('The magic is right, but page 0\'s checksum does not match: the header is damaged (ErrChecksum). ocky refuses to guess what it said.', 0, this.size);
      const v = readU32(this.bytes, 8), s = readU32(this.bytes, 12);
      if (v !== 1) return this.refuse(`Page 0 says version ${v}; this ocky reads version 1 (ErrUnsupportedVersion).`, 8, 12);
      if (s !== this.size) return this.refuse(`Page 0 says the pages are ${s} bytes, but this ocky uses ${this.size}. Every offset would be wrong, so it refuses (ErrPageSizeMismatch).`, 12, 16);
      this.snap(`Page 0 checks out: "OCKYPAGE", version 1, page size ${this.size}${this.f.crc ? ', checksum matches' : ''}. The file is open with ${this.count} pages.`, { page: 0, from: 0, to: this.size, found: true });
    } else this.snap(`The file is open with ${this.count} pages.`);
    return this.steps;
  }

  refuse(text, from, to) {
    this.open = false;
    this.snap(text, { from, to, bad: true });
    return this.steps;
  }
}

function u32(n) {
  return [(n >>> 24) & 255, (n >>> 16) & 255, (n >>> 8) & 255, n & 255];
}
function readU32(b, at) {
  return ((b[at] << 24) | (b[at + 1] << 16) | (b[at + 2] << 8) | b[at + 3]) >>> 0;
}
