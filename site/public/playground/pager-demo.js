// <ocky-pager-demo step="1..4">: brick 4's pager with tiny pages. Write and
// read pages by number, add pages, damage bytes and cut the power.
// The rules live in pager-model.js; this file only draws.
import { PagerLab, features } from './pager-model.js';
import { Player, SAY, make } from './player.js';

const html = `
<div class="card">
  <form class="bar">
    <label>Page<select name="page"></select></label>
    <label>Text<input name="text" maxlength="80" value="new text" autocomplete="off" spellcheck="false"></label>
    <button class="main">Write page</button>
    <button type="button" data-do="read">Read page</button>
    <button type="button" data-do="allocate">Add a page</button>
  </form>
  <div class="bar">
    <button type="button" data-do="reopen">Open the file again</button>
    <button type="button" class="danger" data-do="crashWrite">Write, and cut the power half way</button>
    <button type="button" class="danger" data-do="crashAllocate">Add a page, and cut the power half way</button>
    <label>Page size<select name="size"><option value="32">32 bytes</option><option value="64" selected>64 bytes</option><option value="128">128 bytes</option></select></label>
    <button type="button" data-do="reset">Start over</button>
  </div>
  <p class="error" role="alert"></p>
  ${SAY}
  <div class="file">
    <h3>The file <small data-id="info"></small></h3>
    <p class="tip" data-id="tip"></p>
    <ol class="pages"></ol>
    <div class="legend" data-id="legend"></div>
    <p class="hint" data-id="hint"></p>
  </div>
</div>`;

const more = `
.danger { border-color: #dc2626; }
.file { padding: 0.9rem 1rem 1rem; }
h3 small { font-weight: 400; font-size: 0.85rem; margin-left: 0.4rem; color: var(--sl-color-text, #555); }
.tip { margin: 0 0 0.6rem; font-size: 0.86rem; }
.pages { list-style: none; margin: 0; padding: 0; display: grid; gap: 0.5rem; }
.pages > li { border: 1px solid var(--line); border-radius: 10px; padding: 0.45rem 0.55rem; }
.pages > li.hot { border-color: #d97706; box-shadow: 0 0 0 2px #d97706; background: none; color: inherit; }
.pages > li.bad { border: 2px dashed #dc2626; }
.pages > li.partial { border: 2px dashed #d97706; }
.pages .label { display: flex; gap: 0.6rem; font-size: 0.84rem; color: var(--strong); margin-bottom: 0.3rem; }
.pages .label small { margin-left: auto; font-size: 0.78rem; color: var(--sl-color-text, #555); }
.bytes { grid-template-columns: repeat(16, minmax(0, 1fr)); }
.bytes b { cursor: default; }
.bytes.edit b { cursor: pointer; } .bytes.edit b:hover { outline: 2px solid var(--accent); }
.bytes b.dmg { background: #f87171 !important; color: #fff; }
.bytes b.drop { opacity: 0.4; text-decoration: line-through; }
.k-zero { background: var(--soft); color: #94a3b8; } .k-data { background: #bbf7d0; }
.k-magic, .k-version, .k-psize { background: #c7d2fe; }
@container (min-width: 40rem) { .bytes { grid-template-columns: repeat(32, minmax(0, 1fr)); } }
@media (prefers-reduced-motion: no-preference) { .pages > li.hot { animation: in 0.4s ease-out; } @keyframes in { from { transform: translateY(-6px); } } }
`;

class PagerDemo extends Player {
  connectedCallback() {
    if (this.shadowRoot) return;
    this.setup(html, more);
    this.f = features(this.stepNo);
    this.$('form').addEventListener('submit', (e) => { e.preventDefault(); this.write(); });
    this.$('[name=size]').addEventListener('change', () => this.reset());
    this.$('.pages').addEventListener('click', (e) => {
      if (e.target.dataset.at !== undefined && this.f.header) { this.finish(); this.start(this.model.flip(+e.target.dataset.at), false); }
    });
    this.$('.pages').addEventListener('pointerover', (e) => {
      if (e.target.dataset.name) this.id$('hint').textContent = `File byte ${e.target.dataset.at}: ${e.target.dataset.name}${this.f.header ? '. Click to damage it.' : ''}`;
    });
    const legend = [['magic', 'header page'], ['data', 'data'], ['zero', 'zero'], ['crc', 'checksum']].filter(([k]) => (k !== 'magic' || this.f.header) && (k !== 'crc' || this.f.crc));
    this.id$('legend').innerHTML = legend.map(([k, t]) => `<span><i class="k-${k}"></i>${t}</span>`).join('');
    this.reset();
  }

