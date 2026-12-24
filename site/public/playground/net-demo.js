// <ocky-net-demo step="1..5">: brick 10's client and server. Clients send
// lines over TCP, the server runs them with one session per connection, and
// the answers travel back in ocky's text protocol.
// The rules live in net-model.js; this file only draws.
import { Net, features } from './net-model.js';
import { Player, SAY, make } from './player.js';

const client = (i) => `
<div class="client" data-c="${i}">
  <h3 data-id="name${i}"></h3>
  <form class="bar" data-id="form${i}">
    <label class="grow">Line<input name="line${i}" autocomplete="off" autocapitalize="off" spellcheck="false"></label>
    <button class="main">Send</button>
  </form>
  <div class="chips" data-id="chips${i}"></div>
  <pre class="console" data-id="con${i}"></pre>
  <div class="bar">
    <button type="button" data-do="connect" data-i="${i}">Connect</button>
    <button type="button" data-do="vanish" data-i="${i}" data-id="vanish${i}">Lose the connection</button>
    <button type="button" data-do="tricky" data-i="${i}" data-id="tricky${i}">A value with a line break</button>
  </div>
  <h4>On the wire <small>↑ to the server, ↓ back</small></h4>
  <ol class="wire" data-id="wire${i}"></ol>
</div>`;

const html = `
<div class="card">
  ${SAY}
  <div class="net" data-id="net">
    ${client(0)}
    <div class="server" data-id="server">
      <h3>ocky server <small>owns the files</small></h3>
      <h4>Connections <small>one goroutine and one session each</small></h4>
      <ul class="sess" data-id="sess"></ul>
      <p class="lock" data-id="lock"></p>
      <h4>Committed data</h4>
      <table class="kv"><tbody data-id="db"></tbody></table>
      <h4>Server log</h4>
      <pre class="log" data-id="log"></pre>
    </div>
    ${client(1)}
  </div>
  <div class="bar foot">
    <button type="button" data-do="stop" data-id="stopBtn">Ctrl-C on the server</button>
    <button type="button" data-do="serve" data-id="serveBtn">Start the server again</button>
    <button type="button" data-do="reset">Start over</button>
  </div>
</div>`;

const more = `
.net { display: grid; gap: 0; }
.client, .server { padding: 0.8rem 1rem; border-top: 1px solid var(--line); min-width: 0; }
.server { background: color-mix(in srgb, var(--line) 25%, transparent); }
.server.hot { box-shadow: inset 0 0 0 3px #d97706; }
.client.hot { box-shadow: inset 0 0 0 3px #2563eb; }
.client.off { opacity: 0.75; }
.client .bar { padding-left: 0; padding-right: 0; }
.grow { flex: 1 1 10rem; } .grow input { width: 100%; box-sizing: border-box; font-family: var(--sl-font-mono, monospace), monospace; }
h3 small, h4 small { font-weight: 400; font-size: 0.8rem; margin-left: 0.3rem; color: var(--sl-color-text, #555); }
h3 { margin: 0 0 0.3rem; } h4 { margin: 0.7rem 0 0.3rem; font-size: 0.9rem; color: var(--strong); }
.chips { display: flex; flex-wrap: wrap; gap: 0.3rem; margin-bottom: 0.4rem; }
.chips button { font: 0.75rem var(--sl-font-mono, monospace), monospace; padding: 0.15rem 0.45rem; }
.console, .log { margin: 0; padding: 0.5rem 0.7rem; height: 9rem; overflow: auto; background: #111827; color: #e5e7eb; border-radius: 10px; font: 0.76rem/1.5 var(--sl-font-mono, monospace), monospace; white-space: pre; }
.log { height: 6rem; }
.console .p { color: #94a3b8; } .console .e { color: #fca5a5; } .console .o { color: #86efac; } .console .s { color: #94a3b8; font-style: italic; } .console .r { color: #fcd34d; }
.wire { list-style: none; margin: 0; padding: 0; display: grid; gap: 0.2rem; font: 0.76rem var(--sl-font-mono, monospace), monospace; max-height: 10rem; overflow: auto; }
.wire li { padding: 0.15rem 0.45rem; border-radius: 6px; background: #dcfce7; color: #14532d; white-space: pre; overflow: hidden; text-overflow: ellipsis; }
.wire li.up { background: #dbeafe; color: #1e3a8a; }
.wire li.fresh { outline: 2px solid #d97706; }
.sess { list-style: none; margin: 0; padding: 0; display: grid; gap: 0.3rem; font-size: 0.85rem; color: var(--strong); }
.sess li { padding: 0.35rem 0.55rem; border-radius: 8px; border: 2px solid var(--line); }
.sess li.wait { border-color: #d97706; }
.sess li small { display: block; font: 0.76rem var(--sl-font-mono, monospace), monospace; }
.lock { margin: 0.5rem 0 0; font-size: 0.85rem; color: var(--strong); }
.lock.held { color: #b45309; font-weight: 600; }
.kv { border-collapse: collapse; font: 0.85rem var(--sl-font-mono, monospace), monospace; color: var(--strong); }
.kv td { padding: 0.2rem 0.8rem 0.2rem 0; border-bottom: 1px solid var(--line); }
.foot { border-top: 1px solid var(--line); }
@container (min-width: 36rem) {
  .net { grid-template-columns: minmax(0, 1fr) minmax(0, 1fr); }
  .net.n2 .server { grid-column: 1 / -1; order: 3; }
  .net.n2 .client + .client, .net.n1 .server { border-left: 1px solid var(--line); }
}
@container (min-width: 62rem) {
  .net.n2 { grid-template-columns: minmax(0, 1fr) minmax(0, 0.9fr) minmax(0, 1fr); }
  .net.n2 .server { grid-column: auto; order: 0; border-left: 1px solid var(--line); border-right: 1px solid var(--line); }
}
`;

