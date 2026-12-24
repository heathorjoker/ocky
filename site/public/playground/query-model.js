// The rules behind the brick 9 demo (query language), no drawing.
// lex, parse and Session follow query/lex.go, parse.go and session.go,
// with the same error messages and positions.
//
//   step 1  the three stages, side by side
//   step 2  the lexer only: tokens with their positions
//   step 3  + the parser: statements, and errors that point at a column
//   step 4  + the executor: results, on a small database
//   step 5  the shell: one line in, results out, ^ under a mistake

export function features(step) {
  return { lex: true, parse: step === 1 || step >= 3, exec: step === 1 || step >= 4, shell: step >= 5 };
}

export class QueryError extends Error {
  constructor(pos, msg) {
    super(msg);
    this.pos = pos;
  }
}

const SPACE = /\s/;

export function lex(text) {
  const tokens = [];
  let i = 0;
  while (i < text.length) {
    const c = text[i];
    if (SPACE.test(c)) i++;
    else if (c === ';') { tokens.push({ kind: 'semi', text: ';', pos: i }); i++; }
    else if (c === "'" || c === '"') {
      let s = '';
      let j = i + 1;
      for (;;) {
        const k = text.indexOf(c, j);
        if (k < 0) throw new QueryError(i, `this ${c} is never closed`);
        s += text.slice(j, k);
        j = k + 1;
        if (text[j] === c) { s += c; j++; continue; }
        break;
      }
      tokens.push({ kind: 'string', text: s, pos: i, raw: text.slice(i, j) });
      i = j;
    } else {
      const start = i;
      while (i < text.length && !" \t\r\n;'\"".includes(text[i])) i++;
      tokens.push({ kind: 'word', text: text.slice(start, i), pos: start });
    }
  }
  tokens.push({ kind: 'end', text: '', pos: text.length });
  return tokens;
}

const q = (s) => JSON.stringify(s); // like Go's %q for plain text
function describe(t) {
  if (t.kind === 'word') return q(t.text);
  if (t.kind === 'string') return `the string ${q(t.text)}`;
  return t.kind === 'semi' ? "';'" : 'end of input';
}

// Parse returns the statements, each with the tokens it used.
export function parse(text) {
  const tokens = lex(text);
  let at = 0;
  const peek = () => tokens[at];
  const next = () => { const t = tokens[at]; if (t.kind !== 'end') at++; return t; };
  const err = (t, msg) => new QueryError(t.pos, msg);
  const textArg = (what) => {
    const t = peek();
    if (t.kind !== 'word' && t.kind !== 'string') throw err(t, `expected ${what}, found ${describe(t)}`);
    next();
    return t.text;
  };
  const range = (limit) => {
    const r = { from: '', to: '', limit: 0 };
    const seen = new Set();
    while (peek().kind === 'word') {
      const t = peek();
      const c = t.text.toUpperCase();
      if (c !== 'FROM' && c !== 'TO' && (c !== 'LIMIT' || !limit)) break;
      if (seen.has(c)) throw err(t, `${c} is given twice`);
      seen.add(c);
      next();
      if (c === 'FROM') r.from = textArg('a key after FROM');
      else if (c === 'TO') r.to = textArg('a key after TO');
      else {
        const n = peek();
        const v = /^[+-]?\d+$/.test(n.text) ? parseInt(n.text, 10) : NaN;
        if (n.kind !== 'word' || !(v >= 1)) throw err(n, `expected a whole number above 0 after LIMIT, found ${describe(n)}`);
        r.limit = v;
        next();
      }
    }
    return r;
  };
  const stmts = [];
  while (peek().kind !== 'end') {
    if (peek().kind === 'semi') { next(); continue; }
    const from = at;
    const first = next();
    if (first.kind !== 'word') throw err(first, `expected a command, found ${describe(first)}`);
    const cmd = first.text.toUpperCase();
    let s;
    switch (cmd) {
      case 'SET': { const key = textArg('a key after SET'); s = { op: 'SET', key, value: textArg('a value after the key; use quotes for text with spaces') }; break; }
      case 'GET': s = { op: 'GET', key: textArg('a key after GET') }; break;
      case 'DEL': case 'DELETE': s = { op: 'DEL', key: textArg(`a key after ${cmd}`) }; break;
      case 'KEYS': case 'SCAN': s = { op: cmd, ...range(true) }; break;
      case 'COUNT': s = { op: 'COUNT', ...range(false) }; break;
      case 'BEGIN': case 'COMMIT': case 'ROLLBACK': case 'STATS': case 'HELP': s = { op: cmd }; break;
      case 'EXIT': case 'QUIT': s = { op: 'EXIT' }; break;
      default: throw err(first, `unknown command ${q(first.text)}; type HELP`);
    }
    const end = next();
    if (end.kind !== 'semi' && end.kind !== 'end') throw err(end, `unexpected ${describe(end)} after ${cmd}; use quotes for text with spaces, or ; between statements`);
    s.tokens = [from, at - (end.kind === 'semi' ? 2 : 1)];
    stmts.push(s);
  }
  return { tokens, stmts };
}