  reset() {
    this.model = new PagerLab(this.stepNo, +this.$('[name=size]').value);
    this.error('');
    this.model.snap(this.f.crc ? 'Every page now ends with a 4-byte checksum. Damage a byte, or cut the power during a write, then read or open again.'
      : this.f.header ? 'Page 0 is now the file header. Look at its bytes, then damage one and open the file again.'
      : this.f.allocate ? 'Write, read and add pages. Writing past the end is refused: only Add a page makes the file longer.'
      : 'This file is cut into pages of the same size. Write text into a page and see exactly which bytes change.');
    this.start(this.model.steps, false);
  }

  error(t) {
    this.$('.error').textContent = t;
  }
  page() {
    return +this.$('[name=page]').value;
  }
  guard(id = this.page()) {
    const p = this.model.check(id);
    this.error(p);
    return !p;
  }
  write() {
    this.finish();
    if (this.guard()) this.start(this.model.write(this.page(), this.$('[name=text]').value));
  }
  read() {
    this.finish();
    if (this.guard()) this.start(this.model.read(this.page()));
  }
  allocate() {
    this.finish();
    if (!this.model.open) return this.error('The file is not open. Press Open the file again.');
    if (this.model.count >= 8) return this.error('Eight pages are enough here. Press Start over to begin again.');
    this.error('');
    this.start(this.model.allocate());
  }
  reopen() {
    this.finish();
    this.error('');
    this.start(this.model.reopen());
  }
  crashWrite() {
    this.finish();
    const id = this.page();
    if (id === 0) return this.error('Choose a data page: page 0 cannot be written directly.');
    if (this.guard(id)) this.start(this.model.crashWrite(id, this.$('[name=text]').value || 'brand new text'), false);
  }
  crashAllocate() {
    this.finish();
    if (!this.model.open) return this.error('The file is not open. Press Open the file again.');
    this.error('');
    this.start(this.model.crashAllocate(), false);
  }

  draw({ state, focus }) {
    const f = this.f;
    for (const [k, on] of [['allocate', f.allocate], ['reopen', f.header || f.allocate], ['crashWrite', f.crc], ['crashAllocate', f.crc]]) this.$(`[data-do=${k}]`).hidden = !on;
    const lab = new PagerLab(this.stepNo, state.size);
    lab.bytes = state.bytes;
    const parts = lab.parts();
    const count = Math.ceil(state.bytes.length / state.size);
    const sel = this.$('[name=page]');
    const keep = sel.value;
    sel.replaceChildren(...Array.from({ length: Math.floor(state.bytes.length / state.size) }, (_, i) => new Option(i === 0 && f.header ? '0 (header)' : String(i), i)));
    sel.value = focus.page !== undefined && focus.page < sel.options.length ? focus.page : keep && +keep < sel.options.length ? keep : f.header ? 1 : 0;

    this.id$('info').textContent = `${state.bytes.length} bytes = ${Math.floor(state.bytes.length / state.size)} pages × ${state.size}${state.bytes.length % state.size ? ` + ${state.bytes.length % state.size} stray bytes` : ''}${state.open ? '' : ' · not open'}`;
    this.id$('tip').textContent = `Page N starts at byte N × ${state.size}.${f.crc ? ` Callers get ${lab.usable} usable bytes; the pager keeps the last 4 for the checksum.` : ''}`;
    const damaged = new Set(state.damaged);
    const lit = (i) => focus.from !== undefined && i >= focus.from && i < focus.to;
    this.$('.pages').replaceChildren(...Array.from({ length: count }, (_, id) => {
      const from = id * state.size, to = Math.min(state.bytes.length, from + state.size);
      const partial = to - from < state.size;
      const bad = (focus.bad || focus.torn) && focus.page === id || (f.crc && !partial && !lab.pageOk(id));
      const li = make('li', `${focus.page === id ? 'hot' : ''} ${bad ? 'bad' : ''} ${partial ? 'partial' : ''}`);
      const label = make('div', 'label', partial ? 'Unfinished page' : id === 0 && f.header ? 'Page 0, the header' : `Page ${id}`);
      label.append(make('small', '', `bytes ${from} to ${to - 1}${bad && f.crc ? ' · checksum wrong' : ''}`));
      const grid = make('div', `bytes ${f.header ? 'edit' : ''}`);
      for (let i = from; i < to; i++) {
        const p = parts[i];
        const v = state.bytes[i];
        const text = (p.kind === 'data' || p.kind === 'magic') && v >= 32 && v < 127;
        const b = make('b', `k-${p.kind} ${lit(i) ? 'hot' : ''} ${damaged.has(i) ? 'dmg' : ''} ${focus.drop && lit(i) ? 'drop' : ''}`, text ? String.fromCharCode(v) : v.toString(16).padStart(2, '0'));
        b.dataset.at = i;
        b.dataset.name = p.name;
        grid.append(b);
      }
      li.append(label, grid);
      return li;
    }));
  }
}

customElements.define('ocky-pager-demo', PagerDemo);
