import { vi } from 'vitest';
import type { LogFilter, LogRange, LogRow, LogsDB, LogsInfo, LogsPageHooks, LogsState } from '../engine';

export const row = (id: number, overrides: Partial<LogRow> = {}): LogRow => ({
  id, ts: Date.parse(`2026-12-21T22:39:${String(id).padStart(2, '0')}Z`), time: `2026-12-21T22:39:${String(id).padStart(2, '0')}.000Z`,
  level: id === 2 ? 'error' : 'info', event: id === 2 ? 'step.failed' : 'step.started', message: `message ${id}`,
  ref: `a:20261221T2239:${id}`, data: id === 2 ? { exit_code: 1, cause: 'attempt' } : {},
  run: '2026-12-21_2239', step: '1a-check.md', session: id === 2 ? 'abcdef1234567890' : null, exact: 1, ...overrides
});

export function state(overrides: Partial<LogsState> = {}): LogsState {
  return { load: 1, range: { from: Date.parse('2026-12-21T22:00:00Z'), to: Date.parse('2026-12-21T23:00:00Z'), app: true, allSteps: true, steps: [], zone: 'UTC' },
    rows: 3, bytes: 1024, sources: ['app'], partial: [], complete: true, moreFrom: null, reason: null, message: '', damaged: 0,
    note: '', shown: 3, loading: false, ...overrides };
}

export function database(rows = [row(1), row(2), row(3)], overrides: Partial<LogsDB> = {}): LogsDB {
  const current = state({ rows: rows.length, shown: rows.length });
  return {
    supported: true, state: current,
    load: vi.fn(async (range: LogRange) => { current.range = range; return { rows: rows.length, damaged: 0, reason: null }; }),
    loadFrom: vi.fn(), add: vi.fn(), stopLoad: vi.fn(), query: vi.fn(), check: vi.fn(), stopQuery: vi.fn(),
    view: vi.fn(async () => ({ count: rows.length })),
    page: vi.fn(async (from: number, count: number) => rows.slice(from, from + count)),
    place: vi.fn(async (id: number) => rows.findIndex((item) => item.id === id)),
    row: vi.fn(async (id: number) => rows.find((item) => item.id === id) ?? null),
    counts: vi.fn(async () => ({ levels: { info: 2, error: 1 }, events: { 'step.started': 2, 'step.failed': 1 }, runs: { '2026-12-21_2239': 3 }, steps: { '2026-12-21_2239/1a-check.md': 3 }, sources: {}, total: 3 })),
    sqlOf: vi.fn(() => 'select * from logs'), raw: vi.fn(), export: vi.fn(), memory: vi.fn(), ...overrides
  } as unknown as LogsDB;
}

export const info: LogsInfo = { timezone: 'UTC', events: [
  { name: 'step.started', level: 'info', area: 'step', meaning: 'The step began.', fields: [] },
  { name: 'step.failed', level: 'error', area: 'step', meaning: 'The step failed.', hints: { 'cause=attempt': 'Read the failed command.' }, fields: [{ name: 'exit_code', meaning: 'Process exit code.' }] }
] };

export function hooks(db: LogsDB): LogsPageHooks {
  const listeners = new Map<string, Set<(value: unknown) => void>>();
  return {
    register: vi.fn(), mount: vi.fn(),
    load: vi.fn(async (range: LogRange) => { const answer = await db.load(range); listeners.get('rows')?.forEach((fn) => fn(answer)); return answer; }),
    more: vi.fn(), addStep: vi.fn(),
    setFilter: vi.fn(async (filter: LogFilter) => { const answer = await db.view(filter); listeners.get('filter')?.forEach((fn) => fn({ filter, count: answer.count })); return answer; }),
    on: vi.fn((name: string, listener: (value: unknown) => void) => { if (!listeners.has(name)) listeners.set(name, new Set()); listeners.get(name)?.add(listener); return () => listeners.get(name)?.delete(listener); }),
    showRow: vi.fn(), openSql: vi.fn(), ask: vi.fn(), part: vi.fn(), setInfo: vi.fn(), info, enter: vi.fn(), leave: vi.fn()
  } as unknown as LogsPageHooks;
}

export const chat = { start: vi.fn(), stop: vi.fn(async () => undefined) };
