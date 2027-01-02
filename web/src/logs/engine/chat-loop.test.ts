import { describe, expect, it, vi } from 'vitest';
import { onRequestFailed } from '../../lib/api';
import { createChatLoop, NEW_RANGE } from './chat-loop';
import type { ChatView, LogsDB, LogsPageHooks } from './types';

const ndjson = (...items: object[]) => new Response(items.map(item => JSON.stringify(item)).join('\n') + '\n');

function harness(fetcher: typeof fetch, rows = 3) {
  const state = { load: 1, range: { from: 0, to: 10, zone: 'UTC' }, rows, bytes: 0, sources: ['app'], partial: [], complete: true,
    moreFrom: null, reason: null, message: '', damaged: 0, note: '', shown: rows, loading: false };
  const db = {
    state, query: vi.fn(async (sql: string) => {
      if (sql.includes('group by level')) return { columns: ['level', 'n'], rows: [['info', rows]], more: false, ms: 1 };
      if (sql.includes('group by event')) return { columns: ['event', 'n'], rows: [['service.started', rows]], more: false, ms: 1 };
      if (sql.includes('distinct run')) return { columns: ['step'], rows: [], more: false, ms: 1 };
      if (sql.includes('from steps order')) return { columns: ['run', 'step'], rows: [], more: false, ms: 1 };
      if (sql.includes('from runs order')) return { columns: [], rows: [], more: false, ms: 1 };
      if (sql.includes("event = 'step.failed'")) return { columns: [], rows: [], more: false, ms: 1 };
      return { columns: ['id', 'message'], rows: [[2, 'found']], more: false, ms: 1 };
    }),
    stopQuery: vi.fn(async () => undefined), row: vi.fn(async () => null), raw: vi.fn(), add: vi.fn()
  } as unknown as LogsDB;
  const page = { info: { timezone: 'UTC', chat: { ready: true, limit: 11800, reply: 4000, rounds: 8, calls: 16, chars_per_token: 3 } },
    addStep: vi.fn() } as unknown as LogsPageHooks;
  const output: string[] = [];
  const steps: string[] = [];
  const view: ChatView = {
    shown: new Set(), step(summary) { steps.push(summary); return { set: value => steps.push(value), add: vi.fn() }; },
    text(part) { output.push(part); }, streaming: vi.fn(), say(text) { output.push(text); }
  };
  return { db, page, view, output, steps, loop: createChatLoop({ db, page, fetcher, sleep: async () => undefined }) };
}

