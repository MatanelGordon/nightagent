import { readFileSync } from 'node:fs';
import { defineConfig } from 'vite';
import { svelte } from '@sveltejs/vite-plugin-svelte';
import tailwindcss from '@tailwindcss/vite';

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
