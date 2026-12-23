import { fireEvent, render, screen, waitFor, within } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it, vi } from 'vitest';
import type { CountsResult, LogFilter, LogRange, LogRow, LogsDB, LogsInfo, LogsPageHooks, LogsState } from '../engine';
import Details from './Details.svelte';
import Filters from './Filters.svelte';
import LogList from './LogList.svelte';
import LogsPage from './LogsPage.svelte';
import TimeBar from './TimeBar.svelte';

const row = (id: number, overrides: Partial<LogRow> = {}): LogRow => ({
  id, ts: Date.parse(`2026-12-21T22:39:${String(id).padStart(2, '0')}Z`), time: `2026-12-21T22:39:${String(id).padStart(2, '0')}.000Z`,
  level: id === 2 ? 'error' : 'info', event: id === 2 ? 'step.failed' : 'step.started', message: `message ${id}`,
  ref: `a:20261221T2239:${id}`, data: id === 2 ? { exit_code: 1, cause: 'attempt' } : {},
  run: '2026-12-21_2239', step: '1a-check.md', session: id === 2 ? 'abcdef1234567890' : null, exact: 1, ...overrides
});

function state(overrides: Partial<LogsState> = {}): LogsState {
  return { load: 1, range: { from: Date.parse('2026-12-21T22:00:00Z'), to: Date.parse('2026-12-21T23:00:00Z'), app: true, allSteps: true, steps: [], zone: 'UTC' },
    rows: 3, bytes: 1024, sources: ['app'], partial: [], complete: true, moreFrom: null, reason: null, message: '', damaged: 0,
    note: '', shown: 3, loading: false, ...overrides };
}

function database(rows = [row(1), row(2), row(3)], overrides: Partial<LogsDB> = {}): LogsDB {
  const current = state({ rows: rows.length, shown: rows.length });
  return {
    supported: true, state: current,
    load: vi.fn(async (range: LogRange) => { current.range = range; return { rows: rows.length, damaged: 0, reason: null }; }),
    loadFrom: vi.fn(), add: vi.fn(), stopLoad: vi.fn(), query: vi.fn(), check: vi.fn(), stopQuery: vi.fn(),
    view: vi.fn(async () => ({ count: rows.length })),
    page: vi.fn(async (from: number, count: number) => rows.slice(from, from + count)),
    place: vi.fn(async (id: number) => rows.findIndex((item) => item.id === id)),
    row: vi.fn(async (id: number) => rows.find((item) => item.id === id) ?? null),
    counts: vi.fn(async () => ({ levels: { info: 2, error: 1 }, events: { 'step.started': 2, 'step.failed': 1 }, runs: { '2026-12-21_2239': 3 }, steps: { '2026-12-21_2239/1a-check.md': 3 }, total: 3 })),
    sqlOf: vi.fn(() => 'select * from logs'), raw: vi.fn(), export: vi.fn(), memory: vi.fn(), ...overrides
  } as unknown as LogsDB;
}

const info: LogsInfo = { timezone: 'UTC', events: [
  { name: 'step.started', level: 'info', area: 'step', meaning: 'The step began.', fields: [] },
  { name: 'step.failed', level: 'error', area: 'step', meaning: 'The step failed.', hints: { 'cause=attempt': 'Read the failed command.' }, fields: [{ name: 'exit_code', meaning: 'Process exit code.' }] }
] };

