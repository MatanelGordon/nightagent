import { mkdtemp, readFile, readdir, rm, stat } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join, resolve } from 'node:path';
import { afterAll, beforeAll, describe, expect, it } from 'vitest';
import { build } from 'vite';

let output = '';

beforeAll(async () => {
  output = await mkdtemp(join(tmpdir(), 'nightagent-logs-worker-'));
  await build({
    configFile: false,
    base: './',
    root: process.cwd(),
    publicDir: false,
    logLevel: 'silent',
    build: {
      outDir: output,
      emptyOutDir: true,
      assetsDir: 'assets',
      rollupOptions: { input: resolve(process.cwd(), 'src/logs/engine/database.ts') }
    },
    worker: {
      format: 'es',
      rollupOptions: { output: { entryFileNames: chunk => chunk.name === 'logs-worker'
        ? 'assets/logs-worker.js' : 'assets/[name]-[hash].js' } }
    }
  });
}, 30_000);

afterAll(async () => { if (output) await rm(output, { recursive: true, force: true }); });

describe('production Logs worker', () => {
  it('emits the fixed CSP path as a module worker with a local wasm asset', async () => {
    const worker = join(output, 'assets/logs-worker.js');
    expect((await stat(worker)).size).toBeGreaterThan(1_000);
    const source = await readFile(worker, 'utf8');
    expect(source).not.toContain('importScripts(');
    expect(source).toContain('import.meta.url');
    expect((await readdir(join(output, 'assets'))).some(name => /^sql-wasm-[\w-]+\.wasm$/.test(name))).toBe(true);
  });
});
