// <ocky-query-demo step="1..5">: brick 9's query language. Type a line and
// watch it go through the lexer (tokens), the parser (statements) and the
// executor (results), or stop at the exact column of a mistake.
// The rules live in query-model.js; this file only draws.
import { Session, QueryError, lex, parse, show, text, features } from './query-model.js';
import { Player, SAY, make } from './player.js';

const PRESETS = {
  2: ["SET 'my key' \"it's\" ; GET x", "set a 'it''s'", "set a 'oops", 'GET set'],
  3: ['sett a 1', 'set a', 'set a hello world', 'keys from a from b', 'keys limit 0', "SET 'my key' 'hello world'; GET 'my key'"],
  4: ["set greeting 'hello world'; scan", 'count from b', 'set a 1; set b', 'begin; set a 1; begin', 'keys from b to d limit 1', 'del nobody'],
  5: ["set greeting 'hello world'; scan", 'BEGIN; set a 1; set b 2; COMMIT', 'sett x 1', 'set greeting hello world', 'begin; del alice; keys', 'rollback', 'help'],
};
PRESETS[1] = ["SET 'my key' 'hello world'; GET 'my key'", 'scan from b', 'set a hello world'];

const html = `
<div class="card">
  <form class="bar" data-id="form">
    <label class="grow">Query<input name="q" autocomplete="off" autocapitalize="off" spellcheck="false"></label>
    <button class="main">Run</button>
    <button type="button" data-do="reset">Start over</button>
  </form>
  <div class="chips" data-id="chips"></div>
  ${SAY}
  <section data-id="shellBox">
    <h3>The shell</h3>
    <pre class="console" data-id="con"></pre>
  </section>
  <section>
    <h3><span class="n">1</span> Lexer <small>characters → tokens. It knows nothing about commands.</small></h3>
    <div class="chars" data-id="chars"></div>
    <ol class="tokens" data-id="tokens"></ol>
  </section>
  <section data-id="parseBox">
    <h3><span class="n">2</span> Parser <small>tokens → statements, plain data</small></h3>
    <ol class="stmts" data-id="stmts"></ol>
  </section>
  <section data-id="execBox">
    <h3><span class="n">3</span> Executor <small>statements → results, on the database</small></h3>
    <div class="two">
      <ol class="results" data-id="results"></ol>
      <div><h4>The database <small data-id="txInfo"></small></h4><table class="kv"><tbody data-id="db"></tbody></table></div>
    </div>
  </section>
</div>`;

const more = `
.grow { flex: 1 1 18rem; } .grow input { width: 100%; box-sizing: border-box; font-family: var(--sl-font-mono, monospace), monospace; }
.chips { display: flex; flex-wrap: wrap; gap: 0.35rem; padding: 0 1rem 0.8rem; }
.chips button { font: 0.78rem var(--sl-font-mono, monospace), monospace; padding: 0.2rem 0.5rem; }
section { padding: 0.8rem 1rem; border-top: 1px solid var(--line); }
h3 small, h4 small { font-weight: 400; font-size: 0.82rem; margin-left: 0.3rem; color: var(--sl-color-text, #555); }
h4 { margin: 0 0 0.4rem; font-size: 0.95rem; color: var(--strong); }
.n { display: inline-grid; place-items: center; width: 1.4rem; height: 1.4rem; border-radius: 50%; background: var(--accent, #c2410c); color: #fff; font-size: 0.8rem; margin-right: 0.3rem; }
.chars { display: flex; flex-wrap: wrap; gap: 1px; font: 0.95rem var(--sl-font-mono, monospace), monospace; margin: 0.4rem 0 0.6rem; }
.chars span { display: grid; justify-items: center; min-width: 1.15rem; padding: 0.15rem 0 0; border-radius: 4px; color: var(--strong); }
.chars span small { font-size: 0.6rem; color: var(--sl-color-text, #777); }
.chars .word { background: #dbeafe; color: #1e3a8a; } .chars .string { background: #fef3c7; color: #78350f; } .chars .semi { background: #e9d5ff; color: #4c1d95; }
.chars .now { outline: 2px solid #d97706; }
.chars .bad { background: #fecaca; color: #7f1d1d; outline: 2px solid #dc2626; }
.tokens, .stmts, .results { list-style: none; margin: 0; padding: 0; display: flex; flex-wrap: wrap; gap: 0.4rem; font: 0.82rem var(--sl-font-mono, monospace), monospace; }
.stmts, .results { flex-direction: column; }
.tokens li { padding: 0.3rem 0.5rem; border-radius: 8px; border: 2px solid transparent; line-height: 1.3; }
.tokens li small { display: block; font-size: 0.68rem; opacity: 0.8; }
.tokens .word { background: #dbeafe; color: #1e3a8a; } .tokens .string { background: #fef3c7; color: #78350f; } .tokens .semi { background: #e9d5ff; color: #4c1d95; } .tokens .end { background: #e5e7eb; color: #374151; }
.tokens li.now, .stmts li.now, .results li.now { border-color: #d97706; }
.stmts li, .results li { padding: 0.35rem 0.6rem; border-radius: 8px; border: 2px solid var(--line); color: var(--strong); white-space: pre-wrap; }
.err { padding: 0.5rem 0.7rem; border-radius: 8px; background: #fee2e2; color: #7f1d1d; font: 0.82rem var(--sl-font-mono, monospace), monospace; white-space: pre; overflow-x: auto; }
.results li.fail { background: #fee2e2; color: #7f1d1d; border-color: #dc2626; }
.results li.skip { opacity: 0.5; border-style: dashed; }
.kv { border-collapse: collapse; font: 0.85rem var(--sl-font-mono, monospace), monospace; color: var(--strong); }
.kv td { padding: 0.2rem 0.8rem 0.2rem 0; border-bottom: 1px solid var(--line); }
.kv tr.tx td { background: #fde68a; color: #1f2937; }
.kv td.gone { text-decoration: line-through; }
.console { margin: 0.4rem 0 0; padding: 0.6rem 0.8rem; max-height: 16rem; overflow: auto; background: #111827; color: #e5e7eb; border-radius: 10px; font: 0.8rem/1.55 var(--sl-font-mono, monospace), monospace; white-space: pre; }
.console .p { color: #94a3b8; } .console .e { color: #fca5a5; } .console .o { color: #86efac; }
.none { color: var(--sl-color-text, #666); font-style: italic; }
`;

