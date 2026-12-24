// <ocky-tx-demo step="1..5">: brick 8's transactions. A writer with a
// basket, a reader beside it, the log with its ✓ marks, and power cuts.
// The rules live in tx-model.js; this file only draws.
import { TxLab, features } from './tx-model.js';
import { Player, SAY, make } from './player.js';

const html = `
<div class="card lab">
  <div class="left">
    <h3>Writer <small data-id="wHint"></small></h3>
    <form class="bar" data-id="wForm">
      <label class="grow">Command<input name="cmd" value="set anna 70" autocomplete="off" autocapitalize="off" spellcheck="false"></label>
      <button class="main">Run</button>
    </form>
    <div class="chips" data-id="chips"></div>
    <p class="error" role="alert"></p>
    <ol class="console" data-id="wCon" aria-label="Writer"></ol>
    <div class="bar">
      <button type="button" data-do="transfer">Move 30 from anna to ben</button>
      <button type="button" data-do="transferCut">…and cut the power in the middle</button>
    </div>
    <div class="bar" data-id="crashBar">
      <button type="button" data-do="cutNow">Cut the power</button>
      <button type="button" data-do="cutPages">Commit, but cut the power before the ✓</button>
    </div>
    <div class="bar">
      <button type="button" data-do="restart">Start ocky</button>
      <button type="button" data-do="reset">Start over</button>
    </div>
    <div class="bar" data-id="speedBar">
      <button type="button" data-do="slow">100 sets, each on its own</button>
      <button type="button" data-do="fast">100 sets in one transaction</button>
    </div>
  </div>
  <div class="right">
    ${SAY}
    <section class="two">
      <div>
        <h4>What everyone else sees <small>the committed state</small></h4>
        <table class="kv"><tbody data-id="committed"></tbody></table>
      </div>
      <div data-id="basketBox">
        <h4>Basket <small>this transaction only, in RAM</small></h4>
        <div class="basket" data-id="basket"></div>
      </div>
    </section>
    <section data-id="readerBox">
      <h4>A reader, at the same time <small data-id="lockInfo"></small></h4>
      <form class="bar" data-id="rForm">
        <label>Key<input name="rkey" value="anna" autocomplete="off" autocapitalize="off" spellcheck="false"></label>
        <button class="main">Reader: get</button>
        <button type="button" data-do="other" data-id="otherBtn">A second writer: begin</button>
      </form>
      <ol class="console small" data-id="rCon" aria-label="Reader"></ol>
    </section>
    <section>
      <h4>The log file on disk <small data-id="fsyncs"></small></h4>
      <ol class="log" data-id="log"></ol>
    </section>
  </div>
</div>`;

