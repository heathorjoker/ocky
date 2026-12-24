// <ocky-wal-playground>: commands on the left; the tree in RAM, the
// write-ahead log and the database file on the right. The rules live in
// wal-model.js, and the tree is drawn by the brick 5 playground.
import { Playground, SIZES, START, calm } from './btree-playground.js';
import { WalDB, LIMIT, newest, same } from './wal-model.js';
import { css } from './style.js';

const MAX_RECORDS = 150;

const html = `
<div class="card lab">
  <div class="left">
    <form class="bar">
      <label>Key<input name="key" maxlength="20" autocomplete="off" autocapitalize="off" spellcheck="false"></label>
      <label>Value<input name="value" maxlength="20" autocomplete="off" autocapitalize="off" spellcheck="false"></label>
      <button class="main">Insert</button>
      <button type="button" data-do="get">Look up key</button>
      <button type="button" data-do="ten">Insert 10 records</button>
    </form>
    <p class="error" role="alert"></p>
    <div class="bar">
      <button type="button" data-do="checkpoint">Checkpoint now</button>
      <button type="button" class="danger" data-do="crash">Cut the power</button>
    </div>
    <div class="bar">
      <label>Page size<select name="size"></select></label>
      <button type="button" data-do="reset">Start over</button>
    </div>
    <ol class="console" aria-label="Commands so far"></ol>
  </div>
  <div class="right">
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
    <section>
      <h3>B+ tree <small>in RAM, gone when the power is</small></h3>
      <div class="states"><span><i class="st-ram"></i>changed, only in RAM</span><span><i class="st-logged"></i>newest copy is in the log</span><span><i class="st-disk"></i>same as in the file</span></div>
      <div class="stage"><svg role="group" aria-label="The B+ tree"></svg></div>
      <p class="gone">RAM is empty</p>
    </section>
    <section>
      <h3>Write-ahead log <small data-id="walInfo"></small></h3>
      <div class="limit" data-id="limit"><i></i></div>
      <ol class="wal"></ol>
    </section>
    <section>
      <h3>Database file <small data-id="fileInfo"></small></h3>
      <ol class="file"></ol>
    </section>
    <details class="inside">
      <summary data-id="title"></summary>
      <p data-id="room"></p>
      <div class="strip" aria-hidden="true"></div>
      <div class="bytes" aria-hidden="true"></div>
      <div class="legend"></div>
      <p class="hint" data-id="hint"></p>
    </details>
  </div>
</div>`;

