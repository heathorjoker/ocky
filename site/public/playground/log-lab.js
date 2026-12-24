// <ocky-log-lab brick="2" step="4">: ocky as it was after one step of
// bricks 1 to 3. Type commands, restart ocky, cut the power, damage bytes,
// and watch the map in RAM and the log file on disk.
// The rules live in log-model.js; this file only draws.
import { LogLab, features } from './log-model.js';
import { Player, SAY, make } from './player.js';

const NAMES = 'alice bob carol dave erin gus kate leo mia nora omar pia'.split(' ');
const CITIES = 'rome oslo lima cairo kyoto delhi paris quito accra seoul tunis miami'.split(' ');

const html = `
<div class="card lab">
  <div class="left">
    <form class="bar">
      <label>Command<input name="cmd" maxlength="70" autocomplete="off" autocapitalize="off" spellcheck="false"></label>
      <button class="main">Run</button>
    </form>
    <div class="chips" data-id="chips"></div>
    <p class="error" role="alert"></p>
    <div class="bar">
      <button type="button" data-do="restart">Restart ocky</button>
      <button type="button" class="danger" data-do="cut">Cut the power</button>
      <button type="button" data-do="cutNext" class="danger">Set, and cut the power before fsync</button>
      <button type="button" data-do="reset">Start over</button>
    </div>
    <ol class="console" aria-label="Commands so far"></ol>
  </div>
  <div class="right">
    ${SAY}
    <section>
      <h3>Map <small>in RAM, gone when ocky stops</small></h3>
      <p class="gone" data-id="off">ocky is not running</p>
      <table class="kv"><thead><tr><th>Key</th><th>Value</th></tr></thead><tbody></tbody></table>
    </section>
    <section data-id="disk">
      <h3>Log file <small data-id="fileInfo"></small></h3>
      <p class="tip" data-id="tip"></p>
      <ol class="recs"></ol>
      <div class="legend" data-id="legend"></div>
      <p class="hint" data-id="hint"></p>
    </section>
  </div>
</div>`;

const more = `
.lab { display: grid; }
.left { border-bottom: 1px solid var(--line); min-width: 0; }
.left form { display: grid; grid-template-columns: 1fr auto; }
.left input { width: 100%; }
.left .bar button { flex: 1 1 auto; }
.chips { display: flex; flex-wrap: wrap; gap: 0.35rem; padding: 0 1rem 0.7rem; }
.chips button { min-height: 0; padding: 0.2rem 0.6rem; font: 0.8rem var(--sl-font-mono, monospace), monospace; border-radius: 99px; }
.danger { border-color: #dc2626; }
.right { min-width: 0; }
section { padding: 0.8rem 1rem; border-bottom: 1px solid var(--line); }
section:last-child { border-bottom: 0; }
h3 small { font-weight: 400; font-size: 0.85rem; color: var(--sl-color-text, #555); margin-left: 0.4rem; }
.gone { margin: 0.4rem 0; padding: 1.2rem; text-align: center; border: 2px dashed var(--line); border-radius: 10px; }
.kv { width: 100%; border-collapse: collapse; font-size: 0.88rem; }
.kv th, .kv td { text-align: left; padding: 0.3rem 0.6rem; border-bottom: 1px solid var(--line); }
.kv td { font-family: var(--sl-font-mono, monospace), monospace; color: var(--strong); }
.kv tr.hot td { background: #fde68a; color: #1f2937; }
.kv .none td { color: var(--sl-color-text, #666); font-family: inherit; font-style: italic; }
.console { list-style: none; margin: 0 1rem 1rem; padding: 0.6rem 0.8rem; height: 12rem; overflow: auto; background: #111827; color: #e5e7eb; border-radius: 10px;
  font: 0.8rem/1.55 var(--sl-font-mono, monospace), monospace; overflow-wrap: anywhere; }
.console li::before { content: 'ocky> '; color: #94a3b8; }
.console li.info::before, .console li.cut::before, .console li.warn::before, .console li.nostart::before { content: ''; }
.console b { display: block; font-weight: 400; color: #86efac; white-space: pre-wrap; }
.console .no b { color: #fca5a5; }
.console .info { color: #93c5fd; } .console .cut, .console .nostart { color: #fca5a5; } .console .warn { color: #fcd34d; }
.tip { margin: 0 0 0.6rem; font-size: 0.85rem; }
.recs { list-style: none; margin: 0; padding: 0; display: grid; gap: 0.45rem; }
.recs > li { display: grid; gap: 0.3rem; padding: 0.45rem 0.55rem; border: 1px solid var(--line); border-radius: 9px; }
.recs > li.hot { border-color: #d97706; box-shadow: 0 0 0 2px #d97706; background: none; color: inherit; }
.recs > li.old { opacity: 0.6; }
.recs > li.bad { border: 2px dashed #dc2626; }
.recs > li.drop { border: 2px dashed #dc2626; opacity: 0.55; }
.recs .label { display: flex; gap: 0.6rem; font-size: 0.82rem; color: var(--strong); }
.recs .label small { margin-left: auto; color: var(--sl-color-text, #555); font-size: 0.78rem; }
.recs .text { font-family: var(--sl-font-mono, monospace), monospace; font-size: 0.85rem; color: var(--strong); }
.recs .empty { border: 0; padding: 0.3rem 0; font-size: 0.88rem; }
.cells { display: flex; flex-wrap: wrap; gap: 2px; }
.cells b { min-width: 1.55rem; padding: 0 0.15rem; font: 500 0.72rem/1.9 var(--sl-font-mono, monospace), monospace; text-align: center; color: #1f2937; border-radius: 3px; }
.cells.edit b { cursor: pointer; }
.cells.edit b:hover { outline: 2px solid var(--accent); }
.cells b.hot { box-shadow: inset 0 0 0 2px #d97706; }
.cells b.cache { outline: 2px dashed #d97706; outline-offset: -2px; opacity: 0.8; }
.cells b.dmg { background: #f87171 !important; color: #fff; }
.cells b.torn { background-image: repeating-linear-gradient(45deg, #fecaca 0 4px, #fff0 4px 8px); }
.k-magic, .k-version { background: #c7d2fe; } .k-op { background: #ddd6fe; } .k-torn { background: #fecaca; }
@container (min-width: 50rem) {
  .lab { grid-template-columns: 19rem minmax(0, 1fr); }
  .left { border-bottom: 0; border-right: 1px solid var(--line); display: flex; flex-direction: column; }
  .console { flex: 1 1 12rem; height: auto; max-height: 36rem; }
}
@media (prefers-reduced-motion: no-preference) { .recs > li.hot { animation: in 0.45s ease-out; } @keyframes in { from { transform: translateY(-8px); opacity: 0.3; } } }
`;

