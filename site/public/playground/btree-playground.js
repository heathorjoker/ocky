// <ocky-btree-playground>: type keys, watch pages fill and split.
// The rules live in btree-model.js; this file only draws and animates.
import { Tree, LogStore, encodePage, OVERHEAD, SLOT } from './btree-model.js';
import { css } from './style.js';

export const SIZES = [
  [64, '64 bytes'],
  [96, '96 bytes'],
  [128, '128 bytes'],
  [256, '256 bytes'],
  [4096, '4096 bytes (real ocky)'],
];
const NAMES = 'dave erin gus kate lena mia bea finn hugo ivy jon leo nora omar pia quinn rosa sam tara uma vic wes yan zoe adam cleo dina eli fay gina hank iris jack kim luis maya ned olga paul rita'.split(' ');
const CITIES = 'cairo lima oslo rome kyoto delhi paris quito accra seoul tunis miami'.split(' ');
export const START = [['alice', 'rome'], ['bob', 'oslo'], ['carol', 'lima']];
const MAX_RECORDS = 300;

const html = `
<div class="card">
  <div class="tabs" role="group" aria-label="Which ocky to show">
    <button type="button" data-view="tree">ocky now: pages and tree</button>
    <button type="button" data-view="log">Before brick 5: log and map</button>
  </div>
  <p class="note" data-id="note"></p>
  <form class="bar">
    <label>Key<input name="key" maxlength="40" autocomplete="off" autocapitalize="off" spellcheck="false"></label>
    <label>Value<input name="value" maxlength="40" autocomplete="off" autocapitalize="off" spellcheck="false"></label>
    <button class="main">Insert</button>
    <button type="button" data-do="get">Look up key</button>
    <button type="button" data-do="del" data-id="delBtn">Delete key</button>
  </form>
  <form class="bar" data-id="scanBar">
    <label>From<input name="from" maxlength="40" value="c" autocomplete="off" autocapitalize="off" spellcheck="false"></label>
    <label>To (not included)<input name="to" maxlength="40" value="m" autocomplete="off" autocapitalize="off" spellcheck="false"></label>
    <button>Scan the range</button>
  </form>
  <div class="bar">
    <label data-id="sizeLabel">Page size<select name="size"></select></label>
    <button type="button" data-do="ten">Add 10 records</button>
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
  <div data-id="tree">
    <p class="note page0" data-id="page0"></p>
    <div class="stage"><svg role="group" aria-label="The B+ tree"></svg></div>
    <div class="inside">
      <h3 data-id="title"></h3>
      <p data-id="room"></p>
      <div class="strip" aria-hidden="true"></div>
      <div class="bytes" aria-hidden="true"></div>
      <div class="legend"></div>
      <p class="hint" data-id="hint"></p>
    </div>
  </div>
  <div class="today two" data-id="log">
    <div><h3>Map in RAM</h3><p data-id="mapInfo"></p><ul class="map"></ul></div>
    <div><h3>Log file on disk</h3><p data-id="logInfo"></p><ol class="log"></ol></div>
  </div>
</div>`;

const LEGEND = [['node', 'node header'], ['head', 'page header'], ['slot', 'slots'], ['free', 'free'], ['len', 'key length'], ['key', 'key'], ['value', 'value or child page'], ['crc', 'checksum']];
const NS = 'http://www.w3.org/2000/svg';
const el = (name, attrs = {}, text) => {
  const e = document.createElementNS(NS, name);
  for (const [k, v] of Object.entries(attrs)) e.setAttribute(k, v);
  if (text !== undefined) e.textContent = text;
  return e;
};
const textWidth = (() => {
  let ctx;
  return (s, font = '14px system-ui') => {
    ctx ??= document.createElement('canvas').getContext('2d');
    ctx.font = font;
    return ctx.measureText(s).width;
  };
})();
export const calm = () => matchMedia('(prefers-reduced-motion: reduce)').matches;

