// The rules behind the bricks 1 to 3 demo, no drawing.
//
// One class plays ocky as it was after any step of bricks 1, 2 and 3:
//
//   brick 1        a map in RAM and a shell; a restart forgets everything
//   brick 2        every change is also appended to a log file, as bytes,
//                  and the log is replayed when ocky starts
//   brick 3        a CRC32-C in front of every record, a file header, and
//                  recovery from a torn last record
//
// The record format is the real one from store/log.go:
//
//   crc32 (brick 3) | op 1B | key len 4B | val len 4B | key | value
//
// Every command returns steps: a sentence plus a full snapshot, which the
// demo plays back one by one.
import { crc32c } from './btree-model.js';

const enc = new TextEncoder();
const dec = new TextDecoder();
const plural = (n, one, many = one + 's') => `${n} ${n === 1 ? one : many}`;
const show = (b) => (b >= 32 && b < 127 ? `'${String.fromCharCode(b)}'` : `0x${b.toString(16).padStart(2, '0')}`);

export const OP_SET = 1;
export const OP_DELETE = 2;
export const MAGIC = 'OCKY';
export const VERSION = 1;

// What ocky could do after brick b, step s.
export function features(brick, step) {
  const at = (b, s) => brick > b || (brick === b && step >= s);
  return {
    lock: at(1, 2), // the mutex: its own demo, see lock-model.js
    file: at(2, 1), // changes are written to a log file
    bytes: at(2, 2), // ... as length-prefixed bytes
    replay: at(2, 3), // the log is read back when ocky starts
    sync: at(2, 4), // log first, fsync, then the map
    keys: at(2, 5), // the keys command, and old records shown as old
    edit: at(3, 1), // you may damage bytes in the file
    crc: at(3, 2), // CRC32-C in front of every record
    header: at(3, 3), // "OCKY" + version at the start of the file
    recover: at(3, 4), // a bad last record is cut off instead of refused
  };
}

export class LogLab {
  constructor(brick, step) {
    this.brick = brick;
    this.step = step;
    this.f = features(brick, step);
    this.map = new Map();
    this.file = this.f.header ? header() : [];
    this.synced = this.file.length; // bytes that are surely on disk
    this.on = true; // false after a power cut or a refused start
    this.console = [];
    this.damaged = new Set(); // byte offsets changed by hand
    this.steps = [];
  }

  get headerSize() {
    return this.f.header ? 8 : 0;
  }
  get fixed() {
    return (this.f.crc ? 4 : 0) + 9;
  }

  // --- snapshots ----------------------------------------------------------

  snap(text, focus = {}) {
    this.steps.push({
      text,
      focus,
      state: {
        map: [...this.map].sort((a, b) => (a[0] < b[0] ? -1 : 1)),
        file: [...this.file],
        synced: this.synced,
        on: this.on,
        console: this.console.map((c) => ({ ...c })),
        damaged: [...this.damaged],
      },
    });
  }
  begin(line) {
    this.steps = [];
    if (line) this.console.push({ line });
  }
  answer(text, kind) {
    const last = this.console.at(-1);
    if (last) Object.assign(last, { answer: text, kind });
  }
  note(text, kind = 'info') {
    this.console.push({ note: text, kind });
  }

  // --- records ------------------------------------------------------------

  encode(op, key, value) {
    const k = enc.encode(key), v = enc.encode(value);
    const body = [op, ...u32(k.length), ...u32(v.length), ...k, ...v];
    return this.f.crc ? [...u32(crc32c(body)), ...body] : body;
  }

  // Splits the file into parts for drawing and replay. Stops where a record
  // cannot be read any further.
  parse(file = this.file) {
    const out = { header: null, records: [], end: file.length };
    let at = 0;
    if (this.f.header) {
      if (file.length < 8) {
        out.header = { start: 0, end: file.length, torn: true };
        return out;
      }
      const magic = String.fromCharCode(...file.slice(0, 4));
      const version = readU32(file, 4);
      out.header = { start: 0, end: 8, magic, version, ok: magic === MAGIC && version === VERSION };
      at = 8;
    }
    while (at < file.length) {
      const start = at;
      const c = this.f.crc ? 4 : 0;
      if (file.length - at < this.fixed) {
        out.records.push({ start, end: file.length, torn: true, why: 'short header' });
        break;
      }
      const op = file[at + c];
      const klen = readU32(file, at + c + 1);
      const vlen = readU32(file, at + c + 5);
      const end = at + this.fixed + klen + vlen;
      const rec = { start, end, op, klen, vlen };
      if (klen > 64 || vlen > 64 || end > file.length) {
        // ocky checks the sizes before reading on; past the end means cut off
        Object.assign(rec, { end: file.length, torn: true, declared: end, why: end > file.length ? 'past the end' : 'too long' });
        out.records.push(rec);
        break;
      }
      const body = file.slice(at + c, end);
      rec.key = dec.decode(new Uint8Array(file.slice(at + this.fixed, at + this.fixed + klen)));
      rec.value = dec.decode(new Uint8Array(file.slice(at + this.fixed + klen, end)));
      if (this.f.crc) {
        rec.crc = readU32(file, at);
        rec.crcOk = crc32c(body) === rec.crc;
      }
      rec.opOk = op === OP_SET || op === OP_DELETE;
      out.records.push(rec);
      at = end;
    }
    return out;
  }

