import { readFileSync } from 'node:fs';
import { createRequire } from 'node:module';
import { dirname, resolve } from 'node:path';
import vm from 'node:vm';
import { beforeAll, describe, expect, it } from 'vitest';
import { sqlOf, viewOf } from './parts';
import { createWorkerEngine, type SQLModule } from './worker-engine';
import type { WorkerAction, WorkerInput } from './types';

type InitSqlJs = (options: Record<string, unknown>) => Promise<SQLModule>;

function sqlInitializer(): InitSqlJs {
  const module = { exports: {} as InitSqlJs };
  const script = resolve(process.cwd(), 'vendor/sqljs-1.17.0/sql-wasm.js');
  const source = readFileSync(script, 'utf8');
  const require = createRequire(import.meta.url);
  Function('module', 'exports', 'require', '__dirname', source)(module, module.exports, require, dirname(script));
  return module.exports;
}

function fixture() {
  return readFileSync(resolve(process.cwd(), '../testdata/logs/range.jsonl'), 'utf8');
}

async function legacyHarness(initSqlJs: InitSqlJs, wasm: Uint8Array) {
  let answer: ((value: unknown) => void) | null = null;
  const context = vm.createContext({
    initSqlJs, Blob, Intl, WebAssembly, Uint8Array, JSON, RegExp, Error, Number, String, Object, Array, Math, Promise,
    fetch: async () => new Response(Uint8Array.from(wasm).buffer, { headers: { 'Content-Type': 'application/wasm' } }),
    importScripts: () => undefined,
    postMessage: (message: unknown) => { answer?.(message); },
    onmessage: undefined
  });
  vm.runInContext(readFileSync(resolve(process.cwd(), 'logs-worker.js'), 'utf8').replace(/^importScripts\([^\n]+\);/m, ''), context);
  let call = 0;
  return (action: WorkerAction, input: WorkerInput = {}) => new Promise((resolve, reject) => {
    answer = (message: unknown) => {
      const response = message as { value?: unknown; error?: string };
      answer = null;
      if (response.error) reject(new Error(response.error)); else resolve(response.value);
    };
    void (context.onmessage as (event: unknown) => Promise<void>)({ data: { call: ++call, action, input } });
  });
}

// The legacy worker knows no sources and does not say which columns are filled. Its rows and counts must stay the same but for these additions.
function withoutSource(value: unknown): unknown {
  if (Array.isArray(value)) return value.map(withoutSource);
  if (!value || typeof value !== 'object') return value;
  const { source, sources, filled: _filled, ...rest } = value as Record<string, unknown>;
  expect(source ?? null).toBeNull();
  expect(sources ?? {}).toEqual({});
  return rest;
}

async function sqlite(): Promise<SQLModule> {
  const wasm = readFileSync(resolve(process.cwd(), 'vendor/sqljs-1.17.0/sql-wasm.wasm'));
  return sqlInitializer()({ wasmBinary: wasm, useOldExtensionFunctions: false });
}

describe('worker parity on the Logs fixture', () => {
  let oldAction: Awaited<ReturnType<typeof legacyHarness>>;
  let action: (name: WorkerAction, input?: WorkerInput) => Promise<unknown>;

  beforeAll(async () => {
    const initSqlJs = sqlInitializer();
    const wasm = readFileSync(resolve(process.cwd(), 'vendor/sqljs-1.17.0/sql-wasm.wasm'));
    const sqlite = await initSqlJs({ wasmBinary: wasm, useOldExtensionFunctions: false });
    action = createWorkerEngine(sqlite).act;
    oldAction = await legacyHarness(initSqlJs, wasm);
    const open = { zone: 'UTC', events: [{ name: 'step.failed', level: 'error', area: 'step', meaning: 'failed', fields: [] }] };
    await Promise.all([action('open', open), oldAction('open', open)]);
    const blob = new Blob([fixture()]);
    const [inserted, oldInserted] = await Promise.all([action('insert', { blob }), oldAction('insert', { blob })]);
    expect(inserted).toEqual(oldInserted);
    await Promise.all([action('index'), oldAction('index')]);
  }, 30_000);

  it.each([
    'select count(*), min(id), max(id), count(distinct ref) from logs',
    'select level, count(*) from logs group by level order by level',
    'select run, count(*) from logs where run is not null group by run order by run',
    'select session, count(*) from logs group by session order by session',
    "select name from sqlite_master where type = 'index' and name = 'logs_session'",
    "select name from pragma_table_info('logs') where name = 'session'",
    "select count(*) from logs where session is not null and event like 'session.%'"
  ])('matches legacy query results: %s', async sql => {
    expect(await action('query', { sql, limit: 10_000 })).toEqual(await oldAction('query', { sql, limit: 10_000 }));
  });

  it('matches the legacy view, page, row, place, counts, and memory semantics', async () => {
    const filter = { where: "level in ('error', 'warn')", sql: '' };
    expect(await action('view', filter)).toEqual(await oldAction('view', filter));
    for (const [name, input] of [['page', { from: 0, count: 15 }], ['place', { id: 7 }], ['row', { id: 7 }], ['counts', filter]] as const) {
      expect(withoutSource(await action(name, input))).toEqual(await oldAction(name, input));
    }
    expect(await action('memory')).toEqual(expect.any(Number));
  });

  it('matches guarded SQL and safe CSV/JSONL exports', async () => {
    await expect(action('query', { sql: 'delete from logs', limit: 1 })).rejects.toThrow('Only SELECT, WITH and EXPLAIN work here.');
    const sql = "select '=1+1' formula, id, session from logs where id <= 3 order by id";
    for (const kind of ['csv', 'jsonl'] as const) {
      const current = await action('export', { sql, kind }) as { blob: Blob; rows: number; complete: boolean };
      const previous = await oldAction('export', { sql, kind }) as { blob: Blob; rows: number; complete: boolean };
      expect({ rows: current.rows, complete: current.complete, text: await current.blob.text() })
        .toEqual({ rows: previous.rows, complete: previous.complete, text: await previous.blob.text() });
    }
  });
});

