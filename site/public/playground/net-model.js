// The rules behind the brick 10 demo (client and server), no drawing.
//
//   step 1  one server owns the files; clients send lines over TCP
//   step 2  the protocol: .line, !N error, !error, then $ / $* / $bye
//   step 3  the server: one goroutine and one session per connection;
//           one writer at a time across clients; a client that vanishes
//           has its transaction rolled back
//   step 4  the client: `ocky -connect` gives the same shell as before
//
// Statements are parsed and run with query-model.js, like the server runs
// query.Session for each connection.
import { Session, QueryError, parse, text } from './query-model.js';

export function features(step) {
  return { escape: step >= 2, two: step >= 3, shell: step >= 4, stop: step >= 5 };
}

// The bytes of an answer, as server/protocol.go WriteAnswer writes them.
export function wire(a) {
  const out = [];
  for (const line of a.lines) for (const part of line.split('\n')) out.push('.' + part.replace(/\r$/, ''));
  if (a.err) out.push(a.errPos >= 0 ? `!${a.errPos} ${a.err.replaceAll('\n', ' ')}` : `!${a.err.replaceAll('\n', ' ')}`);
  out.push(a.bye ? '$bye' : a.inTx ? '$*' : '$');
  return out;
}

// And back, as ReadAnswer reads them.
export function read(lines) {
  const a = { lines: [], errPos: -1, err: '', inTx: false, bye: false };
  for (const line of lines) {
    const sign = line[0];
    const rest = line.slice(1);
    if (sign === '.') a.lines.push(rest);
    else if (sign === '!') {
      a.err = rest;
      const m = /^(\d+) (.*)$/s.exec(rest);
      if (m) { a.errPos = +m[1]; a.err = m[2]; }
    } else if (sign === '$') {
      a.inTx = rest === '*';
      a.bye = rest === 'bye';
      return a;
    } else throw new Error(`not ocky's protocol: line starts with ${JSON.stringify(sign)}`);
  }
  throw new Error('the answer never ended');
}

const NAMES = ['anna', 'ben'];

export class Net {
  constructor(step) {
    this.f = features(step);
    this.db = new Map([['anna', '100'], ['ben', '50']]);
    this.lock = null; // index of the client holding the writer lock
    this.up = true; // the server is running
    this.port = 56050;
    this.log = [];
    this.clients = NAMES.slice(0, this.f.two ? 2 : 1).map((name) => ({ name, sess: null, con: [], wire: [], pending: null, addr: '' }));
    this.steps = [];
    if (this.f.shell) this.log.push('ocky: serving on [::]:7070');
    this.clients.forEach((_, i) => this.connect(i, true));
  }

  snap(text, focus = {}, quick) {
    this.steps.push({
      text, focus, quick,
      state: {
        db: [...this.db], lock: this.lock, log: [...this.log], up: this.up,
        clients: this.clients.map((c) => ({
          name: c.name, on: !!c.sess, addr: c.addr, tx: c.sess?.tx ? [...c.sess.tx] : null,
          waiting: !!c.pending, con: c.con.map((l) => ({ ...l })), wire: c.wire.map((l) => ({ ...l })),
        })),
      },
    });
  }

  connect(i, quiet) {
    if (!quiet) this.steps = [];
    const c = this.clients[i];
    if (c.sess) { this.snap(`${c.name} is connected already.`); return this.steps; }
    if (!this.up) { c.con.push({ e: 'cannot connect: connection refused' }); this.snap('Nobody is listening on port 7070: the server is stopped. Start it again first.', { client: i }); return this.steps; }
    c.sess = new Session();
    c.sess.db = this.db; // one database, shared; each session has its own transaction
    c.addr = `127.0.0.1:${++this.port}`;
    this.log.push(`ocky: ${c.addr} connected`);
    c.con.push({ sys: this.f.shell ? `$ ocky -connect localhost:7070` : `$ nc localhost 7070` });
    if (!quiet) this.snap(`${c.name} connects. The server's main loop accepts the connection and starts a goroutine for it, with a new session of its own.`, { client: i, server: true });
    return this.steps;
  }