  // What each byte of the file is, for colours and hover text.
  parts(parsed = this.parse()) {
    const p = new Array(this.file.length);
    const put = (from, to, kind, name, rec) => {
      for (let i = from; i < Math.min(to, p.length); i++) p[i] = { kind, name, rec };
    };
    const h = parsed.header;
    if (h) {
      put(0, Math.min(4, h.end), 'magic', 'magic bytes "OCKY"', -1);
      put(4, h.end, 'version', `format version${h.version !== undefined ? ` = ${h.version}` : ''}`, -1);
    }
    parsed.records.forEach((r, n) => {
      let at = r.start;
      if (this.f.crc) {
        put(at, at + 4, 'crc', r.crc === undefined ? 'checksum' : `checksum ${r.crcOk ? '(matches)' : '(does NOT match)'}`, n);
        at += 4;
      }
      put(at, at + 1, 'op', `op = ${r.op} (${r.op === OP_SET ? 'set' : r.op === OP_DELETE ? 'delete' : 'unknown'})`, n);
      put(at + 1, at + 5, 'len', `key length = ${r.klen ?? '?'}`, n);
      put(at + 5, at + 9, 'len', `value length = ${r.vlen ?? '?'}`, n);
      at += 9;
      if (r.klen !== undefined) {
        put(at, at + r.klen, 'key', `key "${r.key ?? ''}"`, n);
        put(at + r.klen, at + r.klen + r.vlen, 'value', `value "${r.value ?? ''}"`, n);
      }
      if (r.torn) for (let i = r.start; i < r.end; i++) p[i] = { ...(p[i] ?? { kind: 'torn', name: 'unfinished record' }), torn: true, rec: n };
    });
    return p;
  }

  // --- commands -----------------------------------------------------------

  run(line) {
    const [cmd, ...args] = line.trim().split(/\s+/);
    const c = (cmd ?? '').toLowerCase();
    if (c === 'set' && args.length >= 2) return this.set(args[0], args.slice(1).join(' '));
    if (c === 'get' && args.length === 1) return this.get(args[0]);
    if (c === 'del' && args.length === 1) return this.del(args[0]);
    if (c === 'count' && !args.length) return this.count();
    if (c === 'keys' && !args.length && this.f.keys) return this.keys();
    this.begin(line);
    const usage = { set: 'usage: set <key> <value>', get: 'usage: get <key>', del: 'usage: del <key>' }[c];
    this.answer(usage ?? `unknown command "${cmd}", try set, get, del, count${this.f.keys ? ', keys' : ''}`, 'no');
    this.snap(usage ? 'That command needs different words after it.' : 'ocky does not know that command.');
    return this.steps;
  }

  check(key, value = '') {
    if (enc.encode(key).length > 24 || enc.encode(value).length > 24) return 'Keep keys and values to 24 bytes here, so the bytes stay readable.';
    if (this.file.length > 1400) return 'The file is big enough for this demo. Press Start over to begin again.';
    return '';
  }

  set(key, value) {
    this.begin(`set ${key} ${value}`);
    if (!this.f.file) {
      this.map.set(key, value);
      this.answer('OK');
      this.snap(`The map in RAM now holds ${key} = ${value}. Nothing else happens: there is no file yet.`, { key });
      return this.steps;
    }
    this.write(OP_SET, key, value, () => this.map.set(key, value));
    return this.steps;
  }

  del(key) {
    this.begin(`del ${key}`);
    if (!this.map.has(key)) {
      this.answer('(nil)');
      this.snap(`${key} is not in the map, so there is nothing to delete${this.f.file ? ', and nothing is written to the log' : ''}.`);
      return this.steps;
    }
    if (!this.f.file) {
      this.map.delete(key);
      this.answer('OK');
      this.snap(`${key} is removed from the map in RAM.`);
      return this.steps;
    }
    this.write(OP_DELETE, key, '', () => this.map.delete(key));
    return this.steps;
  }