// How a statement looks as plain data, like the Go structs.
export function show(s) {
  const r = (x) => [x.from && `From: ${q(x.from)}`, x.to && `To: ${q(x.to)}`, x.limit && `Limit: ${x.limit}`].filter(Boolean).join(', ');
  switch (s.op) {
    case 'SET': return `Set{Key: ${q(s.key)}, Value: ${q(s.value)}}`;
    case 'GET': return `Get{Key: ${q(s.key)}}`;
    case 'DEL': return `Del{Key: ${q(s.key)}}`;
    case 'KEYS': case 'SCAN': return `Keys{${[r(s), s.op === 'SCAN' && 'Values: true'].filter(Boolean).join(', ')}}`;
    case 'COUNT': return `Count{${r(s)}}`;
  }
  return `${s.op[0]}${s.op.slice(1).toLowerCase()}{}`;
}

export const HELP = [
  'statements (separate several with ;):',
  '  SET key value                  store a value',
  '  GET key                        print a value',
  '  DEL key                        delete a key',
  '  KEYS [FROM a] [TO b] [LIMIT n] list keys, from a (included) to b (not)',
  '  SCAN [FROM a] [TO b] [LIMIT n] the same, with values',
  '  COUNT [FROM a] [TO b]          count keys',
  '  BEGIN                          start a transaction',
  '  COMMIT                         make its changes count, all together',
  '  ROLLBACK                       throw its changes away',
  '  STATS                          what the buffer pool did',
  '  HELP                           this list',
  '  EXIT                           quit',
  "keywords can be lower case; quote keys and values with spaces: 'hello world'",
];

// A session on a small in-memory database, with one open transaction at most.
export class Session {
  constructor() {
    this.db = new Map([['alice', 'oslo'], ['bob', 'paris'], ['carol', 'lima']]);
    this.tx = null; // Map: key -> value, null means deleted
  }

  view() {
    const m = new Map(this.db);
    if (this.tx) for (const [k, v] of this.tx) v === null ? m.delete(k) : m.set(k, v);
    return m;
  }

  scan(r) {
    let keys = [...this.view().keys()].filter((k) => (!r.from || k >= r.from) && (!r.to || k < r.to)).sort();
    if (r.limit) keys = keys.slice(0, r.limit);
    return keys;
  }

  write(key, value) {
    if (value === null && !this.view().has(key)) return { kind: 'nil' };
    if (this.tx) this.tx.set(key, value);
    else value === null ? this.db.delete(key) : this.db.set(key, value);
    return { kind: 'ok' };
  }

  exec(s) {
    switch (s.op) {
      case 'SET': return this.write(s.key, s.value);
      case 'DEL': return this.write(s.key, null);
      case 'GET': { const v = this.view().get(s.key); return v === undefined ? { kind: 'nil' } : { kind: 'value', value: v }; }
      case 'KEYS': case 'SCAN': { const v = this.view(); return { kind: 'rows', rows: this.scan(s).map((k) => (s.op === 'SCAN' ? `${k} = ${v.get(k)}` : k)) }; }
      case 'COUNT': return { kind: 'number', number: this.scan({ ...s, limit: 0 }).length };
      case 'BEGIN': if (this.tx) throw new Error('a transaction is already open; COMMIT or ROLLBACK first'); this.tx = new Map(); return { kind: 'ok' };
      case 'COMMIT': case 'ROLLBACK': {
        if (!this.tx) throw new Error('no transaction is open; use BEGIN first');
        if (s.op === 'COMMIT') for (const [k, v] of this.tx) v === null ? this.db.delete(k) : this.db.set(k, v);
        this.tx = null;
        return { kind: 'ok' };
      }
      case 'STATS': return { kind: 'lines', lines: ['buffer pool: 1 of 256 pages in use (4 KB)', 'reads: (this demo has no disk)', 'pages that left to make room: 0'] };
      case 'HELP': return { kind: 'lines', lines: HELP };
      case 'EXIT': return { kind: 'quit' };
    }
    throw new Error(`unknown statement ${s.op}`);
  }

  // Like Session.Run: parse everything first, then run until the first error.
  run(text) {
    const out = { tokens: null, stmts: null, results: [], error: null };
    try {
      const p = parse(text);
      out.tokens = p.tokens;
      out.stmts = p.stmts;
    } catch (e) {
      if (!(e instanceof QueryError)) throw e;
      out.error = { pos: e.pos, msg: e.message, stage: safeLex(text) ? 'parser' : 'lexer' };
      out.tokens = safeLex(text);
      return out;
    }
    for (const s of out.stmts) {
      try {
        const r = this.exec(s);
        out.results.push(r);
        if (r.kind === 'quit') break;
      } catch (e) {
        out.error = { msg: e.message, stage: 'executor', at: out.results.length };
        break;
      }
    }
    return out;
  }
}

function safeLex(text) {
  try { return lex(text); } catch { return null; }
}

// A result as the shell prints it.
export function text(r) {
  switch (r.kind) {
    case 'ok': return ['OK'];
    case 'value': return [r.value];
    case 'nil': return ['(nil)'];
    case 'number': return [String(r.number)];
    case 'rows': return r.rows.length ? r.rows : ['(empty)'];
    case 'lines': return r.lines;
  }
  return [];
}