describe('chat loop', () => {
  it('runs an SQL action and streams the final answer within call budgets', async () => {
    const fetcher = vi.fn<typeof fetch>()
      .mockResolvedValueOnce(Response.json({ action: 'sql', sql: 'select id, message from logs', note: '', usage: { prompt: 10, completion: 4 } }))
      .mockResolvedValueOnce(Response.json({ action: 'answer', note: 'enough', usage: { prompt: 10, completion: 4 } }))
      .mockResolvedValueOnce(ndjson({ text: 'It ' }, { text: 'worked.' }, { end: true, usage: { prompt: 12, completion: 5 } }));
    const { loop, view, output, steps } = harness(fetcher);
    const question = loop.start('What happened?', view, []);
    await question.finished;
    expect(question.answered).toBe(true);
    expect(output.join('')).toBe('It worked.');
    expect(steps).toContain('Ran SQL: 1 row');
    expect(fetcher).toHaveBeenCalledTimes(3);
    expect(JSON.parse(String(fetcher.mock.calls[1][1]?.body))).toMatchObject({ kind: 'action', question: 'What happened?', lookups_left: 7 });
  });

  it('names the origin and source columns when a query fails', async () => {
    const fetcher = vi.fn<typeof fetch>()
      .mockResolvedValueOnce(Response.json({ action: 'sql', sql: 'select origin from logs' }))
      .mockResolvedValueOnce(Response.json({ action: 'answer', note: '' }))
      .mockResolvedValueOnce(ndjson({ text: 'done' }, { end: true }));
    const { loop, view, db } = harness(fetcher);
    const answers = vi.mocked(db.query).getMockImplementation()!;
    vi.mocked(db.query).mockImplementation(async (sql, options) => {
      if (sql.includes('origin')) throw Object.assign(new Error('no such column: origin'), { kind: 'sql' });
      return answers(sql, options);
    });
    await loop.start('Which source?', view, []).finished;
    expect(JSON.parse(String(fetcher.mock.calls[1][1]?.body)).results).toMatch(/logs\([^)]*\bref, origin, source\)/);
  });

  it('retries busy and oversized calls without spending the answer call', async () => {
    const fetcher = vi.fn<typeof fetch>()
      .mockResolvedValueOnce(new Response('', { status: 409 }))
      .mockResolvedValueOnce(new Response('', { status: 413 }))
      .mockResolvedValueOnce(Response.json({ action: 'answer', note: '' }))
      .mockResolvedValueOnce(ndjson({ text: 'done' }, { end: true }));
    const { loop, view, output } = harness(fetcher);
    const question = loop.start('Summarize', view, []);
    question.results.push({ render: () => ({ text: 'x'.repeat(1000), ids: [] }) });
    await question.finished;
    expect(output).toContain('done');
    expect(fetcher).toHaveBeenCalledTimes(4);
  });

  it('reads raw rows, loads a step session, and scans selected rows before answering', async () => {
    const fetcher = vi.fn<typeof fetch>()
      .mockResolvedValueOnce(Response.json({ action: 'read', target: '#2' }))
      .mockResolvedValueOnce(Response.json({ action: 'load', target: 'r/a.md', note: 'inspect its session' }))
      .mockResolvedValueOnce(Response.json({ action: 'scan', sql: 'select id from logs', question: 'find failures' }))
      .mockResolvedValueOnce(Response.json({ text: 'rows show one failure' }))
      .mockResolvedValueOnce(Response.json({ action: 'answer', note: 'enough' }))
      .mockResolvedValueOnce(ndjson({ text: 'The failure was found.' }, { end: true }));
    const { loop, view, output, steps, db, page } = harness(fetcher, 1);
    vi.mocked(db.row).mockResolvedValue({ id: 2, ts: 2, time: '00:00', level: 'error', event: 'session.failed', message: 'short',
      ref: 's:r/a.md:2:0', data: { exit_code: 1 }, step: 'a.md' });
    vi.mocked(db.raw).mockResolvedValue({ text: 'full failure output', next: 19, total: 19 });
    vi.mocked(page.addStep).mockResolvedValue({ rows: 2, damaged: 0, reason: null, added: true, events: { 'session.failed': 1 }, session: 'sess-a' });
    vi.mocked(db.query).mockImplementation(async sql => {
      if (sql.includes('group by level')) return { columns: ['level', 'n'], rows: [['error', 1]], more: false, ms: 1 };
      if (sql.includes('group by event') && !sql.includes("event like 'session.%'")) return { columns: ['event', 'n'], rows: [['session.failed', 1]], more: false, ms: 1 };
      if (sql.includes('distinct run')) return { columns: ['step'], rows: [], more: false, ms: 1 };
      if (sql.includes('from steps order')) return { columns: ['run', 'step'], rows: [], more: false, ms: 1 };
      if (sql.includes('from runs order') || sql.includes("event = 'step.failed'")) return { columns: [], rows: [], more: false, ms: 1 };
      if (sql.startsWith('select session from steps')) return { columns: ['session'], rows: [['sess-a']], more: false, ms: 1 };
      if (sql.includes("event like 'session.%'")) return { columns: ['event', 'n'], rows: [['session.failed', 1]], more: false, ms: 1 };
      if (sql.startsWith('select id, time')) return { columns: ['id', 'time', 'event', 'step', 'message', 'data'],
        rows: [[2, '00:00', 'session.failed', 'a.md', 'boom', '{"exit_code":1}']], more: false, ms: 1 };
      return { columns: ['id'], rows: [[2]], more: false, ms: 1 };
    });
    const question = loop.start('Investigate', view, []);
    await question.finished;
    expect(question.answered).toBe(true);
    expect(output).toContain('The failure was found.');
    expect(steps).toEqual(expect.arrayContaining(['Looked over 1 loaded row', 'Added the session of a: 1 row, session sess-a', 'Scanned 1 row']));
    expect(db.raw).toHaveBeenCalledWith(expect.objectContaining({ ref: 's:r/a.md:2:0' }), expect.any(AbortSignal));
    expect(page.addStep).toHaveBeenCalledWith('r', 'a.md');
    expect(fetcher.mock.calls.map(call => JSON.parse(String(call[1]?.body)).kind)).toEqual(['action', 'action', 'action', 'notes', 'action', 'answer']);
  });

  it('ends immediately when stopped or when a new range replaces its rows', async () => {
    let resolve!: (value: Response) => void;
    const pending = new Promise<Response>(done => { resolve = done; });
    const first = harness(vi.fn(() => pending));
    const running = first.loop.start('Wait', first.view, []);
    await vi.waitFor(() => expect(running.calls).toBe(1));
    await first.loop.stop(running, 'Stopped by operator.');
    expect(first.output).toContain('Stopped by operator.');
    resolve(Response.json({ reply: { action: 'answer', note: '' } }));

    let resolveSecond!: (value: Response) => void;
    const pendingSecond = new Promise<Response>(done => { resolveSecond = done; });
    const second = harness(vi.fn(() => pendingSecond));
    const replaced = second.loop.start('Wait', second.view, []);
    await vi.waitFor(() => expect(replaced.calls).toBe(1));
    second.db.state.load++;
    await second.loop.stopIfReplaced(replaced);
    expect(second.output).toContain(NEW_RANGE);
    resolveSecond(Response.json({ action: 'answer', note: '' }));
  });

  it('reports an empty load without contacting the model', async () => {
    const fetcher = vi.fn<typeof fetch>();
    const { loop, view, output } = harness(fetcher, 0);
    await loop.start('Anything?', view, []).finished;
    expect(output).toEqual(['No rows are loaded. Choose a range first.']);
    expect(fetcher).not.toHaveBeenCalled();
  });

  it('reports a failed chat call once and keeps the no-model state quiet', async () => {
    const failed = vi.fn();
    const unsubscribe = onRequestFailed(failed);
    const unavailable = harness(vi.fn(async () => Response.json({ error: 'The model endpoint is unavailable.' }, { status: 503 })));
    await unavailable.loop.start('What happened?', unavailable.view, []).finished;
    expect(failed).toHaveBeenCalledOnce();
    expect(failed).toHaveBeenCalledWith({
      method: 'POST', path: '/api/logs/chat', status: 503, message: 'The request was refused.'
    });

    failed.mockClear();
    const noModel = harness(vi.fn(async () => Response.json({ error: 'The wording may change.', code: 'no_model' }, { status: 503 })));
    await noModel.loop.start('What happened?', noModel.view, []).finished;
    expect(failed).not.toHaveBeenCalled();
    unsubscribe();
  });
});