const more = `
.lab { display: grid; position: relative; }
.left { border-bottom: 1px solid var(--line); }
.left input { width: 100%; }
.left form { display: grid; grid-template-columns: 1fr 1fr; }
.left form button:last-child { grid-column: 1 / -1; }
.left .bar button { flex: 1; }
.danger { border-color: #dc2626; }
.right { min-width: 0; }
section { padding: 0.8rem 1rem; border-bottom: 1px solid var(--line); }
h3 small { font-weight: 400; font-size: 0.85rem; color: var(--sl-color-text, #555); margin-left: 0.4rem; }
.stage { margin-inline: -1rem; }
.gone { margin: 0.8rem 0; padding: 3.5rem 1rem; text-align: center; border: 2px dashed var(--line); border-radius: 10px; font-size: 1.1rem; }
.states { display: flex; flex-wrap: wrap; gap: 0.2rem 1rem; font-size: 0.8rem; }
.states i { display: inline-block; width: 0.95rem; height: 0.8rem; border-radius: 4px; margin-right: 0.35rem; vertical-align: -1px; border: 2px solid #475569; }
.states .st-ram { border: 2px dashed #d97706; } .states .st-logged { border-color: #7c3aed; }
.page.st-ram > .box { stroke: #d97706; stroke-width: 2.5; stroke-dasharray: 6 4; }
.page.st-logged > .box { stroke: #7c3aed; stroke-width: 2.5; }
.console { list-style: none; margin: 0 1rem 1rem; padding: 0.6rem 0.8rem; height: 11rem; overflow: auto; background: #111827; color: #e5e7eb; border-radius: 10px;
  font: 0.8rem/1.55 var(--sl-font-mono, monospace), monospace; overflow-wrap: anywhere; }
.console b { display: block; font-weight: 400; color: #86efac; min-height: 1.55em; } .console .no b { color: #fca5a5; }
.console .wait b { color: #94a3b8; } .console .cut { color: #fca5a5; border-block: 1px dashed #7f1d1d; margin-block: 0.3rem; }
.limit { height: 6px; border-radius: 3px; background: #94a3b844; overflow: hidden; margin-bottom: 0.6rem; }
.limit i { display: block; height: 100%; background: #7c3aed; transition: width 0.4s; }
.wal, .file { list-style: none; margin: 0; padding: 0; display: flex; flex-wrap: wrap; gap: 0.45rem; align-items: stretch; min-height: 3.9rem; }
.wal > li { display: flex; gap: 3px; padding: 4px; border: 1px solid var(--line); border-radius: 9px; background: var(--soft); flex-wrap: wrap; }
.wal > li.open { border: 1px dashed #d97706; }
.wal > li.drop { border: 2px dashed #dc2626; opacity: 0.75; }
.entry, .cell { min-width: 4rem; padding: 0.25rem 0.5rem; border-radius: 6px; font-size: 0.82rem; line-height: 1.35; color: #1f2937; background: #ede9fe; border: 2px solid transparent; }
.entry small, .cell small { display: block; font-size: 0.72rem; color: #4b5563; max-width: 8rem; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.entry.commit { background: #bbf7d0; min-width: 0; }
.entry.old { background: #e5e7eb; }
.entry.hot, .cell.hot { border-color: #d97706; background: #fde68a; }
.cell { background: #e5e7eb; min-width: 5.2rem; }
.cell.stale { background: #ede9fe; border: 2px dashed #7c3aed; }
.cell.missing { background: none; border: 2px dashed #7c3aed; color: var(--sl-color-text, #444); } .cell.missing small { color: inherit; }
.cell.torn { background: #fecaca; border-color: #dc2626; }
.empty { align-self: center; font-size: 0.88rem; border: 0 !important; background: none !important; }
.inside { border: 0; } summary { cursor: pointer; font-weight: 600; color: var(--strong); margin-bottom: 0.4rem; }
.ghost { position: absolute; z-index: 5; pointer-events: none; padding: 0.3rem 0.7rem; border-radius: 7px; font-size: 0.85rem; font-weight: 600; background: #d97706; color: #fff; }
@container (min-width: 52rem) {
  .lab { grid-template-columns: 17.5rem minmax(0, 1fr); }
  .left { border-bottom: 0; border-right: 1px solid var(--line); display: flex; flex-direction: column; }
  .console { flex: 1 1 11rem; height: auto; max-height: 34rem; }
}
`;

const make = (tag, cls, main = '', side) => {
  const e = document.createElement(tag);
  e.className = cls;
  e.append(main);
  if (side !== undefined) {
    const small = document.createElement('small');
    small.textContent = side;
    e.append(small);
  }
  return e;
};
// What a page holds, in a few words.
const inside = (p) => (p.id === 0 ? `root: ${p.root}` : p.slots.map((s) => s.key).join(' ') || 'empty');

class WalPlayground extends Playground {
  get template() {
    return `<style>${css}${more}</style>${html}`;
  }
  // The base class asks for the records only to suggest an unused name.
  get data() {
    return this.db?.records() ?? [];
  }

  // --- commands ---------------------------------------------------------

  reset() {
    this.$('[name=size]').replaceChildren(...SIZES.filter(([v]) => v <= 256).map(([v, t]) => new Option(t, v)));
    this.suggestion = 0;
    this.$('[name=size]').value = 64;
    this.build(64, START, 'Page 1 holds three records, and the log is empty. Insert one more: page 1 is full, so you will see a split, the log and the first answer.');
    this.suggest();
  }

  build(pageSize, records, text) {
    this.db = new WalDB(pageSize);
    // Which step of brick 6 to show; without the attribute, everything.
    const step = +(this.getAttribute('step') ?? 99);
    this.db.auto = step >= 6; // checkpoints arrive in step 6
    this.$('[data-do=checkpoint]').hidden = step < 6;
    this.$('[data-do=crash]').hidden = step < 7; // repair at start is step 7
    const skipped = records.filter(([k, v]) => this.db.check(k, v)).map(([k]) => k);
    for (const [k, v] of records) if (!skipped.includes(k)) this.db.put(k, v);
    this.db.checkpoint();
    this.db.console = [];
    this.db.steps = [];
    this.db.step(text);
    this.error(skipped.length ? `Left out because they are too big for this page size: ${skipped.join(', ')}.` : '');
    this.selected = this.db.tree.root;
    this.start(this.db.steps, false);
  }

