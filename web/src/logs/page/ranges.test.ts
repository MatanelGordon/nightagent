import { fireEvent, render, screen, waitFor } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { createLogsDatabase, createLogsPageHooks, type LogRange } from '../engine';
import LogsPage from './LogsPage.svelte';

const small = () => Response.json({ rows: 50_000, bytes: 20 * 1_048_576 });

const run = { id: 'r1', started: '2026-12-21T22:00:00Z', finished: '2026-12-21T23:00:00Z', steps: [{ name: 'test.md', started: '2026-12-21T22:00:00Z' }] };

function frame(size: () => Promise<Response> = async () => small(), scope: 'all' | 'run' | 'step' = 'all', runs = [run], address?: string) {
  window.history.replaceState(null, '', address || (scope === 'all' ? '#activity' : scope === 'run' ? '#activity/run/r1' : '#activity/step/r1/test.md'));
  const db = createLogsDatabase({ supported: true });
  const page = createLogsPageHooks(db);
  const chat = { stop: vi.fn(async () => undefined) };
  const loadCalls: LogRange[] = [];
  const loadWaiters = new Map<number, (range: LogRange) => void>();
  const loaded = (count: number) => loadCalls[count - 1]
    ? Promise.resolve(loadCalls[count - 1])
    : new Promise<LogRange>((resolve) => loadWaiters.set(count, resolve));
  const load = vi.spyOn(db, 'load').mockImplementation(async (range: LogRange) => {
    db.state.load++;
    db.state.range = range;
    loadCalls.push(range);
    loadWaiters.get(loadCalls.length)?.(range);
    loadWaiters.delete(loadCalls.length);
    return { rows: 0, damaged: 0, reason: null };
  });
  vi.spyOn(db, 'counts').mockResolvedValue({ total: 0, levels: {}, events: {}, runs: {}, steps: {}, sources: {} });
  vi.spyOn(db, 'view').mockResolvedValue({ count: 0 });
  const fetcher = async (input: RequestInfo | URL) => String(input).includes('/logs/size?') ? size() : Response.json({ events: [], runs });
  const engine = { db, page, chat: chat as never };
  const view = render(LogsPage, { controlsOpen: true, scope, engineFactory: () => engine, fetcher, poll: false });
  return { db, page, load, loaded, engine, chat, fetcher, view };
}

afterEach(() => {
  window.history.replaceState(null, '', '#');
  localStorage.clear();
  vi.restoreAllMocks();
});

