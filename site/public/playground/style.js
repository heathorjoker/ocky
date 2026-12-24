// Styles shared by the playgrounds. They use the site's own colours.
export const css = `
:host { display: block; margin-block: 1.5rem; font-size: 0.95rem; line-height: 1.5; color: var(--sl-color-text, #222);
  --line: var(--sl-color-gray-5, #ccc); --soft: var(--sl-color-gray-6, #f3f4f6); --accent: var(--sl-color-accent, #b93c0a);
  --strong: var(--sl-color-white, #111); container-type: inline-size; }
* { box-sizing: border-box; }
.card { border: 1px solid var(--line); border-radius: 14px; overflow: hidden; background: var(--sl-color-bg, #fff); }
.bar { display: flex; flex-wrap: wrap; gap: 0.6rem; align-items: end; padding: 0.9rem 1rem; }
.bar + .bar { padding-top: 0; }
label { display: grid; gap: 0.2rem; font-size: 0.82rem; }
input, select, button { font: inherit; font-size: 0.95rem; color: var(--strong); background: var(--sl-color-bg, #fff);
  border: 1px solid var(--line); border-radius: 8px; padding: 0.4rem 0.65rem; min-height: 2.4rem; }
input { width: 8.5rem; }
button { cursor: pointer; }
button:hover:not(:disabled) { border-color: var(--accent); }
button:disabled { opacity: 0.45; cursor: default; }
button.main { background: var(--accent); border-color: var(--accent); color: #fff; font-weight: 600; }
:is(button, input, select, .page):focus-visible { outline: 3px solid var(--accent); outline-offset: 2px; }
.tabs { display: flex; gap: 0.4rem; padding: 0.8rem 1rem 0; flex-wrap: wrap; }
.tabs button { border-radius: 99px; padding-inline: 1rem; }
.tabs button[aria-pressed=true] { background: var(--strong); color: var(--sl-color-black, #fff); border-color: var(--strong); }
.note { margin: 0; padding: 0.6rem 1rem 0; font-size: 0.88rem; }
.page0.changed { color: #b45309; font-weight: 600; }
.error { margin: 0; padding: 0 1rem 0.8rem; color: var(--strong); font-weight: 600; }
.error:empty { display: none; }
.say { display: flex; gap: 1rem; align-items: center; justify-content: space-between; flex-wrap: wrap;
  border-block: 1px solid var(--line); background: var(--soft); padding: 0.75rem 1rem; }
.say p { margin: 0; flex: 1 1 22rem; min-height: 3em; color: var(--strong); }
.ctl { display: flex; gap: 0.4rem; align-items: center; flex-wrap: wrap; }
.ctl span { font-size: 0.82rem; min-width: 5.6rem; font-variant-numeric: tabular-nums; }
.stage { overflow-x: auto; }
svg { display: block; }
svg text { font-family: var(--sl-font-system, system-ui), sans-serif; font-size: 14px; fill: #1f2937; }
svg .small { font-size: 12px; fill: #4b5563; }
svg .out { fill: var(--sl-color-text, #444); font-size: 13px; }
.page { cursor: pointer; }
.page > .box { stroke: #475569; stroke-width: 1.5; }
.page.leaf > .box { fill: #dcfce7; } .page.inner > .box { fill: #dbeafe; }
.page.sel > .box { stroke-width: 3; }
.page.hot > .halo { stroke: #d97706; }
.halo { fill: none; stroke: none; stroke-width: 4; }
.meter { fill: #94a3b855; } .fill { fill: #15803d; } .inner .fill { fill: #1d4ed8; } .full .fill { fill: #b91c1c; }
.rec rect { fill: #fff; stroke: #94a3b8; } .rec.hot rect { fill: #fde68a; stroke: #d97706; stroke-width: 2; }
.rec.probe rect { fill: #fef3c7; }
.token rect { fill: #d97706; } .token text { fill: #fff; font-weight: 600; }
.edge { stroke: #94a3b8; stroke-width: 2; fill: none; } .edge.hot { stroke: #d97706; stroke-width: 3.5; }
.edge.next { stroke-dasharray: 5 4; }
.inside, .today { padding: 0.9rem 1rem 1rem; }
.inside { border-top: 1px solid var(--line); }
h3 { margin: 0 0 0.35rem; font-size: 1rem; color: var(--strong); }
.inside p, .today p { margin: 0 0 0.6rem; font-size: 0.88rem; }
.strip { display: flex; height: 16px; border-radius: 5px; overflow: hidden; margin-bottom: 0.7rem; border: 1px solid var(--line); }
.strip i { min-width: 1px; }
.bytes { display: grid; grid-template-columns: repeat(16, minmax(0, 1fr)); gap: 2px; }
.bytes b { font: 500 0.72rem/1.9 var(--sl-font-mono, monospace), monospace; text-align: center; color: #1f2937; border-radius: 3px; overflow: hidden; min-height: 1.9em; }
.bytes b.hot { box-shadow: inset 0 0 0 2px #d97706; }
.k-node { background: #ddd6fe; } .k-head { background: #c7d2fe; } .k-slot { background: #bae6fd; } .k-len { background: #e5e7eb; }
.k-key { background: #86efac; } .k-value { background: #d9f99d; } .k-crc { background: #fecaca; }
.k-free { background: repeating-linear-gradient(45deg, #94a3b822 0 4px, #94a3b844 4px 8px); }
.legend { display: flex; flex-wrap: wrap; gap: 0.3rem 0.9rem; font-size: 0.8rem; margin-top: 0.6rem; }
.legend i { display: inline-block; width: 0.8rem; height: 0.8rem; border-radius: 3px; margin-right: 0.35rem; vertical-align: -1px; }
.hint { min-height: 1.4em; }
.two { display: grid; gap: 1.2rem; }
.log, .map { list-style: none; margin: 0; padding: 0; max-height: 17rem; overflow: auto; border: 1px solid var(--line); border-radius: 10px; }
.log li, .map li { display: flex; gap: 0.8rem; padding: 0.35rem 0.7rem; border-bottom: 1px solid var(--line); font-family: var(--sl-font-mono, monospace), monospace; font-size: 0.83rem; color: var(--strong); }
:is(.log, .map) li:last-child { border-bottom: 0; }
.log small, .map small { color: var(--sl-color-text, #555); margin-left: auto; font-size: inherit; }
li.hot { background: #fde68a; color: #1f2937; } li.hot small { color: #1f2937; }
li.old { text-decoration: line-through; opacity: 0.7; }
[hidden] { display: none !important; }
@container (min-width: 40rem) { .bytes { grid-template-columns: repeat(32, minmax(0, 1fr)); } .two { grid-template-columns: 1fr 1fr; } }
@media (prefers-reduced-motion: no-preference) { li.hot { animation: in 0.5s ease-out; } @keyframes in { from { transform: translateY(-10px); opacity: 0; } } }
`;