const CHIPS = {
  1: ['set name alice; get name', 'get anna', 'sett x'],
  2: ['begin; set a 1; get a', 'set a hello world', 'commit', 'rollback', 'exit'],
  3: ['begin; set anna 70', 'get anna', 'set ben 80', 'commit'],
};
CHIPS[4] = ["set city 'new york'; begin; set x 1", 'get anna', 'begin; set anna 70', 'commit', 'exit'];

class NetDemo extends Player {
  connectedCallback() {
    if (this.shadowRoot) return;
    this.setup(html, more);
    const s = Math.min(5, Math.max(1, this.stepNo));
    this.f = features(s);
    this.chips = CHIPS[Math.min(4, s)];
    this.id$('stopBtn').hidden = this.id$('serveBtn').hidden = !this.f.stop;
    const n = this.f.two ? 2 : 1;
    this.id$('net').classList.add(n === 2 ? 'n2' : 'n1');
    for (let i = 0; i < 2; i++) {
      const box = this.$(`[data-c="${i}"]`);
      if (i >= n) { box.remove(); continue; }
      this.id$(`form${i}`).addEventListener('submit', (e) => { e.preventDefault(); this.sendLine(i); });
      this.$(`[name=line${i}]`).value = i === 0 ? this.chips[0] : 'get anna';
      this.id$(`chips${i}`).replaceChildren(...this.chips.map((c) => {
        const b = make('button', '', c);
        b.type = 'button';
        b.addEventListener('click', () => { this.$(`[name=line${i}]`).value = c; this.sendLine(i); });
        return b;
      }));
      this.id$(`vanish${i}`).hidden = !this.f.two;
      this.id$(`tricky${i}`).hidden = s !== 2;
    }
    this.reset();
  }

  reset() {
    this.model = new Net(Math.min(5, this.stepNo));
    const s = this.stepNo;
    this.model.snap(s <= 1 ? 'One server owns the database files. anna is connected with nc, a tool that sends what you type and shows what comes back. Send a line and read the answer on the wire.'
      : s === 2 ? 'Every answer is lines with a sign in front: . output, ! an error, and an end line, $ or $* or $bye. Try a transaction, a mistake, and the value with a line break.'
        : s === 3 ? 'Two clients, one server. anna opens a transaction; ben reads, then tries to write. Then let anna lose her connection.'
          : s === 4 ? 'Both clients now run ocky -connect: the same shell as before, with ocky*> and the ^, but the work happens on the server.'
            : 'ben sets a value (committed at once), then anna opens a transaction. Then press Ctrl-C on the server and watch it stop in order.');
    this.start(this.model.steps, false);
  }