// Where everything goes for one snapshot. Nothing here touches the screen.
function layout(state, focus) {
  const pages = new Map(state.pages.map((p) => [p.id, p]));
  const { split } = state;
  const levels = [];
  let row = [state.root];
  while (row.length) {
    // A page that just split off sits beside its sibling until a parent knows it.
    if (split && row.includes(split.left) && !row.includes(split.right)) row.splice(row.indexOf(split.left) + 1, 0, split.right);
    levels.push(row);
    row = row.flatMap((id) => {
      const p = pages.get(id);
      return p.type === 'leaf' ? [] : [p.link, ...p.slots.map((s) => s.child)];
    });
  }
  const PAD = 24, TOP = 74, STEP = 124;
  const box = new Map();
  const cells = new Map();
  const cellWidth = (p, s) => Math.ceil(Math.max(textWidth(s.key), p.type === 'leaf' ? textWidth(s.value, '12px system-ui') : 0) + 18);
  for (let y = levels.length - 1; y >= 0; y--) {
    let x = y === levels.length - 1 ? PAD : PAD + 70; // room for the page name
    for (const id of levels[y]) {
      const p = pages.get(id);
      const w = Math.max(p.slots.reduce((n, s) => n + cellWidth(p, s) + 4, 12), 96);
      const kids = p.type === 'inner' ? [p.link, ...p.slots.map((s) => s.child)].map((k) => box.get(k)) : [];
      if (kids.length) x = Math.max(x, (kids[0].x + kids[0].w / 2 + kids.at(-1).x + kids.at(-1).w / 2) / 2 - w / 2);
      box.set(id, { x, y: TOP + y * STEP, w, h: p.type === 'leaf' ? 64 : 46 });
      x += w + (p.type === 'leaf' ? 40 : 90);
    }
  }
  for (const [id, b] of box) {
    const p = pages.get(id);
    let x = b.x + 8;
    for (const s of p.slots) {
      const w = cellWidth(p, s);
      cells.set((p.type === 'leaf' ? 'r:' : 's:') + s.key, { x, y: b.y + 7, w, h: b.h - 20, key: s.key, value: p.type === 'leaf' ? s.value : undefined });
      x += w + 4;
    }
  }
  if (split?.floating) {
    const a = box.get(split.left), b = box.get(split.right);
    const w = textWidth(split.floating) + 18;
    cells.set('s:' + split.floating, { x: (a.x + a.w + b.x) / 2 - w / 2, y: a.y - 40, w, h: 26, key: split.floating });
  }
  const edges = [];
  for (const [id] of box) {
    const p = pages.get(id);
    if (p.type === 'leaf') {
      if (p.link && box.has(p.link)) edges.push({ from: id, to: p.link, next: true });
    } else [p.link, ...p.slots.map((s) => s.child)].forEach((to, i) => edges.push({ from: id, to, i, of: p.slots.length }));
  }
  let token = null;
  if (focus.token && focus.page) {
    const b = box.get(focus.page);
    const w = textWidth(focus.token, '600 14px system-ui') + 20;
    token = { x: b.x + b.w / 2 - w / 2, y: b.y - 46, w, h: 26, key: focus.token };
  }
  const right = Math.max(...[...box.values()].map((b) => b.x + b.w));
  return { box, cells, edges, token, width: right + PAD, height: TOP + (levels.length - 1) * STEP + 64 + 40 };
}

// wal-playground.js builds on this class.
export class Playground extends HTMLElement {
  get template() {
    return `<style>${css}</style>${html}`;
  }

