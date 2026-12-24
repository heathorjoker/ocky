// <ocky-pool-demo step="1..5">: brick 7's buffer pool. Look keys up in a
// small tree and watch pages come from the pool or from disk, the page
// table, and the clock hand making room.
// The rules live in pool-model.js; this file only draws.
import { Pool, TREE, features } from './pool-model.js';
import { Player, SAY, make } from './player.js';

const KEYS = 'abcdefghijklmnopqrstuvwxyz'.split('');

const html = `
<div class="card lab">
  <div class="left">
    <form class="bar">
      <label>Key<input name="key" maxlength="1" value="c" autocomplete="off" autocapitalize="off" spellcheck="false"></label>
      <button class="main">Get</button>
      <button type="button" data-do="set">Set</button>
    </form>
    <p class="error" role="alert"></p>
    <div class="bar">
      <button type="button" data-do="random">10 random gets</button>
      <button type="button" data-do="sweep">Read every key a to z</button>
      <button type="button" data-do="stats">stats</button>
    </div>
    <div class="bar">
      <label>Pool size<select name="size"><option value="3">3 slots</option><option value="4">4 slots</option><option value="6" selected>6 slots</option><option value="8">8 slots</option></select></label>
      <button type="button" data-do="reset">Start over</button>
    </div>
    <ol class="console" aria-label="Commands so far"></ol>
  </div>
  <div class="right">
    ${SAY}
    <section>
      <h3>The tree <small>pages on disk; the ones in the pool are marked</small></h3>
      <div class="tree"></div>
    </section>
    <section data-id="poolBox">
      <h3>Buffer pool <small data-id="poolInfo"></small></h3>
      <ol class="slots"></ol>
      <div class="two">
        <div><h4>Page table</h4><ul class="table"></ul></div>
        <div data-id="statsBox"><h4>Counts</h4><p class="counts"></p></div>
      </div>
    </section>
    <section>
      <h3>Disk <small>the log and the database file</small></h3>
      <p class="disk" data-id="disk"></p>
    </section>
  </div>
</div>`;

const more = `
.lab { display: grid; }
.left { border-bottom: 1px solid var(--line); min-width: 0; }
.left input { width: 4rem; }
.right { min-width: 0; }
section { padding: 0.8rem 1rem; border-bottom: 1px solid var(--line); }
section:last-child { border-bottom: 0; }
h3 small { font-weight: 400; font-size: 0.85rem; margin-left: 0.4rem; color: var(--sl-color-text, #555); }
h4 { margin: 0.8rem 0 0.3rem; font-size: 0.9rem; color: var(--strong); }
.console { list-style: none; margin: 0 1rem 1rem; padding: 0.6rem 0.8rem; height: 11rem; overflow: auto; background: #111827; color: #e5e7eb; border-radius: 10px;
  font: 0.8rem/1.55 var(--sl-font-mono, monospace), monospace; }
.console li::before { content: 'ocky> '; color: #94a3b8; }
.console b { display: block; font-weight: 400; color: #86efac; white-space: pre-wrap; }
.tree { display: grid; gap: 0.6rem; justify-items: center; }
.row { display: flex; gap: 0.5rem; flex-wrap: wrap; justify-content: center; }
.pg { min-width: 4.4rem; padding: 0.3rem 0.5rem; border-radius: 8px; border: 2px solid #475569; text-align: center; font-size: 0.8rem; line-height: 1.3; color: #1f2937; background: #dcfce7; }
.pg.inner { background: #dbeafe; }
.pg small { display: block; font-size: 0.72rem; color: #4b5563; }
.pg.in { box-shadow: 0 0 0 3px #7c3aed; }
.pg.hot { background: #fde68a; border-color: #d97706; }
.slots { list-style: none; margin: 0.4rem 0 0; padding: 0; display: grid; grid-template-columns: repeat(auto-fill, minmax(7.5rem, 1fr)); gap: 0.5rem; }
.slots li { position: relative; padding: 0.5rem 0.6rem; border: 2px solid var(--line); border-radius: 10px; font-size: 0.85rem; color: var(--strong); min-height: 4.2rem; }
.slots li.free { border-style: dashed; color: var(--sl-color-text, #666); }
.slots li b { display: block; font-size: 1rem; }
.slots li .mark { position: absolute; top: 0.35rem; right: 0.5rem; font-weight: 700; color: #15803d; }
.slots li.hand { border-color: #2563eb; }
.slots li.hand::after { content: '◀ hand'; position: absolute; bottom: 0.3rem; right: 0.5rem; font-size: 0.72rem; color: #2563eb; font-weight: 600; }
.slots li.hit { background: #bbf7d0; color: #14532d; }
.slots li.put { background: #fde68a; color: #1f2937; }
.slots li.chance { background: #dbeafe; color: #1e3a8a; }
.slots li.evict { background: #fecaca; color: #7f1d1d; }
.table { list-style: none; margin: 0; padding: 0; font: 0.82rem var(--sl-font-mono, monospace), monospace; color: var(--strong); }
.table li { padding: 0.15rem 0; } .table li.hot { background: #fde68a; color: #1f2937; }
.counts { margin: 0; font-size: 0.9rem; color: var(--strong); }
.disk { margin: 0; padding: 0.6rem 0.8rem; border-radius: 9px; border: 2px solid var(--line); font-size: 0.9rem; color: var(--strong); }
.disk.busy { border-color: #dc2626; background: #fee2e2; color: #7f1d1d; }
@container (min-width: 50rem) {
  .lab { grid-template-columns: 17rem minmax(0, 1fr); }
  .left { border-bottom: 0; border-right: 1px solid var(--line); display: flex; flex-direction: column; }
  .console { flex: 1 1 11rem; height: auto; max-height: 34rem; }
}
`;