const more = `
.lab { display: grid; }
.left { border-bottom: 1px solid var(--line); min-width: 0; padding-top: 0.6rem; }
.left h3 { margin: 0 1rem; }
.right { min-width: 0; }
.grow { flex: 1 1 12rem; } .grow input { width: 100%; box-sizing: border-box; }
section { padding: 0.8rem 1rem; border-bottom: 1px solid var(--line); }
section:last-child { border-bottom: 0; }
h3 small, h4 small { font-weight: 400; font-size: 0.82rem; margin-left: 0.3rem; color: var(--sl-color-text, #555); }
h4 { margin: 0 0 0.4rem; font-size: 0.95rem; color: var(--strong); }
.chips { display: flex; flex-wrap: wrap; gap: 0.35rem; margin: 0 1rem 0.4rem; }
.chips button { font: 0.78rem var(--sl-font-mono, monospace), monospace; padding: 0.2rem 0.5rem; }
.console { list-style: none; margin: 0 1rem 0.6rem; padding: 0.6rem 0.8rem; height: 10rem; overflow: auto; background: #111827; color: #e5e7eb; border-radius: 10px;
  font: 0.8rem/1.55 var(--sl-font-mono, monospace), monospace; }
.console.small { margin: 0.4rem 0 0; height: 5.5rem; }
.console li::before { content: attr(data-p); color: #94a3b8; }
.console li.sys::before { content: ''; }
.console li.sys { color: #94a3b8; }
.console b { display: block; font-weight: 400; color: #86efac; white-space: pre-wrap; }
.console b.err { color: #fca5a5; } .console b.wait { color: #fcd34d; }
.kv { border-collapse: collapse; font: 0.88rem var(--sl-font-mono, monospace), monospace; color: var(--strong); }
.kv td { padding: 0.25rem 0.8rem 0.25rem 0; border-bottom: 1px solid var(--line); }
.kv tr.hot td { background: #bbf7d0; color: #14532d; }
.basket { min-height: 3rem; padding: 0.5rem; border: 2px dashed var(--line); border-radius: 10px; font: 0.85rem var(--sl-font-mono, monospace), monospace; color: var(--strong); }
.basket.open { border-color: #d97706; border-style: solid; }
.basket.thrown { border-color: #dc2626; background: #fee2e2; color: #7f1d1d; }
.basket div { padding: 0.15rem 0; } .basket div.hot { background: #fde68a; color: #1f2937; }
.log { list-style: none; margin: 0; padding: 0; display: flex; flex-wrap: wrap; gap: 0.3rem; font: 0.78rem var(--sl-font-mono, monospace), monospace; }
.log li { padding: 0.25rem 0.45rem; border-radius: 6px; background: #e0e7ff; color: #1e1b4b; }
.log li.mark { background: #bbf7d0; color: #14532d; font-weight: 700; }
.log li.fresh { outline: 2px dashed #d97706; }
.log li.hot { background: #fde68a; color: #1f2937; }
.log li.none { background: none; color: var(--sl-color-text, #666); }
.fs.hot { color: #b91c1c; font-weight: 600; }
.down { outline: 3px solid #dc2626; outline-offset: -3px; }
.lockbadge { font-weight: 600; color: #b45309; }
@container (min-width: 52rem) {
  .lab { grid-template-columns: 21rem minmax(0, 1fr); }
  .left { border-bottom: 0; border-right: 1px solid var(--line); }
  .console { height: 14rem; }
}
`;

class TxDemo extends Player {
  connectedCallback() {
    if (this.shadowRoot) return;
    this.setup(html, more);
    this.f = features(this.stepNo);
    this.id$('wForm').addEventListener('submit', (e) => { e.preventDefault(); this.cmd(this.$('[name=cmd]').value); });
    this.id$('rForm').addEventListener('submit', (e) => { e.preventDefault(); this.readKey(); });
    const chips = this.f.tx ? ['begin', 'set anna 70', 'set ben 80', 'get anna', 'commit', 'rollback'] : ['set anna 70', 'set ben 80', 'get anna', 'del ben'];
    if (this.f.shell) chips.push('exit');
    this.id$('chips').replaceChildren(...chips.map((c) => {
      const b = make('button', '', c);
      b.type = 'button';
      b.addEventListener('click', () => { this.$('[name=cmd]').value = c; this.cmd(c); });
      return b;
    }));
    this.id$('basketBox').hidden = false;
    this.id$('otherBtn').hidden = !this.f.iso;
    this.id$('crashBar').hidden = !this.f.crash;
    this.$('[data-do=cutPages]').hidden = !this.f.crash;
    this.id$('speedBar').hidden = !this.f.crash;
    this.id$('wHint').textContent = this.f.shell ? 'the ocky shell' : this.f.tx ? 'a Go program calling Begin, Set, Commit' : 'every change is saved on its own';
    this.reset();
  }

  reset() {
    this.model = new TxLab(this.stepNo);
    this.error('');
    const s = this.stepNo;
    this.model.snap(s <= 1 ? 'anna has 100, ben has 50. Move 30 from anna to ben, and cut the power in the middle: the money is lost.'
      : s === 2 ? 'Type begin, a few sets, then commit or rollback. While the transaction runs, try the reader: it has to wait.'
      : s === 3 ? 'Begin, set anna 70, then let the reader get anna: it sees 100 at once. Commit, and it sees 70.'
      : s === 4 ? 'The shell prompt shows ocky*> while a transaction is open. exit rolls it back.'
      : 'Cut the power at any moment, then Start ocky: a transaction is always there completely or not at all.');
    this.start(this.model.steps, false);
  }

  error(t) { this.$('.error').textContent = t; }