  connectedCallback() {
    if (this.shadowRoot) return;
    const root = this.attachShadow({ mode: 'open' });
    root.innerHTML = this.template;
    this.$ = (s) => root.querySelector(s);
    this.id$ = (s) => root.querySelector(`[data-id=${s}]`);
    this.view = 'tree';
    this.now = new Map(); // what is on screen: name -> {x, y, w, h}
    this.parts = new Map(); // name -> svg element
    this.svg = this.$('svg');
    this.layers = ['edges', 'pages', 'cells', 'top'].map(() => this.svg.appendChild(el('g')));
    const defs = this.svg.appendChild(el('defs'));
    for (const [id, color] of [['tip', '#94a3b8'], ['hot', '#d97706']]) {
      const m = defs.appendChild(el('marker', { id, viewBox: '0 0 10 10', refX: 9, refY: 5, markerWidth: 12, markerHeight: 12, markerUnits: 'userSpaceOnUse', orient: 'auto' }));
      m.append(el('path', { d: 'M0 0L10 5L0 10z', fill: color }));
    }
    for (const [v, t] of SIZES) this.$('[name=size]').add(new Option(t, v));
    this.$('.legend').innerHTML = LEGEND.map(([k, t]) => `<span><i class="k-${k}"></i>${t}</span>`).join('');

    this.$('form').addEventListener('submit', (e) => { e.preventDefault(); this.insert(); });
    this.id$('scanBar')?.addEventListener('submit', (e) => { e.preventDefault(); this.scan(); });
    // Which step of brick 5 to show; without the attribute, everything.
    const step = +(this.getAttribute('step') ?? 99);
    this.f = { split: step >= 4, inner: step >= 5, root: step >= 6, del: step >= 7, scan: step >= 8, log: step >= 9 };
    if (this.id$('delBtn')) this.id$('delBtn').hidden = !this.f.del;
    if (this.id$('scanBar')) this.id$('scanBar').hidden = !this.f.scan;
    if (!this.f.log) this.$('.tabs')?.setAttribute('hidden', '');
    root.addEventListener('click', (e) => {
      const b = e.target.closest('button[data-do], button[data-view]');
      if (b?.dataset.view) this.show(b.dataset.view);
      else if (b) this[b.dataset.do]();
    });
    this.$('[name=size]').addEventListener('change', (e) => this.resize(+e.target.value));
    const pick = (e) => {
      const page = e.target.closest?.('.page');
      if (!page || (e.key && e.key !== 'Enter' && e.key !== ' ')) return;
      e.preventDefault();
      this.selected = +page.dataset.page;
      this.drawInside();
      this.markSelected();
    };
    this.svg.addEventListener('click', pick);
    this.svg.addEventListener('keydown', pick);
    this.$('.bytes').addEventListener('pointerover', (e) => {
      if (e.target.dataset.name) this.id$('hint').textContent = `Byte ${e.target.dataset.at}: ${e.target.dataset.name}`;
    });
    this.reset();
  }

  disconnectedCallback() {
    this.pause();
    cancelAnimationFrame(this.frame);
  }

  // --- commands ---------------------------------------------------------

  reset() {
    this.data = START.slice();
    this.suggestion = 0;
    const size = this.f.split ? 64 : 128;
    this.$('[name=size]').value = size;
    this.build(size, this.f.split ? 'Page 1 holds three records and is almost full. Insert one more and watch it split.' : 'One leaf with three records. Insert more and click the page to see its bytes. It can\u2019t split yet, so it stops when it is full.');
    this.suggest();
  }

  build(pageSize, text) {
    this.tree = new Tree(pageSize);
    this.store = new LogStore();
    const skipped = [];
    for (const [k, v] of this.data) {
      this.store.put(k, v);
      if (this.tree.check(k, v)) skipped.push(k);
      else this.tree.put(k, v);
    }
    this.error(skipped.length ? `Left out because they are too big for this page size: ${skipped.join(', ')}.` : '');
    if (skipped.length) {
      this.data = this.data.filter(([k]) => !skipped.includes(k));
      return this.build(pageSize, text) ?? this.error(`Left out because they are too big for this page size: ${skipped.join(', ')}.`);
    }
    this.rest(text);
  }

