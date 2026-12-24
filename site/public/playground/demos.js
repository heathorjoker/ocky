// <ocky-demos>: the Demos page. Bricks across the top, the steps of the
// chosen brick below, then the demo for that step. The choice is kept in the
// address (?brick=5&step=4), so a note can link straight to a step.
import { BRICKS } from './demo-steps.js';

const root = new URL('../', import.meta.url).pathname; // the site's base, with a slash

const esc = (s) => String(s).replace(/[&<>"]/g, (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;' })[c]);

class Demos extends HTMLElement {
  connectedCallback() {
    if (this.ready) return;
    this.ready = true;
    const q = new URLSearchParams(location.search);
    this.pick(+q.get('brick') || 1, +q.get('step') || 0, false);
    this.addEventListener('click', (e) => {
      const b = e.target.closest('button[data-brick]');
      if (!b) return;
      this.pick(+b.dataset.brick, +(b.dataset.step ?? 0), true);
      if (b.dataset.step) this.querySelector('.step-card')?.scrollIntoView({ behavior: 'smooth', block: 'nearest' });
    });
    addEventListener('popstate', () => {
      const p = new URLSearchParams(location.search);
      this.pick(+p.get('brick') || 1, +p.get('step') || 0, false);
    });
  }

  // step 0 means: the newest built step of that brick
  pick(n, s, push) {
    const brick = BRICKS.find((b) => b.n === n) ?? BRICKS[0];
    const built = brick.steps.map((st, i) => (st.planned ? 0 : i + 1)).filter(Boolean);
    const step = s && brick.steps[s - 1] ? s : (built.at(-1) ?? 1);
    if (push) history.pushState(null, '', `?brick=${brick.n}&step=${step}`);
    this.brick = brick;
    this.step = step;
    this.render();
  }

  render() {
    const { brick, step } = this;
    const st = brick.steps[step - 1];
    const planned = st.planned || brick.planned;
    const notes = brick.notes ? `${root}bricks/${brick.notes}/${st.anchor && !planned ? `#${st.anchor}` : ''}` : '';
    this.innerHTML = `
      <nav class="bricks" aria-label="Bricks">
        ${BRICKS.map((b) => `<button type="button" data-brick="${b.n}" aria-pressed="${b === brick}" class="${b.planned ? 'later' : ''}" title="${esc(b.title)}">
          <span>Brick ${b.n}</span><small>${esc(b.title)}</small></button>`).join('')}
      </nav>
      <h2 class="brick-title">Brick ${brick.n}: ${esc(brick.title)}${brick.planned ? ' <em>planned</em>' : ''}</h2>
      <ol class="steps" aria-label="Steps of brick ${brick.n}">
        ${brick.steps.map((x, i) => `<li><button type="button" data-brick="${brick.n}" data-step="${i + 1}" aria-pressed="${i + 1 === step}" class="${x.planned || brick.planned ? 'later' : ''}">
          <b>${i + 1}</b> ${esc(x.title)}</button></li>`).join('')}
      </ol>
      <section class="step-card">
        <h3>Step ${step}: ${esc(st.title)}${planned ? ' <em>not built yet</em>' : ''}</h3>
        <p>${esc(st.adds)}</p>
        ${st.try?.length ? `<p class="try-head">Try this</p><ul>${st.try.map((t) => `<li>${esc(t)}</li>`).join('')}</ul>` : ''}
        ${notes ? `<p class="to-notes"><a href="${notes}">Read the notes for this step →</a></p>` : ''}
      </section>
      <div class="stage-slot"></div>`;
    const slot = this.querySelector('.stage-slot');
    if (planned) {
      slot.innerHTML = `<p class="wait">The demo for this step arrives when the step is built. Until then, the steps before it show ocky as it is today.</p>`;
      return;
    }
    const [tag, script] = st.demo;
    import(`./${script}`).then(() => {
      const el = document.createElement(tag);
      el.className = 'not-content';
      el.setAttribute('brick', brick.n);
      el.setAttribute('step', step);
      slot.replaceChildren(el);
    });
  }
}

customElements.define('ocky-demos', Demos);
