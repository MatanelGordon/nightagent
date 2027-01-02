import { mkdirSync, readFileSync, writeFileSync } from 'node:fs';
import { defineConfig, type Rollup } from 'vite';
import { svelte } from '@sveltejs/vite-plugin-svelte';
import tailwindcss from '@tailwindcss/vite';

// What `make ui-check` measures: every script and style sheet that the first visit to Prompts downloads.
const firstLoad = new URL('../build/ui-first-load.txt', import.meta.url);
const firstPage = '/src/pages/prompts/PromptsPage.svelte';
const moonLoad = new URL('../build/ui-moon-load.txt', import.meta.url);
const sheepLoad = new URL('../build/ui-sheep-load.txt', import.meta.url);
// Code that only Moon mode and the sheep may load; it must never be in the classic first load or a classic page.
const lazyOnly = /\/src\/(moon|sheep)\/|\/node_modules\/three\//;

type Bundle = Rollup.OutputBundle;
type Chunk = Rollup.OutputChunk;

const chunks = (bundle: Bundle) => Object.values(bundle).filter((item): item is Chunk => item.type === 'chunk');
const moduleIds = (chunk: Chunk) => Object.keys(chunk.modules).map((id) => id.replaceAll('\\', '/'));

// A chunk, what it imports statically (not what it imports lazily) and their CSS.
function staticClosure(bundle: Bundle, starts: Chunk[]): Set<string> {
  const files = new Set<string>();
  const add = (name: string) => {
    const chunk = bundle[name];
    if (files.has(name) || chunk?.type !== 'chunk') return;
    files.add(name);
    chunk.viteMetadata?.importedCss.forEach((css) => files.add(css));
    chunk.imports.forEach(add);
  };
  starts.forEach((chunk) => add(chunk.fileName));
  return files;
}

// The chunks of the pages that App.svelte loads by route, found by the paths in its `pages` map.
function pageChunks(bundle: Bundle): Chunk[] {
  const source = readFileSync(new URL('./src/App.svelte', import.meta.url), 'utf8');
  const paths = [...source.matchAll(/import\('\.\/(pages\/[^']+)'\)/g)].map((match) => `/src/${match[1]}`);
  return chunks(bundle).filter((chunk) => paths.some((path) => chunk.facadeModuleId?.replaceAll('\\', '/').endsWith(path)));
}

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
    },
    {
      // Moon mode and the sheep are loaded on demand. The build fails when the first load, or a page of the
      // classic interface, would carry their code or three.js. It also lists what Moon mode and the sheep load.
      name: 'nightagent-lazy-guard',
      writeBundle(_options, bundle) {
        const all = chunks(bundle);
        const entries = all.filter((chunk) => chunk.isEntry);
        const classic = [...entries, ...pageChunks(bundle)];
        for (const file of staticClosure(bundle, classic)) {
          const chunk = bundle[file];
          if (chunk?.type !== 'chunk') continue;
          const found = moduleIds(chunk).find((id) => lazyOnly.test(id));
          if (found) this.error(`${found} is in ${file}, which the classic interface loads up front or on a page. Moon mode and the sheep must be reached only through a dynamic import().`);
        }
        const list = (name: string, start: Chunk[], url: URL) => {
          const skip = staticClosure(bundle, entries);
          const files = [...staticClosure(bundle, start)].filter((file) => !skip.has(file));
          mkdirSync(new URL('.', url), { recursive: true });
          writeFileSync(url, files.sort().map((file) => file + '\n').join(''));
          if (start.length === 0) this.warn(`${name} has no chunk yet; its list is empty.`);
        };
        const holding = (path: string) => all.filter((chunk) => moduleIds(chunk).some((id) => id.endsWith(path)));
        list('ui-moon-load', holding('/src/moon/main.ts'), moonLoad);
        list('ui-sheep-load', holding('/src/sheep/open.ts'), sheepLoad);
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