describe('the source column', () => {
  const line = (event: string, data: Record<string, unknown> | undefined, n: number) =>
    JSON.stringify({ ref: `a:x:${n}`, ts: n * 1000, event, level: 'info', message: event, data });
  const lines = [
    line('source.collected', { source: 'team' }, 1), line('step.started', { source: 'lab' }, 2), line('prompt.saved', { source: 'team' }, 3),
    line('queue.added', { source: 'default' }, 4), line('settings.key_removed', { source: 'environment' }, 5), line('run.started', { source: 'team' }, 6),
    line('step.done', {}, 7), line('step.done', undefined, 8), line('step.failed', { source: '' }, 9), line('prompt.kept', { source: 7 }, 10)
  ];

  async function filled(text: string) {
    const { act } = createWorkerEngine(await sqlite());
    await act('open', { zone: 'UTC', events: [] });
    await act('insert', { blob: new Blob([text]) });
    return act;
  }

  it('takes the ID from the fields of source, step, prompt and queue rows only', async () => {
    const act = await filled(lines.join('\n') + '\n');
    expect(await act('query', { sql: 'select event, source from logs order by ts', limit: 20 })).toMatchObject({ rows: [
      ['source.collected', 'team'], ['step.started', 'lab'], ['prompt.saved', 'team'], ['queue.added', 'default'],
      ['settings.key_removed', null], ['run.started', null], ['step.done', null], ['step.done', null], ['step.failed', null], ['prompt.kept', null]
    ] });
    expect(await act('row', { id: 1 })).toMatchObject({ source: 'team', data: { source: 'team' } });
  });

  it('counts the sources and goes on counting when rows arrive', async () => {
    const act = await filled(lines.join('\n') + '\n');
    expect(await act('counts', { where: '1', sql: '' })).toMatchObject({ sources: { team: 2, lab: 1, default: 1 } });
    expect(await act('counts', { where: '1', sql: '' })).toMatchObject({ filled: { step: expect.any(Boolean), session: expect.any(Boolean) } });
    expect(await act('counts', { where: '0', sql: '' })).toMatchObject({ filled: (await act('counts', { where: '1', sql: '' }) as { filled: object }).filled });
    await act('insert', { blob: new Blob([line('source.published', { source: 'bucket' }, 11) + '\n']) });
    expect(await act('counts', { where: '1', sql: '' })).toMatchObject({ sources: { team: 2, lab: 1, default: 1, bucket: 1 } });
  });

  it('filters by source together with the other filters, in the list and as SQL', async () => {
    const act = await filled(lines.join('\n') + '\n');
    const filter = { source: 'team', events: ['prompt.saved', 'step.started'] };
    expect(await act('view', viewOf(filter))).toEqual({ count: 1 });
    expect(await act('query', { sql: sqlOf(filter), limit: 20 })).toMatchObject({ rows: [expect.arrayContaining(['prompt.saved'])] });
  });
});

describe('the origin column', () => {
  it('uses the UI event name when old rows have no origin and otherwise keeps origin', async () => {
    const initSqlJs = sqlInitializer();
    const wasm = readFileSync(resolve(process.cwd(), 'vendor/sqljs-1.17.0/sql-wasm.wasm'));
    const sqlite = await initSqlJs({ wasmBinary: wasm, useOldExtensionFunctions: false });
    const current = createWorkerEngine(sqlite).act;
    const previous = await legacyHarness(initSqlJs, wasm);
    const input = new Blob([[
      JSON.stringify({ ref: 'a:x:1', ts: 1, event: 'ui.error', level: 'error', message: 'failed' }),
      JSON.stringify({ ref: 'a:x:2', ts: 2, event: 'request.failed', origin: 'app', level: 'warn', message: 'failed' })
    ].join('\n') + '\n']);
    for (const action of [current, previous]) {
      await action('open', { zone: 'UTC', events: [] });
      await action('insert', { blob: input });
      expect(await action('query', { sql: 'select event, origin from logs order by ts', limit: 10 })).toMatchObject({ rows: [
        ['ui.error', 'ui'], ['request.failed', 'app']
      ] });
    }
  });
});