  // Show the end state with one sentence, nothing to play.
  rest(text) {
    this.tree.steps = [];
    this.tree.step(text, {});
    this.store.steps = [];
    this.store.step('Every record is in two places: the map in RAM answers reads, and the log file on disk is the safe copy.', {});
    this.start(this.tree.steps, this.store.steps, false);
  }

  resize(pageSize) {
    const fits = Math.floor((pageSize - OVERHEAD) / (SLOT + 11));
    this.build(pageSize, `The same records, stored again in ${pageSize}-byte pages. A page now has room for about ${fits} short records.`);
  }

  suggest() {
    const taken = new Set(this.data.map(([k]) => k));
    let name;
    do {
      const n = this.suggestion++;
      const round = Math.floor(n / NAMES.length);
      name = NAMES[n % NAMES.length] + (round ? round + 1 : '');
    } while (taken.has(name));
    this.$('[name=key]').value = name;
    this.$('[name=value]').value = CITIES[(this.suggestion - 1) % CITIES.length];
  }

  read() {
    const key = this.$('[name=key]').value.trim();
    const value = this.$('[name=value]').value.trim();
    if (!key) return void this.error('Type a key first.');
    if (/\s/.test(key)) return void this.error('A key can’t contain spaces, the same as in the ocky shell.');
    return { key, value };
  }

  insert() {
    const r = this.read();
    if (!r) return;
    if (!r.value) return this.error('Type a value too.');
    const isNew = !this.data.some(([k]) => k === r.key);
    const problem = isNew && this.tree.pages.size && this.count() >= MAX_RECORDS ? `That’s ${MAX_RECORDS} records, enough for this drawing. Press Start over to begin again.` : this.tree.check(r.key, r.value) || this.limit(r.key, r.value);
    if (problem) return this.error(problem);
    this.error('');
    this.data.push([r.key, r.value]);
    this.start(this.tree.put(r.key, r.value), this.store.put(r.key, r.value), true);
    this.suggest();
  }

  // Before step 4 nothing splits, before step 5 only leaves do.
  limit(key, value) {
    if (this.f.split && this.f.inner) return '';
    const kind = this.tree.splits(key, value);
    if (kind && !this.f.split) return 'The page is full, and at this step ocky cannot split a page yet: that comes in step 4. Press Start over, or choose a bigger page size.';
    if (kind === 'inner' && !this.f.inner) return 'That would need the root to split too. At this step only leaves can split: inner pages split in step 5.';
    return '';
  }

  del() {
    const r = this.read();
    if (!r) return;
    this.error('');
    this.data = this.data.filter(([k]) => k !== r.key);
    this.start(this.tree.delete(r.key), this.store.del(r.key), true);
  }

  scan() {
    const from = this.$('[name=from]').value.trim();
    const to = this.$('[name=to]').value.trim();
    if (to && from && to <= from) return this.error('To must come after From.');
    this.error('');
    this.start(this.tree.scan(from, to), this.store.scan(from, to), true);
  }

  get() {
    const r = this.read();
    if (!r) return;
    this.error('');
    this.start(this.tree.get(r.key), this.store.get(r.key), true);
  }

  count() {
    return new Set(this.data.map(([k]) => k)).size;
  }

  ten() {
    if (this.count() + 10 > MAX_RECORDS) return this.error(`This drawing stops at ${MAX_RECORDS} records. Press Start over to begin again.`);
    this.error('');
    this.suggestion--; // the name shown in the form is not used yet
    const before = this.tree.pages.size;
    let added = 0;
    while (added < 10) {
      this.suggest();
      const k = this.$('[name=key]').value, v = this.$('[name=value]').value;
      if (this.tree.check(k, v)) continue;
      if (this.limit(k, v)) break;
      this.data.push([k, v]);
      this.tree.put(k, v);
      this.store.put(k, v);
      added++;
    }
    this.suggest();
    const made = this.tree.pages.size - before;
    if (added < 10) return this.rest(added ? `Added ${added} records; then the page was full. At this step it cannot split yet.` : 'There is no room left, and at this step a page cannot split yet.');
    this.rest(`Added 10 records at once. ${made ? `Splits made ${made} new page${made === 1 ? '' : 's'}.` : 'They all fit, so no page had to split.'} Try looking one of them up.`);
  }