  cmd(line) {
    if (!line.trim()) return;
    this.finish();
    this.start(this.model.run(line));
  }
  readKey() {
    const k = this.$('[name=rkey]').value.trim();
    if (!k) return;
    this.finish();
    this.start(this.model.read(k));
  }
  other() { this.finish(); this.start(this.model.secondWriter()); }
  transfer() { this.finish(); this.start(this.model.transfer('ok')); }
  transferCut() { this.finish(); this.start(this.model.transfer('cut')); }
  cutNow() { this.finish(); this.start(this.model.cut()); }
  cutPages() { this.finish(); this.start(this.model.cut('pages')); }
  restart() { this.finish(); this.start(this.model.restart()); }
  slow() { this.finish(); this.start(this.model.speed(false)); }
  fast() { this.finish(); this.start(this.model.speed(true)); }

  prompt(open) {
    if (this.f.shell) return open ? 'ocky*> ' : 'ocky> ';
    return this.f.tx ? (open ? 'tx> ' : 'go> ') : 'ocky> ';
  }

  draw({ state, focus }) {
    // writer console: the prompt shows whether a transaction was open
    let open = false;
    const w = state.writer.map((c) => {
      const li = make('li', c.line.startsWith('(') ? 'sys' : '', c.line);
      li.dataset.p = this.prompt(open);
      const l = c.line.trim().toLowerCase();
      if (c.answer !== undefined) {
        li.append(make('b', c.cls || '', c.answer));
        if (l === 'begin' && c.answer === 'OK') open = true;
        if ((l === 'commit' || l === 'rollback' || l === 'exit') && !c.cls) open = false;
      }
      if (c.line === '(ocky starts)' || c.line.startsWith('begin;')) open = false;
      return li;
    });
    if (state.down) open = false;
    const wc = this.id$('wCon');
    wc.replaceChildren(...w);
    wc.scrollTop = wc.scrollHeight;
    this.id$('wCon').classList.toggle('down', state.down);

    const rc = this.id$('rCon');
    rc.replaceChildren(...state.reader.map((c) => {
      const li = make('li', '', c.line);
      li.dataset.p = 'ocky> ';
      if (c.answer !== undefined) li.append(make('b', c.wait ? 'wait' : c.cls || '', c.answer));
      return li;
    }));
    rc.scrollTop = rc.scrollHeight;

    const hot = new Set([].concat(focus.committed === true ? state.committed.map(([k]) => k) : focus.committed ?? []));
    this.id$('committed').replaceChildren(...(state.down
      ? [Object.assign(make('tr'), { innerHTML: '<td>(power off: nothing in RAM)</td>' })]
      : state.committed.map(([k, v]) => {
        const tr = make('tr', hot.has(k) ? 'hot' : '');
        tr.append(make('td', '', k), make('td', '', v));
        return tr;
      })));

    const bk = this.id$('basket');
    bk.className = `basket ${state.open ? 'open' : ''} ${focus.thrown || (focus.down && !state.open) ? 'thrown' : ''}`;
    if (state.open && state.basket.length) {
      bk.replaceChildren(...state.basket.map(([k, v]) => make('div', focus.basket === k ? 'hot' : '', v === null ? `del ${k}` : `${k} = ${v}`)));
    } else bk.textContent = focus.thrown ? 'thrown away' : focus.down ? 'lost with the power' : state.open ? '(empty, waiting for changes)' : this.f.tx ? 'no transaction open' : 'each change gets its own basket';

    const lock = this.id$('lockInfo');
    lock.textContent = state.open ? (this.f.iso ? `writer lock: held${state.other ? ', a second writer waits' : ''}` : 'writer lock held: readers wait too') : 'writer lock: free';
    lock.className = state.open ? 'lockbadge' : '';

    const log = this.id$('log');
    log.replaceChildren(...(state.log.length ? state.log.map((e, i) => make('li', `${e.kind === 'mark' ? 'mark' : ''} ${e.fresh ? 'fresh' : ''} ${focus.log === i ? 'hot' : ''}`, e.kind === 'mark' ? `✓ ${e.n}` : e.value === null ? `del ${e.key}` : `${e.key}=${e.value}`)) : [make('li', 'none', '(empty: the database file holds anna=100, ben=50)')]));
    const fs = this.id$('fsyncs');
    fs.className = `fs ${focus.fsync ? 'hot' : ''}`;
    fs.textContent = `${state.fsyncs} fsync${state.fsyncs === 1 ? '' : 's'} so far, about ${state.ms < 20 ? state.ms.toFixed(1) : Math.round(state.ms)} ms waiting for the disk`;

    this.$('[data-do=restart]').disabled = !state.down;
  }
}

customElements.define('ocky-tx-demo', TxDemo);
