// Shared by the demos: a row with the current sentence and Back / Play /
// Next, and the logic to play a list of steps one after another.
//
// A demo extends Player, calls this.setup(html) and implements draw(step).
import { css } from './style.js';

export const calm = () => matchMedia('(prefers-reduced-motion: reduce)').matches;

export const SAY = `
<div class="say">
  <p aria-live="polite"></p>
  <div class="ctl">
    <button type="button" data-do="back">Back</button>
    <button type="button" data-do="play">Play</button>
    <button type="button" data-do="next">Next</button>
    <span data-id="count"></span>
    <select name="speed" aria-label="Animation speed"><option value="0.6">Slow</option><option value="1" selected>Normal</option><option value="2">Fast</option></select>
  </div>
</div>`;

export const make = (tag, className = '', text = '') => {
  const e = document.createElement(tag);
  if (className) e.className = className;
  if (text !== '') e.textContent = text;
  return e;
};

export class Player extends HTMLElement {
  // Which brick and step to show, from attributes like brick="2" step="3".
  get brick() {
    return +(this.getAttribute('brick') ?? 99);
  }
  get stepNo() {
    return +(this.getAttribute('step') ?? 99);
  }

  setup(html, more = '') {
    const root = this.attachShadow({ mode: 'open' });
    root.innerHTML = `<style>${css}${more}</style>${html}`;
    this.$ = (s) => root.querySelector(s);
    this.$$ = (s) => root.querySelectorAll(s);
    this.id$ = (s) => root.querySelector(`[data-id=${s}]`);
    root.addEventListener('click', (e) => {
      const b = e.target.closest('button[data-do]');
      if (b && !b.disabled) this[b.dataset.do](b);
    });
    return root;
  }

  disconnectedCallback() {
    this.pause();
  }

  start(steps, play = true) {
    this.steps = steps;
    this.i = 0;
    this.pause();
    this.show();
    if (play && steps.length > 1) this.play(true);
  }
  get last() {
    return this.i === this.steps.length - 1;
  }
  get now() {
    return this.steps[this.i];
  }
  go(i) {
    this.i = Math.max(0, Math.min(this.steps.length - 1, i));
    this.show();
  }
  back() { this.pause(); this.go(this.i - 1); }
  next() { this.pause(); this.go(this.i + 1); }
  // Jump to the end, so a new command starts from the newest state.
  finish() {
    this.pause();
    if (this.steps && !this.last) this.go(this.steps.length - 1);
  }

  play(force) {
    if (this.timer && force !== true) return this.pause();
    if (this.last) {
      if (force === true) return this.pause();
      this.go(0);
    }
    const tick = () => {
      const s = this.now;
      this.timer = setTimeout(() => {
        this.go(this.i + 1);
        if (this.last) this.pause();
        else tick();
      }, (s.quick ?? Math.max(1900, s.text.length * 40)) / this.speed());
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
    return +(this.$('[name=speed]')?.value ?? 1);
  }
  controls() {
    const many = this.steps.length > 1;
    this.$('[data-do=back]').disabled = this.i === 0;
    this.$('[data-do=next]').disabled = this.last;
    const play = this.$('[data-do=play]');
    play.disabled = !many;
    play.textContent = this.timer ? 'Pause' : this.last && many ? 'Replay' : 'Play';
    this.id$('count').textContent = `Step ${this.i + 1} of ${this.steps.length}`;
  }
  show() {
    this.$('.say p').textContent = this.now.text;
    this.draw(this.now);
    this.controls();
  }
}
