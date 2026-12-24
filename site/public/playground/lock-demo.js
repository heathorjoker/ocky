// <ocky-lock-demo>: brick 1's sync.RWMutex. Several goroutines use the map
// at once, with ocky's lock or without any lock, tick by tick.
import { Player, SAY, make } from './player.js';

// Each command takes this many ticks inside the map.
const WORK = 2;

export const SCENES = {
  sets: { label: 'Two sets at once', ops: [['A', 'set', 'x', '1', 0], ['B', 'set', 'y', '2', 0]] },
  gets: { label: 'Two gets at once', ops: [['A', 'get', 'x', '', 0], ['B', 'get', 'y', '', 0]] },
  mixed: { label: 'Gets and a set', ops: [['A', 'get', 'x', '', 0], ['B', 'set', 'x', '9', 1], ['C', 'get', 'y', '', 1], ['D', 'get', 'x', '', 3]] },
};

// Plays the commands tick by tick and returns the steps.
export function simulate(ops, locked) {
  const map = new Map([['x', '5'], ['y', '7']]);
  const g = ops.map(([name, cmd, key, value, at]) => ({ name, cmd, key, value, at, state: 'idle', left: WORK, answer: '' }));
  const steps = [];
  const writer = (o) => o.cmd === 'set';
  let lock = { mode: 'free', by: [] };
  const snap = (text, extra = {}) =>
    steps.push({ text, lock: { ...lock, by: [...lock.by] }, map: [...map], g: g.map((o) => ({ ...o })), ...extra });
  snap(locked
    ? 'Every command must take the lock before it touches the map: Lock() to write, RLock() to read.'
    : 'No lock at all: every goroutine goes straight into the map.');

  for (let t = 1; t < 30; t++) {
    const said = [];
    // arrivals
    for (const o of g) if (o.state === 'idle' && o.at < t) { o.state = 'wait'; said.push(`${o.name} wants to ${o.cmd} ${o.key}`); }
    // finish work
    for (const o of g) {
      if (o.state !== 'in') continue;
      if (--o.left > 0) continue;
      if (writer(o)) { map.set(o.key, o.value); o.answer = 'OK'; } else o.answer = map.get(o.key);
      o.state = 'done';
      if (locked) {
        lock.by = lock.by.filter((n) => n !== o.name);
        if (!lock.by.length) lock.mode = 'free';
        said.push(`${o.name} is done and calls ${writer(o) ? 'Unlock()' : 'RUnlock()'}`);
      } else said.push(`${o.name} is done`);
    }
    // enter the map
    for (const o of g) {
      if (o.state !== 'wait') continue;
      if (!locked) { o.state = 'in'; said.push(`${o.name} goes into the map`); continue; }
      const waitingWriter = g.some((w) => w.state === 'wait' && writer(w) && w !== o && g.indexOf(w) < g.indexOf(o));
      if (writer(o) && lock.mode === 'free') { lock = { mode: 'write', by: [o.name] }; o.state = 'in'; said.push(`${o.name} gets Lock(): nobody else may touch the map now`); }
      else if (!writer(o) && lock.mode !== 'write' && !waitingWriter) { lock = { mode: 'read', by: [...lock.by, o.name] }; o.state = 'in'; said.push(`${o.name} gets RLock()${lock.by.length > 1 ? `, together with ${lock.by.filter((n) => n !== o.name).join(' and ')}: readers do not block each other` : ''}`); }
      else if (!o.waited) { o.waited = true; said.push(`${o.name} must wait: ${lock.mode === 'write' ? `${lock.by[0]} holds the write lock` : writer(o) ? `readers hold the lock` : 'a writer is waiting first'}`); }
    }
    // without a lock, a write at the same time as anything else is fatal
    if (!locked) {
      const inside = g.filter((o) => o.state === 'in');
      if (inside.length > 1 && inside.some(writer)) {
        const reads = inside.some((o) => !writer(o));
        snap(`${said.join('. ')}. ${inside.map((o) => o.name).join(' and ')} are inside the map at the same time, and one of them writes. Go stops the whole program with "fatal error: concurrent map ${reads && inside.filter(writer).length === 1 ? 'read and map write' : 'writes'}". The database is down.`, { crash: true, tick: t });
        return steps;
      }
    }
    if (said.length) snap(`${said.join('. ')}.`, { tick: t });
    if (g.every((o) => o.state === 'done')) break;
  }
  const answers = g.map((o) => `${o.name}: ${o.cmd} ${o.key}${o.value ? ' ' + o.value : ''} → ${o.answer}`).join(', ');
  snap(`All done, and the map is fine. ${answers}.${locked ? '' : ' Two readers without a lock happen to be safe; any write is not.'}`);
  return steps;
}