  // One line from client i: it travels to the server, is parsed, run, and the
  // answer travels back.
  send(i, line) {
    this.steps = [];
    const c = this.clients[i];
    if (!c.sess) { this.snap(`${c.name} is not connected. Press Connect first.`); return this.steps; }
    if (c.pending) { this.snap(`${c.name} is still waiting for the answer to the last line.`, { client: i }); return this.steps; }
    c.con.push({ p: this.prompt(c), t: line });
    c.wire.push({ up: true, t: line });
    this.snap(`${c.name}'s ${this.f.shell ? 'client' : 'nc'} sends one line over TCP: "${line}" and a line break.`, { client: i, up: true }, 1300);
    let stmts;
    try { stmts = parse(line).stmts; } catch (e) {
      if (!(e instanceof QueryError)) throw e;
      this.reply(i, { lines: [], errPos: e.pos, err: e.message, inTx: !!c.sess.tx, bye: false }, line);
      return this.steps;
    }
    c.pending = { line, stmts, at: 0, results: [] };
    this.go(i);
    return this.steps;
  }

  // Run client i's statements until the end, an error, or the writer lock.
  go(i) {
    const c = this.clients[i];
    const p = c.pending;
    while (p.at < p.stmts.length) {
      const s = p.stmts[p.at];
      const wants = s.op === 'BEGIN' ? !c.sess.tx : (s.op === 'SET' || s.op === 'DEL') && !c.sess.tx;
      if (wants && this.lock !== null && this.lock !== i) {
        this.snap(`${c.name}'s goroutine needs the writer lock for ${s.op}, but ${this.clients[this.lock].name} holds it in an open transaction. It waits; the other clients go on.`, { client: i, wait: true, server: true });
        return;
      }
      let r;
      try { r = c.sess.exec(s); } catch (e) {
        this.finishLine(i, { lines: p.results.flatMap(text), errPos: -1, err: e.message, inTx: !!c.sess.tx, bye: false });
        return;
      }
      if (s.op === 'BEGIN') this.lock = i;
      if ((s.op === 'COMMIT' || s.op === 'ROLLBACK') && this.lock === i) this.lock = null;
      p.at++;
      if (r.kind === 'quit') {
        this.finishLine(i, { lines: p.results.flatMap(text), errPos: -1, err: '', inTx: false, bye: true });
        return;
      }
      p.results.push(r);
    }
    this.finishLine(i, { lines: p.results.flatMap(text), errPos: -1, err: '', inTx: !!c.sess.tx, bye: false });
  }

  finishLine(i, a) {
    const c = this.clients[i];
    const line = c.pending.line;
    c.pending = null;
    this.snap(`The server's goroutine for ${c.name} ran the line with its session${a.err ? ', and it stopped at an error' : ''}.`, { client: i, server: true }, 1200);
    this.reply(i, a, line);
    if (a.bye) this.hangup(i, 'bye');
    this.wake();
  }

  reply(i, a, line) {
    const c = this.clients[i];
    const bytes = wire(a);
    for (const t of bytes) c.wire.push({ t });
    this.snap(`The answer travels back: ${bytes.length} ${bytes.length === 1 ? 'line' : 'lines'}. ${a.err ? (a.errPos >= 0 ? `!${a.errPos} is a mistake at column ${a.errPos} counted from 0, then the message. ` : '! is an error. ') : ''}The last line, ${bytes.at(-1)}, says the answer is complete${bytes.at(-1) === '$*' ? ' and a transaction is open' : bytes.at(-1) === '$bye' ? ', and the server hangs up' : ''}.`, { client: i, down: true }, 1800);
    if (this.f.shell) {
      const back = read(bytes);
      for (const l of back.lines) c.con.push({ o: l });
      if (back.err) c.con.push({ e: back.errPos >= 0 ? `${' '.repeat(this.promptFor(c, line) + [...line.slice(0, back.errPos)].length)}^ ${back.err}` : `error: ${back.err}` });
      this.snap(`The client reads up to the ${bytes.at(-1)} line and prints the answer, exactly like the local shell${back.inTx ? '. The prompt becomes ocky*>' : ''}.`, { client: i });
    } else {
      for (const t of bytes) c.con.push({ raw: t });
    }
  }