  resize(pageSize) {
    this.build(pageSize, this.data, `The same records, stored again in ${pageSize}-byte pages. The log is empty.`);
  }

  insert() {
    const r = this.read();
    if (!r) return;
    if (!r.value) return this.error('Type a value too.');
    const records = this.db.records();
    const isNew = !records.some(([k]) => k === r.key);
    const problem = isNew && records.length >= MAX_RECORDS ? `That’s ${MAX_RECORDS} records, enough for this drawing. Press Start over to begin again.` : this.db.check(r.key, r.value);
    if (problem) return this.error(problem);
    this.error('');
    this.start(this.db.put(r.key, r.value), true);
    this.suggest();
  }

  get() {
    const r = this.read();
    if (!r) return;
    this.error('');
    this.start(this.db.get(r.key), true);
  }

  ten() {
    if (this.db.records().length + 10 > MAX_RECORDS) return this.error(`This drawing stops at ${MAX_RECORDS} records. Press Start over to begin again.`);
    this.error('');
    const steps = [];
    this.suggestion--; // the name shown in the form is not used yet
    for (let added = 0; added < 10; ) {
      this.suggest();
      const k = this.$('[name=key]').value, v = this.$('[name=value]').value;
      if (this.db.check(k, v)) continue;
      steps.push(...this.db.putMany([[k, v]]));
      added++;
    }
    this.suggest();
    this.start(steps, true);
  }

  checkpoint() {
    this.error('');
    this.start(this.db.checkpoint(), true);
  }

  // Cuts the power at the moment on screen, also in the middle of a command.
  crash() {
    this.error('');
    this.start(this.db.crash(this.current), true);
    this.suggestion = 0;
    this.suggest();
  }

  // The base class plays one list of steps per view; here there is one view.
  start(steps, play) {
    this.runs = { tree: { steps, i: 0 } };
    this.pause();
    this.draw();
    if (play) this.play(true);
  }

  // --- drawing ----------------------------------------------------------

  draw() {
    const { text, focus, state, db } = this.current;
    this.$('.say p').textContent = text;
    this.controls();
    // Where flying copies start, before anything moves.
    const from = this.source(focus);

    this.$('.stage').hidden = this.$('.inside').hidden = !state;
    this.$('.gone').hidden = !!state;
    if (state) {
      if (focus.page) this.selected = focus.page;
      if (!state.pages.some((p) => p.id === this.selected)) this.selected = state.root;
      this.drawTree();
      this.drawInside();
      this.id$('title').textContent = `Look inside page ${this.selected}, byte by byte`;
    } else {
      cancelAnimationFrame(this.frame);
      for (const part of this.parts.values()) part.remove();
      this.parts.clear();
      this.now.clear();
    }
    this.drawConsole(db);
    this.drawWal(db, focus);
    this.drawFile(db, focus);
    const hot = this.$('.wal .hot, .file .hot');
    if (from && hot) this.fly(from, hot);
  }

  // Shrink a wide tree so that it fits, down to half size. After that it scrolls.
  drawTree() {
    super.drawTree();
    const stage = this.$('.stage');
    const width = +this.svg.getAttribute('width');
    const height = +this.svg.getAttribute('height');
    const scale = Math.max(0.5, Math.min(1, stage.clientWidth / width));
    this.svg.setAttribute('viewBox', `0 0 ${width} ${height}`);
    this.svg.setAttribute('width', width * scale);
    this.svg.setAttribute('height', height * scale);
    const b = this.box?.get('p:' + this.current.focus.page);
    if (b) stage.scrollTo({ left: (b.x + b.w / 2) * scale - stage.clientWidth / 2, behavior: calm() ? 'auto' : 'smooth' });
  }

  // Colour a page by where its newest version can be found.
  fillPage(g, page, state, focus, capacity) {
    super.fillPage(g, page, state, focus, capacity);
    const { file, wal } = this.current.db;
    const where = same(page, newest(wal).get(page.id)) ? 'logged' : !newest(wal).has(page.id) && same(page, file.get(page.id)) ? 'disk' : 'ram';
    g.classList.add(`st-${where}`);
    if (where !== 'disk') g.lastElementChild.textContent += where === 'ram' ? ' · RAM' : ' · log';
  }

