// <ocky-pages-playground>: insert and delete records, watch a page fill up
// and the page file grow. The rules live in pages-model.js; this file only
// draws and animates.
import { PageFile, describe, HEADER, SLOT } from './pages-model.js';
import { css } from './style.js';

const SIZES = [
  [64, '64 bytes'],
  [96, '96 bytes'],
  [128, '128 bytes'],
  [256, '256 bytes'],
  [4096, '4096 bytes (real ocky)'],
];
const NAMES = 'carol dave erin gus frank mia bo kate hugo ivy jon leo nora omar pia quinn rosa sam tara uma vic wes yan zoe'.split(' ');
const CITIES = 'lima cairo oslo bern madrid delhi rome kyoto accra seoul tunis miami quito'.split(' ');
const START = ['alice=rome', 'bob=paris'];
const MAX_PAGES = 24;

const more = `
input { width: 14rem; max-width: 100%; }
.file { border-bottom: 1px solid var(--line); padding: 0.9rem 1rem; }
.file p { margin: 0 0 0.6rem; font-size: 0.88rem; }
.pages { display: grid; grid-template-columns: repeat(auto-fill, minmax(8.2rem, 1fr)); gap: 0.5rem; }
.pages button { display: grid; gap: 0.3rem; text-align: left; padding: 0.5rem 0.6rem; font-size: 0.85rem; min-height: 0; }
.pages button[aria-pressed=true] { box-shadow: 0 0 0 2px var(--strong); border-color: var(--strong); }
.pages button.hot { border-color: #d97706; box-shadow: 0 0 0 3px #d97706; }
.pages small { font-size: 0.75rem; color: var(--sl-color-text, #555); }
.pages .strip { margin: 0; height: 12px; }
.page-view { padding: 0.9rem 1rem 1rem; }
.page-view > p { margin: 0 0 0.6rem; font-size: 0.88rem; }
.bytes { position: relative; }
.bytes b { position: relative; }
.k-empty { background: #e0f2fe; color: #64748b; outline: 1px dashed #64748b; outline-offset: -1px; }
.k-hole { background: repeating-linear-gradient(45deg, #fecaca 0 4px, #fee2e2 4px 8px); text-decoration: line-through; }
.bytes b.k-hole { color: #7f1d1d; }
.bytes b.zero { color: var(--sl-color-text, #555); }
.bytes b.stale { opacity: 0.45; }
table { width: 100%; border-collapse: collapse; font-size: 0.88rem; margin-top: 0.9rem; }
caption { text-align: left; font-weight: 600; color: var(--strong); padding-bottom: 0.3rem; }
th, td { text-align: left; padding: 0.3rem 0.5rem; border-bottom: 1px solid var(--line); }
td { color: var(--strong); } td:nth-child(3) { font-family: var(--sl-font-mono, monospace), monospace; overflow-wrap: anywhere; }
td:last-child { text-align: right; white-space: nowrap; }
td button { min-height: 0; padding: 0.15rem 0.55rem; font-size: 0.82rem; }
tr.hot { background: #fde68a; } tr.hot td { color: #1f2937; }
.rows { max-height: 20rem; overflow: auto; }
`;

const LEGEND = [['head', 'page header'], ['slot', 'slot'], ['empty', 'empty slot'], ['free', 'gap (free)'], ['key', 'record'], ['value', 'next record'], ['hole', 'hole'], ['crc', 'checksum']];

const html = `
<div class="card">
  <form class="bar" style="padding-bottom:0.6rem">
    <label>Record<input name="record" maxlength="60" autocomplete="off" autocapitalize="off" spellcheck="false"></label>
    <button class="main">Insert</button>
    <button type="button" data-do="five">Add 5 records</button>
  </form>
  <div class="bar">
    <label>Page size<select name="size"></select></label>
    <button type="button" data-do="reset">Start over</button>
  </div>
  <p class="error" role="alert"></p>
  <div class="say">
    <p aria-live="polite"></p>
    <div class="ctl">
      <button type="button" data-do="back">Back</button>
      <button type="button" data-do="play">Play</button>
      <button type="button" data-do="next">Next</button>
      <span data-id="count"></span>
      <select name="speed" aria-label="Animation speed"><option value="0.6">Slow</option><option value="1" selected>Normal</option><option value="2">Fast</option></select>
    </div>
  </div>
  <div class="file">
    <h3>The file</h3>
    <p data-id="file"></p>
    <div class="pages"></div>
  </div>
  <div class="page-view">
    <h3 data-id="title"></h3>
    <p data-id="room"></p>
    <div class="strip" data-id="strip" aria-hidden="true"></div>
    <div class="bytes" aria-hidden="true"></div>
    <div class="legend"></div>
    <p class="hint" data-id="hint" style="margin:0.4rem 0 0"></p>
    <div class="rows"></div>
    <button type="button" data-do="tidy" style="margin-top:0.8rem">Compact this page</button>
  </div>
</div>`;