  error(text) {
    this.$('.error').textContent = text;
  }

  // --- playing steps ----------------------------------------------------

  start(tree, log, play) {
    this.runs = { tree: { steps: tree, i: 0 }, log: { steps: log, i: 0 } };
    const other = this.view === 'tree' ? 'log' : 'tree';
    this.runs[other].i = this.runs[other].steps.length - 1;
    this.pause();
    this.draw();
    if (play) this.play(true);
  }

  get run() {
    return this.runs[this.view];
  }
  get current() {
    return this.run.steps[this.run.i];
  }

  go(i) {
    this.run.i = Math.max(0, Math.min(this.run.steps.length - 1, i));
    this.draw();
  }
  back() { this.pause(); this.go(this.run.i - 1); }
  next() { this.pause(); this.go(this.run.i + 1); }

  play(force) {
    if (this.timer && force !== true) return this.pause();
    if (this.run.i === this.run.steps.length - 1) {
      if (force === true) return this.pause();
      this.go(0);
    }
    const tick = () => {
      const wait = (this.current.quick ?? Math.max(1900, this.current.text.length * 42)) / this.speed();
      this.timer = setTimeout(() => {
        this.go(this.run.i + 1);
        if (this.run.i < this.run.steps.length - 1) tick();
        else this.pause();
      }, wait);
    };
    tick();
    this.controls();
  }

  pause() {
    clearTimeout(this.timer);
    this.timer = null;
    if (this.runs) this.controls();
  }

  speed() {
    return +this.$('[name=speed]').value;
  }

  controls() {
    const { i, steps } = this.run;
    this.$('[data-do=back]').disabled = i === 0;
    this.$('[data-do=next]').disabled = i === steps.length - 1;
    this.$('[data-do=play]').disabled = steps.length < 2;
    this.$('[data-do=play]').textContent = this.timer ? 'Pause' : i === steps.length - 1 && steps.length > 1 ? 'Replay' : 'Play';
    this.id$('count').textContent = `Step ${i + 1} of ${steps.length}`;
  }

  show(view) {
    this.pause();
    this.view = view;
    this.draw();
  }

  // --- drawing ----------------------------------------------------------

  draw() {
    const { text, focus } = this.current;
    const tree = this.view === 'tree';
    this.shadowRoot.querySelectorAll('[data-view]').forEach((b) => b.setAttribute('aria-pressed', b.dataset.view === this.view));
    this.id$('note').textContent = tree
      ? (!this.f.split ? 'At this step the tree is a single leaf: Put and Get work inside one page.' : !this.f.inner ? 'At this step a full leaf can split, and a root appears above. Inner pages cannot split yet.' : !this.f.log ? 'Pages split all the way up to the root, so the tree grows taller.' : 'ocky’s code grows a tree like this one, splitting pages all the way up to the root. The ocky program stores all its data in such a tree.')
      : 'This is how ocky worked before brick 5. The same records are in both views.';
    this.id$('tree').hidden = !tree;
    this.id$('log').hidden = tree;
    this.id$('sizeLabel').hidden = !tree;
    this.$('.say p').textContent = text;
    this.controls();
    if (!tree) return this.drawLog();
    if (focus.page) this.selected = focus.page;
    if (!this.current.state.pages.some((p) => p.id === this.selected)) this.selected = this.current.state.root;
    this.drawTree();
    this.drawInside();
    const p0 = this.id$('page0');
    if (p0) {
      p0.hidden = !this.f.root;
      const root = this.current.state.root;
      p0.textContent = `Page 0, the file header, says: the root is page ${root}.${this.lastRoot && this.lastRoot !== root ? ` It changed from page ${this.lastRoot}, so page 0 was written too.` : ''}`;
      p0.classList.toggle('changed', !!this.lastRoot && this.lastRoot !== root);
      this.lastRoot = root;
    }
  }

