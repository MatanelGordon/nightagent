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
    counts: vi.fn(async () => ({ levels: { info: 2, error: 1 }, events: { 'step.started': 2, 'step.failed': 1 }, runs: { '2026-12-21_2239': 3 }, steps: { '2026-12-21_2239/1a-check.md': 3 }, sources: {}, total: 3 })),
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

afterEach(() => { window.location.hash = ''; localStorage.clear(); vi.useRealTimers(); vi.restoreAllMocks(); });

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

  it('recognizes an external last-24-hours range with clock drift', async () => {
    const now = Date.now();
    render(TimeBar, { value: { from: now - 86_400_037, to: now, app: true, allSteps: false, steps: [], zone: 'UTC' } });
    expect(screen.getByRole('combobox', { name: 'Range' })).toHaveValue('day');
  });
});

describe('Logs filters', () => {
  it('announces counts, applies search and clears all filters', async () => {
    const change = vi.fn();
    const counts: CountsResult = { levels: { info: 2, error: 1 }, events: { 'step.failed': 1 }, runs: { r1: 3 }, steps: { 'r1/a.md': 3 }, sources: {}, total: 3 };
    const view = render(Filters, { counts, value: {}, onchange: change });
    const user = userEvent.setup();
    expect(screen.getByRole('button', { name: 'Problems 1' })).toHaveAttribute('aria-pressed', 'false');
    await user.click(screen.getByRole('button', { name: 'Problems 1' }));
    expect(change).toHaveBeenCalledWith({ levels: ['error', 'warn'] });
    await user.type(screen.getByRole('searchbox', { name: 'Search the rows' }), 'failed');
    await user.keyboard('{Enter}');
    expect(change).toHaveBeenLastCalledWith({ text: 'failed' });
    await view.rerender({ counts, value: { text: 'failed' }, onchange: change });
    await user.click(screen.getByRole('button', { name: 'Clear filters' }));
    expect(change).toHaveBeenLastCalledWith({});
  });

  it('refreshes step choices when counts and the selected run arrive', async () => {
    const empty: CountsResult = { levels: {}, events: {}, runs: {}, steps: {}, sources: {}, total: 0 };
    const counts: CountsResult = { ...empty, runs: { r1: 2 }, steps: { 'r1/a.md': 2 }, sources: {}, total: 2 };
    const view = render(Filters, { counts: empty, value: {}, onchange: vi.fn() });
    expect(screen.getByRole('combobox', { name: 'Step' })).not.toHaveDisplayValue('a (2)');
    await view.rerender({ counts, value: { run: 'r1' }, onchange: vi.fn() });
    expect(screen.getByRole('option', { name: 'a (2)' })).toBeInTheDocument();
  });

  it('offers the sources of the loaded range and combines them with the other filters', async () => {
    const counts: CountsResult = { levels: {}, events: {}, runs: {}, steps: {}, sources: { team: 1200, lab: 1 }, total: 1201 };
    const change = vi.fn();
    const showSql = vi.fn();
    const view = render(Filters, { counts, value: { levels: ['warn'], run: 'r1' }, onchange: change, onshowSql: showSql });
    const source = screen.getByRole('combobox', { name: 'Source' });
    const options = () => within(source).getAllByRole('option').map(option => option.textContent);
    expect(options()).toEqual(['Source', 'lab (1)', 'team (1,200)']);
    await userEvent.setup().selectOptions(source, 'team');
    const chosen = { levels: ['warn'], run: 'r1', source: 'team' };
    expect(change).toHaveBeenLastCalledWith(chosen);
    await view.rerender({ value: chosen });
    expect(source).toHaveValue('team');
    await userEvent.setup().click(screen.getByRole('button', { name: 'Show as SQL' }));
    expect(showSql).toHaveBeenLastCalledWith(chosen);
    await view.rerender({ counts: { ...counts, sources: { team: 1200, bucket: 2, lab: 1 } } });
    expect(options()).toEqual(['Source', 'bucket (2)', 'lab (1)', 'team (1,200)']);
    expect(source).toHaveValue('team');
    await userEvent.setup().selectOptions(source, '');
    expect(change).toHaveBeenLastCalledWith({ levels: ['warn'], run: 'r1' });
  });

  it('shows the Source filter only when a row has a source or one is chosen', async () => {
    const counts: CountsResult = { levels: {}, events: {}, runs: {}, steps: {}, sources: {}, total: 3 };
    const view = render(Filters, { counts, value: {} });
    expect(screen.queryByRole('combobox', { name: 'Source' })).toBeNull();
    await view.rerender({ value: { source: 'team' } });
    expect(screen.getByRole('combobox', { name: 'Source' })).toHaveValue('team');
    expect(screen.getByRole('option', { name: 'team' })).toBeInTheDocument();
  });

  it('updates step options independently for new counts and run changes with no step selected', async () => {
    const counts: CountsResult = { levels: {}, events: {}, runs: { r1: 2, r2: 1 }, steps: { 'r1/a.md': 2, 'r2/b.md': 1 }, sources: {}, total: 3 };
    const view = render(Filters, { counts, value: {} });
    const step = screen.getByRole('combobox', { name: 'Step' });
    const options = () => within(step).getAllByRole('option').map(option => option.textContent);
    expect(options()).toEqual(['Step', 'a (2)', 'b (1)']);
    await view.rerender({ value: { run: 'r2' } });
    expect(options()).toEqual(['Step', 'b (1)']);
    await view.rerender({ counts: { ...counts, steps: { 'r1/a.md': 2, 'r2/c.md': 1 } } });
    expect(options()).toEqual(['Step', 'c (1)']);
    expect(step).toHaveValue('');
  });

  it('does not replace active search input with a stale filter result', async () => {
    const counts: CountsResult = { levels: {}, events: {}, runs: {}, steps: {}, sources: {}, total: 0 };
    const change = vi.fn();
    const view = render(Filters, { counts, value: {}, onchange: change });
    const search = screen.getByRole('searchbox', { name: 'Search the rows' });
    await fireEvent.focus(search);
    await fireEvent.input(search, { target: { value: 'number' } });
    await view.rerender({ counts, value: { text: 'num' }, onchange: change });
    expect(search).toHaveValue('number');
    await fireEvent.input(search, { target: { value: 'number 1' } });
    await fireEvent.keyDown(search, { key: 'Enter' });
    expect(change).toHaveBeenLastCalledWith({ text: 'number 1' });
  });

  it('debounces search changes and applies the latest text immediately on Enter', async () => {
    vi.useFakeTimers();
    const counts: CountsResult = { levels: {}, events: {}, runs: {}, steps: {}, sources: {}, total: 0 };
    const change = vi.fn();
    render(Filters, { counts, value: {}, onchange: change });
    const search = screen.getByRole('searchbox', { name: 'Search the rows' });
    await fireEvent.focus(search);
    await fireEvent.input(search, { target: { value: 'f' } });
    await fireEvent.input(search, { target: { value: 'failed' } });
    expect(change).not.toHaveBeenCalled();
    await vi.advanceTimersByTimeAsync(299);
    expect(change).not.toHaveBeenCalled();
    await vi.advanceTimersByTimeAsync(1);
    expect(change).toHaveBeenCalledOnce();
    expect(change).toHaveBeenLastCalledWith({ text: 'failed' });

    await fireEvent.input(search, { target: { value: 'failed command' } });
    await fireEvent.keyDown(search, { key: 'Enter' });
    expect(change).toHaveBeenCalledTimes(2);
    expect(change).toHaveBeenLastCalledWith({ text: 'failed command' });
    await vi.advanceTimersByTimeAsync(300);
    expect(change).toHaveBeenCalledTimes(2);
  });

  it('does not restore a pending search after filters are cleared', async () => {
    vi.useFakeTimers();
    const counts: CountsResult = { levels: { error: 1 }, events: {}, runs: {}, steps: {}, sources: {}, total: 1 };
    const change = vi.fn();
    const view = render(Filters, { counts, value: { levels: ['error'] }, onchange: change });
    const search = screen.getByRole('searchbox', { name: 'Search the rows' });
    await fireEvent.focus(search);
    await fireEvent.input(search, { target: { value: 'failed' } });
    await fireEvent.blur(search);
    await fireEvent.click(screen.getByRole('button', { name: 'Clear filters' }));
    await view.rerender({ counts, value: {}, onchange: change });
    expect(search).toHaveValue('');

    await vi.advanceTimersByTimeAsync(300);
    expect(change).toHaveBeenCalledOnce();
    expect(change).toHaveBeenLastCalledWith({});
    expect(search).toHaveValue('');
  });

  it('applies pending search text together with another filter', async () => {
    vi.useFakeTimers();
    const counts: CountsResult = { levels: { info: 2 }, events: {}, runs: {}, steps: {}, sources: {}, total: 2 };
    const change = vi.fn();
    render(Filters, { counts, value: {}, onchange: change });
    const search = screen.getByRole('searchbox', { name: 'Search the rows' });
    await fireEvent.focus(search);
    await fireEvent.input(search, { target: { value: 'started' } });
    await fireEvent.click(screen.getByRole('button', { name: 'info 2' }));

    expect(change).toHaveBeenCalledOnce();
    expect(change).toHaveBeenLastCalledWith({ text: 'started', levels: ['info'] });
    await vi.advanceTimersByTimeAsync(300);
    expect(change).toHaveBeenCalledOnce();
  });

  it('applies pending search once before showing the same filter as SQL', async () => {
    vi.useFakeTimers();
    const change = vi.fn();
    const showSql = vi.fn();
    render(Filters, { value: {}, onchange: change, onshowSql: showSql });
    const button = screen.getByRole('button', { name: 'Show as SQL' });
    await fireEvent.click(button);
    expect(change).not.toHaveBeenCalled();
    expect(showSql).toHaveBeenCalledWith({});
    showSql.mockClear();

    const search = screen.getByRole('searchbox', { name: 'Search the rows' });
    await fireEvent.input(search, { target: { value: 'failed' } });
    await fireEvent.click(button);

    expect(change).toHaveBeenCalledOnce();
    const applied = change.mock.calls[0][0];
    expect(applied).toEqual({ text: 'failed' });
    expect(showSql).toHaveBeenCalledWith(applied);
    expect(change.mock.invocationCallOrder[0]).toBeLessThan(showSql.mock.invocationCallOrder[0]);
    await vi.advanceTimersByTimeAsync(300);
    expect(change).toHaveBeenCalledOnce();
  });
});

