import { describe, expect, it, vi } from 'vitest';
import { onRequestFailed } from '../../lib/api';
import { LogsDatabase, installLogsDB } from './database';
import type { WorkerLike, WorkerRequest, WorkerResponse } from './types';

class FakeWorker implements WorkerLike {
  onmessage: ((event: MessageEvent<WorkerResponse>) => void) | null = null;
  onerror: ((event: ErrorEvent) => void) | null = null;
  terminated = false;
  readonly requests: WorkerRequest[] = [];
  constructor(private readonly action: (request: WorkerRequest) => unknown | Promise<unknown>) {}
  postMessage(request: WorkerRequest) {
    this.requests.push(request);
    Promise.resolve(this.action(request)).then(value => this.onmessage?.({ data: { call: request.call, value } } as MessageEvent<WorkerResponse>),
      error => this.onmessage?.({ data: { call: request.call, error: String(error.message || error), kind: error.kind || 'sql' } } as MessageEvent<WorkerResponse>));
  }
  terminate() { this.terminated = true; }
}

const lines = [
  JSON.stringify({ state: { runs: [], steps: [] } }),
  JSON.stringify({ ref: 'a:x:0', ts: 1000, event: 'service.started', level: 'info', message: 'up', bytes: 20 }),
  JSON.stringify({ ref: 's:r/a.md:0:0', ts: 2000, event: 'session.said', run: 'r', step: 'a.md', session: 'sess-a', message: 'hi', bytes: 30 }),
  JSON.stringify({ end: true, rows: 2, damaged: 0, last: ['a:x:0', 's:r/a.md:0:0'] })
].join('\n') + '\n';

function response(text: string) {
  return new Response(new ReadableStream<Uint8Array>({ start(controller) { controller.enqueue(new TextEncoder().encode(text)); controller.close(); } }));
}

function workerAction(request: WorkerRequest) {
  if (request.action === 'open' || request.action === 'index') return true;
  if (request.action === 'insert') return (request.input.blob as Blob).text().then(text => {
    const items = text.trim().split('\n').map(line => JSON.parse(line));
    const rows = items.filter(item => item.ref);
    return { rows: rows.length, bytes: rows.reduce((n, row) => n + row.bytes, 0), damaged: 0, twice: 0,
      end: items.find(item => item.end) || null, last: Object.fromEntries(rows.map(row => [row.ref.startsWith('a:') ? 'app' : 'r/a.md', row.ref])),
      events: Object.fromEntries(rows.map(row => [row.event, 1])), latest: rows.at(-1)?.ts ?? null };
  });
  if (request.action === 'view') return { count: 2 };
  if (request.action === 'query') return { columns: ['n'], rows: [[2]], more: false };
  if (request.action === 'check') return null;
  if (request.action === 'page') return [];
  if (request.action === 'place') return -1;
  if (request.action === 'row') return null;
  if (request.action === 'counts') return { levels: {}, events: {}, runs: {}, steps: {}, total: 2 };
  if (request.action === 'memory') return 1024;
  if (request.action === 'export') return { blob: new Blob(['n\n2\n']), rows: 1, complete: true };
  throw new Error(`unexpected action ${request.action}`);
}

