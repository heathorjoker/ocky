import { defineConfig } from 'astro/config';
import starlight from '@astrojs/starlight';
import mermaid from 'astro-mermaid';
import notes from './sync-notes.mjs';

export default defineConfig({
  devToolbar: { enabled: false },
  integrations: [
    notes(),
    mermaid(), // must come before starlight
    starlight({
      title: 'ocky notes',
      description: 'Study notes: a database built from scratch, brick by brick',
      customCss: ['./src/styles/ocky.css'],
      // The menu is built from the folders, so a new note needs no change here.
      sidebar: [
        { label: 'Start here', link: '/' },
        { label: 'Bricks', items: [{ autogenerate: { directory: 'bricks' } }] },
        { label: 'Reference', items: [{ autogenerate: { directory: 'reference' } }] },
      ],
    }),
  ],
});