  promptFor(c, line) {
    // the prompt that was shown before this line
    const entry = [...c.con].reverse().find((l) => l.t === line);
    return (entry?.p ?? '').length;
  }

  prompt(c) {
    if (!this.f.shell) return '';
    return c.sess?.tx ? 'ocky*> ' : 'ocky> ';
  }

  // The writer lock is free: a waiting client goes on.
  wake() {
    if (this.lock !== null) return;
    const j = this.clients.findIndex((c) => c.pending);
    if (j < 0) return;
    this.snap(`The writer lock is free, so ${this.clients[j].name}'s goroutine goes on where it waited.`, { client: j, server: true });
    this.go(j);
  }

  hangup(i, why) {
    const c = this.clients[i];
    const open = !!c.sess?.tx;
    if (open) c.sess.tx = null;
    if (this.lock === i) this.lock = null;
    c.pending = null;
    c.sess = null;
    this.log.push(`ocky: ${c.addr} ${open ? 'left with an open transaction: rolled back' : 'disconnected'}`);
    c.con.push({ sys: why === 'bye' ? '(connection closed)' : '(connection lost)' });
    this.snap(open
      ? `${c.name}'s connection is gone with a transaction open. The goroutine notices, rolls the transaction back and lets go of the writer lock. Otherwise every other writer would wait forever.`
      : `${c.name}'s connection is closed. Its goroutine ends.`, { client: i, server: true });
    this.wake();
  }

  // Ctrl-C on the server (step 5), in the order of server.go's Shutdown.
  stop() {
    this.steps = [];
    if (!this.up) { this.snap('The server is already stopped.'); return this.steps; }
    this.up = false;
    this.log.push('ocky: stopping: closing connections, rolling back open transactions');
    this.snap('Ctrl-C on the server. First it stops accepting new clients.', { server: true }, 1600);
    this.clients.forEach((c, i) => {
      if (!c.sess) return;
      const open = !!c.sess.tx;
      if (c.pending) c.pending = null;
      c.sess.tx = null;
      if (this.lock === i) this.lock = null;
      c.sess = null;
      this.log.push(`ocky: ${c.addr} ${open ? 'left with an open transaction: rolled back' : 'disconnected'}`);
      c.con.push({ e: open ? 'the server closed the connection; an open transaction was rolled back' : 'the server closed the connection' });
      this.snap(`It closes ${c.name}'s connection${open ? ': her open transaction rolls back, exactly as if she had left' : ''}.`, { client: i, server: true }, 1700);
    });
    this.snap('It waits until every client\'s goroutine has ended. A commit that was already running would finish first, so nobody gets OK for a change that was not saved.', { server: true }, 2000);
    this.log.push('ocky: stopped; the database is closed with a checkpoint');
    this.snap('Last, it closes the database with a checkpoint. The next start needs no repair: the committed changes are there, the uncommitted ones are not.', { server: true });
    return this.steps;
  }

  start() {
    this.steps = [];
    if (this.up) { this.snap('The server is running.'); return this.steps; }
    this.up = true;
    this.log.push('ocky: serving on [::]:7070');
    this.snap(`The server starts again, with no repair needed. The data: ${[...this.db].map(([k, v]) => `${k} = ${v}`).join(', ')}. Press Connect for each client.`, { server: true });
    return this.steps;
  }

  vanish(i) {
    this.steps = [];
    const c = this.clients[i];
    if (!c.sess) { this.snap(`${c.name} is not connected.`); return this.steps; }
    this.snap(`${c.name}'s laptop loses its network in the middle of things. No goodbye, the connection simply breaks.`, { client: i }, 1500);
    this.hangup(i, 'lost');
    return this.steps;
  }

  // A value with a line break, or starting with a sign (step 2).
  tricky(i) {
    this.steps = [];
    const c = this.clients[i];
    if (!c.sess) { this.snap(`${c.name} is not connected.`); return this.steps; }
    c.sess.exec({ op: 'SET', key: 'note', value: '.starts with a dot\n$ and a second line' });
    const s1 = this.send(i, 'get note');
    this.steps = s1;
    this.snap('The value has a line break, so it travels as two . lines. And ".starts" became "..starts": the sign is always added in front, so a value can never be mistaken for an end line.', { client: i, down: true });
    return this.steps;
  }
}