  drawConsole(db) {
    const box = this.$('.console');
    box.replaceChildren(
      ...db.console.slice(-60).map((c) => {
        if (c.note) return make('li', 'cut', c.note);
        const li = make('li', c.answer === undefined ? 'wait' : c.answer === 'no answer' ? 'no' : '', `ocky> ${c.line}`);
        li.append(make('b', '', c.answer ?? '…'));
        return li;
      }),
    );
    if (!db.console.length) box.append(make('li', '', 'ocky> '));
    box.scrollTop = box.scrollHeight;
  }

  drawWal(db, focus) {
    const { wal } = db;
    const last = new Map(wal.map((e, i) => [e.id, i]));
    const groups = [];
    wal.forEach((e, i) => {
      if (groups.at(-1)?.change !== e.change) groups.push({ change: e.change, entries: [] });
      groups.at(-1).entries.push([e, i]);
    });
    this.$('.wal').replaceChildren(
      ...groups.map(({ entries }) => {
        const done = entries.at(-1)[0].kind === 'commit';
        const li = make('li', done ? '' : focus.from !== undefined ? 'drop' : 'open');
        li.append(
          ...entries.map(([e, i]) => {
            const hot = focus.entry === i ? 'hot' : '';
            if (e.kind === 'commit') return make('span', `entry commit ${hot}`, '✓', e.label);
            const old = last.get(e.id) !== i;
            const chip = make('span', `entry ${old ? 'old' : ''} ${hot}`, `page ${e.id}`, inside(e.image));
            chip.title = `Copy of page ${e.id}, at byte ${e.offset} of the log, ${e.length} bytes${old ? '. A newer copy follows' : ''}`;
            return chip;
          }),
        );
        return li;
      }),
    );
    if (!wal.length) this.$('.wal').append(make('li', 'empty', 'Empty'));
    const copies = wal.filter((e) => e.kind === 'page').length;
    this.id$('walInfo').textContent = `on disk, ${wal.reduce((n, e) => n + e.length, 0)} bytes, ` + (this.db.auto === false ? `${copies} page copies; nothing empties it until checkpoints arrive in step 6` : `${copies} of ${LIMIT} page copies until a checkpoint`);
    this.id$('limit').hidden = this.db.auto === false;
    this.$('.limit i').style.width = `${Math.min(100, (copies / LIMIT) * 100)}%`;
  }

  drawFile(db, focus) {
    const waiting = newest(db.wal);
    const ids = [...new Set([...db.file.keys(), ...waiting.keys()])].sort((a, b) => a - b);
    this.$('.file').replaceChildren(
      ...ids.map((id) => {
        const p = db.file.get(id);
        if (!p) return make('li', 'cell missing', `page ${id}`, 'not here yet');
        if (db.torn === id) return make('li', 'cell torn', `page ${id}`, 'damaged');
        const old = waiting.has(id) && !same(waiting.get(id), p);
        const li = make('li', `cell ${old ? 'stale' : ''} ${focus.writing === id ? 'hot' : ''}`, `page ${id}${old ? ', old' : ''}`, inside(p));
        li.title = inside(p);
        return li;
      }),
    );
    const n = Math.max(...db.file.keys()) + 1;
    this.id$('fileInfo').textContent = `on disk, ${n} pages, ${n * db.pageSize} bytes`;
  }

  // --- copies that fly from one place to the next -------------------------

  source(focus) {
    let e;
    if (focus.entry !== undefined && focus.page && !focus.commit) e = this.parts.get('p:' + focus.page);
    else if (focus.writing !== undefined) e = [...this.shadowRoot.querySelectorAll('.wal .entry')].filter((x) => x.firstChild.data === `page ${focus.writing}`).at(-1);
    return e && { box: e.getBoundingClientRect(), text: `page ${focus.writing ?? focus.page}` };
  }

  fly({ box, text }, target) {
    this.$('.ghost')?.remove();
    if (calm() || !target.animate) return;
    const card = this.$('.card').getBoundingClientRect();
    const to = target.getBoundingClientRect();
    const ghost = make('div', 'ghost', text);
    this.$('.card').append(ghost);
    const at = (r) => `translate(${r.left - card.left + r.width / 2 - ghost.offsetWidth / 2}px, ${r.top - card.top + r.height / 2 - ghost.offsetHeight / 2}px)`;
    ghost.style.left = ghost.style.top = 0;
    const move = ghost.animate([{ transform: at(box) }, { transform: at(to) }], { duration: 650 / this.speed(), easing: 'ease-in-out' });
    move.onfinish = move.oncancel = () => ghost.remove();
  }
}

customElements.define('ocky-wal-playground', WalPlayground);
