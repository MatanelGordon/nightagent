import { svelte } from '@sveltejs/vite-plugin-svelte';
import { svelteTesting } from '@testing-library/svelte/vite';
import { defineConfig } from 'vitest/config';

export default defineConfig({
  plugins: [svelte(), svelteTesting()],
  // SettingsPage.test.ts reads ../config.go. Vite allows a file outside web/ only while it
  // reads the import, and Vitest skips that for a test that is in its cache: a changed
  // config.go was then refused, instead of being compared with the page.
  server: { fs: { allow: ['..'] } },
  test: {
    environment: 'jsdom',
    setupFiles: ['./src/test-setup.ts'],
    coverage: {
      provider: 'v8',
      include: ['src/lib/api/**/*.ts', 'src/lib/router/**/*.ts'],
      thresholds: { lines: 85 },
      reporter: ['text']
    }
  }
});