  // Log first, then the map: the write-ahead rule from brick 2.
  write(op, key, value, apply) {
    const what = op === OP_SET ? `${key} = ${value}` : `delete ${key}`;
    if (!this.f.bytes) {
      // Step 2.1 is only the idea: show the log as text lines.
      this.file.push({ text: op === OP_SET ? `set ${key} ${value}` : `del ${key}` });
      this.synced = this.file.length;
      this.snap(`First a line goes to the end of the log file: "${this.file.at(-1).text}". The file only ever grows at the end.`, { rec: this.file.length - 1 });
      apply();
      this.answer('OK');
      this.snap(`Then the map in RAM is changed too, and ocky answers OK. The map answers questions; the file remembers.`, { key });
      return;
    }
    const rec = this.encode(op, key, value);
    const start = this.file.length;
    const k = enc.encode(key).length, v = enc.encode(value).length;
    const sizes = `${this.f.crc ? '4 (checksum) + ' : ''}1 (op) + 4 (key length) + 4 (value length) + ${k} (key) + ${v} (value) = ${rec.length} bytes`;
    this.file.push(...rec);
    const n = this.parse().records.length - 1;
    this.snap(`The change ${what} becomes one record of ${sizes}. ${this.f.crc ? 'The checksum is computed last, over all the bytes after it.' : 'The lengths come first, so a reader always knows where the record ends.'}`, { rec: n, from: start, pending: true });
    if (this.f.sync) {
      this.snap(`write() puts the record at the end of the file (O_APPEND). But the operating system may keep those bytes in RAM for a while: they are not safe yet.`, { rec: n, from: start, cache: true });
      this.synced = this.file.length;
      this.snap(`fsync() waits until the disk really has them. This is the slow part: about a millisecond, a million times slower than changing the map.`, { rec: n, from: start, synced: true });
    } else {
      this.synced = this.file.length;
      this.snap(`The record is appended to the end of the file. Records sit back to back, with nothing between them.`, { rec: n, from: start });
    }
    apply();
    this.answer('OK');
    this.snap(`Only now is the map in RAM changed, and ocky answers OK. If writing the log had failed, the map would not claim something the disk does not have.`, { key, rec: n });
  }

  get(key) {
    this.begin(`get ${key}`);
    const has = this.map.has(key);
    this.answer(has ? this.map.get(key) : '(nil)');
    this.snap(`${has ? `Found ${key} = ${this.map.get(key)}` : `${key} is not there`}. get only looks in the map in RAM${this.f.file ? '; the file is never read while ocky runs, only when it starts' : ''}.`, { key: has ? key : undefined });
    return this.steps;
  }

  count() {
    this.begin('count');
    this.answer(String(this.map.size));
    this.snap(`The map holds ${plural(this.map.size, 'key')}.`);
    return this.steps;
  }

  keys() {
    this.begin('keys');
    const all = [...this.map.keys()].sort();
    this.answer(all.length ? all.join('\n') : '(empty)');
    this.snap(`keys lists every key in the map, sorted.`);
    return this.steps;
  }

  // --- damage, power cuts and restarts ------------------------------------

  // Changes one byte by hand, like editing the file in a hex editor.
  // Doing it again on the same byte undoes it.
  flip(at) {
    this.steps = [];
    const was = this.file[at];
    const now = (was >= 65 && was <= 90) || (was >= 97 && was <= 122) ? was ^ 0x20 : (was + 1) & 255;
    this.file[at] = now;
    if (this.damaged.has(at)) this.damaged.delete(at);
    else this.damaged.add(at);
    const name = this.parts()[at]?.name ?? 'a byte';
    this.snap(`Byte ${at} (${name}) changed from ${show(was)} to ${show(now)}. ocky does not notice anything while it runs. ${this.f.replay ? 'Restart it to see what happens when the file is read again.' : ''} Click the byte again to undo.`, { from: at, to: at + 1, damage: true });
    return this.steps;
  }

  // The power goes out at the moment shown by a step: what was only in the
  // operating system's cache may be lost, or half written.
  crash(state) {
    this.steps = [];
    const file = state ? [...state.file] : [...this.file];
    const synced = state ? state.synced : this.synced;
    const open = (state ? state.console : this.console).at(-1);
    this.console = (state ? state.console : this.console).map((c) => ({ ...c }));
    if (open?.line && open.answer === undefined) this.answer('(no answer)', 'no');
    const lost = file.length - synced;
    const keep = synced + Math.floor(lost / 2);
    this.file = this.f.bytes ? file.slice(0, keep) : file.slice(0, synced);
    this.synced = this.file.length;
    this.map = new Map();
    this.on = false;
    this.note('power cut', 'cut');
    this.snap(
      `Power cut! The map was in RAM, so it is gone. ${lost ? `The last record was not synced yet: only ${plural(keep - synced, 'byte')} of its ${lost} reached the disk, so the file ends with half a record.` : this.f.file ? 'The file was synced, so it is complete.' : ''}`,
      { from: synced, to: this.file.length, torn: lost > 0 },
    );
    return this.steps;
  }

