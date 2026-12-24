import { describe, expect, it, vi } from 'vitest';
import { createLogsPageHooks, installLogsPage } from './page-hooks';
import { createLogsEngine } from './globals';
import * as engine from './index';
import type { LogsDB } from './types';

function database(): LogsDB {
  return {
    supported: true,
    state: { load: 1, range: { from: 1, to: 2, app: true, ui: true, steps: [], allSteps: false, zone: 'UTC' }, rows: 3, bytes: 10,
      sources: ['app', 'ui'], partial: [], complete: true, moreFrom: null, reason: null, message: '', damaged: 0, note: '', shown: 3, loading: false },
    load: vi.fn(async (_range, progress) => { progress?.({ rows: 3, bytes: 10, started: true }); return { rows: 3, damaged: 0, reason: null }; }),
    loadFrom: vi.fn(async () => ({ rows: 1, damaged: 0, reason: null })),
    add: vi.fn(async () => ({ rows: 1, damaged: 0, reason: null, events: { 'session.said': 1 }, added: true })),
    stopLoad: vi.fn(async () => undefined), query: vi.fn(async () => ({ columns: ['session'], rows: [['kept']], more: false, ms: 1 })),
    check: vi.fn(), stopQuery: vi.fn(async () => undefined), view: vi.fn(async () => ({ count: 2 })), page: vi.fn(), place: vi.fn(), row: vi.fn(),
    counts: vi.fn(), sqlOf: vi.fn(), raw: vi.fn(), export: vi.fn(), memory: vi.fn()
  } as unknown as LogsDB;
}

describe('logs page hooks', () => {
  it('coordinates parts, progress events, filters, and fronting without owning a page', async () => {
    const db = database();
    const page = createLogsPageHooks(db, { zone: () => 'Europe/London' });
    const calls: string[] = [];
    page.register('list', { open: () => { calls.push('open'); }, stop: () => { calls.push('stop'); },
      show: input => { calls.push(`show ${JSON.stringify(input)}`); }, leave: () => { calls.push('leave'); } });
    page.mount('list', document.createElement('section'), document.createElement('main'));
    const events: string[] = [];
    for (const name of ['load', 'progress', 'rows', 'filter'] as const) page.on(name, () => events.push(name));
    await page.load({ from: 1, to: 2, app: true, steps: [], allSteps: false });
    await page.setFilter({ levels: ['error'] });
    page.showRow(7);
    page.leave();
    expect(calls).toEqual(['open', 'stop', 'show {"id":7}', 'leave']);
    expect(events).toEqual(['load', 'progress', 'rows', 'filter']);
    expect(db.load).toHaveBeenCalledWith(expect.objectContaining({ zone: 'Europe/London' }), expect.any(Function));
  });

  it('continues ranges, reports a step session, and exposes info/global compatibility', async () => {
    const db = database();
    const page = createLogsPageHooks(db);
    page.setInfo({ timezone: 'UTC', chat: { ready: true }, events: [] });
    expect((await page.more('continue')).rows).toBe(1);
    expect(await page.addStep('r', 'a.md')).toMatchObject({ rows: 1, session: 'kept', added: true });
    expect(db.add).toHaveBeenCalledWith({ steps: ['r/a.md'] }, expect.any(Function));
    installLogsPage(page, window);
    expect(window.logsPage).toBe(page);
    expect(window.logsPage.info?.timezone).toBe('UTC');
  });

  it('follows System and UI together through their shared cursor source', async () => {
    const db = database();
    const page = createLogsPageHooks(db);
    await page.more('follow');
    expect(db.add).toHaveBeenCalledWith({ app: true, ui: true, steps: [], allSteps: false, to: null }, expect.any(Function));
  });

  it('creates both browser hooks for a page owner in one call', () => {
    const engine = createLogsEngine({ browser: window, supported: false, fetcher: vi.fn() });
    expect(window.logsDB).toBe(engine.db);
    expect(window.logsPage).toBe(engine.page);
    expect(window.logsPage.part('sqlite')).toMatchObject({ language: expect.any(Function) });
  });

  it('publishes the engine entry points from its public module', () => {
    expect(engine).toMatchObject({ createLogsEngine: expect.any(Function), createLogsDatabase: expect.any(Function),
      createLogsPageHooks: expect.any(Function), createChatLoop: expect.any(Function), sqliteLanguage: expect.any(Object) });
  });
});
