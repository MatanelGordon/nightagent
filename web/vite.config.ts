import { mkdirSync, readFileSync, writeFileSync } from 'node:fs';
import { defineConfig } from 'vite';
import { svelte } from '@sveltejs/vite-plugin-svelte';
import tailwindcss from '@tailwindcss/vite';

// What `make ui-check` measures: every script and style sheet that the first visit to Prompts downloads.
const firstLoad = new URL('../build/ui-first-load.txt', import.meta.url);
const firstPage = '/src/pages/prompts/PromptsPage.svelte';

export default defineConfig({
  base: './',
  plugins: [
    svelte(),
    tailwindcss(),
    {
      name: 'nightagent-favicon',
      generateBundle() {
        this.emitFile({
          type: 'asset',
          fileName: 'favicon.svg',
          source: readFileSync(new URL('./favicon.svg', import.meta.url))
        });
      }
    },
    {
      // The theme's sheet goes after the styles of the app: where both say something, the theme has the last word.
      name: 'nightagent-theme-last',
      transformIndexHtml: {
        order: 'post',
        handler(html) {
          const link = /^\s*<link rel="stylesheet" href="\.\/theme\.css" data-theme-sheet>\n/m.exec(html);
          if (!link) throw new Error('index.html does not link theme.css.');
          return html.replace(link[0], '').replace(/^\s*<\/head>/m, (end) => link[0] + end);
        }
      }
    },
    {
      // The entry and the chunk of the first page, each with what it imports statically and its CSS. This is also
      // all that index.html preloads.
      name: 'nightagent-first-load',
      writeBundle(_options, bundle) {
        const files = new Set<string>();
        const add = (name: string) => {
          const chunk = bundle[name];
          if (files.has(name) || chunk?.type !== 'chunk') return;
          files.add(name);
          chunk.viteMetadata?.importedCss.forEach((css) => files.add(css));
          chunk.imports.forEach(add);
        };
        const starts = Object.values(bundle).filter((chunk) => chunk.type === 'chunk' && (chunk.isEntry || chunk.facadeModuleId?.endsWith(firstPage)));
        if (starts.length !== 2) this.error(`The build has ${starts.length} of the entry and the Prompts page; ui-check needs both.`);
        starts.forEach((chunk) => add(chunk.fileName));
        mkdirSync(new URL('.', firstLoad), { recursive: true });
        writeFileSync(firstLoad, [...files].sort().join('\n') + '\n');
      }
    }
  ],
  publicDir: false,
  build: {
    outDir: 'dist',
    emptyOutDir: true,
    assetsDir: 'assets',
    assetsInlineLimit: file => file.endsWith('/codicon.ttf') || undefined
  },
  worker: {
    format: 'es',
    rollupOptions: {
      output: {
        entryFileNames: chunk => chunk.name === 'logs-worker' ? 'assets/logs-worker.js' : 'assets/[name]-[hash].js'
      }
    }
  }
});