const html = `
<div class="card">
  <div class="tabs" role="group" aria-label="Lock or no lock">
    <button type="button" data-do="lockOn">With ocky's lock</button>
    <button type="button" data-do="lockOff">Without a lock</button>
  </div>
  <div class="bar" data-id="scenes"></div>
  ${SAY}
  <div class="grid">
    <div><h3>Goroutines</h3><ol class="lanes"></ol></div>
    <div><h3>The lock <small>mu, a sync.RWMutex</small></h3><p class="lockbox"></p>
      <h3>The map</h3><table class="kv"><tbody></tbody></table></div>
  </div>
</div>`;

const more = `
.grid { display: grid; gap: 1rem; padding: 0.9rem 1rem 1rem; }
@container (min-width: 40rem) { .grid { grid-template-columns: 3fr 2fr; } }
h3 small { font-weight: 400; font-size: 0.82rem; margin-left: 0.3rem; }
.lanes { list-style: none; margin: 0; padding: 0; display: grid; gap: 0.4rem; }
.lanes li { display: flex; gap: 0.7rem; align-items: center; padding: 0.45rem 0.7rem; border: 1px solid var(--line); border-radius: 9px; font-size: 0.88rem; color: var(--strong); }
.lanes code { font-family: var(--sl-font-mono, monospace), monospace; }
.lanes small { margin-left: auto; font-size: 0.8rem; font-weight: 600; }
.lanes li.wait { background: repeating-linear-gradient(45deg, #94a3b822 0 6px, transparent 6px 12px); }
.lanes li.in { background: #fde68a; color: #1f2937; border-color: #d97706; }
.lanes li.in.read { background: #bfdbfe; border-color: #2563eb; }
.lanes li.done { opacity: 0.7; }
.lanes li.boom { background: #fecaca; color: #7f1d1d; border-color: #dc2626; }
.lockbox { margin: 0 0 0.9rem; padding: 0.6rem 0.8rem; border-radius: 9px; border: 2px solid var(--line); font-weight: 600; color: var(--strong); }
.lockbox.write { border-color: #d97706; } .lockbox.read { border-color: #2563eb; } .lockbox.none { border-style: dashed; }
.kv { border-collapse: collapse; font: 0.88rem var(--sl-font-mono, monospace), monospace; }
.kv td { padding: 0.25rem 0.7rem; border: 1px solid var(--line); color: var(--strong); }
.kv.boom td { background: #fecaca; color: #7f1d1d; }
`;

class LockDemo extends Player {
  connectedCallback() {
    if (this.shadowRoot) return;
    this.setup(html, more);
    this.locked = true;
    this.scene = 'sets';
    this.id$('scenes').replaceChildren(...Object.entries(SCENES).map(([k, s]) => {
      const b = make('button', '', s.label);
      b.type = 'button';
      b.dataset.do = 'pick';
      b.dataset.scene = k;
      return b;
    }));
    this.run(false);
  }
  lockOn() { this.locked = true; this.run(); }
  lockOff() { this.locked = false; this.run(); }
  pick(b) { this.scene = b.dataset.scene; this.run(); }
  run(play = true) {
    this.$('[data-do=lockOn]').setAttribute('aria-pressed', this.locked);
    this.$('[data-do=lockOff]').setAttribute('aria-pressed', !this.locked);
    this.$$('[data-do=pick]').forEach((b) => b.classList.toggle('main', b.dataset.scene === this.scene));
    this.start(simulate(SCENES[this.scene].ops, this.locked), play);
  }
  draw(s) {
    this.$('.lanes').replaceChildren(...s.g.map((o) => {
      const li = make('li', `${o.state} ${o.cmd === 'get' ? 'read' : ''} ${s.crash && o.state === 'in' ? 'boom' : ''}`);
      li.append(make('b', '', `Goroutine ${o.name}`), make('code', '', `${o.cmd} ${o.key}${o.value ? ' ' + o.value : ''}`),
        make('small', '', { idle: 'not started', wait: 'waiting', in: o.cmd === 'get' ? 'reading the map' : 'writing the map', done: `→ ${o.answer}` }[o.state]));
      return li;
    }));
    const box = this.$('.lockbox');
    box.className = `lockbox ${this.locked ? s.lock.mode : 'none'}`;
    box.textContent = !this.locked ? 'No lock: nothing stops two goroutines.' : s.lock.mode === 'free' ? 'Free' : s.lock.mode === 'write' ? `Write-locked by ${s.lock.by[0]}: everyone else waits` : `Read-locked by ${s.lock.by.join(' and ')}: more readers may join, writers wait`;
    this.$('.kv').className = `kv ${s.crash ? 'boom' : ''}`;
    this.$('.kv tbody').replaceChildren(...s.map.map(([k, v]) => {
      const tr = make('tr');
      tr.append(make('td', '', k), make('td', '', s.crash ? '???' : v));
      return tr;
    }));
  }
}

customElements.define('ocky-lock-demo', LockDemo);