  drawLog() {
    const { state, focus } = this.current;
    const li = (cls, main, side) => {
      const e = document.createElement('li');
      e.className = cls;
      const small = document.createElement('small');
      small.textContent = side;
      e.append(main, small);
      return e;
    };
    const last = new Map(state.log.map((r, i) => [r.key, i]));
    this.id$('logInfo').textContent = `${state.size} bytes. Only ever added to at the end. Replayed from the top when ocky starts.`;
    this.id$('mapInfo').textContent = `${state.map.length} keys, in no order. Gone when ocky stops, then rebuilt from the log.`;
    this.$('.log').replaceChildren(
      li('', 'OCKY, version 1', 'at 0, 8 B'),
      ...state.log.map((r, i) => li(`${focus.log === i ? 'hot' : ''} ${last.get(r.key) !== i ? 'old' : ''}`, r.op === 'del' ? `del ${r.key}` : `set ${r.key} ${r.value}`, `at ${r.offset}, ${r.length} B`)),
    );
    this.$('.map').replaceChildren(...state.map.map(([k, v]) => li(focus.map === k ? 'hot' : '', k, v)));
    for (const list of [this.$('.log'), this.$('.map')]) {
      const hot = list.querySelector('.hot');
      if (hot) list.scrollTop = hot.offsetTop - list.offsetTop - list.clientHeight / 2;
      else if (list.matches('.log')) list.scrollTop = list.scrollHeight;
    }
  }

  drawTree() {
    const { state, focus } = this.current;
    const plan = layout(state, focus);
    const pages = new Map(state.pages.map((p) => [p.id, p]));
    const capacity = state.pageSize - OVERHEAD;
    const want = new Map();
    for (const [id, b] of plan.box) want.set('p:' + id, b);
    for (const [name, c] of plan.cells) want.set(name, c);
    if (plan.token) want.set('token', plan.token);
    this.box = want;

    const stage = this.$('.stage');
    const width = Math.max(plan.width, stage.clientWidth);
    const shift = (width - plan.width) / 2; // centre small trees
    for (const b of want.values()) b.x += shift;
    this.svg.setAttribute('width', width);
    this.svg.setAttribute('height', Math.max(plan.height, 230));

    // Where new things appear from: a record from the typed key, a signpost
    // from the record it copies, a page from the page it split off.
    const from = (name, to) => {
      if (name === 'token') return { ...to, y: 4 };
      if (name[0] === 'r') return this.now.get('token') ?? { ...to, y: 4 };
      if (name[0] === 's') return this.now.get('r:' + name.slice(2)) ?? to;
      const split = state.split && name === 'p:' + state.split.right && this.now.get('p:' + state.split.left);
      return split || { ...to, y: to.y - 30 };
    };
    const first = !this.now.size;
    const tween = new Map();
    for (const [name, to] of want) {
      const a = this.now.get(name) ?? (first ? to : from(name, to));
      tween.set(name, [{ x: a.x, y: a.y, w: a.w, h: a.h }, to]);
    }

    // Create, refresh and remove the svg parts.
    for (const [name, part] of this.parts) {
      if (want.has(name)) continue;
      part.remove();
      this.parts.delete(name);
      this.now.delete(name);
    }
    for (const [name, to] of want) {
      let g = this.parts.get(name);
      if (!g) {
        g = el('g');
        this.parts.set(name, g);
        this.layers[name === 'token' ? 3 : name[0] === 'p' ? 1 : 2].append(g);
      }
      g.replaceChildren();
      if (name[0] === 'p') this.fillPage(g, pages.get(+name.slice(2)), state, focus, capacity);
      else {
        const hot = name === 'r:' + focus.record || name === 's:' + focus.separator;
        const probe = name[0] === 'r' && focus.probes?.includes(to.key);
        g.setAttribute('class', name === 'token' ? 'token' : `rec ${hot ? 'hot' : probe ? 'probe' : ''}`);
        g.setAttribute('pointer-events', 'none');
        g.append(el('rect', { rx: 6 }), el('text', { 'text-anchor': 'middle' }, to.key));
        if (to.value !== undefined) g.append(el('text', { 'text-anchor': 'middle', class: 'small' }, to.value));
      }
    }
    this.layers[0].replaceChildren(
      ...plan.edges.map((e) => {
        const hot = focus.edge && e.from === focus.edge[0] && e.to === focus.edge[1];
        e.line = el('path', { class: `edge ${e.next ? 'next' : ''} ${hot ? 'hot' : ''}`, 'marker-end': `url(#${hot ? 'hot' : 'tip'})` });
        return e.line;
      }),
    );

    const b = focus.page && want.get('p:' + focus.page);
    if (b && plan.width > stage.clientWidth) stage.scrollTo({ left: b.x + b.w / 2 - stage.clientWidth / 2, behavior: calm() ? 'auto' : 'smooth' });

    cancelAnimationFrame(this.frame);
    const length = first || calm() ? 0 : 750 / this.speed();
    const begin = performance.now();
    const paint = (time) => {
      const t = length ? Math.min(1, Math.max(0, (time - begin) / length)) : 1;
      const k = t < 0.5 ? 4 * t ** 3 : 1 - (-2 * t + 2) ** 3 / 2;
      for (const [name, [a, z]] of tween) {
        const p = { x: a.x + (z.x - a.x) * k, y: a.y + (z.y - a.y) * k, w: a.w + (z.w - a.w) * k, h: a.h + (z.h - a.h) * k };
        this.now.set(name, p);
        this.place(name, p);
      }
      for (const e of plan.edges) e.line.setAttribute('d', this.route(e));
      if (t < 1) this.frame = requestAnimationFrame(paint);
    };
    paint(begin);
  }