const LEGEND = [['magic', 'file header'], ['crc', 'checksum'], ['op', 'op'], ['len', 'length'], ['key', 'key'], ['value', 'value']];

class LogLabDemo extends Player {
  connectedCallback() {
    if (this.shadowRoot) return;
    this.setup(html, more);
    this.f = features(this.brick, this.stepNo);
    this.$('form').addEventListener('submit', (e) => { e.preventDefault(); this.cmd(); });
    this.$('.recs').addEventListener('click', (e) => {
      const at = e.target.dataset?.at;
      if (at !== undefined && this.f.edit && e.target.closest('.edit')) this.flip(+at);
    });
    this.$('.recs').addEventListener('pointerover', (e) => {
      if (e.target.dataset?.name) this.id$('hint').textContent = `Byte ${e.target.dataset.at}: ${e.target.dataset.name}${this.f.edit ? '. Click to change it.' : ''}`;
    });
    this.id$('chips').addEventListener('click', (e) => {
      const b = e.target.closest('button');
      if (b) { this.$('[name=cmd]').value = b.textContent; this.cmd(); }
    });
    const legend = LEGEND.filter(([k]) => (k !== 'magic' || this.f.header) && (k !== 'crc' || this.f.crc));
    this.id$('legend').innerHTML = legend.map(([k, t]) => `<span><i class="k-${k}"></i>${t}</span>`).join('');
    this.reset();
  }

  reset() {
    this.model = new LogLab(this.brick, this.stepNo);
    this.n = 0;
    this.error('');
    // A few records to start with, so there is something to look at.
    if (this.brick > 1 || this.stepNo > 1) {
      for (const [k, v] of [['alice', 'rome'], ['bob', 'oslo']]) this.model.set(k, v);
      this.n = 2;
    }
    this.model.steps = [];
    this.model.snap(this.intro());
    this.start(this.model.steps, false);
    this.suggest();
  }