function hooks(db: LogsDB): LogsPageHooks {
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

const chat = { start: vi.fn(), stop: vi.fn(async () => undefined) };

afterEach(() => { window.location.hash = ''; localStorage.clear(); vi.restoreAllMocks(); });

describe('Logs time bar', () => {
  it('keeps one source on, exposes labels, and loads a chosen range', async () => {
    const change = vi.fn();
    render(TimeBar, { value: { from: Date.parse('2026-12-21T22:00:00Z'), to: Date.parse('2026-12-21T23:00:00Z'), app: true, allSteps: true, steps: [], zone: 'UTC' }, onchange: change, zones: ['UTC', 'Europe/London'] });
    const user = userEvent.setup();
    const system = screen.getByRole('button', { name: /System/ });
    const agent = screen.getByRole('button', { name: /Agent/ });
    await user.click(agent);
    expect(agent).toHaveAttribute('aria-pressed', 'false');
    expect(system).toHaveAttribute('aria-disabled', 'true');
    await user.click(system);
    expect(change).toHaveBeenCalledTimes(1);
    expect(screen.getByLabelText('Start')).toBeVisible();
    expect(screen.getByLabelText('End')).toBeVisible();
    await user.click(screen.getByLabelText('Time zone', { selector: 'summary' }));
    await user.selectOptions(screen.getByRole('combobox', { name: 'Time zone' }), 'Europe/London');
    expect(localStorage.getItem('nightagent.logs.zone')).toBe('Europe/London');
  });
});

describe('Logs filters', () => {
  it('announces counts, applies search and clears all filters', async () => {
    const change = vi.fn();
    const counts: CountsResult = { levels: { info: 2, error: 1 }, events: { 'step.failed': 1 }, runs: { r1: 3 }, steps: { 'r1/a.md': 3 }, total: 3 };
    const view = render(Filters, { counts, value: {}, onchange: change });
    const user = userEvent.setup();
    expect(screen.getByRole('button', { name: 'Problems 1' })).toHaveAttribute('aria-pressed', 'false');
    await user.click(screen.getByRole('button', { name: 'Problems 1' }));
    expect(change).toHaveBeenCalledWith({ levels: ['error', 'warn'] });
    await user.type(screen.getByRole('searchbox', { name: 'Search the rows' }), 'failed');
    await waitFor(() => expect(change).toHaveBeenLastCalledWith({ text: 'failed' }));
    await view.rerender({ counts, value: { text: 'failed' }, onchange: change });
    await user.click(screen.getByRole('button', { name: 'Clear filters' }));
    expect(change).toHaveBeenLastCalledWith({});
  });
});

describe('Logs list', () => {
  it('is a virtual grid with the complete keyboard contract and selection', async () => {
    const db = database();
    const select = vi.fn();
    render(LogList, { db, count: 3, selected: null, onselect: select });
    await waitFor(() => expect(screen.getByRole('grid', { name: 'Log rows' })).toHaveAttribute('aria-rowcount', '4'));
    const first = screen.getAllByRole('row').find((item) => item.hasAttribute('data-id')) as HTMLElement;
    first.focus();
    await fireEvent.keyDown(first, { key: 'ArrowDown' });
    await waitFor(() => expect(document.activeElement).toHaveAttribute('data-id', '2'));
    await fireEvent.keyDown(document.activeElement as HTMLElement, { key: 'End' });
    await waitFor(() => expect(document.activeElement).toHaveAttribute('data-id', '1'));
    await fireEvent.keyDown(document.activeElement as HTMLElement, { key: 'Home' });
    await fireEvent.keyDown(document.activeElement as HTMLElement, { key: 'Enter' });
    expect(select).toHaveBeenCalledWith(expect.objectContaining({ id: 3 }));
  });

  it('renders loading, empty and error states as live messages', async () => {
    const db = database([]);
    const view = render(LogList, { db, count: 0, loading: true, error: '', selected: null, onselect: vi.fn() });
    expect(screen.getByRole('status')).toHaveTextContent('Loading log rows');
    await view.rerender({ db, count: 0, loading: false, error: '', selected: null, onselect: vi.fn() });
    expect(screen.getByText('No records in this range')).toBeVisible();
    await view.rerender({ db, count: 0, loading: false, error: 'The stream stopped.', selected: null, onselect: vi.fn() });
    expect(screen.getByRole('alert')).toHaveTextContent('The stream stopped.');
  });
});

describe('Log details', () => {
  it('labels the sheet, narrows to a session, copies safely and closes with Escape', async () => {
    const close = vi.fn();
    const narrow = vi.fn();
    const ask = vi.fn();
    vi.spyOn(navigator.clipboard, 'writeText').mockResolvedValue(undefined);
    render(Details, { row: row(2), info, open: true, onclose: close, onnarrow: narrow, onask: ask });
    const details = screen.getByRole('dialog', { name: 'Details of row 2' });
    expect(within(details).getByRole('heading', { name: /step.failed/ })).toBeVisible();
    expect(within(details).getByText('The step failed.')).toBeVisible();
    await userEvent.setup().click(within(details).getByRole('button', { name: 'Only this session' }));
    expect(narrow).toHaveBeenCalledWith({ session: 'abcdef1234567890' });
    await userEvent.setup().click(within(details).getByRole('button', { name: 'Copy as JSON' }));
    await waitFor(() => expect(within(details).getByRole('status')).toHaveTextContent('Copied'));
    await fireEvent.keyDown(window, { key: 'Escape' });
    expect(close).toHaveBeenCalledOnce();
  });
});

describe('Logs page frame', () => {
  it('loads real API metadata and wires SQL and Ask to the page engine', async () => {
    const db = database([]);
    const page = hooks(db);
    const fetcher = vi.fn(async (input: RequestInfo | URL) => new Response(JSON.stringify(String(input).includes('/events') ? { events: info.events } : { timezone: 'UTC', log: { writable: true }, chat: { ready: true } }), { headers: { 'Content-Type': 'application/json' } }));
    render(LogsPage, { engineFactory: () => ({ db, page, chat: chat as never }), fetcher, poll: false });
    await waitFor(() => expect(page.setInfo).toHaveBeenCalledWith(expect.objectContaining({ timezone: 'UTC' })));
    expect(screen.getByRole('heading', { name: 'Logs' })).toBeVisible();
    expect(screen.getByTestId('logs-sql-slot')).toBeInTheDocument();
    expect(screen.getByTestId('logs-ask-slot')).toBeInTheDocument();
    expect(page.register).toHaveBeenCalledWith('sql', expect.any(Object));
    expect(page.register).toHaveBeenCalledWith('ask', expect.any(Object));
    expect(screen.getByText('No records in this range')).toBeVisible();
  });

  it('announces metadata failures without hiding the usable frame', async () => {
    const db = database([]);
    const page = hooks(db);
    render(LogsPage, { engineFactory: () => ({ db, page, chat: chat as never }), fetcher: vi.fn(async () => new Response(JSON.stringify({ error: 'offline' }), { status: 503, headers: { 'Content-Type': 'application/json' } })), poll: false });
    await waitFor(() => expect(screen.getByRole('alert')).toHaveTextContent('offline'));
    expect(screen.getByRole('grid', { name: 'Log rows' })).toBeInTheDocument();
  });
});