const make = (tag, className = '', text = '') => {
  const e = document.createElement(tag);
  e.className = className;
  e.textContent = text;
  return e;
};
const calm = () => matchMedia('(prefers-reduced-motion: reduce)').matches;

function strip(part) {
  const runs = [];
  for (const p of part) {
    if (runs.at(-1)?.kind === p.kind) runs.at(-1).n++;
    else runs.push({ kind: p.kind, n: 1 });
  }
  return runs.map((r) => {
    const i = make('i', `k-${r.kind}`);
    i.style.flex = `${r.n} 0 0`;
    return i;
  });
}

class PagesPlayground extends HTMLElement {
  connectedCallback() {
    if (this.shadowRoot) return;
    const root = this.attachShadow({ mode: 'open' });
    root.innerHTML = `<style>${css}${more}</style>${html}`;
    this.$ = (s) => root.querySelector(s);
    this.id$ = (s) => root.querySelector(`[data-id=${s}]`);
    for (const [v, t] of SIZES) this.$('[name=size]').add(new Option(t, v));
    this.$('.legend').innerHTML = LEGEND.map(([k, t]) => `<span><i class="k-${k}"></i>${t}</span>`).join('');
    this.$('form').addEventListener('submit', (e) => { e.preventDefault(); this.insert(); });
    this.$('[name=size]').addEventListener('change', () => this.reset());
    root.addEventListener('click', (e) => {
      const b = e.target.closest('button');
      if (!b) return;
      if (b.dataset.do) this[b.dataset.do]();
      else if (b.dataset.page) { this.selected = +b.dataset.page; this.draw(false); }
      else if (b.dataset.act) this.act(b.dataset.act, +b.dataset.slot);
    });
    this.$('.bytes').addEventListener('pointerover', (e) => {
      if (e.target.dataset.name) this.id$('hint').textContent = `Byte ${e.target.dataset.at}: ${e.target.dataset.name}`;
    });
    this.reset();
  }

  disconnectedCallback() {
    this.pause();
  }

  // --- commands ---------------------------------------------------------

  reset() {
    const size = +this.$('[name=size]').value;
    this.model = new PageFile(size);
    this.suggestion = 0;
    for (const r of START) this.model.insert(r);
    this.error('');
    this.selected = 1;
    this.rest(`A new file: page 0 describes the file, and page 1 holds two records. Insert more and watch page 1 fill up from both ends.`);
    this.suggest();
  }

  rest(text, focus = {}) {
    this.model.steps = [];
    this.model.step(text, focus);
    this.start(this.model.steps);
  }

  suggest() {
    const n = this.suggestion++;
    this.$('[name=record]').value = `${NAMES[n % NAMES.length]}=${CITIES[n % CITIES.length]}`;
  }

  full() {
    if (this.model.pages.length < MAX_PAGES) return false;
    this.error(`That’s ${MAX_PAGES} pages, enough for this drawing. Press Start over to begin again.`);
    return true;
  }

  insert() {
    const text = this.$('[name=record]').value.trim();
    if (!text) return this.error('Type a record first, like dave=cairo.');
    const problem = this.model.check(text);
    if (problem) return this.error(problem);
    if (this.full()) return;
    this.error('');
    this.start(this.model.insert(text), true);
    this.suggest();
  }

  five() {
    if (this.full()) return;
    this.error('');
    const before = this.model.pages.length;
    this.suggestion--; // the record shown in the form is not used yet
    for (let n = 0; n < 5; n++) {
      this.suggest();
      this.model.insert(this.$('[name=record]').value);
    }
    this.suggest();
    const added = this.model.pages.length - before;
    this.selected = this.model.pages.length;
    this.rest(`Added 5 records at once. ${added ? `The file grew by ${added} page${added === 1 ? '' : 's'}.` : 'They all fit in pages that were already there, so the file did not grow.'}`);
  }

  act(what, slot) {
    // Buttons act on the newest state, so leave any half-played steps.
    this.error('');
    this.start(what === 'read' ? this.model.read(this.selected, slot) : this.model.remove(this.selected, slot), true);
  }

  tidy() {
    this.error('');
    this.start(this.model.compact(this.selected), true);
  }