  intro() {
    const f = this.f;
    if (!f.file) return this.brick === 1 && this.stepNo === 1 ? 'An empty map. Type set alice rome, or click a command below.' : 'Two keys are in the map. Try a command, then press Restart ocky.';
    if (!f.bytes) return 'Every change now also goes into a log file. Set a key, then restart ocky: the map is empty, but the file still remembers.';
    if (!f.replay) return 'The log now holds bytes. Point at a byte to see what it means. Restart ocky: the file keeps its records, but nothing reads them yet.';
    if (!f.sync) return 'Restart ocky and watch it read the log from the start to rebuild the map.';
    if (!f.edit) return 'A set now waits for fsync before it answers OK. Cut the power in the middle of one, then start ocky again.';
    if (!f.crc) return 'Click a byte in the file to change it, like a disk error would, then restart. Or cut the power during a set.';
    if (!f.header) return 'Every record now starts with a checksum. Damage a byte and restart: ocky notices.';
    if (!f.recover) return 'The file now starts with "OCKY" and a version. Change one of those letters and restart.';
    return 'Cut the power during a set: ocky drops the half record and starts. Then damage a byte in the middle of the file and see it refuse.';
  }

  suggest() {
    const n = this.n++;
    this.$('[name=cmd]').value = `set ${NAMES[n % NAMES.length]} ${CITIES[(n * 5) % CITIES.length]}`;
    const k = NAMES[Math.max(0, (n - 1)) % NAMES.length];
    const chips = [`set ${NAMES[n % NAMES.length]} ${CITIES[(n * 5) % CITIES.length]}`, `get ${k}`, `set ${k} berlin`, `del ${k}`, 'count'];
    if (this.f.keys) chips.push('keys');
    this.id$('chips').replaceChildren(...chips.map((c) => { const b = make('button', '', c); b.type = 'button'; return b; }));
  }

  error(t) {
    this.$('.error').textContent = t;
  }

  cmd() {
    const line = this.$('[name=cmd]').value.trim();
    if (!line) return this.error('Type a command first, like set alice rome.');
    if (!this.model.on) return this.error('ocky is not running. Press Start ocky first.');
    const [c, k, ...v] = line.split(/\s+/);
    const problem = /^(set|get|del)$/i.test(c) ? this.model.check(k ?? '', v.join(' ')) : '';
    if (problem) return this.error(problem);
    this.error('');
    this.finish();
    this.start(this.model.run(line));
    if (/^set\s/i.test(line)) this.suggest();
  }

  restart() {
    this.finish();
    this.error('');
    if (this.model.on) {
      this.model.console.push({ note: 'ocky stops', kind: 'info' });
    }
    this.start(this.model.start());
  }

  // Cut the power at the moment shown on screen, even half way through a set.
  cut() {
    this.pause();
    this.error('');
    const at = this.now.state;
    if (!at.on) return this.error('ocky is already off. Press Start ocky.');
    this.start(this.model.crash(at), false);
  }

  cutNext() {
    if (!this.model.on) return this.error('ocky is not running. Press Start ocky first.');
    this.finish();
    const line = this.$('[name=cmd]').value.trim();
    const set = /^set\s+\S+\s+\S/i.test(line) ? line : `set ${NAMES[this.n % NAMES.length]} paris`;
    const steps = this.model.run(set);
    const at = steps.findIndex((s) => s.focus.cache);
    this.suggest();
    const crash = this.model.crash(steps[at].state);
    this.start([...steps.slice(0, at + 1), ...crash]);
  }

  flip(at) {
    this.finish();
    this.start(this.model.flip(at), false);
  }

  draw({ state, focus }) {
    const f = this.f;
    this.$('[data-do=cut]').hidden = !f.sync;
    this.$('[data-do=cutNext]').hidden = !f.sync;
    const restart = this.$('[data-do=restart]');
    restart.textContent = state.on ? 'Restart ocky' : 'Start ocky';
    this.$('form button').disabled = !state.on;

    // console
    const con = this.$('.console');
    con.replaceChildren(...state.console.map((c) => {
      if (c.note) return make('li', c.kind === 'no' ? 'nostart' : c.kind, `— ${c.note} —`);
      const li = make('li', c.kind === 'no' ? 'no' : '', c.line);
      if (c.answer !== undefined) li.append(make('b', '', c.answer));
      return li;
    }));
    con.scrollTop = con.scrollHeight;

    // map
    this.id$('off').hidden = state.on;
    const table = this.$('.kv');
    table.hidden = !state.on;
    const body = this.$('.kv tbody');
    if (!state.map.length) {
      const tr = make('tr', 'none');
      tr.append(make('td', '', 'empty'), make('td'));
      body.replaceChildren(tr);
    } else {
      body.replaceChildren(...state.map.map(([k, v]) => {
        const tr = make('tr', focus.key === k ? 'hot' : '');
        tr.append(make('td', '', k), make('td', '', v));
        return tr;
      }));
    }

    // file
    this.id$('disk').hidden = !f.file;
    if (f.file) this.drawFile(state, focus);
  }