class QueryDemo extends Player {
  connectedCallback() {
    if (this.shadowRoot) return;
    this.setup(html, more);
    const s = Math.min(5, Math.max(1, this.stepNo));
    this.f = features(s);
    this.id$('parseBox').hidden = !this.f.parse;
    this.id$('execBox').hidden = !this.f.exec;
    this.id$('shellBox').hidden = !this.f.shell;
    const presets = PRESETS[s];
    this.$('[name=q]').value = presets[0];
    this.id$('chips').replaceChildren(...presets.map((p) => {
      const b = make('button', '', p);
      b.type = 'button';
      b.addEventListener('click', () => { this.$('[name=q]').value = p; this.run(); });
      return b;
    }));
    this.id$('form').addEventListener('submit', (e) => { e.preventDefault(); this.run(); });
    this.reset();
  }

  reset() {
    this.session = new Session();
    this.con = [];
    this.steps = null;
    const st = this.blank('');
    st.text = this.f.shell ? 'The shell hands each line to the lexer, the parser and the executor, and prints the results. Try a mistake to see the ^.'
      : this.f.exec ? 'Run a line: it is cut into tokens, parsed into statements, then run on the small database on the right.'
        : this.f.parse ? 'Run a line: the lexer cuts it into tokens, then the parser builds statements, or points at the column of the mistake.'
          : 'Run a line: the lexer cuts it into tokens, each with the column where it starts.';
    this.start([st], false);
  }

  blank(line) {
    return { text: '', focus: {}, state: { line, tokens: [], nt: 0, stmts: [], ns: 0, results: [], nr: 0, error: null, db: this.dbRows(), tx: !!this.session.tx, con: [...this.con] } };
  }
  dbRows() {
    const v = this.session.view();
    const keys = new Set([...v.keys(), ...(this.session.tx?.keys() ?? [])]);
    return [...keys].sort().map((k) => [k, v.get(k) ?? null, this.session.tx?.has(k) ?? false]);
  }

