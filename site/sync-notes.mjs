// Copies ../docs into the site, so docs/ stays the only place to edit notes.
//
//   docs/README.md      -> the start page
//   docs/brick-*.md     -> "Bricks" in the menu
//   any other docs/*.md -> "Reference" in the menu
//
// Starlight needs a title at the top of each page: it is taken from the
// note's first line, "# Heading" (or the file name if there is none).
// Links between .md files become page links.
//
// A line like "<!-- playground: btree -->" in a note becomes an interactive
// playground (see the list below). Everywhere else (GitHub, Obsidian, Notion) it is just a hidden
// comment, so the notes stay plain Markdown.
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const here = path.dirname(fileURLToPath(import.meta.url));
const src = path.join(here, '../docs');
const out = path.join(here, 'src/content/docs');
const images = path.join(here, 'public/img');

// On GitHub Pages the site lives under /<repo name>, so links need that in
// front. The publish workflow sets NOTES_BASE; on your own machine it is empty.
export const base = (process.env.NOTES_BASE ?? '').replace(/\/$/, '');

// Where a note lands on the site, without the .md ending.
function route(file) {
  const name = path.basename(file, '.md');
  if (name === 'README') return 'index';
  return name.startsWith('brick-') ? `bricks/${name}` : `reference/${name}`;
}

const playgrounds = {
  pages: `## Try it: fill a page file

Real pages are 4 KB, too big to fill by hand. Here they are tiny. Insert
records until page 1 is full and the file grows, then delete one and insert
another to see the space used again.

<ocky-pages-playground class="not-content"></ocky-pages-playground>
<script type="module" src="${base}/playground/pages-playground.js"></script>
`,
  btree: `## Try it: grow a B+ tree

Real pages are 4 KB, too big to fill by hand. Here they are tiny, so a few
records are enough to make a page split.

<ocky-btree-playground class="not-content"></ocky-btree-playground>
<script type="module" src="${base}/playground/btree-playground.js"></script>
`,
  wal: `<ocky-wal-playground class="not-content"></ocky-wal-playground>
<script type="module" src="${base}/playground/wal-playground.js"></script>
`,
};

function toPage(file, text) {
  const body = text
    .replace(/\]\(([\w-]+\.md)(#[^)]*)?\)/g, (_, note, hash = '') => {
      const to = route(note);
      return `](${base}/${to === 'index' ? '' : to.toLowerCase() + '/'}${hash})`;
    })
    .replace(/\]\(img\//g, `](${base}/img/`)
    .replace(/^<!-- playground: (\w+) -->$/gm, (line, name) => playgrounds[name] ?? line);

  // Keep a title block the note already has (Obsidian "properties").
  const block = body.match(/^---\n([\s\S]*?)\n---\n/);
  if (block && /^title:/m.test(block[1])) return body;
  const content = block ? body.slice(block[0].length) : body;

  const heading = content.match(/^\s*# (.+)(\n|$)/);
  const title = heading ? heading[1].trim() : path.basename(file, '.md');
  const rest = heading ? content.slice(heading[0].length) : content;
  const extra = block ? `${block[1]}\n` : '';
  return `---\ntitle: ${JSON.stringify(title)}\n${extra}---\n${rest}`;
}

export function syncNotes() {
  const wanted = new Set();
  for (const file of fs.readdirSync(src).filter((f) => f.endsWith('.md'))) {
    const page = toPage(file, fs.readFileSync(path.join(src, file), 'utf8'));
    const target = path.join(out, `${route(file)}.md`);
    wanted.add(target);
    fs.mkdirSync(path.dirname(target), { recursive: true });
    // Only write real changes, so the browser doesn't reload for nothing.
    if (!fs.existsSync(target) || fs.readFileSync(target, 'utf8') !== page) {
      fs.writeFileSync(target, page);
    }
  }
  // Drop copies of notes that were renamed or deleted in docs/.
  for (const f of fs.readdirSync(out, { recursive: true })) {
    const copy = path.join(out, f);
    if (f.endsWith('.md') && !wanted.has(copy)) fs.rmSync(copy);
  }
  if (fs.existsSync(path.join(src, 'img'))) {
    fs.cpSync(path.join(src, 'img'), images, { recursive: true });
  }
}

// Astro integration: sync on start, and again whenever a note is saved.
export default function notes() {
  return {
    name: 'ocky-notes',
    hooks: {
      'astro:config:setup': () => syncNotes(),
      'astro:server:setup': ({ server }) => {
        server.watcher.add(src);
        server.watcher.on('all', (_event, file) => {
          if (file.startsWith(src + path.sep)) syncNotes();
        });
      },
    },
  };
}