  fillPage(g, page, state, focus, capacity) {
    const used = page.slots.reduce((n, s) => n + SLOT + s.len, 0);
    const hot = page.id === focus.page || focus.also?.includes(page.id);
    g.setAttribute('class', `page ${page.type} ${hot ? 'hot' : ''} ${focus.full && page.id === focus.page ? 'full' : ''}`);
    g.dataset.page = page.id;
    g.dataset.used = used / capacity;
    g.setAttribute('tabindex', 0);
    g.setAttribute('role', 'button');
    g.setAttribute('aria-label', `Page ${page.id}, ${page.type === 'leaf' ? 'leaf' : 'inner page'}, keys ${page.slots.map((s) => s.key).join(', ') || 'none'}. Show its bytes.`);
    g.append(
      el('rect', { class: 'halo', rx: 13 }),
      el('rect', { class: 'box', rx: 10 }),
      el('rect', { class: 'meter', rx: 2.5, height: 5 }),
      el('rect', { class: 'fill', rx: 2.5, height: 5 }),
      el('text', { class: 'out', 'text-anchor': page.type === 'leaf' ? 'middle' : 'end' }, `page ${page.id}${page.id === state.root ? ', root' : ''}`),
    );
    this.markSelected();
  }

  markSelected() {
    for (const [name, g] of this.parts) if (name[0] === 'p') g.classList.toggle('sel', +g.dataset.page === this.selected);
  }