  run() {
    const line = this.$('[name=q]').value;
    if (!line.trim()) return;
    this.finish();
    const steps = [];
    const base = this.blank(line);
    const push = (text, change, quick) => {
      const prev = steps.length ? steps.at(-1).state : base.state;
      steps.push({ text, focus: change.focus ?? {}, quick, state: { ...prev, ...change.state } });
    };

    // 1. the lexer
    let tokens;
    let lexError = null;
    try { tokens = lex(line); } catch (e) { lexError = e; }
    if (lexError) {
      const partial = [];
      push(`The lexer reads from left to right… and finds a quote at column ${lexError.pos + 1} that is never closed. The only mistake a lexer can find.`, { state: { error: { pos: lexError.pos, msg: lexError.message, stage: 'lexer' }, tokens: partial } });
      this.shell(line, [], { pos: lexError.pos, msg: lexError.message }, steps);
      return this.start(steps);
    }
    push(`The lexer reads "${line}" from left to right and cuts it into ${tokens.length} tokens. Spaces are thrown away.`, { state: { tokens } }, 1600);
    tokens.forEach((t, i) => push(
      t.kind === 'end' ? `The last token is always "end", at column ${t.pos + 1}.`
        : t.kind === 'string' ? `A string at column ${t.pos + 1}: ${t.raw} becomes ${JSON.stringify(t.text)}, without its quotes.`
          : t.kind === 'semi' ? `A ; at column ${t.pos + 1}: it separates statements.`
            : `A word at column ${t.pos + 1}: "${t.text}". The lexer does not know whether it is a command or a key.`,
      { state: { nt: i + 1 }, focus: { token: i } }, 900));
    if (!this.f.parse) return this.start(steps);

    // 2. the parser
    let stmts;
    try { stmts = parse(line).stmts; } catch (e) {
      if (!(e instanceof QueryError)) throw e;
      const ti = tokens.findIndex((t) => t.pos === e.pos);
      push(`The parser stops at column ${e.pos + 1}: ${e.message}. Nothing runs, not even the statements before it.`, { state: { error: { pos: e.pos, msg: e.message, stage: 'parser' } }, focus: { token: ti } });
      this.shell(line, [], { pos: e.pos, msg: e.message }, steps);
      return this.start(steps);
    }
    push(stmts.length ? `The parser takes tokens from the front, one grammar rule at a time, and builds ${stmts.length} ${stmts.length === 1 ? 'statement' : 'statements'}.` : 'Only ; and spaces: no statements.', { state: { stmts } }, 1400);
    stmts.forEach((s, i) => push(`${s.op}${s.op === 'SET' ? ' takes two texts: a key and a value' : s.op === 'GET' || s.op === 'DEL' ? ' takes one text: the key' : s.op === 'KEYS' || s.op === 'SCAN' || s.op === 'COUNT' ? ' takes FROM, TO' + (s.op === 'COUNT' ? '' : ' and LIMIT') + ', in any order, each at most once' : ' takes nothing'}. The statement is plain data now: ${show(s)}.`,
      { state: { ns: i + 1 }, focus: { stmt: i, tokens: s.tokens } }, 1500));
    if (!this.f.exec) return this.start(steps);

    // 3. the executor, stopping at the first failure
    const results = [];
    let failed = null;
    push('The whole line parsed, so now the executor runs the statements in order.', {}, 1200);
    for (let i = 0; i < stmts.length; i++) {
      let r;
      try { r = this.session.exec(stmts[i]); } catch (e) { failed = e.message; }
      if (failed) {
        results.push({ fail: failed });
        push(`${stmts[i].op} fails: ${failed}. The executor stops here; ${i ? `the ${i} statement${i > 1 ? 's' : ''} before it already ran` : 'nothing ran'}.`, { state: { results: [...results], nr: results.length, db: this.dbRows(), tx: !!this.session.tx }, focus: { result: i } });
        break;
      }
      results.push({ lines: text(r), quit: r.kind === 'quit' });
      push(`${show(stmts[i])} → ${r.kind === 'quit' ? 'quit' : text(r).join(', ')}${this.session.tx && /SET|DEL/.test(stmts[i].op) ? ' (inside the open transaction)' : ''}.`,
        { state: { results: [...results], nr: results.length, db: this.dbRows(), tx: !!this.session.tx }, focus: { result: i } }, 1300);
      if (r.kind === 'quit') break;
    }
    this.shell(line, results, failed && { msg: failed }, steps);
    this.start(steps);
  }

  // Step 5: what the shell prints for this line.
  shell(line, results, error, steps) {
    if (!this.f.shell) return;
    const wasTx = this.lastTx ?? false;
    const prompt = wasTx ? 'ocky*> ' : 'ocky> ';
    const out = [{ p: prompt, t: line }];
    for (const r of results) {
      if (r.quit) { out.push({ o: '(in the real shell, EXIT would end it here)' }); break; }
      if (r.lines) for (const l of r.lines) out.push({ o: l });
    }
    if (error?.pos !== undefined) out.push({ e: `${' '.repeat(prompt.length + [...line.slice(0, error.pos)].length)}^ ${error.msg}` });
    else if (error) out.push({ e: `error: ${error.msg}` });
    this.con.push(...out);
    this.lastTx = !!this.session.tx;
    const last = steps.at(-1);
    steps.push({ text: error?.pos !== undefined ? 'The shell prints the line\'s mistake with a ^ right under its column, because every error carries the column of its token.' : this.session.tx ? 'The shell prints each result. A transaction is open, so the next prompt is ocky*>.' : 'The shell prints each result as text. The same results could be sent over a network instead: that is brick 10.', focus: {}, state: { ...last.state, con: [...this.con] } });
  }