  error(text) {
    this.$('.error').textContent = text;
  }

  // --- playing steps ----------------------------------------------------

  start(steps, play) {
    this.steps = steps;
    this.i = 0;
    this.pause();
    this.draw();
    if (play) this.play(true);
  }
  get last() {
    return this.i === this.steps.length - 1;
  }
  go(i) {
    this.i = Math.max(0, Math.min(this.steps.length - 1, i));
    this.draw();
  }
  back() { this.pause(); this.go(this.i - 1); }
  next() { this.pause(); this.go(this.i + 1); }

  play(force) {
    if (this.timer && force !== true) return this.pause();
    if (this.last) {
      if (force === true) return this.pause();
      this.go(0);
    }
    const tick = () => {
      this.timer = setTimeout(() => {
        this.go(this.i + 1);
        if (this.last) this.pause();
        else tick();
      }, Math.max(1900, this.steps[this.i].text.length * 42) / this.speed());
    };
    tick();
    this.controls();
  }
  pause() {
    clearTimeout(this.timer);
    this.timer = null;
    if (this.steps) this.controls();
  }
  speed() {
    return +this.$('[name=speed]').value;
  }
  controls() {
    const many = this.steps.length > 1;
    this.$('[data-do=back]').disabled = this.i === 0;
    this.$('[data-do=next]').disabled = this.last;
    this.$('[data-do=play]').disabled = !many;
    this.$('[data-do=play]').textContent = this.timer ? 'Pause' : this.last && many ? 'Replay' : 'Play';
    this.id$('count').textContent = `Step ${this.i + 1} of ${this.steps.length}`;
    // Reading and deleting need the finished page, not a half-way step.
    this.shadowRoot.querySelectorAll('[data-act], [data-do=tidy]').forEach((b) => { b.disabled = !this.last; });
  }

  // --- drawing ----------------------------------------------------------

  draw(follow = true) {
    const { text, focus, state } = this.steps[this.i];
    if (follow && focus.page) this.selected = focus.page;
    if (this.selected > state.pages.length) this.selected = state.pages.length;
    this.$('.say p').textContent = text;
    this.drawFile(state, focus);
    this.drawPage(state, focus);
    this.controls();
  }

  drawFile(state, focus) {
    const count = state.pages.length + 1;
    this.id$('file').textContent = `${count} pages × ${state.pageSize} bytes = ${state.size} bytes. Page N starts at byte N × ${state.pageSize}. This playground puts a record in the first page with room. In ocky, that choice is made by the layer above, which will be the B+ tree.`;
    const list = this.$('.pages');
    const had = list.children.length;
    const focused = this.shadowRoot.activeElement?.dataset.page;
    list.replaceChildren(
      ...Array.from({ length: count }, (_, id) => {
        const b = make('button', focus.page === id ? 'hot' : '');
        b.type = 'button';
        b.dataset.page = id;
        b.setAttribute('aria-pressed', this.selected === id);
        const bar = make('span', 'strip');
        bar.append(...strip(describe(state, id, focus.page === id ? focus.pending : null).part));
        b.append(make('span', '', id ? `Page ${id}` : 'Page 0, header'), bar, make('small', '', state.changed === id ? 'changed in RAM' : `from byte ${id * state.pageSize}`));
        return b;
      }),
    );
    if (focused !== undefined) list.children[focused]?.focus();
    if (focus.added && had < count && !calm()) {
      list.lastChild.animate([{ transform: 'translateX(40px)', opacity: 0 }, { transform: 'none', opacity: 1 }], { duration: 700 / this.speed(), easing: 'ease-out' });
    }
  }