  place(name, { x, y, w, h }) {
    const g = this.parts.get(name);
    g.setAttribute('transform', `translate(${x} ${y})`);
    const set = (node, attrs) => Object.entries(attrs).forEach(([k, v]) => node.setAttribute(k, Math.max(0, v)));
    const c = g.children;
    if (name[0] === 'p') {
      c[0].setAttribute('x', -4);
      c[0].setAttribute('y', -4);
      set(c[0], { width: w + 8, height: h + 8 });
      set(c[1], { width: w, height: h });
      set(c[2], { x: 8, y: h - 9, width: w - 16 });
      set(c[3], { x: 8, y: h - 9, width: (w - 16) * g.dataset.used });
      // Inner pages have their name on the left, clear of the arrows.
      const leaf = g.classList.contains('leaf');
      c[4].setAttribute('x', leaf ? w / 2 : -10);
      c[4].setAttribute('y', leaf ? h + 18 : h / 2 + 5);
    } else {
      set(c[0], { width: w, height: h });
      const two = c.length > 2;
      set(c[1], { x: w / 2, y: two ? h / 2 - 3 : h / 2 + 5 });
      if (two) set(c[2], { x: w / 2, y: h / 2 + 13 });
    }
  }

  route({ from, to, next, i, of }) {
    const a = this.now.get('p:' + from);
    const b = this.now.get('p:' + to);
    if (next) return `M${a.x + a.w + 1} ${a.y + 32}L${b.x - 3} ${b.y + 32}`;
    const x = a.x + 10 + (a.w - 20) * (of ? i / of : 0.5); // a root with no signposts left has one child
    const y = a.y + a.h;
    const tx = b.x + b.w / 2;
    const ty = b.y - 4;
    return `M${x} ${y}C${x} ${y + 34} ${tx} ${ty - 40} ${tx} ${ty}`;
  }

  drawInside() {
    const { state, focus } = this.current;
    const page = state.pages.find((p) => p.id === this.selected);
    const { buf, part } = encodePage(page, state.pageSize);
    const used = page.slots.reduce((n, s) => n + SLOT + s.len, 0);
    const free = state.pageSize - OVERHEAD - used;
    this.id$('title').textContent = `Inside page ${page.id} on disk (${page.type === 'leaf' ? 'leaf' : 'inner page'})`;
    const inOrder = page.slots.every((s, i) => !i || s.off < page.slots[i - 1].off);
    this.id$('room').textContent =
      `${state.pageSize} bytes: ${OVERHEAD} for headers and checksum, ${used} for ${page.slots.length} record${page.slots.length === 1 ? ' and its slot' : 's and their slots'}, ${free} free. ` +
      (inOrder ? 'Slots grow from the left, records from the right.' : 'The slots are in key order, but the records stay where they landed.');
    const hotKey = focus.page === page.id || focus.also?.includes(page.id) ? (focus.record ?? focus.separator) : undefined;
    const runs = [];
    part.forEach((p) => (runs.at(-1)?.kind === p.kind ? runs.at(-1).n++ : runs.push({ kind: p.kind, n: 1 })));
    this.$('.strip').replaceChildren(
      ...runs.map((r) => {
        const i = document.createElement('i');
        i.className = `k-${r.kind}`;
        i.style.flex = `${r.n} 0 0`;
        return i;
      }),
    );
    const small = state.pageSize <= 256;
    this.$('.bytes').hidden = !small;
    this.id$('hint').textContent = small ? 'Click another page to see its bytes. Point at a byte to see what it means.' : 'Click another page to look inside it. Choose a smaller page size to see every byte.';
    this.$('.bytes').replaceChildren(
      ...(small ? part : []).map((p, i) => {
        const b = document.createElement('b');
        b.className = `k-${p.kind} ${hotKey !== undefined && p.key === hotKey ? 'hot' : ''}`;
        b.dataset.at = i;
        b.dataset.name = p.name ?? 'free';
        b.textContent = p.kind === 'free' ? '' : p.text && buf[i] < 128 ? String.fromCharCode(buf[i]) : p.kind === 'crc' || p.text ? buf[i].toString(16).padStart(2, '0') : buf[i];
        return b;
      }),
    );
  }
}

customElements.define('ocky-btree-playground', Playground);