  draw({ state, focus }) {
    // the characters, coloured by token
    const kindAt = new Array(state.line.length).fill('');
    const shown = state.tokens.slice(0, state.nt || (state.error?.stage ? state.tokens.length : 0));
    shown.forEach((t) => {
      const len = t.kind === 'string' ? t.raw.length : t.text.length;
      for (let i = t.pos; i < t.pos + len; i++) kindAt[i] = t.kind;
    });
    const now = focus.token !== undefined ? state.tokens[focus.token] : null;
    const nowLen = now ? (now.kind === 'string' ? now.raw.length : Math.max(1, now.text.length)) : 0;
    const chars = [...state.line].map((c, i) => {
      const bad = state.error && state.error.pos === i;
      const span = make('span', `${kindAt[i]} ${now && i >= now.pos && i < now.pos + nowLen ? 'now' : ''} ${bad ? 'bad' : ''}`);
      span.append(c === ' ' ? '\u00a0' : c, make('small', '', String(i + 1)));
      return span;
    });
    if (state.error && state.error.pos === state.line.length) chars.push(Object.assign(make('span', 'bad'), { textContent: '␄' }));
    this.id$('chars').replaceChildren(...chars);

    const toks = state.tokens.slice(0, state.nt);
    this.id$('tokens').replaceChildren(...(toks.length ? toks.map((t, i) => {
      const li = make('li', `${t.kind} ${focus.token === i ? 'now' : ''}`, t.kind === 'end' ? 'end' : t.kind === 'semi' ? ';' : t.kind === 'string' ? JSON.stringify(t.text) : t.text);
      li.append(make('small', '', `${t.kind} · col ${t.pos + 1}`));
      return li;
    }) : state.error?.stage === 'lexer' ? [this.errBox(state)] : [make('li', 'none', '(run a line)')]));

    if (this.f.parse) {
      const st = state.stmts.slice(0, state.ns);
      this.id$('stmts').replaceChildren(...(state.error?.stage === 'parser' ? [this.errBox(state)]
        : st.length ? st.map((s, i) => make('li', focus.stmt === i ? 'now' : '', show(s))) : [make('li', 'none', state.error ? '(the lexer stopped first)' : '(waiting for tokens)')]));
    }
    if (this.f.exec) {
      const rs = state.results.slice(0, state.nr);
      const skipped = state.stmts.length - rs.length;
      this.id$('results').replaceChildren(...(rs.length ? [
        ...rs.map((r, i) => make('li', `${r.fail ? 'fail' : ''} ${focus.result === i ? 'now' : ''}`, r.fail ? `error: ${r.fail}` : r.quit ? 'quit' : r.lines.join('\n'))),
        ...(rs.at(-1).fail && skipped > 0 ? [make('li', 'skip', `${skipped} statement${skipped > 1 ? 's' : ''} not run`)] : []),
      ] : [make('li', 'none', state.error ? '(nothing runs: the line has a mistake)' : '(waiting for statements)')]));
      this.id$('db').replaceChildren(...state.db.map(([k, v, tx]) => {
        const tr = make('tr', tx ? 'tx' : '');
        tr.append(make('td', v === null ? 'gone' : '', k), make('td', '', v === null ? '(deleted, not yet committed)' : v));
        return tr;
      }));
      this.id$('txInfo').textContent = state.tx ? 'a transaction is open; its changes are yellow' : '';
    }
    if (this.f.shell) {
      const con = this.id$('con');
      con.replaceChildren(...state.con.flatMap((l) => {
        if (l.p) return [make('span', 'p', l.p), l.t + '\n'];
        if (l.e) return [make('span', 'e', l.e + '\n')];
        return [make('span', 'o', l.o + '\n')];
      }));
      if (!state.con.length) con.textContent = 'ocky> ';
      con.scrollTop = con.scrollHeight;
    }
  }

  errBox(state) {
    const e = state.error;
    const li = make('li', 'err');
    li.textContent = `${state.line}\n${' '.repeat([...state.line.slice(0, e.pos)].length)}^ at column ${e.pos + 1}: ${e.msg}`;
    return li;
  }
}

customElements.define('ocky-query-demo', QueryDemo);