describe('Logs list', () => {
  it('keeps the visible row and partial offset when newer rows arrive without keyboard focus', async () => {
    const rows = Array.from({ length: 200 }, (_, i) => row(1, { id: i + 1 }));
    const db = database(rows);
    const view = render(LogList, { db, count: 200 });
    const port = document.querySelector<HTMLElement>('.logs-viewport')!;
    await waitFor(() => expect(port.dataset.drawn).toBe('0'));
    port.scrollTop = 100 * 36 + 7;
    await fireEvent.scroll(port);
    await waitFor(() => expect(port.querySelector('[data-place="100"]')).toHaveAttribute('data-id', '100'));
    rows.push(...Array.from({ length: 5 }, (_, i) => row(1, { id: 201 + i })));
    await view.rerender({ count: 205 });
    await waitFor(() => expect(port.scrollTop).toBe(105 * 36 + 7));
    expect(port.querySelector('[data-place="105"]')).toHaveAttribute('data-id', '100');
    expect(screen.getByRole('button', { name: /5 newer rows/ })).toBeVisible();
  });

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
    await waitFor(() => expect(document.querySelector('.logs-viewport')).toHaveAttribute('data-drawn', '0'));
    await view.rerender({ db, count: 0, loading: false, error: '', selected: null, onselect: vi.fn(), emptyTitle: 'No rows match', emptyAction: 'Clear filters' });
    expect(screen.getByRole('heading', { name: 'No rows match' })).toBeVisible();
    expect(screen.getByRole('button', { name: 'Clear filters' })).toBeVisible();
    await view.rerender({ db, count: 0, loading: false, error: 'The stream stopped.', selected: null, onselect: vi.fn() });
    expect(screen.getByRole('alert')).toHaveTextContent('The stream stopped.');
  });

  it('shows the source of each row only when a loaded row has one', async () => {
    const db = database([row(1), row(2, { source: 'team', data: { source: 'team', tries: 2 } })]);
    const view = render(LogList, { db, count: 2 });
    await waitFor(() => expect(screen.getByText('message 2')).toBeInTheDocument());
    expect(screen.queryByRole('columnheader', { name: 'Source' })).toBeNull();
    expect(document.querySelector('[data-col=source]')).toBeNull();
    await view.rerender({ showSource: true });
    expect(screen.getAllByRole('columnheader').map(cell => cell.textContent)).toEqual(['Time', 'Level', 'Event', 'Step', 'Source', 'Session', 'Message']);
    const cells = () => [...document.querySelectorAll<HTMLElement>('[role=row][data-id]')].map(item => [...item.querySelectorAll('[role=gridcell]')].map(cell => cell.textContent?.trim())[4]);
    expect(cells()).toEqual(['team', '—']);
    expect(document.querySelector('[data-id="2"] .logs-fields')).toHaveTextContent(/^tries=2$/);
  });

  it('redraws rows when a filter revision keeps the same count', async () => {
    let rows = [row(1), row(2)];
    const db = database(rows, { page: vi.fn(async (from: number, count: number) => rows.slice(from, from + count)) });
    const view = render(LogList, { db, count: 2, revision: 0, selected: null, onselect: vi.fn() });
    await waitFor(() => expect(screen.getAllByRole('row').find((item) => item.dataset.id)?.dataset.id).toBe('2'));
    rows = [row(7), row(8)];
    await view.rerender({ db, count: 2, revision: 1, selected: null, onselect: vi.fn() });
    await waitFor(() => expect(screen.getAllByRole('row').find((item) => item.dataset.id)?.dataset.id).toBe('8'));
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

  it('narrows to the source of a row', async () => {
    const narrow = vi.fn();
    const view = render(Details, { row: row(2, { source: 'team', data: { source: 'team' } }), info, open: true, filter: { text: 'x' }, onnarrow: narrow });
    await fireEvent.click(screen.getByRole('button', { name: 'Only this source' }));
    expect(narrow).toHaveBeenCalledWith({ text: 'x', source: 'team' });
    await view.rerender({ row: row(1) });
    expect(screen.queryByRole('button', { name: 'Only this source' })).toBeNull();
  });

  it('leads from a row to the settings of its source, unless that was removed', async () => {
    const view = render(Details, { row: row(2, { source: 'team' }), info, open: true });
    expect(screen.getByRole('link', { name: 'Open its settings' })).toHaveAttribute('href', '#settings/sources');
    await view.rerender({ sourceGone: true });
    expect(screen.queryByRole('link', { name: 'Open its settings' })).toBeNull();
    await view.rerender({ sourceGone: false, row: row(1) });
    expect(screen.queryByRole('link', { name: 'Open its settings' })).toBeNull();
  });

  it('updates a conditional hint when a row is selected after metadata loads', async () => {
    const view = render(Details, { row: null, info, open: false });
    await view.rerender({ row: row(2), info, open: true });
    expect(screen.getByText((_, element) => element?.tagName === 'P' && element.textContent === 'What to do: Read the failed command.')).toBeVisible();
  });

  it('keeps the step controls usable when full text cannot be read', () => {
    render(Details, { row: row(2), info, open: true, rawError: 'Session unavailable.', stepStart: 1000, rangeFrom: 2000 });
    const details = screen.getByRole('dialog', { name: 'Details of row 2' });
    expect(within(details).getByRole('alert')).toHaveTextContent('Session unavailable.');
    expect(within(details).getByRole('button', { name: 'Load the whole step' })).toBeEnabled();
  });

  it('preserves existing filters when a detail narrowing is toggled on and off', async () => {
    const narrow = vi.fn();
    const base: LogFilter = { levels: ['error', 'warn'], text: 'failed' };
    const view = render(Details, { row: row(2), info, filter: base, open: true, onnarrow: narrow });
    const step = screen.getByRole('button', { name: 'Only this step' });
    expect(step).toHaveAttribute('aria-pressed', 'false');
    await fireEvent.click(step);
    const narrowed = { ...base, run: '2026-12-21_2239', step: '1a-check.md' };
    expect(narrow).toHaveBeenLastCalledWith(narrowed);

    await view.rerender({ row: row(2), info, filter: narrowed, open: true, onnarrow: narrow });
    expect(step).toHaveAttribute('aria-pressed', 'true');
    await fireEvent.click(step);
    expect(narrow).toHaveBeenLastCalledWith(base);
  });

  it('renders structured event fields as formatted JSON', () => {
    render(Details, {
      row: row(4, { data: { changes: [{ key: 'mode', value: '<safe>' }], paths: ['/tmp/a', '/tmp/b'] } }),
      info,
      open: true
    });
    const changes = screen.getByText('changes').nextElementSibling;
    const paths = screen.getByText('paths').nextElementSibling;
    expect(changes).toHaveTextContent('[ { "key": "mode", "value": "<safe>" } ]');
    expect(paths).toHaveTextContent('[ "/tmp/a", "/tmp/b" ]');
    expect(changes?.querySelector('safe')).toBeNull();
  });
});