  // ocky starts: replay the log (from step 2.3 on) to rebuild the map.
  start() {
    this.steps = [];
    this.on = true;
    this.map = new Map();
    if (!this.f.file) {
      this.note('ocky starts');
      this.snap('ocky starts with an empty map. Everything you set before lived only in RAM, so it is gone. Fixing that is brick 2.');
      return this.steps;
    }
    if (!this.f.replay) {
      this.note('ocky starts');
      this.snap(`ocky starts with an empty map. The file still holds every record, but nothing reads it yet. That comes in step 3.`);
      return this.steps;
    }
    const parsed = this.parse();
    this.note('ocky starts, reads the log');
    this.snap(`ocky starts with an empty map and reads the log from the beginning, one record at a time.`);
    if (this.f.header) {
      const h = parsed.header;
      if (!h || h.torn) {
        if (!this.file.length) this.snap('The file is empty, so the database is empty. A new file gets its header now.');
        else return this.refuse('The file header is cut off.', 0);
        this.file = header();
        this.synced = 8;
      } else if (h.magic !== MAGIC) {
        return this.refuse(`The file does not start with "OCKY", so it is not an ocky file. ocky refuses to open it.`, 0, 4);
      } else if (h.version !== VERSION) {
        return this.refuse(`The file says it is version ${h.version}, and this ocky only reads version ${VERSION}. It refuses to guess.`, 4, 8);
      } else this.snap(`The first 8 bytes are "OCKY" and version 1, so this is a file ocky understands.`, { from: 0, to: 8 });
    }
    const recs = parsed.records;
    for (let n = 0; n < recs.length; n++) {
      const r = recs[n];
      const last = n === recs.length - 1;
      const bad = r.torn ? 'is cut off: the file ends before the record does' : this.f.crc && !r.crcOk ? 'has a checksum that does not match its bytes' : !r.opOk ? `has op ${r.op}, which means nothing` : '';
      if (bad) {
        const where = `The record at byte ${r.start} ${bad}.`;
        if (this.f.recover && last) {
          this.file = this.file.slice(0, r.start);
          this.synced = this.file.length;
          for (const d of [...this.damaged]) if (d >= r.start) this.damaged.delete(d);
          this.note(`warning: dropped a damaged last record at byte ${r.start}`, 'warn');
          this.snap(`${where} It is the last one, so it is most likely a write that a power cut interrupted. Nobody was told OK for it, so ocky cuts the file back to byte ${r.start}, warns you and starts.`, { from: r.start, to: r.end, drop: true });
          break;
        }
        if (this.f.recover) {
          return this.refuse(`${where} But there are more records after it, so this is not a crash: the disk damaged data in the middle. Skipping it could bring back deleted keys, so ocky refuses to start and reports byte ${r.start}.`, r.start, r.end);
        }
        return this.refuse(
          `${where} ocky does not know what to do with that and refuses to start. Every record in the file is now out of reach.${this.f.crc ? ' (Step 4 fixes this for the last record.)' : ' (Brick 3 fixes this.)'}`,
          r.start, r.end,
        );
      }
      if (r.op === OP_SET) this.map.set(r.key, r.value);
      else this.map.delete(r.key);
      const mark = this.f.crc ? ' The checksum matches.' : '';
      this.snap(`Record ${n + 1} at byte ${r.start}: ${r.op === OP_SET ? `set ${r.key} = ${r.value}` : `delete ${r.key}`}.${mark}${!this.f.crc && [...this.damaged].some((d) => d >= r.start && d < r.end) ? ' A byte in it was changed, and ocky cannot tell: it loads the wrong data without a word.' : ''}`, { from: r.start, to: r.end, key: r.op === OP_SET ? r.key : undefined, replay: n });
    }
    this.note(`ready, ${plural(this.map.size, 'key')} loaded`);
    this.snap(`The whole log is read: the map is rebuilt with ${plural(this.map.size, 'key')}, exactly as it was before the restart${this.damaged.size && !this.f.crc ? ' (or so ocky believes)' : ''}.`);
    return this.steps;
  }

  refuse(text, from, to = from + 1) {
    this.on = false;
    this.map = new Map();
    this.note('ocky refuses to start', 'no');
    this.snap(text, { from, to, refuse: true });
    return this.steps;
  }
}

function header() {
  return [...enc.encode(MAGIC), ...u32(VERSION)];
}
function u32(n) {
  return [(n >>> 24) & 255, (n >>> 16) & 255, (n >>> 8) & 255, n & 255];
}
function readU32(b, at) {
  return ((b[at] << 24) | (b[at + 1] << 16) | (b[at + 2] << 8) | b[at + 3]) >>> 0;
}