class PoolDemo extends Player {
  connectedCallback() {
    if (this.shadowRoot) return;
    this.setup(html, more);
    this.f = features(this.stepNo);
    this.$('form').addEventListener('submit', (e) => { e.preventDefault(); this.get(); });
    this.$('[name=size]').addEventListener('change', () => this.reset());
    this.$('[name=size]').closest('label').hidden = !this.f.pool;
    this.$('[data-do=stats]').hidden = !this.f.stats;
    this.id$('poolBox').hidden = !this.f.pool;
    this.id$('statsBox').hidden = !this.f.stats;
    this.reset();
  }

  reset() {
    this.model = new Pool(this.stepNo, +this.$('[name=size]').value);
    this.error('');
    this.model.snap(!this.f.pool ? 'No pool yet. Get a key: every page on the way, root included, is read from disk. Then get it again.'
      : !this.f.clock ? 'An empty pool. Get a few keys and watch the slots fill. When they are full, new pages are not kept.'
      : !this.f.keep ? 'Fill the pool, then keep reading: the clock hand makes room, and pages read often keep their mark.'
      : !this.f.stats ? 'Set a key, then get it: the new version is already in the pool.'
      : 'Run 10 random gets, then stats, to see the hit rate. Try a smaller pool.');
    this.start(this.model.steps, false);
  }

  error(t) {
    this.$('.error').textContent = t;
  }
  key() {
    const k = this.$('[name=key]').value.trim().toLowerCase();
    if (!/^[a-z]$/.test(k)) { this.error('Type one letter, a to z.'); return null; }
    this.error('');
    return k;
  }
  get() {
    const k = this.key();
    if (!k) return;
    this.finish();
    this.start(this.model.get(k));
  }
  set() {
    const k = this.key();
    if (!k) return;
    this.finish();
    this.start(this.model.set(k));
  }
  random() {
    this.finish();
    const keys = Array.from({ length: 10 }, () => KEYS[Math.floor(Math.random() * 26)]);
    this.start(this.model.many(keys, `10 gets: ${keys.join(' ')}`));
  }
  sweep() {
    this.finish();
    this.start(this.model.many(KEYS, 'get a … get z'));
  }
  stats() {
    this.finish();
    this.start(this.model.stats());
  }

  draw({ state, focus }) {
    const con = this.$('.console');
    con.replaceChildren(...state.console.map((c) => {
      const li = make('li', '', c.line);
      if (c.answer !== undefined) li.append(make('b', '', c.answer));
      return li;
    }));
    con.scrollTop = con.scrollHeight;

    const inPool = new Set(state.table.map(([p]) => +p));
    const rows = [0, 1, 2].map((level) => {
      const row = make('div', 'row');
      for (const [id, n] of Object.entries(TREE)) {
        if (n.level !== level) continue;
        const pg = make('div', `pg ${n.kids ? 'inner' : ''} ${inPool.has(+id) ? 'in' : ''} ${focus.page === +id || focus.path?.includes(+id) ? 'hot' : ''}`, `page ${id}`);
        pg.append(make('small', '', n.kids ? (level ? `inner: ${n.keys.join(' ')}` : `root: ${n.keys.join(' ')}`) : `leaf ${n.range}${state.version[id] > 1 ? ` · v${state.version[id]}` : ''}`));
        row.append(pg);
      }
      return row;
    });
    this.$('.tree').replaceChildren(...rows);

    if (this.f.pool) {
      this.id$('poolInfo').textContent = `in RAM, ${state.table.length} of ${state.slots.length} slots used`;
      this.$('.slots').replaceChildren(...state.slots.map((s, i) => {
        const cls = [!s ? 'free' : '', this.f.clock && state.hand === i ? 'hand' : '', focus.slot === i ? (focus.hit ? 'hit' : focus.put ? 'put' : focus.chance ? 'chance' : focus.evict ? 'evict' : focus.drop ? 'evict' : '') : ''];
        const li = make('li', cls.join(' '));
        li.append(make('small', '', `slot ${i}`));
        if (s) {
          li.append(make('b', '', `page ${s.page}${s.version > 1 ? ` v${s.version}` : ''}`));
          if (this.f.clock && s.mark) li.append(make('span', 'mark', '✓'));
        } else li.append(make('b', '', focus.evict && focus.slot === i ? `page ${focus.evict} leaves` : 'free'));
        return li;
      }));
      const table = [...state.table].sort((a, b) => a[0] - b[0]);
      this.$('.table').replaceChildren(...(table.length ? table.map(([p, s]) => make('li', focus.page === +p ? 'hot' : '', `page ${p} → slot ${s}`)) : [make('li', '', '(empty)')]));
      const total = state.hits + state.misses;
      this.$('.counts').textContent = `hits ${state.hits} · misses ${state.misses} · evictions ${state.evictions}${total ? ` · ${Math.round((state.hits / total) * 100)}% from RAM` : ''}`;
    }
    const disk = this.id$('disk');
    disk.classList.toggle('busy', !!focus.disk);
    disk.textContent = `${focus.disk ? `Reading page ${focus.page} from disk… ` : ''}${state.disk} page ${state.disk === 1 ? 'read' : 'reads'} from disk so far.`;
  }
}

customElements.define('ocky-pool-demo', PoolDemo);