describe('Logs page frame', () => {
  it('updates the list footer when rows and range completeness change after mount', async () => {
    window.history.replaceState(null, '', '#logs');
    const db = database([]);
    Object.assign(db.state, { load: 0, range: null, rows: 0, shown: 0 });
    let loads = 0;
    vi.mocked(db.load).mockImplementation(async (range: LogRange) => {
      loads++;
      Object.assign(db.state, { load: loads, range, rows: 1, shown: 1, complete: loads > 1 });
      return { rows: 1, damaged: 0, reason: null };
    });
    vi.mocked(db.view).mockImplementation(async () => { db.state.shown = 1; return { count: 1 }; });
    const page = hooks(db);
    const fetcher = vi.fn(async () => Response.json({ rows: 1, bytes: 100, events: [], runs: [] }));
    render(LogsPage, { engineFactory: () => ({ db, page, chat: chat as never }), fetcher, poll: false });
    await waitFor(() => expect(page.load).toHaveBeenCalledOnce());
    const footer = document.querySelector('[data-area="list"] .logs-viewport')!.closest('[role="grid"]')!.nextElementSibling;
    expect(footer).toHaveTextContent('1 of 1 rows');
    expect(footer).toHaveTextContent('partial range');

    await page.load(db.state.range!);
    await waitFor(() => expect(footer).toHaveTextContent('range loaded'));
  });

  it('renders list and details in the saved Logs zone after the range arrives', async () => {
    localStorage.setItem('nightagent.logs.zone', 'Asia/Tokyo');
    const db = database([row(1)], { query: vi.fn(async () => ({ columns: [], rows: [], more: false, ms: 0 })) });
    db.state.range = null;
    const page = hooks(db);
    const fetcher = async () => Response.json({ rows: 1, bytes: 100, timezone: 'UTC', events: [], runs: [] });
    render(LogsPage, { engineFactory: () => ({ db, page, chat: chat as never }), fetcher, poll: false });
    await waitFor(() => expect(page.setFilter).toHaveBeenCalled());
    await fireEvent.click(await screen.findByText('message 1'));
    expect.soft(document.querySelector('.logs-time')).toHaveTextContent('07:39:01');
    expect(screen.getByRole('dialog')).toHaveTextContent('22 Dec 07:39:01');
  });

  it('loads through the end of a step that extends beyond the current range', async () => {
    window.history.replaceState(null, '', '#logs');
    const started = Date.parse('2026-12-21T21:00:00Z');
    const finished = Date.parse('2026-12-21T23:30:00Z');
    const db = database([row(2)], { query: vi.fn(async () => ({ columns: ['started', 'finished'], rows: [[started, finished]], more: false, ms: 0 })) });
    const page = hooks(db);
    const fetcher = vi.fn(async () => Response.json({ rows: 1, bytes: 100, events: [], runs: [] }));
    render(LogsPage, { engineFactory: () => ({ db, page, chat: chat as never }), fetcher, poll: false });
    await fireEvent.click(await screen.findByText('message 2'));
    await fireEvent.click(await screen.findByRole('button', { name: 'Load the whole step' }));
    await waitFor(() => expect(page.load).toHaveBeenCalledWith(expect.objectContaining({
      from: started - 60_000,
      to: finished + 60_000,
      steps: ['2026-12-21_2239/1a-check.md']
    })));
  });

  it('adds the Source column and filter when following brings the first row of a source', async () => {
    window.history.replaceState(null, '', '#logs');
    const rows = [row(1)];
    const none: CountsResult = { levels: { info: 1 }, events: { 'step.started': 1 }, runs: {}, steps: {}, sources: {}, total: 1 };
    const db = database(rows, { counts: vi.fn(async () => rows.length > 1 ? { ...none, sources: { team: 1 }, total: 2 } : none) });
    Object.assign(db.state, { load: 0, range: null });
    const page = hooks(db);
    vi.mocked(page.more).mockImplementation(async () => {
      if (rows.length === 1) rows.push(row(3, { source: 'team', data: { source: 'team' } }));
      Object.assign(db.state, { rows: rows.length, shown: rows.length });
      return { rows: 1, damaged: 0, reason: null };
    });
    const fetcher = vi.fn(async () => Response.json({ rows: 1, bytes: 100, events: [], runs: [] }));
    render(LogsPage, { engineFactory: () => ({ db, page, chat: chat as never }), fetcher, poll: false });
    await screen.findByText('message 1');
    expect(screen.queryByRole('combobox', { name: 'Source' })).toBeNull();
    expect(screen.queryByRole('columnheader', { name: 'Source' })).toBeNull();
    await fireEvent.click(screen.getByRole('button', { name: 'Follow' }));
    const source = await screen.findByRole('combobox', { name: 'Source' });
    expect(screen.getByRole('columnheader', { name: 'Source' })).toBeInTheDocument();
    await userEvent.setup().selectOptions(source, 'team');
    await waitFor(() => expect(page.setFilter).toHaveBeenLastCalledWith({ source: 'team' }));
  });

  it('asks which sources there are only for a row that has one', async () => {
    window.history.replaceState(null, '', '#logs');
    const db = database([row(1), row(3, { source: 'gone' }), row(4, { source: 'team' })], { query: vi.fn(async () => ({ columns: [], rows: [], more: false, ms: 0 })) });
    const page = hooks(db);
    const fetcher = vi.fn(async (input: RequestInfo | URL) => String(input).endsWith('/api/sources')
      ? Response.json({ etag: '"1"', saved_in: '', kinds: [], items: [{ id: 'team' }] })
      : Response.json({ rows: 1, bytes: 100, events: [], runs: [] }));
    const asked = () => fetcher.mock.calls.filter(([input]) => String(input).endsWith('/api/sources')).length;
    render(LogsPage, { engineFactory: () => ({ db, page, chat: chat as never }), fetcher, poll: false });
    await fireEvent.click(await screen.findByText('message 1'));
    expect(asked()).toBe(0);
    await fireEvent.click(screen.getByText('message 3', { selector: '.logs-viewport *' }));
    await waitFor(() => expect(asked()).toBe(1));
    await waitFor(() => expect(screen.queryByRole('link', { name: 'Open its settings' })).toBeNull());
    await fireEvent.click(screen.getByText('message 4', { selector: '.logs-viewport *' }));
    expect(await screen.findByRole('link', { name: 'Open its settings' })).toBeVisible();
  });

  it('installs the shared engine hooks before Logs navigation', () => {
    expect(window.logsDB).toBeDefined();
    expect(window.logsPage).toBeDefined();
  });

  it('updates event checkboxes for engine filters without refreshing counts', async () => {
    const db = database();
    const page = hooks(db);
    render(LogsPage, { engineFactory: () => ({ db, page, chat: chat as never }), fetcher: vi.fn(async () => Response.json({ rows: 0, bytes: 0, events: [] })), poll: false });
    const started = await screen.findByLabelText('step.started 2');
    const failed = screen.getByLabelText('step.failed 1');
    const user = userEvent.setup();
    await user.click(screen.getByText('Events'));
    await user.click(started);
    expect(page.setFilter).toHaveBeenLastCalledWith({ events: ['step.started'] });
    await page.setFilter({ events: ['step.failed'] });
    await waitFor(() => expect(started).not.toBeChecked());
    expect(failed).toBeChecked();
    await page.setFilter({});
    await waitFor(() => expect(failed).not.toBeChecked());
  });

  it('does not reset keyboard navigation when the download toggle arrives late', async () => {
    const db = database([]);
    const page = hooks(db);
    render(LogsPage, { engineFactory: () => ({ db, page, chat: chat as never }), fetcher: vi.fn(async () => Response.json({ rows: 0, bytes: 0, events: [] })), poll: false });
    const summary = screen.getByLabelText('Download this range');
    const disclosure = summary.closest('details')!;
    disclosure.open = true;
    const second = screen.getByRole('menuitem', { name: 'These rows as JSON lines' });
    second.focus();
    await fireEvent(disclosure, new Event('toggle'));
    await new Promise(resolve => window.setTimeout(resolve, 0));
    expect(second).toHaveFocus();
  });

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
    expect(screen.getByRole('heading', { name: /No records between/ })).toBeVisible();
  });

  it('updates open details when a status poll reports cut step output', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    window.history.replaceState(null, '', '#logs');
    const db = database([row(2)], { query: vi.fn(async () => ({ columns: ['started', 'finished', 'session'], rows: [[1, 2, 'kept']], more: false, ms: 0 })) });
    const page = hooks(db);
    let statusCalls = 0;
    const fetcher = vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input);
      if (url.includes('/status?')) {
        statusCalls++;
        const output = statusCalls > 1 ? { state: 'cut', at: '2026-12-22T15:30:00Z', limit_mb: 20 } : undefined;
        return Response.json({ runs: [{ id: '2026-12-21_2239', started: '2026-12-21T22:00:00Z', steps: [{ name: '1a-check.md', output }] }] });
      }
      return Response.json(url.includes('/events') ? { events: info.events } : { timezone: 'UTC' });
    });
    render(LogsPage, { engineFactory: () => ({ db, page, chat: chat as never }), fetcher, poll: true });
    await waitFor(() => expect(page.setInfo).toHaveBeenCalledOnce());
    await fireEvent.click(await screen.findByText('message 2'));
    expect(screen.queryByText(/Stored up to 20 MB/)).toBeNull();
    await vi.advanceTimersByTimeAsync(60_000);
    await waitFor(() => expect(screen.getByRole('dialog')).toHaveTextContent('Stored up to 20 MB of an attempt'));
    await fireEvent.click(screen.getByRole('button', { name: 'Failed commands of this step' }));
    await waitFor(() => expect(screen.getByText(/The session of this step was cut: Stored up to 20 MB/)).toBeVisible());
  });

  async function cutFallback(when: 'before' | 'after') {
    window.history.replaceState(null, '', '#logs');
    let answerStep!: (answer: { columns: string[]; rows: (string | number)[][]; more: boolean; ms: number }) => void;
    const step = new Promise<{ columns: string[]; rows: (string | number)[][]; more: boolean; ms: number }>((resolve) => { answerStep = resolve; });
    const db = database([row(2)], {
      query: vi.fn(async (sql: string) => sql.includes('from steps') ? step : { columns: ['count(*)'], rows: [[1]], more: false, ms: 0 }),
      view: vi.fn(async () => ({ count: 1 }))
    });
    const page = hooks(db);
    const fetcher = vi.fn(async () => Response.json({ events: [], runs: [] }));
    render(LogsPage, { engineFactory: () => ({ db, page, chat: chat as never }), fetcher, poll: false });
    await fireEvent.click(await screen.findByText('message 2'));
    const failed = await screen.findByRole('button', { name: 'Failed commands of this step' });
    if (when === 'after') {
      answerStep({ columns: ['started', 'finished', 'session'], rows: [[1, 2, 'cut']], more: false, ms: 0 });
      await waitFor(() => expect(screen.getByRole('dialog')).toHaveTextContent('Only part of this step\'s session was stored.'));
      await fireEvent.click(failed);
    } else {
      await fireEvent.click(failed);
      answerStep({ columns: ['started', 'finished', 'session'], rows: [[1, 2, 'cut']], more: false, ms: 0 });
    }
    const note = await screen.findByText(/The command that failed in the session/);
    return note.textContent;
  }

  it('uses the cut fallback in failed commands when pressed before the step query answers', async () => {
    expect(await cutFallback('before')).toMatchInlineSnapshot('"The command that failed in the session of 1a-check. The session of this step was cut: it reached its limit."');
  });

  it('uses the cut fallback in failed commands when pressed after the step query answers', async () => {
    expect(await cutFallback('after')).toMatchInlineSnapshot('"The command that failed in the session of 1a-check. The session of this step was cut: it reached its limit."');
  });

  it('uses the removed fallback in failed commands when pressed before the step query answers', async () => {
    window.history.replaceState(null, '', '#logs');
    let answerStep!: (answer: { columns: string[]; rows: (string | number)[][]; more: boolean; ms: number }) => void;
    const step = new Promise<{ columns: string[]; rows: (string | number)[][]; more: boolean; ms: number }>((resolve) => { answerStep = resolve; });
    const db = database([row(2)], { query: vi.fn(async () => step) });
    const page = hooks(db);
    const fetcher = vi.fn(async () => Response.json({ events: [], runs: [] }));
    render(LogsPage, { engineFactory: () => ({ db, page, chat: chat as never }), fetcher, poll: false });
    await fireEvent.click(await screen.findByText('message 2'));
    await fireEvent.click(await screen.findByRole('button', { name: 'Failed commands of this step' }));
    answerStep({ columns: ['started', 'finished', 'session'], rows: [[1, 2, 'removed']], more: false, ms: 0 });
    const note = await screen.findByText(/The session of this step is gone/);
    expect(note.textContent).toMatchInlineSnapshot('"The session of this step is gone: Removed."');
  });

  it('uses the no-output fallback in failed commands when pressed before the step query answers', async () => {
    window.history.replaceState(null, '', '#logs');
    let answerStep!: (answer: { columns: string[]; rows: (string | number)[][]; more: boolean; ms: number }) => void;
    const step = new Promise<{ columns: string[]; rows: (string | number)[][]; more: boolean; ms: number }>((resolve) => { answerStep = resolve; });
    const db = database([row(2)], { query: vi.fn(async () => step) });
    const page = hooks(db);
    const fetcher = vi.fn(async () => Response.json({ events: [], runs: [] }));
    render(LogsPage, { engineFactory: () => ({ db, page, chat: chat as never }), fetcher, poll: false });
    await fireEvent.click(await screen.findByText('message 2'));
    await fireEvent.click(await screen.findByRole('button', { name: 'Failed commands of this step' }));
    answerStep({ columns: ['started', 'finished', 'session'], rows: [[1, 2, 'none']], more: false, ms: 0 });
    const note = await screen.findByText(/This step has no saved session output/);
    expect(note.textContent).toMatchInlineSnapshot('"This step has no saved session output."');
  });

  it('uses the loaded step metadata when no saved session exists', async () => {
    window.history.replaceState(null, '', '#logs');
    const db = database([row(2)], { query: vi.fn(async () => ({ columns: ['started', 'finished', 'session'], rows: [[1, 2, 'none']], more: false, ms: 0 })) });
    const page = hooks(db);
    const fetcher = vi.fn(async () => Response.json({ events: [], runs: [] }));
    render(LogsPage, { engineFactory: () => ({ db, page, chat: chat as never }), fetcher, poll: false });
    await fireEvent.click(await screen.findByText('message 2'));
    await waitFor(() => expect(screen.getByRole('dialog')).toHaveTextContent('This step has no saved session output.'));
  });

  it('offers the newest run ZIP when the browser cannot open Logs', async () => {
    window.history.replaceState(null, '', '#logs');
    const db = database([], { supported: false });
    const page = hooks(db);
    const runs = [
      { id: 'older', started: '2026-12-20T22:00:00Z', finished: '2026-12-20T23:00:00Z', steps: [] },
      { id: 'newest', started: '2026-12-21T22:00:00Z', finished: '2026-12-21T23:00:00Z', steps: [] }
    ];
    const fetcher = vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input);
      if (url.includes('/status?')) return Response.json({ runs });
      return Response.json(url.includes('/events') ? { events: [] } : { timezone: 'UTC' });
    });
    render(LogsPage, { engineFactory: () => ({ db, page, chat: chat as never }), fetcher, poll: false });
    const panel = (await screen.findByRole('heading', { name: 'This browser cannot show the log' })).closest('section')!;
    const zip = within(panel).getByRole('link', { name: 'Run newest as ZIP' });
    expect(zip).toHaveAttribute('href', expect.stringContaining('api/logs/download?run=newest'));
    expect(within(panel).getAllByRole('link')).toHaveLength(3);
  });

  it('announces metadata failures without hiding the usable frame', async () => {
    const db = database([]);
    const page = hooks(db);
    render(LogsPage, { engineFactory: () => ({ db, page, chat: chat as never }), fetcher: vi.fn(async () => new Response(JSON.stringify({ error: 'offline' }), { status: 503, headers: { 'Content-Type': 'application/json' } })), poll: false });
    await waitFor(() => expect(screen.getByRole('alert')).toHaveTextContent('offline'));
    expect(screen.getByRole('grid', { name: 'Log rows' })).toBeInTheDocument();
  });

  it('keeps the log health warning visible when the range succeeds', async () => {
    const db = database([]);
    const page = hooks(db);
    const fetcher = vi.fn(async () => Response.json({ rows: 0, bytes: 0, events: [], log: { writable: false, error: 'disk full' } }));
    render(LogsPage, { engineFactory: () => ({ db, page, chat: chat as never }), fetcher, poll: false });
    await waitFor(() => expect(page.setFilter).toHaveBeenCalled());
    expect(screen.getByRole('alert')).toHaveTextContent('NightAgent cannot write its log: disk full');
  });

  it.each(['run', 'step'] as const)('updates the range and filter on same-scope %s navigation', async (scope) => {
    const db = database([]);
    const page = hooks(db);
    const runs = ['r1', 'r2'].map((id, index) => {
      const started = `2026-12-2${index}T22:00:00Z`;
      const finished = `2026-12-2${index}T23:00:00Z`;
      return { id, started, finished, steps: [{ name: `${id}.md`, started, finished }] };
    });
    const fetcher = vi.fn(async () => Response.json({ rows: 0, bytes: 0, events: [], runs }));
    const hash = (run: string) => scope === 'step' ? `#logs/step/${run}/${run}.md` : `#logs/run/${run}`;
    const filter = (run: string) => scope === 'step' ? { run, step: `${run}.md` } : { run };
    window.history.replaceState(null, '', hash('r1'));
    render(LogsPage, { scope, engineFactory: () => ({ db, page, chat: chat as never }), fetcher, poll: false });
    await waitFor(() => expect(page.setFilter).toHaveBeenLastCalledWith(filter('r1')));
    const run = screen.getByRole('combobox', { name: 'Run' });
    expect(run).toHaveValue('r1');
    window.location.hash = hash('r2');
    await waitFor(() => expect(run).toHaveValue('r2'));
    await waitFor(() => expect(page.setFilter).toHaveBeenLastCalledWith(filter('r2')));
    expect(page.load).toHaveBeenLastCalledWith(expect.objectContaining({
      from: Date.parse(runs[1].started) - 60_000, to: Date.parse(runs[1].finished) + 60_000,
      steps: scope === 'step' ? ['r2/r2.md'] : []
    }));
    expect(screen.getByRole('combobox', { name: 'Step' })).toHaveValue(scope === 'step' ? 'r2/r2.md' : '');
    await userEvent.setup().selectOptions(screen.getByRole('combobox', { name: 'Range' }), 'day');
    await waitFor(() => expect(page.setFilter).toHaveBeenLastCalledWith({}));
    expect(window.location.hash).toBe('#logs');
    expect(run).toHaveValue('');
    expect(screen.getByRole('combobox', { name: 'Step' })).toHaveValue('');
  });

  it.each(['run', 'step'] as const)('does not reload an already loaded %s scope when coming back', async (scope) => {
    const db = database([]);
    const page = hooks(db);
    const engine = { db, page, chat: chat as never };
    const run = { id: 'r1', started: '2026-12-21T22:00:00Z', finished: '2026-12-21T23:00:00Z', steps: [
      { name: 'check.md', started: '2026-12-21T22:10:00Z', finished: '2026-12-21T22:20:00Z' }
    ] };
    const address = scope === 'step' ? '#logs/step/r1/check.md' : '#logs/run/r1';
    const expected = scope === 'step' ? { run: 'r1', step: 'check.md' } : { run: 'r1' };
    const fetcher = vi.fn(async () => Response.json({ rows: 0, bytes: 0, events: [], runs: [run] }));
    window.history.replaceState(null, '', address);
    const first = render(LogsPage, { scope, engineFactory: () => engine, fetcher, poll: false });
    await waitFor(() => expect(page.setFilter).toHaveBeenLastCalledWith(expected));
    expect(page.load).toHaveBeenCalledOnce();
    first.unmount();

    window.history.replaceState(null, '', '#runs');
    window.history.replaceState(null, '', address);
    render(LogsPage, { scope, engineFactory: () => engine, fetcher, poll: false });
    await waitFor(() => expect(page.setInfo).toHaveBeenCalledTimes(2));
    await new Promise(resolve => window.setTimeout(resolve, 0));
    expect(page.load).toHaveBeenCalledOnce();
    expect(page.setFilter).toHaveBeenLastCalledWith(expected);
  });

  it('does not let a disposed Logs page change the next run page', async () => {
    const db = database([]);
    Object.assign(db.state, { load: 0, range: null, rows: 0, shown: 0 });
    const page = hooks(db);
    const engine = { db, page, chat: chat as never };
    let finishLeft!: (result: { rows: number; damaged: number; reason: null }) => void;
    const leftLoad = new Promise<{ rows: number; damaged: number; reason: null }>((resolve) => { finishLeft = resolve; });
    vi.mocked(page.load).mockReturnValueOnce(leftLoad);
    let releaseRunInfo!: () => void;
    const runInfo = new Promise<void>((resolve) => { releaseRunInfo = resolve; });
    let holdRunInfo = false;
    const run = { id: 'r1', started: '2026-12-21T22:00:00Z', finished: '2026-12-21T23:00:00Z', steps: [] };
    const fetcher = vi.fn(async () => {
      if (holdRunInfo) await runInfo;
      return Response.json({ rows: 0, bytes: 0, events: [], runs: [run] });
    });
    window.history.replaceState(null, '', '#logs');
    const left = render(LogsPage, { engineFactory: () => engine, fetcher, poll: false });
    await waitFor(() => expect(page.load).toHaveBeenCalledOnce());
    left.unmount();
    holdRunInfo = true;

    window.history.replaceState(null, '', '#logs/run/r1');
    render(LogsPage, { scope: 'run', engineFactory: () => engine, fetcher, poll: false });
    finishLeft({ rows: 0, damaged: 0, reason: null });
    await leftLoad;
    await Promise.resolve();
    expect(window.location.hash).toBe('#logs/run/r1');

    releaseRunInfo();
    await waitFor(() => expect(page.load).toHaveBeenCalledTimes(2));
    expect(page.load).toHaveBeenLastCalledWith(expect.objectContaining({
      from: Date.parse(run.started) - 60_000,
      to: Date.parse(run.finished) + 60_000
    }));
    expect(window.location.hash).toBe('#logs/run/r1');
    await page.setFilter({});
    expect(window.location.hash).toBe('#logs');
  });

  it('ignores a late load failure from the previous run', async () => {
    const db = database([]);
    const page = hooks(db);
    let fail!: (error: Error) => void;
    const first = new Promise<never>((_, reject) => { fail = reject; });
    vi.mocked(page.load).mockReturnValueOnce(first);
    const runs = ['r1', 'r2'].map(id => ({ id, started: '2026-12-21T22:00:00Z', steps: [] }));
    const fetcher = vi.fn(async () => Response.json({ rows: 0, bytes: 0, events: [], runs }));
    window.history.replaceState(null, '', '#logs/run/r1');
    render(LogsPage, { scope: 'run', engineFactory: () => ({ db, page, chat: chat as never }), fetcher, poll: false });
    await waitFor(() => expect(page.load).toHaveBeenCalledOnce());
    window.location.hash = '#logs/run/r2';
    await waitFor(() => expect(page.setFilter).toHaveBeenLastCalledWith({ run: 'r2' }));
    fail(new Error('The first range failed.'));
    await expect(first).rejects.toThrow('The first range failed.');
    expect(screen.queryByText('The first range failed.')).not.toBeInTheDocument();
  });

  it('follows the same System and Agent range that opened the page', async () => {
    const db = database([]);
    const page = hooks(db);
    render(LogsPage, { engineFactory: () => ({ db, page, chat: chat as never }), fetcher: vi.fn(async () => Response.json({ rows: 0, bytes: 0, events: [] })), poll: false });
    await waitFor(() => expect(page.load).toHaveBeenCalled());
    expect(page.load).toHaveBeenCalledWith(expect.objectContaining({ app: true, allSteps: true, steps: [], to: expect.any(Number) }));
  });

  it('allows Ask to load an individual session after switching to System only', async () => {
    const db = database([]);
    const page = hooks(db);
    render(LogsPage, { engineFactory: () => ({ db, page, chat: chat as never }), fetcher: vi.fn(async () => Response.json({ rows: 0, bytes: 0, events: [] })), poll: false });
    await waitFor(() => expect(page.load).toHaveBeenCalled());
    expect(screen.getByRole('button', { name: /Agent/ })).toHaveAttribute('aria-pressed', 'true');
    expect(page.load).toHaveBeenCalledWith(expect.objectContaining({ app: true, allSteps: true }));
    await userEvent.setup().click(screen.getByRole('button', { name: /Agent/ }));
    await waitFor(() => expect(page.load).toHaveBeenLastCalledWith(expect.objectContaining({ app: true, allSteps: false, steps: [] })));
    expect(db.state.sources).not.toContain('2026-12-21_2239/1a-check.md');
  });
});