  drawFile(state, focus) {
    const f = this.f;
    const list = this.$('.recs');
    if (!f.bytes) {
      this.id$('fileInfo').textContent = `on disk, ${state.file.length} ${state.file.length === 1 ? 'line' : 'lines'}`;
      this.id$('tip').textContent = 'The idea first: a line for every change, always added at the end. Step 2 turns each line into exact bytes.';
      list.replaceChildren(...(state.file.length ? state.file.map((l, i) => {
        const li = make('li', focus.rec === i ? 'hot' : '');
        li.append(make('span', 'text', l.text));
        return li;
      }) : [make('li', 'empty', 'empty file')]));
      this.id$('legend').hidden = true;
      return;
    }
    const lab = new LogLab(this.brick, this.stepNo);
    lab.file = state.file;
    const parsed = lab.parse();
    const parts = lab.parts(parsed);
    const damaged = new Set(state.damaged);
    const unsynced = state.file.length - state.synced;
    this.id$('fileInfo').textContent = `on disk, ${state.file.length} bytes${unsynced ? `, ${unsynced} of them not synced yet` : ''}`;
    this.id$('tip').textContent = f.edit ? 'Each box is one byte. Click a byte to damage it, then restart ocky.' : 'Each box is one byte, in hexadecimal; letters are shown as letters. Point at one to see what it is.';

    // later records with the same key make earlier ones old
    const latest = new Map();
    parsed.records.forEach((r, n) => r.key !== undefined && latest.set(r.key, n));

    const rows = [];
    const lit = (i) => focus.from !== undefined && i >= focus.from && i < (focus.to ?? state.file.length);
    const cells = (from, to) => {
      const box = make('div', `cells ${f.edit ? 'edit' : ''}`);
      for (let i = from; i < to; i++) {
        const p = parts[i] ?? { kind: 'torn', name: 'unreadable' };
        const v = state.file[i];
        const isText = p.kind === 'key' || p.kind === 'value' || p.kind === 'magic';
        const b = make('b', `k-${p.kind} ${lit(i) ? 'hot' : ''} ${i >= state.synced ? 'cache' : ''} ${damaged.has(i) ? 'dmg' : ''} ${p.torn ? 'torn' : ''}`,
          isText && v >= 32 && v < 127 ? String.fromCharCode(v) : v.toString(16).padStart(2, '0'));
        b.dataset.at = i;
        b.dataset.name = `${p.name}${i >= state.synced ? ', not synced yet' : ''}${damaged.has(i) ? ', changed by hand' : ''}`;
        box.append(b);
      }
      return box;
    };
    if (parsed.header) {
      const li = make('li', focus.from === 0 && focus.to === 8 ? 'hot' : '');
      const label = make('div', 'label', `File header`);
      label.append(make('small', '', `bytes 0 to ${parsed.header.end - 1}`));
      li.append(label, cells(0, parsed.header.end));
      rows.push(li);
    }
    parsed.records.forEach((r, n) => {
      const bad = r.torn || (f.crc && !r.crcOk);
      const old = f.keys && !bad && latest.get(r.key) !== n;
      const hot = focus.rec === n || (focus.from !== undefined && focus.from === r.start);
      const cls = [hot ? 'hot' : '', old ? 'old' : '', bad || (focus.refuse && focus.from === r.start) ? 'bad' : '', focus.drop && focus.from === r.start ? 'drop' : ''];
      const li = make('li', cls.join(' '));
      const what = r.torn ? 'unfinished record' : r.op === 1 ? `set ${r.key} = ${r.value}` : r.op === 2 ? `delete ${r.key}` : `op ${r.op}?`;
      const label = make('div', 'label', what);
      label.append(make('small', '', `${old ? 'replaced later · ' : ''}${bad && !r.torn ? 'checksum wrong · ' : ''}bytes ${r.start} to ${r.end - 1}`));
      li.append(label, cells(r.start, r.end));
      rows.push(li);
    });
    if (!rows.length) rows.push(make('li', 'empty', 'empty file'));
    list.replaceChildren(...rows);
    this.id$('legend').hidden = false;
  }
}

customElements.define('ocky-log-lab', LogLabDemo);