  sendLine(i) {
    const line = this.$(`[name=line${i}]`).value;
    if (!line.trim()) return;
    this.finish();
    this.start(this.model.send(i, line));
  }
  connect(b) { this.finish(); this.start(this.model.connect(+b.dataset.i)); }
  stop() { this.finish(); this.start(this.model.stop()); }
  serve() { this.finish(); this.start(this.model.start()); }
  vanish(b) { this.finish(); this.start(this.model.vanish(+b.dataset.i)); }
  tricky(b) { this.finish(); this.start(this.model.tricky(+b.dataset.i)); }

  draw({ state, focus }) {
    state.clients.forEach((c, i) => {
      const box = this.$(`[data-c="${i}"]`);
      if (!box) return;
      box.classList.toggle('hot', focus.client === i);
      box.classList.toggle('off', !c.on);
      this.id$(`name${i}`).innerHTML = '';
      this.id$(`name${i}`).append(`Client: ${c.name}`, make('small', '', c.on ? `${this.f.shell ? 'ocky -connect' : 'nc'}, from ${c.addr}` : 'not connected'));
      const con = this.id$(`con${i}`);
      con.replaceChildren(...c.con.flatMap((l) => {
        if (l.sys) return [make('span', 's', l.sys + '\n')];
        if (l.t !== undefined) return [make('span', 'p', l.p), l.t + '\n'];
        if (l.e) return [make('span', 'e', l.e + '\n')];
        if (l.raw) return [make('span', 'r', l.raw + '\n')];
        return [make('span', 'o', l.o + '\n')];
      }));
      if (this.f.shell && c.on && !c.waiting) con.append(make('span', 'p', c.tx ? 'ocky*> ' : 'ocky> '));
      con.scrollTop = con.scrollHeight;
      const w = this.id$(`wire${i}`);
      const last = this.lastWire?.[i] ?? 0;
      w.replaceChildren(...(c.wire.length ? c.wire.map((l, k) => make('li', `${l.up ? 'up' : ''} ${focus.client === i && (focus.up || focus.down) && k >= last ? 'fresh' : ''}`, `${l.up ? '↑ ' : '↓ '}${l.t}`)) : [make('li', 'up', '(nothing sent yet)')]));
      w.scrollTop = w.scrollHeight;
      this.$(`[data-do=connect][data-i="${i}"]`).disabled = c.on;
      this.id$(`vanish${i}`).disabled = !c.on;
      this.$(`[name=line${i}]`).disabled = !c.on;
    });
    if (focus.up) this.lastWire = state.clients.map((c) => c.wire.length - 1);

    this.id$('server').classList.toggle('hot', !!focus.server);
    this.id$('stopBtn').disabled = !state.up;
    this.id$('serveBtn').disabled = state.up;
    this.id$('server').querySelector('h3 small').textContent = state.up ? 'owns the files, listening on port 7070' : 'stopped';
    this.id$('sess').replaceChildren(...(state.clients.some((c) => c.on) ? state.clients.filter((c) => c.on).map((c) => {
      const li = make('li', c.waiting ? 'wait' : '', `goroutine for ${c.name} (${c.addr})`);
      li.append(make('small', '', c.waiting ? 'waiting for the writer lock' : c.tx ? `transaction open: ${c.tx.length ? c.tx.map(([k, v]) => (v === null ? `del ${k}` : `${k}=${v}`)).join(', ') : '(no changes yet)'}` : 'no transaction'));
      return li;
    }) : [make('li', '', 'no clients connected')]));
    const lock = this.id$('lock');
    lock.textContent = state.lock === null ? 'Writer lock: free' : `Writer lock: held by ${state.clients[state.lock].name}`;
    lock.className = `lock ${state.lock === null ? '' : 'held'}`;
    this.id$('db').replaceChildren(...state.db.sort(([a], [b]) => (a < b ? -1 : 1)).map(([k, v]) => {
      const tr = make('tr');
      tr.append(make('td', '', k), make('td', '', v.replaceAll('\n', '⏎')));
      return tr;
    }));
    const log = this.id$('log');
    log.textContent = state.log.join('\n');
    log.scrollTop = log.scrollHeight;
  }
}

customElements.define('ocky-net-demo', NetDemo);