  drawPage(state, focus) {
    const id = this.selected;
    const here = focus.page === id;
    const d = describe(state, id, here ? focus.pending : null);
    this.id$('title').textContent = id ? `Inside page ${id}` : 'Inside page 0, the file header';
    const live = d.slots.filter((s) => !s.empty);
    const used = live.reduce((n, s) => n + s.len, 0);
    this.id$('room').textContent = id
      ? `${state.pageSize} bytes: page header ${HEADER}, slots ${d.slots.length * SLOT}, gap ${d.gap}, records ${used}, holes ${d.holes}, checksum 4.`
      : 'It belongs to the pager and never holds records. It lets ocky recognise its own files and refuse a file made with another page size.';
    if (id && !d.slots.length && !d.gap) this.id$('room').textContent = `${state.pageSize} bytes: all zeros, plus the checksum.`;
    this.id$('strip').replaceChildren(...strip(d.part));
    this.drawBytes(state, d, focus, here);

    const rows = this.$('.rows');
    rows.hidden = !id || !d.slots.length;
    const table = make('table');
    table.append(make('caption', '', `Records in page ${id}`));
    const head = table.createTHead().insertRow();
    for (const t of ['Slot', 'Points to', 'Record', '']) head.append(make('th', '', t));
    const body = table.createTBody();
    for (const s of d.slots) {
      const row = body.insertRow();
      const hot = here && (focus.slot === s.i || focus.onlySlot === s.i || focus.emptied === s.i);
      row.className = hot ? 'hot' : '';
      for (const t of [s.i, s.empty ? '(0, 0)' : `offset ${s.off}, ${s.len} B`, s.empty ? 'empty' : s.text]) row.append(make('td', '', t));
      const cell = row.insertCell();
      if (s.empty) continue;
      for (const [act, t] of [['read', 'Read'], ['delete', 'Delete']]) {
        const b = make('button', '', t);
        b.type = 'button';
        b.dataset.act = act;
        b.dataset.slot = s.i;
        b.setAttribute('aria-label', `${t} ${s.text}`);
        cell.append(b, ' ');
      }
    }
    rows.replaceChildren(table);
    const hotRow = rows.querySelector('.hot');
    if (hotRow) rows.scrollTop = hotRow.offsetTop - rows.clientHeight / 2;
    this.$('[data-do=tidy]').hidden = !id;
    this.$('.legend').hidden = !id; // page 0 has parts of its own
  }

  drawBytes(state, d, focus, here) {
    const grid = this.$('.bytes');
    const small = state.pageSize <= 256;
    grid.hidden = !small;
    this.id$('hint').textContent = small ? 'Click a page in the file to look inside it. Point at a byte to see what it means.' : 'Choose a smaller page size to see every byte.';
    if (!small) return grid.replaceChildren();

    // Remember where each record byte was, so it can slide to its new place.
    const was = new Map();
    const same = grid.dataset.page === String(this.selected);
    if (same) for (const b of grid.children) if (b.dataset.move) was.set(b.dataset.move, [b.offsetLeft, b.offsetTop, b.textContent]);
    const before = same ? [...grid.children].map((b) => b.textContent) : [];
    grid.dataset.page = this.selected;

    const lit = (p) => {
      if (!here) return false;
      if (p.pending) return true;
      if (focus.slot !== undefined && (p.record === focus.slot || p.slot === focus.slot)) return true;
      if (focus.onlySlot !== undefined && p.slot === focus.onlySlot) return true;
      if (focus.emptied !== undefined && p.slot === focus.emptied) return true;
      return focus.part !== undefined && (p.kind === focus.part);
    };
    grid.replaceChildren(
      ...d.part.map((p, i) => {
        const b = make('b', `k-${p.kind} ${lit(p) ? 'hot' : ''} ${p.zero ? 'zero' : ''} ${p.stale ? 'stale' : ''}`);
        b.dataset.at = i;
        b.dataset.name = p.name;
        if (p.id?.[0] === 'r') b.dataset.move = `${p.id}:${p.i}`;
        const v = d.buf[i];
        b.textContent =
          p.kind === 'crc' ? (p.stale ? '?' : v.toString(16).padStart(2, '0'))
          : p.kind === 'free' ? (p.zero ? '0' : '')
          : p.text ? (v >= 32 && v < 127 ? String.fromCharCode(v) : v.toString(16).padStart(2, '0'))
          : v;
        return b;
      }),
    );
    if (!same || calm()) return;
    const duration = 800 / this.speed();
    [...grid.children].forEach((b, i) => {
      const old = b.dataset.move && was.get(b.dataset.move);
      if (old) {
        const [dx, dy] = [old[0] - b.offsetLeft, old[1] - b.offsetTop];
        if (!dx && !dy) return;
        b.style.zIndex = 1;
        b.animate([{ transform: `translate(${dx}px, ${dy}px)` }, { transform: 'none' }], { duration, easing: 'ease-in-out' });
      } else if (b.dataset.move && here && focus.pending) {
        b.style.zIndex = 1;
        b.animate([{ transform: 'translateY(-70px)', opacity: 0 }, { transform: 'none', opacity: 1 }], { duration: duration * 0.7, delay: d.part[i].i * 35, fill: 'backwards', easing: 'ease-out' });
      } else if (before[i] !== b.textContent && b.textContent) {
        b.animate([{ background: '#f59e0b' }, {}], { duration: duration * 1.4 });
      }
    });
  }
}

customElements.define('ocky-pages-playground', PagesPlayground);