describe('LogsDatabase', () => {
  it('loads streamed rows through the shared base-relative API path and installs the legacy hook', async () => {
    const fetcher = vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input);
      if (url.endsWith('/api/logs/events')) return Response.json({ events: [{ name: 'service.started' }] });
      if (url.includes('/api/logs/range?')) return response(lines);
      throw new Error(`unexpected fetch ${url}`);
    });
    const made: FakeWorker[] = [];
    const db = new LogsDatabase({ fetcher, baseURI: 'https://example.com/night/#activity', supported: true,
      workerFactory: () => { const worker = new FakeWorker(workerAction); made.push(worker); return worker; } });
    const progress = vi.fn();
    await expect(db.load({ from: 0, to: 3000, app: true, steps: ['r/a.md'], allSteps: false, zone: 'UTC' }, progress)).resolves.toMatchObject({ rows: 2, complete: true, reason: null });
    expect(db.state).toMatchObject({ rows: 2, bytes: 50, shown: 2, complete: true, sources: ['app', 'r/a.md'], loading: false });
    expect(fetcher.mock.calls.map(call => String(call[0]))).toContain('https://example.com/night/api/logs/events');
    expect(fetcher.mock.calls.some(call => String(call[0]).startsWith('https://example.com/night/api/logs/range?'))).toBe(true);
    expect(made[0].requests.map(item => item.action)).toEqual(['open', 'insert', 'index', 'view']);
    installLogsDB(db, window);
    expect(window.logsDB).toBe(db);
  });

  it('continues UI rows after the shared app cursor without enabling app rows', async () => {
    const first = [
      JSON.stringify({ state: { runs: [], steps: [] } }),
      JSON.stringify({ ref: 'a:x:1', ts: 1000, event: 'ui.error', origin: 'ui', level: 'error', message: 'first', bytes: 20 }),
      JSON.stringify({ end: true, rows: 1, damaged: 0, last: ['a:x:1'] })
    ].join('\n') + '\n';
    const second = [
      JSON.stringify({ ref: 'a:x:2', ts: 2000, event: 'ui.notice', origin: 'ui', level: 'warn', message: 'second', bytes: 20 }),
      JSON.stringify({ end: true, rows: 1, damaged: 0, last: ['a:x:2'] })
    ].join('\n') + '\n';
    const ranges: string[] = [];
    const fetcher = vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input);
      if (url.endsWith('/api/logs/events')) return Response.json({ events: [] });
      if (url.includes('/api/logs/range?')) { ranges.push(url); return response(ranges.length === 1 ? first : second); }
      throw new Error(`unexpected fetch ${url}`);
    });
    const db = new LogsDatabase({ fetcher, baseURI: 'https://example.com/night/#activity', supported: true,
      workerFactory: () => new FakeWorker(workerAction) });
    await db.load({ from: 0, to: 3000, ui: true });
    expect(db.state.sources).toEqual(['ui']);
    await db.add({ ui: true, to: null });
    const query = new URL(ranges[1]).searchParams;
    expect(query.get('ui')).toBe('1');
    expect(query.has('app')).toBe(false);
    expect(query.getAll('after')).toEqual(['a:x:1']);
  });

  it('reports a failed range request once without its query', async () => {
    const failed = vi.fn();
    const unsubscribe = onRequestFailed(failed);
    const body = new ReadableStream<Uint8Array>({
      start(controller) { controller.error(new TypeError('private connection detail')); }
    });
    const fetcher = vi.fn(async (input: RequestInfo | URL) => String(input).endsWith('/api/logs/events')
      ? Response.json({ events: [] })
      : new Response(body));
    const db = new LogsDatabase({ fetcher, baseURI: 'https://example.com/night/#activity', supported: true,
      workerFactory: () => new FakeWorker(workerAction) });
    await expect(db.load({ from: 0, to: 3000, app: true })).resolves.toMatchObject({ reason: 'cut' });
    expect(failed).toHaveBeenCalledOnce();
    expect(failed).toHaveBeenCalledWith({
      method: 'GET', path: '/night/api/logs/range', status: 0,
      message: 'The response stopped before it finished. Check the connection and try again.'
    });
    unsubscribe();
  });

  it('serializes calls, stops one owner, refills a terminated worker, and keeps waiting owners', async () => {
    let release!: () => void;
    const firstQuery = new Promise(resolve => { release = () => resolve({ columns: ['n'], rows: [[1]], more: false }); });
    let queries = 0;
    const made: FakeWorker[] = [];
    const db = new LogsDatabase({ supported: true, fetcher: vi.fn(), workerFactory: () => {
      const worker = new FakeWorker(request => request.action === 'query' && queries++ === 0 ? firstQuery : workerAction(request));
      made.push(worker); return worker;
    } });
    await db.openForTest('UTC');
    const stopped = db.query('select slow', { owner: 'chat', timeout: 60_000 }).catch(error => error.kind);
    const waiting = db.query('select 2', { owner: 'sql' });
    await vi.waitFor(() => expect(made[0].requests.some(item => item.action === 'query')).toBe(true));
    await db.stopQuery('chat');
    expect(await stopped).toBe('stopped');
    release();
    await expect(waiting).resolves.toMatchObject({ rows: [[2]] });
    expect(made[0].terminated).toBe(true);
    expect(made).toHaveLength(2);
    expect(made[1].requests.map(item => item.action).slice(0, 2)).toEqual(['open', 'view']);
  });

  it('returns stable empty values and rejects SQL before a load', async () => {
    const db = new LogsDatabase({ supported: true, workerFactory: () => new FakeWorker(workerAction), fetcher: vi.fn() });
    await expect(db.page(0, 10)).resolves.toEqual([]);
    await expect(db.place(7)).resolves.toBe(-1);
    await expect(db.row(7)).resolves.toBeNull();
    await expect(db.counts({})).resolves.toEqual({ levels: {}, events: {}, runs: {}, steps: {}, sources: {}, total: 0 });
    await expect(db.query('select 1')).rejects.toMatchObject({ kind: 'sql', message: 'No rows are loaded.' });
  });
});