describe('Logs range requests', () => {
  it('does not show an empty range before the first load returns', async () => {
    let release!: (response: Response) => void;
    const pending = new Promise<Response>((resolve) => { release = resolve; });
    const { loaded } = frame(() => pending);
    expect(screen.queryByText(/No records between/)).toBeNull();
    expect(screen.getByText('Loading log rows')).toBeVisible();
    release(small());
    await loaded(1);
    expect(await screen.findByText(/No records between/)).toBeVisible();
  });

  it('keeps preset and source choices in the address without adding history', async () => {
    const replace = vi.spyOn(window.history, 'replaceState');
    const { loaded } = frame();
    await loaded(1);
    await fireEvent.click(screen.getByRole('button', { name: /Agent/ }));
    await loaded(2);
    expect(window.location.hash).toBe('#activity?sources=system,ui');
    await fireEvent.change(screen.getByRole('combobox', { name: 'Range' }), { target: { value: 'six-hours' } });
    await loaded(3);
    expect(window.location.hash).toBe('#activity?range=six-hours&sources=system,ui');
    expect(replace).toHaveBeenCalled();
  });

  it('leaves the address alone once it belongs to the page that is being fetched', async () => {
    const { loaded } = frame();
    await loaded(1);
    window.location.hash = '#settings';
    await fireEvent.click(screen.getByRole('button', { name: /Agent/ }));
    await loaded(2);
    await new Promise((resolve) => setTimeout(resolve));
    expect(window.location.hash).toBe('#settings');
  });

  it('keeps Custom times as ISO times in the address', async () => {
    vi.spyOn(Date, 'now').mockReturnValue(Date.parse('2026-12-22T12:00:00Z'));
    const { loaded } = frame();
    await loaded(1);
    const range = screen.getByRole('combobox', { name: 'Range' });
    await userEvent.setup().selectOptions(range, 'custom');
    await fireEvent.input(await screen.findByLabelText('Start'), { target: { value: '2026-12-22T08:00' } });
    await loaded(2);
    await fireEvent.input(screen.getByLabelText('End'), { target: { value: '2026-12-22T10:00' } });
    await loaded(3);
    expect(window.location.hash).toBe('#activity?range=custom&from=2026-12-22T08%3A00%3A00.000Z&to=2026-12-22T10%3A00%3A00.000Z');
  });

  it('reloads and returns through Back with an open-ended Custom range', async () => {
    const address = '#activity?range=custom&from=2026-12-22T08%3A00%3A00.000Z&sources=system,ui';
    const first = frame(undefined, 'all', [run], address);
    expect(await first.loaded(1)).toMatchObject({
      from: Date.parse('2026-12-22T08:00:00Z'), to: null, preset: 'custom', app: true, ui: true, allSteps: false
    });
    expect(window.location.hash).toBe(address);
    expect(screen.getByRole('button', { name: 'Follow' })).toBeEnabled();
    first.view.unmount();

    const reloaded = frame(undefined, 'all', [run], address);
    expect(await reloaded.loaded(1)).toMatchObject({ to: null, preset: 'custom' });
    reloaded.view.unmount();

    window.history.pushState(null, '', address);
    window.history.pushState(null, '', '#runs');
    window.history.back();
    await waitFor(() => expect(window.location.hash).toBe(address));
    const returned = frame(undefined, 'all', [run], address);
    expect(await returned.loaded(1)).toMatchObject({ to: null, preset: 'custom' });
    expect(screen.getByRole('button', { name: 'Follow' })).toBeEnabled();
  });

  it('opens preset addresses relative to now and applies their sources', async () => {
    const now = Date.parse('2026-12-22T12:00:00Z');
    vi.spyOn(Date, 'now').mockReturnValue(now);
    const { loaded } = frame(undefined, 'all', [run], '#activity?range=six-hours&sources=system,ui');
    expect(await loaded(1)).toMatchObject({
      from: now - 6 * 3_600_000, to: now, preset: 'six-hours', app: true, ui: true, allSteps: false, steps: []
    });
  });

  it.each([
    '#activity?range=unknown',
    '#activity?range=custom&from=broken&to=2026-12-22T10%3A00%3A00.000Z',
    '#activity?range=custom&from=2026-12-22T11%3A00%3A00.000Z&to=2026-12-22T10%3A00%3A00.000Z',
    '#activity?range=custom&from=2026-12-22T13%3A00%3A00.000Z&to=2026-12-22T14%3A00%3A00.000Z',
    '#activity?sources=',
    '#activity?sources=other'
  ])('falls back quietly for a damaged address: %s', async address => {
    const now = Date.parse('2026-12-22T12:00:00Z');
    vi.spyOn(Date, 'now').mockReturnValue(now);
    const view = frame(undefined, 'all', [run], address);
    expect(await view.loaded(1)).toMatchObject({ from: now - 86_400_000, to: now, preset: 'day', app: true, ui: true, allSteps: true });
    expect(window.location.hash).toBe('#activity');
  });

  it.each([true, false])('resolves Last run when opened and falls back when absent (run: %s)', async present => {
    const now = Date.parse('2026-12-22T12:00:00Z');
    vi.spyOn(Date, 'now').mockReturnValue(now);
    const view = frame(undefined, 'all', present ? [run] : [], '#activity?range=run&sources=system');
    expect(await view.loaded(1)).toMatchObject(present
      ? { from: Date.parse(run.started) - 60_000, to: Date.parse(run.finished) + 60_000, preset: 'run', app: true, ui: false, allSteps: false }
      : { from: now - 86_400_000, to: now, preset: 'day', app: true, ui: true, allSteps: true });
    expect(window.location.hash).toBe(present ? '#activity?range=run&sources=system' : '#activity');
  });

  it('reloads hand-edited, Back, and Forward Logs addresses', async () => {
    const now = Date.parse('2026-12-22T12:00:00Z');
    vi.spyOn(Date, 'now').mockReturnValue(now);
    const { loaded } = frame();
    await loaded(1);
    window.location.hash = '#activity?range=hour&sources=ui';
    window.dispatchEvent(new HashChangeEvent('hashchange'));
    expect(await loaded(2)).toMatchObject({ from: now - 3_600_000, to: now, preset: 'hour', app: false, ui: true, allSteps: false });
    window.location.hash = '#activity';
    window.dispatchEvent(new HashChangeEvent('hashchange'));
    expect(await loaded(3)).toMatchObject({ from: now - 86_400_000, to: now, preset: 'day', app: true, ui: true, allSteps: true });
    window.location.hash = '#activity?range=hour&sources=ui';
    window.dispatchEvent(new HashChangeEvent('hashchange'));
    expect(await loaded(4)).toMatchObject({ from: now - 3_600_000, to: now, preset: 'hour', app: false, ui: true, allSteps: false });
    window.history.back();
    await waitFor(() => expect(window.location.hash).toBe('#activity'));
    expect(await loaded(5)).toMatchObject({ preset: 'day', app: true, ui: true, allSteps: true });
    window.history.forward();
    await waitFor(() => expect(window.location.hash).toBe('#activity?range=hour&sources=ui'));
    expect(await loaded(6)).toMatchObject({ preset: 'hour', app: false, ui: true, allSteps: false });
  });

  it('ends the fallback Last 24 hours at the moment of the load, not when the page was opened', async () => {
    const opened = Date.parse('2026-12-22T09:00:00Z');
    const clock = vi.spyOn(Date, 'now').mockReturnValue(opened);
    const { loaded } = frame(undefined, 'all', [run], '#activity?range=hour');
    await loaded(1);
    const later = opened + 3 * 3_600_000;
    clock.mockReturnValue(later);
    window.location.hash = '#activity';
    window.dispatchEvent(new HashChangeEvent('hashchange'));
    expect(await loaded(2)).toMatchObject({ from: later - 86_400_000, to: later, preset: 'day' });
  });

  it('keeps loaded rows on a menu return and restores their address', async () => {
    const first = frame();
    await first.loaded(1);
    await fireEvent.change(screen.getByRole('combobox', { name: 'Range' }), { target: { value: 'six-hours' } });
    const chosen = await first.loaded(2);
    first.view.unmount();
    window.history.replaceState(null, '', '#runs');
    window.history.replaceState(null, '', '#activity');
    render(LogsPage, { controlsOpen: true, engineFactory: () => first.engine, fetcher: first.fetcher, poll: false });
    await waitFor(() => expect(window.location.hash).toBe('#activity?range=six-hours'));
    expect(first.load).toHaveBeenCalledTimes(2);
    expect(first.db.state.range).toEqual(chosen);
  });

  it.each([
    ['the menu link', '#activity'],
    ['Back or a typed address', '#activity?range=quarter']
  ])('loads a preset range again after a long time away, by %s', async (_name, address) => {
    const opened = Date.parse('2026-12-22T09:00:00Z');
    const clock = vi.spyOn(Date, 'now').mockReturnValue(opened);
    const first = frame(undefined, 'all', [run], '#activity?range=quarter');
    await first.loaded(1);
    first.view.unmount();
    const later = opened + 2 * 3_600_000;
    clock.mockReturnValue(later);
    window.history.replaceState(null, '', '#runs');
    window.history.replaceState(null, '', address);
    render(LogsPage, { controlsOpen: true, engineFactory: () => first.engine, fetcher: first.fetcher, poll: false });
    expect(await first.loaded(2)).toMatchObject({ from: later - 15 * 60_000, to: later, preset: 'quarter', app: true, ui: true, allSteps: true });
    await waitFor(() => expect(window.location.hash).toBe('#activity?range=quarter'));
  });

  it('loads a preset range that was followed again after a long time away', async () => {
    const opened = Date.parse('2026-12-22T09:00:00Z');
    const clock = vi.spyOn(Date, 'now').mockReturnValue(opened);
    const first = frame(undefined, 'all', [run], '#activity?range=quarter');
    await first.loaded(1);
    first.db.state.range = { ...first.db.state.range!, to: null }; // One Follow poll takes the end away.
    first.view.unmount();
    const later = opened + 2 * 3_600_000;
    clock.mockReturnValue(later);
    window.history.replaceState(null, '', '#runs');
    window.history.replaceState(null, '', '#activity?range=quarter');
    render(LogsPage, { controlsOpen: true, engineFactory: () => first.engine, fetcher: first.fetcher, poll: false });
    expect(await first.loaded(2)).toMatchObject({ from: later - 15 * 60_000, to: later, preset: 'quarter' });
  });

  it('keeps the rows and the search on a short visit to another page after a long read', async () => {
    const opened = Date.parse('2026-12-22T09:00:00Z');
    const clock = vi.spyOn(Date, 'now').mockReturnValue(opened);
    const first = frame(undefined, 'all', [run], '#activity?range=hour');
    const chosen = await first.loaded(1);
    await userEvent.setup().type(screen.getByRole('searchbox', { name: 'Search the rows' }), 'failed{Enter}');
    await waitFor(() => expect(first.db.view).toHaveBeenLastCalledWith(expect.objectContaining({ text: 'failed' })));
    clock.mockReturnValue(opened + 2 * 3_600_000);
    first.view.unmount();
    clock.mockReturnValue(opened + 2 * 3_600_000 + 10_000);
    window.history.replaceState(null, '', '#runs');
    window.history.replaceState(null, '', '#activity?range=hour');
    render(LogsPage, { controlsOpen: true, engineFactory: () => first.engine, fetcher: first.fetcher, poll: false });
    await waitFor(() => expect(document.querySelector('[data-scope-loaded=true]')).not.toBeNull());
    expect(first.load).toHaveBeenCalledTimes(1);
    expect(first.db.state.range).toEqual(chosen);
    expect(screen.getByRole('searchbox', { name: 'Search the rows' })).toHaveValue('failed');
  });

  it('loads a preset range again when its tab is shown after a long time, and not after a short one', async () => {
    const opened = Date.parse('2026-12-22T09:00:00Z');
    const clock = vi.spyOn(Date, 'now').mockReturnValue(opened);
    const hidden = vi.spyOn(document, 'hidden', 'get').mockReturnValue(false);
    const first = frame(undefined, 'all', [run], '#activity?range=quarter');
    await first.loaded(1);
    await waitFor(() => expect(document.querySelector('[data-scope-loaded=true]')).not.toBeNull());

    hidden.mockReturnValue(true);
    document.dispatchEvent(new Event('visibilitychange'));
    clock.mockReturnValue(opened + 30_000);
    hidden.mockReturnValue(false);
    document.dispatchEvent(new Event('visibilitychange'));
    await Promise.resolve();
    expect(first.load).toHaveBeenCalledTimes(1);

    hidden.mockReturnValue(true);
    document.dispatchEvent(new Event('visibilitychange'));
    const later = opened + 2 * 3_600_000;
    clock.mockReturnValue(later);
    hidden.mockReturnValue(false);
    document.dispatchEvent(new Event('visibilitychange'));
    expect(await first.loaded(2)).toMatchObject({ from: later - 15 * 60_000, to: later, preset: 'quarter' });
    expect(window.location.hash).toBe('#activity?range=quarter');
  });

  it('keeps a step range and its rows on menu, Back, and Forward at the plain Activity address', async () => {
    const first = frame(undefined, 'step');
    const chosen = await first.loaded(1);
    first.db.state.rows = 40;
    const user = userEvent.setup();
    await user.type(screen.getByRole('searchbox', { name: 'Search the rows' }), 'failed{Enter}');
    await waitFor(() => expect(first.db.view).toHaveBeenLastCalledWith(expect.objectContaining({ text: 'failed' })));
    first.view.unmount();

    window.history.pushState(null, '', '#activity');
    let returned = render(LogsPage, { controlsOpen: true, engineFactory: () => first.engine, fetcher: first.fetcher, poll: false });
    await waitFor(() => expect(document.querySelector('[data-log-page]')).toHaveAttribute('data-scope-loaded', 'true'));
    expect(window.location.hash).toBe('#activity');
    expect(first.load).toHaveBeenCalledOnce();
    expect(first.db.state.range).toEqual(chosen);
    expect(first.db.state.rows).toBe(40);
    expect(screen.getByRole('combobox', { name: 'Run' })).toHaveValue('r1');
    expect(screen.getByRole('combobox', { name: 'Step' })).toHaveValue('r1/test.md');
    expect(screen.getByRole('searchbox', { name: 'Search the rows' })).toHaveValue('failed');

    returned.unmount();
    window.history.pushState(null, '', '#runs');
    window.history.back();
    await waitFor(() => expect(window.location.hash).toBe('#activity'));
    returned = render(LogsPage, { controlsOpen: true, engineFactory: () => first.engine, fetcher: first.fetcher, poll: false });
    await waitFor(() => expect(document.querySelector('[data-log-page]')).toHaveAttribute('data-scope-loaded', 'true'));
    expect(window.location.hash).toBe('#activity');
    expect(first.load).toHaveBeenCalledOnce();
    expect(first.db.state.range).toEqual(chosen);
    expect(first.db.state.rows).toBe(40);
    expect(screen.getByRole('combobox', { name: 'Run' })).toHaveValue('r1');
    expect(screen.getByRole('combobox', { name: 'Step' })).toHaveValue('r1/test.md');
    expect(screen.getByRole('searchbox', { name: 'Search the rows' })).toHaveValue('failed');

    returned.unmount();
    window.history.forward();
    await waitFor(() => expect(window.location.hash).toBe('#runs'));
  });

  it('keeps a run range through menu and Back with its complete custom address', async () => {
    const first = frame(undefined, 'run');
    const chosen = await first.loaded(1);
    first.db.state.rows = 40;
    first.view.unmount();

    window.history.pushState(null, '', '#activity');
    let returned = render(LogsPage, { controlsOpen: true, engineFactory: () => first.engine, fetcher: first.fetcher, poll: false });
    await waitFor(() => expect(document.querySelector('[data-log-page]')).toHaveAttribute('data-scope-loaded', 'true'));
    const address = '#activity?range=custom&from=2026-12-21T21%3A59%3A00.000Z&to=2026-12-21T23%3A01%3A00.000Z&sources=system,ui';
    expect(window.location.hash).toBe(address);
    expect(first.load).toHaveBeenCalledOnce();
    expect(first.db.state.range).toEqual(chosen);
    expect(first.db.state.rows).toBe(40);

    returned.unmount();
    window.history.pushState(null, '', '#runs');
    window.history.back();
    await waitFor(() => expect(window.location.hash).toBe(address));
    returned = render(LogsPage, { controlsOpen: true, engineFactory: () => first.engine, fetcher: first.fetcher, poll: false });
    await waitFor(() => expect(document.querySelector('[data-log-page]')).toHaveAttribute('data-scope-loaded', 'true'));
    expect(first.load).toHaveBeenCalledOnce();
    expect(first.db.state.range).toEqual(chosen);
    expect(first.db.state.rows).toBe(40);

    returned.unmount();
    window.history.forward();
    await waitFor(() => expect(window.location.hash).toBe('#runs'));
  });

  it('uses the plain address after individual step rows are added', async () => {
    const current = frame(undefined, 'all', [run], '#activity?range=hour&sources=system,ui');
    await current.loaded(1);
    await waitFor(() => expect(document.querySelector('[data-log-page]')).toHaveAttribute('data-scope-loaded', 'true'));
    vi.spyOn(current.db, 'add').mockImplementation(async () => {
      current.db.state.range!.steps = ['r1/test.md'];
      return { rows: 4, damaged: 0, reason: null, added: true };
    });
    vi.spyOn(current.db, 'query').mockResolvedValue({ columns: ['session'], rows: [['kept']], more: false, ms: 1 });

    await current.page.addStep('r1', 'test.md');

    expect(window.location.hash).toBe('#activity');
    expect(current.load).toHaveBeenCalledOnce();
  });

  it('keeps a loaded relative address when the clock moves before a menu return', async () => {
    const now = Date.parse('2026-12-22T12:00:00Z');
    vi.spyOn(Date, 'now').mockReturnValue(now);
    const first = frame(undefined, 'all', [run], '#activity?range=week&sources=system,ui');
    const chosen = await first.loaded(1);
    first.view.unmount();
    vi.mocked(Date.now).mockReturnValue(now + 2 * 60_000);
    window.history.replaceState(null, '', '#runs');
    window.history.replaceState(null, '', '#activity?range=week&sources=system,ui');
    render(LogsPage, { controlsOpen: true, engineFactory: () => first.engine, fetcher: first.fetcher, poll: false });
    await waitFor(() => expect(first.db.counts).toHaveBeenCalledTimes(2));
    expect(first.load).toHaveBeenCalledOnce();
    expect(first.db.state.range).toEqual(chosen);
  });

  it('reloads a Last run address when that run finishes before a menu return', async () => {
    const runs = [{ ...run, finished: '0001-01-01T00:00:00Z' }];
    const first = frame(undefined, 'all', runs, '#activity?range=run');
    expect(await first.loaded(1)).toMatchObject({ preset: 'run', to: null });
    first.view.unmount();
    runs[0] = { ...run, finished: '2026-12-21T23:30:00Z' };
    window.history.replaceState(null, '', '#runs');
    window.history.replaceState(null, '', '#activity?range=run');
    render(LogsPage, { controlsOpen: true, engineFactory: () => first.engine, fetcher: first.fetcher, poll: false });
    expect(await first.loaded(2)).toMatchObject({
      preset: 'run', to: Date.parse('2026-12-21T23:31:00Z')
    });
  });

  it('reloads on mount when a query differs from the loaded range', async () => {
    const first = frame();
    await first.loaded(1);
    await fireEvent.change(screen.getByRole('combobox', { name: 'Range' }), { target: { value: 'six-hours' } });
    await first.loaded(2);
    first.view.unmount();
    window.history.replaceState(null, '', '#activity?range=hour');
    render(LogsPage, { controlsOpen: true, engineFactory: () => first.engine, fetcher: first.fetcher, poll: false });
    expect(await first.loaded(3)).toMatchObject({ preset: 'hour', app: true, ui: true, allSteps: true });
  });

  it('focuses Range for a preset limit and Start for a Custom limit', async () => {
    const { db, loaded } = frame();
    await loaded(1);
    vi.spyOn(db, 'add').mockResolvedValue({ rows: 0, damaged: 0, reason: 'limit', moreFrom: '2026-12-22T10:00:00Z' });
    db.state.reason = 'limit';
    db.state.moreFrom = '2026-12-22T10:00:00Z';
    await fireEvent.click(screen.getByRole('button', { name: 'Follow' }));
    const shorter = await screen.findByRole('button', { name: 'Choose a shorter range' });
    await fireEvent.click(shorter);
    expect(screen.getByRole('combobox', { name: 'Range' })).toHaveFocus();
    await fireEvent.change(screen.getByRole('combobox', { name: 'Range' }), { target: { value: 'custom' } });
    await fireEvent.click(shorter);
    expect(screen.getByLabelText('Start')).toHaveFocus();
  });

  it('loads System, UI, and Agent by default and removes UI rows when it is switched off', async () => {
    const { load, loaded } = frame();
    expect(await loaded(1)).toMatchObject({ app: true, ui: true, allSteps: true, preset: 'day' });
    await fireEvent.click(screen.getByRole('button', { name: /^UI/ }));
    expect(await loaded(2)).toMatchObject({ app: true, ui: false, allSteps: true });
    expect(load).toHaveBeenCalledTimes(2);
  });

  it.each([false, true])('loads the newest run with the selected sources (active: %s)', async active => {
    const newest = { ...run, id: 'r2', started: '2026-12-22T02:00:00Z', finished: active ? '0001-01-01T00:00:00Z' : '2026-12-22T03:00:00Z' };
    const { db, load, loaded } = frame(undefined, 'all', [run, newest]);
    await loaded(1);
    const agent = document.querySelector<HTMLButtonElement>('[data-source="agent"]');
    expect(agent).not.toBeNull();
    await fireEvent.click(agent!);
    await loaded(2);
    const preset = document.querySelector<HTMLSelectElement>('[data-log="preset"]');
    expect([...preset!.options].some((option) => option.value === 'run' && option.text === 'Last run')).toBe(true);
    await fireEvent.change(preset!, { target: { value: 'run' } });
    await loaded(3);
    expect(load).toHaveBeenCalledTimes(3);
    expect(db.state.range).toMatchObject({
      from: Date.parse(newest.started) - 60_000, to: active ? null : Date.parse(newest.finished) + 60_000,
      app: true, allSteps: false, steps: []
    });
    expect(document.querySelector<HTMLButtonElement>('[data-log="follow"]')).toHaveProperty('disabled', !active);
    expect(window.location.hash).toBe('#activity?range=run&sources=system,ui');
  });

  it('omits Last run when no runs exist', async () => {
    const { load } = frame(undefined, 'all', []);
    await waitFor(() => expect(load).toHaveBeenCalledOnce());
    expect(screen.queryByRole('option', { name: 'Last run' })).toBeNull();
  });

  it('drops the moment and query restrictions on Load from but keeps the level', async () => {
    const { db, page, load } = frame();
    await waitFor(() => expect(load).toHaveBeenCalledOnce());
    vi.spyOn(db, 'loadFrom').mockResolvedValue({ rows: 1, damaged: 0, reason: null });
    await page.setFilter({ from: 100, to: 200, sql: 'select id from logs', levels: ['error'] });
    expect(screen.getByRole('button', { name: 'All times' })).toBeVisible();
    db.state.moreFrom = '2026-12-21T22:00:00Z';
    await page.more('from');
    expect(db.loadFrom).toHaveBeenCalledOnce();
    expect(screen.queryByRole('button', { name: 'All times' })).toBeNull();
    expect(screen.queryByText(/Only the rows of a query/)).toBeNull();
    const sql = vi.spyOn(db, 'sqlOf');
    await fireEvent.click(screen.getByRole('button', { name: 'Show as SQL' }));
    expect(sql).toHaveBeenCalledWith({ levels: ['error'] });
  });

  it.each(['quarter', 'hour', 'six-hours', 'week', 'day'])('can still follow the %s preset two minutes later', async preset => {
    const { db, load } = frame();
    const add = vi.spyOn(db, 'add').mockResolvedValue({ rows: 0, damaged: 0, reason: null });
    await waitFor(() => expect(load).toHaveBeenCalledOnce());
    if (preset !== 'day') {
      await fireEvent.change(screen.getByRole('combobox', { name: 'Range' }), { target: { value: preset } });
      await waitFor(() => expect(load).toHaveBeenCalledTimes(2));
    }
    vi.spyOn(Date, 'now').mockReturnValue(Date.now() + 120_000);
    await fireEvent.click(screen.getByRole('button', { name: 'Follow' }));
    expect(add).toHaveBeenCalledWith(expect.objectContaining({ to: null }), expect.any(Function));
  });

  it('can follow an active scoped run after the page has been open for two minutes', async () => {
    const active = { ...run, finished: '0001-01-01T00:00:00Z' };
    const { db, load } = frame(undefined, 'run', [active]);
    const add = vi.spyOn(db, 'add').mockResolvedValue({ rows: 0, damaged: 0, reason: null });
    await waitFor(() => expect(load).toHaveBeenCalledOnce());
    vi.spyOn(Date, 'now').mockReturnValue(Date.now() + 120_000);
    await fireEvent.click(screen.getByRole('button', { name: 'Follow' }));
    expect(add).toHaveBeenCalledWith(expect.objectContaining({ to: null }), expect.any(Function));
  });

  it('disables Follow for a historical custom range', async () => {
    const { page, load } = frame();
    await waitFor(() => expect(load).toHaveBeenCalledOnce());
    await page.load({ from: 1, to: 1000, preset: 'custom' });
    expect(screen.getByRole('button', { name: 'Follow' })).toBeDisabled();
  });

  it.each(['run', 'step'] as const)('clears the %s scope in the address and selectors together', async scope => {
    const { db, load } = frame(undefined, scope);
    await waitFor(() => expect(db.view).toHaveBeenCalledWith(expect.objectContaining({ run: 'r1' })));
    await fireEvent.click(screen.getByRole('button', { name: 'Clear filters' }));
    expect(db.view).toHaveBeenLastCalledWith({});
    const address = new URLSearchParams(window.location.hash.split('?')[1]);
    if (scope === 'step') expect(window.location.hash).toBe('#activity');
    else {
      expect(window.location.hash).toMatch(/^#activity\?/);
      expect(Object.fromEntries(address)).toMatchObject({
        range: 'custom', from: '2026-12-21T21:59:00.000Z', sources: 'system,ui'
      });
      expect(Number.isFinite(Date.parse(String(address.get('to'))))).toBe(true);
    }
    expect(screen.getByRole('combobox', { name: 'Run' })).toHaveValue('');
    expect(screen.getByRole('combobox', { name: 'Step' })).toHaveValue('');
    expect(load).toHaveBeenCalledOnce();
  });

  it.each(['small', 'large', 'failed'])('ignores a late %s estimate after a newer range loads', async (kind) => {
    let resolve!: (value: Response) => void;
    const slow = new Promise<Response>(done => { resolve = done; });
    const size = vi.fn(async () => small()).mockResolvedValueOnce(small()).mockReturnValueOnce(slow);
    const { load } = frame(size);
    await waitFor(() => expect(load).toHaveBeenCalledOnce());
    const preset = screen.getByRole('combobox', { name: 'Range' });
    await fireEvent.change(preset, { target: { value: 'week' } });
    expect(size).toHaveBeenCalledTimes(2);
    await fireEvent.change(preset, { target: { value: 'hour' } });
    await waitFor(() => expect(load).toHaveBeenCalledTimes(2));
    resolve(kind === 'failed' ? new Response('', { status: 503 }) : kind === 'large' ? Response.json({ rows: 500_000, bytes: 10 }) : small());
    await new Promise(done => window.setTimeout(done, 0));
    expect(load).toHaveBeenCalledTimes(2);
    expect(preset).toHaveValue('hour');
    expect(screen.queryByRole('button', { name: 'Load' })).toBeNull();
  });

  it.each([
    ['above the row limit', () => Response.json({ rows: 50_001, bytes: 100 })],
    ['above the byte limit', () => Response.json({ rows: 1, bytes: 20 * 1_048_576 + 1 })],
    ['unavailable', () => Response.json({ error: 'offline' }, { status: 503 })],
    ['incomplete', () => Response.json({ rows: 1 })]
  ] as const)('waits for confirmation when the estimate is %s', async (_, estimate) => {
    const { load } = frame(async () => estimate());
    const confirm = await screen.findByRole('button', { name: 'Load' });
    expect(load).not.toHaveBeenCalled();
    await fireEvent.click(confirm);
    await waitFor(() => expect(load).toHaveBeenCalledOnce());
  });

  it('loads at both limits without confirmation', async () => {
    const { load } = frame();
    await waitFor(() => expect(load).toHaveBeenCalledOnce());
  });
});
